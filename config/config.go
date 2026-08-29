// Package config is warrant's whole configuration surface: one YAML file, no
// environment reading anywhere else in the service.
//
// The rule is devtools/CLAUDE.md's and it is not a default: a service here
// reads `--config <path>` and never calls os.Getenv for a setting of its own.
// Secrets still ARRIVE as environment variables — ESO writes them into a
// Kubernetes Secret, the pod takes them with envFrom — but they reach the
// process through `${VAR}` placeholders that configx substitutes into the raw
// file before it is parsed. So a credential is declared next to the thing that
// needs it, and nothing secret is ever written into a chart.
//
// An unset placeholder is a startup ERROR rather than an empty string, with one
// opt-out (`${VAR:-default}`) used in exactly one place: the admin
// password, where empty has a defined meaning — admin sign-in is off.
//
// The key names here are the deployed ones. They match the `config:` block of
// admin/argocd/warrant/values.yaml field for field, because the two being out of
// step is a service that boots with a setting nothing reads.
package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/kotsmile/warrant/internal/gitrepo"
	"github.com/kotsmile/warrant/internal/lib/configx"
	"github.com/kotsmile/warrant/internal/lib/oidcx"
	"github.com/kotsmile/warrant/internal/lib/pgx"
)

// ParseAndValidate reads one or more comma-separated YAML files, resolves the
// `${VAR}` placeholders, applies Default() and validates the result.
func ParseAndValidate(filename string) (Config, error) {
	cfg, err := configx.ParseAndValidate[Config](filename)
	if err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Config is the deployment.
type Config struct {
	Server   ServerConfig       `yaml:"server" validate:"required"`
	Postgres pgx.PostgresConfig `yaml:"postgres" validate:"required"`
	OIDC     OIDCConfig         `yaml:"oidc"`
	Realm    RealmConfig        `yaml:"realm"`
	ArgoCD   ArgoCDConfig       `yaml:"argocd"`
	Git      GitConfig          `yaml:"git"`
	Verify   VerifyConfig       `yaml:"verify"`
	Approval ApprovalConfig     `yaml:"approval"`
}

// Validate covers what struct tags cannot: rules that span fields.
func (c Config) Validate() error {
	if err := c.Git.Validate(); err != nil {
		return err
	}
	if err := c.Realm.Validate(); err != nil {
		return err
	}
	return c.Verify.Validate()
}

// ServerConfig is the listener and what this build is.
type ServerConfig struct {
	Address string `yaml:"address" validate:"required"`
	// Version is the deployed image tag, surfaced in the UI so a rollout is
	// visibly confirmable. Not a secret and not an env lookup — CI bumps the
	// chart, the chart writes it here.
	Version string `yaml:"version"`
}

func (s *ServerConfig) Default() { s.Address = ":8080" }

// OIDCConfig is the Keycloak gate. An empty Issuer turns authentication off
// entirely, which is the local-dev path: the service then acts as DevUser with
// DevRoles and DevGroups, and still makes every authorisation decision it would
// in production.
type OIDCConfig struct {
	Issuer       string `yaml:"issuer"`
	ClientID     string `yaml:"client_id"`
	ClientSecret string `yaml:"client_secret"`
	RedirectURL  string `yaml:"redirect_url"`
	SessionKey   string `yaml:"session_key"`
	// BearerClients are the Keycloak clients whose access tokens warrant accepts
	// on the Authorization header. Empty is cookies only, which is what warrant
	// wants today: it has no machine caller, and a console whose whole purpose
	// is a two-person decision gains nothing from a second way in.
	BearerClients []string `yaml:"bearer_clients"`
	// Admin is the local admin sign-in: one account whose password warrant checks
	// ITSELF, so the console still opens on the day Keycloak is what is broken.
	//
	// For warrant that is the sharpest case of all — it is the tool you fix
	// Keycloak's group tree with, and a realm that has locked everybody out is
	// exactly the emergency it exists for. An empty password shuts the door,
	// which is what a dev run and the default deployment have. What the account
	// MAY DO is named in cmd/warrant/oidc.go and never here, so a values.yaml
	// cannot widen it.
	Admin oidcx.AdminConfig `yaml:"admin"`
	// DevUser, DevRoles and DevGroups are the identity a run with no issuer
	// acts as. Groups matter as much as roles here: warrant resolves an
	// approval against the team a subject is in, so a dev session with no
	// groups can exercise none of the group-scoped rules — and the failure
	// looks exactly like a policy that refuses everybody.
	DevUser   string   `yaml:"dev_user"`
	DevRoles  []string `yaml:"dev_roles"`
	DevGroups []string `yaml:"dev_groups"`
}

func (o *OIDCConfig) Default() {
	o.DevUser = "dev"
	o.DevRoles = []string{"org:system:admin", "warrant:system:read", "warrant:user:write"}
	o.DevGroups = []string{"/acme/role-admin"}
}

// Enabled reports whether this deployment authenticates. Reading it off the
// issuer rather than a separate flag keeps the two from disagreeing.
func (o OIDCConfig) Enabled() bool { return o.Issuer != "" }

// BaseURL is warrant's own public origin, taken from the redirect URL.
//
// Derived rather than configured separately, and specifically from THIS field,
// because the redirect URL is the one place warrant's public origin is already
// pinned AND verified by something other than us: Keycloak refuses the login
// outright with `invalid_redirect_uri` when it does not match the `warrant`
// client's registered URI. A second `public_url:` setting would be a second
// place to write the same host and a first place for the two to disagree — and
// the symptom would be commit trailers linking to a host nobody serves.
//
// Only the scheme and host are taken, so changing the callback PATH cannot
// break the links.
func (o OIDCConfig) BaseURL() string {
	if o.RedirectURL == "" {
		return ""
	}
	u, err := url.Parse(o.RedirectURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// RealmConfig names the realm this deployment manages: where the parts live in
// the managed repository, and the two facts about the organisation that a role
// or an account cannot be spelled without.
type RealmConfig struct {
	// Dir is the realm directory inside the managed repository — the one
	// holding parts/ and systems.yaml. The example repo in example/ uses the
	// default.
	Dir string `yaml:"dir"`
	// RootGroup is the realm's root group, the path every account is under —
	// "/acme" in the example realm. Every organisation names its own.
	RootGroup string `yaml:"root_group"`
	// MailDomain is the organisation's internal domain: `<nick>@<mail_domain>`
	// is the address a new account is created with, and the join key an IdP
	// brokering flow matches accounts by.
	MailDomain string `yaml:"mail_domain"`
}

func (r *RealmConfig) Default() {
	r.Dir = "realm"
	r.RootGroup = "/acme"
	r.MailDomain = "acme.test"
}

// Validate refuses a root group the role grammar could not parse.
func (r RealmConfig) Validate() error {
	if !strings.HasPrefix(r.RootGroup, "/") || r.RootGroup == "/" {
		return fmt.Errorf("realm: root_group must be a group path like /acme, got %q", r.RootGroup)
	}
	if r.Dir == "" {
		return fmt.Errorf("realm: dir is required")
	}
	if r.MailDomain == "" {
		return fmt.Errorf("realm: mail_domain is required")
	}
	return nil
}

// ArgoCDConfig turns on the one provisioner that writes beyond the realm:
// argocd roles become lines in ArgoCD's policy.csv, and `project.<n>`
// selectors are checked against its AppProject manifest. Off by default — a
// deployment that only manages the Keycloak realm needs none of it.
type ArgoCDConfig struct {
	Enabled bool `yaml:"enabled"`
	// Values is the chart values file holding the policy.csv block, relative to
	// the managed repository. Empty means argocd/values.yaml.
	Values string `yaml:"values"`
	// Projects is the AppProject manifest, same rules. Empty means
	// argocd/projects.yaml.
	Projects string `yaml:"projects"`
}

// GitConfig is the repository warrant WRITES to — the one thing that makes it
// different from the other consoles here.
type GitConfig struct {
	// Host and Project are spelled separately rather than as one URL because
	// the token has to be spliced into the middle of it
	// (https://oauth2:<token>@host/project.git), and a config carrying the
	// assembled string would be a config carrying the credential in a field
	// nobody expects to be secret.
	Host    string `yaml:"host"`
	Project string `yaml:"project"`
	// URL overrides the pair for a remote that is not an HTTPS host/project:
	// a `file:///srv/git/managed.git` on the same machine, or an `ssh://` one
	// that authenticates with a key. Nothing is spliced into it — there is no
	// credential to splice — which is exactly why it is a separate field
	// rather than a third way to spell the same HTTPS URL.
	URL    string `yaml:"url"`
	Branch string `yaml:"branch"`
	// CloneDir is where the working copy lives. An emptyDir in the cluster: the
	// clone is disposable and a restart re-fetches it.
	CloneDir string `yaml:"clone_dir"`
	// Author and Email are the commit identity — bot-warrant, so `git log`
	// distinguishes an approved request from a person's change at a glance.
	Author string `yaml:"author"`
	Email  string `yaml:"email"`
	// Username and Password are bot-warrant's git credential, with write access
	// to the repository.
	//
	// A PAIR, not a single token: `https://oauth2:<token>@…` — what ci and
	// billing send — is a special case where the username is the fixed literal
	// GitLab ignores for a personal or project access token. A DEPLOY token has
	// a username of its own and is refused when anything else is sent. Leaving
	// username empty defaults it to `oauth2`, so the one-credential shape keeps
	// working unchanged.
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// Attempts is how many times a push is retried against a moving main. The
	// discipline is .argocd-bump's, and so is the number.
	Attempts int `yaml:"attempts"`
}

func (g *GitConfig) Default() {
	g.Host = "gitlab.com"
	g.Branch = "main"
	g.CloneDir = "/data/repo"
	g.Author = "bot-warrant"
	g.Email = "bot-warrant@acme.test"
	g.Username = gitrepo.DefaultUsername
	g.Attempts = 3
}

// Enabled reports whether this deployment can write. A run with no way to
// authenticate reads the model, files requests and refuses to APPLY one — which
// is what a laptop pointed at a real repository wants, and is a state to be
// explicit about rather than to discover at the first approval.
//
// A remote given as a URL authenticates by something other than a password —
// the filesystem for `file://`, a key for `ssh://` — so it is writable without
// one.
func (g GitConfig) Enabled() bool { return g.Password != "" || g.URL != "" }

// PublicURL is the remote without the credential — what a log line or an error
// message may carry, and what gitrepo splices the password into.
func (g GitConfig) PublicURL() string {
	if g.URL != "" {
		return g.URL
	}
	return "https://" + g.Host + "/" + g.Project + ".git"
}

// WebURL is the repository as a browser sees it, which is what a commit sha is
// linked against. Not the clone URL: that one ends in `.git` and carries a
// credential. A remote with no web face (a local path) has none, and the commit
// trailer that would link to it is left out.
func (g GitConfig) WebURL() string {
	if g.URL != "" {
		return ""
	}
	return "https://" + g.Host + "/" + g.Project
}

// Validate checks the pieces that only make sense together.
func (g GitConfig) Validate() error {
	if !g.Enabled() {
		return nil
	}
	if g.URL == "" && (g.Host == "" || g.Project == "") {
		return fmt.Errorf("git: host and project are required when a token is set")
	}
	if g.CloneDir == "" {
		return fmt.Errorf("git: clone_dir is required when a token is set")
	}
	if g.Attempts < 1 {
		return fmt.Errorf("git: attempts must be at least 1")
	}
	return nil
}

// VerifyConfig tunes how warrant confirms that an approved change landed.
//
// There is no credential here, and that is the point. warrant asks KEYCLOAK —
// through the client-credentials grant on its own `warrant` client, the same
// service account oidcx reads the user and group directory with — so the only
// thing left to configure is how often to ask.
//
// It replaced an ArgoCD watch, which needed a bot password, the `argocd` client
// secret and the internal Root CA in the image to answer a WEAKER question:
// ArgoCD reports that a manifest synced, and the requester is asking whether
// they have the access. config-cli can go green having applied something other
// than what was expected.
type VerifyConfig struct {
	// Interval is how long an answer is reused before Keycloak is asked again.
	// Answers are fetched on demand and cached for this long rather than swept
	// by a background loop: the bound on how often Keycloak is asked is the
	// same, and a request nobody is looking at is one nobody needs an answer
	// about.
	Interval time.Duration `yaml:"interval"`
}

func (v *VerifyConfig) Default() { v.Interval = 30 * time.Second }

// Validate refuses an interval that would hammer Keycloak on every render.
func (v VerifyConfig) Validate() error {
	if v.Interval <= 0 {
		return fmt.Errorf("verify: interval must be positive")
	}
	return nil
}

// ApprovalConfig points at the approval map.
type ApprovalConfig struct {
	// Policy is the path to the map. Empty falls back to the copy embedded from
	// devtools/warrant/policy.yml — the same document the chart mounts — so a
	// local run needs no file and a deployment whose ConfigMap failed to arrive
	// refuses to boot rather than silently becoming "no rules".
	Policy string `yaml:"policy"`
}

func (a *ApprovalConfig) Default() {}
