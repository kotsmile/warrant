// Package oidcx gates a devtools service behind Keycloak SSO. It mirrors how
// Grafana is exposed on the public apex (ci.acme.test, billing.acme.test):
// the app itself enforces login, so no VPN/allowlist is needed. An incomplete
// config (no issuer) yields a pass-through Authenticator for local dev.
//
// It lives in lib/go because two services now share it — ci (read-only, the
// session is only a gate) and billing (per-user data, so the session identity is
// the owner of every row). That second use is why Protect puts the session in
// the request context: see UserFrom.
package oidcx

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"
)

// Config is the OIDC wiring, populated from env in main.
type Config struct {
	IssuerURL    string // e.g. https://keycloak.acme.test/realms/acme
	ClientID     string
	ClientSecret string
	RedirectURL  string // fixed callback; if empty it is derived per-request
	SessionKey   string // HMAC key for the session cookie
	// CookiePrefix namespaces the cookies so two devtools apps on sibling hosts
	// never read each other's session. Defaults to "oidcx".
	CookiePrefix string
	// DevUser is the identity handed out by the pass-through authenticator when
	// OIDC is disabled (local dev). Defaults to "dev".
	DevUser string
	// DevRoles is what that identity is allowed to do. A service that gates on a
	// role has to say so, or every dev run is a read-only one — and a developer
	// who cannot press the buttons cannot test them.
	DevRoles []string
	// DevGroups is the group paths that identity belongs to. Roles are only half
	// of who somebody is here: wiki delegates to a group and billing declares
	// its workflows for one, so a dev session with no groups can exercise
	// neither — and the failure looks exactly like a broken grant.
	DevGroups []string
	// BearerClients are the Keycloak clients whose tokens this service accepts
	// on the Authorization header, matched against the token's `azp`.
	//
	// Empty means cookies only, which is what ci and billing want: a browser
	// app with no machine caller has nothing to gain from a second way in. A
	// service that lists clients here is saying "these programs may act as the
	// person who authorised them" — `lai tool wiki` through Keycloak's device
	// grant, and one day ESO through a service account.
	//
	// It is an ALLOWLIST rather than "any token this realm issued" because the
	// realm issues tokens for grafana and argocd too, and a token minted to read
	// a dashboard has no business reading a secret.
	BearerClients []string
	// OfflineClientID opens the third door: OFFLINE tokens on the Authorization
	// header, for the caller that can hold neither a browser session nor a
	// short-lived access token — ESO's webhook provider, presenting the same
	// static string from a reconcile loop for months.
	//
	// An offline token is Keycloak's own long-lived credential: it does not
	// expire while it is used, it is revocable in the admin console, and it dies
	// with the account. The service never trusts it directly — it EXCHANGES it,
	// through the refresh grant against this client, for a fresh access token,
	// and that token is verified and read exactly like any other bearer. So
	// Keycloak stays the source of truth for the whole of the identity: current
	// roles at every exchange, revocation and a disabled account inside one
	// access-token lifetime, and no lifespan configuration touched anywhere.
	//
	// The named client must be the one the offline token was minted through (the
	// refresh grant refuses otherwise) and must be listed in BearerClients — the
	// minted access token carries it as `azp` and goes through the same
	// allowlist. Empty turns the door off, which is the default every service
	// without a machine caller wants.
	OfflineClientID string
	// OfflineClientSecret is the client's secret; empty for a public client.
	OfflineClientSecret string
	// TokenStore opens the FOURTH door: tokens this service issued itself, which
	// people create and destroy in its own UI. Nil turns the door off, and that
	// is the default — a service with no machine caller has nothing to gain from
	// a credential Keycloak did not mint. See token.go for what it costs.
	//
	// It requires a CONFIDENTIAL client (ClientID + ClientSecret) whose service
	// account holds `view-users`: the token carries no claims, so the identity
	// behind it is fetched from Keycloak on every request (cached ~5 min) rather
	// than copied at issue time.
	TokenStore TokenStore
	// TokenPrefix is the first segment of every token this service mints —
	// `lkr` for wiki, and so on. It is what tells one of ours apart from a JWT
	// on the same header, and what makes a leaked token greppable: a string
	// starting `lkr_` in a repository names the system it opens.
	TokenPrefix string
	// Admin opens the FIFTH door: one account whose password this service
	// checks itself, so the console still opens on the day Keycloak is what is
	// broken. An empty Password shuts it, which is the default. See admin.go for
	// what it costs and what pays that down.
	Admin AdminConfig
	Log   *zap.Logger
}

// Session is the authenticated identity carried by the encrypted cookie.
//
// Roles come from the realm roles Keycloak puts in the `roles` claim (see the
// realm's protocolMappers). They are copied into the cookie rather than looked
// up per request — a service that had to call Keycloak on every request would
// be down whenever Keycloak is — but the copy is only trusted for the
// access-token lifespan (envelope.FreshUntil), after which the refresh grant
// re-asks Keycloak and re-mints the cookie. So a role change, a rename or a
// disabled account takes effect within minutes rather than at the next login,
// while an unreachable Keycloak degrades to serving the last verified claims
// until Exp — never to a mid-day mass logout.
type Session struct {
	// V is the layout this cookie was written with. A session from an older
	// layout is refused rather than read with fields it never had: a cookie with
	// no Roles would otherwise decode as "this user has no roles", which is
	// indistinguishable from a real answer and locks people out of everything
	// with no way to tell why. Refusing sends them through login, which mints
	// the current layout.
	V    int    `json:"v"`
	Sub  string `json:"sub"`
	User string `json:"user"`
	// Name and Email are the human half of the identity — what a UI puts next to
	// an avatar. User stays the handle every service already keys and logs on;
	// these two are display only, and either can be empty when the realm holds
	// no such claim, which is why the SPAs fall back rather than render a gap.
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	// Picture is the avatar URL — the realm's `picture` attribute, editable in
	// the Account Console and seeded from Google at link time. Display only,
	// like Name and Email: absent, the SPAs draw initials instead.
	Picture string   `json:"picture,omitempty"`
	Roles   []string `json:"roles,omitempty"`
	// Groups are the Keycloak group paths the account belongs to
	// (/acme/developer), from the `groups` claim — present only where a
	// client carries the group-membership mapper. A missing claim decodes as no
	// groups, which only ever NARROWS what the holder sees (wiki resolves
	// group delegations against it), so an old cookie needs no version bump:
	// the next refresh re-mints it with the claim within one access-token
	// lifespan.
	Groups []string `json:"groups,omitempty"`
	Exp    int64    `json:"exp"`
}

// sessionVersion is bumped whenever the cookie layout changes in a way the app
// relies on. v2 added Name/Email: a v1 cookie would decode as "this user has no
// name", which a sidebar cannot tell apart from a user whose realm entry has
// none. v3 moved the cookie from a signed cleartext Session to an encrypted
// envelope carrying the refresh token — an old cookie already fails decryption,
// but the constant still guards the next in-layout change.
const sessionVersion = 3

// envelope is what the session cookie actually stores: the Session handlers
// read, plus the private half that keeps it live. It is encrypted rather than
// merely signed because RefreshToken is a credential; /auth/me serves the
// Session and never the envelope.
type envelope struct {
	Session Session `json:"s"`
	// RefreshToken is Keycloak's own credential for this login, bound to the
	// realm's SSO session: logout, a disabled account and a revoked session all
	// make the next refresh grant fail, which is what ends this cookie too.
	// Empty means a static session — a realm that returned none — which lives
	// until Exp exactly as every session did before v3.
	RefreshToken string `json:"rt,omitempty"`
	// FreshUntil is when the copied claims stop being trusted and the next
	// request pays a refresh round trip to Keycloak.
	FreshUntil int64 `json:"fu,omitempty"`
}

// HasRole reports whether the session carries one of the named roles. No roles
// named is "any authenticated user".
func (s Session) HasRole(names ...string) bool {
	if len(names) == 0 {
		return true
	}
	for _, want := range names {
		for _, got := range s.Roles {
			if got == want {
				return true
			}
		}
	}
	return false
}

// GroupTree is the session's groups plus every ancestor path of each — what a
// caller is a member of, once "a subgroup is inside its parent" is spelled out.
//
// Keycloak does NOT spell it out: a member of /acme/web/developer has that
// one path in the claim and nothing else (roles inherit down the tree, group
// MEMBERSHIP does not — verified against the live realm). So a grant written
// for /acme/web would miss exactly the people it was written for, and the
// person writing it has no way to tell from the group picker.
//
// Expanding the CALLER's side rather than pattern-matching the grant's is what
// keeps every consumer on exact string equality — wiki matches subjects in
// SQL (`subject = any($1)`), and a prefix test there would be neither indexable
// nor honest about what it means. It also keeps the rule in one place: this
// function is the definition of "inside", for both services.
//
// The root path itself ("/acme") is included; "/" never is.
func (s Session) GroupTree() []string { return ExpandGroups(s.Groups) }

// ExpandGroups is GroupTree's rule, for callers holding paths rather than a
// session (a service resolving an identity out of band).
func ExpandGroups(groups []string) []string {
	out := make([]string, 0, len(groups)*2)
	seen := make(map[string]bool, len(groups)*2)
	add := func(p string) {
		if p == "" || p == "/" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, g := range groups {
		add(g)
		// Walk up: /a/b/c -> /a/b -> /a. A path with no slash is not a group
		// path at all (a handle, say) and is left exactly as it came.
		for i := strings.LastIndex(g, "/"); i > 0; i = strings.LastIndex(g[:i], "/") {
			add(g[:i])
		}
	}
	return out
}

// DisplayName is the name to show, never empty for an authenticated session:
// the realm's full name if it has one, else the handle the session was minted
// with. Both services call this rather than re-deciding the fallback, so the two
// sidebars cannot end up disagreeing about what to call the same person.
func (s Session) DisplayName() string {
	if s.Name != "" {
		return s.Name
	}
	return s.User
}

// Authenticator protects handlers and mounts its own /auth routes.
type Authenticator interface {
	Protect(http.Handler) http.Handler
	Mount(chi.Router)
}

const (
	// sessionTTL is the grace ceiling — how long the last verified claims may
	// keep serving while Keycloak cannot be asked. It rolls forward on every
	// successful refresh, so an active user's session ends when the realm's SSO
	// session does, not a fixed eight hours after login.
	sessionTTL = 8 * time.Hour
	// defaultFreshFor bounds how long copied claims are trusted when a token
	// response does not say (no expires_in): Keycloak's default access-token
	// lifespan.
	defaultFreshFor = 5 * time.Minute
	// refreshRetryBackoff spaces refresh retries while Keycloak is unreachable,
	// so an outage costs one failed round trip per backoff window, not one per
	// request.
	refreshRetryBackoff = 30 * time.Second
)

type ctxKey struct{}

// UserFrom returns the session Protect attached to the request context. Handlers
// behind Protect can rely on ok being true — including under the pass-through,
// which injects Config.DevUser rather than leaving the context empty (a service
// that keys rows by user must not see an empty owner in dev).
func UserFrom(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(ctxKey{}).(Session)
	return s, ok
}

// RequireAnyRole gates a route on the caller holding at least one of the roles.
//
// It is a separate middleware from Protect, and stacked INSIDE it, because the
// two answer different questions: Protect asks who you are and sends you to
// login when the answer is nobody; this asks what you may do and answers 403,
// which no amount of logging in again will change. Sending a viewer to Keycloak
// for pressing Run would be an infinite loop with a friendly face.
//
// It reads the session Protect attached, so a route behind this and not behind
// Protect denies everyone — which is the safe direction for a wiring mistake.
func RequireAnyRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s, ok := UserFrom(r.Context())
			if !ok || !s.HasRole(roles...) {
				http.Error(w, "forbidden: this needs one of "+strings.Join(roles, ", "), http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Middleware builds an Authenticator. Kept as a func returning the interface so
// main can stay agnostic. On an incomplete config it returns a pass-through and
// logs a warning.
func Middleware(ctx context.Context, cfg Config) (Authenticator, error) {
	if cfg.CookiePrefix == "" {
		cfg.CookiePrefix = "oidcx"
	}
	if cfg.DevUser == "" {
		cfg.DevUser = "dev"
	}
	// An empty entry would match a token with no `azp` claim at all, which is
	// exactly the token an allowlist exists to refuse — and it is what a config
	// built with strings.Split on an unset env var hands over.
	cfg.BearerClients = slices.DeleteFunc(slices.Clone(cfg.BearerClients),
		func(s string) bool { return strings.TrimSpace(s) == "" })
	if cfg.IssuerURL == "" || cfg.ClientID == "" {
		if cfg.Log != nil {
			cfg.Log.Warn("OIDC disabled (no issuer/client) — all routes are open; do NOT run like this in prod")
		}
		return passthrough{user: Session{
			V: sessionVersion, Sub: cfg.DevUser, User: cfg.DevUser,
			Roles: cfg.DevRoles, Groups: cfg.DevGroups, Exp: 1<<62 - 1,
		}}, nil
	}
	provider, err := gooidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc provider: %w", err)
	}
	// end_session_endpoint is in the discovery document but not in go-oidc's
	// typed Endpoint; absent just means logout falls back to clearing the
	// cookie only.
	var disco struct {
		EndSession string `json:"end_session_endpoint"`
	}
	_ = provider.Claims(&disco)
	key := []byte(cfg.SessionKey)
	if len(key) == 0 {
		key = randomBytes(32) // sessions won't survive a restart — acceptable single-replica
		if cfg.Log != nil {
			cfg.Log.Warn("session key empty — using an ephemeral key")
		}
	}
	// The admin-API client is a CLIENT-CREDENTIALS grant on the confidential
	// client, so every deployment that has one gets it. It used to be built
	// only when a TokenStore was configured, which conflated two unrelated
	// things — "this service mints machine tokens" and "this service can read
	// the realm directory" — and the cost was warrant's entire autosuggest:
	// warrant has no machine caller and therefore no TokenStore, so kcAdmin was
	// nil, so Directory.Suggest answered empty for every query and every
	// subject picker in that console looked broken rather than unconfigured.
	//
	// A TokenStore still REQUIRES the confidential client, and that stays a
	// hard failure rather than a silently closed door: a wiki that booted
	// without it would refuse every machine token with no hint of why, which
	// looks exactly like every token having been revoked.
	if cfg.TokenStore != nil && cfg.ClientSecret == "" {
		return nil, fmt.Errorf("oidcx: TokenStore needs a confidential client (no ClientSecret)")
	}
	var admin *http.Client
	var adminURL string
	if cfg.ClientSecret != "" {
		if adminURL, err = kcAdminBase(cfg.IssuerURL); err != nil {
			return nil, err
		}
		admin = newKCAdminClient(ctx, cfg, provider.Endpoint().TokenURL)
	}
	return &authenticator{
		cfg:      cfg,
		provider: provider,
		verifier: provider.Verifier(&gooidc.Config{ClientID: cfg.ClientID}),
		// The bearer verifier checks the signature, the issuer and the expiry,
		// and deliberately NOT the audience: Keycloak puts the resource server
		// in `aud` only when a client is configured to, and a device-grant CLI's
		// access token routinely carries `aud: account` instead. The claim that
		// actually says who minted this is `azp`, which bearerSession matches
		// against BearerClients — so the check moves rather than disappearing.
		bearer:     provider.Verifier(&gooidc.Config{SkipClientIDCheck: true}),
		aead:       sessionCipher(key),
		tokenURL:   provider.Endpoint().TokenURL,
		logoutURL:  disco.EndSession,
		kcAdmin:    admin,
		kcAdminURL: adminURL,
	}, nil
}

// sessionCipher derives the cookie cipher from the configured key. AES-GCM
// authenticates as well as encrypts, so the HMAC it replaced is not missed —
// what changed is that the envelope's content (the refresh token above all) is
// no longer readable by whoever holds the cookie bytes.
func sessionCipher(key []byte) cipher.AEAD {
	k := sha256.Sum256(key)
	block, err := aes.NewCipher(k[:])
	if err != nil {
		panic(err) // a 32-byte key cannot be refused
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return aead
}

// passthrough is the dev no-op Authenticator: it authenticates nobody and
// authorises everybody, as one fixed identity.
type passthrough struct{ user Session }

func (p passthrough) Protect(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p.user)))
	})
}

func (p passthrough) Mount(r chi.Router) {
	// /auth/me still answers, so the SPA renders the same in dev as in prod.
	r.Get("/auth/me", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, p.user)
	})
	// The sign-out button exists in dev too; there is nobody to sign out, so it
	// just goes home instead of 404ing.
	r.Get("/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusFound)
	})
	// Both doors are shut in dev because neither is needed — every request is
	// already DevUser. Saying so, rather than 404ing, is what lets the sign-in
	// page render its "this deployment has no way in" state locally instead of
	// only in a broken cluster.
	r.Get("/auth/options", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, authOptions{})
	})
	r.Post("/auth/admin", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "admin sign-in is not enabled", http.StatusNotFound)
	})
}

type authenticator struct {
	cfg      Config
	provider *gooidc.Provider
	verifier *gooidc.IDTokenVerifier
	bearer   *gooidc.IDTokenVerifier
	aead     cipher.AEAD
	// tokenURL is the realm's token endpoint, shared by both refresh paths: the
	// browser session going stale and the offline-token exchange.
	tokenURL string
	// logoutURL is the realm's end-session endpoint, from discovery; logout
	// POSTs the refresh token there so signing out ends the SSO session, not
	// just this app's cookie.
	logoutURL string
	offline   offlineCache
	// refresh collapses concurrent refreshes of the same cookie — an SPA firing
	// five XHRs at once must cost one grant, not five.
	refresh singleflight.Group
	// The service-issued-token half: the admin API client (nil when no
	// TokenStore is configured, which is what turns the door off), the realm's
	// admin root, and the memo of who each subject currently is.
	kcAdmin       *http.Client
	kcAdminURL    string
	identities    identityCache
	identityGroup singleflight.Group
	// gate is the fifth door's per-address lockout — see admin.go.
	gate adminGate
}

func (a *authenticator) cookie(name string) string { return a.cfg.CookiePrefix + "_" + name }

func (a *authenticator) oauth(r *http.Request) *oauth2.Config {
	redirect := a.cfg.RedirectURL
	if redirect == "" {
		redirect = scheme(r) + "://" + r.Host + "/auth/callback"
	}
	return &oauth2.Config{
		ClientID:     a.cfg.ClientID,
		ClientSecret: a.cfg.ClientSecret,
		Endpoint:     a.provider.Endpoint(),
		RedirectURL:  redirect,
		Scopes:       []string{gooidc.ScopeOpenID, "profile", "email"},
	}
}

func (a *authenticator) Mount(r chi.Router) {
	r.Get("/auth/login", a.login)
	r.Get("/auth/callback", a.callback)
	r.Get("/auth/logout", a.logout)
	r.Get("/auth/me", a.me)
	// What the sign-in page draws itself from, and the door it may offer. Both
	// public: one says which doors exist, the other IS a door.
	r.Get("/auth/options", a.options)
	r.Post("/auth/admin", a.adminLogin)
}

// Protect lets a request through when it carries a valid session cookie; else it
// redirects browsers to login and returns 401 to API/XHR callers.
func (a *authenticator) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, ok := a.session(w, r); ok {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, s)))
			return
		}
		if wantsHTML(r) {
			// To the sign-in PAGE, not to Keycloak. The difference is a choice:
			// there are two doors now, and a browser bounced straight through the
			// SSO one can never be offered the other — which is precisely the
			// case the other one exists for. The page then links to
			// /auth/login?return=… itself.
			//
			// Preserve the requested path (e.g. /web-api) so a shared deep-link
			// survives login. URL fragments (#release-50) are client-only and
			// cannot be carried through the server round-trip.
			http.Redirect(w, r, "/login?return="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

// me reports the current identity to the SPA. Public: an unauthenticated caller
// gets 401 rather than a redirect, which is what lets the SPA decide whether to
// render a login prompt.
func (a *authenticator) me(w http.ResponseWriter, r *http.Request) {
	s, ok := a.session(w, r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, s)
}

func (a *authenticator) login(w http.ResponseWriter, r *http.Request) {
	if ret := r.URL.Query().Get("return"); strings.HasPrefix(ret, "/") && !strings.HasPrefix(ret, "//") {
		http.SetCookie(w, &http.Cookie{
			Name: a.cookie("return"), Value: ret, Path: "/", MaxAge: 300,
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
		})
	}
	state := base64.RawURLEncoding.EncodeToString(randomBytes(16))
	http.SetCookie(w, &http.Cookie{
		Name: a.cookie("state"), Value: state, Path: "/", MaxAge: 300,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, a.oauth(r).AuthCodeURL(state), http.StatusFound)
}

func (a *authenticator) callback(w http.ResponseWriter, r *http.Request) {
	st, err := r.Cookie(a.cookie("state"))
	if err != nil || st.Value == "" || st.Value != r.URL.Query().Get("state") {
		http.Error(w, "bad state", http.StatusBadRequest)
		return
	}
	oauth := a.oauth(r)
	tok, err := oauth.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		http.Error(w, "exchange failed", http.StatusBadGateway)
		return
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		http.Error(w, "no id_token", http.StatusBadGateway)
		return
	}
	idToken, err := a.verifier.Verify(r.Context(), rawID)
	if err != nil {
		http.Error(w, "id_token invalid", http.StatusUnauthorized)
		return
	}
	var claims tokenClaims
	_ = idToken.Claims(&claims)
	now := time.Now()
	// tok.Expiry is the access token's expiry — the natural "trust the copy
	// until" horizon; the refresh grant re-verifies everything past it.
	fresh := now.Add(defaultFreshFor)
	if !tok.Expiry.IsZero() {
		fresh = tok.Expiry
	}
	a.setSession(w, envelope{
		Session:      claims.session(now.Add(sessionTTL).Unix()),
		RefreshToken: tok.RefreshToken,
		FreshUntil:   fresh.Unix(),
	})
	http.SetCookie(w, &http.Cookie{Name: a.cookie("state"), Value: "", Path: "/", MaxAge: -1})

	dest := "/"
	if c, err := r.Cookie(a.cookie("return")); err == nil && strings.HasPrefix(c.Value, "/") && !strings.HasPrefix(c.Value, "//") {
		dest = c.Value
		http.SetCookie(w, &http.Cookie{Name: a.cookie("return"), Value: "", Path: "/", MaxAge: -1})
	}
	http.Redirect(w, r, dest, http.StatusFound)
}

// tokenClaims is what a Keycloak token says about who is calling. Both doors
// read it — the browser's id_token at the end of the login dance, and the
// access token a program puts on the Authorization header — so the identity a
// service sees does not depend on how the caller arrived.
type tokenClaims struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	// The display name, in the order Keycloak fills them: `name` is set from
	// the realm's first/last name, so given+family is only reached when a
	// realm omits the composed claim.
	Name              string `json:"name"`
	GivenName         string `json:"given_name"`
	FamilyName        string `json:"family_name"`
	PreferredUsername string `json:"preferred_username"`
	// The avatar URL, mapped from the user's `picture` attribute by the
	// built-in `profile` client scope. Empty for an account with none set.
	Picture string `json:"picture"`
	// Realm roles, put here by the client's `roles` protocolMapper. Keycloak
	// mixes its own defaults (default-roles-*, offline_access) in with ours;
	// nothing filters them, because a role we do not gate on is a string we
	// never compare against.
	Roles []string `json:"roles"`
	// Group paths, put here by a client's group-membership mapper (full path,
	// so they read /acme/developer). Clients without the mapper simply have
	// no claim, and the session carries no groups.
	Groups []string `json:"groups"`
	// Azp is the client the token was minted FOR — the one claim that survives
	// Keycloak's habit of putting `account` in `aud`. It is what BearerClients
	// is matched against.
	Azp string `json:"azp"`
}

func (c tokenClaims) session(exp int64) Session {
	name := c.PreferredUsername
	if name == "" {
		name = c.Email
	}
	display := c.Name
	if display == "" {
		display = strings.TrimSpace(c.GivenName + " " + c.FamilyName)
	}
	return Session{
		V: sessionVersion, Sub: c.Sub, User: name, Roles: c.Roles, Groups: c.Groups,
		Name: display, Email: c.Email, Picture: c.Picture, Exp: exp,
	}
}

// logout ends the identity, not just this app's copy of it. Clearing the cookie
// alone would be theatre: the realm's SSO session survives, so the next request
// would bounce through Keycloak and come back as the same account without a
// password prompt. So the refresh token is POSTed to the end-session endpoint
// first — Keycloak kills the SSO session server-side, no browser round trip, no
// post-logout redirect registration — and the other devtools' cookies die with
// it at their next refresh, within one access-token lifespan.
//
// Best-effort on purpose: an unreachable Keycloak must not pin a user to an
// account they asked to leave, so the cookie is cleared whatever the POST said.
func (a *authenticator) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(a.cookie("session")); err == nil {
		if e, ok := a.openEnvelope(c.Value); ok && e.RefreshToken != "" && a.logoutURL != "" {
			if err := a.endSession(r.Context(), e.RefreshToken); err != nil && a.cfg.Log != nil {
				a.cfg.Log.Warn("keycloak logout failed — cookie cleared anyway", zap.Error(err))
			}
		}
	}
	http.SetCookie(w, &http.Cookie{Name: a.cookie("session"), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true})
	http.Redirect(w, r, "/", http.StatusFound)
}

// endSession is Keycloak's direct logout: the refresh token plus this client's
// credentials, and the realm ends the SSO session the token belongs to.
func (a *authenticator) endSession(ctx context.Context, refreshToken string) error {
	form := url.Values{
		"refresh_token": {refreshToken},
		"client_id":     {a.cfg.ClientID},
	}
	if a.cfg.ClientSecret != "" {
		form.Set("client_secret", a.cfg.ClientSecret)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.logoutURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("end-session endpoint answered %d", resp.StatusCode)
	}
	return nil
}

func (a *authenticator) setSession(w http.ResponseWriter, e envelope) {
	payload, _ := json.Marshal(e)
	nonce := randomBytes(a.aead.NonceSize())
	sealed := a.aead.Seal(nonce, nonce, payload, nil)
	http.SetCookie(w, &http.Cookie{
		Name: a.cookie("session"), Value: base64.RawURLEncoding.EncodeToString(sealed), Path: "/",
		Expires: time.Unix(e.Session.Exp, 0), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

// openEnvelope decrypts and parses the session cookie. GCM authenticates, so a
// tampered, truncated or pre-v3 cookie all fail the same way: no session.
func (a *authenticator) openEnvelope(value string) (envelope, bool) {
	sealed, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(sealed) < a.aead.NonceSize() {
		return envelope{}, false
	}
	payload, err := a.aead.Open(nil, sealed[:a.aead.NonceSize()], sealed[a.aead.NonceSize():], nil)
	if err != nil {
		return envelope{}, false
	}
	var e envelope
	if err := json.Unmarshal(payload, &e); err != nil {
		return envelope{}, false
	}
	return e, true
}

// session is the identity behind a request: the encrypted cookie a browser
// carries, or — for a service that opted in with BearerClients — an access
// token a program presents.
//
// The cookie is tried first and the header is the fallback, not the other way
// round. A browser never sends one, so the order costs nothing there; what it
// buys is that a stale Authorization header left in a shell environment cannot
// silently override the session of somebody who did log in.
//
// It takes the ResponseWriter because a cookie session is no longer immutable:
// claims past their FreshUntil are re-verified against Keycloak and the cookie
// is re-minted in place — see refreshSession.
func (a *authenticator) session(w http.ResponseWriter, r *http.Request) (Session, bool) {
	c, err := r.Cookie(a.cookie("session"))
	if err != nil {
		return a.bearerSession(r)
	}
	e, ok := a.openEnvelope(c.Value)
	if !ok || e.Session.V != sessionVersion || time.Now().Unix() > e.Session.Exp {
		return Session{}, false
	}
	if e.RefreshToken == "" || time.Now().Unix() < e.FreshUntil {
		return e.Session, true
	}
	return a.refreshSession(r.Context(), w, e)
}

// refreshSession re-asks Keycloak about an identity whose copied claims have
// gone stale. Three outcomes, three different answers:
//
//   - Keycloak answers: the cookie is re-minted from the fresh tokens — current
//     roles and name, a rolled-forward Exp, the rotated refresh token if the
//     realm rotates them — and the request proceeds as whoever the account is
//     NOW. This is also where logout-everywhere lands: within one access-token
//     lifespan, not one login.
//   - Keycloak refuses (invalid_grant: logout, a disabled account, a revoked
//     session): the cookie is dead, and the browser goes back through login.
//   - Keycloak is unreachable: the last verified claims keep serving until Exp,
//     with FreshUntil pushed a backoff forward so an outage is one failed round
//     trip per window rather than one per request. This preserves the property
//     the cookie copy has always bought: these services stay up when Keycloak
//     is down.
func (a *authenticator) refreshSession(ctx context.Context, w http.ResponseWriter, e envelope) (Session, bool) {
	digest := sha256.Sum256([]byte(e.RefreshToken))
	// WithoutCancel: the winning request must not fail every coalesced waiter
	// just because its own client hung up.
	v, err, _ := a.refresh.Do(string(digest[:]), func() (any, error) {
		return a.refreshedEnvelope(context.WithoutCancel(ctx), e)
	})
	if err == nil {
		fresh := v.(envelope)
		a.setSession(w, fresh)
		return fresh.Session, true
	}
	if errors.Is(err, errGrantRefused) {
		return Session{}, false
	}
	if a.cfg.Log != nil {
		a.cfg.Log.Warn("session refresh failed, serving stale claims", zap.Error(err))
	}
	e.FreshUntil = time.Now().Add(refreshRetryBackoff).Unix()
	a.setSession(w, e)
	return e.Session, true
}

// refreshedEnvelope runs the refresh grant on the service's own client and
// builds the next envelope from what comes back — after verifying it like any
// other token, because "came over TLS from the token endpoint" is not a
// signature check.
func (a *authenticator) refreshedEnvelope(ctx context.Context, e envelope) (envelope, error) {
	res, err := a.refreshGrant(ctx, e.RefreshToken, a.cfg.ClientID, a.cfg.ClientSecret)
	if err != nil {
		return envelope{}, err
	}
	claims, err := a.freshClaims(ctx, res)
	if err != nil {
		return envelope{}, err
	}
	now := time.Now()
	freshFor := defaultFreshFor
	if res.ExpiresIn > 0 {
		freshFor = time.Duration(res.ExpiresIn) * time.Second
	}
	next := e.RefreshToken
	if res.RefreshToken != "" {
		next = res.RefreshToken
	}
	return envelope{
		Session:      claims.session(now.Add(sessionTTL).Unix()),
		RefreshToken: next,
		FreshUntil:   now.Add(freshFor).Unix(),
	}, nil
}

// freshClaims verifies what the refresh grant returned and reads the identity
// out of it: the id_token against this client's verifier when the realm sent
// one, else the access token against the bearer verifier — no azp allowlist on
// this path, because the service made the grant itself with its own client.
func (a *authenticator) freshClaims(ctx context.Context, res grantResult) (tokenClaims, error) {
	raw, verifier := res.IDToken, a.verifier
	if raw == "" {
		raw, verifier = res.AccessToken, a.bearer
	}
	tok, err := verifier.Verify(ctx, raw)
	if err != nil {
		return tokenClaims{}, err
	}
	var claims tokenClaims
	if err := tok.Claims(&claims); err != nil {
		return tokenClaims{}, err
	}
	return claims, nil
}

// bearerSession authenticates a program.
//
// It exists because a cookie is a browser's credential and there are callers
// that are not browsers: `lai tool wiki` on a laptop, and CI. The token comes
// from Keycloak the same way a person's does — the device grant, so a human
// approves it in a browser and the token IS that human — which is what keeps
// wiki's audit log naming people rather than a shared bot.
//
// Two kinds of token arrive here and both end in the same verification. An
// ACCESS token is checked as it stands; an OFFLINE token (Keycloak stamps them
// `typ: Offline`) is first exchanged for an access token — see offlineSession —
// because an offline token is a standing credential, and the exchange is what
// asks Keycloak whether it still stands.
//
// Three things are checked, and the third is the one worth naming: the
// signature and issuer (the verifier), the expiry (the verifier), and that the
// token was minted for a client this service accepts. Without the last one, any
// token the realm ever issued — grafana's, argocd's — would open this door.
func (a *authenticator) bearerSession(r *http.Request) (Session, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || raw == "" {
		return Session{}, false
	}
	// Ours first, and told apart by shape rather than by trying each in turn: a
	// service-issued token is not a JWT, so handing it to the verifier would
	// only produce a parse error — and a failed verify is indistinguishable in
	// the log from a real forgery attempt.
	if a.looksLikeToken(raw) {
		return a.tokenSession(r.Context(), raw)
	}
	if isOfflineToken(raw) {
		return a.offlineSession(r.Context(), raw)
	}
	if len(a.cfg.BearerClients) == 0 {
		return Session{}, false
	}
	tok, err := a.bearer.Verify(r.Context(), raw)
	if err != nil {
		return Session{}, false
	}
	return a.accessSession(tok)
}

// accessSession is the shared tail of both bearer paths: a VERIFIED access
// token becomes a session when its claims pass the checks no verifier makes —
// which client it was minted for, and whether it names anybody.
func (a *authenticator) accessSession(tok *gooidc.IDToken) (Session, bool) {
	var claims tokenClaims
	if err := tok.Claims(&claims); err != nil {
		return Session{}, false
	}
	if !slices.Contains(a.cfg.BearerClients, claims.Azp) {
		return Session{}, false
	}
	if claims.PreferredUsername == "" && claims.Email == "" {
		// Nothing to key rows or audit lines by. A service that stores per-user
		// data must never see an empty user — see UserFrom.
		return Session{}, false
	}
	return claims.session(tok.Expiry.Unix()), true
}

// isOfflineToken reports whether a bearer credential is an offline token, read
// from the UNVERIFIED `typ` claim. Reading it unverified is fine: the claim
// only routes the token to the right check — the exchange, where Keycloak
// refuses anything forged — it never grants anything by itself.
func isOfflineToken(raw string) bool {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Typ string `json:"typ"`
	}
	return json.Unmarshal(payload, &claims) == nil && claims.Typ == "Offline"
}

// offlineSession turns an offline token into a session by exchanging it, via
// the refresh grant on the configured client, for an access token — which then
// goes through exactly the verification every other bearer gets.
//
// The exchange is the authorisation decision, made by Keycloak: a revoked
// offline session, a disabled account and a deleted user all fail it, and the
// roles on the minted access token are the roles the account holds NOW. The
// session is cached until that access token would expire, so a polling caller
// costs one Keycloak round trip per few minutes, not per request — and a
// revocation takes effect within the same window.
func (a *authenticator) offlineSession(ctx context.Context, raw string) (Session, bool) {
	if a.cfg.OfflineClientID == "" || a.tokenURL == "" {
		return Session{}, false
	}
	key := sha256.Sum256([]byte(raw))
	now := time.Now()
	if s, ok := a.offline.get(key, now); ok {
		return s, true
	}
	access, err := a.exchangeOffline(ctx, raw)
	if err != nil {
		if a.cfg.Log != nil {
			// One line, no token: the difference between "ESO's token was
			// revoked" and "Keycloak is down" is worth being able to read.
			a.cfg.Log.Warn("offline token exchange failed", zap.Error(err))
		}
		return Session{}, false
	}
	tok, err := a.bearer.Verify(ctx, access)
	if err != nil {
		return Session{}, false
	}
	s, ok := a.accessSession(tok)
	if !ok {
		return Session{}, false
	}
	a.offline.put(key, s, now)
	return s, true
}

// exchangeOffline is the offline half of the refresh grant: the offline token
// in, an access token out, on the offline client.
func (a *authenticator) exchangeOffline(ctx context.Context, raw string) (string, error) {
	res, err := a.refreshGrant(ctx, raw, a.cfg.OfflineClientID, a.cfg.OfflineClientSecret)
	if err != nil {
		return "", err
	}
	return res.AccessToken, nil
}

// errGrantRefused marks a refresh grant Keycloak REFUSED — a dead credential —
// as opposed to one it could not answer. The two must not be confused: the
// first kicks a user to login, the second serves them stale.
var errGrantRefused = errors.New("grant refused")

// grantResult is what the token endpoint answers a refresh grant with.
// RefreshToken is present only when the realm rotates them; IDToken only when
// the original grant carried the openid scope.
type grantResult struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

// refreshGrant runs the OAuth2 refresh grant against the realm's token
// endpoint. Any refusal — revoked, disabled, wrong client — comes back wrapping
// errGrantRefused with Keycloak's `error` code and none of the tokens involved;
// a transport failure or a 5xx stays a plain error.
func (a *authenticator) refreshGrant(ctx context.Context, refreshToken, clientID, clientSecret string) (grantResult, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return grantResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return grantResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return grantResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		var ke struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &ke)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return grantResult{}, fmt.Errorf("%w: token endpoint answered %d %s", errGrantRefused, resp.StatusCode, ke.Error)
		}
		return grantResult{}, fmt.Errorf("token endpoint answered %d %s", resp.StatusCode, ke.Error)
	}
	var out grantResult
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return grantResult{}, errors.New("token endpoint answered 200 with no access_token")
	}
	return out, nil
}

// offlineCache holds the sessions minted from offline tokens, keyed by the
// token's digest, each until its access token's expiry. It is a few entries —
// one per machine caller — so eviction is a sweep on write.
type offlineCache struct {
	mu sync.Mutex
	by map[[sha256.Size]byte]Session
}

func (c *offlineCache) get(key [sha256.Size]byte, now time.Time) (Session, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.by[key]
	if !ok || now.Unix() >= s.Exp {
		return Session{}, false
	}
	return s, true
}

func (c *offlineCache) put(key [sha256.Size]byte, s Session, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = make(map[[sha256.Size]byte]Session)
	}
	for k, cached := range c.by {
		if now.Unix() >= cached.Exp {
			delete(c.by, k)
		}
	}
	c.by[key] = s
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func scheme(r *http.Request) string {
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		return p
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONStatus is writeJSON with a status. The admin sign-in answers JSON
// even when it refuses, because the caller is a form in an SPA and a plain-text
// http.Error leaves it with nothing to show but the status code.
func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
