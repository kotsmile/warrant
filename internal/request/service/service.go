// Package service is warrant's decision layer: what may be asked, who may
// approve it, and what approving it does.
//
// The write path is worth reading once before changing anything here. An
// approval is three steps that must not be reordered:
//
//  1. CLAIM — a conditional UPDATE from pending to approved. Two approvers
//     pressing at once both reach this, exactly one changes a row, and the
//     loser is told the decision was already taken. Nothing outside the
//     database can arbitrate that, and nothing needs to.
//  2. APPLY — the provisioners compute the file changes and gitrepo commits
//     and pushes them, recomputing against a freshly synced tree on every
//     attempt (see gitrepo.Apply). This is where a race between two DIFFERENT
//     requests is resolved: the second approval re-reads the first one's
//     result and adds its grant on top, because warrant rewrites whole files
//     from a model and a rebase of that diff could only conflict.
//  3. RECORD — the commit sha lands on the request, or the error does and the
//     request moves to failed.
//
// A crash between 1 and 3 leaves an approved request with no commit, which the
// UI shows as "decided, not yet applied". That is the honest state and it is
// recoverable by hand; the alternative — applying first and recording after —
// would let two approvers both push the same grant.
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/kotsmile/warrant/internal/access"
	"github.com/kotsmile/warrant/internal/gitrepo"
	"github.com/kotsmile/warrant/internal/projects"
	"github.com/kotsmile/warrant/internal/provision"
	"github.com/kotsmile/warrant/internal/realm"
	"github.com/kotsmile/warrant/internal/request/entity"
	"github.com/kotsmile/warrant/internal/verify"
)

// The roles warrant gates itself on.
var (
	// RoleReader reads the model: the tree, the roles, who holds what, the
	// queue and the audit feed. It decides nothing and files nothing.
	RoleReader = access.MustParseRole("warrant:system:read")
	// RoleRequester may request anything, about anybody. Requesting is not
	// access: what a request produces is somebody else's decision, and a queue
	// only privileged people may join is a queue nobody uses.
	RoleRequester = access.MustParseRole("warrant:user:write")
	// RoleAdmin is the admin of WARRANT, one application among several — it
	// decides who holds warrant:*, exactly as wiki:system:admin decides who
	// holds wiki:*. It is no longer the platform-wide approver.
	RoleAdmin = access.MustParseRole("warrant:system:admin")
	// RoleRoot is the platform-wide approver: it may decide any request,
	// including the ones that reshape the group tree.
	RoleRoot = access.MustParseRole("org:system:admin")
	// RoleUserCreate and RoleUserDelete decide the account lifecycle, and they
	// are two roles because may hire and may fire are two powers. Neither is
	// contained in RoleRoot — no access contains another — so an account
	// meaning all three holds all three, which is what the HR bundle and the
	// local admin account both do.
	RoleUserCreate = access.MustParseRole("org:system:user.create")
	RoleUserDelete = access.MustParseRole("org:system:user.delete")
)

// GroupAdmin is the role that approves what a group selector reaches:
// GroupAdmin("devtools") is org:group.devtools:admin — /acme/ops/devtools
// and everything inside it — and GroupAdmin("") is org:group:admin, the
// whole tree. It is org's rather than warrant's: owning a part of the TREE is
// an organizational power, where warrant:system:admin decides only who holds a
// warrant:* role.
func GroupAdmin(qualifier string) access.Role {
	return access.Role{
		System:   access.SystemOrg,
		Selector: access.GroupSelector(qualifier),
		Access:   access.AccessAdmin,
	}
}

// Gate is every role that opens warrant at all — what the router hands
// oidcx.RequireAnyRole. Group-admin and other systems' admin roles are not
// listed: holding one without any of these would be an odd realm, and the
// gate's job is the sign-in fence, not the decision.
func Gate() []string { return access.Gate(RoleReader, RoleRequester, RoleAdmin, RoleRoot) }

// Actor is the caller, resolved from the session by the transport.
type Actor struct {
	// User is the handle every request, decision and audit row is keyed on.
	User  string
	Name  string
	Email string
	// Picture is the avatar URL the session carries — display only, for the
	// SPA's account badge.
	Picture string
	// Roles are the realm roles the session carries. Nothing here compares them
	// with ==: access.Holds folds in the group hierarchy, so an admin of
	// /acme/ops decides for the groups inside it — which neither role
	// name says on its own. There is one spelling per role, so that hierarchy
	// is the whole of what folding adds.
	Roles []string
	// Groups are the caller's group paths, EXPANDED with every ancestor
	// (oidcx.Session.GroupTree).
	Groups []string
}

// HasRole reports whether the caller can do what this role allows — holding it
// under any spelling, or holding a wider one that covers it.
//
// `paths` is the group tree, and it is a parameter rather than a field because
// containment between two group selectors is a fact about the tree:
// `org:group.ops:admin` covers a request about `group.devtools` only
// because /acme/ops/devtools sits inside /acme/ops, and neither
// string says so. Passing nil answers on spellings alone, which only narrows.
func (a Actor) HasRole(role access.Role, paths []string) bool {
	want := role.String()
	for _, held := range a.Roles {
		if access.Holds(held, want, paths) {
			return true
		}
	}
	return false
}

// IsAdmin is the platform-wide decision power — root, not warrant's own admin.
// It needs no tree: the system selector is not a hierarchy.
func (a Actor) IsAdmin() bool { return a.HasRole(RoleRoot, nil) }

// SystemAdmins is every system this caller administers — the `<system>` of each
// `<system>:system:admin` they hold. It is what the UI labels "you decide who
// holds these roles" with, and what makes the additive rule visible before
// somebody presses a button and finds out.
func (a Actor) SystemAdmins() []access.System {
	var out []access.System
	for _, held := range a.Roles {
		role, err := access.ParseRole(held)
		if err != nil {
			continue
		}
		if role.Selector.Kind != access.SelectorSystem || role.Access != access.AccessAdmin {
			continue
		}
		if !slices.Contains(out, role.System) {
			out = append(out, role.System)
		}
	}
	return out
}

// AdminSelectors is every group selector this caller administers, as it is
// spelled in their roles. Resolving those to PATHS needs the tree, which is
// Service.AdminGroups.
func (a Actor) AdminSelectors() []access.Selector {
	var out []access.Selector
	for _, held := range a.Roles {
		role, err := access.ParseRole(held)
		if err != nil {
			continue
		}
		if role.System != access.SystemOrg ||
			role.Selector.Kind != access.SelectorGroup ||
			role.Access != access.AccessAdmin {
			continue
		}
		if !slices.Contains(out, role.Selector) {
			out = append(out, role.Selector)
		}
	}
	return out
}

// Repo is the request store.
type Repo interface {
	Create(ctx context.Context, r entity.Request) error
	Get(ctx context.Context, id uuid.UUID) (entity.Request, error)
	List(ctx context.Context, f entity.Filter) ([]entity.Request, error)
	// Decide is the CLAIM: it moves a request out of pending and returns the
	// row it moved. It must be a single conditional UPDATE — that is what makes
	// two simultaneous approvals resolve to one, and a read-then-write here
	// would put the race back.
	Decide(ctx context.Context, id uuid.UUID, to entity.State, by, note string) (entity.Request, error)
	// Applied records the commit that carried an approval out.
	Applied(ctx context.Context, id uuid.UUID, commit string) error
	// Failed records that it did not.
	Failed(ctx context.Context, id uuid.UUID, reason string) error
	// PendingLike finds an open request for the same thing, so the queue does
	// not fill with duplicates of one ask.
	PendingLike(ctx context.Context, kind entity.Kind, payload entity.Payload) (entity.Request, error)
}

// Events is the append-only trail.
type Events interface {
	Append(ctx context.Context, e entity.Event) error
	ForRequest(ctx context.Context, id uuid.UUID) ([]entity.Event, error)
	Feed(ctx context.Context, limit int) ([]entity.Event, error)
}

// Git is the write half — gitrepo, narrowed to what this package uses so the
// service can be tested without a remote.
type Git interface {
	Apply(ctx context.Context, message string, build func(dir string) ([]gitrepo.FileChange, error)) (string, error)
}

// Verifier confirms against Keycloak that an approved change actually landed.
//
// It is an interface for the usual reason — the tests have no realm — and it is
// narrow on purpose: warrant asks whether one specific thing is true, and
// nothing here can drive Keycloak or read anything it was not asked about.
type Verifier interface {
	Enabled() bool
	Check(ctx context.Context, t verify.Target) verify.Result
	// Forget drops the cached answers, called after a push so the first view of
	// a just-approved request asks rather than serving a stale "pending".
	Forget()
}

// Service is warrant's domain.
type Service struct {
	repo        Repo
	events      Events
	policy      Policy
	set         *provision.Set
	git         Git
	verifier    Verifier
	log         *zap.Logger
	version     string
	requestBase string

	// warned remembers the projects whose owner annotation is missing or
	// broken, so the log line about it is written once rather than on every
	// render of every request view.
	warnedMu sync.Mutex
	warned   map[string]bool
}

// Config is what the service needs beyond its collaborators.
type Config struct {
	Policy  Policy
	Version string
	// RequestBaseURL is warrant's own public origin
	// (https://warrant.acme.test). It goes into the commit trailer that
	// links a change back to the request that authorised it; empty omits that
	// one trailer, which is the local-dev case.
	RequestBaseURL string
	Log            *zap.Logger
}

// New wires the service.
func New(cfg Config, repo Repo, events Events, set *provision.Set, git Git, v Verifier) *Service {
	log := cfg.Log
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{
		repo: repo, events: events, policy: cfg.Policy,
		set: set, git: git, verifier: v, log: log, version: cfg.Version,
		requestBase: cfg.RequestBaseURL,
	}
}

// Version is the deployed image tag, for the UI.
func (s *Service) Version() string { return s.version }

// Projects is the ArgoCD AppProjects declared in the checkout — what the role
// picker offers for a `project.<name>` selector, and what a grant is checked
// against. warrant cannot create one; see internal/projects for why.
func (s *Service) Projects() ([]projects.Project, error) {
	a, ok := s.set.ArgoCD()
	if !ok {
		return []projects.Project{}, nil
	}
	return projects.Load(s.set.Keycloak().Root(), a.ProjectsPath())
}

// Model is the access model as the checkout holds it — the read side of every
// group, role and account view.
//
// It is read from the CHECKOUT and not from Keycloak, and that is the point:
// Keycloak is downstream of these files, so the checkout is the state a pending
// request will be applied to. A UI showing the live realm instead would be
// showing a state warrant is about to overwrite.
func (s *Service) Model() (*realm.Model, error) { return s.set.Keycloak().Model() }

// ------------------------------------------------------------------ requesting

// Request records a new ask. It is called Request and not File because that is
// the word every screen and every audit row uses for the act — "filed" was one
// verb too many for one thing.
func (s *Service) Request(ctx context.Context, a Actor, r entity.Request) (entity.Request, error) {
	r.Author = a.User
	r.State = entity.StatePending
	r.ID = uuid.New()
	r.CreatedAt = time.Now().UTC()

	if err := r.Validate(); err != nil {
		return entity.Request{}, err
	}
	if err := s.checkAgainstModel(r); err != nil {
		return entity.Request{}, err
	}

	// A duplicate is refused rather than queued. Two identical pending requests
	// mean two approvals, the second of which provisions nothing and commits
	// nothing — a confusing no-op in a history whose whole value is that every
	// line meant something.
	if open, err := s.repo.PendingLike(ctx, r.Kind, r.Payload); err == nil {
		return entity.Request{}, fmt.Errorf("%w: %s is already requested (%s)",
			entity.ErrInvalid, r.Describe(), open.ID)
	} else if !errors.Is(err, entity.ErrNotFound) {
		return entity.Request{}, err
	}

	if err := s.repo.Create(ctx, r); err != nil {
		return entity.Request{}, err
	}
	s.event(ctx, r, a.User, entity.ActionRequested, r.Reason, "")
	return r, nil
}

// checkAgainstModel refuses a request the current model cannot carry out.
//
// It is checked when the request is MADE as well as at approval, because the alternative is a
// request that sits in the queue looking answerable and fails the moment
// somebody approves it — at which point the failure belongs to the approver
// rather than to the person who mistyped a group name.
func (s *Service) checkAgainstModel(r entity.Request) error {
	m, err := s.Model()
	if err != nil {
		return err
	}

	switch r.Kind {
	case entity.KindRoleGrant, entity.KindRoleRevoke:
		role, err := r.Role()
		if err != nil {
			return err
		}
		// The SYSTEM is a name too, and the realm's systems.yaml is what it is
		// looked up in — parsing is deliberately generic, so this is the door
		// where `vault:system:read` is refused: a role naming a system nothing
		// declares is a role nothing will ever enforce, and the failure of one
		// is silent — the grant exists, the token carries it, and no service
		// reads it.
		if !m.HasSystem(role.System) {
			names := make([]string, 0, len(m.Systems())+2)
			names = append(names, string(access.SystemOrg), string(access.SystemArgoCD))
			for _, def := range m.Systems() {
				names = append(names, def.Name)
			}
			return fmt.Errorf("%w: %s names no declared system — the systems are %v "+
				"(declared in %s/%s)", entity.ErrInvalid, role, names,
				m.Dir(), realm.SystemsFile)
		}
		// A group selector is a NAME, so checking it is resolving it against the
		// tree. Both failures matter and both are refused at the door: a name
		// that matches nothing is a role nobody can ever hold, and one that
		// matches two groups is a request whose author has to say which — never
		// a coin for the approver to toss.
		if role.Selector.Kind == access.SelectorGroup {
			if _, err := access.ResolveGroup(role.Selector, m.GroupPaths()); err != nil {
				return fmt.Errorf("%w: %s: %w", entity.ErrInvalid, role, err)
			}
		}
		// A project selector names an ArgoCD AppProject, and warrant cannot
		// create one — so a role against a project that is not declared is a
		// role nobody could ever hold. Refused at the door, with the names that
		// ARE declared, because the mistake is almost always a typo.
		if role.Selector.Kind == access.SelectorProject {
			known, err := s.Projects()
			if err != nil {
				return err
			}
			if !projects.Has(known, role.Selector.Qualifier) {
				return fmt.Errorf("%w: %s names no ArgoCD project — the projects are %v",
					entity.ErrInvalid, role, projects.Names(known))
			}
		}
		subject, err := r.Subject()
		if err != nil {
			return err
		}
		if subject.IsGroup() && !m.HasGroup(subject.Name) {
			return fmt.Errorf("%w: the group %s does not exist", entity.ErrInvalid, subject.Name)
		}
		if !subject.IsGroup() {
			if _, ok := m.Account(subject.Name); !ok {
				return fmt.Errorf("%w: there is no account %s", entity.ErrInvalid, subject.Name)
			}
		}

	case entity.KindGroupJoin, entity.KindGroupLeave:
		if !m.HasGroup(r.Payload.Group) {
			return fmt.Errorf("%w: the group %s does not exist", entity.ErrInvalid, r.Payload.Group)
		}
		account, ok := m.Account(r.Payload.User)
		if !ok {
			return fmt.Errorf("%w: there is no account %s", entity.ErrInvalid, r.Payload.User)
		}
		// A leave names a membership that has to be there. Without this the
		// request is approvable, provisions nothing and commits nothing — and
		// the requester reads that as "removed" when nobody was ever a member.
		if r.Kind == entity.KindGroupLeave && !slices.Contains(account.Groups, r.Payload.Group) {
			return fmt.Errorf("%w: %s is not a member of %s",
				entity.ErrInvalid, r.Payload.User, r.Payload.Group)
		}

	case entity.KindGroupDelete:
		// The same refusals DeleteGroup applies, run at request time so a
		// request that cannot be carried out never reaches a queue.
		if err := m.CanDeleteGroup(r.Payload.Path); err != nil {
			return fmt.Errorf("%w: %w", entity.ErrInvalid, err)
		}

	case entity.KindGroupCreate:
		if m.HasGroup(r.Payload.Path) {
			return fmt.Errorf("%w: the group %s already exists", entity.ErrInvalid, r.Payload.Path)
		}
		if parent := access.GroupParent(r.Payload.Path); !m.HasGroup(parent) {
			return fmt.Errorf("%w: the parent group %s does not exist", entity.ErrInvalid, parent)
		} else if access.IsRoleGroupPath(parent) {
			// The model refuses this at approval too; asking here keeps an
			// impossible request out of the queue.
			return fmt.Errorf("%w: %s is a role bundle and takes no children",
				entity.ErrInvalid, parent)
		}
		// A GROUP's name has to be unique across the WHOLE tree, not just among
		// siblings: the console shows a group by its bare name, so a second
		// `devtools` would be two teams drawn identically — and a
		// `group.<name>` selector could not tell them apart either. A role
		// bundle (r:) is exempt — every team has an `admin`, the names repeat
		// by design and the longer selector form addresses one.
		if name := access.GroupLeaf(r.Payload.Path); !access.IsRoleGroupPath(r.Payload.Path) {
			if existing, taken := m.GroupNamed(name); taken {
				return fmt.Errorf("%w: a group called %s already exists at %s — "+
					"a group's name must be unique across the whole tree",
					entity.ErrInvalid, name, existing)
			}
		}

	case entity.KindUserCreate:
		// The handle has to be free, and so does the ADDRESS derived from it —
		// which for a handle that is free it always is, since one is
		// `<handle>@acme.test`. Both are refused by realm.Model.CreateUser at
		// approval too; asking here is what keeps a typo from becoming
		// somebody else's problem a week later.
		if existing, taken := m.Account(r.Payload.User); taken {
			return fmt.Errorf("%w: there is already an account %s (%s)",
				entity.ErrInvalid, existing.Username, existing.Name)
		}

	case entity.KindUserDelete:
		account, ok := m.Account(r.Payload.User)
		if !ok {
			return fmt.Errorf("%w: there is no account %s", entity.ErrInvalid, r.Payload.User)
		}
		// A person, not a machine. The handle prefixes are checked in
		// Validate; this is the realm's own answer, which is the one that
		// counts — a service account is one because it names a client, not
		// because of what it is called.
		if account.ServiceAccountOf != "" {
			return fmt.Errorf("%w: %s is the service account of the %s client — "+
				"it exists because that client does, and disabling it here would be "+
				"undone by the next realm sync",
				entity.ErrInvalid, account.Username, account.ServiceAccountOf)
		}
		// Already disabled: the request would be approvable, would change
		// nothing and would commit nothing — which the person who asked reads
		// as an offboarding that happened today rather than one that happened
		// months ago.
		if !account.Enabled {
			return fmt.Errorf("%w: the account %s is already disabled",
				entity.ErrInvalid, account.Username)
		}
		// Nothing here refuses somebody offboarding THEMSELVES. Leaving is a
		// normal thing to ask for, an approver still has to agree, and a rule
		// against it would only mean the last request of a departure has to be
		// typed by a colleague.
	}
	return nil
}

// ------------------------------------------------------------------ reading

// List is the request queue.
func (s *Service) List(ctx context.Context, f entity.Filter) ([]entity.Request, error) {
	return s.repo.List(ctx, f)
}

// Get is one request with its trail.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (entity.Request, []entity.Event, error) {
	r, err := s.repo.Get(ctx, id)
	if err != nil {
		return entity.Request{}, nil, err
	}
	events, err := s.events.ForRequest(ctx, id)
	if err != nil {
		return entity.Request{}, nil, err
	}
	return r, events, nil
}

// Feed is the audit trail across every request.
func (s *Service) Feed(ctx context.Context, limit int) ([]entity.Event, error) {
	return s.events.Feed(ctx, limit)
}

// AdminGroups is every group PATH this caller may decide for — what the UI
// labels its screens with. It resolves the caller's own group-admin selectors
// against the tree, so a name that no longer matches a group simply drops out
// rather than becoming a screen about nothing.
func (s *Service) AdminGroups(a Actor) ([]string, error) {
	m, err := s.Model()
	if err != nil {
		return nil, err
	}
	tree := m.GroupPaths()

	out := []string{}
	for _, sel := range a.AdminSelectors() {
		path, err := access.ResolveGroup(sel, tree)
		if err != nil {
			continue
		}
		if !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	return out, nil
}

// Approval is who may decide a request, and — when the answer is not the
// obvious one — why.
//
// The Note exists for a single failure mode, and it is the one worth
// engineering against: an ArgoCD project whose manifest declares no owning
// group, or declares one that no longer resolves after a rename, routes to the
// system admin alone. That is the SAFE fallback, but silently narrowing the
// approver list looks exactly like a policy decision somebody made on purpose.
// Saying so on the request is what turns a stale annotation into something a
// person notices.
type Approval struct {
	Roles []string
	Note  string
}

// Approvers is which roles may decide a request — what the UI shows next to a
// pending one so nobody has to guess who to ask.
func (s *Service) Approvers(r entity.Request) ([]string, error) {
	a, err := s.Approval(r)
	if err != nil {
		return nil, err
	}
	return a.Roles, nil
}

// Approval is Approvers plus the explanation.
func (s *Service) Approval(r entity.Request) (Approval, error) {
	res, err := s.resolve(r)
	if err != nil {
		return Approval{}, err
	}
	roles, err := s.policy.Approvers(r, res)
	if err != nil {
		return Approval{}, err
	}
	return Approval{Roles: roles, Note: res.Note}, nil
}

// resolve fills in the groups a policy entry's placeholder needs. The policy
// file therefore never has to name a group path or know the shape of the tree.
//
// It got much shorter when the selector became a path. There used to be a walk
// up the tree here looking for the nearest group whose leaf name was a "team",
// because a role qualifier was a flat label and only tree-unique names could be
// used as one. A selector carries the whole path now, so the group a request is
// about is simply the group it names — and containment (access.Role.Covers)
// does the rest: an admin of `group.web` satisfies a requirement for
// `group.web.developer` without anything here having to know it.
func (s *Service) resolve(r entity.Request) (Resolution, error) {
	switch r.Kind {
	case entity.KindRoleGrant, entity.KindRoleRevoke:
		role, err := r.Role()
		if err != nil {
			return Resolution{}, err
		}
		switch role.Selector.Kind {
		case access.SelectorGroup:
			return Resolution{Groups: []string{role.Selector.Qualifier}}, nil
		case access.SelectorProject:
			// An ArgoCD project is decided by the group that OWNS it, which the
			// manifest declares (projects.OwnerAnnotation). Not by matching the
			// project's name against a group's — that is the indirection the
			// selector rename removed — and not by sending every "let me sync
			// my own team's apps" to a system admin.
			return s.projectOwner(role.Selector.Qualifier)
		case access.SelectorUser:
			// A user selector is about the subject's OWN things, so the people
			// who can answer for them are the admins of the groups they are in
			// — any one of them.
			subject, err := r.Subject()
			if err != nil {
				return Resolution{}, err
			}
			groups, err := s.groupsOf(subject)
			if err != nil {
				return Resolution{}, err
			}
			return Resolution{Groups: groups}, nil
		default:
			// system and app resolve to no group: the policy gives those to
			// warrant:system:admin with no placeholder at all.
			return Resolution{}, nil
		}

	case entity.KindGroupJoin, entity.KindGroupLeave:
		m, err := s.Model()
		if err != nil {
			return Resolution{}, err
		}
		sel, err := access.SelectorForGroup(r.Payload.Group, m.GroupPaths())
		if err != nil {
			return Resolution{}, nil
		}
		return Resolution{Groups: []string{sel.Qualifier}}, nil

	case entity.KindUserCreate, entity.KindUserDelete:
		// Nothing to resolve, said explicitly rather than left to the default.
		// The account lifecycle is org-wide — the policy entries are
		// org:system:user.create, org:system:user.delete and org:system:admin,
		// none of which carries a placeholder — and there is no group to fill
		// one with anyway: an account being created does not exist yet, and one
		// being retired is being taken out of every group it is in rather than
		// judged by them.
		return Resolution{}, nil

	default:
		return Resolution{}, nil
	}
}

// projectOwner resolves an ArgoCD project to the group whose admin decides for
// it, from the manifest's annotation.
//
// Both ways of having no answer fall back to the system admin alone AND say so:
// a project that declares no owner, and one whose declared owner no longer
// resolves against the tree — the realistic case, a group renamed with the
// annotation left behind. Approving through the wrong admin because a stale
// string happened to match something is the outcome this exists to prevent, so
// the fallback narrows rather than guesses.
func (s *Service) projectOwner(project string) (Resolution, error) {
	known, err := s.Projects()
	if err != nil {
		return Resolution{}, err
	}
	p, ok := projects.Find(known, project)
	if !ok {
		// Filing refuses this, so it is only reachable for a request written
		// before the project was removed.
		return Resolution{Note: "the ArgoCD project " + project +
			" is no longer declared, so only a system admin can decide this"}, nil
	}
	if p.Owner == "" {
		s.warnProject(project, "declares no "+projects.OwnerAnnotation+" annotation")
		return Resolution{Note: "the ArgoCD project " + project +
			" declares no owning group, so only a system admin can decide this"}, nil
	}

	m, err := s.Model()
	if err != nil {
		return Resolution{}, err
	}
	sel, err := access.SelectorForGroup(p.Owner, m.GroupPaths())
	if err != nil {
		s.warnProject(project, "names the group "+p.Owner+", which is not in the tree")
		return Resolution{Note: "the ArgoCD project " + project + " names the group " +
			p.Owner + ", which does not exist — only a system admin can decide this " +
			"until the annotation is corrected"}, nil
	}
	return Resolution{Groups: []string{sel.Qualifier}}, nil
}

// warnProject logs a broken owner annotation ONCE per project. Once, because
// this is on the path of every request view: a project nobody has fixed would
// otherwise write a line per render, and a log that repeats is a log nobody
// reads.
func (s *Service) warnProject(project, problem string) {
	s.warnedMu.Lock()
	defer s.warnedMu.Unlock()
	if s.warned == nil {
		s.warned = map[string]bool{}
	}
	if s.warned[project] {
		return
	}
	s.warned[project] = true
	s.log.Warn("argocd project has no usable owner — approvals route to warrant:system:admin",
		zap.String("project", project), zap.String("problem", problem))
}

// groupsOf is every group a subject belongs to, as selector qualifiers — the
// group itself for a group subject, its memberships for an account.
//
// Each path is turned into the SHORTEST unambiguous selector, which is the same
// spelling a grant would be written with, so the approver role the policy
// produces is a role that actually exists in the realm.
func (s *Service) groupsOf(subject access.Subject) ([]string, error) {
	m, err := s.Model()
	if err != nil {
		return nil, err
	}
	paths := []string{}
	if subject.IsGroup() {
		paths = append(paths, subject.Name)
	} else if a, ok := m.Account(subject.Name); ok {
		paths = append(paths, a.Groups...)
	}

	tree := m.GroupPaths()
	out := []string{}
	for _, p := range paths {
		sel, err := access.SelectorForGroup(p, tree)
		if err != nil {
			continue
		}
		if !slices.Contains(out, sel.Qualifier) {
			out = append(out, sel.Qualifier)
		}
	}
	return out, nil
}

// CanApprove is the whole authorisation question for a decision: does this
// caller hold one of the roles the approval map names for this request.
//
// That is the WHOLE question — there is no separate self-approval rule any
// more. Holding a role that may decide a request lets you decide your own, and
// the reasoning is that the two-person rule it replaced never bought what it
// looked like it bought: an admin who may grant a role to anybody else was
// being made to ask a colleague to type it for them. What stops an unreviewable
// change is unchanged — the decision is refused outright to anybody not holding
// an approver role, and every approval is a commit signed with who took it.
func (s *Service) CanApprove(a Actor, r entity.Request) error {
	if r.State != entity.StatePending {
		return entity.ErrNotPending
	}

	approvers, err := s.Approvers(r)
	if err != nil {
		return err
	}
	// The tree is what makes containment answerable: an approver holding
	// org:group.ops:admin satisfies a rule asking for
	// org:group.devtools:admin, because /acme/ops/devtools is inside
	// /acme/ops — and neither role name says so on its own.
	m, err := s.Model()
	if err != nil {
		return err
	}
	tree := m.GroupPaths()

	permitted := false
	for _, name := range approvers {
		role, err := access.ParseRole(name)
		if err != nil {
			return fmt.Errorf("approval policy: %w", err)
		}
		if a.HasRole(role, tree) {
			permitted = true
			break
		}
	}
	if !permitted {
		return fmt.Errorf("%w: this needs one of %v", entity.ErrForbidden, approvers)
	}
	return nil
}

// ------------------------------------------------------------------ deciding

// Reject closes a request without changing anything.
//
// Two people may do it: somebody who could have approved it, and the person who
// asked. The second is a WITHDRAWAL rather than a decision — it grants
// nobody anything, and refusing it would leave an abandoned ask in the queue
// for a stranger to clear.
func (s *Service) Reject(ctx context.Context, a Actor, id uuid.UUID, note string) (entity.Request, error) {
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return entity.Request{}, err
	}
	if err := s.CanApprove(a, current); err != nil {
		if a.User != current.Author || errors.Is(err, entity.ErrNotPending) {
			return entity.Request{}, err
		}
	}

	r, err := s.repo.Decide(ctx, id, entity.StateRejected, a.User, note)
	if err != nil {
		return entity.Request{}, err
	}
	s.event(ctx, r, a.User, entity.ActionRejected, note, "")
	return r, nil
}

// Approve decides a request and carries it out.
func (s *Service) Approve(ctx context.Context, a Actor, id uuid.UUID, note string) (entity.Request, error) {
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return entity.Request{}, err
	}
	if err := s.CanApprove(a, current); err != nil {
		return entity.Request{}, err
	}
	// Re-checked against the model here as well as when it was made: the tree may have
	// moved since — the group somebody asked to join can have been renamed
	// while the request sat in the queue.
	if err := s.checkAgainstModel(current); err != nil {
		return entity.Request{}, err
	}

	// The claim. Of two approvals landing together, exactly one changes a row.
	r, err := s.repo.Decide(ctx, id, entity.StateApproved, a.User, note)
	if err != nil {
		return entity.Request{}, err
	}
	s.event(ctx, r, a.User, entity.ActionApproved, note, "")

	commit, err := s.apply(ctx, r)
	if err != nil {
		// The decision stands and the change did not happen. Recording it as
		// failed rather than rolling the decision back is deliberate: the
		// approval is a fact about a person, and un-deciding it would erase
		// that somebody had said yes.
		s.log.Error("apply failed", zap.String("request", r.ID.String()), zap.Error(err))
		if ferr := s.repo.Failed(ctx, r.ID, err.Error()); ferr != nil {
			s.log.Error("recording the failure also failed", zap.Error(ferr))
		}
		s.event(ctx, r, entity.SystemActor, entity.ActionFailed, "", err.Error())
		r.State = entity.StateFailed
		r.Error = err.Error()
		return r, err
	}

	if err := s.repo.Applied(ctx, r.ID, commit); err != nil {
		return entity.Request{}, err
	}
	s.event(ctx, r, entity.SystemActor, entity.ActionApplied, "", commit)
	// The realm has just changed, so every cached "not there yet" is stale.
	// Dropping them means the screen the approver is looking at asks Keycloak
	// on its next render instead of repeating an answer from a moment ago.
	if s.verifier != nil {
		s.verifier.Forget()
	}
	r.Commit = commit
	return r, nil
}

// Readiness is what became of an approved request, asked of Keycloak.
//
// A request that was never approved has no readiness — the zero value, which
// the transport omits. So does one whose approval failed: there is nothing to
// have landed, and the error on the request already says so.
func (s *Service) Readiness(ctx context.Context, r entity.Request) entity.Readiness {
	if r.State != entity.StateApproved || s.verifier == nil || !s.verifier.Enabled() {
		return entity.Readiness{}
	}
	target, ok := targetFor(r)
	if !ok {
		return entity.Readiness{}
	}

	res := s.verifier.Check(ctx, target)
	out := entity.Readiness{At: res.At, Detail: res.Detail}
	switch res.State {
	case verify.StateUnknown:
		out.State = entity.ReadinessUnknown
		return out
	case verify.StatePending:
		out.State = entity.ReadinessPending
		out.Detail = "committed; the realm does not show it yet"
		return out
	}

	// Live in Keycloak. Two things may still be true, and both are the
	// requester's problem rather than warrant's, so both are said out loud.
	if role, err := r.Role(); err == nil && role.System == access.SystemArgoCD {
		// An argocd role is a realm role AND a policy.csv binding. Keycloak
		// confirms the first; the second arrives with the argocd app's own
		// sync, which warrant deliberately does not watch.
		out.State = entity.ReadinessPartial
		out.Detail = "the role exists in Keycloak; ArgoCD starts honouring it when the argocd app next syncs"
		return out
	}

	switch r.Kind {
	case entity.KindGroupCreate:
		// A new group grants nobody anything, so nobody is carrying a stale
		// copy of it.
		out.State = entity.ReadinessLive
		out.Detail = "the group exists"
	case entity.KindGroupDelete:
		// And an empty one granted nobody anything either — which is the whole
		// reason warrant refuses to delete a populated group.
		out.State = entity.ReadinessLive
		out.Detail = "the group is gone"
	case entity.KindRoleRevoke:
		// The honest half of a revoke: the grant is gone from the realm, and
		// anybody already signed in keeps it until their session ends.
		out.State = entity.ReadinessSignIn
		out.Detail = "revoked in Keycloak — existing sessions keep it until they sign out (up to 8h)"
	case entity.KindGroupLeave:
		// Leaving takes away everything the group granted, and with the same
		// lag: a session minted while they were a member still carries it.
		out.State = entity.ReadinessSignIn
		out.Detail = "removed in Keycloak — everything the group granted stays in existing sessions until they sign out (up to 8h)"
	case entity.KindUserCreate:
		// The one grant with nothing stale behind it: an account that has never
		// been signed into has no session carrying an older set of claims, and
		// the sign-in that would refresh them is the first thing its holder
		// does.
		out.State = entity.ReadinessLive
		out.Detail = "the account exists — they sign in with Google on their @" +
			provision.MailDomain + " address"
	case entity.KindUserDelete:
		// Disabling stops the next sign-in and the next token refresh; a
		// session already open keeps working on the access token it holds.
		out.State = entity.ReadinessSignIn
		out.Detail = "disabled in Keycloak — a session already open keeps working until it expires (up to 8h)"
	default:
		out.State = entity.ReadinessSignIn
		out.Detail = "granted — sign out and back in to pick it up (a signed-in session carries the old set for up to 8h)"
	}
	return out
}

// targetFor is what Keycloak has to be asked about for this request. The false
// return is a kind with nothing to confirm.
func targetFor(r entity.Request) (verify.Target, bool) {
	switch r.Kind {
	case entity.KindRoleGrant, entity.KindRoleRevoke:
		subject, err := r.Subject()
		if err != nil {
			return verify.Target{}, false
		}
		t := verify.Target{
			Kind:   verify.KindRole,
			Role:   r.Payload.Role,
			Absent: r.Kind == entity.KindRoleRevoke,
		}
		if subject.IsGroup() {
			t.Group = subject.Name
		} else {
			t.User = subject.Name
		}
		return t, true

	case entity.KindGroupJoin, entity.KindGroupLeave:
		return verify.Target{
			Kind:   verify.KindMembership,
			User:   r.Payload.User,
			Group:  r.Payload.Group,
			Absent: r.Kind == entity.KindGroupLeave,
		}, true

	case entity.KindGroupCreate, entity.KindGroupDelete:
		return verify.Target{
			Kind:   verify.KindGroup,
			Group:  r.Payload.Path,
			Absent: r.Kind == entity.KindGroupDelete,
		}, true

	case entity.KindUserCreate, entity.KindUserDelete:
		// One target for both, because verify.KindUser asks whether the account
		// can sign in rather than whether it is there — which is exactly what
		// the two kinds move between, and the only reading under which a
		// DISABLED account counts as an applied offboarding.
		return verify.Target{
			Kind:   verify.KindUser,
			User:   r.Payload.User,
			Absent: r.Kind == entity.KindUserDelete,
		}, true

	default:
		return verify.Target{}, false
	}
}

// apply runs the provisioners and commits what they produce.
//
// The build closure is handed to gitrepo.Apply and RE-RUN on every push
// attempt, against a working tree that has just been reset to origin/main. That
// is what makes two approvals landing together safe: warrant rewrites whole
// files from a model, so a rebase of the loser's diff could only conflict on
// every line — recomputing it against the winner's result is the resolution,
// and the second grant is simply added on top of the first.
//
// Everything the closure reads therefore has to come from `dir`, and everything
// it produces has to be a function of what it read. No provisioner keeps state
// between calls, and none of them writes.
func (s *Service) apply(ctx context.Context, r entity.Request) (string, error) {
	build := func(string) ([]gitrepo.FileChange, error) { return s.changes(ctx, r) }
	// Subject plus the audit trailer block — see commit.go for why the
	// authorisation trail is written into the commit and not only into the
	// database.
	return s.git.Apply(ctx, commitMessage(r, s.requestBase), build)
}

func (s *Service) changes(ctx context.Context, r entity.Request) ([]gitrepo.FileChange, error) {
	switch r.Kind {
	case entity.KindRoleGrant, entity.KindRoleRevoke:
		role, err := r.Role()
		if err != nil {
			return nil, err
		}
		subject, err := r.Subject()
		if err != nil {
			return nil, err
		}
		g := provision.Grant{Role: role, Subject: subject}
		if r.Kind == entity.KindRoleRevoke {
			return s.set.Remove(ctx, g)
		}
		return s.set.Ensure(ctx, g)

	case entity.KindGroupJoin:
		return s.set.Keycloak().JoinGroup(ctx, r.Payload.User, r.Payload.Group)

	case entity.KindGroupLeave:
		return s.set.Keycloak().LeaveGroup(ctx, r.Payload.User, r.Payload.Group)

	case entity.KindGroupCreate:
		return s.set.Keycloak().CreateGroup(ctx, r.Payload.Path)

	case entity.KindGroupDelete:
		return s.set.Keycloak().DeleteGroup(ctx, r.Payload.Path)

	case entity.KindUserCreate:
		return s.set.Keycloak().CreateUser(ctx,
			r.Payload.User, r.Payload.FirstName, r.Payload.LastName)

	case entity.KindUserDelete:
		return s.set.Keycloak().DeleteUser(ctx, r.Payload.User)

	default:
		return nil, fmt.Errorf("%w: unknown kind %q", entity.ErrInvalid, r.Kind)
	}
}

// event appends to the trail. A failure to record is logged and never returned:
// the decision has already been taken, and refusing the caller over a missing
// audit line would leave them believing nothing happened when something did.
func (s *Service) event(ctx context.Context, r entity.Request, actor, action, note, detail string) {
	err := s.events.Append(ctx, entity.Event{
		RequestID: r.ID,
		At:        time.Now().UTC(),
		Actor:     actor,
		Action:    action,
		Summary:   r.Describe(),
		Note:      note,
		Detail:    detail,
	})
	if err != nil {
		s.log.Error("append audit event",
			zap.String("request", r.ID.String()), zap.String("action", action), zap.Error(err))
	}
}
