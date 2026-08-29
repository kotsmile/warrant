package oidcx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAdminAuth builds an authenticator with the fifth door open and nothing
// else: adminLogin never touches the provider, so there is none to stand up.
func newAdminAuth(password string, roles ...string) *authenticator {
	return &authenticator{
		cfg: Config{
			CookiePrefix: "wiki",
			Admin:        AdminConfig{Password: password, Roles: roles},
		},
		aead: sessionCipher([]byte("session-key")),
	}
}

// postAdmin presents a credential from an address, the way the SPA's form does.
func postAdmin(a *authenticator, addr, user, password string) *httptest.ResponseRecorder {
	body := strings.NewReader(`{"user":"` + user + `","password":"` + password + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/auth/admin", body)
	req.RemoteAddr = addr + ":54321"
	rec := httptest.NewRecorder()
	a.adminLogin(rec, req)
	return rec
}

func TestAdminLoginMintsSession(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple", "wiki:admin")

	// Act
	rec := postAdmin(a, "10.20.0.5", "admin", "correct-horse-battery-staple")
	got, ok := a.session(httptest.NewRecorder(), cookieRequest(rec, "/"))

	// Assert
	require.Equal(t, http.StatusNoContent, rec.Code)
	require.True(t, ok)
	assert.Equal(t, "admin", got.User)
	assert.Equal(t, "admin:admin", got.Sub)
	assert.Equal(t, []string{"wiki:admin"}, got.Roles)
	assert.True(t, got.HasRole("wiki:admin"))
}

// The session is static: no refresh token, so nothing ever asks Keycloak about
// it — which is the property the door exists for — and it dies within the hour.
func TestAdminSessionIsStaticAndShort(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")
	now := time.Now()

	// Act
	s := a.adminSession(now)

	// Assert
	assert.Equal(t, now.Add(adminSessionTTL).Unix(), s.Exp)
	assert.Less(t, s.Exp, now.Add(sessionTTL).Unix())
}

func TestAdminLoginRefusesWrongPassword(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")

	// Act
	rec := postAdmin(a, "10.20.0.5", "admin", "wrong")

	// Assert
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, rec.Result().Cookies())
}

// A wrong username is refused exactly like a wrong password — same status, same
// body — so the endpoint cannot be used to find out what the account is called.
func TestAdminLoginRefusesWrongUserIdentically(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")

	// Act
	wrongUser := postAdmin(a, "10.20.0.5", "root", "correct-horse-battery-staple")
	wrongPass := postAdmin(a, "10.20.0.6", "admin", "wrong")

	// Assert
	assert.Equal(t, wrongPass.Code, wrongUser.Code)
	assert.Equal(t, wrongPass.Body.String(), wrongUser.Body.String())
}

// An empty password shuts the door, and the endpoint says so rather than
// accepting an empty attempt — which is what a `${VAR}` that resolved to nothing
// would otherwise turn into.
func TestAdminLoginDisabledWithoutPassword(t *testing.T) {
	// Arrange
	a := newAdminAuth("")

	// Act
	rec := postAdmin(a, "10.20.0.5", "admin", "")

	// Assert
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, rec.Result().Cookies())
}

func TestAdminLoginLocksOutAfterFreeAttempts(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")

	// Act — the free attempts are refused without a lockout, the next one arms it
	for range adminFreeAttempts {
		require.Equal(t, http.StatusUnauthorized, postAdmin(a, "203.0.113.7", "admin", "no").Code)
	}
	armed := postAdmin(a, "203.0.113.7", "admin", "no")
	locked := postAdmin(a, "203.0.113.7", "admin", "correct-horse-battery-staple")

	// Assert — even the RIGHT password is refused while the address is locked
	assert.Equal(t, http.StatusUnauthorized, armed.Code)
	assert.Equal(t, http.StatusTooManyRequests, locked.Code)
	assert.NotEmpty(t, locked.Header().Get("Retry-After"))
	assert.Empty(t, locked.Result().Cookies())
}

// The lockout is per address: one attacker must not be able to lock the real
// operator out of the admin door.
func TestAdminLoginLockoutIsPerAddress(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")
	for range adminFreeAttempts + 1 {
		postAdmin(a, "203.0.113.7", "admin", "no")
	}

	// Act
	rec := postAdmin(a, "10.20.0.5", "admin", "correct-horse-battery-staple")

	// Assert
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

// A correct password clears the count rather than decaying it, so a typo does
// not shorten the next emergency.
func TestAdminLoginSuccessClearsTheGate(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")
	for range adminFreeAttempts {
		postAdmin(a, "10.20.0.5", "admin", "no")
	}

	// Act
	require.Equal(t, http.StatusNoContent, postAdmin(a, "10.20.0.5", "admin", "correct-horse-battery-staple").Code)
	for range adminFreeAttempts {
		postAdmin(a, "10.20.0.5", "admin", "no")
	}
	stillFree := postAdmin(a, "10.20.0.5", "admin", "correct-horse-battery-staple")

	// Assert
	assert.Equal(t, http.StatusNoContent, stillFree.Code)
}

func TestAuthOptionsReportsBothDoors(t *testing.T) {
	// Arrange
	a := newAdminAuth("correct-horse-battery-staple")
	rec := httptest.NewRecorder()

	// Act
	a.options(rec, httptest.NewRequest(http.MethodGet, "/auth/options", nil))
	var got authOptions
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))

	// Assert
	assert.True(t, got.SSO)
	assert.True(t, got.Admin)
	assert.Equal(t, "admin", got.AdminUser)
}

func TestAuthOptionsHidesTheAdminDoorWhenShut(t *testing.T) {
	// Arrange
	a := newAdminAuth("")
	rec := httptest.NewRecorder()

	// Act
	a.options(rec, httptest.NewRequest(http.MethodGet, "/auth/options", nil))
	var got authOptions

	// Assert
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.True(t, got.SSO)
	assert.False(t, got.Admin)
	assert.Empty(t, got.AdminUser)
}
