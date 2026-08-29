// Package access is the role vocabulary — the one place that knows how a realm
// role name is built, what the parts may say, and which older spellings still
// mean the same thing.
//
// The rule:
//
//	<system>:<selector>:<access>
//
//	selector := system | user | group[.<name>[.<name>…]] | project.<name> | app.<name>
//
// The middle segment is a SELECTOR: it names the things the role reaches. A
// group selector names a group by NAME — `group.devtools` is the devtools
// group, wherever it sits — and the name is matched as a SUFFIX of the group's
// path, so /acme/ops/devtools answers to it. `group` alone is the root and
// everything inside it. A longer selector exists for a name two groups share:
// `group.web.developer` and `group.ops.developer`.
//
// A role over a group covers the groups inside it, which is how Keycloak
// already grants roles down the tree — but that containment is a fact about the
// TREE and not about the strings, since `group.ops` and `group.devtools` look
// unrelated. Everything that resolves or compares a group selector therefore
// takes the tree's paths, and an ambiguous name is an error rather than a pick.
//
// Parsing stays generic: any depth is legal and there is no table of known
// groups, so a selector for a group that does not exist is a role nobody can
// hold rather than a name nobody can parse.
//
// There is no hierarchy in ACCESS for AUTHORIZATION: `manage` does not contain
// `write`, `write` does not contain `read`, and a rule meaning "manage or
// better" spells every level out — that is the realm's decision, not this
// package's. The one comparison of two accesses here is the catalogue ladder
// (Access.AtLeast), and it exists for LISTING: a search asking for "at least
// read" is a different question from "may this token pass", and nothing that
// decides a request or gates an endpoint may use it.
package access

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrNotARole is the base of every parse failure, so a caller can tell "this
// string is not a role" from "this role names a system I do not serve" with
// errors.Is rather than by reading the message.
var ErrNotARole = errors.New("not a role")

// RootGroup is the path a bare `group` selector names — the realm's root group,
// which every account is under. It is a property of the DEPLOYMENT rather than
// of this package — every organisation names its own root — so it is a
// variable, assigned once at boot from `realm.root_group` before anything
// parses a role. The default matches the example realm shipped in example/.
var RootGroup = "/acme"

// The prefixes a node's name carries to say what it IS.
//
// The tree spells the kind and the selector does not: a path segment is
// `web` or `role-developer`, and the selector that names it is just `web` or
// `developer`. That split is the point — a person writing a role says the name
// they know, and the tree is where "is this a group or a bundle of roles"
// lives, in one place, checkable.
//
// A ROLE node takes no children. It is a leaf by definition: it exists to carry
// grants and members, and a group hanging beneath one would be a group whose
// parent is not a group.
const (
	// NodeGroupPrefix is empty on purpose: a group is the ordinary node, so it
	// carries its bare name. The constant survives so the "what marks a node"
	// decision still has exactly one home.
	NodeGroupPrefix = ""
	// NodeRolePrefix marks a node that is a bundle of roles — a leaf.
	NodeRolePrefix = "role-"
)

// NodeName is a path segment without its kind prefix — the name a selector
// uses, and the name a person reads.
func NodeName(segment string) string {
	return strings.TrimPrefix(segment, NodeRolePrefix)
}

// IsRoleNode reports whether a path segment names a role bundle rather than a
// group.
func IsRoleNode(segment string) bool { return strings.HasPrefix(segment, NodeRolePrefix) }

// IsRoleGroupPath reports whether a whole path ends in a role node.
func IsRoleGroupPath(path string) bool { return IsRoleNode(GroupLeaf(path)) }

// System is the application a role is about.
//
// The set is NOT closed here any more: this package parses any well-formed
// system name, and which systems exist is the realm's own declaration —
// admin/argocd/charts/keycloak-realm/systems.yaml, loaded by realm.Model and
// checked by the service when a request is made. Parsing stays generic for the
// same reason it does for group selectors: a role naming a system that is not
// declared is a role warrant refuses to GRANT, not a name nobody can read —
// tokens, audits and listings still have to render it.
//
// Two systems keep compiled names, because their names carry code: org's
// accesses and argocd's selectors are semantics, not vocabulary.
type System string

// The systems whose semantics live in this package (BuiltinSystem).
const (
	// SystemOrg is the organization — the platform itself rather than an
	// application on it.
	//
	// It exists because "may approve anything" and "administers warrant" are two
	// powers that were one role for as long as warrant was the only thing that
	// decided anything. They are not the same: warrant:system:admin is the admin
	// of ONE application — it decides who holds warrant:* the way
	// wiki:system:admin decides who holds wiki:* — and org:system:admin is
	// the one above every system, which is what an emergency approval needs.
	// Folding them together meant the person who could change warrant's own
	// access was, by construction, the person who could approve everything.
	//
	// org also owns the two things that are the ORGANIZATION's and no
	// application's: the group tree (org:group.<name>:admin is the owner of one
	// part of it — the tier that used to be spelled warrant:group.<name>:admin)
	// and the accounts themselves (org:system:user.create / user.delete).
	SystemOrg    System = "org"
	SystemArgoCD System = "argocd"
)

// BuiltinSystem reports whether a system's semantics are compiled into warrant
// rather than declared in the realm's systems.yaml. These two exist whatever
// the file says, and the file refuses to redeclare them.
func BuiltinSystem(s System) bool { return s == SystemOrg || s == SystemArgoCD }

// SelectorKind is which kind of thing a role reaches.
type SelectorKind string

// The selector kinds.
const (
	// SelectorSystem is the whole of one system. It takes no qualifier.
	SelectorSystem SelectorKind = "system"
	// SelectorGroup is a group and everything inside it, named by the shortest
	// unambiguous SUFFIX of its path: `group` is /acme, `group.devtools` is
	// /acme/ops/devtools, `group.web.developer` is one of two groups
	// called developer.
	SelectorGroup SelectorKind = "group"
	// SelectorApp is one ArgoCD application. Only argocd has applications, so
	// only argocd may use it; `wiki:app.x:read` would be a role whose
	// object does not exist.
	SelectorApp SelectorKind = "app"
	// SelectorProject is one ArgoCD AppProject, by its flat name.
	//
	// It is argocd's and nobody else's, for the same reason app is: a selector
	// names an object INSIDE the system, and ArgoCD's objects are projects and
	// applications. It has no groups of its own — `argocd:group.web` was an
	// indirection ("the project that group owns") nobody could guess from the
	// string, which is why it is being renamed to this.
	SelectorProject SelectorKind = "project"
	// SelectorUser is your own things — the secrets you made, and nothing else.
	// It takes no qualifier: the qualifier would be you.
	SelectorUser SelectorKind = "user"
)

// Selector is the middle segment.
//
// Qualifier is a STRING rather than a slice of segments so that a Role stays
// comparable with ==, which every test, every dedup and every map key here
// relies on. Segments() is the split when the pieces are what is wanted.
type Selector struct {
	Kind SelectorKind
	// Qualifier is the dotted name for a group ("devtools", "web.developer"),
	// the application name for an app, and empty for system, user and the ROOT
	// group — which is not a missing value: `group` with no qualifier is the
	// whole tree, deliberately spellable.
	Qualifier string
}

// The selectors that take no qualifier, as values.
var (
	// SystemWide reaches all of one system.
	SystemWide = Selector{Kind: SelectorSystem}
	// OwnThings is the user selector.
	OwnThings = Selector{Kind: SelectorUser}
	// AllGroups is the root group and everything under it.
	AllGroups = Selector{Kind: SelectorGroup}
)

// Group builds a group selector from a dotted qualifier ("" is the root).
func GroupSelector(qualifier string) Selector {
	return Selector{Kind: SelectorGroup, Qualifier: qualifier}
}

// AppSelector builds an application selector.
func AppSelector(name string) Selector { return Selector{Kind: SelectorApp, Qualifier: name} }

// ProjectSelector builds an ArgoCD project selector.
func ProjectSelector(name string) Selector {
	return Selector{Kind: SelectorProject, Qualifier: name}
}

// String renders the selector as it appears in a role name.
func (s Selector) String() string {
	if s.Qualifier == "" {
		return string(s.Kind)
	}
	return string(s.Kind) + "." + s.Qualifier
}

// Segments is the qualifier split on dots, empty for a selector without one.
func (s Selector) Segments() []string {
	if s.Qualifier == "" {
		return nil
	}
	return strings.Split(s.Qualifier, ".")
}

// Leaf is the last segment — the name a group is known by on its own, and what
// ArgoCD names its AppProject after. "acme" for the root group.
func (s Selector) Leaf() string {
	segs := s.Segments()
	if len(segs) == 0 {
		if s.Kind == SelectorGroup {
			return strings.TrimPrefix(RootGroup, "/")
		}
		return ""
	}
	return segs[len(segs)-1]
}

// A group selector names a group by NAME, and the name is a SUFFIX of its path.
//
// `group.devtools` is /acme/ops/devtools — the name is unique across the
// tree by convention, so the short spelling is the ordinary one and the path is
// not repeated in every role that mentions it. A longer selector exists for the
// day a name is not unique: `group.web.developer` and `group.ops.developer`
// are two `developer` groups told apart by one more segment.
//
// The consequence worth being clear about: a selector cannot be resolved
// without the group tree. It is a NAME, and names are looked up. Everything
// below therefore takes the tree's paths — from realm.Model.GroupPaths — rather
// than pretending the string is enough, and an ambiguous name is an ERROR
// rather than a pick: two groups called `developer` and a grant naming one of
// them is a request whose author has to say which, not a coin to toss.

// ErrAmbiguousGroup is returned when a selector names more than one group.
var ErrAmbiguousGroup = errors.New("names more than one group")

// ErrNoSuchGroup is returned when it names none.
var ErrNoSuchGroup = errors.New("names no group")

// ResolveGroup is the group path a selector names, given the tree.
//
// The bare `group` selector is the root and does not go through the suffix
// match at all: it is the one selector whose meaning is "everything", and it
// stays true of a tree whose shape has changed.
func ResolveGroup(sel Selector, paths []string) (string, error) {
	if sel.Kind != SelectorGroup {
		return "", fmt.Errorf("%s is not a group selector: %w", sel, ErrNotARole)
	}
	if sel.Qualifier == "" {
		return RootGroup, nil
	}

	want := sel.Segments()
	var hits []string
	for _, p := range paths {
		if hasSuffix(pathNames(p), want) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return "", fmt.Errorf("%s %w", sel, ErrNoSuchGroup)
	default:
		return "", fmt.Errorf("%s %w (%s) — add the enclosing group to say which",
			sel, ErrAmbiguousGroup, strings.Join(hits, ", "))
	}
}

// SelectorForGroup is the SHORTEST unambiguous selector for a group path.
//
// It is what turns a group the picker sent into the role name warrant commits,
// and short is the point: /acme/ops/devtools becomes `group.devtools`, and
// only a name that two groups share grows a segment. Producing the longest form
// everywhere would be equally correct and would make every role name in the
// realm carry a path that is already in the group tree.
func SelectorForGroup(path string, paths []string) (Selector, error) {
	if path == RootGroup {
		return AllGroups, nil
	}
	segs := pathNames(path)
	if len(segs) == 0 || path == "" {
		return Selector{}, fmt.Errorf("%q %w", path, ErrNoSuchGroup)
	}

	for n := 1; n <= len(segs); n++ {
		suffix := segs[len(segs)-n:]
		matches := 0
		for _, p := range paths {
			if hasSuffix(pathNames(p), suffix) {
				matches++
			}
		}
		if matches == 1 {
			return GroupSelector(strings.Join(suffix, ".")), nil
		}
	}
	// Unreachable for a path that is IN the tree — a full path matches only
	// itself — so this is the "that group does not exist" answer.
	return Selector{}, fmt.Errorf("%q %w", path, ErrNoSuchGroup)
}

// pathNames splits a group path into the NAMES of its segments — the prefix
// stripped from each. It is what makes `group.devtools` resolve
// /acme/ops/devtools: a selector names a node by the name a person
// uses, and the tree is where the kind is spelled.
func pathNames(path string) []string {
	raw := strings.Split(strings.TrimPrefix(path, "/"), "/")
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		out = append(out, NodeName(seg))
	}
	return out
}

func hasSuffix(segments, suffix []string) bool {
	if len(suffix) > len(segments) {
		return false
	}
	return slices.Equal(segments[len(segments)-len(suffix):], suffix)
}

// Covers reports whether holding `held` is enough to satisfy `want`.
//
// For anything but a group it is equality. For a group it is CONTAINMENT in the
// tree — an admin of /acme/ops decides for /acme/ops/devtools — which
// is why the tree has to be passed in: `group.ops` and `group.devtools` are
// two names whose relationship is not visible in either string.
//
// A selector that resolves to nothing covers nothing. That is the safe
// direction: a role naming a group that has been renamed away stops granting
// rather than starts granting everything.
func (r Role) Covers(want Role, paths []string) bool {
	if r.System != want.System || r.Access != want.Access {
		return false
	}
	if r.Selector.Kind != want.Selector.Kind {
		return false
	}
	if r.Selector.Kind != SelectorGroup {
		return r.Selector.Qualifier == want.Selector.Qualifier
	}
	return groupContains(r.Selector, want.Selector, paths)
}

// groupContains reports whether group selector `held` names `want`'s group or
// an ancestor of it. A selector that resolves to nothing contains nothing —
// the safe direction, as Covers explains.
func groupContains(held, want Selector, paths []string) bool {
	if held.Qualifier == "" {
		return true // the root covers the whole tree, whatever its shape
	}
	h, err := ResolveGroup(held, paths)
	if err != nil {
		return false
	}
	w, err := ResolveGroup(want, paths)
	if err != nil {
		return false
	}
	return w == h || strings.HasPrefix(w, h+"/")
}

// Reaches reports whether this selector reaches everything `want` does — the
// widening the access CATALOGUE applies, not an authorization rule (Covers is
// that, and it never crosses kinds). The system selector reaches the whole
// system whatever the asked kind, a group reaches the groups inside it, and
// everything else reaches only itself: warrant holds no map of which
// applications sit in which project, so `project.web` deliberately does not
// claim `app.web-api`.
func (s Selector) Reaches(want Selector, paths []string) bool {
	if s.Kind == SelectorSystem {
		return true
	}
	if s.Kind != want.Kind {
		return false
	}
	if s.Kind != SelectorGroup {
		return s.Qualifier == want.Qualifier
	}
	return groupContains(s, want, paths)
}

// Access is the last segment: how much.
type Access string

// The access levels. DISJOINT by design: read does not contain guest, write
// does not contain read — an account meaning both holds both, and no service
// infers one from the other. No hierarchy — see the package comment.
const (
	// AccessGuest sees that an object exists and its shape, never its content
	// (wiki: a delegated secret's keys, reveal refused).
	AccessGuest Access = "guest"
	// AccessRead reads the objects in scope, and nothing else.
	AccessRead Access = "read"
	// AccessWrite creates, changes and runs in scope — and deliberately does
	// NOT read: read+write is two roles.
	AccessWrite Access = "write"
	// AccessManage operates the application itself — everything in it plus its
	// own settings (Grafana org Admin; wiki: every secret, delegation on
	// secrets you do not own, the audit feed; billing: every workflow and the
	// repository refresh). Operational only: it approves nothing.
	AccessManage Access = "manage"
	// AccessAdmin approves grants within <system>:<selector> and everything
	// inside it. It is enforced ONLY by warrant — an admin role opens no
	// endpoint of the system it names.
	AccessAdmin Access = "admin"

	// The org-only action accesses: onboarding and offboarding an account.
	// They take the system selector and belong to no ladder — a floor search
	// neither lists them nor is satisfied by them.
	AccessUserCreate Access = "user.create"
	AccessUserDelete Access = "user.delete"
)

// Accesses is every access a grant may carry, weakest first. The order is
// what AtLeast reads and what a UI's dropdown shows; no authorization decision
// reads it. The action accesses are not levels and are listed after the
// ladder.
func Accesses() []Access {
	return []Access{
		AccessGuest, AccessRead, AccessWrite, AccessManage, AccessAdmin,
		AccessUserCreate, AccessUserDelete,
	}
}

// ladder ranks the levels for AtLeast. The action accesses are absent on
// purpose: "at least user.create" is not a question.
var ladder = map[Access]int{
	AccessGuest:  0,
	AccessRead:   1,
	AccessWrite:  2,
	AccessManage: 3,
	AccessAdmin:  4,
}

// AtLeast reports whether access a sits at or above b on the ladder. It is the
// CATALOGUE's ordering and nothing else's (see the package comment): a search
// for "at least read" lists write, manage and admin too, while an
// authorization rule meaning that still spells every access out. An access not
// on the ladder is at least nothing, and nothing is at least it.
func (a Access) AtLeast(b Access) bool {
	ai, aok := ladder[a]
	bi, bok := ladder[b]
	return aok && bok && ai >= bi
}

// Role is one realm role, parsed.
type Role struct {
	System   System
	Selector Selector
	Access   Access
}

// String renders the canonical spelling. It round-trips through ParseRole for
// every role ParseRole accepts.
func (r Role) String() string {
	return string(r.System) + ":" + r.Selector.String() + ":" + string(r.Access)
}

// ParseRole reads the canonical spelling and nothing else.
//
// Older spellings go through Normalize. Keeping the two apart is what stops a
// legacy name from being accepted where a NEW grant is being written: warrant
// must never commit `wiki:write` into the realm, however happily it reads one
// out of a token.
func ParseRole(name string) (Role, error) {
	parts := strings.Split(name, ":")
	if len(parts) != 3 {
		return Role{}, fmt.Errorf("%q: want <system>:<selector>:<access>: %w", name, ErrNotARole)
	}

	r := Role{System: System(parts[0]), Access: Access(parts[2])}
	selector, err := ParseSelector(parts[1])
	if err != nil {
		return Role{}, fmt.Errorf("%q: %w", name, err)
	}
	r.Selector = selector
	if err := r.Validate(); err != nil {
		return Role{}, fmt.Errorf("%q: %w", name, err)
	}
	return r, nil
}

// MustParseRole is ParseRole for a constant written in this repository — a
// table entry, a test fixture. It panics, because the alternative is an `err`
// nobody can act on for a string that cannot vary at runtime.
func MustParseRole(name string) Role {
	r, err := ParseRole(name)
	if err != nil {
		panic(err)
	}
	return r
}

// ParseSelector reads one selector segment on its own — the shape a search
// filter arrives in, with no system or access around it. A selector parsed
// here has not been checked against a system: Role.Validate is where
// `wiki:project.x` is refused, and a caller holding only the selector has no
// system to refuse it for.
func ParseSelector(s string) (Selector, error) {
	kind, qualifier, qualified := strings.Cut(s, ".")
	sel := Selector{Kind: SelectorKind(kind), Qualifier: qualifier}
	switch sel.Kind {
	case SelectorSystem, SelectorUser:
		if qualified {
			return Selector{}, fmt.Errorf("selector %s takes no qualifier: %w", kind, ErrNotARole)
		}
	case SelectorGroup:
		// A bare `group` is legal and means the root: the whole tree is a thing
		// a role can reach, and spelling it out beats a wildcard.
		if !qualified {
			return sel, nil
		}
		if qualifier == "" {
			return Selector{}, fmt.Errorf("selector %q has a trailing dot: %w", s, ErrNotARole)
		}
		for _, seg := range strings.Split(qualifier, ".") {
			if err := validQualifier(seg); err != nil {
				return Selector{}, err
			}
		}
	case SelectorApp, SelectorProject:
		// One name, not a path: ArgoCD applications and projects are flat, so
		// `app.a.b` and `project.a.b` are selectors nothing could resolve.
		if !qualified || qualifier == "" {
			return Selector{}, fmt.Errorf("selector %s needs a name (%s.<name>): %w",
				kind, kind, ErrNotARole)
		}
		if strings.Contains(qualifier, ".") {
			return Selector{}, fmt.Errorf("selector %q: a%s %s is one name, not a path: %w",
				s, map[SelectorKind]string{SelectorApp: "n", SelectorProject: ""}[sel.Kind],
				kind, ErrNotARole)
		}
		if err := validQualifier(qualifier); err != nil {
			return Selector{}, err
		}
	default:
		return Selector{}, fmt.Errorf("unknown selector %q: %w", s, ErrNotARole)
	}
	return sel, nil
}

// validQualifier bounds one segment to what a Keycloak group name and an ArgoCD
// application name have in common. `*` is refused here rather than anywhere
// else, which is what keeps a wildcard unreachable from input — the root group
// selector is how "everything" is spelled, and it is spelled deliberately.
func validQualifier(name string) error {
	if name == "" {
		return fmt.Errorf("empty name segment: %w", ErrNotARole)
	}
	if len(name) > 63 {
		return fmt.Errorf("name %q is longer than 63 characters: %w", name, ErrNotARole)
	}
	for i, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(name)-1:
		default:
			return fmt.Errorf("name %q: only a-z, 0-9 and inner hyphens: %w", name, ErrNotARole)
		}
	}
	return nil
}

// Validate checks the parts against the closed sets. It is separate from
// ParseRole so a Role built in Go — by the SPA's filter form, say — is held to
// the same rules as one read off a token.
func (r Role) Validate() error {
	// The system's NAME is held to the same shape as every other segment;
	// whether it is declared is the realm's question, asked with a model in
	// hand (realm.Model.HasSystem) — a parser cannot know what a checkout says.
	if err := validQualifier(string(r.System)); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if !validAccess(r.Access) {
		return fmt.Errorf("unknown access %q: %w", r.Access, ErrNotARole)
	}
	// org is the organization, not an application: nothing in it is readable or
	// writable, so its accesses are the ones about ACCESS itself — approval,
	// and the account lifecycle.
	if r.System == SystemOrg {
		switch r.Access {
		case AccessAdmin:
			if r.Selector.Kind != SelectorSystem && r.Selector.Kind != SelectorGroup {
				return fmt.Errorf("org:%s:admin: org approves the whole platform (system) or one group's part of it (group.<name>), not %s: %w",
					r.Selector, r.Selector.Kind, ErrNotARole)
			}
		case AccessUserCreate, AccessUserDelete:
			if r.Selector.Kind != SelectorSystem {
				return fmt.Errorf("org:%s:%s: the account lifecycle is org-wide — only org:system:%s: %w",
					r.Selector, r.Access, r.Access, ErrNotARole)
			}
		default:
			return fmt.Errorf("org:%s:%s: org has nothing to %s — its accesses are admin, user.create and user.delete: %w",
				r.Selector, r.Access, r.Access, ErrNotARole)
		}
	}
	// …and the account lifecycle is org's alone: wiki:system:user.create
	// would name an operation wiki does not perform.
	if (r.Access == AccessUserCreate || r.Access == AccessUserDelete) && r.System != SystemOrg {
		return fmt.Errorf("%s is org's only, not %s's: %w", r.Access, r.System, ErrNotARole)
	}
	switch r.Selector.Kind {
	case SelectorSystem, SelectorUser:
	case SelectorGroup:
		// ArgoCD has no groups of its own: its objects are projects and
		// applications, and a role naming a Keycloak group would be reaching
		// for something ArgoCD cannot resolve.
		if r.System == SystemArgoCD {
			return fmt.Errorf(
				"argocd has no groups of its own — write project.%s, "+
					"the AppProject those apps live in: %w",
				r.Selector.Qualifier, ErrNotARole)
		}
	case SelectorApp, SelectorProject:
		// A selector names an object inside the system, and applications and
		// projects are ArgoCD's. A role naming one anywhere else names an
		// object its system cannot resolve, so nothing would ever enforce it —
		// and `wiki:project.x:read` is a mistake a person makes, so the
		// message says whose selector it is.
		if r.System != SystemArgoCD {
			return fmt.Errorf("selector %s.<name> is argocd's only, not %s's: %w",
				r.Selector.Kind, r.System, ErrNotARole)
		}
	default:
		return fmt.Errorf("unknown selector %q: %w", r.Selector.Kind, ErrNotARole)
	}
	return nil
}

func validAccess(a Access) bool {
	for _, known := range Accesses() {
		if known == a {
			return true
		}
	}
	return false
}
