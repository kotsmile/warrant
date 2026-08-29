package oidcx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/oauth2/clientcredentials"
)

// Asking Keycloak who a SUBJECT currently is.
//
// The other doors never need this: a cookie and an access token both carry the
// claims, freshly signed, and this package's whole discipline is to trust the
// copy only until it goes stale. A service-issued token carries nothing — by
// design, so that it cannot be a frozen copy of yesterday's roles — so the
// identity has to be fetched, and the admin API is the only place that answers
// "is this account still enabled" at all.
//
// The credential is the one the service already has. Each devtool is a
// CONFIDENTIAL Keycloak client with a secret delivered by ESO, so enabling
// `serviceAccountsEnabled` on that same client and granting it `view-users`
// from `realm-management` costs one flag and one role mapping — no new client,
// no second secret to rotate, and nothing on a laptop. A service with no token
// store never asks for the credential at all.

// identity is what one lookup produces: the answer, and when to stop believing
// it. Both halves are cached together so an expiry cannot drift from the value
// it belongs to.
type identity struct {
	session Session
	freshTo time.Time
	ok      bool
}

// identityTTL is how long a resolved subject is trusted. It matches the window
// a copied cookie claim gets (an access-token lifespan), for the same reason:
// it is the longest a role change may take to bite. Shortening it does not make
// the system safer so much as it makes Keycloak a hard dependency of every
// request; lengthening it is the thing that would quietly reintroduce the
// frozen-roles problem tokens are supposed to avoid.
const identityTTL = 5 * time.Minute

// identityCache is the per-service memo. Small on purpose: it is keyed by
// subject, and the population of subjects holding tokens for one devtool is
// tens, not millions — so there is nothing to evict beyond the entries
// themselves going stale.
type identityCache struct {
	mu      sync.Mutex
	entries map[string]identity
}

// kcUser is the half of Keycloak's user representation this needs.
type kcUser struct {
	Username  string `json:"username"`
	Email     string `json:"email"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Enabled   bool   `json:"enabled"`
}

// kcRole is one entry of a role-mappings listing.
type kcRole struct {
	Name string `json:"name"`
}

// kcGroup is the half of Keycloak's group representation this needs. SubGroups
// arrives filled only from servers older than Keycloak 23: newer ones answer it
// empty whatever the group holds and hand children out behind
// /groups/{id}/children, which is what ID is here for.
type kcGroup struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	SubGroups []kcGroup `json:"subGroups"`
}

// kcAdminBase turns a realm issuer into the realm's admin API root:
// https://kc/realms/acme -> https://kc/admin/realms/acme.
//
// Derived rather than configured because the two can only ever disagree by
// mistake — a service pointed at one realm for login and another for identity
// would authorise tokens against the wrong population, and nothing about that
// failure would look like a misconfiguration.
func kcAdminBase(issuer string) (string, error) {
	u, err := url.Parse(issuer)
	if err != nil {
		return "", fmt.Errorf("oidcx: issuer url: %w", err)
	}
	realm, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/realms/")
	if !ok || realm == "" {
		return "", fmt.Errorf("oidcx: issuer %q is not a realm url", issuer)
	}
	u.Path = "/admin/realms/" + realm
	return u.String(), nil
}

// newKCAdminClient builds the service-account HTTP client. It is the client
// credentials grant on the service's OWN client, so the identity Keycloak sees
// is `service-account-<clientID>` — which is also what its audit log will show
// for these reads.
func newKCAdminClient(ctx context.Context, cfg Config, tokenURL string) *http.Client {
	cc := clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     tokenURL,
	}
	return cc.Client(ctx)
}

// resolveIdentity answers who a subject is right now.
//
// A failed lookup is NOT cached as a denial. Keycloak being unreachable would
// otherwise turn a five-minute outage into five minutes of every machine token
// being refused with no way to tell that apart from a revoked one — and unlike
// the cookie path, there is no last-good copy to fall back on, because the
// token deliberately carries none. So an error denies this request and the next
// one asks again.
func (a *authenticator) resolveIdentity(ctx context.Context, sub string) (Session, bool) {
	if sub == "" || a.kcAdmin == nil {
		return Session{}, false
	}
	a.identities.mu.Lock()
	e, hit := a.identities.entries[sub]
	a.identities.mu.Unlock()
	if hit && time.Now().Before(e.freshTo) {
		return e.session, e.ok
	}

	// singleflight, because a token is usually presented by a reconcile loop:
	// when the entry goes stale, every in-flight request would otherwise ask
	// Keycloak the same question at the same moment.
	v, err, _ := a.identityGroup.Do(sub, func() (any, error) {
		return a.fetchIdentity(ctx, sub)
	})
	if err != nil {
		if a.cfg.Log != nil {
			a.cfg.Log.Warn("identity lookup failed", zap.String("sub", sub), zap.Error(err))
		}
		return Session{}, false
	}
	got := v.(identity)
	a.identities.mu.Lock()
	if a.identities.entries == nil {
		a.identities.entries = map[string]identity{}
	}
	a.identities.entries[sub] = got
	a.identities.mu.Unlock()
	return got.session, got.ok
}

// fetchIdentity is the two calls: the user, then its effective realm roles.
//
// COMPOSITE roles, not the direct mapping — every role a person has here comes
// from a group (`/acme/developer` carries wiki:user and the rest), so the
// direct listing on a user is empty and a service reading it would conclude
// that everybody may do nothing.
func (a *authenticator) fetchIdentity(ctx context.Context, sub string) (identity, error) {
	stale := identity{freshTo: time.Now().Add(identityTTL)}

	var u kcUser
	if err := a.kcAdminGet(ctx, "/users/"+url.PathEscape(sub), &u); err != nil {
		if err == errKCUserNotFound {
			// A deleted account. Cached as a denial — unlike an outage, this
			// answer will not change on its own.
			return stale, nil
		}
		return identity{}, err
	}
	if !u.Enabled || u.Username == "" {
		return stale, nil
	}

	var roles []kcRole
	if err := a.kcAdminGet(ctx, "/users/"+url.PathEscape(sub)+"/role-mappings/realm/composite", &roles); err != nil {
		return identity{}, err
	}
	names := make([]string, 0, len(roles))
	for _, r := range roles {
		names = append(names, r.Name)
	}

	// The account's group memberships, as paths — the same claim a browser
	// session carries. A token session without them would see none of the
	// secrets delegated to the holder's group, which for a bot in /acme/bot
	// is most of them.
	var groups []kcGroup
	if err := a.kcAdminGet(ctx, "/users/"+url.PathEscape(sub)+"/groups", &groups); err != nil {
		return identity{}, err
	}
	paths := make([]string, 0, len(groups))
	for _, g := range groups {
		paths = append(paths, g.Path)
	}

	stale.ok = true
	stale.session = Session{
		V:      sessionVersion,
		Sub:    sub,
		User:   u.Username,
		Name:   strings.TrimSpace(u.FirstName + " " + u.LastName),
		Email:  u.Email,
		Roles:  names,
		Groups: paths,
		// A token session is not a cookie and is never written back to one; Exp
		// is the freshness of THIS answer, so anything reading it sees a window
		// that matches how long the roles beside it are trusted.
		Exp: stale.freshTo.Unix(),
	}
	return stale, nil
}

// errKCUserNotFound distinguishes "no such user" from every other failure. It is
// the one admin-API error with a different meaning: a denial that will stay a
// denial, rather than a question that could not be asked.
var errKCUserNotFound = fmt.Errorf("oidcx: admin api: not found")

func (a *authenticator) kcAdminGet(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.kcAdminURL+path, nil)
	if err != nil {
		return err
	}
	res, err := a.kcAdmin.Do(req)
	if err != nil {
		return fmt.Errorf("oidcx: admin api %s: %w", path, err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return errKCUserNotFound
	case res.StatusCode != http.StatusOK:
		// 403 here means the service account is missing `view-users`, which is
		// a deployment mistake rather than a caller's — say so, because the
		// symptom (every machine token refused) points nowhere near the cause.
		return fmt.Errorf("oidcx: admin api %s: status %d", path, res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}
