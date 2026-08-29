package access

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// The canonical shape, and everything that is not it. Malformed input is the
// bulk of the table on purpose: a role name arrives from a request body, and
// the failure of an accepted-but-meaningless one is silent — it commits, it
// syncs, and nothing ever enforces it.
func TestParseRole(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want Role
		ok   bool
	}{
		{"system selector", "warrant:system:admin",
			Role{System("warrant"), SystemWide, AccessAdmin}, true},
		{"group selector", "wiki:group.web:write",
			Role{System("wiki"), GroupSelector("web"), AccessWrite}, true},
		// A group's NAME, wherever it sits: /acme/ops/devtools.
		{"group selector naming a nested group", "wiki:group.devtools:read",
			Role{System("wiki"), GroupSelector("devtools"), AccessRead}, true},
		// ArgoCD's own object: the AppProject, by its flat name.
		{"project selector", "argocd:project.web:write",
			Role{SystemArgoCD, ProjectSelector("web"), AccessWrite}, true},
		// The longer form, for a name two groups share.
		{"group selector with a qualifying parent", "org:group.web.developer:admin",
			Role{SystemOrg, GroupSelector("web.developer"), AccessAdmin}, true},
		// The bare root: the whole tree, deliberately spellable.
		{"root group selector", "org:group:admin",
			Role{SystemOrg, AllGroups, AccessAdmin}, true},
		// The organization itself, which is a SYSTEM rather than a selector.
		{"the org system", "org:system:admin",
			Role{SystemOrg, SystemWide, AccessAdmin}, true},
		// The account lifecycle: org's, org-wide, and two separate powers.
		{"onboarding", "org:system:user.create",
			Role{SystemOrg, SystemWide, AccessUserCreate}, true},
		{"offboarding", "org:system:user.delete",
			Role{SystemOrg, SystemWide, AccessUserDelete}, true},
		{"app selector", "argocd:app.web-api:read",
			Role{SystemArgoCD, AppSelector("web-api"), AccessRead}, true},
		{"user selector", "wiki:user:write",
			Role{System("wiki"), OwnThings, AccessWrite}, true},
		{"guest", "wiki:system:guest",
			Role{System("wiki"), SystemWide, AccessGuest}, true},
		{"manage", "wiki:system:manage",
			Role{System("wiki"), SystemWide, AccessManage}, true},

		// A system is a NAME held only to the segment shape: which systems
		// exist is the realm's declaration (systems.yaml), checked by the
		// service with a model in hand — a parser reading tokens and audit
		// rows has to be able to read a role whose system is not declared.
		{"undeclared system still parses", "vault:system:admin",
			Role{System("vault"), SystemWide, AccessAdmin}, true},
		{"uppercase system", "Locker:system:read", Role{}, false},

		{"empty", "", Role{}, false},
		{"two segments", "wiki:write", Role{}, false},
		{"four segments", "wiki:group.web:write:extra", Role{}, false},
		{"unknown access", "wiki:system:root", Role{}, false},
		{"unknown selector", "wiki:realm.web:admin", Role{}, false},
		{"group with a trailing dot", "wiki:group.:read", Role{}, false},
		{"system with a qualifier", "wiki:system.web:admin", Role{}, false},
		{"user with a qualifier", "wiki:user.alice:write", Role{}, false},
		// app.<name> and project.<name> are argocd's only — a selector names an
		// object INSIDE the system, and wiki has neither.
		{"app selector on another system", "wiki:app.web-api:read", Role{}, false},
		{"project selector on another system", "wiki:project.web:read", Role{}, false},
		{"project selector on billing", "billing:project.web:write", Role{}, false},
		// org is the ORGANIZATION, not an application on it: it has nothing to
		// read and nothing to write, and it owns no projects or apps.
		{"org read", "org:system:read", Role{}, false},
		{"org write", "org:group.web:write", Role{}, false},
		{"org guest", "org:system:guest", Role{}, false},
		{"org manage", "org:system:manage", Role{}, false},
		{"org with a user selector", "org:user:admin", Role{}, false},
		{"org with a project selector", "org:project.web:admin", Role{}, false},
		// The account lifecycle is org-wide and org's alone: it is not a thing
		// one group's owner does, and no application performs it.
		{"onboarding scoped to a group", "org:group.web:user.create", Role{}, false},
		{"offboarding scoped to a group", "org:group.web:user.delete", Role{}, false},
		{"onboarding on another system", "wiki:system:user.create", Role{}, false},
		{"offboarding on another system", "warrant:system:user.delete", Role{}, false},
		// ArgoCD has no groups of its own — its objects are projects and apps.
		{"group selector on argocd", "argocd:group.web:read", Role{}, false},
		// An application and a project are one name, not a path: neither nests.
		{"app selector with a path", "argocd:app.web.api:read", Role{}, false},
		{"project selector with a path", "argocd:project.web.web:read", Role{}, false},
		{"app selector with no name", "argocd:app:read", Role{}, false},
		{"project selector with no name", "argocd:project:read", Role{}, false},
		{"wildcard qualifier", "wiki:group.*:write", Role{}, false},
		{"uppercase qualifier", "argocd:group.Web:read", Role{}, false},
		{"leading hyphen", "argocd:group.-web:read", Role{}, false},
		// The two retired vocabularies. Neither may be written again, which is
		// the whole of what refusing them here enforces.
		{"interim spelling", "wiki:scope.group:readwrite", Role{}, false},
		{"v1 access", "wiki:group.web:readwrite", Role{}, false},
		{"v1 viewer", "wiki:system:viewer", Role{}, false},
		{"legacy spelling", "argocd:web:write", Role{}, false},
		{"spaces", "wiki:system:admin ", Role{}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, err := ParseRole(tc.in)

			// Assert
			if tc.ok {
				if err != nil {
					t.Fatalf("ParseRole(%q) = %v, want %v", tc.in, err, tc.want)
				}
				if got != tc.want {
					t.Errorf("ParseRole(%q) = %+v, want %+v", tc.in, got, tc.want)
				}
				if got.String() != tc.in {
					t.Errorf("String() = %q, want the input back", got.String())
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseRole(%q) = %+v, want an error", tc.in, got)
			}
			if !errors.Is(err, ErrNotARole) {
				t.Errorf("error does not wrap ErrNotARole: %v", err)
			}
		})
	}
}

// The catalogue ladder: a search for "at least read" lists write, manage and
// admin too. LISTING only — no authorization decision reads this order, which
// is why write sits above read here while containing none of it in enforcement.
func TestAccessAtLeast(t *testing.T) {
	// Arrange
	cases := []struct {
		name string
		a, b Access
		want bool
	}{
		{"equal", AccessRead, AccessRead, true},
		{"one step above", AccessWrite, AccessRead, true},
		{"manage above write", AccessManage, AccessWrite, true},
		{"top of the ladder", AccessAdmin, AccessGuest, true},
		{"one step below", AccessRead, AccessWrite, false},
		{"manage is not admin", AccessManage, AccessAdmin, false},
		{"bottom of the ladder", AccessGuest, AccessAdmin, false},
		// The action accesses are not levels. "At least user.create" is not a
		// question, so a floor search neither lists them nor is satisfied by
		// one — they are off the ladder exactly as an unknown access is.
		{"an action access is at least nothing", AccessUserCreate, AccessGuest, false},
		{"nothing is at least an action access", AccessAdmin, AccessUserCreate, false},
		{"an action access is not even itself", AccessUserDelete, AccessUserDelete, false},
		// A retired or mistyped access is on no rung either: it satisfies
		// nothing and nothing satisfies it, so it never widens a search.
		{"unknown is at least nothing", Access("readwrite"), AccessGuest, false},
		{"nothing is at least unknown", AccessAdmin, Access("readwrite"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act + Assert
			if got := tc.a.AtLeast(tc.b); got != tc.want {
				t.Errorf("%q.AtLeast(%q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

// Validate is separate from ParseRole so a Role assembled in Go — by a filter
// form, by service.GroupAdmin — is held to the same rules as one read off a
// token. org is where those rules bite, so it is what this covers.
func TestValidateARoleBuiltInGo(t *testing.T) {
	// Arrange
	cases := []struct {
		name string
		role Role
		ok   bool
	}{
		{"org approves the platform", Role{SystemOrg, SystemWide, AccessAdmin}, true},
		{"org approves one part of the tree",
			Role{SystemOrg, GroupSelector("web"), AccessAdmin}, true},
		{"org approves the whole tree", Role{SystemOrg, AllGroups, AccessAdmin}, true},
		{"onboarding", Role{SystemOrg, SystemWide, AccessUserCreate}, true},
		{"offboarding", Role{SystemOrg, SystemWide, AccessUserDelete}, true},

		// org is not an application: there is nothing in it to read or write.
		{"org reads nothing", Role{SystemOrg, SystemWide, AccessRead}, false},
		{"org writes nothing", Role{SystemOrg, SystemWide, AccessWrite}, false},
		{"org manages nothing", Role{SystemOrg, SystemWide, AccessManage}, false},
		// Its admin reaches the platform or a group, and nothing else.
		{"org has no user selector", Role{SystemOrg, OwnThings, AccessAdmin}, false},
		// And the account lifecycle is org-wide, and org's alone.
		{"onboarding is not per group",
			Role{SystemOrg, GroupSelector("web"), AccessUserCreate}, false},
		{"offboarding is not another system's",
			Role{System("wiki"), SystemWide, AccessUserDelete}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			err := tc.role.Validate()

			// Assert
			if tc.ok && err != nil {
				t.Fatalf("Validate(%s) = %v, want it accepted", tc.role, err)
			}
			if !tc.ok {
				if err == nil {
					t.Fatalf("Validate(%s) accepted a role that means nothing", tc.role)
				}
				if !errors.Is(err, ErrNotARole) {
					t.Errorf("error does not wrap ErrNotARole: %v", err)
				}
			}
		})
	}
}

// Accesses is what a dropdown shows and what AtLeast reads, so it has to hold
// every access Validate accepts — a level missing from it is one nothing can
// list and one no search can reach.
func TestAccessesHoldsEveryAccess(t *testing.T) {
	// Arrange
	want := []Access{
		AccessGuest, AccessRead, AccessWrite, AccessManage, AccessAdmin,
		AccessUserCreate, AccessUserDelete,
	}

	// Act
	got := Accesses()

	// Assert
	if len(got) != len(want) {
		t.Fatalf("Accesses() = %v, want %v", got, want)
	}
	for i, a := range want {
		if got[i] != a {
			t.Errorf("Accesses()[%d] = %q, want %q — the order is the ladder's", i, got[i], a)
		}
	}
}

// The catalogue's widening: the system selector reaches everything in the
// system, a group reaches the groups inside it, and nothing else crosses kinds
// — a project deliberately does not claim the apps inside it, because warrant
// holds no map saying which those are.
func TestSelectorReaches(t *testing.T) {
	// Arrange
	paths := []string{
		"/acme",
		"/acme/ops",
		"/acme/ops/devtools",
		"/acme/web",
	}
	cases := []struct {
		name       string
		held, want Selector
		reaches    bool
	}{
		{"system reaches itself", SystemWide, SystemWide, true},
		{"system reaches a project", SystemWide, ProjectSelector("web"), true},
		{"system reaches an app", SystemWide, AppSelector("web-api"), true},
		{"system reaches a group", SystemWide, GroupSelector("devtools"), true},
		{"a project does not reach the system", ProjectSelector("web"), SystemWide, false},
		{"a project reaches itself", ProjectSelector("web"), ProjectSelector("web"), true},
		{"a project does not reach another", ProjectSelector("web"), ProjectSelector("mobile"), false},
		{"a project does not reach an app inside it", ProjectSelector("web"), AppSelector("web-api"), false},
		{"the root group reaches a nested group", AllGroups, GroupSelector("devtools"), true},
		{"an ancestor group reaches its child", GroupSelector("ops"), GroupSelector("devtools"), true},
		{"a child does not reach its ancestor", GroupSelector("devtools"), GroupSelector("ops"), false},
		{"a group does not reach the root", GroupSelector("devtools"), AllGroups, false},
		{"a sibling does not reach a sibling", GroupSelector("web"), GroupSelector("ops"), false},
		// A selector resolving to nothing reaches nothing — the safe direction,
		// same as Covers.
		{"a renamed-away group reaches nothing", GroupSelector("ghost"), GroupSelector("devtools"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act + Assert
			if got := tc.held.Reaches(tc.want, paths); got != tc.reaches {
				t.Errorf("%s.Reaches(%s) = %v, want %v", tc.held, tc.want, got, tc.reaches)
			}
		})
	}
}

// The realm file is the source of truth, and every role in it is canonical:
// the deprecated spellings were deleted from the realm and from every reader in
// one change, so a name this package cannot parse is a role nothing enforces.
func TestEveryCommittedRealmRoleIsCanonical(t *testing.T) {
	// Arrange
	path := filepath.Join("..", "..", "example", "realm", "parts", "10-roles.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc struct {
		Roles map[string]string `yaml:"roles"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	// Without this the test passes vacuously the day the part changes shape,
	// which is the one way it can stop being a check at all.
	if len(doc.Roles) == 0 {
		t.Fatalf("%s declares no roles — has the part changed shape?", path)
	}

	// Act + Assert
	for name := range doc.Roles {
		if _, err := ParseRole(name); err != nil {
			t.Errorf("committed realm role %q does not parse: %v", name, err)
		}
	}
}
