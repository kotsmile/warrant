package provision

import (
	"context"
	"fmt"

	"github.com/kotsmile/warrant/internal/access"
	"github.com/kotsmile/warrant/internal/realm"
)

// DefaultRealmDir is where the realm lives inside the managed repository —
// overridden per deployment by `realm.dir`.
const DefaultRealmDir = "realm"

// Keycloak edits the realm parts and regenerates the file config-cli reads.
//
// It runs for EVERY grant, whatever the system: a role is a Keycloak realm role
// before it is an ArgoCD policy line, and a service learns what a caller holds
// from the token Keycloak minted. The other provisioners add what their own
// system needs on top.
//
// It is not a Provisioner in the Set's map — it is the field beside it — and it
// carries two operations the interface has no room for, because they are not
// grants: joining a group and creating one.
type Keycloak struct {
	root string
	dir  string
}

// NewKeycloak reads and writes the realm inside a checkout.
func NewKeycloak(root, realmDir string) *Keycloak {
	if realmDir == "" {
		realmDir = DefaultRealmDir
	}
	return &Keycloak{root: root, dir: realmDir}
}

// System reports keycloak. It is never looked up by it — the Set holds this
// one as a field — but the method keeps the type usable wherever a Provisioner
// is, which is what the tests do.
func (k *Keycloak) System() access.System { return "keycloak" }

// Ensure declares the role if the realm does not have it, then grants it to the
// subject. No changes means it was already true.
func (k *Keycloak) Ensure(_ context.Context, g Grant) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}

	// A description is written only for a role warrant is DECLARING. Passing the
	// generated one for a role that already exists would overwrite whatever a
	// person wrote in 10-roles.yaml the next time anybody was granted it — and
	// a hand-written description is exactly the case where the generated
	// sentence is the worse of the two.
	description := ""
	if !m.HasRole(g.Role.String()) {
		description = Describe(g.Role, m.SystemTitle(g.Role.System))
	}
	changed := m.EnsureRole(g.Role.String(), description)

	granted, err := k.grant(m, g, false)
	if err != nil {
		return nil, err
	}
	return k.files(m, changed || granted)
}

// Remove takes the grant away. The role DEFINITION stays: other subjects may
// hold it, and deleting a realm role deletes it from all of them at once —
// which is a different act from the one that was approved.
func (k *Keycloak) Remove(_ context.Context, g Grant) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	revoked, err := k.grant(m, g, true)
	if err != nil {
		return nil, err
	}
	return k.files(m, revoked)
}

func (k *Keycloak) grant(m *realm.Model, g Grant, remove bool) (bool, error) {
	if g.Subject.IsGroup() {
		if remove {
			return m.RevokeFromGroup(g.Subject.Name, g.Role.String())
		}
		return m.GrantToGroup(g.Subject.Name, g.Role.String())
	}
	if remove {
		return k.revokeFromUser(m, g)
	}
	return m.GrantToUser(g.Subject.Name, g.Role.String())
}

// revokeFromUser refuses to pretend it can take away a role the account holds
// through a group.
//
// That role is not the account's to lose. Removing it would mean either taking
// them out of the group — which nobody asked for and which would remove
// everything else the group grants — or writing a negative grant, which
// Keycloak has no way to express. So the answer is an error naming the group,
// which is a sentence the person approving can act on.
func (k *Keycloak) revokeFromUser(m *realm.Model, g Grant) (bool, error) {
	removed, err := m.RevokeFromUser(g.Subject.Name, g.Role.String())
	if err != nil {
		return false, err
	}
	if removed {
		return true, nil
	}
	for _, held := range m.Grants(g.Subject.Name) {
		if held.Role == g.Role.String() && held.Via != realm.ViaDirect {
			return false, fmt.Errorf(
				"%s holds %s through the group %s, not directly — "+
					"revoke it from that group, or remove the account from it",
				g.Subject.Name, g.Role, held.Via)
		}
	}
	return false, nil
}

// JoinGroup adds an account to a group. Group MEMBERSHIP, not a role: what the
// account then holds is whatever that group and its ancestors grant.
func (k *Keycloak) JoinGroup(_ context.Context, username, groupPath string) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	changed, err := m.JoinGroup(username, groupPath)
	if err != nil {
		return nil, err
	}
	return k.files(m, changed)
}

// LeaveGroup is JoinGroup's inverse.
func (k *Keycloak) LeaveGroup(_ context.Context, username, groupPath string) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	changed, err := m.LeaveGroup(username, groupPath)
	if err != nil {
		return nil, err
	}
	return k.files(m, changed)
}

// CreateGroup adds an empty group to the tree.
func (k *Keycloak) CreateGroup(_ context.Context, groupPath string) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	if err := m.CreateGroup(groupPath); err != nil {
		return nil, err
	}
	return k.files(m, true)
}

// DeleteGroup removes an EMPTY group from the tree. What "empty" means, and why
// it is refused otherwise, is realm.Model.DeleteGroup.
func (k *Keycloak) DeleteGroup(_ context.Context, groupPath string) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	if err := m.DeleteGroup(groupPath); err != nil {
		return nil, err
	}
	return k.files(m, true)
}

// MailDomain is the organization's internal domain, and the address a new
// account is given.
//
// It is derived rather than asked for, and that is load-bearing rather than a
// convenience: people sign in through the Google broker, which links an
// incoming identity to a realm account BY TRUSTED EMAIL and refuses to create
// one — so `<nick>@acme.test` is not a contact detail, it is the join key
// between the Workspace account and this realm. A typo in a field somebody
// filled in would produce an account nobody can sign into, which looks exactly
// like an account that was never created. web.ai is the outside-facing
// domain and deliberately not this one.
var MailDomain = "acme.test"

// CreateUser onboards an account: the entry in 30-users.yaml, and membership of
// the root group.
//
// The root group is the whole of the default membership on purpose. It is what
// every account is under and what grants the baseline everybody has (read on
// ci and grafana, filing a request in warrant), and anything narrower is a
// group.join — a separate request, decided by the people who own that group.
// An onboarding that could put somebody into any group would be an onboarding
// that could hand out every access in the tree in one approval.
func (k *Keycloak) CreateUser(_ context.Context, username, firstName, lastName string) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	err = m.CreateUser(username, firstName, lastName,
		username+"@"+MailDomain, []string{access.RootGroup})
	if err != nil {
		return nil, err
	}
	return k.files(m, true)
}

// DeleteUser offboards an account by DISABLING it — see realm.Model.DisableUser
// for why removing the entry would be the one thing that does not work.
func (k *Keycloak) DeleteUser(_ context.Context, username string) ([]FileChange, error) {
	m, err := realm.Load(k.root, k.dir)
	if err != nil {
		return nil, err
	}
	if err := m.DisableUser(username); err != nil {
		return nil, err
	}
	return k.files(m, true)
}

// Root is the checkout this provisioner reads and writes inside. It is exposed
// because the realm is not the only thing warrant reads out of that tree —
// ArgoCD's AppProjects live there too (internal/projects) — and passing the
// same path twice is how the two end up pointed at different clones.
func (k *Keycloak) Root() string { return k.root }

// Model loads the realm for reading — what the API's group, role and account
// views are served from. It is the same load the write path does, so the UI
// shows the tree a pending request will actually be applied to.
func (k *Keycloak) Model() (*realm.Model, error) { return realm.Load(k.root, k.dir) }

// files renders the model, or nothing at all when the operation changed
// nothing. Returning the unchanged files instead would be correct and useless:
// gitrepo would commit an empty diff, and every re-approval would look like a
// grant in the history.
func (k *Keycloak) files(m *realm.Model, changed bool) ([]FileChange, error) {
	if !changed {
		return nil, nil
	}
	files, err := m.Files()
	if err != nil {
		return nil, err
	}
	out := make([]FileChange, 0, len(files))
	for _, f := range files {
		out = append(out, FileChange{Path: f.Path, Content: f.Data})
	}
	return out, nil
}

// Describe is the description warrant writes for a role it has to declare.
//
// Generated rather than asked for, because the alternative is a required free
// text field on every request and a realm full of empty descriptions. It reads
// as a sentence — "ArgoCD — read and write, the web-api application" — and it
// is deterministic, so re-declaring a role produces no diff.
//
// A role a PERSON added keeps its hand-written description: EnsureRole only
// overwrites when the role is new or the description is genuinely different,
// and warrant never passes an empty one it would then have to invent.
//
// `title` is the system's declared title (realm.Model.SystemTitle) — empty
// falls back to the built-in spellings, and to the system's own name for one
// the caller could not resolve.
func Describe(r access.Role, title string) string {
	// org is not an application, so none of the compositional pieces below says
	// anything true about it: it has nothing to read and nothing to write, and
	// its accesses are about ACCESS itself — approval, and the account
	// lifecycle. Each of those is one whole sentence rather than three phrases
	// glued together.
	if r.System == access.SystemOrg {
		return describeOrg(r)
	}
	if title == "" {
		title = systemTitle(r.System)
	}
	// admin is warrant's word wherever else it appears too: it decides who holds
	// a role and opens nothing in the system it names, so its sentence is about
	// REQUESTS rather than about what the role reaches. "the whole system"
	// would be describing an access it does not grant.
	if r.Access == access.AccessAdmin {
		return title + " — decide who holds one of its roles; opens nothing in " +
			title + " itself"
	}
	return title + " — " + accessPhrase(r.Access) + ", " + scopePhrase(r)
}

// describeOrg writes the organization's roles out whole. Role.Validate has
// already refused everything but these three, so there is no compositional case
// left to fall back to.
func describeOrg(r access.Role) string {
	switch r.Access {
	case access.AccessUserCreate:
		return "Org — approve creating an account (onboarding); nothing else"
	case access.AccessUserDelete:
		return "Org — approve disabling an account (offboarding); nothing else"
	}
	if r.Selector.Kind != access.SelectorGroup {
		return "The organization — approve any request, including the ones that reshape the group tree"
	}
	if r.Selector.Qualifier == "" {
		return "Org — approve requests scoped to any group in the tree, " +
			"and joins into and leaves from every one of them"
	}
	return "Org — approve requests scoped to the " + r.Selector.Leaf() +
		" group, and joins into and leaves from it"
}

// systemTitle spells the built-in systems; everything declared carries its own
// title in systems.yaml, and one that is somehow neither reads as its name.
func systemTitle(s access.System) string {
	switch s {
	case access.SystemOrg:
		return "Org"
	case access.SystemArgoCD:
		return "ArgoCD"
	default:
		return string(s)
	}
}

func accessPhrase(a access.Access) string {
	switch a {
	case access.AccessGuest:
		return "see what exists and its shape, without reading it"
	case access.AccessRead:
		return "read"
	case access.AccessWrite:
		// Never "read and write". The accesses are disjoint — write does not
		// contain read, and an account meaning both holds both — so a
		// description promising read on a write grant would describe access
		// nobody was given.
		return "create, change and run, without reading"
	case access.AccessManage:
		return "operate the application itself, its own settings included"
	default:
		// admin is handled in Describe, and the action accesses are org's,
		// which never reaches here.
		return string(a)
	}
}

func scopePhrase(r access.Role) string {
	switch r.Selector.Kind {
	case access.SelectorSystem:
		return "the whole system"
	case access.SelectorUser:
		return "your own things"
	case access.SelectorGroup:
		return "the " + r.Selector.Leaf() + " group's things"
	case access.SelectorApp:
		return "the " + r.Selector.Leaf() + " application"
	case access.SelectorProject:
		return "the apps of the " + r.Selector.Leaf() + " project"
	default:
		return r.Selector.String()
	}
}
