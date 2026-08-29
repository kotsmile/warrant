package oidcx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// stubStore is a TokenStore over a map, with a note of what was touched — the
// only observable effect a successful authentication has besides returning a
// session.
type stubStore struct {
	rec     TokenRecord
	err     error
	touched string
}

func (s *stubStore) Lookup(_ context.Context, id string) (TokenRecord, error) {
	if s.err != nil {
		return TokenRecord{}, s.err
	}
	if id != s.rec.ID {
		return TokenRecord{}, ErrNoToken
	}
	return s.rec, nil
}

func (s *stubStore) TouchUsed(_ context.Context, id string, _ time.Time) error {
	s.touched = id
	return nil
}

// fakeKeycloak serves the three admin-API calls resolveIdentity makes.
func fakeKeycloak(t *testing.T, user kcUser, roles []string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/role-mappings/realm/composite"):
			out := make([]kcRole, 0, len(roles))
			for _, n := range roles {
				out = append(out, kcRole{Name: n})
			}
			_ = json.NewEncoder(w).Encode(out)
		case strings.HasSuffix(r.URL.Path, "/groups"):
			_ = json.NewEncoder(w).Encode([]kcGroup{{Name: "bot", Path: "/acme/bot"}})
		case strings.Contains(r.URL.Path, "/users/"):
			if user.Username == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(user)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func tokenAuth(t *testing.T, store TokenStore, kc *httptest.Server) *authenticator {
	t.Helper()
	return &authenticator{
		cfg:        Config{TokenStore: store, TokenPrefix: "lkr"},
		kcAdmin:    kc.Client(),
		kcAdminURL: kc.URL,
	}
}

func TestNewTokenRoundTrips(t *testing.T) {
	// Arrange
	plain, rec, err := NewToken("lkr")
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}

	// Act
	id, secret, ok := splitToken("lkr", plain)

	// Assert
	if !ok {
		t.Fatalf("splitToken refused its own output %q", plain)
	}
	if id != rec.ID {
		t.Errorf("id = %q, want %q", id, rec.ID)
	}
	if secret == "" || strings.Contains(plain, string(rec.Hash)) {
		t.Error("the plaintext must carry the secret and never the hash")
	}
	// Two mints must not collide — the id is a lookup key.
	_, other, err := NewToken("lkr")
	if err != nil || other.ID == rec.ID {
		t.Errorf("two mints shared an id (%v)", err)
	}
}

func TestNewTokenRejectsBadPrefix(t *testing.T) {
	// A prefix containing the separator would make splitToken's arithmetic
	// wrong, which is a token that can never be presented.
	for _, p := range []string{"", "lkr_x"} {
		if _, _, err := NewToken(p); err == nil {
			t.Errorf("NewToken(%q) was accepted", p)
		}
	}
}

func TestSplitTokenShape(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
	}{
		{"wrong prefix", "zip_aa_bb"},
		{"too few parts", "lkr_aa"},
		{"too many parts", "lkr_aa_bb_cc"},
		{"empty id", "lkr__bb"},
		{"empty secret", "lkr_aa_"},
		{"a jwt", "eyJhbGciOiJSUzI1NiJ9.e30.sig"},
	} {
		if _, _, ok := splitToken("lkr", tc.raw); ok {
			t.Errorf("%s: %q was accepted", tc.name, tc.raw)
		}
	}
}

func TestTokenSessionAuthenticates(t *testing.T) {
	// Arrange
	plain, rec, _ := NewToken("lkr")
	rec.Sub = "sub-1"
	store := &stubStore{rec: rec}
	kc := fakeKeycloak(t, kcUser{Username: "bot-keeper", FirstName: "Bot", LastName: "Keeper", Enabled: true},
		[]string{"wiki:user"})
	a := tokenAuth(t, store, kc)

	// Act
	s, ok := a.tokenSession(context.Background(), plain)

	// Assert
	if !ok {
		t.Fatal("a freshly minted token was refused")
	}
	if s.User != "bot-keeper" || s.Sub != "sub-1" {
		t.Errorf("session = %+v, want bot-keeper/sub-1", s)
	}
	if !s.HasRole("wiki:user") {
		// The roles come from the COMPOSITE mapping; reading the direct one
		// would return nothing, since every role here arrives through a group.
		t.Errorf("roles = %v, want the composite realm roles", s.Roles)
	}
	if len(s.Groups) != 1 || s.Groups[0] != "/acme/bot" {
		// A token session resolves group memberships too — a group delegation
		// to a bot's group would otherwise be invisible to the bot.
		t.Errorf("groups = %v, want the account's group paths", s.Groups)
	}
	if store.touched != rec.ID {
		t.Errorf("touched = %q, want the token id", store.touched)
	}
}

func TestTokenSessionRefusals(t *testing.T) {
	plain, rec, _ := NewToken("lkr")
	rec.Sub = "sub-1"
	past := time.Now().Add(-time.Minute)
	live := kcUser{Username: "bot-keeper", Enabled: true}

	for _, tc := range []struct {
		name    string
		present string
		rec     TokenRecord
		user    kcUser
	}{
		{"unknown id", strings.Replace(plain, rec.ID, "00000000deadbeef", 1), rec, live},
		{"wrong secret", plain[:len(plain)-4] + "AAAA", rec, live},
		{"expired", plain, TokenRecord{ID: rec.ID, Hash: rec.Hash, Sub: rec.Sub, ExpiresAt: &past}, live},
		{"disabled account", plain, rec, kcUser{Username: "bot-keeper", Enabled: false}},
		{"deleted account", plain, rec, kcUser{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			store := &stubStore{rec: tc.rec}
			a := tokenAuth(t, store, fakeKeycloak(t, tc.user, []string{"wiki:user"}))

			// Act
			_, ok := a.tokenSession(context.Background(), tc.present)

			// Assert
			if ok {
				t.Fatal("the token was accepted")
			}
			if store.touched != "" {
				t.Errorf("a refused token was marked used (%q)", store.touched)
			}
		})
	}
}

func TestTokenSessionSurvivesKeycloakOutage(t *testing.T) {
	// Arrange — Keycloak answers 500, which must NOT be cached as a denial: a
	// five-minute outage would otherwise look exactly like a revocation.
	plain, rec, _ := NewToken("lkr")
	rec.Sub = "sub-1"
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/composite") {
			_ = json.NewEncoder(w).Encode([]kcRole{{Name: "wiki:user"}})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/groups") {
			_ = json.NewEncoder(w).Encode([]kcGroup{})
			return
		}
		_ = json.NewEncoder(w).Encode(kcUser{Username: "bot-keeper", Enabled: true})
	}))
	defer srv.Close()
	a := tokenAuth(t, &stubStore{rec: rec}, srv)

	// Act
	if _, ok := a.tokenSession(context.Background(), plain); ok {
		t.Fatal("a request during the outage was authenticated")
	}
	_, ok := a.tokenSession(context.Background(), plain)

	// Assert
	if !ok {
		t.Fatal("the next request after the outage was still refused")
	}
}

func TestAdminBase(t *testing.T) {
	got, err := kcAdminBase("https://keycloak.acme.test/realms/acme")
	if err != nil || got != "https://keycloak.acme.test/admin/realms/acme" {
		t.Errorf("kcAdminBase = %q, %v", got, err)
	}
	if _, err := kcAdminBase("https://keycloak.acme.test/not-a-realm"); err == nil {
		t.Error("a non-realm issuer was accepted")
	}
}
