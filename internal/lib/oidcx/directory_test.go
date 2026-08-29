package oidcx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The /groups search answers branches: an ancestor that matched nothing still
// arrives, carrying the descendant that did. Suggest must flatten the tree and
// offer only what actually matches — and never a disabled account.
func TestSuggestFlattensGroupsAndFiltersUsers(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/users"):
			if got := r.URL.Query().Get("search"); got != "dev" {
				t.Errorf("users search = %q, want the query", got)
			}
			_ = json.NewEncoder(w).Encode([]kcUser{
				{Username: "devnull", FirstName: "Ivan", LastName: "Devov", Enabled: true},
				{Username: "gone-dev", Enabled: false},
			})
		case strings.HasPrefix(r.URL.Path, "/groups"):
			_ = json.NewEncoder(w).Encode([]kcGroup{{
				Name: "acme", Path: "/acme",
				SubGroups: []kcGroup{{Name: "developer", Path: "/acme/developer"}},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := &authenticator{kcAdmin: srv.Client(), kcAdminURL: srv.URL}

	// Act
	got, err := a.Suggest(context.Background(), "dev")

	// Assert
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(got.Users) != 1 || got.Users[0].Username != "devnull" || got.Users[0].Name != "Ivan Devov" {
		t.Fatalf("users = %+v, want only the enabled account", got.Users)
	}
	if len(got.Groups) != 1 || got.Groups[0].Path != "/acme/developer" {
		// /acme itself does not match "dev" and must not be offered just
		// because Keycloak sent it as the branch's root.
		t.Fatalf("groups = %+v, want only the matching descendant", got.Groups)
	}
}

// An empty query is a picker nobody has typed into — it answers empty rather
// than listing the realm, and costs no admin-API round trip.
func TestSuggestAnswersEmptyForAnEmptyQuery(t *testing.T) {
	// Arrange: no server at all — a request would fail, which is the assertion.
	a := &authenticator{}

	// Act
	got, err := a.Suggest(context.Background(), "   ")

	// Assert
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if got.Users == nil || got.Groups == nil || len(got.Users)+len(got.Groups) != 0 {
		t.Fatalf("Suggest = %+v, want empty non-nil slices", got)
	}
}

// realmStub serves the admin-API reads Suggest makes, over a fixed tree —
// answering them the way Keycloak 23+ does: the name search returns branches
// from the root down to the matches and NO further, group-by-path returns the
// node with subGroups empty, and children live behind /groups/{id}/children.
type realmStub struct {
	tree []kcGroup
	// paths records every admin path asked for, so a test can assert WHICH
	// lookup answered — the difference between a path query and a name query is
	// the whole point of the branch.
	paths []string
}

func (s *realmStub) start(t *testing.T) *authenticator {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.paths = append(s.paths, r.URL.Path)
		switch {
		case strings.HasPrefix(r.URL.Path, "/users"):
			_ = json.NewEncoder(w).Encode([]kcUser{})

		case strings.HasPrefix(r.URL.Path, "/group-by-path"):
			want := strings.TrimPrefix(r.URL.Path, "/group-by-path")
			node, ok := s.find(s.tree, want)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			// Keycloak 23+ answers the node ALONE, whatever it holds.
			node.SubGroups = nil
			_ = json.NewEncoder(w).Encode(node)

		case strings.HasPrefix(r.URL.Path, "/groups/") && strings.HasSuffix(r.URL.Path, "/children"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/groups/"), "/children")
			node, ok := s.byID(s.tree, id)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			children := make([]kcGroup, 0, len(node.SubGroups))
			for _, c := range node.SubGroups {
				c.SubGroups = nil
				children = append(children, c)
			}
			_ = json.NewEncoder(w).Encode(children)

		case strings.HasPrefix(r.URL.Path, "/groups"):
			_ = json.NewEncoder(w).Encode(pruneToMatches(s.tree, r.URL.Query().Get("search")))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &authenticator{kcAdmin: srv.Client(), kcAdminURL: srv.URL}
}

func (s *realmStub) find(gs []kcGroup, path string) (kcGroup, bool) {
	for _, g := range gs {
		if g.Path == path {
			return g, true
		}
		if hit, ok := s.find(g.SubGroups, path); ok {
			return hit, true
		}
	}
	return kcGroup{}, false
}

func (s *realmStub) byID(gs []kcGroup, id string) (kcGroup, bool) {
	for _, g := range gs {
		if g.ID == id {
			return g, true
		}
		if hit, ok := s.byID(g.SubGroups, id); ok {
			return hit, true
		}
	}
	return kcGroup{}, false
}

// pruneToMatches is Keycloak 23+'s name search: the branches from the root down
// to every group whose name contains the query — a match's own children are not
// carried unless they match too.
func pruneToMatches(gs []kcGroup, q string) []kcGroup {
	needle := strings.ToLower(q)
	out := []kcGroup{}
	for _, g := range gs {
		children := pruneToMatches(g.SubGroups, q)
		if strings.Contains(strings.ToLower(g.Name), needle) || len(children) > 0 {
			g.SubGroups = children
			out = append(out, g)
		}
	}
	return out
}

// A tree with two groups sharing a leaf name, and a role node under one of
// them — the shape the “/`role-` migration produces.
func migratedTree() []kcGroup {
	return []kcGroup{{
		ID: "id-acme", Name: "acme", Path: "/acme",
		SubGroups: []kcGroup{
			{
				ID: "id-web", Name: "web", Path: "/acme/web",
				SubGroups: []kcGroup{
					{ID: "id-web-dev", Name: "developer", Path: "/acme/web/developer"},
					{ID: "id-web-appr", Name: "role-approver", Path: "/acme/web/role-approver"},
				},
			},
			{
				ID: "id-ops", Name: "ops", Path: "/acme/ops",
				SubGroups: []kcGroup{{ID: "id-ops-dev", Name: "developer", Path: "/acme/ops/developer"}},
			},
		},
	}}
}

// The defect: a query that IS a path matched nothing, because no group is
// NAMED `/acme/web`. Pasting an identifier out of an audit row or
// restoring a picker from a shared URL are the two cases that hit it.
func TestSuggestResolvesAPathExactly(t *testing.T) {
	// Arrange — `developer` is ambiguous by name and exact by path.
	stub := &realmStub{tree: migratedTree()}
	a := stub.start(t)

	// Act
	got, err := a.Suggest(context.Background(), "/acme/ops/developer")

	// Assert
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(got.Groups) != 1 || got.Groups[0].Path != "/acme/ops/developer" {
		t.Fatalf("groups = %+v, want the one node the path names", got.Groups)
	}
	if got.Groups[0].Name != "developer" || got.Groups[0].Kind != KindGroup {
		t.Errorf("node = %+v", got.Groups[0])
	}
	// A path is never a username, so the account half is not even asked for.
	for _, p := range stub.paths {
		if strings.HasPrefix(p, "/users") {
			t.Errorf("a path query searched for users: %q", stub.paths)
		}
	}
	if !slicesContainsPrefix(stub.paths, "/group-by-path") {
		t.Errorf("the exact lookup was never made: %q", stub.paths)
	}
}

// Typing a path and carrying on drills DOWN: the children are offered, and
// only the ones actually under the query.
func TestSuggestOffersChildrenOfAPath(t *testing.T) {
	// Arrange
	stub := &realmStub{tree: migratedTree()}
	a := stub.start(t)

	// Act
	got, err := a.Suggest(context.Background(), "/acme/web")

	// Assert
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	var paths []string
	for _, g := range got.Groups {
		paths = append(paths, g.Path)
	}
	for _, want := range []string{
		"/acme/web", "/acme/web/developer", "/acme/web/role-approver",
	} {
		if !contains(paths, want) {
			t.Errorf("%s is missing from %q", want, paths)
		}
	}
	// The OTHER `developer` is not under this path and must not be offered.
	if contains(paths, "/acme/ops/developer") {
		t.Errorf("a sibling branch leaked in: %q", paths)
	}
	// On Keycloak 23+ no other lookup carries them, so the children endpoint
	// must have been the one asked.
	if !slicesContainsPrefix(stub.paths, "/groups/id-web/children") {
		t.Errorf("the children endpoint was never asked: %q", stub.paths)
	}
}

// The defect behind "nothing inside web": the name-route re-filter matched
// the query against PATHS, and every path in the realm contains `webcorp`,
// which contains `web` — so that query matched the whole tree, and the
// answer cap then cut off the part that was actually asked for. The filter is
// on the node's own name, so a match never drags its subtree in.
func TestANameQueryDoesNotDragDescendantsOfAMatch(t *testing.T) {
	// Arrange — a pre-23 server, whose search DOES carry the matches' subtrees.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/users"):
			_ = json.NewEncoder(w).Encode([]kcUser{})
		case strings.HasPrefix(r.URL.Path, "/groups"):
			_ = json.NewEncoder(w).Encode([]kcGroup{{
				Name: "webcorp", Path: "/webcorp",
				SubGroups: []kcGroup{
					{Name: "hr", Path: "/webcorp/hr",
						SubGroups: []kcGroup{{Name: "role-admin", Path: "/webcorp/hr/role-admin"}}},
					{Name: "web", Path: "/webcorp/web",
						SubGroups: []kcGroup{{Name: "role-keeper", Path: "/webcorp/web/role-keeper"}}},
				},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := &authenticator{kcAdmin: srv.Client(), kcAdminURL: srv.URL}

	// Act
	got, err := a.Suggest(context.Background(), "web")

	// Assert — the two groups NAMED like the query, and nothing they contain.
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	var paths []string
	for _, g := range got.Groups {
		paths = append(paths, g.Path)
	}
	if len(paths) != 2 ||
		!contains(paths, "/webcorp") || !contains(paths, "/webcorp/web") {
		t.Fatalf("groups = %q, want only the nodes named like the query", paths)
	}
}

// A path nobody has finished typing is an empty answer, not an error: the field
// this feeds accepts free text.
func TestSuggestAnswersEmptyForAPathThatResolvesToNothing(t *testing.T) {
	// Arrange
	stub := &realmStub{tree: migratedTree()}
	a := stub.start(t)

	// Act
	got, err := a.Suggest(context.Background(), "/acme/nosuch")

	// Assert
	if err != nil {
		t.Fatalf("a half-typed path must not be an error: %v", err)
	}
	if len(got.Groups) != 0 || got.Groups == nil {
		t.Errorf("groups = %+v, want an empty non-nil slice", got.Groups)
	}

	// And a bare "/" answers nothing rather than the whole tree.
	if got, err := a.Suggest(context.Background(), "/"); err != nil || len(got.Groups) != 0 {
		t.Errorf("Suggest(\"/\") = %+v, %v — want empty", got.Groups, err)
	}
}

// What a node IS comes from its own name, so the field is self-maintaining
// across the migration: unprefixed today, roles the day the tree moves.
func TestSuggestReportsWhatANodeIs(t *testing.T) {
	// Arrange
	stub := &realmStub{tree: migratedTree()}
	a := stub.start(t)

	// Act
	got, err := a.Suggest(context.Background(), "/acme/web")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}

	// Assert
	byPath := map[string]GroupSuggestion{}
	for _, g := range got.Groups {
		byPath[g.Path] = g
	}

	role := byPath["/acme/web/role-approver"]
	if role.Kind != KindRole {
		t.Errorf("an r: node reports kind %q, want %q", role.Kind, KindRole)
	}
	// The parent, so the UI never slices a path to draw the second chip.
	if role.Group != "/acme/web" || role.GroupName != "web" {
		t.Errorf("role parent = %q / %q, want /acme/web and web", role.Group, role.GroupName)
	}
	// Path and Name stay VERBATIM: they are identifiers, and a delegation
	// written against a stripped name would match nothing in Keycloak.
	if role.Name != "role-approver" {
		t.Errorf("name = %q, want the name Keycloak knows it by", role.Name)
	}

	// Everything unprefixed is a group, which is every node in the realm today.
	for _, path := range []string{"/acme/web", "/acme/web/developer"} {
		if got := byPath[path].Kind; got != KindGroup {
			t.Errorf("%s reports kind %q, want %q", path, got, KindGroup)
		}
		if byPath[path].Group != "" || byPath[path].GroupName != "" {
			t.Errorf("%s has a parent filled in, which is a role's field: %+v", path, byPath[path])
		}
	}
}

// A “-prefixed parent is stripped for DISPLAY only — GroupName is a label,
// where Group is the identifier and stays whole.
func TestRoleParentNameIsStrippedForDisplay(t *testing.T) {
	// Arrange
	stub := &realmStub{tree: []kcGroup{{
		Name: "acme", Path: "/acme",
		SubGroups: []kcGroup{{
			Name: "web", Path: "/acme/web",
			SubGroups: []kcGroup{{Name: "role-approver", Path: "/acme/web/role-approver"}},
		}},
	}}}
	a := stub.start(t)

	// Act
	got, err := a.Suggest(context.Background(), "/acme/web/role-approver")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}

	// Assert
	if len(got.Groups) != 1 {
		t.Fatalf("groups = %+v", got.Groups)
	}
	node := got.Groups[0]
	if node.Kind != KindRole || node.Group != "/acme/web" || node.GroupName != "web" {
		t.Errorf("node = %+v, want the parent path whole and its name stripped", node)
	}
}

// The name route is untouched: a query with no leading slash behaves exactly as
// it did, users included.
func TestANameQueryStillSearchesByName(t *testing.T) {
	// Arrange
	stub := &realmStub{tree: migratedTree()}
	a := stub.start(t)

	// Act
	got, err := a.Suggest(context.Background(), "developer")

	// Assert
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if !slicesContainsPrefix(stub.paths, "/users") {
		t.Errorf("a name query did not search accounts: %q", stub.paths)
	}
	if slicesContainsPrefix(stub.paths, "/group-by-path") {
		t.Errorf("a name query used the path lookup: %q", stub.paths)
	}
	// Both `developer` groups match by name; their ancestors do not.
	var paths []string
	for _, g := range got.Groups {
		paths = append(paths, g.Path)
	}
	if len(paths) != 2 ||
		!contains(paths, "/acme/web/developer") ||
		!contains(paths, "/acme/ops/developer") {
		t.Fatalf("groups = %q, want both nodes named developer", paths)
	}
}

func contains(hay []string, needle string) bool {
	for _, h := range hay {
		if h == needle {
			return true
		}
	}
	return false
}

func slicesContainsPrefix(hay []string, prefix string) bool {
	for _, h := range hay {
		if strings.HasPrefix(h, prefix) {
			return true
		}
	}
	return false
}

// The directory is built for a CONFIDENTIAL CLIENT, not for a TokenStore.
//
// This is the wiring that was wrong and that nothing tested: the admin client
// used to be built only when a TokenStore was configured, so warrant — a console
// with no machine caller and therefore no TokenStore — had no admin client at
// all. Every Suggest answered empty, which on screen is a picker that suggests
// nothing rather than a service that says it is unconfigured.
func TestAConfidentialClientGetsADirectoryWithoutATokenStore(t *testing.T) {
	// Arrange
	issuer := discoveryStub(t)

	// Act
	auth, err := Middleware(t.Context(), Config{
		IssuerURL:    issuer,
		ClientID:     "warrant",
		ClientSecret: "not-a-real-secret",
		// No TokenStore: warrant mints no machine tokens and never will.
	})
	if err != nil {
		t.Fatalf("Middleware: %v", err)
	}

	// Assert
	a, ok := auth.(*authenticator)
	if !ok {
		t.Fatalf("Middleware returned %T, want a real authenticator", auth)
	}
	if a.kcAdmin == nil {
		t.Error("no admin-API client — Suggest would answer empty for every query")
	}
	if a.kcAdminURL == "" {
		t.Error("no admin-API URL")
	}
	if _, ok := auth.(Directory); !ok {
		t.Error("the authenticator does not implement Directory")
	}
}

// A PUBLIC client has no secret to run a client-credentials grant with, so it
// gets no admin client — and must still boot, with the picker degraded rather
// than the service refusing to start.
func TestAPublicClientBootsWithoutADirectory(t *testing.T) {
	// Arrange
	issuer := discoveryStub(t)

	// Act
	auth, err := Middleware(t.Context(), Config{IssuerURL: issuer, ClientID: "public-spa"})
	if err != nil {
		t.Fatalf("Middleware: %v", err)
	}

	// Assert
	if a := auth.(*authenticator); a.kcAdmin != nil {
		t.Error("a public client built an admin client it cannot authenticate")
	}
}

// discoveryStub is the smallest OIDC discovery document go-oidc accepts. It
// exists so the WIRING above can be tested at all — every other test in this
// package builds an authenticator by hand and therefore could never have caught
// a mistake in what Middleware decides to build.
func discoveryStub(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// A REALM url: kcAdminBase derives the admin API root from it, and refuses
	// an issuer that is not one.
	issuer := srv.URL + "/realms/acme"
	mux.HandleFunc("/realms/acme/.well-known/openid-configuration",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 issuer,
				"authorization_endpoint": issuer + "/auth",
				"token_endpoint":         issuer + "/token",
				"jwks_uri":               issuer + "/jwks",
			})
		})
	return issuer
}
