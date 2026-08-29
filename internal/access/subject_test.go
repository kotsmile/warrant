package access

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestParseSubject(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want Subject
		ok   bool
	}{
		{"handle", "alice", User("alice"), true},
		{"bot handle", "bot-warrant", User("bot-warrant"), true},
		{"service account", "service-account-warrant", User("service-account-warrant"), true},
		{"root group", "/acme", Group("/acme"), true},
		{"nested group", "/acme/web/role-developer",
			Group("/acme/web/role-developer"), true},
		// A segment with no kind prefix is still a name — the tree is migrated,
		// but nothing in the parser depends on every segment carrying one.
		{"unprefixed segment", "/acme/plain", Group("/acme/plain"), true},

		{"empty", "", Subject{}, false},
		{"too short", "ab", Subject{}, false},
		{"uppercase handle", "Kotsmile", Subject{}, false},
		{"handle with a space", "kot smile", Subject{}, false},
		// A trailing slash would make /acme/ and /acme two spellings
		// of one group, and every grant is keyed by the string.
		{"trailing slash", "/acme/", Subject{}, false},
		{"double slash", "/acme//web", Subject{}, false},
		{"bare slash", "/", Subject{}, false},
		{"uppercase segment", "/acme/Web", Subject{}, false},
		{"handle with a leading dot", ".alice", Subject{}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, err := ParseSubject(tc.in)

			// Assert
			if tc.ok {
				if err != nil {
					t.Fatalf("ParseSubject(%q): %v", tc.in, err)
				}
				if got != tc.want {
					t.Errorf("ParseSubject(%q) = %+v, want %+v", tc.in, got, tc.want)
				}
				if got.String() != tc.in {
					t.Errorf("String() = %q, want the input back", got.String())
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseSubject(%q) = %+v, want an error", tc.in, got)
			}
			if !errors.Is(err, ErrNotASubject) && !errors.Is(err, ErrNotARole) {
				t.Errorf("error wraps neither sentinel: %v", err)
			}
		})
	}
}

func TestGroupAncestors(t *testing.T) {
	// Act
	got := GroupAncestors("/acme/ops/devtools")

	// Assert — nearest first, the root included, "/" never.
	want := []string{"/acme/ops/devtools", "/acme/ops", "/acme"}
	if !slices.Equal(got, want) {
		t.Errorf("GroupAncestors = %q, want %q", got, want)
	}
}

// A group selector names a group by NAME, matched as a SUFFIX of its path. The
// short form is the ordinary one; a longer one exists for a name two groups
// share, and a name that matches two groups is an ERROR rather than a pick.
func TestResolveGroup(t *testing.T) {
	// The tree as it is: group nodes carry ``, role bundles carry `role-`, and a
	// selector names either by the bare name.
	tree := []string{
		"/acme",
		"/acme/role-admin",
		"/acme/web",
		"/acme/web/role-developer",
		"/acme/web/role-keeper",
		"/acme/ops",
		"/acme/ops/role-admin",
		"/acme/ops/role-developer",
		"/acme/ops/devtools",
		"/acme/ops/role-keeper",
	}
	cases := []struct {
		selector string
		want     string
		ok       bool
	}{
		// The bare root, which never goes through the suffix match at all.
		{"group", "/acme", true},
		{"group.web", "/acme/web", true},
		// The name, wherever it sits — and whichever kind of node it is. The
		// selector says `devtools`, the tree says `devtools`.
		{"group.devtools", "/acme/ops/devtools", true},
		{"group.web.developer", "/acme/web/role-developer", true},
		{"group.ops.keeper", "/acme/ops/role-keeper", true},
		// `developer` is two groups. Picking one silently is the failure this
		// refuses: the wrong team's admin would end up deciding.
		{"group.developer", "", false},
		{"group.admin", "", false},
		{"group.nosuch", "", false},
		// A suffix has to be contiguous and end the path.
		{"group.web.keeper.extra", "", false},
		{"group.admin.web", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.selector, func(t *testing.T) {
			// Arrange
			sel, err := ParseRole("warrant:" + tc.selector + ":admin")
			if err != nil {
				t.Fatalf("ParseRole: %v", err)
			}

			// Act
			got, err := ResolveGroup(sel.Selector, tree)

			// Assert
			if !tc.ok {
				if err == nil {
					t.Fatalf("ResolveGroup(%s) = %q, want an error", tc.selector, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveGroup(%s): %v", tc.selector, err)
			}
			if got != tc.want {
				t.Errorf("ResolveGroup(%s) = %q, want %q", tc.selector, got, tc.want)
			}
		})
	}
}

// An ambiguous name says which groups it matched, or the person filing the
// request has nothing to lengthen it with.
func TestAmbiguousSelectorNamesTheCandidates(t *testing.T) {
	// Arrange
	tree := []string{
		"/acme", "/acme/web/role-developer", "/acme/ops/role-developer",
	}

	// Act
	_, err := ResolveGroup(GroupSelector("developer"), tree)

	// Assert
	if !errors.Is(err, ErrAmbiguousGroup) {
		t.Fatalf("err = %v, want ErrAmbiguousGroup", err)
	}
	for _, want := range []string{
		"/acme/web/role-developer", "/acme/ops/role-developer",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %s: %v", want, err)
		}
	}
}

// The inverse: the group picker sends a PATH, and warrant writes the shortest
// unambiguous name for it — so the realm's role names stay short, and only a
// shared name grows a segment.
func TestSelectorForGroup(t *testing.T) {
	tree := []string{
		"/acme",
		"/acme/role-admin",
		"/acme/web",
		"/acme/web/role-developer",
		"/acme/ops",
		"/acme/ops/role-admin",
		"/acme/ops/role-developer",
		"/acme/ops/devtools",
	}
	cases := []struct {
		path string
		want string
		ok   bool
	}{
		{"/acme", "group", true},
		{"/acme/web", "group.web", true},
		{"/acme/ops/devtools", "group.devtools", true},
		// `developer` and `admin` are each two nodes, so one more segment.
		{"/acme/web/role-developer", "group.web.developer", true},
		{"/acme/ops/role-admin", "group.ops.admin", true},
		{"/acme/nosuch", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			// Act
			got, err := SelectorForGroup(tc.path, tree)

			// Assert
			if !tc.ok {
				if err == nil {
					t.Fatalf("SelectorForGroup(%q) = %s, want an error", tc.path, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SelectorForGroup(%q): %v", tc.path, err)
			}
			if got.String() != tc.want {
				t.Errorf("SelectorForGroup(%q) = %s, want %s", tc.path, got, tc.want)
			}
			// And it round-trips: the name warrant writes resolves back to the
			// group the picker sent.
			back, err := ResolveGroup(got, tree)
			if err != nil || back != tc.path {
				t.Errorf("%s resolves back to %q (%v), want %q", got, back, err, tc.path)
			}
		})
	}
}

// The authorisation question: containment in the TREE, not in the strings.
// `group.ops` and `group.devtools` look unrelated and one contains the other.
func TestHolds(t *testing.T) {
	tree := []string{
		"/acme", "/acme/web", "/acme/web/role-developer",
		"/acme/ops", "/acme/ops/devtools",
		"/acme/ops/role-developer",
	}
	cases := []struct {
		held, want string
		ok         bool
	}{
		{"org:group.ops:admin", "org:group.devtools:admin", true},
		{"org:group.web:admin", "org:group.web.developer:admin", true},
		{"org:group:admin", "org:group.devtools:admin", true},
		{"org:group.devtools:admin", "org:group.devtools:admin", true},
		// The root selector covers the whole tree.
		{"wiki:group:write", "wiki:group.web:write", true},
		// Downwards only: a child does not cover its parent, and siblings do
		// not cover each other.
		{"org:group.devtools:admin", "org:group.ops:admin", false},
		{"org:group.web:admin", "org:group.devtools:admin", false},
		// Access is not a hierarchy: admin does not contain write, and write
		// does not contain read.
		{"wiki:group:admin", "wiki:group.web:write", false},
		{"wiki:group:write", "wiki:group.web:read", false},
		// A selector naming no group covers nothing — the safe direction for a
		// group that has been renamed away.
		{"org:group.nosuch:admin", "org:group.devtools:admin", false},
	}

	for _, tc := range cases {
		t.Run(tc.held+" -> "+tc.want, func(t *testing.T) {
			// Act
			got := Holds(tc.held, tc.want, tree)

			// Assert
			if got != tc.ok {
				t.Errorf("Holds(%q, %q) = %v, want %v", tc.held, tc.want, got, tc.ok)
			}
		})
	}
}

// A path segment carries the node's kind; a selector qualifier does not. Both
// halves of that split are checked here, because getting it wrong in either
// direction is silent: a path refused for its prefix blocks every request, and
// a selector allowed to carry one would name a node by a string no picker
// produces.
func TestGroupPathsCarryTheKindPrefixAndSelectorsDoNot(t *testing.T) {
	for _, path := range []string{
		"/acme",
		"/acme/ops/devtools",
		"/acme/web/role-developer",
		// An unprefixed segment is still a name — the tree is migrated, but
		// nothing here depends on every segment carrying a prefix.
		"/acme/plain",
	} {
		if err := ValidGroupPath(path); err != nil {
			t.Errorf("ValidGroupPath(%q) = %v, want a valid path", path, err)
		}
	}
	for _, path := range []string{"/acme/UPPER", "/acme/x:name", "/acme/"} {
		if err := ValidGroupPath(path); err == nil {
			t.Errorf("ValidGroupPath(%q) accepted a bad segment", path)
		}
	}

	// A selector names the node by its bare name; the prefix belongs to the
	// tree and never to a role.
	if _, err := ParseRole("wiki:group.g:web:read"); err == nil {
		t.Error("a selector carrying a kind prefix was accepted")
	}
	if _, err := ParseRole("wiki:group.web:read"); err != nil {
		t.Errorf("the bare name was refused: %v", err)
	}
}

// The machines' namespaces. The account lifecycle refuses both, so this is what
// stands between an onboarding request and an account nobody can ever sign in
// as — and a person whose handle merely CONTAINS one of the words has to keep
// working, which is why it is a prefix rather than a substring.
func TestIsMachineHandle(t *testing.T) {
	// Arrange
	cases := map[string]bool{
		"bot-warrant":          true,
		"bot-ops":              true,
		"service-account-wiki": true,
		"alice":                false,
		"bob":                  false,
		// Not a prefix: a person is not a machine because their name has one
		// of the words somewhere in it.
		"robot-arm":     false,
		"my-bot-friend": false,
	}

	for handle, want := range cases {
		t.Run(handle, func(t *testing.T) {
			// Act + Assert
			if got := IsMachineHandle(handle); got != want {
				t.Errorf("IsMachineHandle(%q) = %v, want %v", handle, got, want)
			}
		})
	}
}
