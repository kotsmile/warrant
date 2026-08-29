package realm

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/kotsmile/warrant/internal/access"
)

// The realm as warrant reads and writes it.
//
// Model sits on top of the YAML parts and knows the three warrant-owned ones by
// shape: the role definitions, the group tree and the accounts. Everything it
// does is a whole-file rewrite from the document it parsed, so a grant is the
// lines it changed and nothing else.
//
// It is also the READ model behind the API: the group tree with its roles, who
// holds a role, what an account has and where each of its roles comes from. It
// answers those from the CHECKOUT rather than from Keycloak on purpose —
// Keycloak is downstream of these files, so the checkout is what a pending
// request will be applied to, and a UI that showed the live realm instead would
// show a state warrant is about to overwrite.
//
// One consequence of a bot owning three files: hand-written comments in them do
// not survive. yaml.v3 keeps comments through a round trip but not blank lines,
// and warrant rewrites these three on every approval — so the parts it owns
// carry no formatting anybody is attached to. The "why" for a role lives in its
// `description` field, which travels into Keycloak, and the rest lives in
// 00-core.yaml and README.md, which warrant never touches.

// The part files, by the owner-split the realm README describes.
const (
	// PartCore is people's. warrant reads it, merges it and never writes it.
	PartCore = "00-core.yaml"
	// PartRoles holds the roles, one `<name>: <description>` per line.
	PartRoles = "10-roles.yaml"
	// PartGroups holds the group tree and the roles each group grants.
	PartGroups = "20-groups.yaml"
	// PartUsers holds the accounts and their memberships.
	PartUsers = "30-users.yaml"
)

// File is one file warrant would write, addressed the way the repository sees
// it. Turning these into commits is gitrepo's job; producing them is this
// package's, and keeping the two apart is what lets every provisioner be tested
// without a git remote.
type File struct {
	Path string
	Data []byte
}

// Model is a loaded realm directory.
type Model struct {
	// dir is the realm directory RELATIVE to the repository root, so the files
	// this model produces are addressed the way a commit addresses them.
	dir string
	// parts is every part in merge order, whether or not warrant owns it.
	parts []loadedPart
	// The three warrant-owned documents, also present in parts.
	roles, groups, users *yaml.Node
	// systems is the declared app systems (systems.yaml, beside the parts) —
	// read-only here: people own the file, warrant only answers from it.
	systems []SystemDef
}

type loadedPart struct {
	name string
	doc  *yaml.Node
	// raw is the bytes as they were read. Only the un-owned parts keep it: they
	// are merged from source rather than re-serialised, so a hand-edited
	// 00-core.yaml — comments, blank lines and all — cannot be reformatted by a
	// grant.
	raw []byte
}

// Load reads a realm directory. `root` is the repository root; `dir` is the
// realm's path inside it.
func Load(repoRoot, dir string) (*Model, error) {
	paths, err := Parts(filepath.Join(repoRoot, dir))
	if err != nil {
		return nil, fmt.Errorf("realm parts: %w", err)
	}

	m := &Model{dir: dir}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Base(p), err)
		}
		doc, err := docOf(raw)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", filepath.Base(p), err)
		}
		name := filepath.Base(p)
		m.parts = append(m.parts, loadedPart{name: name, doc: doc, raw: raw})

		switch name {
		case PartRoles:
			m.roles = doc
		case PartGroups:
			m.groups = doc
		case PartUsers:
			m.users = doc
		}
	}

	for name, doc := range map[string]*yaml.Node{
		PartRoles: m.roles, PartGroups: m.groups, PartUsers: m.users,
	} {
		if doc == nil {
			return nil, fmt.Errorf("realm: %s is missing from %s", name, dir)
		}
	}
	if roles := m.roleMap(); roles == nil || roles.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("realm: %s has no roles mapping", PartRoles)
	}
	if mapGet(root(m.groups), "groups") == nil {
		return nil, fmt.Errorf("realm: %s has no groups sequence", PartGroups)
	}
	if mapGet(root(m.users), "users") == nil {
		return nil, fmt.Errorf("realm: %s has no users sequence", PartUsers)
	}
	if m.systems, err = loadSystems(filepath.Join(repoRoot, dir)); err != nil {
		return nil, fmt.Errorf("realm: %w", err)
	}
	return m, nil
}

// Dir is the realm directory this model was loaded from, repository-relative.
func (m *Model) Dir() string { return m.dir }

// Files is the model as files: the three parts warrant owns, re-serialised, and
// the generated realm merged from them.
//
// The generated file is produced from the parts IN MEMORY rather than from
// disk, which is the whole reason MergeParts exists: an approval rewrites two
// parts and regenerates the realm in one step, and a merge that read the files
// back would merge the versions it was about to replace.
//
// Un-owned parts are merged from their ORIGINAL bytes, so nothing a person
// wrote in 00-core.yaml is ever reformatted by a grant.
func (m *Model) Files() ([]File, error) {
	out := make([]File, 0, 4)
	merge := make([]Part, 0, len(m.parts))

	for _, p := range m.parts {
		data := p.raw
		if m.owns(p.name) {
			var err error
			if data, err = Format(p.doc); err != nil {
				return nil, fmt.Errorf("%s: %w", p.name, err)
			}
			out = append(out, File{Path: path.Join(m.dir, PartsDir, p.name), Data: data})
		}
		merge = append(merge, Part{Name: p.name, Data: data})
	}

	generated, err := MergeParts(merge)
	if err != nil {
		return nil, fmt.Errorf("regenerate %s: %w", Generated, err)
	}
	out = append(out, File{Path: path.Join(m.dir, Generated), Data: generated})
	return out, nil
}

// owns reports whether warrant writes this part.
func (m *Model) owns(name string) bool {
	return name == PartRoles || name == PartGroups || name == PartUsers
}

// ---------------------------------------------------------------- roles

// roleMap is the part's `roles` mapping: one `<name>: <description>` per role.
// The realm's own shape is a list of objects — rolesJSON is where the two meet.
func (m *Model) roleMap() *yaml.Node {
	return mapGet(root(m.roles), RolesKey)
}

// RoleDefinition is one role the realm declares.
type RoleDefinition struct {
	Name        string `json:"role"`
	Description string `json:"description,omitempty"`
}

// RoleDefinitions is every role the realm declares, in file order.
func (m *Model) RoleDefinitions() []RoleDefinition {
	pairs := m.roleMap().Content
	out := make([]RoleDefinition, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		desc, _ := text(pairs[i+1])
		out = append(out, RoleDefinition{Name: pairs[i].Value, Description: desc})
	}
	return out
}

// HasRole reports whether the realm declares this role.
func (m *Model) HasRole(name string) bool { return mapGet(m.roleMap(), name) != nil }

// EnsureRole declares a role, or updates the description of one already there.
// It reports whether anything changed, so a caller can tell a real grant from a
// re-approval of something already true.
//
// A new role is inserted at its SORTED position rather than appended, and the
// existing ones never move. Sorted insert rather than a re-sort of the whole
// mapping is a deliberate choice: re-sorting would bury a one-line grant under
// a thirty-line reordering — in the one diff whose whole purpose is being
// reviewable.
func (m *Model) EnsureRole(name, description string) bool {
	roles := m.roleMap()
	if node := mapGet(roles, name); node != nil {
		if description == "" {
			return false
		}
		if got, _ := text(node); got == description {
			return false
		}
		mapSet(roles, name, newString(description))
		return true
	}
	mapInsertSorted(roles, name, newString(description))
	return true
}

// ---------------------------------------------------------------- groups

// Group is one node of the tree as the API serves it.
type Group struct {
	Path  string   `json:"path"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
	// Members are the accounts whose own membership names THIS node, and not
	// the ones who reach it from below. Membership does not expand upwards —
	// somebody in /a/b is not a member of /a — while the roles a node grants
	// travel DOWN to them. Serving the exact set is what lets a screen say "3
	// people are in this" without that number quietly meaning something else
	// on a parent than on a leaf.
	Members  []Member `json:"members"`
	Children []Group  `json:"children"`
}

// Member is one account in a group: the handle everything else keys on, and the
// name a person reads. Both, because a roster of handles is a puzzle and a
// roster of names cannot be typed into any other field warrant has.
type Member struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
}

// Tree is the whole group tree with the roles each node grants and who is in it.
func (m *Model) Tree() []Group {
	// The accounts are walked ONCE and indexed by path rather than re-scanned
	// per node: the tree is small but the scan is not, and a per-node scan is
	// how a read view becomes quadratic in the realm.
	members := map[string][]Member{}
	for _, a := range m.Accounts() {
		for _, g := range a.Groups {
			members[g] = append(members[g], Member{Username: a.Username, Name: a.Name})
		}
	}
	return m.subtree(mapGet(root(m.groups), "groups"), "", members)
}

func (m *Model) subtree(list *yaml.Node, parent string, members map[string][]Member) []Group {
	items := seqItems(list)
	out := make([]Group, 0, len(items))
	for _, node := range items {
		name, _ := text(mapGet(node, "name"))
		p := parent + "/" + name
		in := members[p]
		if in == nil {
			in = []Member{}
		}
		out = append(out, Group{
			Path:     p,
			Name:     name,
			Roles:    strList(mapGet(node, "realmRoles")),
			Members:  in,
			Children: m.subtree(mapGet(node, "subGroups"), p, members),
		})
	}
	return out
}

// GroupPaths is every group in the tree, parents before children.
func (m *Model) GroupPaths() []string {
	var out []string
	var walk func(gs []Group)
	walk = func(gs []Group) {
		for _, g := range gs {
			out = append(out, g.Path)
			walk(g.Children)
		}
	}
	walk(m.Tree())
	return out
}

// HasGroup reports whether a path names a group in the tree.
func (m *Model) HasGroup(path string) bool { return m.groupNode(path) != nil }

// There used to be a TeamGroups here — the leaf names unique across the tree,
// which were the only ones a role's qualifier could name. It is gone with the
// convention it served: a group selector names a group by the shortest
// unambiguous suffix of its path, so resolving one is
// access.ResolveGroup against GroupPaths rather than a table of privileged
// names. HasGroup is what is left of it, and it is all that was ever needed:
// does this path exist.

func (m *Model) groupNode(target string) *yaml.Node {
	var find func(list *yaml.Node, parent string) *yaml.Node
	find = func(list *yaml.Node, parent string) *yaml.Node {
		for _, node := range seqItems(list) {
			name, _ := text(mapGet(node, "name"))
			p := parent + "/" + name
			if p == target {
				return node
			}
			if strings.HasPrefix(target, p+"/") {
				if hit := find(mapGet(node, "subGroups"), p); hit != nil {
					return hit
				}
			}
		}
		return nil
	}
	return find(mapGet(root(m.groups), "groups"), "")
}

// GroupNamed finds a GROUP node (“) by its bare NAME, wherever it sits.
//
// It exists because a GROUP's name has to be unique across the whole tree, not
// merely among siblings: a group is what a `group.<name>` selector usually
// names by its bare name, and what the console draws by it. Role bundles
// (`role-`) are deliberately not in this rule — every team has an `admin` and a
// `developer`, so their names REPEAT by design, and the longer selector form
// (`group.web.developer`) is how one is addressed when the bare name is not
// enough.
func (m *Model) GroupNamed(name string) (string, bool) {
	want := access.NodeName(name)
	for _, p := range m.GroupPaths() {
		if access.IsRoleGroupPath(p) {
			continue
		}
		if access.NodeName(leaf(p)) == want {
			return p, true
		}
	}
	return "", false
}

// CreateGroup adds an empty group at path. The parent must already exist —
// warrant creates one group per request, so a missing parent is a request that
// was filed against a tree that has since changed, not a tree to invent.
//
// A GROUP's name must not belong to another group anywhere in the tree.
// Sibling uniqueness is what Keycloak enforces and it is not enough for
// groups: the console shows a group by its bare name, so a second `devtools`
// would be two different teams drawn identically — and a `group.<name>`
// selector could not tell them apart either. A ROLE bundle (`role-`) is exempt:
// every team has an `admin` and a `developer`, the names repeat by design,
// and the longer selector form (`group.web.developer`) addresses one.
func (m *Model) CreateGroup(groupPath string) error {
	if m.HasGroup(groupPath) {
		return fmt.Errorf("group %s already exists", groupPath)
	}
	if !access.IsRoleGroupPath(groupPath) {
		if existing, taken := m.GroupNamed(leaf(groupPath)); taken {
			return fmt.Errorf("a group called %s already exists at %s — "+
				"a group's name must be unique across the whole tree, because that is "+
				"how it is shown and how a role selector names it",
				access.NodeName(leaf(groupPath)), existing)
		}
	}
	// A role node is a LEAF by definition: it exists to carry grants and
	// members, and a node hanging beneath one would be a node whose parent is
	// not a group. The tree says which is which, so this is checkable rather
	// than a convention people remember.
	if parent := groupPath[:strings.LastIndex(groupPath, "/")]; access.IsRoleGroupPath(parent) {
		return fmt.Errorf("%s is a role (%s…), and a role takes no children — "+
			"it carries grants and members and nothing hangs beneath it",
			parent, access.NodeRolePrefix)
	}
	parent := groupPath[:strings.LastIndex(groupPath, "/")]
	name := leaf(groupPath)

	var list *yaml.Node
	if parent == "" {
		list = mapGet(root(m.groups), "groups")
	} else {
		node := m.groupNode(parent)
		if node == nil {
			return fmt.Errorf("group %s: parent %s does not exist", groupPath, parent)
		}
		if mapGet(node, "subGroups") == nil {
			mapSet(node, "subGroups", newSequence())
		}
		list = mapGet(node, "subGroups")
	}

	entry := newMapping()
	mapSet(entry, "name", newString(name))
	mapSet(entry, "realmRoles", newSequence())
	// Appended, not sorted in. Sibling order under a parent is the author's —
	// `admin` sits before `web` in the committed tree, which is not
	// alphabetical and is not an accident — and re-sorting it would rewrite a
	// tree nobody asked to have rewritten. Appending is deterministic and it is
	// the only ordering rule that leaves an existing tree alone.
	seqSet(list, append(seqItems(list), entry))
	return nil
}

// DeleteGroup removes a node from the tree.
//
// It refuses a node that still CONTAINS anything — subgroups or members — and
// that is the whole design of the operation. Deleting a group deletes it in
// Keycloak (config-cli manages groups `full`; only users and flows are
// no-delete), and a group is where access comes from: one approval on a
// populated node would take every role that node grants away from everybody
// under it, and the diff a reviewer sees would be one line saying a name is
// gone. Emptying it first is a sequence of requests that each say what they do.
//
// It refuses the root for the same reason and one more: every selector in the
// realm is a suffix of a path under it.
func (m *Model) DeleteGroup(groupPath string) error {
	if err := m.CanDeleteGroup(groupPath); err != nil {
		return err
	}

	parent := parentOf(groupPath)
	list := mapGet(root(m.groups), "groups")
	if parent != "" {
		list = mapGet(m.groupNode(parent), "subGroups")
	}
	items := seqItems(list)
	for i, it := range items {
		if name, _ := text(mapGet(it, "name")); name == leaf(groupPath) {
			seqSet(list, append(items[:i:i], items[i+1:]...))
			return nil
		}
	}
	// Unreachable: groupNode found it, so it is in its parent's list.
	return fmt.Errorf("group %s is not in %s", groupPath, parent)
}

// CanDeleteGroup is DeleteGroup's precondition, asked without changing
// anything.
//
// It is separate so the SAME refusal can run when a request is made and again
// when it is approved: a group that was empty last week is a group somebody has
// since been added to, and the approver is not the person who should discover
// that.
func (m *Model) CanDeleteGroup(groupPath string) error {
	node := m.groupNode(groupPath)
	if node == nil {
		return fmt.Errorf("group %s does not exist", groupPath)
	}
	if groupPath == access.RootGroup {
		return fmt.Errorf("%s is the root of the tree and cannot be deleted", groupPath)
	}
	if kids := seqItems(mapGet(node, "subGroups")); len(kids) > 0 {
		names := make([]string, 0, len(kids))
		for _, k := range kids {
			n, _ := text(mapGet(k, "name"))
			names = append(names, n)
		}
		return fmt.Errorf("%s still contains %s — delete what is inside it first, "+
			"so that no approval removes access nobody named",
			groupPath, strings.Join(names, ", "))
	}
	if in := m.membersOf(groupPath); len(in) > 0 {
		return fmt.Errorf("%s still has %s in it — remove them first, "+
			"so that losing the group's access is a decision somebody took about them",
			groupPath, strings.Join(in, ", "))
	}
	return nil
}

// membersOf is the accounts whose OWN membership names this node.
func (m *Model) membersOf(groupPath string) []string {
	var out []string
	for _, a := range m.Accounts() {
		if slices.Contains(a.Groups, groupPath) {
			out = append(out, a.Username)
		}
	}
	return out
}

// GrantToGroup adds a realm role to a group. Reports whether anything changed.
func (m *Model) GrantToGroup(groupPath, role string) (bool, error) {
	node := m.groupNode(groupPath)
	if node == nil {
		return false, fmt.Errorf("group %s does not exist", groupPath)
	}
	return addToRoleList(node, "realmRoles", role), nil
}

// RevokeFromGroup removes a realm role from a group.
func (m *Model) RevokeFromGroup(groupPath, role string) (bool, error) {
	node := m.groupNode(groupPath)
	if node == nil {
		return false, fmt.Errorf("group %s does not exist", groupPath)
	}
	return removeFromList(mapGet(node, "realmRoles"), role), nil
}

// ---------------------------------------------------------------- users

// Account is one entry of the users sequence, as the API serves it.
type Account struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	// ServiceAccountOf is the client this account belongs to, for the service
	// accounts. Empty for a person or a bot.
	ServiceAccountOf string `json:"serviceAccountOf,omitempty"`
	// Enabled is whether the account can sign in. It is a FIELD rather than a
	// filter because offboarding disables instead of deleting (DisableUser),
	// so a disabled account stays in the file, stays in Keycloak, and has to be
	// distinguishable from a live one by everything that reads the model —
	// otherwise the second request to offboard the same person looks
	// answerable.
	Enabled bool     `json:"enabled"`
	Groups  []string `json:"groups"`
	// Roles are the ones granted DIRECTLY. What the account effectively holds,
	// with the group each role arrives through, is Grants.
	Roles []string `json:"roles"`
}

// Grant is one role an account holds and where it comes from.
type Grant struct {
	Role string `json:"role"`
	// Via is the group path the role arrives through, or "direct".
	Via string `json:"via"`
}

// ViaDirect is Grant.Via for a role granted to the account itself.
const ViaDirect = "direct"

// Accounts is every account, in file order.
func (m *Model) Accounts() []Account {
	items := seqItems(mapGet(root(m.users), "users"))
	out := make([]Account, 0, len(items))
	for _, it := range items {
		out = append(out, account(it))
	}
	return out
}

func account(node *yaml.Node) Account {
	username, _ := text(mapGet(node, "username"))
	first, _ := text(mapGet(node, "firstName"))
	last, _ := text(mapGet(node, "lastName"))
	email, _ := text(mapGet(node, "email"))
	sa, _ := text(mapGet(node, "serviceAccountClientId"))
	// Absent reads as DISABLED, which is Keycloak's own default for a user
	// representation that does not say: the safe direction is that an entry
	// somebody wrote by hand without the key grants nothing until it does.
	enabled, _ := text(mapGet(node, "enabled"))
	return Account{
		Username:         username,
		Name:             strings.TrimSpace(first + " " + last),
		Email:            email,
		ServiceAccountOf: sa,
		Enabled:          enabled == "true",
		Groups:           strList(mapGet(node, "groups")),
		Roles:            strList(mapGet(node, "realmRoles")),
	}
}

// Account finds one account by handle.
func (m *Model) Account(username string) (Account, bool) {
	node := m.userNode(username)
	if node == nil {
		return Account{}, false
	}
	return account(node), true
}

func (m *Model) userNode(username string) *yaml.Node {
	for _, it := range seqItems(mapGet(root(m.users), "users")) {
		if got, _ := text(mapGet(it, "username")); got == username {
			return it
		}
	}
	return nil
}

// Grants is everything an account effectively holds: its direct roles, plus the
// roles of every group it is in AND of every group enclosing one.
//
// The ancestor walk is the part that is easy to get wrong. Keycloak grants
// roles DOWN the tree — a member of /acme/web/role-developer holds what
// /acme and /acme/web grant as well — while group MEMBERSHIP does not
// expand (oidcx.GroupTree exists because of the same asymmetry). A view that
// listed only the roles of the exact groups an account is in would tell people
// they do not have access they demonstrably have.
func (m *Model) Grants(username string) []Grant {
	node := m.userNode(username)
	if node == nil {
		return nil
	}

	roles := map[string]string{}
	order := []string{}
	add := func(role, via string) {
		if _, ok := roles[role]; ok {
			return
		}
		roles[role] = via
		order = append(order, role)
	}

	for _, r := range strList(mapGet(node, "realmRoles")) {
		add(r, ViaDirect)
	}
	for _, g := range strList(mapGet(node, "groups")) {
		for p := g; p != ""; p = parentOf(p) {
			gn := m.groupNode(p)
			if gn == nil {
				continue
			}
			for _, r := range strList(mapGet(gn, "realmRoles")) {
				add(r, p)
			}
		}
	}

	out := make([]Grant, 0, len(order))
	for _, r := range order {
		out = append(out, Grant{Role: r, Via: roles[r]})
	}
	return out
}

// Holders is who reaches a role: the groups that grant it and the accounts that
// hold it directly.
type Holders struct {
	Groups []string `json:"groups"`
	Users  []string `json:"users"`
}

// HoldersOf is who has this role. `match` decides which spellings count, so the
// caller — not this package — owns the equivalence question: warrant passes
// access.Same, which folds the deprecated spellings in.
func (m *Model) HoldersOf(role string, match func(a, b string) bool) Holders {
	if match == nil {
		match = func(a, b string) bool { return a == b }
	}
	out := Holders{Groups: []string{}, Users: []string{}}

	var walk func(gs []Group)
	walk = func(gs []Group) {
		for _, g := range gs {
			for _, r := range g.Roles {
				if match(r, role) {
					out.Groups = append(out.Groups, g.Path)
					break
				}
			}
			walk(g.Children)
		}
	}
	walk(m.Tree())

	for _, a := range m.Accounts() {
		for _, r := range a.Roles {
			if match(r, role) {
				out.Users = append(out.Users, a.Username)
				break
			}
		}
	}
	return out
}

// GrantToUser adds a realm role directly to an account.
func (m *Model) GrantToUser(username, role string) (bool, error) {
	node := m.userNode(username)
	if node == nil {
		return false, fmt.Errorf("account %s does not exist", username)
	}
	return addToRoleList(node, "realmRoles", role), nil
}

// RevokeFromUser removes a directly granted realm role.
//
// It cannot remove a role the account holds through a group: that role is not
// the account's to lose, and taking it away would mean either removing them
// from the group (which nobody asked for) or contradicting the group (which
// Keycloak has no way to express). The service turns this into an error a
// person can act on.
func (m *Model) RevokeFromUser(username, role string) (bool, error) {
	node := m.userNode(username)
	if node == nil {
		return false, fmt.Errorf("account %s does not exist", username)
	}
	return removeFromList(mapGet(node, "realmRoles"), role), nil
}

// JoinGroup adds an account to a group.
func (m *Model) JoinGroup(username, groupPath string) (bool, error) {
	node := m.userNode(username)
	if node == nil {
		return false, fmt.Errorf("account %s does not exist", username)
	}
	if !m.HasGroup(groupPath) {
		return false, fmt.Errorf("group %s does not exist", groupPath)
	}
	return addToRoleList(node, "groups", groupPath), nil
}

// CreateUser adds an account to 30-users.yaml.
//
// The keys are written in the order the committed file already uses — username,
// enabled, email, firstName, lastName, groups — because key order inside an
// object is somebody's decision and a new entry that ordered them differently
// would be the one entry a reader has to read twice.
//
// Two things are refused, and the second is the one that is easy to miss. A
// duplicate USERNAME is obvious. A duplicate EMAIL matters just as much: people
// sign in through the Google broker, which links an incoming identity to a
// realm account by trusted email, so two accounts sharing an address is two
// accounts one person could be landed in — chosen by whichever Keycloak matched
// first, which is not a decision anybody took.
//
// The entry appends rather than sorting in. The file's order is the author's —
// people, then bots, then the service accounts — and re-sorting it would rewrite
// a file nobody asked to have rewritten, in the one diff whose purpose is being
// read by a person.
func (m *Model) CreateUser(username, firstName, lastName, email string, groups []string) error {
	if m.userNode(username) != nil {
		return fmt.Errorf("account %s already exists", username)
	}
	for _, a := range m.Accounts() {
		// Case-insensitively: an address is not case-sensitive in practice, and
		// the failure this refusal exists to prevent does not become safe
		// because somebody typed a capital.
		if a.Email != "" && strings.EqualFold(a.Email, email) {
			return fmt.Errorf("%s is already the address of %s — "+
				"an account is linked to its Google identity by this address, "+
				"so two accounts cannot share one", email, a.Username)
		}
	}
	for _, g := range groups {
		if !m.HasGroup(g) {
			return fmt.Errorf("group %s does not exist", g)
		}
	}

	entry := newMapping()
	mapSet(entry, "username", newString(username))
	mapSet(entry, "enabled", newBool(true))
	mapSet(entry, "email", newString(email))
	mapSet(entry, "firstName", newString(firstName))
	mapSet(entry, "lastName", newString(lastName))
	// An empty sequence first, so `groups` lands after lastName whatever the
	// memberships are — and so an account created with none still carries the
	// key rather than growing one on the next join.
	mapSet(entry, "groups", newSequence())
	for _, g := range groups {
		addToRoleList(entry, "groups", g)
	}

	users := mapGet(root(m.users), "users")
	seqSet(users, append(seqItems(users), entry))
	return nil
}

// DisableUser offboards an account: `enabled: false`, and every membership and
// direct role emptied.
//
// It does NOT remove the entry, and that is the whole design of the operation.
// keycloak-config-cli runs with IMPORT_MANAGED_USERS=no-delete — an account
// missing from the file is LEFT ALONE rather than deleted — so deleting the
// lines would produce the worst possible outcome: a realm that still holds a
// live account with every role it ever had, and a repository that no longer
// says so. Nobody reviewing the diff would see anything but a person being
// removed.
//
// Emptying the lists rather than dropping the keys is the same reasoning one
// level down: `groups: []` is a statement config-cli applies, and it is what a
// reader of the file sees as "in nothing".
//
// Three refusals. An account that is not there, one that is already disabled —
// so the second offboarding of the same person is a no-op somebody is told
// about rather than an empty commit — and the machines: a service account
// exists because its Keycloak client does and would be recreated by the next
// sync, and a bot's credential is the deployment's rather than a person's, so
// retiring one is a change to what deploys it.
func (m *Model) DisableUser(username string) error {
	node := m.userNode(username)
	if node == nil {
		return fmt.Errorf("account %s does not exist", username)
	}
	if client, _ := text(mapGet(node, "serviceAccountClientId")); client != "" {
		return fmt.Errorf("%s is the service account of the %s client — "+
			"it exists because that client does, and the next realm sync would recreate it; "+
			"remove the client instead", username, client)
	}
	if access.IsMachineHandle(username) {
		return fmt.Errorf("%s is a machine account, not a person — "+
			"its credential belongs to whatever deploys it, so retiring it is a change "+
			"to that deployment rather than an offboarding", username)
	}
	if enabled, _ := text(mapGet(node, "enabled")); enabled != "true" {
		return fmt.Errorf("account %s is already disabled", username)
	}

	mapSet(node, "enabled", newBool(false))
	for _, key := range []string{"groups", "realmRoles"} {
		if list := mapGet(node, key); list != nil {
			seqSet(list, nil)
		}
	}
	return nil
}

// LeaveGroup removes an account from a group.
func (m *Model) LeaveGroup(username, groupPath string) (bool, error) {
	node := m.userNode(username)
	if node == nil {
		return false, fmt.Errorf("account %s does not exist", username)
	}
	return removeFromList(mapGet(node, "groups"), groupPath), nil
}

// ---------------------------------------------------------------- helpers

// addToRoleList appends to a sorted string sequence on a node, creating it when
// absent. The sequence is kept SORTED — unlike the role and group sequences
// these lists have no author's order to preserve, and a sorted one makes "does
// this group grant X" answerable by eye.
func addToRoleList(node *yaml.Node, key, value string) bool {
	list := mapGet(node, key)
	if list == nil {
		list = newSequence()
		mapSet(node, key, list)
	}
	for _, it := range seqItems(list) {
		if got, _ := text(it); got == value {
			return false
		}
	}
	insertSorted(list, newString(value), func(n *yaml.Node) string {
		s, _ := text(n)
		return s
	})
	return true
}

func removeFromList(list *yaml.Node, value string) bool {
	if list == nil {
		return false
	}
	items := seqItems(list)
	for i, it := range items {
		if got, _ := text(it); got == value {
			seqSet(list, append(items[:i:i], items[i+1:]...))
			return true
		}
	}
	return false
}

// insertSorted places entry at its collated position among the existing ones,
// moving nothing that is already there.
func insertSorted(list *yaml.Node, entry *yaml.Node, key func(*yaml.Node) string) {
	want := key(entry)
	items := seqItems(list)
	for i, it := range items {
		if Collate(key(it), want) > 0 {
			seqSet(list, append(append(append([]*yaml.Node{}, items[:i]...), entry), items[i:]...))
			return
		}
	}
	seqSet(list, append(items, entry))
}

func strList(n *yaml.Node) []string {
	out := []string{}
	for _, it := range seqItems(n) {
		if s, ok := text(it); ok {
			out = append(out, s)
		}
	}
	return out
}

func leaf(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func parentOf(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return ""
	}
	return p[:i]
}
