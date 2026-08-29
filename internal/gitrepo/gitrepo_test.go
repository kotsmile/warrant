package gitrepo

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The tests run against a real git: a bare repo in t.TempDir() reached over
// file://, which is the only way to prove the retry loop resolves a genuine
// non-fast-forward push rather than a mock of one. No network is touched.

const part = "admin/argocd/charts/keycloak-realm/parts/10-roles.yaml"

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newBare creates an empty upstream with one commit on main, and returns its
// file:// URL and its path.
func newBare(t *testing.T) (url, bare string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	// A hermetic git: a developer's global config (gpg signing, hooks, a
	// different default branch) must not decide whether these tests pass.
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(t.TempDir(), "gitconfig"))

	bare = filepath.Join(t.TempDir(), "upstream.git")
	git(t, ".", "init", "--bare", "-b", "main", bare)
	url = "file://" + bare

	seed := filepath.Join(t.TempDir(), "seed")
	git(t, ".", "clone", url, seed)
	writeFile(t, filepath.Join(seed, part), "base\n")
	commitAll(t, seed, "seed")
	git(t, seed, "push", "origin", "HEAD:refs/heads/main")
	return url, bare
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-m", msg)
}

func newRepo(t *testing.T, url string, attempts int) *Repo {
	t.Helper()
	r, err := New(Config{URL: url, Branch: "main", Dir: filepath.Join(t.TempDir(), "work"), Attempts: attempts})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// upstream reads a file and HEAD straight out of the bare repo — the only
// assertion that proves a commit was actually pushed. The content comes back
// with trailing whitespace trimmed.
func upstream(t *testing.T, bare, path string) (content, head string) {
	t.Helper()
	return git(t, bare, "show", "main:"+path), git(t, bare, "rev-parse", "main")
}

// appender builds a change that appends line to the part file AS IT IS ON DISK.
// This is the shape every real provisioner has: read the current model, add to
// it, write the whole file back.
func appender(line string) func(dir string) ([]FileChange, error) {
	return func(dir string) ([]FileChange, error) {
		cur, err := os.ReadFile(filepath.Join(dir, part))
		if err != nil {
			return nil, err
		}
		return []FileChange{{Path: part, Content: append(cur, []byte(line+"\n")...)}}, nil
	}
}

func TestApplyCommitsAndPushes(t *testing.T) {
	// Arrange
	url, bare := newBare(t)
	r := newRepo(t, url, 3)
	_, before := upstream(t, bare, part)

	// Act
	sha, err := r.Apply(context.Background(), "grant", appender("grant-a"))

	// Assert
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	content, head := upstream(t, bare, part)
	if head == before {
		t.Fatal("upstream HEAD did not move")
	}
	if head != sha {
		t.Fatalf("returned sha %s, upstream head %s", sha, head)
	}
	if content != "base\ngrant-a" {
		t.Fatalf("upstream content = %q", content)
	}
	// The AUTHOR half pins the commit identity — passed per command, so a
	// machine's global git config cannot rename warrant's commits. The subject
	// half is whatever the caller passed; the service builds the real one.
	if got := git(t, bare, "log", "-1", "--format=%an <%ae>%n%s", "main"); got != "bot-warrant <bot-warrant@acme.test>\ngrant" {
		t.Fatalf("commit identity/message = %q", got)
	}
}

// TestApplyRacingApprovalsBothLand is the reason this package exists: two
// approvals writing the same part file at the same moment must both survive.
func TestApplyRacingApprovalsBothLand(t *testing.T) {
	// Arrange — two independent clones of one upstream, i.e. a real push race.
	url, bare := newBare(t)
	a, b := newRepo(t, url, 5), newRepo(t, url, 5)

	// Act
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, r := range []*Repo{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = r.Apply(context.Background(),
				fmt.Sprintf("INFRA-19: <warrant> grant %d", i), appender(fmt.Sprintf("grant-%d", i)))
		}()
	}
	wg.Wait()

	// Assert
	for i, err := range errs {
		if err != nil {
			t.Fatalf("apply %d: %v", i, err)
		}
	}
	content, _ := upstream(t, bare, part)
	for _, want := range []string{"base", "grant-0", "grant-1"} {
		if !strings.Contains(content, want) {
			t.Fatalf("upstream content %q lost %q", content, want)
		}
	}
}

// TestApplyRetriesCompetingPush drives the exact interleaving the retry exists
// for: somebody else's commit lands between our sync and our push.
func TestApplyRetriesCompetingPush(t *testing.T) {
	// Arrange
	url, bare := newBare(t)
	r := newRepo(t, url, 3)
	other := filepath.Join(t.TempDir(), "other")
	git(t, ".", "clone", url, other)

	calls := 0
	build := func(dir string) ([]FileChange, error) {
		calls++
		if calls == 1 {
			// A competing approval lands after we synced, before we push.
			writeFile(t, filepath.Join(other, part), "base\ncompeting\n")
			commitAll(t, other, "competing")
			git(t, other, "push", "origin", "HEAD:refs/heads/main")
		}
		return appender("ours")(dir)
	}

	// Act
	sha, err := r.Apply(context.Background(), "INFRA-19: <warrant> grant", build)

	// Assert
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if calls != 2 {
		t.Fatalf("build ran %d times, want 2 (recomputed once)", calls)
	}
	content, head := upstream(t, bare, part)
	if content != "base\ncompeting\nours" {
		t.Fatalf("upstream content = %q — the recomputed change must sit ON TOP of the competing one", content)
	}
	if head != sha {
		t.Fatalf("returned sha %s, upstream head %s", sha, head)
	}
}

func TestApplyNoChangesIsANoOp(t *testing.T) {
	// Arrange
	url, bare := newBare(t)
	r := newRepo(t, url, 3)
	_, before := upstream(t, bare, part)

	cases := map[string]func(dir string) ([]FileChange, error){
		"nothing built": func(string) ([]FileChange, error) { return nil, nil },
		"content unchanged": func(dir string) ([]FileChange, error) {
			return []FileChange{{Path: part, Content: []byte("base\n")}}, nil
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			sha, err := r.Apply(context.Background(), "INFRA-19: <warrant> nothing", build)

			// Assert
			if err != nil {
				t.Fatalf("re-approving something already true must not fail: %v", err)
			}
			if sha != before {
				t.Fatalf("sha = %s, want current head %s", sha, before)
			}
			if _, head := upstream(t, bare, part); head != before {
				t.Fatal("upstream moved on a no-op")
			}
		})
	}
}

func TestApplyRefusesEscapingPaths(t *testing.T) {
	// Arrange
	url, bare := newBare(t)
	r := newRepo(t, url, 3)
	_, before := upstream(t, bare, part)

	for _, p := range []string{"../x", "/etc/x", "a/../../x", ".git/config", ""} {
		t.Run(p, func(t *testing.T) {
			// Act
			_, err := r.Apply(context.Background(), "INFRA-19: <warrant> escape", func(string) ([]FileChange, error) {
				return []FileChange{{Path: p, Content: []byte("x")}}, nil
			})

			// Assert
			if err == nil {
				t.Fatalf("path %q was accepted", p)
			}
			if _, head := upstream(t, bare, part); head != before {
				t.Fatal("upstream moved on a refused path")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.Dir()), "x")); err == nil {
		t.Fatal("a refused change wrote outside the checkout")
	}
}

func TestApplyExhaustedAttemptsFails(t *testing.T) {
	// Arrange — a competitor that pushes before EVERY attempt's push.
	url, _ := newBare(t)
	r := newRepo(t, url, 2)
	other := filepath.Join(t.TempDir(), "other")
	git(t, ".", "clone", url, other)

	n := 0
	build := func(dir string) ([]FileChange, error) {
		n++
		writeFile(t, filepath.Join(other, part), fmt.Sprintf("base\ncompeting-%d\n", n))
		commitAll(t, other, "competing")
		git(t, other, "push", "origin", "HEAD:refs/heads/main")
		return appender("ours")(dir)
	}

	// Act
	sha, err := r.Apply(context.Background(), "INFRA-19: <warrant> grant", build)

	// Assert — exhausting the loop must be an ERROR, never a silent success.
	if err == nil {
		t.Fatalf("apply returned %q and no error after every attempt failed", sha)
	}
	if !strings.Contains(err.Error(), "2 attempts") {
		t.Fatalf("error %q does not name the attempt count", err)
	}
	if n != 2 {
		t.Fatalf("build ran %d times, want 2", n)
	}
}

func TestSyncReturnsHead(t *testing.T) {
	// Arrange
	url, bare := newBare(t)
	r := newRepo(t, url, 3)

	// Act
	sha, err := r.Sync(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if _, head := upstream(t, bare, part); sha != head {
		t.Fatalf("sync head %s, upstream %s", sha, head)
	}
}

func TestRedactHidesTheCredential(t *testing.T) {
	// Arrange — both halves, since a deploy token's username is issued with it
	// and is half of the secret.
	const user = "warrant-deploy"
	const password = "gldt-SECRET123"
	msg := "fatal: unable to access 'https://" + user + ":" + password +
		"@gitlab.com/acme/deploy.git/'"

	// Act
	got := redact(msg, user, password)

	// Assert
	for _, secret := range []string{user, password} {
		if strings.Contains(got, secret) {
			t.Fatalf("%q survived redaction: %q", secret, got)
		}
	}
	if !strings.Contains(got, "gitlab.com/acme/deploy.git") {
		t.Fatalf("redaction ate the useful half of the message: %q", got)
	}
}

// `oauth2` is the default literal rather than a credential — blanking it would
// turn every remote in every message into noise.
func TestRedactLeavesTheDefaultUsernameAlone(t *testing.T) {
	// Arrange
	msg := "cloning https://gitlab.com/acme/deploy.git as oauth2"

	// Act
	got := redact(msg, DefaultUsername, "s3cret")

	// Assert
	if !strings.Contains(got, "oauth2") {
		t.Errorf("the default username was redacted: %q", got)
	}
}

func TestNewValidates(t *testing.T) {
	// Arrange, Act, Assert
	if _, err := New(Config{Dir: "/tmp/x"}); err == nil {
		t.Fatal("empty URL accepted")
	}
	if _, err := New(Config{URL: "https://gitlab.com/x.git"}); err == nil {
		t.Fatal("empty Dir accepted")
	}
	r, err := New(Config{
		URL: "https://gitlab.com/acme/deploy.git", Dir: "/tmp/x", Password: "t0k",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.cfg.Branch != "main" || r.cfg.Attempts != 3 || r.cfg.AuthorName != "bot-warrant" {
		t.Fatalf("defaults not applied: %+v", r.cfg)
	}
}

// The credential goes into the URL's userinfo, and both halves are escaped
// there. A password containing `@` or `/` written in raw produces a URL that
// either fails to parse or points at a different host — and the failure would
// read as a bad credential rather than as a quoting bug.
func TestRemoteURL(t *testing.T) {
	const repo = "https://gitlab.com/acme/deploy.git"
	cases := []struct {
		name               string
		username, password string
		want               string
	}{
		{
			name: "a username and password pair",
			// What a deploy token looks like: it has a username of its own and
			// is refused when anything else is sent.
			username: "warrant-deploy", password: "gldt-abc",
			want: "https://warrant-deploy:gldt-abc@gitlab.com/acme/deploy.git",
		},
		{
			// The shape ci and billing send, and what warrant did before it
			// took a pair: an empty username is the fixed literal GitLab
			// ignores for a personal or project access token.
			name:     "an empty username defaults to oauth2",
			username: "", password: "glpat-abc",
			want: "https://oauth2:glpat-abc@gitlab.com/acme/deploy.git",
		},
		{
			name:     "a password containing an at sign is escaped",
			username: "warrant-deploy", password: "p@ss/w:rd",
			want: "https://warrant-deploy:p%40ss%2Fw%3Ard@gitlab.com/acme/deploy.git",
		},
		{
			name:     "a username containing an at sign is escaped",
			username: "bot@acme", password: "s3cret",
			want: "https://bot%40acme:s3cret@gitlab.com/acme/deploy.git",
		},
		{
			// No credential: nothing to splice, and a local checkout has
			// nothing to authenticate against.
			name:     "no password leaves the url alone",
			username: "warrant-deploy", password: "",
			want: repo,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, err := remoteURL(repo, tc.username, tc.password)

			// Assert
			if err != nil {
				t.Fatalf("remoteURL: %v", err)
			}
			if got != tc.want {
				t.Errorf("remoteURL = %q, want %q", got, tc.want)
			}
			// Whatever was spliced in, it has to parse back to the same host
			// and the same credential.
			if tc.password != "" {
				u, err := url.Parse(got)
				if err != nil {
					t.Fatalf("the spliced url does not parse: %v", err)
				}
				if u.Host != "gitlab.com" {
					t.Errorf("host = %q — the credential moved the target", u.Host)
				}
				pw, _ := u.User.Password()
				if pw != tc.password {
					t.Errorf("password round-tripped as %q, want %q", pw, tc.password)
				}
			}
		})
	}
}

// A non-http remote is left alone: a file:// path in a test has nothing to
// authenticate against, and splicing userinfo into one makes it unparseable.
func TestRemoteURLLeavesANonHTTPRemoteAlone(t *testing.T) {
	// Arrange
	const local = "file:///tmp/bare.git"

	// Act
	got, err := remoteURL(local, "u", "p")

	// Assert
	if err != nil || got != local {
		t.Errorf("remoteURL = %q, %v — want it untouched", got, err)
	}
}

// The audit trailer block has to survive the trip through git — which is the
// only way to know it does, because "a trailer" is whatever `git` says is one.
//
// The message here is deliberately built the way the service builds it (subject,
// blank line, `Key: value` lines) rather than imported from that package: this
// test is about git's parser, and coupling it to the producer would let both
// drift together.
func TestCommitTrailersSurviveGit(t *testing.T) {
	// Arrange
	url, bare := newBare(t)
	r := newRepo(t, url, 3)
	const id = "0f0c9a1e-2b3c-4d5e-8f60-112233445566"
	message := "auto: " + id + " by @bob; approved by @alice\n" +
		"\n" +
		"Warrant-Change: grant wiki:group.web:read to ivan\n" +
		"Warrant-Request: " + id + "\n" +
		"Warrant-Request-Url: https://warrant.acme.test/requests/" + id + "\n" +
		"Warrant-Requested-By: bob\n" +
		"Warrant-Approved-By: alice\n" +
		"Warrant-Reason: need it for the release\n"

	// Act
	sha, err := r.Apply(context.Background(), message, func(string) ([]FileChange, error) {
		return []FileChange{{Path: part, Content: []byte("granted\n")}}, nil
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	// Assert — git's own trailer reader finds every key.
	for key, want := range map[string]string{
		"Warrant-Change":       "grant wiki:group.web:read to ivan",
		"Warrant-Request":      id,
		"Warrant-Request-Url":  "https://warrant.acme.test/requests/" + id,
		"Warrant-Requested-By": "bob",
		"Warrant-Approved-By":  "alice",
		"Warrant-Reason":       "need it for the release",
	} {
		got := git(t, bare, "log", "-1", sha,
			"--format=%(trailers:key="+key+",valueonly)")
		if strings.TrimSpace(got) != want {
			t.Errorf("trailer %s = %q, want %q", key, got, want)
		}
	}

	// `git log --oneline` still reads as one line, which is what the subject
	// rule is for: the body must not leak into it.
	oneline := git(t, bare, "log", "-1", sha, "--format=%s")
	if strings.Contains(oneline, "\n") || !strings.HasPrefix(oneline, "auto: "+id+" by @bob") {
		t.Errorf("subject = %q", oneline)
	}
	if strings.Contains(oneline, "Warrant-Request") {
		t.Errorf("the trailer block leaked into the subject: %q", oneline)
	}

	// And interpret-trailers agrees these are trailers rather than prose.
	body := git(t, bare, "log", "-1", sha, "--format=%B")
	parsed := interpretTrailers(t, body)
	if strings.Count(parsed, "\n") < 5 {
		t.Errorf("git interpret-trailers --parse found:\n%s", parsed)
	}
	if !strings.Contains(parsed, "Warrant-Approved-By: alice") {
		t.Errorf("interpret-trailers did not see the approver:\n%s", parsed)
	}
}

// interpretTrailers runs the message through git's own parser.
func interpretTrailers(t *testing.T, message string) string {
	t.Helper()
	cmd := exec.Command("git", "interpret-trailers", "--parse")
	cmd.Stdin = strings.NewReader(message)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git interpret-trailers: %v: %s", err, out)
	}
	return string(out)
}
