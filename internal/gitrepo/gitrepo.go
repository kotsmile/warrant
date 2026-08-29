// Package gitrepo is how warrant writes to the monorepo as bot-warrant.
//
// It keeps ONE working clone on disk, applies whole-file changes to it, commits
// them under warrant's own identity and pushes to main. Everything here exists
// to make that safe when two approvals land at the same second — the case that
// is rare enough to be untested by hand and common enough to happen in
// production.
//
// The write path is Apply, and its two rules are worth reading before changing
// anything:
//
//   - One mutex is held for the whole of Apply, because there is one working
//     tree. Two approvals interleaving `git checkout` / `git commit` in the same
//     directory do not produce two commits — they produce one commit holding
//     half of each. The mutex serialises the TREE, not the repository: a
//     competing push from another warrant replica, or from a person, is still
//     possible and is handled by the retry below.
//
//   - The caller's build function is re-run on every attempt, against a tree
//     freshly reset to origin/<branch>. A rebase cannot resolve a competing
//     write here: warrant rewrites whole part files from a model, so someone
//     else's grant touches the same lines ours does and a rebase conflicts on
//     every one of them. Recomputing IS the merge — the second approval re-reads
//     the first approval's result off disk and adds its own grant on top of it.
//
// The clone itself is gitx's (lib/go/gitx): cloning, refreshing a rotated token
// in the remote URL and resetting the tree to the remote is the same work
// ci and billing do, and warrant has no reason to own a second copy of it.
package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kotsmile/warrant/internal/lib/gitx"
	"go.uber.org/zap"
)

// FileChange is one file a provisioner wants written. Content is the WHOLE new
// file: warrant rewrites a part file from its model rather than patching it,
// which is what makes a recomputed attempt (see Apply) a correct merge instead
// of a second guess at a diff.
type FileChange struct {
	// Path is repo-relative, e.g.
	// admin/argocd/charts/keycloak-realm/parts/10-roles.yaml
	Path string
	// Content replaces the file entirely.
	Content []byte
}

// Config describes the checkout warrant writes through.
type Config struct {
	// URL is the https clone URL WITHOUT credentials — the pair below is
	// spliced in.
	URL string
	// Branch is the branch that is pushed to (main).
	Branch string
	// Username and Password are the git credential, and they are a PAIR rather
	// than a single token on purpose.
	//
	// The shape ci and billing use — `https://oauth2:<token>@host/path` — is
	// a special case of userinfo auth in which the username is the fixed
	// literal `oauth2`. That works for a personal or project access token,
	// where GitLab ignores the username. It does NOT work for a deploy token,
	// which has a username of its own and is refused when anything else is
	// sent. Taking both makes the general case expressible; leaving Username
	// empty defaults it to `oauth2`, so the single-credential shape keeps
	// working unchanged.
	//
	// Neither may ever reach a log line or an error; see redact.
	Username string
	Password string
	// AuthorName / AuthorEmail are the commit identity, passed per command so a
	// machine's global git config cannot rename warrant's commits.
	AuthorName  string
	AuthorEmail string
	// Dir is the checkout directory. It persists across restarts on a PVC.
	Dir string
	// Attempts bounds the sync → build → commit → push cycle. Default 3.
	Attempts int
	Log      *zap.Logger
}

// Repo is the single working clone, plus the lock that keeps it single-writer.
type Repo struct {
	cfg   Config
	clone *gitx.Clone
	log   *zap.Logger

	// mu serialises the working tree for the whole of Apply. See the package doc.
	mu sync.Mutex
}

// backoff is the pause between push attempts. Small on purpose: the loser of a
// race wants to re-read the winner's commit, not to wait out a rate limit.
const backoff = 100 * time.Millisecond

// New validates the configuration and prepares the clone. It touches no
// network: a missing remote is discovered by the first Sync or Apply, where
// there is a request to fail rather than a process to abort.
func New(cfg Config) (*Repo, error) {
	if cfg.URL == "" {
		return nil, errors.New("gitrepo: URL is required")
	}
	if cfg.Dir == "" {
		return nil, errors.New("gitrepo: Dir is required")
	}
	if cfg.Branch == "" {
		cfg.Branch = "main"
	}
	if cfg.AuthorName == "" {
		cfg.AuthorName = "bot-warrant"
	}
	if cfg.AuthorEmail == "" {
		cfg.AuthorEmail = "bot-warrant@acme.test"
	}
	if cfg.Attempts <= 0 {
		cfg.Attempts = 3
	}
	if cfg.Log == nil {
		cfg.Log = zap.NewNop()
	}
	remote, err := remoteURL(cfg.URL, cfg.Username, cfg.Password)
	if err != nil {
		return nil, err
	}
	return &Repo{
		cfg:   cfg,
		clone: gitx.New(cfg.Dir, remote),
		log:   cfg.Log.With(zap.String("branch", cfg.Branch)),
	}, nil
}

// Dir is the checkout a build function reads from.
func (r *Repo) Dir() string { return r.cfg.Dir }

// Sync makes the working tree match origin/<branch> and returns the HEAD sha.
func (r *Repo) Sync(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.syncLocked(ctx)
}

// Apply is the whole write path: sync, build, commit, push — retried as a unit.
//
// build is called with the checkout directory AFTER it has been reset to the
// current origin/<branch>, once per attempt, and returns the complete new
// content of every file it wants written. See the package doc for why it is
// re-run rather than the first result being rebased.
//
// Three outcomes are deliberately not errors or not retried:
//
//   - build returning nothing, or content the tree already has, returns the
//     current HEAD and nil. Re-approving something that is already true is a
//     no-op; making it a failure would teach an operator to ignore failures.
//   - a build error returns immediately, with nothing committed. It is a bug in
//     a provisioner, and running it twice more only writes the bug down twice
//     more.
//   - a change whose path is absolute or climbs out of the tree is refused
//     before ANY file is written. A provisioner is trusted code, but the path is
//     the single field that decides where the bytes land.
func (r *Repo) Apply(ctx context.Context, message string, build func(dir string) ([]FileChange, error)) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New("gitrepo: commit message is required")
	}
	if build == nil {
		return "", errors.New("gitrepo: build function is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var lastErr error
	for attempt := 1; attempt <= r.cfg.Attempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(backoff):
			}
		}
		sha, retry, err := r.attempt(ctx, message, build)
		if err != nil {
			return "", err
		}
		if retry == nil {
			return sha, nil
		}
		lastErr = retry
		r.log.Warn("push rejected, recomputing the change against the new tip",
			zap.Int("attempt", attempt), zap.Int("attempts", r.cfg.Attempts), zap.Error(lastErr))
	}

	// The loop MUST fail when it runs out of attempts. A retry loop that simply
	// ends and reports success means the caller records an approval as applied
	// while main never received the commit — the same shape of bug .argocd-bump
	// guards against in CI, and that a wiki release-2 shipped on 2026-08-04.
	return "", fmt.Errorf("gitrepo: could not push to %s after %d attempts: %w",
		r.cfg.Branch, r.cfg.Attempts, lastErr)
}

// attempt runs one sync → build → commit → push cycle. Exactly one of its three
// results is meaningful: sha for a commit that landed (or a change the tree
// already had), retry for losing the push to somebody else, err for anything a
// second attempt cannot fix.
func (r *Repo) attempt(ctx context.Context, message string, build func(dir string) ([]FileChange, error)) (sha string, retry error, err error) {
	head, err := r.syncLocked(ctx)
	if err != nil {
		// A fetch that failed may be a rotated token or a blip; both are worth
		// one more try, and the last one becomes the reported failure.
		return "", err, nil
	}

	changes, err := build(r.clone.Dir())
	if err != nil {
		return "", nil, fmt.Errorf("build changes: %w", err)
	}
	paths, err := writeChanges(r.clone.Dir(), changes)
	if err != nil {
		return "", nil, err
	}
	if len(paths) == 0 {
		return head, nil, nil
	}

	if _, err := r.git(ctx, append([]string{"add", "--"}, paths...)...); err != nil {
		return "", nil, err
	}
	status, err := r.git(ctx, append([]string{"status", "--porcelain", "--"}, paths...)...)
	if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(status) == "" {
		// The tree already says what the change wanted it to say.
		return head, nil, nil
	}

	// The identity is passed per command rather than written into the clone's
	// config, so warrant's commits are warrant's whatever the machine believes;
	// gpgsign is forced off for the same reason.
	commit := []string{
		"-c", "user.name=" + r.cfg.AuthorName,
		"-c", "user.email=" + r.cfg.AuthorEmail,
		"-c", "commit.gpgsign=false",
		"commit", "-m", message,
	}
	if _, err := r.git(ctx, commit...); err != nil {
		return "", nil, err
	}
	if _, err := r.git(ctx, "push", "origin", "HEAD:refs/heads/"+r.cfg.Branch); err != nil {
		return "", err, nil
	}
	out, err := r.git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(out), nil, nil
}

// syncLocked resets the working tree onto origin/<branch>. The caller holds mu.
func (r *Repo) syncLocked(ctx context.Context) (string, error) {
	if err := r.clone.Ensure(ctx); err != nil {
		return "", r.redact(fmt.Errorf("ensure clone: %w", err))
	}
	if _, err := r.clone.Fetch(ctx); err != nil {
		return "", r.redact(fmt.Errorf("fetch %s: %w", r.cfg.Branch, err))
	}
	// gitx.Fetch resets onto the remote's DEFAULT branch; warrant pushes the
	// branch it was configured with, so the tree is moved onto that one here.
	// clean first: a previous attempt may have left files an unrelated commit
	// does not track.
	if _, err := r.git(ctx, "clean", "-fdq"); err != nil {
		return "", err
	}
	origin := "origin/" + r.cfg.Branch
	if _, err := r.git(ctx, "checkout", "-B", r.cfg.Branch, origin); err != nil {
		return "", err
	}
	if _, err := r.git(ctx, "reset", "--hard", origin); err != nil {
		return "", err
	}
	head, err := r.clone.Head(ctx)
	if err != nil {
		return "", r.redact(err)
	}
	return head, nil
}

// git runs one git command in the clone, with the token scrubbed from whatever
// it fails with.
func (r *Repo) git(ctx context.Context, args ...string) (string, error) {
	out, err := r.clone.Git(ctx, args...)
	return out, r.redact(err)
}

// writeChanges validates every path first, then writes, and returns the paths
// to stage. Validating up front is what keeps a bad third change from leaving
// the first two on disk.
func writeChanges(dir string, changes []FileChange) ([]string, error) {
	paths := make([]string, 0, len(changes))
	for _, c := range changes {
		if err := validPath(c.Path); err != nil {
			return nil, err
		}
		paths = append(paths, filepath.ToSlash(filepath.Clean(c.Path)))
	}
	for i, c := range changes {
		full := filepath.Join(dir, filepath.FromSlash(paths[i]))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, fmt.Errorf("create directory for %s: %w", c.Path, err)
		}
		if err := os.WriteFile(full, c.Content, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", c.Path, err)
		}
	}
	return paths, nil
}

// validPath refuses anything that could write outside the checkout, or into the
// checkout's own git database. filepath.IsLocal is the whole check for the
// first: it rejects an absolute path, a rooted one and any path that climbs out
// with "..".
func validPath(p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("gitrepo: file change with an empty path")
	}
	clean := filepath.Clean(filepath.FromSlash(p))
	if !filepath.IsLocal(clean) {
		return fmt.Errorf("gitrepo: %q is not a repo-relative path", p)
	}
	if first, _, _ := strings.Cut(filepath.ToSlash(clean), "/"); first == ".git" {
		return fmt.Errorf("gitrepo: %q writes into the git database", p)
	}
	return nil
}

// DefaultUsername is the userinfo name used when none is configured — the
// literal GitLab ignores for a personal or project access token, and the shape
// every other service here sends.
const DefaultUsername = "oauth2"

// remoteURL splices the credential into the clone URL as GitLab expects it. A
// non-http remote (a file:// path in tests, a local checkout) is left alone —
// there is nothing there to authenticate against.
//
// Both halves go through url.UserPassword, which ESCAPES them into the
// userinfo. That is not tidiness: a password containing `@` or `/` written in
// raw produces a URL that either fails to parse or points at a different host
// entirely, and the failure would look like a credential problem rather than a
// quoting one.
func remoteURL(raw, username, password string) (string, error) {
	if password == "" {
		return raw, nil
	}
	if username == "" {
		username = DefaultUsername
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("gitrepo: parse repository URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return raw, nil
	}
	u.User = url.UserPassword(username, password)
	return u.String(), nil
}

// credRe matches the userinfo of a URL — the shape the token travels in.
var credRe = regexp.MustCompile(`(?i)(https?://)[^/@\s]*@`)

// redact rebuilds an error without the credential.
//
// git prints the remote it failed against, and warrant's remote carries
// bot-warrant's credential in its userinfo; an error is copied into a request
// log, an audit row and usually a chat message, so neither half may survive the
// trip out of this package. The error chain is deliberately dropped: nothing
// above matches on a git failure, and keeping %w would keep the original text
// reachable through Unwrap.
//
// The USERNAME is scrubbed as well as the password. For `oauth2` that is
// pointless and harmless; for a deploy token, whose username is issued with it
// and is half of the credential, it is the difference between leaking half a
// secret and none of it.
func (r *Repo) redact(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(redact(err.Error(), r.cfg.Username, r.cfg.Password))
}

func redact(msg string, secrets ...string) string {
	for _, secret := range secrets {
		// `oauth2` is the default literal rather than a credential, and
		// blanking it would turn every remote in a message into noise.
		if secret == "" || secret == DefaultUsername {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "***")
		msg = strings.ReplaceAll(msg, url.QueryEscape(secret), "***")
	}
	return credRe.ReplaceAllString(msg, "$1***@")
}
