package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The committed dev config has to parse, or `go run ./cmd/warrant` is broken for
// everybody and nothing says so until somebody tries. It is also the assertion
// that it holds no `${VAR}`: one placeholder in there makes a bare local run
// impossible without a shell full of exports.
func TestRepoConfigParses(t *testing.T) {
	// Arrange
	path := filepath.Join("..", "config.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	// Act
	cfg, err := ParseAndValidate(path)

	// Assert
	if err != nil {
		t.Fatalf("ParseAndValidate(%s): %v", path, err)
	}
	if strings.Contains(string(raw), "${") {
		t.Error("the dev config holds a ${VAR} placeholder — a local run would need it exported")
	}
	if cfg.Server.Address == "" {
		t.Error("no server address")
	}
	// A local run must not be able to commit to the real repository.
	if cfg.Git.Enabled() {
		t.Error("the dev config carries a git credential — an approval here would push to main")
	}
	if cfg.Verify.Interval <= 0 {
		t.Error("the dev config has no verification interval")
	}
}

// The deployed config is the chart's `config:` block, and it has to parse with
// the same code. This is the test that catches a key renamed on one side only —
// which otherwise boots a service with a setting nothing reads.
func TestChartConfigParses(t *testing.T) {
	// Arrange — the values file lives outside this project, so a missing one is
	// skipped rather than failed: the chart is a separate deliverable and this
	// test must not break when it is not checked out.
	path := filepath.Join("..", "..", "..", "admin", "argocd", "warrant", "values.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("the warrant chart is not in this checkout: %v", err)
	}
	block, ok := literalBlock(string(raw), "config: |")
	if !ok {
		t.Fatal("values.yaml has no `config: |` block")
	}
	// Everything the chart substitutes at render time, and every secret it
	// takes from the environment, standing in as itself.
	block = strings.NewReplacer("@@VERSION@@", "test", "@@PG_ADDR@@", "postgres:5432").Replace(block)
	for _, v := range []string{
		"PG_PASSWORD", "OIDC_CLIENT_SECRET", "SESSION_KEY", "GIT_USERNAME", "GIT_PASSWORD",
	} {
		t.Setenv(v, "value-of-"+v)
	}
	written := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(written, []byte(block), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Act
	cfg, err := ParseAndValidate(written)

	// Assert
	if err != nil {
		t.Fatalf("the deployed config does not parse: %v", err)
	}
	if cfg.OIDC.ClientSecret != "value-of-OIDC_CLIENT_SECRET" {
		t.Errorf("the client secret placeholder did not resolve: %q", cfg.OIDC.ClientSecret)
	}
	if !cfg.Git.Enabled() {
		t.Error("the deployed config cannot write — the git credential did not resolve")
	}
	// Readiness is confirmed against Keycloak on the client-credentials grant
	// of warrant's OWN client, so the deployed config needs an issuer and that
	// client's secret — and nothing else. A deployment missing either would
	// report no readiness at all, which is exactly the silence this test is for.
	if cfg.OIDC.Issuer == "" || cfg.OIDC.ClientID == "" || cfg.OIDC.ClientSecret == "" {
		t.Errorf("the deployed config cannot ask Keycloak anything: %+v", cfg.OIDC)
	}
	if cfg.Verify.Interval <= 0 {
		t.Errorf("the deployed config has no verification interval: %v", cfg.Verify.Interval)
	}
	if cfg.Approval.Policy == "" {
		t.Error("the deployed config does not point at the approval map")
	}
}

// literalBlock is `key: |` and the lines indented under it, dedented.
func literalBlock(doc, key string) (string, bool) {
	lines := strings.Split(doc, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == key {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return "", false
	}
	var out []string
	for _, l := range lines[start:] {
		if strings.TrimSpace(l) == "" {
			out = append(out, "")
			continue
		}
		if !strings.HasPrefix(l, "  ") {
			break
		}
		out = append(out, strings.TrimPrefix(l, "  "))
	}
	return strings.Join(out, "\n"), true
}

// A secret reaches the process as a ${VAR} the file resolves, so the
// application itself never reads the environment.
func TestSecretsComeFromThePlaceholders(t *testing.T) {
	// Arrange
	t.Setenv("TEST_GIT_PASSWORD", "glpat-the-token")
	t.Setenv("TEST_SESSION_KEY", "the-session-key")
	path := writeConfig(t, `
server:
  address: ":8080"
postgres:
  addr: localhost:5432
  name: warrant
  user: warrant
  password: pw
  max_conn: 10
oidc:
  issuer: https://keycloak.example/realms/x
  session_key: '${TEST_SESSION_KEY}'
git:
  project: acme/deploy
  password: '${TEST_GIT_PASSWORD}'
`)

	// Act
	cfg, err := ParseAndValidate(path)

	// Assert
	if err != nil {
		t.Fatalf("ParseAndValidate: %v", err)
	}
	if cfg.OIDC.SessionKey != "the-session-key" {
		t.Errorf("session key = %q, want the resolved value", cfg.OIDC.SessionKey)
	}
	if cfg.Git.Password != "glpat-the-token" {
		t.Errorf("git password = %q, want the resolved value", cfg.Git.Password)
	}
	// Nothing set it, so it is the literal GitLab ignores alongside a personal
	// or project access token — the shape ci and billing send.
	if cfg.Git.Username != "oauth2" {
		t.Errorf("git username = %q, want the oauth2 default", cfg.Git.Username)
	}
}

// An unset placeholder must stop the process. The failure it prevents is a
// service that boots with an empty session key or an empty git credential and looks
// healthy until the first request.
func TestUnsetPlaceholderIsFatal(t *testing.T) {
	// Arrange
	path := writeConfig(t, `
server:
  address: ":8080"
postgres:
  addr: localhost:5432
  name: warrant
  user: warrant
  password: '${WARRANT_TEST_NEVER_SET}'
  max_conn: 10
`)

	// Act
	_, err := ParseAndValidate(path)

	// Assert
	if err == nil {
		t.Fatal("an unset ${VAR} was accepted")
	}
	if !strings.Contains(err.Error(), "WARRANT_TEST_NEVER_SET") {
		t.Errorf("error does not name the variable: %v", err)
	}
}

// The admin password is the ONE place the `${VAR:-default}` opt-out is
// used, and empty has a defined meaning: admin sign-in is off.
func TestTheAdminDoorIsShutByAnEmptyPassword(t *testing.T) {
	// Arrange
	path := writeConfig(t, `
server:
  address: ":8080"
postgres:
  addr: localhost:5432
  name: warrant
  user: warrant
  password: pw
  max_conn: 10
oidc:
  admin:
    user: admin
    password: '${WARRANT_TEST_ADMIN_PASSWORD:-}'
`)

	// Act
	cfg, err := ParseAndValidate(path)

	// Assert
	if err != nil {
		t.Fatalf("an unset admin password should be allowed, not fatal: %v", err)
	}
	if cfg.OIDC.Admin.Enabled() {
		t.Error("the admin door is open with no password")
	}
}

// A credential with no repository to push to, a verification interval of zero:
// to watch: both are typos, and both would otherwise fail at the first
// approval rather than at boot.
func TestValidateRefusesAHalfConfiguredDeployment(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"a git credential with no project", `
git:
  password: t
  host: gitlab.com
  project: ""`},
		{"a git credential with no clone dir", `
git:
  password: t
  clone_dir: ""`},
		{"a verification interval of zero", `
verify:
  interval: 0s`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			path := writeConfig(t, `
server:
  address: ":8080"
postgres:
  addr: localhost:5432
  name: warrant
  user: warrant
  password: pw
  max_conn: 10
`+tc.yaml)

			// Act
			_, err := ParseAndValidate(path)

			// Assert
			if err == nil {
				t.Fatal("a half-configured deployment was accepted")
			}
		})
	}
}

// The dev identity has to be stable, privileged AND in a group: warrant resolves
// approvals against the team a subject is in, so a dev session with no groups
// can exercise none of the group-scoped rules.
func TestDefaults(t *testing.T) {
	// Arrange
	path := writeConfig(t, `
server:
  address: ":8080"
postgres:
  addr: localhost:5432
  name: warrant
  user: warrant
  password: pw
  max_conn: 10
`)

	// Act
	cfg, err := ParseAndValidate(path)

	// Assert
	if err != nil {
		t.Fatalf("ParseAndValidate: %v", err)
	}
	if cfg.OIDC.Enabled() {
		t.Error("no issuer, but OIDC reports itself enabled")
	}
	if cfg.OIDC.DevUser != "dev" || len(cfg.OIDC.DevGroups) == 0 {
		t.Errorf("dev identity = %q in %q", cfg.OIDC.DevUser, cfg.OIDC.DevGroups)
	}
	if cfg.Git.Branch != "main" || cfg.Git.Author != "bot-warrant" ||
		cfg.Git.Attempts != 3 || cfg.Git.Username != "oauth2" {
		t.Errorf("git defaults = %+v", cfg.Git)
	}
	if cfg.Verify.Interval != 30*time.Second {
		t.Errorf("verify defaults = %+v", cfg.Verify)
	}
}

// The URLs this package builds carry NO credential at all — gitrepo splices it
// into the userinfo itself, escaped. These two are what a log line, an error
// message and a commit link may repeat.
func TestTheURLsCarryNoCredential(t *testing.T) {
	// Arrange
	g := GitConfig{
		Host: "gitlab.com", Project: "acme/deploy",
		Username: "warrant-deploy", Password: "gldt-secret",
	}

	// Act
	public, web := g.PublicURL(), g.WebURL()

	// Assert
	for _, url := range []string{public, web} {
		for _, secret := range []string{g.Password, g.Username} {
			if strings.Contains(url, secret) {
				t.Errorf("%q leaks the credential", url)
			}
		}
	}
	if public != "https://gitlab.com/acme/deploy.git" {
		t.Errorf("PublicURL = %q", public)
	}
	// The web root, for linking a commit — not the clone URL, which ends .git.
	if web != "https://gitlab.com/acme/deploy" {
		t.Errorf("WebURL = %q", web)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// warrant's own public origin, which the commit trailer links a request by.
//
// Derived from the redirect URL rather than configured again: that is the one
// place the origin is already pinned AND verified by Keycloak, which refuses
// the login outright when it does not match the registered URI.
func TestOIDCBaseURL(t *testing.T) {
	cases := map[string]string{
		"https://warrant.acme.test/auth/callback": "https://warrant.acme.test",
		// Only the scheme and host are taken, so moving the callback path
		// cannot break the links in commits already written.
		"https://warrant.acme.test/somewhere/else": "https://warrant.acme.test",
		"http://localhost:8080/auth/callback":      "http://localhost:8080",
		// No redirect URL — a local run — links to nothing rather than to a
		// laptop.
		"":         "",
		"nonsense": "",
	}

	for in, want := range cases {
		t.Run(in, func(t *testing.T) {
			// Act
			got := OIDCConfig{RedirectURL: in}.BaseURL()

			// Assert
			if got != want {
				t.Errorf("BaseURL(%q) = %q, want %q", in, got, want)
			}
		})
	}
}

// The deployed config must produce a real origin, or every commit warrant writes
// links a reader nowhere.
func TestChartConfigYieldsARequestBaseURL(t *testing.T) {
	// Arrange
	path := filepath.Join("..", "..", "..", "admin", "argocd", "warrant", "values.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("the warrant chart is not in this checkout: %v", err)
	}
	block, ok := literalBlock(string(raw), "config: |")
	if !ok {
		t.Fatal("values.yaml has no `config: |` block")
	}
	block = strings.NewReplacer("@@VERSION@@", "test", "@@PG_ADDR@@", "postgres:5432").Replace(block)
	for _, v := range []string{
		"PG_PASSWORD", "OIDC_CLIENT_SECRET", "SESSION_KEY", "GIT_USERNAME", "GIT_PASSWORD",
	} {
		t.Setenv(v, "value-of-"+v)
	}
	written := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(written, []byte(block), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Act
	cfg, err := ParseAndValidate(written)
	if err != nil {
		t.Fatalf("ParseAndValidate: %v", err)
	}

	// Assert
	if got := cfg.OIDC.BaseURL(); got != "https://warrant.acme.test" {
		t.Errorf("BaseURL = %q, want warrant's public origin", got)
	}
}
