package oidcx

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// The fifth door: a password this SERVICE checks, for one account, out of its
// own configuration.
//
// Every other door ends at Keycloak — a browser session, an access token, an
// offline token, and even a service-issued token, which carries no claims
// precisely so the realm stays the source of truth. This one does not, and that
// is the whole point: it is what opens the console on the day Keycloak is the
// thing that is broken. wiki is the sharpest case — the credentials needed to
// fix Keycloak may well be inside it — but ci and billing get the same door
// rather than a second design, because two ways of being signed in is already
// one more than anybody wants to reason about.
//
// What it costs is a credential that no revocation reaches. Nothing here asks
// the realm anything, so a leaked password stays good until somebody edits the
// secret and restarts the pod. Four things pay that down, and all four are
// deliberate:
//
//   - the roles are CONFIGURED, not looked up, so this account is exactly as
//     capable as the deployment said and never inherits a group's growth;
//   - the session is static and short (adminSessionTTL): there is no refresh
//     token to roll it forward, so a stolen cookie dies within the hour rather
//     than living the full eight;
//   - every attempt is logged, and every failure at Warn — a password spray is
//     the one attack this door invites, and it is invisible unless it is said
//     out loud;
//   - a failing IP is locked out with a growing backoff (see adminGate).
//
// The rate limit is the answer to the shape of the risk, not to its size:
// ci and billing are on the public apex, so the form is reachable from
// anywhere. The passwords are 32+ characters of crypto/rand, which no online
// guessing gets through — what the lockout actually buys is that an attempt to
// try is loud, cheap to refuse, and cannot be used to hammer the process.
//
// Deliberately NOT built: a global, cross-IP limiter. An attacker with a
// rotating source address is the case it would cover, and the only mechanism
// that covers it — slowing or locking everyone once failures pass a threshold —
// hands that same attacker a way to lock the real admin out of the door they
// need in an emergency. An emergency credential that a stranger can disable is
// not one. The Warn line is what makes a spray visible instead.

// AdminConfig is the one account this door opens. An empty Password shuts it,
// and that is both the default and a supported STATE rather than a
// misconfiguration: a deployment whose `<service>-admin` Secret has not been
// created has no admin login, which is what every service had before this
// and what a local dev run still wants.
//
// It carries yaml tags because all three services declare the same block in
// their own config file and a per-service copy of two fields could only drift.
type AdminConfig struct {
	// User is the handle to present. It defaults to `admin` rather than being
	// required, because the password is the secret and a configurable username
	// only adds a second thing to get wrong in an emergency.
	User string `yaml:"user"`
	// Password is the credential itself, arriving as a `${ADMIN_PASSWORD:-}` the
	// process resolved from the environment — never a hash, because there is no
	// store here to protect: the value lives in memory for the life of the pod
	// either way, and a hash in the chart would only mean the operator's copy
	// and the pod's could silently disagree.
	//
	// Its Secret is the one thing in these deployments that is NOT delivered by
	// ESO out of Secret Manager. It is `<service>-admin`, created by hand with
	// kubectl, so the admin password lives in exactly two places — this
	// cluster and ~/.acme/admin.yaml on admin machines — and in particular
	// not in the same store, behind the same reader identity, as every other
	// credential the platform holds. That is ADR 0008's rule applied to the one
	// credential that exists for when the rest of the system is unavailable.
	//
	// Hence the `:-` default: an absent Secret must mean "this door is shut",
	// not a crash-loop, or the hand-made step becomes a way to take a service
	// down by forgetting it.
	Password string `yaml:"password"`
	// Roles is what this account may do, named by the SERVICE rather than
	// inherited from anywhere. This admin is not a member of any Keycloak
	// group, so there is nothing to read — and writing it down is what keeps
	// the account from quietly gaining whatever `/acme/admin` gains.
	//
	// Deliberately NOT a yaml field: a deployment that could widen the
	// account's reach is a deployment where the emergency door is
	// also the privilege-escalation one. The cmd layer names them.
	Roles []string `yaml:"-"`
}

// Enabled reports whether the door is open. Read off the password for the same
// reason OIDCConfig.Enabled is read off the issuer: a separate flag is a second
// fact that can disagree with the first.
func (c AdminConfig) Enabled() bool { return c.Password != "" }

const (
	// adminSessionTTL bounds an admin session. Much shorter than sessionTTL,
	// because the two are not the same promise: a Keycloak session is re-checked
	// against the realm every few minutes and can be ended centrally, and this
	// one can be ended by nothing at all. An hour is the compromise between that
	// and making the emergency worse by logging the operator out mid-repair.
	adminSessionTTL = time.Hour
	// adminFreeAttempts is how many failures an address gets before the backoff
	// starts. Three is room for a typo and a paste that lost a character, and no
	// room for a third guess at a 256-bit password.
	adminFreeAttempts = 3
	// adminBackoffBase and adminBackoffMax bound the lockout: it doubles per
	// failure past the free ones, from 5s to 15m. The cap exists so a locked-out
	// operator has a wait they can sit through rather than one they have to
	// restart the pod to clear.
	adminBackoffBase = 5 * time.Second
	adminBackoffMax  = 15 * time.Minute
	// adminGateTTL is when an idle record is forgotten, so the map holds the
	// addresses that are failing NOW rather than every address that ever did.
	adminGateTTL = time.Hour
	// adminMaxBody bounds the credential post. A username and a password; a
	// request larger than this is not one.
	adminMaxBody = 4 << 10
)

// adminGate is the per-address lockout.
//
// A map under a mutex, swept on write: the population is the addresses that
// have failed in the last hour, which on any of these services is a handful,
// and a background sweeper would be a goroutine to own for no benefit at that
// size.
type adminGate struct {
	mu sync.Mutex
	by map[string]*adminAttempts
}

type adminAttempts struct {
	fails int
	// until is when this address may try again; zero means now.
	until time.Time
	// seen is the last activity, for the sweep.
	seen time.Time
}

// allow reports whether an address may attempt, and how long it must wait if
// not. The wait is returned so the response can say it — a lockout nobody can
// see the end of is indistinguishable from a broken service.
func (g *adminGate) allow(addr string, now time.Time) (time.Duration, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a, ok := g.by[addr]
	if !ok || now.After(a.until) {
		return 0, true
	}
	return a.until.Sub(now), false
}

// fail records a refused attempt and extends the lockout.
func (g *adminGate) fail(addr string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.by == nil {
		g.by = make(map[string]*adminAttempts)
	}
	for k, v := range g.by {
		if now.Sub(v.seen) > adminGateTTL {
			delete(g.by, k)
		}
	}
	a, ok := g.by[addr]
	if !ok {
		a = &adminAttempts{}
		g.by[addr] = a
	}
	a.fails++
	a.seen = now
	if a.fails > adminFreeAttempts {
		wait := adminBackoffBase << min(a.fails-adminFreeAttempts-1, 12)
		if wait > adminBackoffMax || wait <= 0 {
			wait = adminBackoffMax
		}
		a.until = now.Add(wait)
	}
}

// succeed clears an address. A correct password is proof the caller is not the
// thing the lockout is for, so the count goes rather than decaying.
func (g *adminGate) succeed(addr string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.by, addr)
}

// clientAddr is the key the gate counts by: the address chi's RealIP middleware
// resolved, with the port dropped so one client is one key rather than one per
// connection.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// adminLogin is POST /auth/admin: the credential in, a session cookie out.
//
// The checks run in the order that keeps a refused caller from learning
// anything: the lockout first (so a locked address cannot use the endpoint to
// probe at all), then both halves of the credential in constant time, then one
// answer for every way of being wrong. A response that distinguished "no such
// user" from "wrong password" would turn the username into something worth
// guessing, and there is exactly one.
func (a *authenticator) adminLogin(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.Admin.Enabled() {
		http.Error(w, "admin sign-in is not enabled", http.StatusNotFound)
		return
	}
	addr := clientAddr(r)
	now := time.Now()
	if wait, ok := a.gate.allow(addr, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]any{
			"error":       "too many attempts",
			"retry_after": int(wait.Seconds()) + 1,
		})
		return
	}

	var body struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, adminMaxBody)).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	if !a.adminCredentialOK(body.User, body.Password) {
		a.gate.fail(addr, now)
		if a.cfg.Log != nil {
			// Warn, not Info: this is the line a spray shows up as, and the
			// address is the only part worth recording — never the attempt.
			a.cfg.Log.Warn("admin sign-in refused", zap.String("addr", addr))
		}
		writeJSONStatus(w, http.StatusUnauthorized, map[string]any{"error": "wrong username or password"})
		return
	}

	a.gate.succeed(addr)
	if a.cfg.Log != nil {
		a.cfg.Log.Warn("admin sign-in accepted — the local admin password was used",
			zap.String("addr", addr), zap.String("user", a.adminUser()))
	}
	// No refresh token and no FreshUntil: a static session, exactly as a realm
	// that returned none produces. session() serves it until Exp without ever
	// calling Keycloak, which is the property this door exists for.
	a.setSession(w, envelope{Session: a.adminSession(now)})
	w.WriteHeader(http.StatusNoContent)
}

// adminCredentialOK compares both halves in constant time.
//
// The sha256 is not storage and not a KDF — it is how two strings of different
// lengths are compared without the comparison itself timing out the length. A
// KDF would belong here if the password were stored; it is held in memory for
// the life of the process either way, and the value it protects is reachable by
// anything that can read that memory.
//
// Both halves are always compared, and the results combined with a bitwise AND
// rather than `&&`, so a wrong username costs exactly what a wrong password
// does.
func (a *authenticator) adminCredentialOK(user, password string) bool {
	wantUser := sha256.Sum256([]byte(a.adminUser()))
	gotUser := sha256.Sum256([]byte(user))
	wantPass := sha256.Sum256([]byte(a.cfg.Admin.Password))
	gotPass := sha256.Sum256([]byte(password))
	ok := subtle.ConstantTimeCompare(wantUser[:], gotUser[:]) &
		subtle.ConstantTimeCompare(wantPass[:], gotPass[:])
	return ok == 1
}

// adminUser is the configured handle, defaulted here rather than at parse time
// so a config that omits it and one that spells out the default behave the same.
func (a *authenticator) adminUser() string {
	if u := strings.TrimSpace(a.cfg.Admin.User); u != "" {
		return u
	}
	return "admin"
}

// adminSession is the identity an admin sign-in becomes.
//
// Sub is `admin:<user>` rather than empty or a made-up uuid: services key rows
// and audit lines by the session, and the prefix is what makes a row written by
// the local admin account tell you so, in wiki's audit feed and in every log
// line, without anybody having to cross-reference a subject id against a realm
// that does not contain it.
func (a *authenticator) adminSession(now time.Time) Session {
	user := a.adminUser()
	return Session{
		V:     sessionVersion,
		Sub:   "admin:" + user,
		User:  user,
		Name:  "Admin",
		Roles: a.cfg.Admin.Roles,
		Exp:   now.Add(adminSessionTTL).Unix(),
	}
}

// authOptions is what the sign-in page needs to know before it draws itself:
// which doors this deployment actually has. Public and free of anything secret
// — it says a password form exists, never what the password is — because the
// alternative is a page that offers a button that 404s.
type authOptions struct {
	// SSO is whether /auth/login goes anywhere. False on a pass-through dev run.
	SSO bool `json:"sso"`
	// Admin is whether the password form should be drawn.
	Admin bool `json:"admin"`
	// AdminUser is the handle to prefill, so nobody has to guess between `admin`
	// and whatever a deployment renamed it to.
	AdminUser string `json:"admin_user,omitempty"`
}

func (a *authenticator) options(w http.ResponseWriter, _ *http.Request) {
	opts := authOptions{SSO: true, Admin: a.cfg.Admin.Enabled()}
	if opts.Admin {
		opts.AdminUser = a.adminUser()
	}
	writeJSON(w, opts)
}
