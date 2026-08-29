// Package verify answers the question the requester is actually asking: do I
// have the access?
//
// # Why this is not an ArgoCD check
//
// warrant used to poll ArgoCD for the sync state of the app that applies the
// realm. That answered a WEAKER question — "the manifest synced" — and the two
// come apart in the case that matters: keycloak-config-cli can go green having
// applied something other than what was expected, and a synced Application says
// nothing about whether a particular role now exists. It also cost a whole
// credential (a bot password, an OIDC client secret, and the internal Root CA in
// the image) to answer the weaker question.
//
// So warrant asks Keycloak directly, through the door it already has: the client
// credentials grant on its OWN `warrant` client, the same service account
// lib/go/oidcx uses for the user and group directory. No second credential
// exists to rotate or to leak.
//
// # What it can and cannot see
//
// Two gaps, and both are reported rather than papered over — see entity.Readiness:
//
//   - An `argocd:` role lands in TWO places. The realm role is one of them; the
//     `policy.csv` binding that makes ArgoCD do anything with it is the other,
//     and it arrives with the argocd app's own sync. Keycloak can only confirm
//     the first, so such a grant is reported as half-landed and says so.
//   - A role that is live in Keycloak is still not in the REQUESTER's token. A
//     browser session carries the claims it was minted with for up to 8h and a
//     machine token re-reads within about 5 minutes (lib/go/oidcx). Nothing —
//     not ArgoCD, not Keycloak — reports that, and it is the thing that actually
//     confuses people, so it gets its own state.
//
// # Shape
//
// Answers are cached for the poll interval and fetched on demand, rather than
// swept by a background loop. The effect is the same bound on how often
// Keycloak is asked, and it costs no goroutine and no list of what to watch: a
// request nobody is looking at is a request nobody needs an answer about.
// Forget() drops the cache after a push, so the first view of a just-approved
// request asks rather than serving a "pending" from a second ago.
package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Kind is what a Target is about.
type Kind string

// The kinds of thing warrant can confirm.
const (
	// KindRole is "this subject holds this realm role".
	KindRole Kind = "role"
	// KindMembership is "this account is in this group".
	KindMembership Kind = "membership"
	// KindGroup is "this group exists".
	KindGroup Kind = "group"
	// KindUser is "this account exists AND can sign in".
	//
	// Both halves, because offboarding disables rather than deletes: the entry
	// stays in the realm with `enabled: false`, so a check that only asked
	// whether the account existed would report every offboarding as never
	// applied, forever. Asking about `enabled` makes one target serve both
	// kinds — Absent inverts it, exactly as it does for a revoke.
	KindUser Kind = "user"
)

// Target is one thing to confirm in the realm. It is comparable so it can key
// the cache, which is why it is flat strings rather than a nested payload.
type Target struct {
	Kind Kind
	// Role is the realm role name, for KindRole.
	Role string
	// User is the account handle. Empty when the subject of a role grant is a
	// group.
	User string
	// Group is the full group path.
	Group string
	// Absent inverts the expectation, for a revoke: the end state being waited
	// for is the role NOT being held.
	Absent bool
}

// State is how far a target has got.
type State string

// The states.
const (
	// StatePending means the realm does not show it yet.
	StatePending State = "pending"
	// StateLive means the realm shows exactly what was expected.
	StateLive State = "live"
	// StateUnknown means Keycloak could not be asked. It is deliberately not
	// "pending": a UI that showed an outage as "not applied yet" would have
	// people waiting for something that already happened.
	StateUnknown State = "unknown"
)

// Result is one answer.
type Result struct {
	State  State     `json:"state"`
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at"`
}

// Config is the Keycloak door and how long an answer is good for.
type Config struct {
	// Issuer is the realm, e.g. https://keycloak.acme.test/realms/acme.
	// Empty disables verification, which is the local-dev path.
	Issuer string
	// ClientID and ClientSecret are warrant's OWN client — the same confidential
	// client oidcx authenticates with, whose service account already holds
	// view-users, view-realm and query-groups. Nothing new is granted here.
	ClientID     string
	ClientSecret string
	// TTL is how long an answer is served before Keycloak is asked again.
	TTL time.Duration
	// Timeout per request.
	Timeout time.Duration
	Log     *zap.Logger
}

// Verifier answers Targets, cached.
type Verifier struct {
	base         string // https://keycloak…/admin/realms/<realm>
	tokenURL     string
	clientID     string
	clientSecret string
	ttl          time.Duration
	client       *http.Client
	log          *zap.Logger

	mu    sync.Mutex
	cache map[Target]Result

	// tokenMu guards the cached service-account token, separately from the
	// answer cache: minting one is a network call, and holding the answer lock
	// across it would serialise every view of every request behind Keycloak.
	tokenMu   sync.Mutex
	token     string
	tokenTill time.Time
}

// tokenSkew is how long before its stated expiry a token is treated as spent,
// so a request that starts inside the window does not carry one that dies
// mid-flight. The 401 path below exists for surprises, not for arithmetic
// anybody can do in advance.
const tokenSkew = time.Minute

// New builds the verifier. An empty Issuer or ClientSecret yields a DISABLED
// one rather than an error: a laptop has no realm to ask, and every caller
// would otherwise need a second code path for it.
func New(cfg Config) (*Verifier, error) {
	if cfg.Log == nil {
		cfg.Log = zap.NewNop()
	}
	if cfg.TTL <= 0 {
		cfg.TTL = 30 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}

	v := &Verifier{
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		ttl:          cfg.TTL,
		log:          cfg.Log,
		cache:        map[Target]Result{},
	}
	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" {
		return v, nil
	}

	base, err := adminBase(cfg.Issuer)
	if err != nil {
		return nil, err
	}
	v.base = base
	v.tokenURL = strings.TrimRight(cfg.Issuer, "/") + "/protocol/openid-connect/token"
	v.client = &http.Client{Timeout: cfg.Timeout}
	return v, nil
}

// adminBase turns a realm issuer into its admin API root.
//
// Derived rather than configured, for the reason oidcx.kcAdminBase gives: a
// service pointed at one realm for login and another for verification would
// confirm grants against the wrong population, and nothing about that failure
// would look like a misconfiguration.
func adminBase(issuer string) (string, error) {
	u, err := url.Parse(issuer)
	if err != nil {
		return "", fmt.Errorf("verify: issuer url: %w", err)
	}
	realm, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/realms/")
	if !ok || realm == "" {
		return "", fmt.Errorf("verify: issuer %q is not a realm url", issuer)
	}
	u.Path = "/admin/realms/" + realm
	return u.String(), nil
}

// Enabled reports whether this deployment can verify anything at all.
func (v *Verifier) Enabled() bool { return v.base != "" }

// Forget drops every cached answer. Called after a push, so the first view of a
// just-approved request asks Keycloak rather than serving a "pending" from a
// moment ago.
func (v *Verifier) Forget() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.cache = map[Target]Result{}
}

// Check answers a target, from the cache when it is fresh enough.
//
// It never returns an error: a failure to reach Keycloak is an ANSWER
// (StateUnknown with a reason), because the request view it feeds must render
// on a day Keycloak is what is broken — warrant's own job of approving and
// committing does not depend on it.
func (v *Verifier) Check(ctx context.Context, t Target) Result {
	if !v.Enabled() {
		return Result{State: StateUnknown, Detail: "this deployment cannot ask Keycloak", At: time.Now().UTC()}
	}

	v.mu.Lock()
	if got, ok := v.cache[t]; ok && time.Since(got.At) < v.ttl {
		v.mu.Unlock()
		return got
	}
	v.mu.Unlock()

	res := v.fetch(ctx, t)

	v.mu.Lock()
	v.cache[t] = res
	v.mu.Unlock()
	return res
}

func (v *Verifier) fetch(ctx context.Context, t Target) Result {
	now := time.Now().UTC()
	found, err := v.look(ctx, t)
	if err != nil {
		msg := v.sanitize(err.Error())
		v.log.Warn("cannot verify against keycloak", zap.String("reason", msg))
		return Result{State: StateUnknown, Detail: msg, At: now}
	}
	// A revoke is waiting for the opposite: the grant is gone.
	if found == t.Absent {
		return Result{State: StatePending, At: now}
	}
	return Result{State: StateLive, At: now}
}

// look asks the realm whether the target's subject is true right now.
func (v *Verifier) look(ctx context.Context, t Target) (bool, error) {
	switch t.Kind {
	case KindGroup:
		_, err := v.groupID(ctx, t.Group)
		if errors.Is(err, errAbsent) {
			return false, nil
		}
		return err == nil, err

	case KindUser:
		// An account that is not there and one that is there disabled are the
		// same answer to the question being asked — "can this person sign in" —
		// and they are the two ends of the lifecycle, so both are false rather
		// than one of them being an error.
		u, err := v.user(ctx, t.User)
		if errors.Is(err, errAbsent) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return u.Enabled, nil

	case KindMembership:
		id, err := v.userID(ctx, t.User)
		if errors.Is(err, errAbsent) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		var groups []struct {
			Path string `json:"path"`
		}
		if err := v.get(ctx, "/users/"+id+"/groups", &groups); err != nil {
			return false, err
		}
		for _, g := range groups {
			if g.Path == t.Group {
				return true, nil
			}
		}
		return false, nil

	case KindRole:
		if t.User != "" {
			id, err := v.userID(ctx, t.User)
			if errors.Is(err, errAbsent) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			// COMPOSITE, not the direct mappings: what matters is whether the
			// person can do the thing, and a role that arrives through a group
			// is every bit as real as one granted to the account.
			return v.hasRole(ctx, "/users/"+id+"/role-mappings/realm/composite", t.Role)
		}
		id, err := v.groupID(ctx, t.Group)
		if errors.Is(err, errAbsent) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return v.hasRole(ctx, "/groups/"+id+"/role-mappings/realm", t.Role)

	default:
		return false, fmt.Errorf("verify: unknown target kind %q", t.Kind)
	}
}

func (v *Verifier) hasRole(ctx context.Context, path, role string) (bool, error) {
	var roles []struct {
		Name string `json:"name"`
	}
	if err := v.get(ctx, path, &roles); err != nil {
		return false, err
	}
	for _, r := range roles {
		if r.Name == role {
			return true, nil
		}
	}
	return false, nil
}

// errAbsent is "the realm does not have this", as distinct from "the realm
// could not be asked". Conflating the two is how an outage gets reported as a
// grant that never landed.
var errAbsent = errors.New("not in the realm")

// realmUser is as much of Keycloak's user representation as warrant reads.
type realmUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Enabled  bool   `json:"enabled"`
}

// user looks one account up by handle, errAbsent when the realm has none.
func (v *Verifier) user(ctx context.Context, username string) (realmUser, error) {
	var users []realmUser
	// exact=true, or `bot-warrant` also matches `bot-warrant-old`.
	q := "/users?" + url.Values{"username": {username}, "exact": {"true"}}.Encode()
	if err := v.get(ctx, q, &users); err != nil {
		return realmUser{}, err
	}
	for _, u := range users {
		if u.Username == username {
			return u, nil
		}
	}
	return realmUser{}, errAbsent
}

func (v *Verifier) userID(ctx context.Context, username string) (string, error) {
	u, err := v.user(ctx, username)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}

func (v *Verifier) groupID(ctx context.Context, path string) (string, error) {
	var group struct {
		ID string `json:"id"`
	}
	// group-by-path takes the full path and answers 404 for one that is not
	// there, which is the whole of the KindGroup check.
	if err := v.get(ctx, "/group-by-path"+path, &group); err != nil {
		return "", err
	}
	if group.ID == "" {
		return "", errAbsent
	}
	return group.ID, nil
}

// get performs one admin-API read, minting a service-account token first and
// re-minting ONCE on a 401.
//
// One retry, never a loop: a second 401 means the service account has lost the
// permission or the client secret is wrong, and hammering the token endpoint
// with a bad credential is how an account gets locked out.
func (v *Verifier) get(ctx context.Context, path string, into any) error {
	raw, status, err := v.do(ctx, path, false)
	if err == nil && status == http.StatusUnauthorized {
		raw, status, err = v.do(ctx, path, true)
	}
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusNotFound:
		return errAbsent
	case status != http.StatusOK:
		// The code and nothing else: an admin-API error body is not worth
		// echoing into a UI, and a body that quotes what was sent is how a
		// credential ends up somewhere it never was.
		return fmt.Errorf("keycloak answered http %d", status)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("decode keycloak response: %w", err)
	}
	return nil
}

func (v *Verifier) do(ctx context.Context, path string, fresh bool) ([]byte, int, error) {
	token, err := v.accessToken(ctx, fresh)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.base+path, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	res, err := v.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("keycloak unreachable: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, res.StatusCode, fmt.Errorf("read response: %w", err)
	}
	return raw, res.StatusCode, nil
}

// accessToken mints a service-account token, caching it until shortly before
// the expiry Keycloak reports.
//
// It is the client credentials grant on warrant's own client — the same identity
// oidcx reads the directory with, so Keycloak's audit log shows one actor for
// both and there is no second secret to rotate. It is hand-rolled rather than
// taken from x/oauth2's clientcredentials because the 401 retry above needs to
// FORCE a fresh token, which that package's transparent caching gives no way to
// ask for.
func (v *Verifier) accessToken(ctx context.Context, fresh bool) (string, error) {
	v.tokenMu.Lock()
	defer v.tokenMu.Unlock()
	if !fresh && v.token != "" && time.Now().Before(v.tokenTill) {
		return v.token, nil
	}
	v.token, v.tokenTill = "", time.Time{}

	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {v.clientID},
		"client_secret": {v.clientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		v.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("cannot authenticate to keycloak: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := v.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot authenticate to keycloak: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("cannot authenticate to keycloak: read response: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("cannot authenticate to keycloak: http %d", res.StatusCode)
	}

	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", fmt.Errorf("cannot authenticate to keycloak: decode token: %w", err)
	}
	if body.AccessToken == "" {
		return "", errors.New("cannot authenticate to keycloak: no access_token in the response")
	}

	// No expires_in is treated as short-lived rather than eternal: an extra
	// exchange costs one request, trusting a dead token costs every check until
	// a restart. A genuinely short life is honoured as given.
	life := time.Duration(body.ExpiresIn) * time.Second
	if body.ExpiresIn <= 0 {
		life = 2 * tokenSkew
	}
	v.token, v.tokenTill = body.AccessToken, time.Now().Add(life-tokenSkew)
	return v.token, nil
}

// sanitize keeps the credentials out of anything that leaves this package:
// Result.Detail reaches a UI and a log, and a transport error carries the URL
// and whatever the stdlib chose to quote.
func (v *Verifier) sanitize(msg string) string {
	v.tokenMu.Lock()
	token := v.token
	v.tokenMu.Unlock()
	for _, secret := range []string{v.clientSecret, token} {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	return msg
}
