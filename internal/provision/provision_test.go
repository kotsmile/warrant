package provision

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kotsmile/warrant/internal/access"
	"github.com/kotsmile/warrant/internal/realm"
)

// checkout copies the files a provisioner reads into a temp tree, so a test
// exercises the real committed realm and the real policy.csv without being able
// to write to either.
func checkout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "..", "example")

	copyFile := func(rel string) {
		t.Helper()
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

	for _, name := range []string{"00-core.yaml", "10-roles.yaml", "20-groups.yaml", "30-users.yaml"} {
		copyFile(filepath.Join(DefaultRealmDir, "parts", name))
	}
	copyFile(filepath.Join(DefaultRealmDir, realm.Generated))
	copyFile(filepath.Join(DefaultRealmDir, "systems.yaml"))
	copyFile(DefaultArgoCDValues)
	copyFile(DefaultArgoCDProjects)
	return root
}

func newSet(t *testing.T, root string) *Set {
	t.Helper()
	s, err := NewSet(NewKeycloak(root, ""), NewArgoCD(root, "", ""))
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}
	return s
}

func changeAt(t *testing.T, changes []FileChange, path string) string {
	t.Helper()
	for _, c := range changes {
		if filepath.ToSlash(c.Path) == path {
			return string(c.Content)
		}
	}
	t.Fatalf("%s is not among the changes (%d files)", path, len(changes))
	return ""
}

// A system with no provisioner of its own is complete with the realm role —
// that is what DECLARING a system in systems.yaml means, and the declared-set
// check lives in the service. What the Set still refuses is two provisioners
// claiming one system.
func TestNewSetRefusesTwoProvisionersForOneSystem(t *testing.T) {
	// Arrange
	root := t.TempDir()

	// Act
	_, err := NewSet(NewKeycloak(root, ""),
		NewArgoCD(root, "", ""), NewArgoCD(root, "", ""))

	// Assert
	if err == nil {
		t.Fatal("two provisioners for argocd were accepted")
	}
	if !strings.Contains(err.Error(), "argocd") {
		t.Errorf("the error does not name the system: %v", err)
	}
}

// A grant for a system with no provisioner of its own — every declared system
// — is the realm edit alone, and never an error.
func TestGrantForADeclaredSystemIsRealmOnly(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("chat:system:manage"),
		Subject: access.Group("/acme/hr"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	for _, c := range changes {
		if !strings.Contains(filepath.ToSlash(c.Path), DefaultRealmDir) {
			t.Errorf("a chat grant touched %s", c.Path)
		}
	}
	if len(changes) == 0 {
		t.Fatal("the realm edit is missing")
	}
}

// A wiki grant is a realm edit and nothing else: wiki reads the role out of
// the token, so there is no second file.
func TestLockerGrantIsRealmOnly(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act — a group that does NOT already hold it. r:keeper does, and a grant
	// that changes nothing produces no files at all. g:hr declares no
	// realmRoles at all, so this covers creating the list as well as adding to
	// one.
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("wiki:group.web:read"),
		Subject: access.Group("/acme/hr"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	if len(changes) != 4 {
		t.Fatalf("changed %d files, want the three parts plus the generated realm", len(changes))
	}
	for _, c := range changes {
		if !strings.Contains(filepath.ToSlash(c.Path), DefaultRealmDir) {
			t.Errorf("a wiki grant touched %s", c.Path)
		}
	}
	groups := changeAt(t, changes, DefaultRealmDir+"/parts/20-groups.yaml")
	if !strings.Contains(groups, "wiki:group.web:read") {
		t.Error("the grant is not in the group tree")
	}
}

// An argocd grant is the realm AND a policy line — a realm role nothing binds
// in policy.csv is a role ArgoCD ignores completely.
func TestArgoCDGrantWritesAPolicyLine(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("argocd:app.web-api:write"),
		Subject: access.User("bob"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	values := changeAt(t, changes, DefaultArgoCDValues)
	for _, want := range []string{
		"p, role:app-web-api-write, applications, sync, */web-api, allow",
		"p, role:app-web-api-write, applications, delete/*, */web-api, allow",
		"g, argocd:app.web-api:write, role:app-web-api-write",
		warrantMark,
	} {
		if !strings.Contains(values, want) {
			t.Errorf("policy.csv is missing:\n  %s", want)
		}
	}
	// The role is declared in the realm too, with a description warrant wrote.
	roles := changeAt(t, changes, DefaultRealmDir+"/parts/10-roles.yaml")
	if !strings.Contains(roles, "ArgoCD — create, change and run, without reading, the web-api application") {
		t.Error("the new role has no generated description")
	}
	// And the account holds it.
	users := changeAt(t, changes, DefaultRealmDir+"/parts/30-users.yaml")
	if !strings.Contains(users, "argocd:app.web-api:write") {
		t.Error("the grant did not reach the account")
	}
}

// warrant writes policy lines and NOT an AppProject. It cannot create a project
// — the list it offers is read out of projects.yaml — because an AppProject
// decides which namespace apps deploy into, which is a different decision from
// handing somebody read access to what is already there.
func TestArgoCDNeverCreatesAnAppProject(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act — a project policy.csv does not bind yet, so there IS a change to
	// inspect. (The three committed ones are already bound, and re-granting
	// those is correctly a no-op — TestEnsureIsIdempotent.)
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("argocd:project.sandbox:read"),
		Subject: access.Group("/acme/web"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	for _, c := range changes {
		if strings.Contains(filepath.ToSlash(c.Path), "projects.yaml") {
			t.Error("a grant wrote an AppProject")
		}
	}
	values := changeAt(t, changes, DefaultArgoCDValues)
	if !strings.Contains(values, "p, role:sandbox-read, applications, get, sandbox/*, allow") {
		t.Error("the project's read block is missing")
	}
}

// An existing project is not re-created, and an existing policy line is not
// duplicated: an approval that is already true must be a no-op, or a retry
// after a failed push grants twice.
func TestEnsureIsIdempotent(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)
	g := Grant{
		Role:    access.MustParseRole("argocd:project.web:read"),
		Subject: access.Group("/acme/web"),
	}

	// Act — apply once, write the result back, then apply again.
	first, err := set.Ensure(context.Background(), g)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	writeAll(t, root, first)
	second, err := set.Ensure(context.Background(), g)
	if err != nil {
		t.Fatalf("Ensure (again): %v", err)
	}

	// Assert
	if len(second) != 0 {
		paths := make([]string, 0, len(second))
		for _, c := range second {
			paths = append(paths, c.Path)
		}
		t.Errorf("re-applying an existing grant changed %q", paths)
	}
}

// ONE binding line per role, because there is one spelling of a role. This
// used to emit a line per deprecated spelling — the realm and policy.csv are
// applied by separate syncs, so during a rename a binding that knew only the
// new name locked people out for whichever minute fell in between — and the
// renames are done. A second line would now be a duplicate nobody removes.
func TestPolicyBindsTheRoleExactlyOnce(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("argocd:project.sandbox:write"),
		Subject: access.Group("/acme/ops"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	values := changeAt(t, changes, DefaultArgoCDValues)
	const want = "g, argocd:project.sandbox:write, role:sandbox-write"
	if !strings.Contains(values, want) {
		t.Errorf("policy.csv is missing the binding:\n  %s", want)
	}
	if n := strings.Count(values, ", role:sandbox-write"); n != len(writeVerbs("sandbox-write", "x"))+1 {
		t.Errorf("%d lines mention role:sandbox-write, want its verbs plus ONE binding", n)
	}
}

// Remove takes the binding away and LEAVES the `p,` block: another `g,` line
// may still point at it, and deleting the block would silently strip access
// from a holder of a deprecated spelling.
func TestRemoveDropsTheBindingAndKeepsTheRoleDefinition(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)
	g := Grant{
		Role:    access.MustParseRole("argocd:project.web:read"),
		Subject: access.Group("/acme/web"),
	}
	writeAll(t, root, mustEnsure(t, set, g))

	// Act
	changes, err := set.Remove(context.Background(), g)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// Assert
	values := changeAt(t, changes, DefaultArgoCDValues)
	if strings.Contains(values, "g, argocd:project.web:read, role:web-read") {
		t.Error("the binding is still there")
	}
	if !strings.Contains(values, "p, role:web-read, applications, get, web/*, allow") {
		t.Error("Remove deleted the role definition other bindings still point at")
	}
	groups := changeAt(t, changes, DefaultRealmDir+"/parts/20-groups.yaml")
	if strings.Contains(groups, "- argocd:project.web:read") {
		t.Error("the group still grants the revoked role")
	}
	// The role DEFINITION stays in the realm: other subjects may hold it, and
	// deleting a realm role deletes it from all of them at once.
	roles := changeAt(t, changes, DefaultRealmDir+"/parts/10-roles.yaml")
	if !strings.Contains(roles, "argocd:project.web:read") {
		t.Error("Remove deleted the realm role definition")
	}
}

// A role held through a group cannot be revoked from the account: it is not the
// account's to lose. The error has to name the group, or the person approving
// has nothing to act on.
func TestRevokingAnInheritedRoleExplainsItself(t *testing.T) {
	// Arrange — bob is in /acme/web/role-developer, which grants this.
	root := checkout(t)
	set := newSet(t, root)

	// Act
	_, err := set.Remove(context.Background(), Grant{
		Role:    access.MustParseRole("wiki:group.web:write"),
		Subject: access.User("bob"),
	})

	// Assert
	if err == nil {
		t.Fatal("revoking an inherited role reported success")
	}
	if !strings.Contains(err.Error(), "/acme/web/role-developer") {
		t.Errorf("the error does not name the group it comes from: %v", err)
	}
}

// A malformed role must never reach the realm: Keycloak would accept the name
// and no service would ever match it.
func TestAMalformedRoleIsRefused(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act
	_, err := set.Ensure(context.Background(), Grant{
		Role:    access.Role{System: "vault", Selector: access.SystemWide, Access: "root"},
		Subject: access.User("bob"),
	})

	// Assert
	if err == nil {
		t.Fatal("a malformed role was provisioned")
	}
}

// The realm parts warrant does not own are never reformatted by a grant.
func TestCoreIsNeverRewritten(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)

	// Act
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("billing:system:read"),
		Subject: access.Group("/acme"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	for _, c := range changes {
		if strings.Contains(filepath.ToSlash(c.Path), "00-core.yaml") {
			t.Error("a grant rewrote the hand-owned part")
		}
	}
}

func TestJoinAndCreateGroup(t *testing.T) {
	// Arrange
	root := checkout(t)
	kc := NewKeycloak(root, "")

	// Act
	created, err := kc.CreateGroup(context.Background(), "/acme/web/reviewer")
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	writeAll(t, root, created)
	joined, err := kc.JoinGroup(context.Background(), "bob", "/acme/web/reviewer")
	if err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}

	// Assert
	groups := changeAt(t, created, DefaultRealmDir+"/parts/20-groups.yaml")
	if !strings.Contains(groups, "name: reviewer") {
		t.Error("the group was not created")
	}
	users := changeAt(t, joined, DefaultRealmDir+"/parts/30-users.yaml")
	if !strings.Contains(users, "/acme/web/reviewer") {
		t.Error("the account did not join the group")
	}
	// Joining a group nobody created must fail rather than write a membership
	// Keycloak will silently drop.
	if _, err := kc.JoinGroup(context.Background(), "bob", "/acme/nosuch"); err == nil {
		t.Error("joining a group that does not exist reported success")
	}
}

func mustEnsure(t *testing.T, set *Set, g Grant) []FileChange {
	t.Helper()
	changes, err := set.Ensure(context.Background(), g)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return changes
}

func writeAll(t *testing.T, root string, changes []FileChange) {
	t.Helper()
	for _, c := range changes {
		if err := os.WriteFile(filepath.Join(root, c.Path), c.Content, 0o644); err != nil {
			t.Fatalf("write %s: %v", c.Path, err)
		}
	}
}

// `argocd:system:admin` is approval and nothing else — it decides who holds an
// argocd role, enforced by warrant alone. So it must reach the REALM and leave
// policy.csv untouched: a binding would turn the role that decides grants into
// a grant, and a `p,` block with no `g,` line reaching it reads to whoever opens
// the file as access somebody has.
func TestArgoCDAdminIsApprovalOnlyAndWritesNoPolicyLine(t *testing.T) {
	// Arrange
	root := checkout(t)
	set := newSet(t, root)
	before, err := os.ReadFile(filepath.Join(root, DefaultArgoCDValues))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}

	// Act
	changes, err := set.Ensure(context.Background(), Grant{
		Role:    access.MustParseRole("argocd:system:admin"),
		Subject: access.User("bob"),
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Assert
	for _, c := range changes {
		if filepath.ToSlash(c.Path) == DefaultArgoCDValues {
			t.Fatalf("an approval-only role wrote to policy.csv:\n%s",
				diffLines(string(before), string(c.Content)))
		}
	}
	// It is still a realm role, and the account still holds it.
	users := changeAt(t, changes, DefaultRealmDir+"/parts/30-users.yaml")
	if !strings.Contains(users, "argocd:system:admin") {
		t.Error("the grant did not reach the account")
	}
}

// diffLines is the lines of b that are not in a — enough to say what an
// unexpected write did.
func diffLines(a, b string) string {
	have := map[string]bool{}
	for _, l := range strings.Split(a, "\n") {
		have[l] = true
	}
	var out []string
	for _, l := range strings.Split(b, "\n") {
		if !have[l] {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// The generated description is what a role warrant has to DECLARE carries into
// Keycloak, so it has to read as a sentence for every access in the vocabulary
// — including the three that are not compositional at all.
func TestDescribe(t *testing.T) {
	// Arrange
	cases := map[string]string{
		"wiki:group.web:guest": "Locker — see what exists and its shape, without reading it, the web group's things",
		"wiki:group.web:read":  "Locker — read, the web group's things",
		// Never "read and write": the accesses are disjoint, so a description
		// promising read on a write grant would describe access nobody gave.
		"wiki:user:write":       "Locker — create, change and run, without reading, your own things",
		"grafana:system:manage": "Grafana — operate the application itself, its own settings included, the whole system",
		// admin decides who holds a role and opens nothing.
		"wiki:system:admin": "Locker — decide who holds one of its roles; opens nothing in Locker itself",
		// org is not an application: each of its roles is one whole sentence.
		"org:system:admin":       "The organization — approve any request, including the ones that reshape the group tree",
		"org:group.web:admin":    "Org — approve requests scoped to the web group, and joins into and leaves from it",
		"org:system:user.create": "Org — approve creating an account (onboarding); nothing else",
		"org:system:user.delete": "Org — approve disabling an account (offboarding); nothing else",
	}

	// The titles come from the realm's systems.yaml at the call site; the
	// empty title exercises the built-in fallback the same way an unresolved
	// system would reach it.
	titles := map[string]string{"wiki": "Locker", "grafana": "Grafana"}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			role := access.MustParseRole(name)
			got := Describe(role, titles[string(role.System)])

			// Assert
			if got != want {
				t.Errorf("Describe(%s) =\n  %q\nwant\n  %q", name, got, want)
			}
		})
	}
}

// Onboarding writes one account into the realm, with the address the Google
// broker links it by and membership of the root group — and nothing else. What
// group somebody joins beyond that is a separate request, decided by the people
// who own that group.
func TestKeycloakCreateUser(t *testing.T) {
	// Arrange
	root := checkout(t)
	kc := NewKeycloak(root, "")

	// Act
	changes, err := kc.CreateUser(context.Background(), "newcomer", "New", "Comer")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	// Assert
	users := changeAt(t, changes, DefaultRealmDir+"/parts/30-users.yaml")
	for _, want := range []string{
		"username: newcomer",
		"email: newcomer@" + MailDomain,
		"firstName: New",
		"lastName: Comer",
		"- " + access.RootGroup,
	} {
		if !strings.Contains(users, want) {
			t.Errorf("the new account is missing %q", want)
		}
	}
	// The roles and the tree are none of an onboarding's business.
	roles := changeAt(t, changes, DefaultRealmDir+"/parts/10-roles.yaml")
	original, err := os.ReadFile(filepath.Join(root, DefaultRealmDir, "parts", "10-roles.yaml"))
	if err != nil {
		t.Fatalf("read 10-roles.yaml: %v", err)
	}
	if roles != string(original) {
		t.Error("an onboarding changed the role definitions")
	}
	// And a second one is refused rather than producing a duplicate entry.
	writeAll(t, root, changes)
	if _, err := kc.CreateUser(context.Background(), "newcomer", "New", "Comer"); err == nil {
		t.Error("the same account was created twice")
	}
}

// Offboarding DISABLES. It has to, because config-cli runs no-delete: an
// account missing from the file is left alone in Keycloak, so removing the
// entry would leave a live account with every role it ever had.
func TestKeycloakDeleteUserDisablesRatherThanRemoving(t *testing.T) {
	// Arrange
	root := checkout(t)
	kc := NewKeycloak(root, "")

	// Act
	changes, err := kc.DeleteUser(context.Background(), "bob")
	if err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	// Assert
	users := changeAt(t, changes, DefaultRealmDir+"/parts/30-users.yaml")
	if !strings.Contains(users, "- username: bob") {
		t.Fatal("the entry was removed — Keycloak would keep the account live forever")
	}
	if !strings.Contains(users, "- username: bob\n    enabled: false\n") {
		t.Error("the account is not disabled")
	}
	// The machines are refused: their credentials belong to what deploys them.
	if _, err := kc.DeleteUser(context.Background(), "bot-warrant"); err == nil {
		t.Error("a bot account was offboarded")
	}
	if _, err := kc.DeleteUser(context.Background(), "service-account-warrant"); err == nil {
		t.Error("a service account was offboarded")
	}
}
