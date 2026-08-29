package oidcx

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
)

// The fourth door: a token the SERVICE issued, not one Keycloak minted.
//
// The other three all end at Keycloak — a browser session, an access token, an
// offline token — and that is what made "who may do this" a question with one
// answer everywhere. A service-issued token is a second answer, so it is worth
// being explicit about what it buys and what it costs.
//
// It buys a credential a person can create and destroy THEMSELVES, in the
// service they need it for, without an admin minting anything. The flow it
// exists for: sign in as a `bot-*` account (an ordinary Keycloak user, password
// out of wiki), press New token, paste the result into the secret that needs
// it. Keycloak has no UI for minting an offline token — the recipe it replaces
// is a curl with a password on the command line.
//
// What it costs is that the credential now outlives the session that made it.
// That is paid for by resolveIdentity: the row stores only the Keycloak
// SUBJECT, and every request re-asks Keycloak who that subject currently is and
// what roles it currently holds (cached ~5 min, the same window a copied cookie
// claim is trusted for). So a disabled account or a removed role still cuts
// access within minutes, which is the property the Keycloak-only design got for
// free — the token is a way to AUTHENTICATE as an account, never a frozen copy
// of what that account could do the day it was made.

// TokenRecord is one issued token, as the service stores it.
//
// Secret is absent on purpose: what is stored is Hash, and the plaintext exists
// exactly once, in the response that created it. A console that can re-show a
// token is a console that can leak every token it ever issued.
type TokenRecord struct {
	// ID is the public half — the lookup key, and the only part safe to log,
	// show in a list or put in an error message.
	ID string
	// Hash is sha256 of the secret half.
	Hash []byte
	// Sub is the Keycloak subject this token acts as. The username is NOT
	// authoritative here (people get renamed); it is stored alongside for
	// display and refreshed from Keycloak on every resolve.
	Sub string
	// ExpiresAt bounds the token; nil never expires.
	ExpiresAt *time.Time
}

// ErrNoToken is what a Store returns for an id it does not hold. It is a
// distinct error rather than a zero record so a lookup failure cannot be
// mistaken for a token with an empty hash.
var ErrNoToken = errors.New("oidcx: no such token")

// TokenStore is the half of the feature a service owns: its own table, its own
// migrations, its own list/delete endpoints. This package decides the FORMAT,
// the hashing and what a presented token means; where the rows live is the
// service's business, and wiki, billing and ci each keep their own.
type TokenStore interface {
	// Lookup returns the record for an id, or ErrNoToken.
	Lookup(ctx context.Context, id string) (TokenRecord, error)
	// TouchUsed records that the token was just accepted. Best-effort: a failure
	// here is logged, never a failed request — "last used" is a convenience for
	// the person deciding whether a token is still needed, not an authorisation
	// input.
	TouchUsed(ctx context.Context, id string, at time.Time) error
}

const (
	// tokenIDBytes is the lookup half. It is not a secret, so it only has to be
	// wide enough that two tokens never collide.
	tokenIDBytes = 8
	// tokenSecretBytes is the credential. 256 bits, from crypto/rand.
	tokenSecretBytes = 32
	// tokenParts is prefix + id + secret.
	tokenParts = 3
)

// NewToken mints one. It returns the plaintext to hand over exactly once and
// the record to store; the caller fills in Sub and ExpiresAt.
//
// The stored hash is a plain sha256 and that is deliberate, not an oversight: a
// password needs a slow KDF because it is drawn from a tiny, guessable space,
// and this secret is 256 bits of crypto/rand. There is nothing to iterate
// against. What matters — and what a KDF would not add — is that the plaintext
// is never stored and the comparison is constant-time.
func NewToken(prefix string) (plaintext string, rec TokenRecord, err error) {
	if prefix == "" || strings.Contains(prefix, "_") {
		return "", TokenRecord{}, fmt.Errorf("oidcx: bad token prefix %q", prefix)
	}
	raw := make([]byte, tokenIDBytes+tokenSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", TokenRecord{}, fmt.Errorf("oidcx: token entropy: %w", err)
	}
	id := hex.EncodeToString(raw[:tokenIDBytes])
	// base32, not base64url: `_` is the separator, and base64url's alphabet
	// contains it. A secret carrying one splits into four parts and the token
	// can never be presented — which a mint-time test catches and a runtime
	// never does, because the bad tokens are exactly the ones nobody can use.
	// The alphabet is also free of the characters that get mangled by a
	// double-click selection or a shell that sees `-` as the start of a flag.
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[tokenIDBytes:])
	sum := sha256.Sum256([]byte(secret))
	return prefix + "_" + id + "_" + secret, TokenRecord{ID: id, Hash: sum[:]}, nil
}

// splitToken pulls a presented credential apart. It validates the SHAPE only —
// whether the secret is right is decided against the stored hash, and whether
// the account still exists is decided by Keycloak.
func splitToken(prefix, raw string) (id, secret string, ok bool) {
	parts := strings.Split(raw, "_")
	if len(parts) != tokenParts || parts[0] != prefix {
		return "", "", false
	}
	if parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// looksLikeToken reports whether a bearer credential is one of ours rather than
// a JWT. Cheap and shape-only: it routes the credential to the right check, it
// never grants anything.
func (a *authenticator) looksLikeToken(raw string) bool {
	if a.cfg.TokenStore == nil || a.cfg.TokenPrefix == "" {
		return false
	}
	return strings.HasPrefix(raw, a.cfg.TokenPrefix+"_")
}

// tokenSession authenticates a service-issued token.
//
// Order matters and it is: shape, then stored hash, then expiry, then Keycloak.
// Each step is cheaper than the next and each one that fails means the later
// ones would have been asked on behalf of a credential that is already refused
// — in particular, an unknown id must never reach the admin API, or an attacker
// with a token-shaped string gets to drive requests at Keycloak.
func (a *authenticator) tokenSession(ctx context.Context, raw string) (Session, bool) {
	id, secret, ok := splitToken(a.cfg.TokenPrefix, raw)
	if !ok {
		return Session{}, false
	}
	rec, err := a.cfg.TokenStore.Lookup(ctx, id)
	if err != nil {
		// ErrNoToken and a database outage are both "not authenticated" to the
		// caller; only the second is worth waking anybody over.
		if !errors.Is(err, ErrNoToken) && a.cfg.Log != nil {
			a.cfg.Log.Warn("token lookup failed", zap.String("token_id", id), zap.Error(err))
		}
		return Session{}, false
	}
	sum := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(sum[:], rec.Hash) != 1 {
		return Session{}, false
	}
	if rec.ExpiresAt != nil && time.Now().After(*rec.ExpiresAt) {
		return Session{}, false
	}
	s, ok := a.resolveIdentity(ctx, rec.Sub)
	if !ok {
		return Session{}, false
	}
	if err := a.cfg.TokenStore.TouchUsed(ctx, id, time.Now()); err != nil && a.cfg.Log != nil {
		a.cfg.Log.Debug("token touch failed", zap.String("token_id", id), zap.Error(err))
	}
	return s, true
}
