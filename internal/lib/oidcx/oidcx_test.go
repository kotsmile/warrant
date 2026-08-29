package oidcx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAuth builds an authenticator without an OIDC provider: the cookie/session
// half is independent of the issuer, and that half is what both services rely on.
func newAuth(prefix string, key string) *authenticator {
	return &authenticator{cfg: Config{CookiePrefix: prefix}, aead: sessionCipher([]byte(key))}
}

// cookieRequest carries whatever cookies rec set onto a fresh request — the
// browser half of every session round trip below.
func cookieRequest(rec *httptest.ResponseRecorder, target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	return req
}

// A session with no refresh token is the pre-refresh behaviour: static claims,
// no round trip, alive until Exp.
func TestSessionRoundTrip(t *testing.T) {
	// Arrange
	a := newAuth("billing", "secret-key")
	want := Session{
		V: sessionVersion, Sub: "abc", User: "alice", Roles: []string{"billing:admin"},
		Name: "Victor Kotsmile", Email: "alice@web.ai", Exp: time.Now().Add(time.Hour).Unix(),
	}
	rec := httptest.NewRecorder()

	// Act
	a.setSession(rec, envelope{Session: want})
	got, ok := a.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	require.True(t, ok)
	assert.Equal(t, want, got)
}

func TestSessionRejectsAnotherKeysCookie(t *testing.T) {
	// Arrange — a cookie minted with one key, read with another: GCM refuses.
	minter := newAuth("billing", "key-one")
	reader := newAuth("billing", "key-two")
	rec := httptest.NewRecorder()
	minter.setSession(rec, envelope{Session: Session{V: sessionVersion, Sub: "abc", User: "alice", Exp: time.Now().Add(time.Hour).Unix()}})

	// Act
	_, ok := reader.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	assert.False(t, ok)
}

func TestSessionRejectsExpired(t *testing.T) {
	// Arrange
	a := newAuth("billing", "secret-key")
	rec := httptest.NewRecorder()
	a.setSession(rec, envelope{Session: Session{V: sessionVersion, Sub: "abc", User: "alice", Exp: time.Now().Add(-time.Minute).Unix()}})

	// Act
	_, ok := a.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	assert.False(t, ok)
}

// Two devtools apps sit on sibling hosts under acme.test; the prefix is what
// keeps one from reading the other's cookie.
func TestCookiePrefixIsolatesApps(t *testing.T) {
	// Arrange
	ciAuth := newAuth("ci", "same-key")
	billing := newAuth("billing", "same-key")
	rec := httptest.NewRecorder()
	ciAuth.setSession(rec, envelope{Session: Session{V: sessionVersion, Sub: "abc", User: "alice", Exp: time.Now().Add(time.Hour).Unix()}})

	// Act
	_, ok := billing.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	assert.False(t, ok)
}

func TestProtectRejectsAnonymousAPICall(t *testing.T) {
	// Arrange
	a := newAuth("billing", "secret-key")
	h := a.Protect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/api/workflows", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// A browser goes to the sign-in PAGE, not to Keycloak. Bouncing it straight
// through the SSO door would mean the admin one could never be offered —
// which is exactly the door that matters when Keycloak is the thing down.
func TestProtectRedirectsBrowserToTheSignInPage(t *testing.T) {
	// Arrange
	a := newAuth("billing", "secret-key")
	h := a.Protect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/w/123", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/login?return=%2Fw%2F123", rec.Header().Get("Location"))
}

// A subgroup is inside its parent, and Keycloak says so nowhere: the claim
// carries the one path the account is a member of. GroupTree is where that
// becomes true for everything downstream, so a grant on /acme/web reaches
// /acme/web/developer.
func TestGroupTreeAddsEveryAncestor(t *testing.T) {
	// Arrange
	s := Session{Groups: []string{"/acme/web/developer", "/acme/bot"}}

	// Act
	got := s.GroupTree()

	// Assert — the memberships themselves, then what contains them, each once.
	assert.Equal(t, []string{
		"/acme/web/developer", "/acme/web", "/acme", "/acme/bot",
	}, got)
}

// The edges: nothing to expand, a root-level group, and a string that is not a
// path at all — which must survive untouched rather than become "/".
func TestGroupTreeLeavesNonPathsAlone(t *testing.T) {
	assert.Empty(t, Session{}.GroupTree())
	assert.Equal(t, []string{"/acme"}, Session{Groups: []string{"/acme"}}.GroupTree())
	assert.Equal(t, []string{"ivan"}, Session{Groups: []string{"ivan"}}.GroupTree())
	assert.Equal(t, []string{"/acme"}, Session{Groups: []string{"/acme", "/acme"}}.GroupTree())
}

// The pass-through must still yield an identity: billing keys every row by owner,
// and an empty owner in dev would silently write rows nobody can read in prod.
func TestPassthroughInjectsDevUser(t *testing.T) {
	// Arrange
	auth, err := Middleware(t.Context(), Config{DevUser: "alice", DevRoles: []string{"billing:admin"}, Log: nil})
	require.NoError(t, err)
	var got Session
	h := auth.Protect(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = UserFrom(r.Context())
	}))

	// Act
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/workflows", nil))

	// Assert
	assert.Equal(t, "alice", got.Sub)
	assert.Equal(t, "alice", got.User)
	assert.True(t, got.HasRole("billing:admin"), "a dev run must be able to press the buttons it is testing")
}

// A realm with no full name still has to yield something to draw next to an
// avatar; the handle is what every service already calls that person.
func TestDisplayNameFallsBackToTheHandle(t *testing.T) {
	// Arrange
	named := Session{User: "alice", Name: "Victor Kotsmile"}
	bare := Session{User: "alice"}

	// Act & Assert
	assert.Equal(t, "Victor Kotsmile", named.DisplayName())
	assert.Equal(t, "alice", bare.DisplayName())
}

// A cookie minted before Roles existed decodes with none — which is exactly what
// a real viewer looks like. Refusing it sends the user through login, which
// mints one that says what they may do.
func TestSessionRejectsAnOlderLayout(t *testing.T) {
	// Arrange — V left at zero, as a pre-roles cookie would have it.
	a := newAuth("billing", "secret-key")
	rec := httptest.NewRecorder()
	a.setSession(rec, envelope{Session: Session{Sub: "abc", User: "alice", Exp: time.Now().Add(time.Hour).Unix()}})

	// Act
	_, ok := a.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	assert.False(t, ok)
}

// 403 and not a redirect: logging in again cannot grant a role, so bouncing a
// viewer through Keycloak would be a loop that never ends.
func TestRequireAnyRoleAnswers403ForTheWrongRole(t *testing.T) {
	// Arrange
	viewer := Session{V: sessionVersion, Sub: "abc", User: "viewer", Roles: []string{"billing:viewer"}}
	reached := false
	h := RequireAnyRole("billing:admin")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/1/run", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, viewer))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.False(t, reached)
}

func TestRequireAnyRoleLetsTheRoleHolderThrough(t *testing.T) {
	// Arrange
	admin := Session{V: sessionVersion, Sub: "abc", User: "admin", Roles: []string{"billing:admin"}}
	reached := false
	h := RequireAnyRole("billing:admin")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/1/run", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, admin))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, reached)
}

// A route behind RequireAnyRole but NOT behind Protect has no session to read.
// Denying is the safe direction for that wiring mistake.
func TestRequireAnyRoleDeniesWithNoSession(t *testing.T) {
	// Arrange
	h := RequireAnyRole("billing:viewer")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/workflows", nil))

	// Assert
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestPassthroughServesAuthMe(t *testing.T) {
	// Arrange
	auth, err := Middleware(t.Context(), Config{})
	require.NoError(t, err)
	r := chi.NewRouter()
	auth.Mount(r)
	rec := httptest.NewRecorder()

	// Act
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/me", nil))

	// Assert
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"user":"dev"`)
}

// ---- bearer tokens -------------------------------------------------------
//
// The harness verifies a FIXED signature rather than real crypto: what these
// tests are about is the half of the check go-oidc does not do — which client
// minted this, and whether the claims name anybody — and standing up a JWKS to
// re-test the library's signature verification would only test the library.

// staticKeySet accepts one signature and hands back the payload.
type staticKeySet struct{ sig string }

func (k staticKeySet) VerifySignature(_ context.Context, jwt string) ([]byte, error) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 || parts[2] != k.sig {
		return nil, errors.New("bad signature")
	}
	return base64.RawURLEncoding.DecodeString(parts[1])
}

const testIssuer = "https://keycloak.test/realms/acme"

// newBearerAuth builds an authenticator whose bearer door is open to `clients`.
func newBearerAuth(clients ...string) *authenticator {
	return &authenticator{
		cfg:    Config{CookiePrefix: "wiki", BearerClients: clients},
		bearer: gooidc.NewVerifier(testIssuer, staticKeySet{sig: "ok"}, &gooidc.Config{SkipClientIDCheck: true}),
		aead:   sessionCipher([]byte("k")),
	}
}

func bearerRequest(claims map[string]any) *http.Request {
	payload, _ := json.Marshal(claims)
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(payload) + ".ok"
	req := httptest.NewRequest(http.MethodGet, "/api/secrets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func liveClaims(azp string) map[string]any {
	return map[string]any{
		"iss": testIssuer, "sub": "abc", "azp": azp, "exp": time.Now().Add(time.Hour).Unix(),
		"preferred_username": "alice", "email": "alice@web.ai",
		"name": "Victor Kotsmile", "roles": []string{"wiki:admin"},
	}
}

// A token from an accepted client authenticates the PERSON who approved it —
// which is what keeps the audit log naming people rather than a shared bot.
func TestBearerTokenAuthenticatesTheApprovingUser(t *testing.T) {
	// Arrange
	a := newBearerAuth("wiki-cli")

	// Act
	got, ok := a.session(httptest.NewRecorder(), bearerRequest(liveClaims("wiki-cli")))

	// Assert
	require.True(t, ok)
	assert.Equal(t, "alice", got.User)
	assert.True(t, got.HasRole("wiki:admin"))
	assert.Equal(t, sessionVersion, got.V)
}

// The realm issues tokens for grafana and argocd too. A token minted to read a
// dashboard has no business reading a secret, and `aud` does not say so —
// which is the whole reason the check is on `azp`.
func TestBearerTokenFromAnotherClientIsRefused(t *testing.T) {
	a := newBearerAuth("wiki-cli")

	_, ok := a.session(httptest.NewRecorder(), bearerRequest(liveClaims("grafana")))

	assert.False(t, ok)
}

// A service that did not opt in has no second door at all.
func TestBearerIsOffWhenNoClientIsListed(t *testing.T) {
	a := newBearerAuth()

	_, ok := a.session(httptest.NewRecorder(), bearerRequest(liveClaims("wiki-cli")))

	assert.False(t, ok)
}

// An expired token is refused — the verifier's job, asserted here because it is
// the one check nobody would notice was missing until it mattered.
func TestBearerTokenExpiryIsEnforced(t *testing.T) {
	a := newBearerAuth("wiki-cli")
	claims := liveClaims("wiki-cli")
	claims["exp"] = time.Now().Add(-time.Minute).Unix()

	_, ok := a.session(httptest.NewRecorder(), bearerRequest(claims))

	assert.False(t, ok)
}

// Nothing to key a delegation or an audit line by. A service that stores
// per-user data must never see an empty user.
func TestBearerTokenWithoutAnIdentityIsRefused(t *testing.T) {
	a := newBearerAuth("wiki-cli")
	claims := liveClaims("wiki-cli")
	delete(claims, "preferred_username")
	delete(claims, "email")

	_, ok := a.session(httptest.NewRecorder(), bearerRequest(claims))

	assert.False(t, ok)
}

// ---- offline tokens ------------------------------------------------------
//
// The static credential a machine caller holds is an OFFLINE token, and the
// service never trusts it directly: it exchanges it at the realm's token
// endpoint for an access token and verifies THAT. These tests stub the token
// endpoint; the verification of what it returns is the same staticKeySet
// harness the bearer tests use.

// offlineToken is a JWT whose unverified `typ` claim routes it to the exchange.
// The signature is never checked locally — Keycloak is who refuses a forgery,
// which here is the stub.
func offlineToken() string {
	payload, _ := json.Marshal(map[string]any{"typ": "Offline", "sub": "abc"})
	return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS512"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(payload) + ".whatever"
}

// accessTokenFor mints the access token the stub endpoint answers with, in the
// same shape bearerRequest builds: verifiable by staticKeySet.
func accessTokenFor(claims map[string]any) string {
	payload, _ := json.Marshal(claims)
	return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(payload) + ".ok"
}

// newOfflineAuth builds an authenticator whose token endpoint is the given
// stub, accepting access tokens minted for `client`.
func newOfflineAuth(tokenURL, client string) *authenticator {
	return &authenticator{
		cfg: Config{
			CookiePrefix: "wiki", BearerClients: []string{client},
			OfflineClientID: client,
		},
		bearer:   gooidc.NewVerifier(testIssuer, staticKeySet{sig: "ok"}, &gooidc.Config{SkipClientIDCheck: true}),
		aead:     sessionCipher([]byte("k")),
		tokenURL: tokenURL,
	}
}

func offlineRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/secrets/x/value", nil)
	req.Header.Set("Authorization", "Bearer "+offlineToken())
	return req
}

// The exchange is the authorisation decision: Keycloak answers with an access
// token carrying the account's CURRENT roles, and the session is that token's.
func TestOfflineTokenIsExchangedForASession(t *testing.T) {
	// Arrange
	var gotGrant, gotClient string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotGrant, gotClient = r.Form.Get("grant_type"), r.Form.Get("client_id")
		writeJSON(w, map[string]string{"access_token": accessTokenFor(map[string]any{
			"iss": testIssuer, "sub": "abc", "azp": "wiki-oauth",
			"exp":                time.Now().Add(time.Minute).Unix(),
			"preferred_username": "bot-keeper", "roles": []string{"wiki:user"},
		})})
	}))
	defer srv.Close()
	a := newOfflineAuth(srv.URL, "wiki-oauth")

	// Act
	got, ok := a.session(httptest.NewRecorder(), offlineRequest())

	// Assert
	require.True(t, ok)
	assert.Equal(t, "refresh_token", gotGrant)
	assert.Equal(t, "wiki-oauth", gotClient)
	assert.Equal(t, "bot-keeper", got.User)
	assert.True(t, got.HasRole("wiki:user"))
	assert.False(t, got.HasRole("wiki:admin"), "the session holds what Keycloak granted, nothing more")
}

// One exchange per access-token lifetime, not per request: the second call is
// served from the cache, which is what makes a polling controller cheap.
func TestOfflineExchangeIsCached(t *testing.T) {
	// Arrange
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		writeJSON(w, map[string]string{"access_token": accessTokenFor(map[string]any{
			"iss": testIssuer, "sub": "abc", "azp": "wiki-oauth",
			"exp": time.Now().Add(time.Minute).Unix(), "preferred_username": "bot-keeper",
		})})
	}))
	defer srv.Close()
	a := newOfflineAuth(srv.URL, "wiki-oauth")

	// Act
	_, first := a.session(httptest.NewRecorder(), offlineRequest())
	_, second := a.session(httptest.NewRecorder(), offlineRequest())

	// Assert
	require.True(t, first)
	require.True(t, second)
	assert.Equal(t, 1, calls)
}

// A revoked offline session, a disabled account and a deleted user all look
// the same here: Keycloak refuses the grant, so there is no session.
func TestRevokedOfflineTokenIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
	}))
	defer srv.Close()
	a := newOfflineAuth(srv.URL, "wiki-oauth")

	_, ok := a.session(httptest.NewRecorder(), offlineRequest())

	assert.False(t, ok)
}

// A service that did not opt in has no exchange to make — an offline token is
// just an unverifiable bearer there.
func TestOfflineDoorIsOffWithoutAClient(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	a := newOfflineAuth(srv.URL, "wiki-oauth")
	a.cfg.OfflineClientID = ""

	_, ok := a.session(httptest.NewRecorder(), offlineRequest())

	assert.False(t, ok)
	assert.Zero(t, calls, "no client configured must mean no call made")
}

// A browser's cookie wins over a header, so a stale token left in a shell
// environment cannot quietly take over the session of somebody who logged in.
func TestCookieBeatsBearer(t *testing.T) {
	// Arrange
	a := newBearerAuth("wiki-cli")
	rec := httptest.NewRecorder()
	a.setSession(rec, envelope{Session: Session{V: sessionVersion, User: "ivan", Exp: time.Now().Add(time.Hour).Unix()}})
	req := bearerRequest(liveClaims("wiki-cli"))
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}

	// Act
	got, ok := a.session(httptest.NewRecorder(), req)

	// Assert
	require.True(t, ok)
	assert.Equal(t, "ivan", got.User)
}

// ---- live sessions (refresh) ---------------------------------------------
//
// Past FreshUntil the cookie's claims are re-verified through the refresh
// grant on the service's own client. These tests stub the token endpoint the
// same way the offline ones do; what they are about is the three outcomes —
// refreshed, refused, unreachable — and that fresh claims cost no round trip.

// newRefreshAuth builds an authenticator whose token endpoint is the stub.
// There is no id_token verifier (that needs a live provider), so the stub
// answers with an access token only and freshClaims takes its fallback path.
func newRefreshAuth(tokenURL string) *authenticator {
	return &authenticator{
		cfg:      Config{CookiePrefix: "billing", ClientID: "billing"},
		bearer:   gooidc.NewVerifier(testIssuer, staticKeySet{sig: "ok"}, &gooidc.Config{SkipClientIDCheck: true}),
		aead:     sessionCipher([]byte("k")),
		tokenURL: tokenURL,
	}
}

// staleCookie mints a cookie whose claims are past their FreshUntil but whose
// session is still within its grace ceiling.
func staleCookie(a *authenticator, refreshToken string) *http.Request {
	rec := httptest.NewRecorder()
	a.setSession(rec, envelope{
		Session: Session{
			V: sessionVersion, Sub: "abc", User: "alice",
			Roles: []string{"billing:viewer"}, Exp: time.Now().Add(time.Hour).Unix(),
		},
		RefreshToken: refreshToken,
		FreshUntil:   time.Now().Add(-time.Minute).Unix(),
	})
	return cookieRequest(rec, "/api/workflows")
}

// sessionCookie digs the re-minted envelope out of the response.
func sessionCookie(t *testing.T, a *authenticator, rec *httptest.ResponseRecorder) envelope {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == a.cookie("session") {
			e, ok := a.openEnvelope(c.Value)
			require.True(t, ok, "the re-minted cookie must decrypt")
			return e
		}
	}
	t.Fatal("no session cookie was set")
	return envelope{}
}

// Fresh claims are served from the cookie alone — the whole point of the copy.
func TestFreshClaimsCostNoRoundTrip(t *testing.T) {
	// Arrange
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	a := newRefreshAuth(srv.URL)
	rec := httptest.NewRecorder()
	a.setSession(rec, envelope{
		Session:      Session{V: sessionVersion, User: "alice", Exp: time.Now().Add(time.Hour).Unix()},
		RefreshToken: "rt-1",
		FreshUntil:   time.Now().Add(time.Minute).Unix(),
	})

	// Act
	_, ok := a.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	require.True(t, ok)
	assert.Zero(t, calls)
}

// Stale claims are re-asked: the session comes back as whoever the account is
// NOW — new roles — and the cookie is re-minted with the rotated refresh token,
// the answer's freshness window and a rolled-forward Exp.
func TestStaleClaimsAreRefreshed(t *testing.T) {
	// Arrange
	var gotGrant, gotClient, gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotGrant, gotClient, gotToken = r.Form.Get("grant_type"), r.Form.Get("client_id"), r.Form.Get("refresh_token")
		writeJSON(w, map[string]any{
			"access_token": accessTokenFor(map[string]any{
				"iss": testIssuer, "sub": "abc", "azp": "billing",
				"exp":                time.Now().Add(time.Minute).Unix(),
				"preferred_username": "alice", "roles": []string{"billing:admin"},
			}),
			"refresh_token": "rt-2",
			"expires_in":    60,
		})
	}))
	defer srv.Close()
	a := newRefreshAuth(srv.URL)
	rec := httptest.NewRecorder()

	// Act
	got, ok := a.session(rec, staleCookie(a, "rt-1"))

	// Assert
	require.True(t, ok)
	assert.Equal(t, "refresh_token", gotGrant)
	assert.Equal(t, "billing", gotClient)
	assert.Equal(t, "rt-1", gotToken)
	assert.True(t, got.HasRole("billing:admin"), "the session holds what Keycloak says NOW")
	assert.False(t, got.HasRole("billing:viewer"), "a role taken away is gone, not remembered")
	e := sessionCookie(t, a, rec)
	assert.Equal(t, "rt-2", e.RefreshToken, "a rotated refresh token replaces the spent one")
	assert.InDelta(t, time.Now().Add(time.Minute).Unix(), e.FreshUntil, 5)
	assert.InDelta(t, time.Now().Add(sessionTTL).Unix(), e.Session.Exp, 5, "the grace ceiling rolls forward")
}

// Keycloak saying no — logout, a disabled account, a revoked session — ends the
// cookie: the browser goes back through login.
func TestRefusedRefreshEndsTheSession(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
	}))
	defer srv.Close()
	a := newRefreshAuth(srv.URL)

	// Act
	_, ok := a.session(httptest.NewRecorder(), staleCookie(a, "rt-1"))

	// Assert
	assert.False(t, ok)
}

// Signing out must end the identity at the realm, not just here: with the SSO
// session alive, the next login round trip would silently return the same
// account. The refresh token goes to the end-session endpoint, and the cookie
// dies whatever that endpoint says.
func TestLogoutEndsTheKeycloakSession(t *testing.T) {
	// Arrange
	var gotToken, gotClient string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotToken, gotClient = r.Form.Get("refresh_token"), r.Form.Get("client_id")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	a := newRefreshAuth(srv.URL)
	a.logoutURL = srv.URL
	rec := httptest.NewRecorder()

	// Act
	a.logout(rec, staleCookie(a, "rt-1"))

	// Assert
	assert.Equal(t, "rt-1", gotToken)
	assert.Equal(t, "billing", gotClient)
	assert.Equal(t, http.StatusFound, rec.Code)
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == a.cookie("session") && c.MaxAge < 0 {
			cleared = true
		}
	}
	assert.True(t, cleared, "the cookie is cleared in the same response")
}

// Keycloak being unreachable is not a verdict on the user: the last verified
// claims keep serving, and the retry is pushed a backoff forward so the outage
// costs one failed round trip per window, not one per request.
func TestUnreachableKeycloakServesStaleClaims(t *testing.T) {
	// Arrange — a token endpoint that is down.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close()
	a := newRefreshAuth(srv.URL)
	rec := httptest.NewRecorder()

	// Act
	got, ok := a.session(rec, staleCookie(a, "rt-1"))

	// Assert
	require.True(t, ok)
	assert.Equal(t, "alice", got.User)
	assert.True(t, got.HasRole("billing:viewer"), "stale claims are the last verified ones, unchanged")
	e := sessionCookie(t, a, rec)
	assert.Equal(t, "rt-1", e.RefreshToken)
	assert.Greater(t, e.FreshUntil, time.Now().Unix(), "the retry is deferred, not repeated per request")
}
