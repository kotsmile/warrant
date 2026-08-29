package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kotsmile/warrant/internal/gitrepo"
	"github.com/kotsmile/warrant/internal/provision"
	"github.com/kotsmile/warrant/internal/realm"
	"github.com/kotsmile/warrant/internal/request/entity"
	"github.com/kotsmile/warrant/internal/verify"
)

// ---------------------------------------------------------------- fixtures

// checkout copies the files the provisioners read into a temp tree, so the
// tests exercise the real committed realm without being able to write to it.
func checkout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "..", "..", "example")
	for _, rel := range []string{
		provision.DefaultRealmDir + "/parts/00-core.yaml",
		provision.DefaultRealmDir + "/parts/10-roles.yaml",
		provision.DefaultRealmDir + "/parts/20-groups.yaml",
		provision.DefaultRealmDir + "/parts/30-users.yaml",
		provision.DefaultRealmDir + "/" + realm.Generated,
		provision.DefaultRealmDir + "/systems.yaml",
		provision.DefaultArgoCDValues,
		provision.DefaultArgoCDProjects,
	} {
		data, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		dst := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	return root
}

func newService(t *testing.T) (*Service, *fakeRepo, *fakeGit) {
	t.Helper()
	root := checkout(t)
	set, err := provision.NewSet(
		provision.NewKeycloak(root, ""),
		provision.NewArgoCD(root, "", ""),
	)
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}
	policy, err := LoadPolicy("")
	if err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}
	repo := &fakeRepo{items: map[uuid.UUID]entity.Request{}}
	git := &fakeGit{sha: "abc1234"}
	// A disabled verifier: these tests are about the decision and the write
	// path, and readiness is Keycloak's answer rather than warrant's. verify has
	// its own tests against a realm stub.
	v, err := verify.New(verify.Config{})
	if err != nil {
		t.Fatalf("verify.New: %v", err)
	}
	cfg := Config{Policy: policy, RequestBaseURL: testBase}
	return New(cfg, repo, &fakeEvents{}, set, git, v), repo, git
}

// fakeRepo is the store, with Decide behaving the way the SQL does: a single
// conditional transition that exactly one of two concurrent callers wins.
type fakeRepo struct {
	mu    sync.Mutex
	items map[uuid.UUID]entity.Request
	// delay is held INSIDE the critical section, so a test can widen the window
	// a read-then-write implementation would race in.
	delay time.Duration
}

func (f *fakeRepo) Create(_ context.Context, r entity.Request) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[r.ID] = r
	return nil
}

func (f *fakeRepo) Get(_ context.Context, id uuid.UUID) (entity.Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.items[id]
	if !ok {
		return entity.Request{}, entity.ErrNotFound
	}
	return r, nil
}

func (f *fakeRepo) List(context.Context, entity.Filter) ([]entity.Request, error) { return nil, nil }

func (f *fakeRepo) Decide(
	_ context.Context, id uuid.UUID, to entity.State, by, note string,
) (entity.Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.items[id]
	if !ok {
		return entity.Request{}, entity.ErrNotFound
	}
	if r.State != entity.StatePending {
		return entity.Request{}, entity.ErrNotPending
	}
	time.Sleep(f.delay)
	now := time.Now().UTC()
	r.State, r.DecidedBy, r.Note, r.DecidedAt = to, by, note, &now
	f.items[id] = r
	return r, nil
}

func (f *fakeRepo) Applied(_ context.Context, id uuid.UUID, commit string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.items[id]
	r.Commit = commit
	f.items[id] = r
	return nil
}

func (f *fakeRepo) Failed(_ context.Context, id uuid.UUID, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.items[id]
	r.State, r.Error = entity.StateFailed, reason
	f.items[id] = r
	return nil
}

func (f *fakeRepo) PendingLike(
	_ context.Context, kind entity.Kind, payload entity.Payload,
) (entity.Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.items {
		if r.State == entity.StatePending && r.Kind == kind && r.Payload == payload {
			return r, nil
		}
	}
	return entity.Request{}, entity.ErrNotFound
}

type fakeEvents struct {
	mu   sync.Mutex
	list []entity.Event
}

func (f *fakeEvents) Append(_ context.Context, e entity.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append(f.list, e)
	return nil
}

func (f *fakeEvents) ForRequest(context.Context, uuid.UUID) ([]entity.Event, error) {
	return nil, nil
}
func (f *fakeEvents) Feed(context.Context, int) ([]entity.Event, error) { return nil, nil }

type fakeGit struct {
	mu      sync.Mutex
	sha     string
	err     error
	applies int
	changes int
	// message is what the last apply was asked to commit — the audit trail the
	// commit carries, which outlives this database.
	message string
	// files is what the last apply produced, kept so a test can assert on the
	// bytes that would have been pushed rather than only on the count.
	files []gitrepo.FileChange
}

func (f *fakeGit) Apply(
	_ context.Context, message string, build func(string) ([]gitrepo.FileChange, error),
) (string, error) {
	changes, err := build("")
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applies++
	f.changes += len(changes)
	f.message = message
	f.files = changes
	if f.err != nil {
		return "", f.err
	}
	return f.sha, nil
}

func ask(t *testing.T, s *Service, requester string, r entity.Request) entity.Request {
	t.Helper()
	out, err := s.Request(context.Background(), Actor{User: requester}, r)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	return out
}

func actor(user string, roles ...string) Actor {
	return Actor{User: user, Roles: roles}
}

// ---------------------------------------------------------------- the map

// The approval map from the brief, exhaustively. Each row is a request and an
// actor; `ok` is whether that actor may decide it.
func TestApprovalMap(t *testing.T) {
	const (
		rootAdmin    = "org:system:admin"
		webAdmin     = "org:group.web:admin"
		opsAdmin     = "org:group.ops:admin"
		hrAdmin      = "org:group.hr:admin"
		readerOnly   = "warrant:system:read"
		wikiAdmin    = "wiki:system:admin"
		billingAdmin = "billing:system:admin"
		warrantAdmin = "warrant:system:admin"
	)

	cases := []struct {
		name    string
		request entity.Request
		actor   Actor
		ok      bool
	}{
		// A system-scoped role reaches every object of one application at once,
		// so its own system's admin decides it — or root. A team admin may not.
		{"system role, that system's admin", grant("billing:system:admin", "/acme/role-admin"),
			actor("alice", billingAdmin), true},
		{"system role, root", grant("billing:system:admin", "/acme/role-admin"),
			actor("alice", rootAdmin), true},
		{"system role, group admin", grant("billing:system:admin", "/acme/role-admin"),
			actor("erin", webAdmin), false},
		// warrant:system:admin is the admin of warrant the APPLICATION, so it
		// decides warrant's own roles and nothing else. This pair is the whole
		// point of splitting root out of it.
		{"warrant role, warrant's admin", grant("warrant:system:read", "bob"),
			actor("alice", warrantAdmin), true},
		{"another system's role, warrant's admin", grant("billing:system:admin", "bob"),
			actor("alice", warrantAdmin), false},

		// An application-scoped role crosses project boundaries too, so it is
		// ArgoCD's own admin.
		{"app role, argocd's admin", grant("argocd:app.web-api:write", "bob"),
			actor("alice", "argocd:system:admin"), true},
		{"app role, group admin", grant("argocd:app.web-api:write", "bob"),
			actor("erin", webAdmin), false},

		// A group-scoped role: that group's admin, the admin of the system the
		// role belongs to, or root — additively, any one of the three.
		{"group role, its own group admin", grant("wiki:group.web:read", "/acme/web"),
			actor("erin", webAdmin), true},
		{"group role, the role's system admin", grant("wiki:group.web:read", "/acme/web"),
			actor("pifagor", wikiAdmin), true},
		{"group role, root", grant("wiki:group.web:read", "/acme/web"),
			actor("alice", rootAdmin), true},
		// ANOTHER team's admin may not — this is the row that makes group
		// scoping worth anything.
		{"group role, a different group's admin", grant("wiki:group.web:read", "/acme/web"),
			actor("frank", opsAdmin), false},

		// Containment, which is the row the selector convention turns on.
		// `group.hr.admin` is /acme/hr/role-admin (the bare `admin` repeats
		// under three parents, so the selector carries one more segment), and
		// hr's owner decides it — nothing in either role NAME says so: the
		// answer comes from the group tree.
		{"nested group role, the enclosing group's admin",
			grant("wiki:group.hr.admin:read", "/acme/hr/role-admin"),
			actor("frank", hrAdmin), true},
		// And it only runs downwards: the hr admin bundle's owner does not
		// decide for hr itself.
		{"enclosing group role, the nested group's admin",
			grant("wiki:group.hr:read", "/acme/hr"),
			actor("someone", "org:group.hr.admin:admin"), false},
		// The root selector is every group, so its admin decides anything
		// group-scoped.
		{"nested group role, the root group's admin",
			grant("wiki:group.hr.admin:read", "/acme/hr/role-admin"),
			actor("someone", "org:group:admin"), true},

		// A user-scoped role is about the subject's own things, so any admin of
		// a team the SUBJECT is in may decide. bob is in /acme/web/role-developer.
		{"user role, an admin of the subject's team", grant("wiki:user:write", "bob"),
			actor("erin", webAdmin), true},
		{"user role, an admin of another team", grant("wiki:user:write", "bob"),
			actor("frank", opsAdmin), false},
		{"user role, root", grant("wiki:user:write", "bob"),
			actor("alice", rootAdmin), true},

		// A join is decided by the group's admin, or by an admin of a group
		// enclosing it. No system admin comes into it: membership belongs to
		// the tree, not to an application.
		{"join, the team's admin", join("bob", "/acme/web/role-developer"),
			actor("erin", webAdmin), true},
		{"join, another team's admin", join("bob", "/acme/web/role-developer"),
			actor("frank", opsAdmin), false},
		{"join, root", join("bob", "/acme/web/role-developer"),
			actor("alice", rootAdmin), true},
		{"join, an application admin", join("bob", "/acme/web/role-developer"),
			actor("pifagor", wikiAdmin), false},

		// Leaving is the same decision as joining, by the same people: access
		// that can be granted faster than it can be removed is the wrong way
		// round. bob IS in that group, which a leave requires.
		{"leave, the team's admin", leave("bob", "/acme/web/role-developer"),
			actor("erin", webAdmin), true},
		{"leave, another team's admin", leave("bob", "/acme/web/role-developer"),
			actor("frank", opsAdmin), false},

		{"create, root", create("/acme/web/reviewer"), actor("alice", rootAdmin), true},
		{"create, group admin", create("/acme/web/reviewer"), actor("erin", webAdmin), false},
		{"create, warrant's own admin", create("/acme/web/reviewer"),
			actor("alice", warrantAdmin), false},

		// Being signed in decides nothing at all.
		{"reader", grant("wiki:group.web:read", "/acme/web"),
			actor("pifagor", readerOnly), false},
		// …and neither does administering a system the role does not belong to.
		{"admin of an unrelated system", grant("wiki:group.web:read", "/acme/web"),
			actor("pifagor", billingAdmin), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)
			r := ask(t, s, "somebodyelse", tc.request)

			// Act
			err := s.CanApprove(tc.actor, r)

			// Assert
			if tc.ok && err != nil {
				t.Errorf("CanApprove = %v, want permitted", err)
			}
			if !tc.ok && err == nil {
				t.Error("CanApprove permitted an actor the map does not")
			}
			if !tc.ok && err != nil && !errors.Is(err, entity.ErrForbidden) {
				t.Errorf("refusal does not wrap ErrForbidden: %v", err)
			}
		})
	}
}

// A role name warrant cannot parse is IGNORED, not fatal.
//
// Keycloak will hand out whatever the realm says, including a name left behind
// by a rename or added by hand, and those arrive in the same claim as the ones
// that work. A session carrying one has to keep deciding what its other roles
// let it decide — the alternative is an unparseable string in a token locking
// somebody out of a decision they hold a real role for.
func TestAnUnparseableRoleInTheSessionIsIgnored(t *testing.T) {
	// Arrange
	s, _, _ := newService(t)
	r := ask(t, s, "bob", grant("wiki:user:write", "bob"))

	// Act
	err := s.CanApprove(actor("alice", "wiki:admin", "not-a-role", "wiki:system:admin"), r)

	// Assert
	if err != nil {
		t.Errorf("CanApprove = %v, want permitted on the role that does parse", err)
	}
}

// ---------------------------------------------------------------- self-approval

// Deciding your own request is exactly as allowed as deciding anybody else's:
// the only question is whether you hold a role the map names.
//
// The two-person rule this replaced never bought what it looked like it bought
// — an admin who may grant a role to anybody else was being made to ask a
// colleague to type it for them. What it DID buy is preserved below: an actor
// who holds no approver role is refused on their own request too, so nobody can
// hand themselves anything.
func TestSelfApproval(t *testing.T) {
	cases := []struct {
		name    string
		request entity.Request
		roles   []string
		ok      bool
	}{
		{"own role grant, the role's system admin", grant("billing:system:admin", "alice"),
			[]string{"billing:system:admin"}, true},
		{"own role revoke, root", revoke("billing:system:admin", "alice"),
			[]string{"org:system:admin"}, true},
		{"own group create, root", create("/acme/web/reviewer"),
			[]string{"org:system:admin"}, true},
		{"own join, that group's admin", join("alice", "/acme/web/role-developer"),
			[]string{"org:group.web:admin"}, true},

		// The map still decides, and it does not care whose request it is.
		{"own role grant, no approver role", grant("billing:system:admin", "alice"),
			[]string{"warrant:system:read", "warrant:user:write"}, false},
		{"own group create, only a group admin", create("/acme/web/reviewer"),
			[]string{"org:group.web:admin"}, false},
		{"own join, another team's admin", join("alice", "/acme/web/role-developer"),
			[]string{"org:group.ops:admin"}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)
			r := ask(t, s, "alice", tc.request)

			// Act
			err := s.CanApprove(actor("alice", tc.roles...), r)

			// Assert
			if tc.ok && err != nil {
				t.Errorf("CanApprove = %v, want permitted", err)
			}
			if !tc.ok && err == nil {
				t.Error("an actor with no approver role decided their own request")
			}
		})
	}
}

// Rejecting is the AUTHOR's or an APPROVER's, and nobody else's.
//
// The author's half is a withdrawal rather than a decision — it grants nobody
// anything, and refusing it would leave an abandoned ask in the queue for a
// stranger to clear. The stranger's half is the actual fence: being signed in
// is not a licence to close other people's requests.
func TestOnlyTheAuthorOrAnApproverMayReject(t *testing.T) {
	cases := []struct {
		name  string
		who   string
		roles []string
		ok    bool
	}{
		{"the author, holding nothing that decides", "alice",
			[]string{"warrant:system:read", "warrant:user:write"}, true},
		{"an approver who did not ask", "erin", []string{"org:system:admin"}, true},
		{"a stranger who is merely signed in", "pifagor",
			[]string{"warrant:system:read", "warrant:user:write"}, false},
		{"an admin of an unrelated system", "pifagor", []string{"billing:system:admin"}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)
			r := ask(t, s, "alice", grant("wiki:group.web:read", "/acme/web"))

			// Act
			_, err := s.Reject(context.Background(), actor(tc.who, tc.roles...), r.ID, "no")

			// Assert
			if tc.ok && err != nil {
				t.Errorf("Reject = %v, want allowed", err)
			}
			if !tc.ok && err == nil {
				t.Error("a stranger closed somebody else's request")
			}
		})
	}
}

// Closing your own request is not approving it. Refusing would only leave it in
// the queue for a stranger to clear.
func TestRejectingYourOwnRequestIsAllowed(t *testing.T) {
	// Arrange
	s, _, _ := newService(t)
	r := ask(t, s, "alice", grant("billing:system:admin", "alice"))

	// Act
	out, err := s.Reject(context.Background(), actor("alice", "org:system:admin"), r.ID, "never mind")

	// Assert
	if err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if out.State != entity.StateRejected {
		t.Errorf("state = %s, want rejected", out.State)
	}
}

// ---------------------------------------------------------------- the race

// Two approvers pressing at the same moment: exactly one decides, and the other
// is told so rather than provisioning the same grant a second time.
func TestTwoApprovalsOfOneRequestResolveToOne(t *testing.T) {
	// Arrange — the delay widens the window a read-then-write implementation
	// would race in.
	s, repo, git := newService(t)
	repo.delay = 20 * time.Millisecond
	r := ask(t, s, "bob", grant("wiki:group.web:read", "/acme/web"))

	// Act
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, who := range []string{"alice", "erin"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.Approve(context.Background(), actor(who, "org:system:admin"), r.ID, "")
		}()
	}
	wg.Wait()

	// Assert
	won, lost := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, entity.ErrNotPending):
			lost++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if won != 1 || lost != 1 {
		t.Errorf("%d approvals succeeded and %d were refused, want exactly one of each", won, lost)
	}
	if git.applies != 1 {
		t.Errorf("the change was pushed %d times, want once", git.applies)
	}
}

// A push that cannot be made leaves the request failed with the reason on it —
// and the DECISION stands, because the approval is a fact about a person and
// un-deciding it would erase that somebody had said yes.
func TestAFailedPushLeavesTheRequestFailed(t *testing.T) {
	// Arrange
	s, repo, git := newService(t)
	git.err = errors.New("push could not be made after 3 attempts")
	r := ask(t, s, "bob", grant("wiki:group.web:read", "/acme/web"))

	// Act
	_, err := s.Approve(context.Background(), actor("alice", "org:system:admin"), r.ID, "ok")

	// Assert
	if err == nil {
		t.Fatal("a failed push reported success")
	}
	stored, _ := repo.Get(context.Background(), r.ID)
	if stored.State != entity.StateFailed {
		t.Errorf("state = %s, want failed", stored.State)
	}
	if !strings.Contains(stored.Error, "3 attempts") {
		t.Errorf("the reason was not recorded: %q", stored.Error)
	}
	if stored.DecidedBy != "alice" {
		t.Errorf("the decision was rolled back: decidedBy = %q", stored.DecidedBy)
	}
}

// An approval commits, and the commit sha lands on the request — that is what
// the UI follows to the cluster.
func TestApproveRecordsTheCommit(t *testing.T) {
	// Arrange
	s, repo, git := newService(t)
	r := ask(t, s, "bob", grant("wiki:group.web:read", "/acme/web"))

	// Act
	out, err := s.Approve(context.Background(), actor("alice", "org:system:admin"), r.ID, "ok")

	// Assert
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if out.Commit != git.sha {
		t.Errorf("commit = %q, want %q", out.Commit, git.sha)
	}
	stored, _ := repo.Get(context.Background(), r.ID)
	if stored.Commit != git.sha || stored.State != entity.StateApproved {
		t.Errorf("stored request = %+v", stored)
	}
	if git.changes == 0 {
		t.Error("the approval produced no file changes")
	}

	// The commit carries the authorisation trail. This is the durable half of
	// the record: warrant's database is a PVC with no backup, and the commit is
	// replicated everywhere the repository is.
	for _, want := range []string{
		"auto: " + r.ID.String() + " by @bob; approved by @alice",
		"Warrant-Change: grant wiki:group.web:read to /acme/web",
		"Warrant-Request: " + r.ID.String(),
		"Warrant-Request-Url: " + testBase + "/requests/" + r.ID.String(),
		"Warrant-Requested-By: bob",
		"Warrant-Approved-By: alice",
	} {
		if !strings.Contains(git.message, want) {
			t.Errorf("the commit message is missing %q:\n%s", want, git.message)
		}
	}
}

// ---------------------------------------------------------------- requesting

// A request is checked against the model when it is FILED, not only when it is
// approved — otherwise a mistyped group sits in the queue looking answerable
// and the failure belongs to whoever pressed approve.
func TestFilingRefusesWhatTheModelCannotCarryOut(t *testing.T) {
	cases := []struct {
		name string
		req  entity.Request
	}{
		{"a group that does not exist", grant("wiki:group.web:read", "/acme/nosuch")},
		{"an account that does not exist", grant("wiki:user:write", "nosuchperson")},
		// A system is a name looked up in the realm's systems.yaml — parsing is
		// generic, so this door is where a typo'd or retired system is refused.
		{"a system nothing declares", grant("vault:system:read", "/acme/hr")},
		{"the retired root spelling", grant("root:system:admin", "/acme/hr")},
		{"a role scoped to something that is not a team", grant("wiki:group.nosuch:read", "/acme")},
		{"joining a group that does not exist", join("bob", "/acme/nosuch")},
		{"leaving a group that does not exist", leave("bob", "/acme/nosuch")},
		// A leave names a membership that has to be there. Without this the
		// request is approvable, provisions nothing and commits nothing — and
		// the requester reads that as "removed" when nobody was ever a member.
		{"leaving a group they are not in", leave("bob", "/acme/ops/role-admin")},
		{"creating a group that is already there", create("/acme/role-admin")},
		{"creating a group under a missing parent", create("/acme/nosuch/team")},
		{"a malformed role", entity.Request{Kind: entity.KindRoleGrant,
			Payload: entity.Payload{Role: "wiki:write", Subject: "bob"}}},
		{"a payload field the kind has no use for", entity.Request{Kind: entity.KindGroupJoin,
			Payload: entity.Payload{User: "bob", Group: "/acme", Role: "wiki:system:admin"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)

			// Act
			_, err := s.Request(context.Background(), Actor{User: "bob"}, tc.req)

			// Assert
			if err == nil {
				t.Fatal("the request was accepted")
			}
			if !errors.Is(err, entity.ErrInvalid) {
				t.Errorf("error does not wrap ErrInvalid: %v", err)
			}
		})
	}
}

// The same ask twice is refused rather than queued: the second approval would
// provision nothing and commit nothing, which is a confusing no-op in a history
// whose whole value is that every line meant something.
func TestFilingRefusesADuplicate(t *testing.T) {
	// Arrange
	s, _, _ := newService(t)
	req := grant("wiki:group.web:read", "/acme/web")
	ask(t, s, "bob", req)

	// Act — a different person asking for the same thing.
	_, err := s.Request(context.Background(), Actor{User: "erin"}, req)

	// Assert
	if err == nil {
		t.Fatal("a duplicate request was accepted")
	}
	if !strings.Contains(err.Error(), "already requested") {
		t.Errorf("the error does not say why: %v", err)
	}
}

// ---------------------------------------------------------------- policy

// completePolicy is a document that LOADS: every role scope and every kind,
// each with an approver that parses. The table below is that document with one
// thing wrong at a time, which is the whole point of building it this way —
// before, every case spelled a policy out in full and every one of them was
// also missing keys the schema had since grown, so each case passed for a
// reason that had nothing to do with its name.
const completePolicy = `
role:
  system: [warrant:system:admin]
  app: [warrant:system:admin]
  project: [warrant:system:admin]
  group: [warrant:system:admin]
  user: [warrant:system:admin]
group.join: [warrant:system:admin]
group.leave: [warrant:system:admin]
group.create: [org:system:admin]
group.delete: [org:system:admin]
user.create: [org:system:user.create, org:system:admin]
user.delete: [org:system:user.delete, org:system:admin]
`

// A policy naming a role that does not parse is refused at LOAD, which is boot.
// A rule whose approver role nobody can hold is a request nobody can ever
// approve, and it looks exactly like a queue people are slow to clear.
func TestPolicyValidation(t *testing.T) {
	// Arrange — the base has to load, or every case below passes vacuously.
	if _, err := LoadPolicy(writePolicy(t, completePolicy)); err != nil {
		t.Fatalf("the complete policy does not load: %v", err)
	}

	cases := []struct {
		name string
		// was and becomes are one substitution against completePolicy, so a
		// case says exactly what is wrong with it.
		was, becomes string
	}{
		{"an approver that is not a role",
			"  system: [warrant:system:admin]", "  system: [nonsense]"},
		{"a scope with no approvers",
			"  system: [warrant:system:admin]", "  system: []"},
		{"a missing scope",
			"  project: [warrant:system:admin]\n", ""},
		{"a scope that is not a scope",
			"  user: [warrant:system:admin]",
			"  user: [warrant:system:admin]\n  realm: [warrant:system:admin]"},
		{"a placeholder in the wrong segment",
			"  group: [warrant:system:admin]", "  group: ['warrant:{group}:admin']"},
		{"an unknown key",
			"group.delete: [org:system:admin]",
			"group.delete: [org:system:admin]\ngroup.destroy: [org:system:admin]"},
		// The account lifecycle is a kind like any other: a queue nobody can
		// clear is the failure this refusal exists to prevent, and an
		// onboarding nobody can approve is a person who cannot start.
		{"onboarding with no approvers", "user.create: [org:system:user.create, org:system:admin]",
			"user.create: []"},
		{"offboarding with no approvers", "user.delete: [org:system:user.delete, org:system:admin]",
			"user.delete: []"},
		{"an onboarding approver that is not a role",
			"user.create: [org:system:user.create, org:system:admin]",
			"user.create: [org:system:user.created]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			if !strings.Contains(completePolicy, tc.was) {
				t.Fatalf("the base policy no longer contains %q", tc.was)
			}
			broken := strings.Replace(completePolicy, tc.was, tc.becomes, 1)

			// Act
			_, err := LoadPolicy(writePolicy(t, broken))

			// Assert
			if err == nil {
				t.Fatal("an unenforceable policy was accepted")
			}
		})
	}
}

func writePolicy(t *testing.T, doc string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yml")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

// The committed policy.yml is the one the chart mounts and the one the binary
// falls back to. It has to load, or a deployment whose ConfigMap failed to
// mount boots into no rules at all.
func TestCommittedPolicyLoads(t *testing.T) {
	// Act
	embedded, err := LoadPolicy("")
	if err != nil {
		t.Fatalf("the embedded policy does not load: %v", err)
	}
	committed, err := LoadPolicy(filepath.Join("..", "..", "..", "policy.yml"))
	if err != nil {
		t.Fatalf("the committed policy does not load: %v", err)
	}

	// Assert — the embedded copy IS the committed file.
	if len(embedded.Role) != len(committed.Role) ||
		len(embedded.GroupJoin) != len(committed.GroupJoin) ||
		len(embedded.GroupCreate) != len(committed.GroupCreate) {
		t.Error("the embedded policy has drifted from devtools/warrant/policy.yml")
	}
}

// The roles a policy resolves to, with the placeholders filled in from the
// realm. This is what the UI shows next to a pending request so nobody has to
// guess who to ask.
func TestApproversAreResolvedFromTheRealm(t *testing.T) {
	cases := []struct {
		name    string
		request entity.Request
		want    []string
	}{
		// The owner of the group, then the owner of the system the role belongs
		// to, then root — most specific first, because the first entry is what
		// a queue row shows as "go and ask this person".
		{"group scope", grant("wiki:group.web:read", "/acme/web"),
			[]string{"org:group.web:admin", "wiki:system:admin", "org:system:admin"}},
		// `{system}` is the requested role's system, not warrant's: a billing
		// role is billing's admin to decide.
		{"system scope", grant("billing:system:admin", "/acme/role-admin"),
			[]string{"billing:system:admin", "org:system:admin"}},
		// The group being joined, named by its shortest unambiguous selector —
		// `developer` alone is two groups, so it takes a segment more. An admin
		// of /acme/web still decides it: containment is the approval
		// check's business, not the policy's (see TestApprovalMap). No
		// `{system}` entry survives: a membership belongs to no application.
		{"join", join("bob", "/acme/web/role-developer"),
			[]string{"org:group.web.developer:admin", "org:system:admin"}},
		{"leave", leave("bob", "/acme/web/role-developer"),
			[]string{"org:group.web.developer:admin", "org:system:admin"}},
		{"user selector resolves through the subject's groups",
			grant("wiki:user:write", "bob"),
			[]string{"org:group.web.developer:admin", "wiki:system:admin", "org:system:admin"}},
		{"create", create("/acme/web/reviewer"), []string{"org:system:admin"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)
			r := ask(t, s, "bob", tc.request)

			// Act
			got, err := s.Approvers(r)
			if err != nil {
				t.Fatalf("Approvers: %v", err)
			}

			// Assert
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("Approvers = %q, want %q", got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------- builders

func grant(role, subject string) entity.Request {
	return entity.Request{Kind: entity.KindRoleGrant,
		Payload: entity.Payload{Role: role, Subject: subject}}
}

func revoke(role, subject string) entity.Request {
	return entity.Request{Kind: entity.KindRoleRevoke,
		Payload: entity.Payload{Role: role, Subject: subject}}
}

func join(user, group string) entity.Request {
	return entity.Request{Kind: entity.KindGroupJoin,
		Payload: entity.Payload{User: user, Group: group}}
}

func leave(user, group string) entity.Request {
	return entity.Request{Kind: entity.KindGroupLeave,
		Payload: entity.Payload{User: user, Group: group}}
}

func create(path string) entity.Request {
	return entity.Request{Kind: entity.KindGroupCreate, Payload: entity.Payload{Path: path}}
}

// A project selector names an ArgoCD AppProject, and warrant cannot create one —
// so a role against a project that is not declared is refused at the door, with
// the declared names in the message, because the mistake is almost always a typo.
func TestFilingChecksTheProjectExists(t *testing.T) {
	// Arrange
	s, _, _ := newService(t)

	// Act
	_, err := s.Request(context.Background(), Actor{User: "bob"},
		grant("argocd:project.nosuch:read", "/acme/web"))

	// Assert
	if err == nil {
		t.Fatal("a role naming an undeclared project was accepted")
	}
	if !errors.Is(err, entity.ErrInvalid) {
		t.Errorf("error does not wrap ErrInvalid: %v", err)
	}
	for _, want := range []string{"web", "devtools", "mobile"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not offer the declared project %q: %v", want, err)
		}
	}

	// And a declared one is accepted.
	if _, err := s.Request(context.Background(), Actor{User: "bob"},
		grant("argocd:project.web:write", "/acme/web")); err != nil {
		t.Errorf("a declared project was refused: %v", err)
	}
}

// An ArgoCD project is decided by the group that OWNS it, and the manifest is
// what says which group that is — never the project's name matching a group's.
func TestProjectRolesRouteToTheOwningGroup(t *testing.T) {
	// Arrange — projects.yaml annotates web with /acme/web.
	s, _, _ := newService(t)
	r := ask(t, s, "bob", grant("argocd:project.web:write", "/acme/web"))

	// Act
	a, err := s.Approval(r)
	if err != nil {
		t.Fatalf("Approval: %v", err)
	}

	// Assert
	want := []string{"org:group.web:admin", "argocd:system:admin", "org:system:admin"}
	if strings.Join(a.Roles, ",") != strings.Join(want, ",") {
		t.Errorf("approvers = %q, want %q", a.Roles, want)
	}
	if a.Note != "" {
		t.Errorf("a project with an owner needs no explanation: %q", a.Note)
	}
	if err := s.CanApprove(actor("erin", "org:group.web:admin"), r); err != nil {
		t.Errorf("the owning group's admin could not decide it: %v", err)
	}
	if err := s.CanApprove(actor("frank", "org:group.ops:admin"), r); err == nil {
		t.Error("another group's admin decided it")
	}
}

// Containment still applies: an admin of a group ABOVE the owner may decide.
// The ops project is owned by /acme/ops, so the owner of the whole
// tree reaches it.
func TestProjectApprovalRespectsContainment(t *testing.T) {
	// Arrange
	s, _, _ := newService(t)
	r := ask(t, s, "bob", grant("argocd:project.ops:read", "/acme/ops"))

	// Act
	a, err := s.Approval(r)
	if err != nil {
		t.Fatalf("Approval: %v", err)
	}

	// Assert — the rule names the owner exactly...
	if a.Roles[0] != "org:group.ops:admin" {
		t.Errorf("approvers = %q, want the owning group first", a.Roles)
	}
	// ...and an admin of the group enclosing it satisfies it, because
	// /acme/ops is inside /acme.
	if err := s.CanApprove(actor("alice", "org:group:admin"), r); err != nil {
		t.Errorf("the enclosing group's admin could not decide it: %v", err)
	}
	// A sibling still cannot.
	if err := s.CanApprove(actor("erin", "org:group.web:admin"), r); err == nil {
		t.Error("a sibling group's admin decided it")
	}
}

// The failure mode has to be LOUD, not wrong. A project with no owner
// annotation, and one naming a group that does not resolve, both DROP the
// group-admin entry and say why — a silently narrowed list is indistinguishable
// from a deliberate one. What is left is ArgoCD's own admin and root, neither
// of which depends on the annotation.
func TestAProjectWithNoUsableOwnerFallsBackAndSaysSo(t *testing.T) {
	cases := map[string]string{
		"no annotation":   "",
		"a missing group": "/acme/nosuch-team",
	}

	for name, owner := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange — a project declared in the manifest with a broken owner.
			s, _, _ := newService(t)
			addProject(t, s, "sandbox", owner)
			r := ask(t, s, "bob", grant("argocd:project.sandbox:read", "/acme/web"))

			// Act
			a, err := s.Approval(r)
			if err != nil {
				t.Fatalf("Approval: %v — a broken annotation must not error the request", err)
			}

			// Assert
			want := []string{"argocd:system:admin", "org:system:admin"}
			if strings.Join(a.Roles, ",") != strings.Join(want, ",") {
				t.Errorf("approvers = %q, want the group entry dropped: %q", a.Roles, want)
			}
			if a.Note == "" {
				t.Fatal("the narrowed list is unexplained")
			}
			if !strings.Contains(a.Note, "sandbox") {
				t.Errorf("the note does not name the project: %q", a.Note)
			}
			if owner != "" && !strings.Contains(a.Note, owner) {
				t.Errorf("the note does not name the group that does not exist: %q", a.Note)
			}
			// A group admin gets nothing from the fallback; a system admin decides.
			if err := s.CanApprove(actor("erin", "org:group.web:admin"), r); err == nil {
				t.Error("a group admin decided a project with no declared owner")
			}
			if err := s.CanApprove(actor("alice", "org:system:admin"), r); err != nil {
				t.Errorf("the system admin could not decide it: %v", err)
			}
		})
	}
}

// addProject appends an AppProject to the checkout's manifest, so a test can
// exercise a project shape the committed three do not have.
func addProject(t *testing.T, s *Service, name, owner string) {
	t.Helper()
	path := filepath.Join(s.set.Keycloak().Root(), provision.DefaultArgoCDProjects)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read projects: %v", err)
	}
	doc := "---\napiVersion: argoproj.io/v1alpha1\nkind: AppProject\nmetadata:\n  name: " + name +
		"\n  namespace: argocd\n"
	if owner != "" {
		doc += "  annotations:\n    warrant/owner: " + owner + "\n"
	}
	doc += "spec:\n  description: " + name + " apps\n  destinations:\n" +
		"    - server: https://kubernetes.default.svc\n      namespace: " + name + "\n"
	if err := os.WriteFile(path, append(raw, []byte(doc)...), 0o644); err != nil {
		t.Fatalf("write projects: %v", err)
	}
}

// A GROUP's name has to be unique across the WHOLE tree, not just among
// siblings: the console shows a group by its bare name, so a second `web`
// would be two teams drawn identically — and a `group.<name>` selector could
// not tell them apart either. Role bundles repeat by design, so their names
// reserve nothing.
func TestFilingRefusesADuplicateGroupName(t *testing.T) {
	// Arrange — `web` is a group; `developer` exists only as role bundles.
	s, _, _ := newService(t)

	// Act
	_, err := s.Request(context.Background(), Actor{User: "bob"},
		create("/acme/hr/web"))

	// Assert
	if err == nil {
		t.Fatal("a second group named web was accepted")
	}
	if !strings.Contains(err.Error(), "/acme/web") {
		t.Errorf("the error does not name the group that already has it: %v", err)
	}

	// A group repeating a ROLE bundle's name is fine — bundle names reserve
	// nothing — and so is a name nobody uses.
	if _, err := s.Request(context.Background(), Actor{User: "bob"},
		create("/acme/hr/developer")); err != nil {
		t.Errorf("a group repeating a bundle name was refused: %v", err)
	}
	if _, err := s.Request(context.Background(), Actor{User: "bob"},
		create("/acme/web/reviewer")); err != nil {
		t.Errorf("a unique name was refused: %v", err)
	}

	// A role node takes no children, and that is refused at filing rather
	// than left for the approval to trip over.
	if _, err := s.Request(context.Background(), Actor{User: "bob"},
		create("/acme/role-admin/sub")); err == nil {
		t.Error("a group under a role bundle was accepted")
	}
}

// ---------------------------------------------------------- account lifecycle

func onboard(user, first, last string) entity.Request {
	return entity.Request{Kind: entity.KindUserCreate,
		Payload: entity.Payload{User: user, FirstName: first, LastName: last}}
}

func offboard(user string) entity.Request {
	return entity.Request{Kind: entity.KindUserDelete, Payload: entity.Payload{User: user}}
}

// The whole onboarding path: requested, decided by the role that decides it,
// and the account in the realm files that were committed.
func TestOnboardingRequestApproveApply(t *testing.T) {
	// Arrange
	s, repo, git := newService(t)
	r := ask(t, s, "bob", onboard("newcomer", "New", "Comer"))

	// Act — the HR role decides it. Not org:system:admin, which could also,
	// and not warrant's own admin, which could not: the point of the pair is
	// that hiring is a power somebody holds without holding everything.
	out, err := s.Approve(context.Background(),
		actor("pifagor", "org:system:user.create"), r.ID, "starts monday")

	// Assert
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if out.Commit != git.sha {
		t.Errorf("commit = %q, want %q", out.Commit, git.sha)
	}
	stored, _ := repo.Get(context.Background(), r.ID)
	if stored.State != entity.StateApproved {
		t.Errorf("state = %s, want approved", stored.State)
	}
	// The account reached the file, with the address the Google broker links
	// it by and membership of the root group.
	users := gitFile(t, git, provision.DefaultRealmDir+"/parts/30-users.yaml")
	for _, want := range []string{
		"username: newcomer",
		"email: newcomer@" + provision.MailDomain,
		"firstName: New",
		"lastName: Comer",
	} {
		if !strings.Contains(users, want) {
			t.Errorf("the committed account is missing %q", want)
		}
	}
	if !strings.Contains(git.message, "Warrant-Change: create the account newcomer (New Comer)") {
		t.Errorf("the commit does not say what it did:\n%s", git.message)
	}
}

// Offboarding disables. The trail has to say so too, because the realm entry
// stays: config-cli runs no-delete, so a removed entry would leave a live
// account nobody can see any record of.
func TestOffboardingDisablesAndSaysSo(t *testing.T) {
	// Arrange
	s, _, git := newService(t)
	r := ask(t, s, "bob", offboard("bob"))

	// Act — somebody may ask to be offboarded themselves; an approver still
	// has to agree, and a rule against it would only mean the last request of
	// a departure has to be typed by a colleague.
	_, err := s.Approve(context.Background(),
		actor("pifagor", "org:system:user.delete"), r.ID, "left")

	// Assert
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	users := gitFile(t, git, provision.DefaultRealmDir+"/parts/30-users.yaml")
	if !strings.Contains(users, "- username: bob\n    enabled: false\n") {
		t.Error("the account was not disabled")
	}
	if !strings.Contains(users, "- username: bob") {
		t.Error("the entry was removed — Keycloak would keep the account live forever")
	}
	if !strings.Contains(git.message, "Warrant-Change: disable the account bob") {
		t.Errorf("the commit does not say what it did:\n%s", git.message)
	}
}

// Who decides the lifecycle, exhaustively. The two accesses are separate roles
// because may hire and may fire are separate powers, and NO ACCESS CONTAINS
// ANOTHER — so org:system:admin is listed on both rules explicitly rather than
// arriving by implication.
func TestWhoDecidesTheAccountLifecycle(t *testing.T) {
	cases := []struct {
		name    string
		request entity.Request
		actor   Actor
		ok      bool
	}{
		{"onboarding, the onboarding role", onboard("newcomer", "New", "Comer"),
			actor("pifagor", "org:system:user.create"), true},
		{"onboarding, org", onboard("newcomer", "New", "Comer"),
			actor("alice", "org:system:admin"), true},
		// The other half of the pair does not carry it: firing is not hiring.
		{"onboarding, the offboarding role", onboard("newcomer", "New", "Comer"),
			actor("pifagor", "org:system:user.delete"), false},
		{"offboarding, the offboarding role", offboard("bob"),
			actor("pifagor", "org:system:user.delete"), true},
		{"offboarding, org", offboard("bob"),
			actor("alice", "org:system:admin"), true},
		{"offboarding, the onboarding role", offboard("bob"),
			actor("pifagor", "org:system:user.create"), false},
		// The account lifecycle belongs to the organization, so neither a
		// group's owner nor an application's admin comes into it.
		{"onboarding, a group owner", onboard("newcomer", "New", "Comer"),
			actor("erin", "org:group.web:admin"), false},
		{"offboarding, a group owner", offboard("bob"),
			actor("erin", "org:group.web:admin"), false},
		{"onboarding, warrant's own admin", onboard("newcomer", "New", "Comer"),
			actor("alice", "warrant:system:admin"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)
			r := ask(t, s, "somebodyelse", tc.request)

			// Act
			err := s.CanApprove(tc.actor, r)

			// Assert
			if tc.ok && err != nil {
				t.Fatalf("CanApprove = %v, want it permitted", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("an actor who may not decide this decided it")
			}
		})
	}
}

// The approver roles the UI shows, with no placeholder to fill: the lifecycle
// is org-wide, so the list is the same for every account and the onboarding
// role comes first — it is what a queue row shows as "go and ask this person".
func TestLifecycleApprovers(t *testing.T) {
	// Arrange
	s, _, _ := newService(t)

	for _, tc := range []struct {
		request entity.Request
		want    []string
	}{
		{onboard("newcomer", "New", "Comer"),
			[]string{"org:system:user.create", "org:system:admin"}},
		{offboard("bob"),
			[]string{"org:system:user.delete", "org:system:admin"}},
	} {
		t.Run(string(tc.request.Kind), func(t *testing.T) {
			// Arrange
			r := ask(t, s, "bob", tc.request)

			// Act
			got, err := s.Approvers(r)
			if err != nil {
				t.Fatalf("Approvers: %v", err)
			}

			// Assert
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("Approvers = %q, want %q", got, tc.want)
			}
		})
	}
}

// The model checks, run when the request is MADE. A lifecycle request that
// cannot be carried out must never reach a queue: the approver is not the
// person who should discover that the handle is taken or the account is
// already gone.
func TestFilingChecksTheAccountLifecycleAgainstTheModel(t *testing.T) {
	cases := []struct {
		name    string
		request entity.Request
	}{
		{"onboarding a handle that is taken", onboard("bob", "Nikolay", "S")},
		{"offboarding an account that does not exist", offboard("nosuchperson")},
		// The realm's own answer, not the handle's: an account is a service
		// account because it names a client. Both are refused, and the second
		// one only gets this far because its handle passes Validate.
		{"offboarding a service account", offboard("service-account-wiki")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, _ := newService(t)

			// Act
			_, err := s.Request(context.Background(), Actor{User: "bob"}, tc.request)

			// Assert
			if err == nil {
				t.Fatal("a request the model cannot carry out was accepted")
			}
			if !errors.Is(err, entity.ErrInvalid) {
				t.Errorf("error does not wrap ErrInvalid: %v", err)
			}
		})
	}
}

// gitFile is one file of the last commit the fake git took, by repository path.
func gitFile(t *testing.T, g *fakeGit, path string) string {
	t.Helper()
	for _, f := range g.files {
		if filepath.ToSlash(f.Path) == path {
			return string(f.Content)
		}
	}
	t.Fatalf("%s is not among the %d committed files", path, len(g.files))
	return ""
}
