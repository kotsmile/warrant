package oidcx

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Asking Keycloak who there is to pick.
//
// A delegation's subject is a free-typed string, and the failure mode of a
// free-typed subject is silent: a grant to a mistyped handle is invisible to
// its intended holder and looks, to whoever wrote it, exactly like one that
// works. An autosuggest over the realm is the cheap fix — the field still
// accepts anything, but the ordinary path is picking an account or a group
// that exists.
//
// It reads through the client-credentials grant on the service's own
// confidential client (`view-users` covers both the /users and /groups
// queries), so every deployment with a client secret has a directory. It was
// once built only for a service with a TokenStore, which quietly left warrant —
// a console with no machine caller — answering empty to every query.

// Directory answers subject autosuggest queries. The authenticator implements
// it when the deployment has a confidential client; the dev pass-through
// implements it with empty answers so an SPA renders the same locally.
type Directory interface {
	Suggest(ctx context.Context, query string) (Suggestions, error)
}

// Suggestions is one answer: the accounts and the groups matching a query.
// Both slices are non-nil so the JSON a transport writes is `[]`, never `null`.
type Suggestions struct {
	Users  []UserSuggestion  `json:"users"`
	Groups []GroupSuggestion `json:"groups"`
}

// UserSuggestion is one account, by the handle a delegation names.
type UserSuggestion struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
}

// The prefixes a group tree uses to say what a node IS.
//
// Nothing carries them today, and that is the point: the field derived from
// them answers "group" for every unprefixed node, so a UI written against it
// draws exactly what it draws now. The day the tree moves to “/`role-`, role
// nodes start answering "role" and that UI splits them without a release.
const (
	// NodeRolePrefix marks a node that represents a ROLE rather than a group.
	NodeRolePrefix = "role-"
	// NodeGroupPrefix is empty: a group node carries its bare name.
	NodeGroupPrefix = ""
)

// The values GroupSuggestion.Kind takes.
const (
	KindGroup = "group"
	KindRole  = "role"
)

// GroupSuggestion is one node of the group tree, by the full path a group
// delegation names (/acme/developer).
//
// It is called a GROUP suggestion for history: the tree is growing a second
// kind of node, and Kind is how a caller tells them apart. Locker and billing
// read Path and Name and ignore the rest, which is why this could be widened in
// place rather than replaced.
type GroupSuggestion struct {
	// Path and Name are IDENTIFIERS and are verbatim — whatever prefix a node's
	// name carries is part of the name Keycloak knows it by, and a delegation
	// written against a stripped one would match nothing. Stripping for display
	// is the caller's business, except in GroupName below, which exists only to
	// be displayed.
	Path string `json:"path"`
	Name string `json:"name"`
	// Kind is what this node represents: KindRole for a name spelled `role-<name>`,
	// KindGroup for `<name>` and for anything unprefixed.
	//
	// Derived from the node's own name rather than from its depth or from a
	// naming convention a caller would have to know. Depth is the tempting
	// alternative and it is wrong: the tree's shape is not fixed, and a UI that
	// decided "three segments means a role" would start lying the first time
	// somebody nests a group.
	Kind string `json:"kind,omitempty"`
	// Group and GroupName are the node's PARENT, filled only for a role, so a
	// caller never has to slice a path to find out which group a role belongs
	// to. GroupName has any node prefix stripped, because unlike Path and Name
	// it is a label rather than an identifier.
	Group     string `json:"group,omitempty"`
	GroupName string `json:"groupName,omitempty"`
}

// suggestLimit caps each half of the answer. A picker shows a handful; a query
// broad enough to match more is answered by typing another letter, not by a
// longer list.
const suggestLimit = 8

// Suggest resolves a query against the realm's users and groups. An empty
// query answers empty rather than listing everybody: the caller is a picker,
// not an export.
//
// A query beginning with `/` is a PATH and takes a different route — see
// suggestPath. Keycloak's group search matches a group's NAME, so a path query
// sent to it matches nothing at all: no group is named `/acme/web`. That
// broke the two things people actually do — pasting an identifier out of an
// audit row or a commit trailer, and restoring a picker from a shared URL — and
// callers were working around it by querying the leaf, which leans on leaf
// names being unique and can still be cut off by the result cap.
//
// The two routes cannot overlap: no Keycloak username and no group name may
// contain `/`, so a name query behaves exactly as it did before this branch
// existed.
func (a *authenticator) Suggest(ctx context.Context, query string) (Suggestions, error) {
	out := Suggestions{Users: []UserSuggestion{}, Groups: []GroupSuggestion{}}
	q := strings.TrimSpace(query)
	if q == "" || a.kcAdmin == nil {
		return out, nil
	}

	if strings.HasPrefix(q, "/") {
		// A path names a node in the tree and can never be a username, so the
		// account half is skipped rather than searched for something that
		// cannot match.
		groups, err := a.suggestPath(ctx, q)
		if err != nil {
			return Suggestions{}, err
		}
		out.Groups = groups
		return out, nil
	}

	// Keycloak matches username, first/last name and email; disabled accounts
	// are filtered here because a grant to one can never be exercised.
	var users []kcUser
	params := url.Values{
		"search": {q}, "max": {strconv.Itoa(suggestLimit)}, "briefRepresentation": {"true"},
	}
	if err := a.kcAdminGet(ctx, "/users?"+params.Encode(), &users); err != nil {
		return Suggestions{}, err
	}
	for _, u := range users {
		if !u.Enabled || u.Username == "" {
			continue
		}
		out.Users = append(out.Users, UserSuggestion{
			Username: u.Username,
			Name:     strings.TrimSpace(u.FirstName + " " + u.LastName),
			Email:    u.Email,
		})
	}

	// The /groups search answers matching BRANCHES of the tree — an ancestor
	// that matched nothing still appears, carrying the descendant that did —
	// so the tree is flattened and re-filtered before anything is offered.
	//
	// The re-filter is on the node's own NAME, never its path: every path under
	// a matching group contains that group's name, so a path filter dragged the
	// whole subtree in — and, worse, a needle that is a prefix of another name
	// (`web` inside `acme`) matched every path in the realm, flooding
	// the cap with strangers and starving out the real answer.
	var groups []kcGroup
	if err := a.kcAdminGet(ctx, "/groups?search="+url.QueryEscape(q), &groups); err != nil {
		return Suggestions{}, err
	}
	needle := strings.ToLower(q)
	out.Groups = collect(groups, func(g kcGroup) bool {
		return strings.Contains(strings.ToLower(g.Name), needle)
	})
	sortAndCap(&out.Groups)
	return out, nil
}

// suggestPath answers a query that is a path rather than a name.
//
// Three lookups, because they answer different questions and all are wanted:
//
//   - group-by-path resolves the query EXACTLY. This is the one that fixes the
//     bug: a pasted identifier resolves to the node it names, whatever its
//     leaf is called and however many other nodes share that leaf.
//   - the children endpoint lists what is DIRECTLY inside the resolved node.
//     Keycloak 23+ answers every group representation with subGroups empty
//     whatever the group holds (a performance change), so the children exist
//     nowhere else in the API — without this call a group with three roles in
//     it looked empty, and the picker said so.
//   - a name search on the last segment, filtered to paths under the query,
//     keeps the drill-down working while a child's name is being typed, and
//     still catches deeper descendants named like the leaf.
//
// A path that resolves to nothing is an empty answer, not an error: the field
// this feeds accepts free text, and somebody halfway through typing a path is
// the ordinary case rather than a failure.
func (a *authenticator) suggestPath(ctx context.Context, query string) ([]GroupSuggestion, error) {
	path := strings.TrimRight(query, "/")
	if path == "" {
		// "/" is not a node. Answering nothing beats answering the whole tree.
		return []GroupSuggestion{}, nil
	}

	seen := map[string]bool{}
	out := []GroupSuggestion{}
	add := func(gs []GroupSuggestion) {
		for _, g := range gs {
			if !seen[g.Path] {
				seen[g.Path] = true
				out = append(out, g)
			}
		}
	}

	// The exact node, plus whatever children the representation carries — and
	// when it carries none, the children endpoint, which is where Keycloak 23+
	// keeps them. A 404 there is an older server, whose representation above
	// already said everything.
	var exact kcGroup
	err := a.kcAdminGet(ctx, "/group-by-path"+pathEscape(path), &exact)
	switch {
	case err == nil:
		add(collect([]kcGroup{exact}, func(kcGroup) bool { return true }))
		if exact.ID != "" && len(exact.SubGroups) == 0 {
			var children []kcGroup
			err := a.kcAdminGet(ctx,
				"/groups/"+url.PathEscape(exact.ID)+"/children?max="+strconv.Itoa(suggestLimit), &children)
			if err != nil && !errors.Is(err, errKCUserNotFound) {
				return nil, err
			}
			add(collect(children, func(kcGroup) bool { return true }))
		}
	case errors.Is(err, errKCUserNotFound):
		// Nothing at that path — still worth offering what is under it.
	default:
		return nil, err
	}

	// The children, via the search that does work by name. Keycloak answers a
	// name search as branches, so filtering those to paths under the query is
	// what turns "every group called developer" into "the ones inside here".
	if leaf := path[strings.LastIndex(path, "/")+1:]; leaf != "" {
		var branches []kcGroup
		if err := a.kcAdminGet(ctx, "/groups?search="+url.QueryEscape(leaf), &branches); err != nil {
			return nil, err
		}
		prefix := path + "/"
		add(collect(branches, func(g kcGroup) bool {
			return g.Path == path || strings.HasPrefix(g.Path, prefix)
		}))
	}

	sortAndCap(&out)
	return out, nil
}

// collect flattens Keycloak's branches into suggestions, keeping the nodes a
// predicate accepts.
func collect(branches []kcGroup, keep func(kcGroup) bool) []GroupSuggestion {
	out := []GroupSuggestion{}
	var walk func(gs []kcGroup)
	walk = func(gs []kcGroup) {
		for _, g := range gs {
			if keep(g) {
				out = append(out, describe(g))
			}
			walk(g.SubGroups)
		}
	}
	walk(branches)
	return out
}

// describe fills in what a node IS, from its own name.
func describe(g kcGroup) GroupSuggestion {
	out := GroupSuggestion{Path: g.Path, Name: g.Name, Kind: KindGroup}
	if !strings.HasPrefix(g.Name, NodeRolePrefix) {
		return out
	}
	out.Kind = KindRole
	// The parent, so a caller never slices the path itself. A role at the root
	// has none, which is a tree nobody builds — but answering "" beats
	// answering a path that is not there.
	i := strings.LastIndex(g.Path, "/")
	if i <= 0 {
		return out
	}
	out.Group = g.Path[:i]
	// The parent's OWN leaf, which is the segment before the last one — not
	// g.Path[i+1:], which is this role's name.
	out.GroupName = stripNodePrefix(out.Group[strings.LastIndex(out.Group, "/")+1:])
	return out
}

// stripNodePrefix removes a node prefix for DISPLAY. It is applied to
// GroupName and to nothing else: Path and Name are identifiers, and a
// delegation written against a stripped one would match no group in Keycloak.
func stripNodePrefix(name string) string {
	return strings.TrimPrefix(name, NodeRolePrefix)
}

// pathEscape escapes each segment of a group path for use in a URL path,
// keeping the separators. A group name may contain a space, and Keycloak
// answers 404 for the unescaped form.
func pathEscape(path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

func sortAndCap(gs *[]GroupSuggestion) {
	sort.Slice(*gs, func(i, j int) bool { return (*gs)[i].Path < (*gs)[j].Path })
	if len(*gs) > suggestLimit {
		*gs = (*gs)[:suggestLimit]
	}
}

// Suggest on the pass-through answers empty: local dev has no realm to ask,
// and an SPA drawing an empty dropdown is the same SPA it is in prod.
func (p passthrough) Suggest(context.Context, string) (Suggestions, error) {
	return Suggestions{Users: []UserSuggestion{}, Groups: []GroupSuggestion{}}, nil
}
