package realm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kotsmile/warrant/internal/access"
)

// repoRoot is the checkout this test reads the committed realm out of.
func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "example")
}

const committedRealmDir = "realm"

func loadCommitted(t *testing.T) *Model {
	t.Helper()
	m, err := Load(repoRoot(t), committedRealmDir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return m
}

// someRoleNodeIn is an `role-` child of a group, whichever one the realm happens
// to carry today.
//
// The node is LOOKED UP rather than named, because warrant rewrites this file
// every time a request is approved: these tests used to name
// /acme/web/role-keeper, an approved removal deleted it, and three tests
// went red over a change that had nothing to do with them. What they are about
// is that an edit lands in one place — any role node proves that.
func someRoleNodeIn(t *testing.T, m *Model, group string) string {
	t.Helper()
	for _, g := range m.Tree()[0].Children {
		if g.Path != group {
			continue
		}
		for _, c := range g.Children {
			if strings.HasPrefix(c.Name, "role-") {
				return c.Path
			}
		}
	}
	t.Fatalf("no role node under %s — pick another group for this test", group)
	return ""
}

// Loading and writing back without touching anything must produce the files
// that are already there. This is the round-trip test one level up: it covers
// the model's own serialisation path, including the regenerated realm.
func TestFilesOfAnUntouchedModelMatchTheCheckout(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act
	files, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Assert
	if len(files) != 4 {
		t.Fatalf("Files returned %d files, want the three parts plus the generated realm", len(files))
	}
	for _, f := range files {
		want, err := os.ReadFile(filepath.Join(repoRoot(t), f.Path))
		if err != nil {
			t.Fatalf("read %s: %v", f.Path, err)
		}
		if string(f.Data) != string(want) {
			t.Errorf("%s changed without an edit:\n%s", f.Path, firstDiff(want, f.Data))
		}
	}
}

// The tree, and the roles each node grants, read out of the committed realm.
func TestTree(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act
	tree := m.Tree()

	// Assert
	if len(tree) != 1 || tree[0].Path != "/acme" {
		t.Fatalf("the tree does not start at /acme: %+v", tree)
	}
	paths := m.GroupPaths()
	for _, want := range []string{
		"/acme", "/acme/role-admin",
		"/acme/hr", "/acme/hr/role-admin",
		"/acme/web", "/acme/web/role-developer",
		"/acme/ops", "/acme/ops/role-admin",
	} {
		if !slices.Contains(paths, want) {
			t.Errorf("%s is missing from %q", want, paths)
		}
	}
}

// A group is addressed by the shortest unambiguous SUFFIX of its path, and the
// model is what makes that answerable — `group.hr` is a name, and names are
// looked up. Role-bundle names repeat by design, so the hr admin bundle's
// shortest spelling carries its parent: `group.hr.admin`.
func TestGroupPathsFeedSelectorResolution(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	tree := m.GroupPaths()

	// Act
	hr, err := access.ResolveGroup(access.GroupSelector("hr"), tree)
	if err != nil {
		t.Fatalf("ResolveGroup(hr): %v", err)
	}
	short, err := access.SelectorForGroup("/acme/hr/role-admin", tree)
	if err != nil {
		t.Fatalf("SelectorForGroup: %v", err)
	}

	// Assert
	if hr != "/acme/hr" {
		t.Errorf("group.hr = %q, want the team's path", hr)
	}
	if short.String() != "group.hr.admin" {
		t.Errorf("the shortest name for /acme/hr/role-admin is %s", short)
	}
	// `developer` and `admin` repeat under several parents, so the short form
	// is ambiguous and must be refused rather than picked.
	if _, err := access.ResolveGroup(access.GroupSelector("admin"), tree); err == nil {
		t.Error("an ambiguous group name resolved to something")
	}
}

// Roles arrive down the tree: a member of /acme/web/role-developer holds what
// /acme and /acme/web grant too. A view that listed only the exact
// group's roles would tell people they lack access they demonstrably have.
func TestGrantsWalkUpTheTree(t *testing.T) {
	// Arrange — `bob` is in /acme/web/role-developer in the committed realm.
	m := loadCommitted(t)

	// Act
	grants := m.Grants("bob")

	// Assert
	via := map[string]string{}
	for _, g := range grants {
		via[g.Role] = g.Via
	}
	if via["wiki:group.web:write"] != "/acme/web/role-developer" {
		t.Errorf("the developer group's own role is missing or mis-attributed: %+v", grants)
	}
	if via["wiki:group.web:guest"] != "/acme/web" {
		t.Errorf("the parent group's role did not reach the member: %+v", grants)
	}
	if via["ci:system:read"] != "/acme" {
		t.Errorf("the root group's role did not reach the member: %+v", grants)
	}
}

// A directly granted role is attributed to nobody but the account.
//
// The fixture is BUILT rather than borrowed from the committed realm: no
// account there holds a realm role directly today (bot-warrant's went with the
// ArgoCD watch), and a test that depended on one would break every time the
// realm's contents changed for an unrelated reason.
func TestGrantsMarkADirectRoleDirect(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	if _, err := m.GrantToUser("bob", "ci:system:read"); err != nil {
		t.Fatalf("GrantToUser: %v", err)
	}

	// Act
	grants := m.Grants("bob")

	// Assert
	var found bool
	for _, g := range grants {
		if g.Role == "ci:system:read" {
			found = true
			if g.Via != ViaDirect {
				t.Errorf("via = %q, want %q", g.Via, ViaDirect)
			}
		}
	}
	if !found {
		t.Errorf("the direct role is missing: %+v", grants)
	}
}

// A grant is a LOCAL diff: the group it names, and nothing else in the realm.
// This is the property the whole document model exists for — a reviewer has to
// be able to see what a warrant commit did.
//
// It is not always one line, and that is prettier's rule rather than a defect:
// a `realmRoles` array that no longer fits in 100 columns breaks into one entry
// per line, so adding a role to a two-role group can rewrite three. What must
// stay true is that the edit is confined to that group and that no other part
// moves at all.
func TestGrantingToAGroupIsALocalEdit(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	target := someRoleNodeIn(t, m, "/acme/web")
	before, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Act
	changed, err := m.GrantToGroup(target, "org:group.web:admin")
	if err != nil {
		t.Fatalf("GrantToGroup: %v", err)
	}
	after, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Assert
	if !changed {
		t.Fatal("GrantToGroup reported no change")
	}
	added, removed := lineDelta(t, before, after, filepath.Join(committedRealmDir, "parts", PartGroups))
	if len(added) > 4 || len(removed) > 1 {
		t.Errorf("a grant touched %d added / %d removed lines, want a handful:\n+%q\n-%q",
			len(added), len(removed), added, removed)
	}
	if !slices.ContainsFunc(added, func(l string) bool {
		return strings.Contains(l, "org:group.web:admin")
	}) {
		t.Errorf("the grant is not among the added lines: %q", added)
	}
	// Every line that moved belongs to that one group's role list.
	for _, l := range append(append([]string{}, added...), removed...) {
		if !strings.Contains(l, "wiki:group.web:read") &&
			!strings.Contains(l, "org:group.web:admin") &&
			!strings.Contains(l, "realmRoles") {
			t.Errorf("a grant to one group moved an unrelated line: %q", l)
		}
	}
	// The parts the grant has no business in are byte-identical.
	for _, part := range []string{PartRoles, PartUsers} {
		p := filepath.Join(committedRealmDir, "parts", part)
		if string(fileAt(t, before, p)) != string(fileAt(t, after, p)) {
			t.Errorf("%s changed on a group grant", part)
		}
	}
}

// Granting the same role twice is a no-op, not a duplicate entry. Two
// approvals of the same request — or one re-run after a failed push — must not
// leave the realm holding the role twice.
func TestGrantingTwiceIsANoOp(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	target := someRoleNodeIn(t, m, "/acme/web")

	// Act
	first, err := m.GrantToGroup(target, "org:group.web:admin")
	if err != nil {
		t.Fatalf("GrantToGroup: %v", err)
	}
	second, err := m.GrantToGroup(target, "org:group.web:admin")
	if err != nil {
		t.Fatalf("GrantToGroup: %v", err)
	}

	// Assert
	if !first || second {
		t.Errorf("changed = %v then %v, want true then false", first, second)
	}
}

// A role lands at its collated position in the group's list, and nothing that
// was already in the list moves — the same insert rule the role definitions
// follow, so "does this group grant X" stays answerable by eye.
//
// Sortedness of the WHOLE list is deliberately not asserted: /acme/role-admin
// carries the DEPRECATED spellings beside the canonical ones until the contract
// step, and that block is in the order a person put it in.
func TestGrantInsertsAtItsSortedPosition(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	before := rolesOfGroup(t, m, "/acme/web")

	// Act
	if _, err := m.GrantToGroup("/acme/web", "grafana:system:write"); err != nil {
		t.Fatalf("GrantToGroup: %v", err)
	}
	after := rolesOfGroup(t, m, "/acme/web")

	// Assert
	i := slices.Index(after, "grafana:system:write")
	if i < 0 {
		t.Fatalf("the grant is missing: %q", after)
	}
	if i > 0 && Collate(after[i-1], "grafana:system:write") > 0 {
		t.Errorf("inserted after a role that collates later: %q", after[i-1])
	}
	if i < len(after)-1 && Collate(after[i+1], "grafana:system:write") < 0 {
		t.Errorf("inserted before a role that collates earlier: %q", after[i+1])
	}
	kept := slices.DeleteFunc(append([]string{}, after...), func(r string) bool {
		return r == "grafana:system:write"
	})
	if !slices.Equal(kept, before) {
		t.Errorf("the existing roles moved: %q -> %q", before, kept)
	}
}

func rolesOfGroup(t *testing.T, m *Model, path string) []string {
	t.Helper()
	var found []string
	var walk func(gs []Group)
	walk = func(gs []Group) {
		for _, g := range gs {
			if g.Path == path {
				found = g.Roles
			}
			walk(g.Children)
		}
	}
	walk(m.Tree())
	if found == nil {
		t.Fatalf("group %s is not in the tree", path)
	}
	return found
}

// EnsureRole inserts at the collated position and moves nothing that is
// already there.
func TestEnsureRoleInsertsInPlace(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	before := names(m.RoleDefinitions())

	// Act
	added := m.EnsureRole("org:group.acme:admin", "Org — approve requests scoped to acme")
	after := names(m.RoleDefinitions())

	// Assert
	if !added {
		t.Fatal("EnsureRole reported no change for a role that is not there")
	}
	if len(after) != len(before)+1 {
		t.Fatalf("role count went %d -> %d", len(before), len(after))
	}
	// Everything that was there is still there, in the same relative order.
	var kept []string
	for _, n := range after {
		if slices.Contains(before, n) {
			kept = append(kept, n)
		}
	}
	if !slices.Equal(kept, before) {
		t.Error("EnsureRole reordered the existing entries")
	}
	// And the new one landed next to its neighbours rather than at the end.
	i := slices.Index(after, "org:group.acme:admin")
	if i > 0 && Collate(after[i-1], "org:group.acme:admin") > 0 {
		t.Errorf("inserted after a role that collates later: %q", after[i-1])
	}
}

// Re-declaring a role that is already there changes nothing.
func TestEnsureRoleIsIdempotent(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act
	changed := m.EnsureRole("warrant:system:admin", "")

	// Assert
	if changed {
		t.Error("EnsureRole reported a change for a role already declared")
	}
}

// The part is a mapping and the realm is a list, so a new role is ONE line in
// the diff a person reviews and a `{name, description}` object in the file
// Keycloak reads. Both halves are asserted here because the shape is only
// converted at generation — a mistake in that conversion would leave the part
// looking right and tell Keycloak something else.
func TestANewRoleIsOneLineAndReachesTheGeneratedRealm(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	before, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Act
	m.EnsureRole("org:group.acme:admin", "Org — approve requests scoped to acme")
	after, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Assert
	added, removed := lineDelta(t, before, after, filepath.Join(committedRealmDir, "parts", PartRoles))
	if len(added) != 1 || len(removed) != 0 {
		t.Errorf("a new role touched %d added / %d removed lines, want exactly one added:\n+%q\n-%q",
			len(added), len(removed), added, removed)
	}
	generated := string(fileAt(t, after, filepath.Join(committedRealmDir, Generated)))
	for _, want := range []string{
		`"name": "org:group.acme:admin"`,
		`"description": "Org — approve requests scoped to acme"`,
	} {
		if !strings.Contains(generated, want) {
			t.Errorf("the generated realm is missing %s", want)
		}
	}
}

// A new group is APPENDED to its parent rather than sorted in: sibling order is
// the author's (`admin` sits before `web`, which is not alphabetical), and
// re-sorting would rewrite a tree nobody asked to have rewritten.
func TestCreateGroup(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	before := childNames(m, "/acme/web")

	// Act
	if err := m.CreateGroup("/acme/web/reviewer"); err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	// Assert
	if !m.HasGroup("/acme/web/reviewer") {
		t.Fatal("the group is not in the tree")
	}
	// APPENDED, not inserted — asserted against what was there rather than
	// against a written-out list, which is what tied this test to whichever
	// groups the realm happened to hold on the day it was written.
	if want := append(before, "reviewer"); !slices.Equal(childNames(m, "/acme/web"), want) {
		t.Errorf("siblings = %q, want %q", childNames(m, "/acme/web"), want)
	}
}

// childNames is the child node names of one group, in file order.
func childNames(m *Model, group string) []string {
	out := []string{}
	for _, g := range m.Tree()[0].Children {
		if g.Path != group {
			continue
		}
		for _, c := range g.Children {
			out = append(out, c.Name)
		}
	}
	return out
}

func TestCreateGroupRefusesAMissingParentAndADuplicate(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act + Assert
	if err := m.CreateGroup("/acme/nosuch/team"); err == nil {
		t.Error("a group under a missing parent was created")
	}
	if err := m.CreateGroup("/acme/role-admin"); err == nil {
		t.Error("an existing group was created again")
	}
}

// Who reaches a role, with the caller deciding which spellings count. Passing
// plain equality here keeps the test about the walk; warrant passes access.Same,
// which folds the deprecated spellings in.
func TestHoldersOf(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act
	h := m.HoldersOf("argocd:system:read", nil)

	// Assert
	if !slices.Contains(h.Groups, "/acme/role-admin") || !slices.Contains(h.Groups, "/acme/ops/role-admin") {
		t.Errorf("group holders = %q, want both admin groups", h.Groups)
	}

	// The account side, built rather than borrowed: no committed account holds
	// a realm role directly, and one that did would make this test hostage to
	// an unrelated realm edit.
	if _, err := m.GrantToUser("bob", "argocd:system:read"); err != nil {
		t.Fatalf("GrantToUser: %v", err)
	}
	if got := m.HoldersOf("argocd:system:read", nil); !slices.Contains(got.Users, "bob") {
		t.Errorf("user holders = %q, want bob", got.Users)
	}
}

func TestCollate(t *testing.T) {
	// Arrange — the pair that proves this is not a byte comparison. The
	// committed realm lists acme before web:read, which byte order
	// reverses because ':' sorts before 'a'.
	cases := []struct {
		a, b string
		want bool // a before b
	}{
		{"wiki:group.acme:guest", "wiki:group.web:read", true},
		{"argocd:project.web:read", "argocd:project.web:write", true},
		{"argocd:project.mobile:write", "argocd:system:read", true},
		{"wiki:system:admin", "wiki:user:write", true},
		{"ci:system:read", "org:system:admin", true},
		{"billing:system:admin", "warrant:system:read", true},
		// The dot of an action access is punctuation like every other
		// separator, so user.create sorts by its letters — which is the order
		// 10-roles.yaml already holds org's three roles in.
		{"org:system:admin", "org:system:user.create", true},
		{"org:system:user.create", "org:system:user.delete", true},
	}

	for _, tc := range cases {
		t.Run(tc.a+" < "+tc.b, func(t *testing.T) {
			// Act
			got := Collate(tc.a, tc.b) < 0

			// Assert
			if got != tc.want {
				t.Errorf("Collate(%q, %q) < 0 = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

// The canonical block of the committed role list is in collated order. That is
// the check that Collate agrees with the file rather than merely being
// deterministic — a sort that disagreed would reorder a hundred lines the first
// time warrant wrote one.
func TestCollateAgreesWithTheCommittedRoleOrder(t *testing.T) {
	// Arrange — the DEPRECATED block is a separate, temporary section of the
	// file, so the assertion is about the canonical names only.
	m := loadCommitted(t)
	var canonical []string
	for _, r := range m.RoleDefinitions() {
		if strings.Contains(r.Name, ":system:") || strings.Contains(r.Name, ":group.") ||
			strings.Contains(r.Name, ":user:") || strings.Contains(r.Name, ":app.") {
			canonical = append(canonical, r.Name)
		}
	}

	// Assert
	if len(canonical) < 20 {
		t.Fatalf("only %d canonical roles found — the filter has drifted", len(canonical))
	}
	if !slices.IsSortedFunc(canonical, Collate) {
		for i := 1; i < len(canonical); i++ {
			if Collate(canonical[i-1], canonical[i]) > 0 {
				t.Fatalf("committed order disagrees with Collate: %q before %q",
					canonical[i-1], canonical[i])
			}
		}
	}
}

func names(defs []RoleDefinition) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

// fileAt is one produced file's bytes, by repository path.
func fileAt(t *testing.T, files []File, path string) []byte {
	t.Helper()
	for _, f := range files {
		if filepath.ToSlash(f.Path) == filepath.ToSlash(path) {
			return f.Data
		}
	}
	t.Fatalf("%s is not among the produced files", path)
	return nil
}

// lineDelta is the added and removed lines of one file between two renderings.
func lineDelta(t *testing.T, before, after []File, path string) (added, removed []string) {
	t.Helper()
	pick := func(files []File) []string {
		for _, f := range files {
			if filepath.ToSlash(f.Path) == filepath.ToSlash(path) {
				return strings.Split(string(f.Data), "\n")
			}
		}
		t.Fatalf("%s is not among the produced files", path)
		return nil
	}
	b, a := pick(before), pick(after)
	for _, line := range a {
		if !slices.Contains(b, line) {
			added = append(added, line)
		}
	}
	for _, line := range b {
		if !slices.Contains(a, line) {
			removed = append(removed, line)
		}
	}
	return added, removed
}

// A role node is a LEAF: it carries grants and members, and a node hanging
// beneath one would be a node whose parent is not a group. The tree spells the
// kind, so this is checkable rather than a convention people remember.
func TestCreateGroupRefusesAChildOfARoleNode(t *testing.T) {
	// Arrange — /acme/web/role-developer is a role bundle.
	m := loadCommitted(t)

	// Act
	err := m.CreateGroup("/acme/web/role-developer/sub")

	// Assert
	if err == nil {
		t.Fatal("a node was created beneath a role")
	}
	for _, want := range []string{"role-developer", "takes no children"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}

	// The same name under a GROUP is fine.
	if err := m.CreateGroup("/acme/web/sub"); err != nil {
		t.Errorf("a child of a group was refused: %v", err)
	}
}

// The uniqueness rule is for GROUPS only: a second team with a taken name is
// refused wherever it would sit, while role bundles repeat by design — every
// team has an `admin` — and the longer selector form addresses one.
func TestGroupNameUniquenessIsForGroupsOnly(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	if err := m.CreateGroup("/acme/web/reviewer"); err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	// Act + Assert — a ROLE bundle may repeat any name, a group's included.
	if err := m.CreateGroup("/acme/ops/role-reviewer"); err != nil {
		t.Errorf("a role bundle repeating a name was refused: %v", err)
	}
	if err := m.CreateGroup("/acme/web/role-admin"); err != nil {
		t.Errorf("another admin bundle was refused: %v", err)
	}

	// …but a second GROUP with a taken group name is refused, wherever it sits.
	err := m.CreateGroup("/acme/ops/reviewer")
	if err == nil {
		t.Fatal("two groups called reviewer were accepted")
	}
	if !strings.Contains(err.Error(), "/acme/web/reviewer") {
		t.Errorf("the error does not name the group that already has it: %v", err)
	}
}

// ---------------------------------------------------------------- accounts

// A new account is one entry appended to the users sequence, in the key order
// the file already uses, and nothing else in the realm moves. The line delta is
// what is asserted rather than the bytes: an onboarding is a diff somebody
// reviews, and six lines of a new person is the whole of it.
func TestCreateUser(t *testing.T) {
	// Arrange
	m := loadCommitted(t)
	before, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Act
	err = m.CreateUser("newcomer", "New", "Comer", "newcomer@acme.test",
		[]string{access.RootGroup})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	after, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}

	// Assert
	acc, ok := m.Account("newcomer")
	if !ok {
		t.Fatal("the account is not in the model")
	}
	if acc.Name != "New Comer" || acc.Email != "newcomer@acme.test" || !acc.Enabled {
		t.Errorf("account = %+v, want an enabled New Comer", acc)
	}
	if !slices.Equal(acc.Groups, []string{access.RootGroup}) {
		t.Errorf("groups = %q, want the root group only", acc.Groups)
	}

	added, removed := lineDelta(t, before, after,
		filepath.Join(committedRealmDir, "parts", PartUsers))
	if len(removed) != 0 {
		t.Errorf("an onboarding removed lines: %q", removed)
	}
	// Four DISTINCT lines: the entry is six, and `enabled: true`, `groups:`
	// and `- /acme` are already in the file on every other account, so a
	// line-set delta does not see them as new. What matters is the shape below.
	if len(added) != 4 {
		t.Errorf("an onboarding added %d lines, want the four new ones: %q", len(added), added)
	}
	// The keys in the committed file's order, so the new entry reads like the
	// ones around it.
	entry := string(fileAt(t, after, filepath.Join(committedRealmDir, "parts", PartUsers)))
	want := "  - username: newcomer\n" +
		"    enabled: true\n" +
		"    email: newcomer@acme.test\n" +
		"    firstName: New\n" +
		"    lastName: Comer\n" +
		"    groups:\n" +
		"      - /acme\n"
	if !strings.Contains(entry, want) {
		t.Errorf("the entry is not written in the file's key order:\n%s", entry[len(entry)-400:])
	}
	// And the parts an onboarding has no business in are byte-identical.
	for _, part := range []string{PartRoles, PartGroups} {
		p := filepath.Join(committedRealmDir, "parts", part)
		if string(fileAt(t, before, p)) != string(fileAt(t, after, p)) {
			t.Errorf("%s changed on an onboarding", part)
		}
	}
}

// The two ways an onboarding collides with an account that is already there.
// The email one matters as much as the handle: the Google broker links an
// identity to a realm account BY ADDRESS, so two accounts sharing one is two
// accounts a person could be landed in.
func TestCreateUserRefusesADuplicate(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act + Assert
	err := m.CreateUser("bob", "Someone", "Else", "someone@acme.test", nil)
	if err == nil {
		t.Error("an existing username was created again")
	}
	err = m.CreateUser("newcomer", "New", "Comer", "bob@acme.test", nil)
	if err == nil {
		t.Fatal("an address already in the realm was accepted")
	}
	if !strings.Contains(err.Error(), "bob") {
		t.Errorf("the error does not name the account that has it: %v", err)
	}
	// Case is not an escape: the failure does not become safe because
	// somebody typed a capital.
	if err := m.CreateUser("newcomer", "New", "Comer", "Bob@Acme.Test", nil); err == nil {
		t.Error("the same address in another case was accepted")
	}
	// A group that is not in the tree is a membership nothing could apply.
	if err := m.CreateUser("newcomer", "New", "Comer", "newcomer@acme.test",
		[]string{"/acme/nosuch"}); err == nil {
		t.Error("a membership of a group that does not exist was accepted")
	}
}

// Offboarding flips `enabled` and empties every membership and direct role —
// and specifically does NOT remove the entry, because config-cli runs
// no-delete: a missing account is left alone in Keycloak, so deleting the lines
// would leave a live account with all its access and a repository saying
// otherwise.
func TestDisableUser(t *testing.T) {
	// Arrange — a person with a membership and, so both lists are covered, a
	// role granted directly.
	m := loadCommitted(t)
	if _, err := m.GrantToUser("bob", "ci:system:read"); err != nil {
		t.Fatalf("GrantToUser: %v", err)
	}

	// Act
	if err := m.DisableUser("bob"); err != nil {
		t.Fatalf("DisableUser: %v", err)
	}

	// Assert
	acc, ok := m.Account("bob")
	if !ok {
		t.Fatal("the entry was removed — config-cli would leave the account live forever")
	}
	if acc.Enabled {
		t.Error("the account is still enabled")
	}
	if len(acc.Groups) != 0 {
		t.Errorf("groups = %q, want none", acc.Groups)
	}
	if len(acc.Roles) != 0 {
		t.Errorf("roles = %q, want none", acc.Roles)
	}
	// Nothing is left for the memberships to grant either.
	if grants := m.Grants("bob"); len(grants) != 0 {
		t.Errorf("a disabled account still holds %+v", grants)
	}
	// The emptied lists round-trip as `[]`, which is the shape the file
	// already carries for an account with none (bot-warrant).
	users := string(fileAt(t, mustFiles(t, m), filepath.Join(committedRealmDir, "parts", PartUsers)))
	if !strings.Contains(users, "  - username: bob\n    enabled: false\n") {
		t.Errorf("the entry does not read as disabled:\n%s", users)
	}
	if !strings.Contains(users, "    groups: []\n") {
		t.Error("the emptied membership list did not round-trip as []")
	}
}

func TestDisableUserRefusals(t *testing.T) {
	// Arrange
	m := loadCommitted(t)

	// Act + Assert
	if err := m.DisableUser("nobody"); err == nil {
		t.Error("an account that does not exist was disabled")
	}
	// A service account exists because its client does, so the next realm sync
	// would recreate it — disabling it here is a change that undoes itself.
	err := m.DisableUser("service-account-warrant")
	if err == nil {
		t.Fatal("a service account was disabled")
	}
	if !strings.Contains(err.Error(), "warrant") {
		t.Errorf("the error does not name the client: %v", err)
	}
	// A bot's credential belongs to whatever deploys it.
	if err := m.DisableUser("bot-warrant"); err == nil {
		t.Error("a bot account was disabled")
	}
	// And twice is refused, so the second offboarding of one person is
	// something somebody is told about rather than an empty commit.
	if err := m.DisableUser("bob"); err != nil {
		t.Fatalf("DisableUser: %v", err)
	}
	if err := m.DisableUser("bob"); err == nil {
		t.Error("an already disabled account was disabled again")
	}
}

func mustFiles(t *testing.T, m *Model) []File {
	t.Helper()
	files, err := m.Files()
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	return files
}
