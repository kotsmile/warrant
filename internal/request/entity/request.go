// Package entity is what warrant stores: a request for access, the decision
// taken on it, and the trail of both.
//
// The access MODEL is not here. It lives in git — the realm parts and ArgoCD's
// policy.csv — because who may do what in this platform is a reviewed commit,
// not a row somebody with database access can change. What the database holds
// is the workflow around that: who asked, who decided, when, and which commit
// carried it out.
package entity

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kotsmile/warrant/internal/access"
)

// The things that can be asked for.
type Kind string

// The request kinds.
const (
	// KindRoleGrant gives a role to a user or a group.
	KindRoleGrant Kind = "role.grant"
	// KindRoleRevoke takes it away.
	KindRoleRevoke Kind = "role.revoke"
	// KindGroupJoin adds an account to a group. It is not a role grant: what
	// the account then holds is whatever that group and its ancestors grant,
	// which is the point of having groups at all.
	KindGroupJoin Kind = "group.join"
	// KindGroupLeave takes an account back out of one.
	//
	// It is the counterpart of the join and not a role revoke, for the same
	// reason: what leaving takes away is everything that group and its
	// ancestors granted, and none of it was ever the account's own. Without it
	// membership was one-way — access that could be granted through warrant and
	// only removed by hand-editing the realm.
	KindGroupLeave Kind = "group.leave"
	// KindGroupCreate adds a group to the tree.
	KindGroupCreate Kind = "group.create"
	// KindGroupDelete takes one back out.
	//
	// It is refused for a node that still contains anything — see
	// realm.Model.DeleteGroup. Without it the tree was append-only: warrant
	// could create a group and nothing but a hand edit could ever remove it.
	KindGroupDelete Kind = "group.delete"
	// KindUserCreate onboards a person: an account in the realm, a member of
	// the root group and nothing else.
	//
	// It is warrant's because everything else about an account already is. The
	// alternative was a hand-edit of 30-users.yaml, which is the one change to
	// the access model that used to bypass the queue entirely — and the account
	// is what every grant, membership and approval in this system is keyed on.
	KindUserCreate Kind = "user.create"
	// KindUserDelete offboards one, by DISABLING the account rather than
	// deleting it — see realm.Model.DisableUser for why removing the entry is
	// the one thing that would not work.
	//
	// It is a separate kind from the create and, deliberately, a separate
	// approver role: may-hire and may-fire are different powers, and one role
	// covering both would mean anybody who can onboard can silently lock a
	// colleague out.
	KindUserDelete Kind = "user.delete"
)

// Kinds is every request kind, in the order a UI lists them.
func Kinds() []Kind {
	return []Kind{
		KindRoleGrant, KindRoleRevoke,
		KindGroupJoin, KindGroupLeave,
		KindGroupCreate, KindGroupDelete,
		KindUserCreate, KindUserDelete,
	}
}

// State is where a request has got to.
type State string

// The states. A request starts pending and leaves that state exactly once.
const (
	StatePending  State = "pending"
	StateApproved State = "approved"
	StateRejected State = "rejected"
	// StateFailed is approved-but-not-applied: the decision was taken and the
	// provisioning or the push did not go through. It is a separate state
	// rather than a flag on approved because the two need different actions —
	// an approved request is done, a failed one is somebody's problem.
	StateFailed State = "failed"
)

// Sentinel errors. The service returns these; the transport maps them to
// statuses, so the HTTP layer never has to interpret a message.
var (
	ErrNotFound = errors.New("request not found")
	// ErrNotPending is what a second approver gets. It is the visible half of
	// the race resolution: the state transition is a conditional UPDATE, so of
	// two approvals landing together exactly one changes a row and the other is
	// told the decision was already taken.
	ErrNotPending = errors.New("request is no longer pending")
	ErrForbidden  = errors.New("you may not approve this request")
	ErrInvalid    = errors.New("invalid request")
)

// There used to be an ErrSelfApproval here, and a two-person rule behind it:
// the requester could not approve their own request, whatever they held. It was
// removed with the 2026-08-14 access model, deliberately — an admin who may
// grant a role to anybody else was being made to ask a colleague to type it for
// them, which bought a delay and no safety. The barrier that remains is the one
// that always did the work: every approval is a reviewed commit signed with who
// decided it, and warrant refuses the decision outright to anybody not holding
// an approver role.

// Payload is what a request is about. One struct for every kind, with the
// fields each one uses, because the alternative — a JSON blob typed per kind —
// makes a malformed payload something only the code that reads it can notice,
// and by then the request has been sitting in a queue for a week.
//
// Which fields matter is Validate's business, and it is exhaustive: a payload
// carrying a field its kind has no use for is a request that was made by a
// client this server does not agree with.
type Payload struct {
	// Role and Subject are role.grant and role.revoke.
	Role    string `json:"role,omitempty"`
	Subject string `json:"subject,omitempty"`
	// Group and User are group.join and group.leave.
	//
	// User is also the handle user.create and user.delete are about. The same
	// field rather than a second one: it is a Keycloak username in every case,
	// and two payload fields holding the same kind of string is how a client
	// ends up filling in the one the server does not read.
	Group string `json:"group,omitempty"`
	User  string `json:"user,omitempty"`
	// Path is group.create — the full path of the group to add.
	Path string `json:"path,omitempty"`
	// FirstName and LastName are user.create's, and nothing else's. They are
	// what the realm shows a person by and what every roster in every console
	// reads, so they are asked for at onboarding rather than left to be filled
	// in later by somebody with a text editor.
	FirstName string `json:"firstName,omitempty"`
	LastName  string `json:"lastName,omitempty"`
}

// Request is one ask, and everything that happened to it.
type Request struct {
	ID      uuid.UUID `json:"id"`
	Kind    Kind      `json:"kind"`
	Payload Payload   `json:"payload"`
	State   State     `json:"state"`
	// Author is the handle that asked.
	Author string `json:"author"`
	// Reason is why they asked — the sentence an approver needs.
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// DecidedBy and Note are the approver's half.
	DecidedBy string     `json:"decidedBy,omitempty"`
	Note      string     `json:"note,omitempty"`
	DecidedAt *time.Time `json:"decidedAt,omitempty"`
	// Commit is the sha that carried the change out. Empty on a request that
	// was rejected, and on an approved one whose push has not landed — which is
	// what the UI reads as "decided, not yet applied".
	Commit string `json:"commit,omitempty"`
	// Error is why a failed request failed, in the words the provisioner used.
	Error string `json:"error,omitempty"`
}

// Role parses the requested role. Only the two role kinds have one.
func (r Request) Role() (access.Role, error) { return access.ParseRole(r.Payload.Role) }

// Subject parses who the request is about.
func (r Request) Subject() (access.Subject, error) { return access.ParseSubject(r.Payload.Subject) }

// Describe is the one-line summary a commit message and an audit row carry.
func (r Request) Describe() string {
	switch r.Kind {
	case KindRoleGrant:
		return "grant " + r.Payload.Role + " to " + r.Payload.Subject
	case KindRoleRevoke:
		return "revoke " + r.Payload.Role + " from " + r.Payload.Subject
	case KindGroupJoin:
		return "add " + r.Payload.User + " to " + r.Payload.Group
	case KindGroupLeave:
		return "remove " + r.Payload.User + " from " + r.Payload.Group
	case KindGroupCreate:
		return "create the group " + r.Payload.Path
	case KindGroupDelete:
		return "delete the group " + r.Payload.Path
	case KindUserCreate:
		return "create the account " + r.Payload.User +
			" (" + r.Payload.FirstName + " " + r.Payload.LastName + ")"
	case KindUserDelete:
		// "disable", not "delete": the word has to match what actually happens
		// to the account, because this sentence is what the commit message and
		// every audit row say, and a trail claiming an account was deleted
		// would be a trail nobody can reconcile with the realm.
		return "disable the account " + r.Payload.User
	default:
		return string(r.Kind)
	}
}

// Validate checks the payload against its kind.
//
// It rejects a field the kind does not use as well as a missing one. An ignored
// field is how a client ends up believing it asked for something else — a
// group.join carrying a `role` looks, to whoever asked, like a request that
// will grant that role.
func (r Request) Validate() error {
	p := r.Payload
	switch r.Kind {
	case KindRoleGrant, KindRoleRevoke:
		if _, err := access.ParseRole(p.Role); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if _, err := access.ParseSubject(p.Subject); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		return reject(map[string]string{
			"group": p.Group, "user": p.User, "path": p.Path,
			"firstName": p.FirstName, "lastName": p.LastName,
		}, r.Kind)

	case KindGroupJoin, KindGroupLeave:
		if err := access.ValidGroupPath(p.Group); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		subject, err := access.ParseSubject(p.User)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if subject.IsGroup() {
			return fmt.Errorf("%w: %s is about a USER and a group, not two groups", ErrInvalid, r.Kind)
		}
		return reject(map[string]string{
			"role": p.Role, "subject": p.Subject, "path": p.Path,
			"firstName": p.FirstName, "lastName": p.LastName,
		}, r.Kind)

	case KindGroupCreate, KindGroupDelete:
		if err := access.ValidGroupPath(p.Path); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if access.GroupParent(p.Path) == "" {
			return fmt.Errorf("%w: %s is the root — every group hangs off /acme",
				ErrInvalid, p.Path)
		}
		return reject(map[string]string{
			"role": p.Role, "subject": p.Subject, "group": p.Group, "user": p.User,
			"firstName": p.FirstName, "lastName": p.LastName,
		}, r.Kind)

	case KindUserCreate:
		if err := nickname(p.User); err != nil {
			return err
		}
		if err := personName("firstName", p.FirstName); err != nil {
			return err
		}
		if err := personName("lastName", p.LastName); err != nil {
			return err
		}
		return reject(map[string]string{
			"role": p.Role, "subject": p.Subject, "group": p.Group, "path": p.Path,
		}, r.Kind)

	case KindUserDelete:
		if err := nickname(p.User); err != nil {
			return err
		}
		// The names are the create's alone. Offboarding names an account that
		// already exists, and a payload carrying a first name looks — to
		// whoever wrote it — like something warrant is going to check against
		// the account it is about.
		return reject(map[string]string{
			"role": p.Role, "subject": p.Subject, "group": p.Group, "path": p.Path,
			"firstName": p.FirstName, "lastName": p.LastName,
		}, r.Kind)

	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalid, r.Kind)
	}
}

// nickname holds the handle an account is being created with, or retired by, to
// exactly the rules every other handle in this system is held to — it is parsed
// as a SUBJECT, so a name warrant would refuse to grant a role to is a name it
// refuses to create.
//
// On top of that, the two machine namespaces are refused. A `bot-` account
// carries a credential set by hand and a `service-account-` one exists because
// a Keycloak client does: neither is something onboarding can produce or
// offboarding can retire, and an account created in either namespace would be
// an account nobody can ever sign in as.
func nickname(handle string) error {
	subject, err := access.ParseSubject(handle)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if subject.IsGroup() {
		return fmt.Errorf("%w: %s is a group path — the account lifecycle is about a person",
			ErrInvalid, handle)
	}
	if access.IsMachineHandle(handle) {
		return fmt.Errorf("%w: %q and %q are the machines' namespaces — "+
			"a bot's credential and a client's service account are declared where "+
			"that bot or client is, not through a request",
			ErrInvalid, access.BotPrefix, access.ServiceAccountPrefix)
	}
	return nil
}

// nameLimit bounds a given or family name. Nothing else in a payload is
// measured here — the handles are the access package's business and a reason is
// prose — but these two are written straight into a YAML part and shown as an
// identity, so a newline would break the file and a paragraph would be a name
// no roster can draw.
const nameLimit = 64

func personName(field, value string) error {
	if value == "" {
		return fmt.Errorf("%w: user.create needs a %s", ErrInvalid, field)
	}
	if value != strings.TrimSpace(value) {
		return fmt.Errorf("%w: %s has leading or trailing space", ErrInvalid, field)
	}
	if strings.ContainsAny(value, "\n\r") {
		return fmt.Errorf("%w: %s is one line", ErrInvalid, field)
	}
	if len([]rune(value)) > nameLimit {
		return fmt.Errorf("%w: %s is longer than %d characters", ErrInvalid, field, nameLimit)
	}
	return nil
}

func reject(foreign map[string]string, kind Kind) error {
	for field, value := range foreign {
		if value != "" {
			return fmt.Errorf("%w: %s takes no %s", ErrInvalid, kind, field)
		}
	}
	return nil
}

// Event is one line of the trail, and the row the audit feed serves.
//
// Filed, decided and applied are separate events rather than columns on the
// request because they happen at different times to different people, and the
// question an incident asks is "what happened, in order" — which a row with
// three timestamps cannot answer once anything has gone round twice.
type Event struct {
	ID        int64     `json:"id"`
	RequestID uuid.UUID `json:"requestId"`
	At        time.Time `json:"at"`
	// Actor is who did it, or "warrant" for the steps the service takes itself.
	Actor  string `json:"actor"`
	Action string `json:"action"`
	// Summary is Request.Describe at the time, copied so the feed reads without
	// a join and stays readable after the request is anything else.
	Summary string `json:"summary,omitempty"`
	Note    string `json:"note,omitempty"`
	// Detail is the commit sha for an applied event, the error for a failed one.
	Detail string `json:"detail,omitempty"`
}

// The actions an event records.
const (
	// ActionRequested is somebody asking. It was "filed" until 2026-08-14 —
	// warrant's own word for the act is "request" everywhere else, and one verb
	// for one thing is worth a mixed history: rows written before the rename
	// still say "filed", and the console reads both (ActionFiledLegacy).
	ActionRequested = "requested"
	ActionApproved  = "approved"
	ActionRejected  = "rejected"
	ActionApplied   = "applied"
	ActionFailed    = "failed"

	// ActionFiledLegacy is what ActionRequested was called. Nothing writes it;
	// it is here so a reader can name the value it will find in old rows
	// instead of matching a bare string.
	ActionFiledLegacy = "filed"
)

// SystemActor is the actor of an event warrant wrote about itself.
const SystemActor = "warrant"

// Filter narrows a request listing.
type Filter struct {
	State State
	Kind  Kind
	// Mine restricts the answer to the requests this handle made. It is not an
	// authorisation boundary — everyone signed in may read every request, since
	// an access model nobody can see is one nobody can review — only a view.
	Mine  string
	Limit int
}

// Readiness is what became of an approved request — the answer to the question
// the requester is actually asking, which is not "did it commit" but "do I have
// the access".
//
// It is deliberately not a boolean. Three things can be true at once and each
// needs different words on a screen: the change may not have reached Keycloak
// yet, it may have reached Keycloak and still need a second system to catch up,
// and it may be entirely live and still not be in the asker's TOKEN.
//
// The account lifecycle is the clearest illustration of why the last of those
// is a state of its own, because the two kinds land on opposite sides of it. A
// user.create is LIVE the moment Keycloak shows the account: nobody is carrying
// a stale copy of an account that has never been signed into, and the first
// thing its holder does is the sign-in that mints the claims. A user.delete is
// not — disabling stops the NEXT sign-in and the next token refresh, while a
// session already open keeps working on the access token it holds, so the
// honest answer names that lag instead of reporting the offboarding as
// finished.
type Readiness struct {
	State ReadinessState `json:"state"`
	// Detail is the sentence the UI shows. It is written here rather than in
	// the SPA because the reason differs per state and per kind, and a client
	// re-deriving it would be a second place to get the nuance wrong.
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at,omitempty"`
}

// ReadinessState is how far an approved change has actually got.
type ReadinessState string

// The readiness states.
const (
	// ReadinessPending — committed, and the realm does not show it yet.
	ReadinessPending ReadinessState = "pending"
	// ReadinessPartial — the realm shows it, and something else still has to
	// land. Today that is exactly one case: an `argocd:` role is a realm role
	// AND a policy.csv binding, and only the first is Keycloak's to confirm.
	ReadinessPartial ReadinessState = "partial"
	// ReadinessSignIn — live everywhere warrant can see, and the holder's own
	// sessions still carry the old set. This is the state that actually
	// confuses people: nothing else reports it, so warrant must.
	ReadinessSignIn ReadinessState = "signin"
	// ReadinessLive — live, with nothing left to wait for. Creating a group is
	// the case: it grants nobody anything, so no token is stale.
	ReadinessLive ReadinessState = "live"
	// ReadinessUnknown — Keycloak could not be asked. Deliberately not
	// "pending": showing an outage as "not applied yet" has people waiting for
	// something that already happened.
	ReadinessUnknown ReadinessState = "unknown"
)
