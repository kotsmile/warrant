package verify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const clientSecret = "warrant-client-s3cret"

// realm is a stand-in for the Keycloak admin API: it mints service-account
// tokens on the client-credentials grant and answers the four reads warrant
// makes.
type realm struct {
	mu sync.Mutex
	// exchanges counts token mints — what proves the token is cached rather
	// than minted per check.
	exchanges int
	tokens    []string
	form      map[string]string
	// tokenStatus refuses the exchange when set to a non-200.
	tokenStatus int
	// reject makes the admin API answer 401 to a given number of requests, the
	// way an expired or revoked token would.
	reject int
	// adminStatus overrides the admin API's answer entirely.
	adminStatus int

	users  map[string]string   // username -> id
	groups map[string]string   // path -> id
	member map[string][]string // user id -> group paths
	roles  map[string][]string // "<kind>/<id>" -> role names

	// calls records every admin path asked for.
	calls []string
}

func newRealm(t *testing.T) (*realm, string) {
	t.Helper()
	r := &realm{
		form:   map[string]string{},
		users:  map[string]string{"bob": "u-1"},
		groups: map[string]string{"/acme": "g-0", "/acme/web/role-developer": "g-1"},
		member: map[string][]string{},
		roles:  map[string][]string{},
	}
	srv := httptest.NewServer(http.HandlerFunc(r.handle))
	t.Cleanup(srv.Close)
	return r, srv.URL + "/realms/acme"
}

func (r *realm) handle(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.HasSuffix(req.URL.Path, "/protocol/openid-connect/token") {
		_ = req.ParseForm()
		for k := range req.PostForm {
			r.form[k] = req.PostForm.Get(k)
		}
		if r.tokenStatus != 0 && r.tokenStatus != http.StatusOK {
			// A careless upstream quotes what it was sent back at you.
			http.Error(w, "invalid_client for "+req.PostForm.Get("client_secret"), r.tokenStatus)
			return
		}
		r.exchanges++
		tok := "sa-" + string(rune('A'+len(r.tokens)))
		r.tokens = append(r.tokens, tok)
		_, _ = w.Write([]byte(`{"access_token":"` + tok + `","expires_in":300}`))
		return
	}

	path := strings.TrimPrefix(req.URL.Path, "/admin/realms/acme")
	r.calls = append(r.calls, path+queryOf(req))

	if r.reject > 0 {
		r.reject--
		http.Error(w, "expired", http.StatusUnauthorized)
		return
	}
	if r.adminStatus != 0 && r.adminStatus != http.StatusOK {
		http.Error(w, "boom", r.adminStatus)
		return
	}

	switch {
	case strings.HasPrefix(path, "/users") && req.URL.Query().Get("username") != "":
		id, ok := r.users[req.URL.Query().Get("username")]
		if !ok {
			write(w, []any{})
			return
		}
		write(w, []map[string]string{{"id": id, "username": req.URL.Query().Get("username")}})

	case strings.HasPrefix(path, "/group-by-path"):
		id, ok := r.groups[strings.TrimPrefix(path, "/group-by-path")]
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		write(w, map[string]string{"id": id})

	case strings.HasSuffix(path, "/groups"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/users/"), "/groups")
		out := []map[string]string{}
		for _, p := range r.member[id] {
			out = append(out, map[string]string{"path": p})
		}
		write(w, out)

	case strings.Contains(path, "/role-mappings/realm"):
		key := roleKey(path)
		out := []map[string]string{}
		for _, name := range r.roles[key] {
			out = append(out, map[string]string{"name": name})
		}
		write(w, out)

	default:
		http.Error(w, "unhandled "+path, http.StatusNotFound)
	}
}

func queryOf(req *http.Request) string {
	if req.URL.RawQuery == "" {
		return ""
	}
	return "?" + req.URL.RawQuery
}

// roleKey turns /users/u-1/role-mappings/realm/composite into users/u-1.
func roleKey(path string) string {
	trimmed := strings.TrimPrefix(path, "/")
	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (r *realm) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exchanges
}

func (r *realm) sent(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.form[key]
}

func (r *realm) grantUser(id, role string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roles["users/"+id] = append(r.roles["users/"+id], role)
}

func (r *realm) grantGroup(id, role string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roles["groups/"+id] = append(r.roles["groups/"+id], role)
}

func (r *realm) join(userID, path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.member[userID] = append(r.member[userID], path)
}

func newVerifier(t *testing.T, issuer string) *Verifier {
	t.Helper()
	v, err := New(Config{
		Issuer: issuer, ClientID: "warrant", ClientSecret: clientSecret,
		TTL: time.Minute, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return v
}

// The credential is the client-credentials grant on warrant's OWN client — the
// same service account oidcx reads the directory with. No bot password, no
// borrowed client secret.
func TestItAuthenticatesAsItsOwnServiceAccount(t *testing.T) {
	// Arrange
	kc, issuer := newRealm(t)
	kc.grantUser("u-1", "wiki:user:write")
	v := newVerifier(t, issuer)

	// Act
	got := v.Check(context.Background(), Target{
		Kind: KindRole, Role: "wiki:user:write", User: "bob",
	})

	// Assert
	if got.State != StateLive {
		t.Fatalf("state = %s, want live", got.State)
	}
	for key, want := range map[string]string{
		"grant_type":    "client_credentials",
		"client_id":     "warrant",
		"client_secret": clientSecret,
	} {
		if kc.sent(key) != want {
			t.Errorf("token request %s = %q, want %q", key, kc.sent(key), want)
		}
	}
	// No password anywhere: this door has no user behind it.
	if kc.sent("username") != "" || kc.sent("password") != "" {
		t.Error("the exchange sent user credentials — it must be client credentials only")
	}
}

// What each kind of request asks the realm.
func TestCheck(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*realm)
		want  State
		t     Target
	}{
		{
			name:  "a role the account holds",
			setup: func(r *realm) { r.grantUser("u-1", "wiki:user:write") },
			t:     Target{Kind: KindRole, Role: "wiki:user:write", User: "bob"},
			want:  StateLive,
		},
		{
			name: "a role the account does not hold yet",
			t:    Target{Kind: KindRole, Role: "wiki:user:write", User: "bob"},
			want: StatePending,
		},
		{
			name: "a role granted to a group",
			setup: func(r *realm) {
				r.grantGroup("g-1", "argocd:project.web:read")
			},
			t:    Target{Kind: KindRole, Role: "argocd:project.web:read", Group: "/acme/web/role-developer"},
			want: StateLive,
		},
		{
			name: "a membership that appeared",
			setup: func(r *realm) {
				r.join("u-1", "/acme/web/role-developer")
			},
			t:    Target{Kind: KindMembership, User: "bob", Group: "/acme/web/role-developer"},
			want: StateLive,
		},
		{
			name: "a membership that has not",
			t:    Target{Kind: KindMembership, User: "bob", Group: "/acme/web/role-developer"},
			want: StatePending,
		},
		{
			name: "a group that exists",
			t:    Target{Kind: KindGroup, Group: "/acme/web/role-developer"},
			want: StateLive,
		},
		{
			name: "a group that does not",
			t:    Target{Kind: KindGroup, Group: "/acme/web/reviewer"},
			want: StatePending,
		},
		// A revoke waits for the OPPOSITE: the grant being gone.
		{
			name: "a revoke that has landed",
			t:    Target{Kind: KindRole, Role: "wiki:user:write", User: "bob", Absent: true},
			want: StateLive,
		},
		{
			name:  "a revoke that has not",
			setup: func(r *realm) { r.grantUser("u-1", "wiki:user:write") },
			t:     Target{Kind: KindRole, Role: "wiki:user:write", User: "bob", Absent: true},
			want:  StatePending,
		},
		// An account that is not in the realm at all is not an error: it is a
		// grant that has not landed.
		{
			name: "an account the realm does not have",
			t:    Target{Kind: KindRole, Role: "wiki:user:write", User: "nobody"},
			want: StatePending,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			kc, issuer := newRealm(t)
			if tc.setup != nil {
				tc.setup(kc)
			}
			v := newVerifier(t, issuer)

			// Act
			got := v.Check(context.Background(), tc.t)

			// Assert
			if got.State != tc.want {
				t.Errorf("state = %s, want %s (detail %q)", got.State, tc.want, got.Detail)
			}
			if got.At.IsZero() {
				t.Error("no timestamp")
			}
		})
	}
}

// A role that arrives through a GROUP is every bit as real as one granted to
// the account, so the check reads the composite mappings.
func TestARoleInheritedFromAGroupCounts(t *testing.T) {
	// Arrange — the stub serves /role-mappings/realm/composite for the user.
	kc, issuer := newRealm(t)
	kc.grantUser("u-1", "ci:system:read")
	v := newVerifier(t, issuer)

	// Act
	got := v.Check(context.Background(), Target{
		Kind: KindRole, Role: "ci:system:read", User: "bob",
	})

	// Assert
	if got.State != StateLive {
		t.Fatalf("state = %s, want live", got.State)
	}
	kc.mu.Lock()
	defer kc.mu.Unlock()
	var asked string
	for _, c := range kc.calls {
		if strings.Contains(c, "role-mappings") {
			asked = c
		}
	}
	if !strings.HasSuffix(asked, "/composite") {
		t.Errorf("asked %q — the direct mappings miss a role held through a group", asked)
	}
}

// Answers are cached for the TTL, and Forget drops them so a just-approved
// request is re-asked rather than served a "pending" from a moment ago.
func TestAnswersAreCachedUntilForgotten(t *testing.T) {
	// Arrange
	kc, issuer := newRealm(t)
	v := newVerifier(t, issuer)
	target := Target{Kind: KindGroup, Group: "/acme/web/role-developer"}

	// Act
	v.Check(context.Background(), target)
	v.Check(context.Background(), target)
	kc.mu.Lock()
	cached := len(kc.calls)
	kc.mu.Unlock()

	v.Forget()
	v.Check(context.Background(), target)

	// Assert
	if cached != 1 {
		t.Errorf("%d admin calls for two checks, want the answer cached", cached)
	}
	kc.mu.Lock()
	defer kc.mu.Unlock()
	if len(kc.calls) != 2 {
		t.Errorf("%d admin calls after Forget, want the answer re-fetched", len(kc.calls))
	}
}

// The service-account token is cached between checks and re-minted ONCE on a
// 401. A loop would hammer the token endpoint with a bad credential, which is
// how an account gets locked out.
func TestTokenIsCachedAndRenewedOnceOn401(t *testing.T) {
	// Arrange
	kc, issuer := newRealm(t)
	v := newVerifier(t, issuer)
	target := Target{Kind: KindGroup, Group: "/acme/web/role-developer"}
	v.Check(context.Background(), target)
	v.Forget()

	// Act — the next admin call is refused once, then succeeds.
	kc.mu.Lock()
	kc.reject = 1
	kc.mu.Unlock()
	got := v.Check(context.Background(), target)

	// Assert
	if got.State != StateLive {
		t.Fatalf("state = %s, want the retry to succeed (%q)", got.State, got.Detail)
	}
	if kc.count() != 2 {
		t.Errorf("exchanges = %d, want the initial one plus a single re-mint", kc.count())
	}
}

func TestAPermanentlyRefusedTokenStopsAtOneRetry(t *testing.T) {
	// Arrange — every admin call is 401, however fresh the token.
	kc, issuer := newRealm(t)
	kc.reject = 99
	v := newVerifier(t, issuer)

	// Act
	got := v.Check(context.Background(), Target{Kind: KindGroup, Group: "/acme"})

	// Assert
	if got.State != StateUnknown {
		t.Fatalf("state = %s, want unknown", got.State)
	}
	if kc.count() != 2 {
		t.Errorf("exchanges = %d, want the initial one plus a single retry", kc.count())
	}
}

// Keycloak being unreachable is an ANSWER, not a pending grant: showing an
// outage as "not applied yet" has people waiting for something that already
// happened.
func TestFailuresAreUnknownRatherThanPending(t *testing.T) {
	// Arrange
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	kcBroken, brokenIssuer := newRealm(t)
	kcBroken.adminStatus = http.StatusInternalServerError

	kcRefused, refusedIssuer := newRealm(t)
	kcRefused.tokenStatus = http.StatusUnauthorized

	for name, issuer := range map[string]string{
		"unreachable":   deadURL + "/realms/acme",
		"admin api 500": brokenIssuer,
		"token refused": refusedIssuer,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			v := newVerifier(t, issuer)

			// Act
			got := v.Check(context.Background(), Target{Kind: KindGroup, Group: "/acme"})

			// Assert
			if got.State != StateUnknown {
				t.Fatalf("state = %s, want unknown", got.State)
			}
			if got.Detail == "" {
				t.Error("an unknown answer must say why")
			}
			if strings.Contains(got.Detail, clientSecret) {
				t.Errorf("the client secret leaked into the detail: %q", got.Detail)
			}
		})
	}
}

// A deployment with no realm to ask — a laptop — is disabled rather than an
// error, so nothing above needs a second code path for it.
func TestNoIssuerDisablesVerification(t *testing.T) {
	// Arrange, Act
	v, err := New(Config{})

	// Assert
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if v.Enabled() {
		t.Fatal("a verifier with no issuer reports itself enabled")
	}
	got := v.Check(context.Background(), Target{Kind: KindGroup, Group: "/acme"})
	if got.State != StateUnknown {
		t.Errorf("state = %s, want unknown", got.State)
	}
	v.Forget() // must be a harmless no-op
}

// The admin base is DERIVED from the issuer, so login and verification cannot
// end up pointed at different realms.
func TestAdminBase(t *testing.T) {
	cases := map[string]string{
		"https://keycloak.acme.test/realms/acme":  "https://keycloak.acme.test/admin/realms/acme",
		"https://keycloak.acme.test/realms/acme/": "https://keycloak.acme.test/admin/realms/acme",
	}
	for issuer, want := range cases {
		// Act
		got, err := adminBase(issuer)

		// Assert
		if err != nil || got != want {
			t.Errorf("adminBase(%q) = %q, %v — want %q", issuer, got, err, want)
		}
	}
	if _, err := adminBase("https://keycloak.acme.test/not-a-realm"); err == nil {
		t.Error("a url that is not a realm was accepted")
	}
}
