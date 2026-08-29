package warranttransport

import (
	"slices"
	"testing"

	"github.com/kotsmile/warrant/internal/realm"
)

// What `heldBy` is for, and what it used to get wrong.
//
// The filter ran in the browser over the holder strings, so a USERNAME could
// only ever match a grant made to the account itself — and almost nobody has
// one, because the whole point of the group tree is that access arrives through
// it. The first case is that bug: the person holds the role, the holders list
// names only their group, and the answer has to be yes.
func TestHeldVia(t *testing.T) {
	const (
		devs = "/acme/web/role-developer"
		web  = "/acme/web"
		root = "/acme"
	)
	// What Grants resolved for one account — a role through their group, and
	// one granted to the account itself.
	grants := map[string]string{
		"wiki:group.web:write": devs,
		"ci:system:read":       realm.ViaDirect,
	}
	holders := realm.Holders{Groups: []string{web, root}, Users: []string{"someone-else"}}

	cases := []struct {
		name       string
		grants     map[string]string
		holders    realm.Holders
		role       string
		subject    string
		onlyDirect bool
		wantVia    string
		wantOK     bool
	}{
		{
			name:    "a user holds it through a group",
			grants:  grants,
			role:    "wiki:group.web:write",
			subject: "alice",
			wantVia: devs, wantOK: true,
		},
		{
			name:   "…and `direct` is what leaves that out",
			grants: grants,
			role:   "wiki:group.web:write", subject: "alice", onlyDirect: true,
		},
		{
			name:   "a role on the account itself survives `direct`",
			grants: grants,
			role:   "ci:system:read", subject: "alice", onlyDirect: true,
			wantVia: realm.ViaDirect, wantOK: true,
		},
		{
			name:   "a role the user does not hold at all",
			grants: grants,
			role:   "argocd:system:admin", subject: "alice",
		},
		// A group subject is answered from the holders instead: a grant on the
		// node, or on anything above it, because a role over a group covers
		// what is inside it.
		{
			name:    "a group inherits from its parent",
			holders: holders,
			role:    "wiki:group.web:write", subject: devs,
			wantVia: web, wantOK: true,
		},
		{
			name:    "the node named by the grant itself",
			holders: holders,
			role:    "wiki:group.web:write", subject: web,
			wantVia: web, wantOK: true,
		},
		{
			name:    "…and it still matches under `direct`",
			holders: holders,
			role:    "wiki:group.web:write", subject: web, onlyDirect: true,
			wantVia: web, wantOK: true,
		},
		{
			name:    "`direct` drops what the parent grants",
			holders: holders,
			role:    "wiki:group.web:write", subject: devs, onlyDirect: true,
		},
		// The separator is load-bearing: without it a grant on /acme
		// would be reported as reaching a group whose name merely starts with
		// the same letters.
		{
			name:    "a name that only starts the same is not inside it",
			holders: realm.Holders{Groups: []string{"/acme/web"}},
			role:    "wiki:group.web:write", subject: "/acme/webyard",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			via, ok := heldVia(tc.holders, tc.grants, tc.role, tc.subject, tc.onlyDirect)

			// Assert
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if via != tc.wantVia {
				t.Errorf("via = %q, want %q", via, tc.wantVia)
			}
		})
	}
}

// The vocabulary is what the SPA's picker offers, so its shape IS the picker's
// behaviour: the two built-in systems first with their compiled grammar, then
// the declared ones in file order, each with the plain-app shape. It is
// enumerated through Role.Validate, so this is also the one place a grammar
// change shows up as a diff in what clients are offered.
func TestVocabularyOf(t *testing.T) {
	// Arrange
	declared := []realm.SystemDef{
		{Name: "wiki", Title: "Locker"},
		{Name: "chat", Title: "Soap"},
	}

	// Act
	got := vocabularyOf(declared)

	// Assert
	if len(got) != 4 {
		t.Fatalf("got %d systems, want org, argocd and the two declared", len(got))
	}
	if got[0].System != "org" || got[1].System != "argocd" ||
		got[2].System != "wiki" || got[3].System != "chat" {
		t.Fatalf("order = %s %s %s %s, want the built-ins first then file order",
			got[0].System, got[1].System, got[2].System, got[3].System)
	}
	if got[3].Title != "Soap" {
		t.Errorf("chat's title = %q, want the declared one", got[3].Title)
	}

	scopes := func(v vocabSystem) map[string][]string {
		out := map[string][]string{}
		for _, s := range v.Scopes {
			out[s.Scope] = s.Accesses
		}
		return out
	}

	// org: approval and the account lifecycle, nothing to read or write.
	org := scopes(got[0])
	if len(org) != 2 {
		t.Errorf("org scopes = %v, want system and group only", org)
	}
	want := []string{"admin", "user.create", "user.delete"}
	if !slices.Equal(org["system"], want) {
		t.Errorf("org system accesses = %v, want %v", org["system"], want)
	}
	if !slices.Equal(org["group"], []string{"admin"}) {
		t.Errorf("org group accesses = %v, want admin alone", org["group"])
	}

	// argocd: projects and apps, no groups of its own.
	argocd := scopes(got[1])
	if _, ok := argocd["group"]; ok {
		t.Error("argocd offers a group scope")
	}
	for _, scope := range []string{"system", "project", "app", "user"} {
		if !slices.Equal(argocd[scope], levels()) {
			t.Errorf("argocd %s accesses = %v, want the five levels", scope, argocd[scope])
		}
	}

	// A declared system is the plain-app shape: system, group, user — five
	// levels each, and none of ArgoCD's objects.
	chat := scopes(got[3])
	if len(chat) != 3 {
		t.Errorf("chat scopes = %v, want system, group and user", chat)
	}
	for _, scope := range []string{"system", "group", "user"} {
		if !slices.Equal(chat[scope], levels()) {
			t.Errorf("chat %s accesses = %v, want the five levels", scope, chat[scope])
		}
	}
}

func levels() []string { return []string{"guest", "read", "write", "manage", "admin"} }
