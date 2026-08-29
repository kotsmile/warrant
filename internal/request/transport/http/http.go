// Package warranttransport exposes warrant's domain over HTTP as a JSON API. The
// SPA is served separately by the nginx (warrant-ui) container, which proxies
// /api and /auth here.
//
// One fence, and it is deliberately blunt: everything under /api is behind
// oidcx.Protect plus RequireAnyRole(warrant's roles). Reading is open to
// everybody who gets past it — the group tree, the roles, who holds what, every
// request and the whole audit feed — because an access model nobody can see is
// an access model nobody can review, and warrant exists to make it reviewable.
//
// Every WRITE goes through the service, and the service decides. There is no
// role gate on the approve route, and that is not an omission: a middleware can
// only ask "is this person an admin", where the question that matters is
// "may this person decide THIS request" — which depends on the role's selector,
// on the realm's group tree and on whose request it is. Half of
// that decision restated in a router is half a decision in a second place.
package warranttransport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/kotsmile/warrant/internal/access"
	"github.com/kotsmile/warrant/internal/lib/oidcx"
	"github.com/kotsmile/warrant/internal/provision"
	"github.com/kotsmile/warrant/internal/realm"
	"github.com/kotsmile/warrant/internal/request/entity"
	"github.com/kotsmile/warrant/internal/request/service"
)

// maxBody bounds a request body. A request payload is four short strings; a
// megabyte is already three orders of magnitude more than the largest one.
const maxBody = 1 << 20

// Router builds the HTTP handler.
//
// commitBase is the repository's web root (https://gitlab.com/acme/deploy),
// used to turn a commit sha into a link. It is passed in rather than read from
// a config here because the transport is the layer that decides how to LINK to
// what happened — the entity stores the sha and nothing else.
// `keycloak` says whether this deployment authenticates against a realm. It is
// passed rather than sniffed because the dev pass-through IMPLEMENTS
// oidcx.Directory — with empty answers — so "is there a directory" is a
// question the interface cannot answer: the assertion succeeds either way.
func Router(
	svc *service.Service, auth oidcx.Authenticator, commitBase string, keycloak bool,
	log *zap.Logger,
) http.Handler {
	h := &handlers{
		svc: svc, commitBase: strings.TrimRight(commitBase, "/"),
		keycloak: keycloak, log: orNop(log),
	}

	r := chi.NewRouter()
	r.Use(middleware.RealIP, middleware.Recoverer)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	if auth != nil {
		auth.Mount(r) // /auth/login, /auth/callback, /auth/logout, /auth/me — public
	}

	r.Group(func(r chi.Router) {
		if auth != nil {
			// Protect answers "who are you" (401 → login); the role gate
			// answers "are you in this system at all" (403, which logging in
			// again cannot fix). service.Gate carries every spelling of both
			// warrant roles, so the fence cannot know only half of them.
			r.Use(auth.Protect, oidcx.RequireAnyRole(service.Gate()...))
		}
		r.Route("/api", func(r chi.Router) {
			r.Get("/meta", h.meta)
			r.Get("/directory", h.directory(auth))
			r.Get("/groups", h.groups)
			// The ArgoCD projects a `project.<name>` role may name. Read out
			// of the checkout's projects.yaml, so it is the DECLARED set —
			// warrant cannot create one, and a grant against a project that is
			// not here is refused when the request is made.
			r.Get("/projects", h.projects)
			// The role grammar as data: which systems exist, what each may
			// reach, and how much — so the SPA's picker offers what the realm
			// declares instead of shipping a compiled copy of this list.
			r.Get("/vocabulary", h.vocabulary)
			r.Get("/roles", h.roles)
			r.Get("/users/{username}", h.user)
			r.Get("/audit", h.audit)

			r.Route("/requests", func(r chi.Router) {
				r.Get("/", h.listRequests)
				r.Post("/", h.createRequest)
				r.Get("/{id}", h.getRequest)
				// Approve and reject are POSTs because they are acts, not
				// pages: each writes an audit row and, for an approval, a
				// commit — neither of which may be replayed by a refresh or
				// prefetched by a browser.
				r.Post("/{id}/approve", h.approve)
				r.Post("/{id}/reject", h.reject)
			})
		})
	})
	return r
}

type handlers struct {
	svc        *service.Service
	commitBase string
	// keycloak is whether a realm is configured. False is a local run.
	keycloak bool
	log      *zap.Logger
}

// commitURL is the web link for a sha, empty when there is nothing to link to.
//
// Built here, from configuration, rather than stored on the request: the sha is
// what happened and the URL is one way of looking at it, and a URL in the
// database would be a copy that survives the repository moving.
func (h *handlers) commitURL(sha string) string {
	if sha == "" || h.commitBase == "" {
		return ""
	}
	return h.commitBase + "/-/commit/" + sha
}

func orNop(log *zap.Logger) *zap.Logger {
	if log == nil {
		return zap.NewNop()
	}
	return log
}

// actor resolves the caller. Behind Protect the session is always present,
// including under the dev pass-through, which injects a fixed identity rather
// than an empty one — a service that keys every request by a handle must never
// see an empty requester.
//
// Groups arrive EXPANDED (oidcx.Session.GroupTree): Keycloak's claim names only
// the exact groups an account is in, and a grant written for an enclosing group
// is meant to reach them too.
func actor(r *http.Request) service.Actor {
	s, _ := oidcx.UserFrom(r.Context())
	return service.Actor{
		User:    s.User,
		Name:    s.DisplayName(),
		Email:   s.Email,
		Picture: s.Picture,
		Roles:   s.Roles,
		Groups:  s.GroupTree(),
	}
}

// meta is who you are, what you may decide, and where the last change got to.
//
// canApproveSystem and canApproveGroups are what the SPA hides buttons with.
// They are courtesy, never the gate — the server refuses regardless, and the
// per-request answer is on the request itself (`canApprove`), because whether
// you may decide something depends on the something.
func (h *handlers) meta(w http.ResponseWriter, r *http.Request) {
	a := actor(r)
	groups, err := h.svc.AdminGroups(a)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": h.svc.Version(),
		// The deployment's two organisation facts, so the SPA never compiles
		// either in: the root group everything hangs off, and the mail domain
		// accounts are created under.
		"rootGroup":        access.RootGroup,
		"mailDomain":       provision.MailDomain,
		"user":             a.User,
		"name":             a.Name,
		"email":            a.Email,
		"picture":          a.Picture,
		"roles":            a.Roles,
		"groups":           a.Groups,
		"canApproveSystem": a.IsAdmin(),
		// The group PATHS this caller may decide for, resolved from the group
		// selectors their own roles carry — `org:group.ops:admin` is
		// /acme/ops, and everything inside it.
		"canApproveGroups": groups,
		// …and the SYSTEMS they administer, which is the third tier of the
		// additive rule: holding wiki:system:admin decides every wiki role
		// whatever group it is scoped to.
		"canApproveSystems": a.SystemAdmins(),
	})
}

// groups is the tree with the roles each node grants.
//
// A bare ARRAY, like every other list this API serves (/roles, /requests,
// /audit). It was an object once — {"groups": [...]} — and the SPA, which reads
// every list the same way, spread the envelope instead of the tree: `for … of`
// an object throws, the error boundary caught it, and since the group tree is
// what resolves selectors, that took out nearly every screen rather than one.
func (h *handlers) groups(w http.ResponseWriter, _ *http.Request) {
	m, err := h.svc.Model()
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m.Tree())
}

// projects is the ArgoCD AppProjects the role picker offers.
func (h *handlers) projects(w http.ResponseWriter, _ *http.Request) {
	list, err := h.svc.Projects()
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// vocabScope is what one selector kind may carry for one system.
type vocabScope struct {
	Scope    string   `json:"scope"`
	Accesses []string `json:"accesses"`
}

// vocabSystem is one system of GET /api/vocabulary: its name, the title a
// description opens with, and the scopes the picker may offer for it.
type vocabSystem struct {
	System string       `json:"system"`
	Title  string       `json:"title"`
	Scopes []vocabScope `json:"scopes"`
}

// vocabulary is the role grammar as data — the two built-in systems first,
// then the realm's declared ones in file order, which is the order a picker
// lists them.
//
// The scopes and accesses are ENUMERATED through access.Role.Validate rather
// than restated: a probe role is built for every (system, scope, access) cell
// and kept when it validates, so what this serves and what a request is held
// to cannot drift apart. The SPA used to mirror Validate by hand in
// scopesFor/accessesFor, which is exactly the copy this endpoint retires.
func (h *handlers) vocabulary(w http.ResponseWriter, _ *http.Request) {
	m, err := h.svc.Model()
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vocabularyOf(m.Systems()))
}

// vocabularyOf builds the answer from the declared systems — separate from the
// handler so the enumeration is testable without a service.
func vocabularyOf(declared []realm.SystemDef) []vocabSystem {
	type sys struct {
		name  access.System
		title string
	}
	systems := []sys{{access.SystemOrg, "Org"}, {access.SystemArgoCD, "ArgoCD"}}
	for _, def := range declared {
		systems = append(systems, sys{access.System(def.Name), def.Title})
	}

	kinds := []access.SelectorKind{
		access.SelectorSystem, access.SelectorGroup,
		access.SelectorProject, access.SelectorApp, access.SelectorUser,
	}
	out := make([]vocabSystem, 0, len(systems))
	for _, s := range systems {
		entry := vocabSystem{System: string(s.name), Title: s.title, Scopes: []vocabScope{}}
		for _, kind := range kinds {
			// The probe carries a qualifier wherever the kind takes one — which
			// accesses a scope offers never depends on WHICH group or project.
			sel := access.Selector{Kind: kind}
			switch kind {
			case access.SelectorGroup, access.SelectorProject, access.SelectorApp:
				sel.Qualifier = "x"
			}
			accesses := []string{}
			for _, a := range access.Accesses() {
				probe := access.Role{System: s.name, Selector: sel, Access: a}
				if probe.Validate() == nil {
					accesses = append(accesses, string(a))
				}
			}
			if len(accesses) > 0 {
				entry.Scopes = append(entry.Scopes, vocabScope{Scope: string(kind), Accesses: accesses})
			}
		}
		out = append(out, entry)
	}
	return out
}

// roleView is one row of GET /api/roles.
type roleView struct {
	Role        string `json:"role"`
	Description string `json:"description,omitempty"`
	System      string `json:"system"`
	// Selector is the middle segment as one opaque token — `group.web.developer`,
	// `group`, `app.web-api`, `user`, `system`. It is NOT split into a kind
	// and a project: a group selector is a path, and re-splitting it in a UI
	// would put the mapping in two places.
	Selector string `json:"selector"`
	Access   string `json:"access"`
	// Unknown marks a realm role this build cannot parse — one added by hand,
	// or left behind by a rename. It is listed rather than hidden: it is in the
	// realm, and a console that dropped it would make the one role nothing
	// enforces the one role nobody can see.
	Unknown bool          `json:"unknown,omitempty"`
	Holders realm.Holders `json:"holders"`
	// Via is set only when `heldBy` filtered this list: where the role reaches
	// that subject from — a group path, or "direct". It is the answer the filter
	// is asked for. "alice holds it" without "through
	// /acme/web/role-developer" gives nobody a next step, and the subject
	// column alone cannot say it: what stands there is a GROUP, not the person
	// who was searched for.
	Via string `json:"via,omitempty"`
}

// roles is the realm's roles with who reaches each. The filters are the four
// the SPA offers, applied here so a large realm does not travel over the wire
// to be filtered in a browser.
func (h *handlers) roles(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.Model()
	if err != nil {
		h.fail(w, err)
		return
	}
	q := r.URL.Query()
	var (
		wantSystem = q.Get("system")
		// `selector` and `access` are a LADDER, not an equality: asking for
		// read on project.web is asking what reaches AT LEAST that far,
		// so a wider selector (the whole system, an enclosing group) and a
		// higher access match too. The widening is structural — Reaches goes
		// through the parsed selector and the group tree — so `group.web`
		// still never picks up `group.acme` the way a string prefix would,
		// and an unparsable filter matches nothing rather than nearly the
		// right set.
		wantSelector = q.Get("selector")
		wantAccess   = access.Access(q.Get("access"))
		needle       = strings.ToLower(strings.TrimSpace(q.Get("q")))
		// One parameter for both kinds of subject: a group path starts with a
		// slash and a username cannot, so the shape decides. `direct` drops what
		// a group ABOVE the subject grants — the offboarding question ("what is
		// theirs personally") rather than the access question.
		wantHeld   = strings.TrimSpace(q.Get("heldBy"))
		onlyDirect = q.Get("direct") == "1"
	)
	// Resolving membership is the whole reason this filter is here and not in
	// the browser: the SPA has the holders of a role but not the groups a person
	// is in, so a username there could only ever match a DIRECT grant — which is
	// the one kind almost nobody has.
	var heldRoles map[string]string
	if wantHeld != "" && !strings.HasPrefix(wantHeld, "/") {
		heldRoles = map[string]string{}
		for _, g := range m.Grants(wantHeld) {
			heldRoles[g.Role] = g.Via
		}
	}
	var wantSel *access.Selector
	if wantSelector != "" {
		if sel, err := access.ParseSelector(wantSelector); err == nil {
			wantSel = &sel
		}
	}
	paths := m.GroupPaths()

	out := []roleView{}
	for _, def := range m.RoleDefinitions() {
		view := roleView{
			Role:        def.Name,
			Description: def.Description,
			// Exact names: one role has one spelling, so a holder either has
			// this name or does not.
			Holders: m.HoldersOf(def.Name, nil),
		}
		parsed, parseErr := access.ParseRole(def.Name)
		if parseErr == nil {
			view.System = string(parsed.System)
			view.Selector = parsed.Selector.String()
			view.Access = string(parsed.Access)
		} else {
			view.Unknown = true
		}

		if wantSystem != "" && view.System != wantSystem {
			continue
		}
		// An unknown role has nothing to put on the ladder, so any structural
		// filter excludes it — as before, when these were string equalities
		// against its empty fields.
		if wantSelector != "" &&
			(parseErr != nil || wantSel == nil || !parsed.Selector.Reaches(*wantSel, paths)) {
			continue
		}
		if wantAccess != "" && (parseErr != nil || !parsed.Access.AtLeast(wantAccess)) {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(def.Name+" "+def.Description), needle) {
			continue
		}
		if wantHeld != "" {
			via, ok := heldVia(view.Holders, heldRoles, def.Name, wantHeld, onlyDirect)
			if !ok {
				continue
			}
			view.Via = via
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, out)
}

// heldVia answers whether `subject` reaches this role, and from where.
//
// A GROUP subject is answered from the holders: a grant on the node itself, or
// — unless only direct grants were asked for — one on a group ABOVE it, since a
// role over a group covers everything inside it. A USER subject is answered
// from the grants map, which resolved that walk already.
func heldVia(h realm.Holders, grants map[string]string, role, subject string, onlyDirect bool) (string, bool) {
	if grants != nil {
		via, ok := grants[role]
		if !ok || (onlyDirect && via != realm.ViaDirect) {
			return "", false
		}
		return via, true
	}
	for _, path := range h.Groups {
		if path == subject || (!onlyDirect && strings.HasPrefix(subject, path+"/")) {
			return path, true
		}
	}
	return "", false
}

// user is one account: its groups, and every role it effectively holds with the
// group each one arrives through.
func (h *handlers) user(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.Model()
	if err != nil {
		h.fail(w, err)
		return
	}
	username := chi.URLParam(r, "username")
	acc, ok := m.Account(username)
	if !ok {
		writeErr(w, http.StatusNotFound, "there is no account "+username)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username":         acc.Username,
		"name":             acc.Name,
		"email":            acc.Email,
		"serviceAccountOf": acc.ServiceAccountOf,
		"groups":           acc.Groups,
		"roles":            m.Grants(username),
	})
}

// requestView is a request plus the two answers a screen needs about it: who
// may decide it, and whether the person looking is one of them.
//
// The payload is FLATTENED here — `role` and `subject` at the top level rather
// than under a `payload` object — and that is the contract on both sides:
// createRequestBody takes the same flat shape going in, so a client never has
// to know that the server nests them. It used to embed entity.Request, which
// sent `payload.role` and `state`, while the SPA read `role` and `status`; the
// visible half of that was every request in the queue reading "grant ? to ?".
//
// `status` rather than `state` for the same reason: the query parameter has
// always been ?status=, so status is this API's word and state is the domain's.
type requestView struct {
	ID        uuid.UUID    `json:"id"`
	Kind      entity.Kind  `json:"kind"`
	Status    entity.State `json:"status"`
	Author    string       `json:"author"`
	CreatedAt time.Time    `json:"createdAt"`
	// The payload, flat. Which of these is filled is the kind's business.
	Role    string `json:"role,omitempty"`
	Subject string `json:"subject,omitempty"`
	Group   string `json:"group,omitempty"`
	User    string `json:"user,omitempty"`
	Path    string `json:"path,omitempty"`
	// FirstName and LastName are user.create's. They travel back out as well as
	// in because the queue row for an onboarding is the only place anybody sees
	// the name before the account exists — and after it is approved they are the
	// record of what was asked for, which is not the same thing as what the
	// realm says today.
	FirstName string `json:"firstName,omitempty"`
	LastName  string `json:"lastName,omitempty"`
	// Reason is why the REQUESTER asked; DecisionNote is what the approver
	// wrote. Two different people writing two different sentences, so they are
	// two fields — the screen shows the first as "Why" and the second beside
	// the decision.
	Reason       string     `json:"reason,omitempty"`
	DecidedBy    string     `json:"decidedBy,omitempty"`
	DecidedAt    *time.Time `json:"decidedAt,omitempty"`
	DecisionNote string     `json:"decisionNote,omitempty"`
	Commit       string     `json:"commit,omitempty"`
	// Error is why a failed request failed, in the provisioner's words.
	Error string `json:"error,omitempty"`
	// Approver is the role the approval map puts FIRST — the one to go and ask,
	// which for anything group-scoped is that group's admin rather than the
	// system admin who could also do it. It is what a queue row shows.
	Approver string `json:"approver,omitempty"`
	// Approvers is the whole list, for the detail screen: "or a system admin"
	// is the sentence somebody needs when the first name is on holiday.
	Approvers []string `json:"approvers"`
	// ApproverNote explains a list that is not the obvious one — today, an
	// ArgoCD project whose manifest declares no owning group, which routes to
	// the system admin alone. Without it a stale annotation looks exactly like
	// a policy decision somebody made deliberately.
	ApproverNote string `json:"approverNote,omitempty"`
	CanApprove   bool   `json:"canApprove"`
	// CannotApproveReason is the server's own sentence for a refusal, so the
	// SPA never has to restate the rule to explain a disabled button.
	CannotApproveReason string         `json:"cannotApproveReason,omitempty"`
	Events              []entity.Event `json:"events,omitempty"`
	// CommitURL is the sha as a link. Absent when there is no sha, which the
	// SPA already falls back on — the point of showing a sha is clicking
	// through to the diff.
	CommitURL string `json:"commitUrl,omitempty"`
	// Readiness is what became of the change, asked of Keycloak. Absent for a
	// request that was never approved.
	Readiness entity.Readiness `json:"readiness,omitempty"`
}

func (h *handlers) view(
	ctx context.Context, a service.Actor, r entity.Request, events []entity.Event,
) requestView {
	v := requestView{
		ID:           r.ID,
		Kind:         r.Kind,
		Status:       r.State,
		Author:       r.Author,
		CreatedAt:    r.CreatedAt,
		Role:         r.Payload.Role,
		Subject:      r.Payload.Subject,
		Group:        r.Payload.Group,
		User:         r.Payload.User,
		Path:         r.Payload.Path,
		FirstName:    r.Payload.FirstName,
		LastName:     r.Payload.LastName,
		Reason:       r.Reason,
		DecidedBy:    r.DecidedBy,
		DecidedAt:    r.DecidedAt,
		DecisionNote: r.Note,
		Commit:       r.Commit,
		Error:        r.Error,
		Events:       events,
		Approvers:    []string{},
		CommitURL:    h.commitURL(r.Commit),
		Readiness:    h.svc.Readiness(ctx, r),
	}
	if approval, err := h.svc.Approval(r); err == nil {
		v.ApproverNote = approval.Note
		if len(approval.Roles) > 0 {
			v.Approvers = approval.Roles
			v.Approver = approval.Roles[0]
		}
	}
	if err := h.svc.CanApprove(a, r); err != nil {
		v.CannotApproveReason = err.Error()
	} else {
		v.CanApprove = true
	}
	return v
}

func (h *handlers) listRequests(w http.ResponseWriter, r *http.Request) {
	a := actor(r)
	q := r.URL.Query()
	f := entity.Filter{
		State: entity.State(q.Get("status")),
		Kind:  entity.Kind(q.Get("kind")),
	}
	if q.Get("mine") == "true" {
		f.Mine = a.User
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil {
		f.Limit = n
	}

	items, err := h.svc.List(r.Context(), f)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]requestView, 0, len(items))
	for _, item := range items {
		out = append(out, h.view(r.Context(), a, item, nil))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) getRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	req, events, err := h.svc.Get(r.Context(), id)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.view(r.Context(), actor(r), req, events))
}

// createRequestBody is what the SPA posts. It is the payload flattened, so a
// client writes {kind, role, subject} rather than a nested object whose shape
// depends on the kind.
type createRequestBody struct {
	Kind      entity.Kind `json:"kind"`
	Role      string      `json:"role,omitempty"`
	Subject   string      `json:"subject,omitempty"`
	Group     string      `json:"group,omitempty"`
	User      string      `json:"user,omitempty"`
	Path      string      `json:"path,omitempty"`
	FirstName string      `json:"firstName,omitempty"`
	LastName  string      `json:"lastName,omitempty"`
	Reason    string      `json:"reason,omitempty"`
}

func (h *handlers) createRequest(w http.ResponseWriter, r *http.Request) {
	var body createRequestBody
	if !decode(w, r, &body) {
		return
	}
	req, err := h.svc.Request(r.Context(), actor(r), entity.Request{
		Kind:   body.Kind,
		Reason: strings.TrimSpace(body.Reason),
		Payload: entity.Payload{
			Role:    strings.TrimSpace(body.Role),
			Subject: strings.TrimSpace(body.Subject),
			Group:   strings.TrimSpace(body.Group),
			User:    strings.TrimSpace(body.User),
			Path:    strings.TrimSpace(body.Path),
			// Trimmed like the rest, and the entity refuses an untrimmed one
			// anyway: a name is written straight into a realm part, and a
			// trailing space there is a difference nothing renders and every
			// comparison sees.
			FirstName: strings.TrimSpace(body.FirstName),
			LastName:  strings.TrimSpace(body.LastName),
		},
	})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.view(r.Context(), actor(r), req, nil))
}

// decisionBody is the note an approver leaves. Optional on an approval and
// worth asking for on a rejection, which is a UI decision rather than a
// validation one — a required field here would be answered with "no".
type decisionBody struct {
	Note string `json:"note,omitempty"`
}

func (h *handlers) approve(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.svc.Approve)
}

func (h *handlers) reject(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.svc.Reject)
}

func (h *handlers) decide(
	w http.ResponseWriter, r *http.Request,
	fn func(ctx context.Context, a service.Actor, id uuid.UUID, note string) (entity.Request, error),
) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body decisionBody
	if !decode(w, r, &body) {
		return
	}
	req, err := fn(r.Context(), actor(r), id, strings.TrimSpace(body.Note))
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.view(r.Context(), actor(r), req, nil))
}

// eventView is one trail row plus, for an `applied` event, the same commit link
// the decision panel shows. The same construction, not a second one: two ways
// of building the URL is two ways of getting it wrong when the repository moves.
type eventView struct {
	entity.Event
	DetailURL string `json:"detailUrl,omitempty"`
}

func (h *handlers) eventViews(events []entity.Event) []eventView {
	out := make([]eventView, 0, len(events))
	for _, e := range events {
		v := eventView{Event: e}
		if e.Action == entity.ActionApplied {
			v.DetailURL = h.commitURL(e.Detail)
		}
		out = append(out, v)
	}
	return out
}

func (h *handlers) audit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := h.svc.Feed(r.Context(), limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.eventViews(events))
}

// directoryHandler serves the object picker off the authenticator's Keycloak
// directory — the SAME endpoint shape wiki and billing serve, so the shared
// SuggestInput in @devtools/components works here unchanged.
//
// It reaches Keycloak rather than warrant's own model deliberately: the picker
// is about who EXISTS, and an account Keycloak knows about that is missing from
// the committed parts is exactly the case somebody is about to request
// for. An authenticator with no directory answers empty rather than erroring —
// the field it feeds accepts free text either way, so "no suggestions" is a
// degraded picker rather than a broken form.
func (h *handlers) directory(auth oidcx.Authenticator) http.HandlerFunc {
	dir, _ := auth.(oidcx.Directory)
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("q")
		// No realm — a local run behind the dev pass-through, whose Suggest
		// answers empty by design. The CHECKOUT knows every account and every
		// node, and it is where the rest of this screen already comes from, so
		// answering from it makes the picker work locally instead of silently
		// offering nothing. Never a fallback for an OUTAGE: a configured
		// deployment goes to Keycloak and reports a failure as one.
		if dir == nil || !h.keycloak {
			h.suggestFromModel(w, query)
			return
		}
		s, err := dir.Suggest(r.Context(), query)
		if err != nil {
			// Keycloak being unreachable degrades the picker, never the form —
			// but not silently, or a directory misconfiguration would look
			// exactly like an empty realm.
			h.log.Warn("directory suggest failed", zap.Error(err))
			writeErr(w, http.StatusBadGateway, "directory unavailable")
			return
		}
		writeJSON(w, http.StatusOK, s)
	}
}

// suggestFromModel answers the picker out of the committed realm.
//
// It matches the way Keycloak's own search does — a substring, over the things
// a person would type: a handle, a display name, an address, a node's name or
// its path. Nothing is ranked: the sets here are tens of entries, and a local
// picker that sorted differently from the deployed one would teach the wrong
// habit.
func (h *handlers) suggestFromModel(w http.ResponseWriter, query string) {
	out := oidcx.Suggestions{Users: []oidcx.UserSuggestion{}, Groups: []oidcx.GroupSuggestion{}}
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	m, err := h.svc.Model()
	if err != nil {
		h.fail(w, err)
		return
	}

	for _, a := range m.Accounts() {
		if strings.Contains(strings.ToLower(a.Username+" "+a.Name+" "+a.Email), needle) {
			out.Users = append(out.Users, oidcx.UserSuggestion{
				Username: a.Username, Name: a.Name, Email: a.Email,
			})
		}
	}
	for _, path := range m.GroupPaths() {
		if !strings.Contains(strings.ToLower(path), needle) {
			continue
		}
		leaf := path[strings.LastIndex(path, "/")+1:]
		g := oidcx.GroupSuggestion{Path: path, Name: leaf, Kind: oidcx.KindGroup}
		// A role node carries its parent, so the picker can draw it as the two
		// chips it draws against Keycloak — the local shape must not differ.
		if access.IsRoleNode(leaf) {
			parent := path[:strings.LastIndex(path, "/")]
			g.Kind = oidcx.KindRole
			g.Group = parent
			g.GroupName = parent[strings.LastIndex(parent, "/")+1:]
		}
		out.Groups = append(out.Groups, g)
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------- plumbing

func pathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "not a request id")
		return uuid.Nil, false
	}
	return id, true
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "could not read the body")
		return false
	}
	if len(body) == 0 {
		return true
	}
	if err := json.Unmarshal(body, into); err != nil {
		writeErr(w, http.StatusBadRequest, "malformed JSON")
		return false
	}
	return true
}

// fail maps a domain error to a status. The mapping lives here and only here,
// so a handler never has to read a message to decide what happened.
func (h *handlers) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, entity.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, entity.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, entity.ErrForbidden):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, entity.ErrNotPending):
		// 409, not 403: somebody else decided it first, which is a state
		// conflict rather than a permission the caller lacks — and the SPA
		// reloads on this rather than telling them to ask for access.
		writeErr(w, http.StatusConflict, err.Error())
	default:
		h.log.Error("request failed", zap.Error(err))
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
