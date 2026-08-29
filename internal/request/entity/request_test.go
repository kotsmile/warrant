package entity

import (
	"errors"
	"strings"
	"testing"
)

// Validate is exhaustive in BOTH directions, and the second direction is the
// one worth testing: a field the kind does not use is rejected as well as a
// missing one, because an ignored field is how a client ends up believing it
// asked for something else — a user.delete carrying a firstName looks, to
// whoever wrote it, like something warrant is going to check.
func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		ok   bool
	}{
		{"grant", Request{Kind: KindRoleGrant, Payload: Payload{
			Role: "wiki:group.web:read", Subject: "bob"}}, true},
		{"join", Request{Kind: KindGroupJoin, Payload: Payload{
			User: "bob", Group: "/acme/web"}}, true},
		{"group create", Request{Kind: KindGroupCreate, Payload: Payload{
			Path: "/acme/web/reviewer"}}, true},

		// ---- the account lifecycle
		{"onboarding", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: "New", LastName: "Comer"}}, true},
		{"offboarding", Request{Kind: KindUserDelete, Payload: Payload{
			User: "bob"}}, true},

		// A nickname is held to exactly the rules every other handle is: a name
		// warrant would refuse to grant a role to is a name it refuses to make.
		{"onboarding, no nickname", Request{Kind: KindUserCreate, Payload: Payload{
			FirstName: "New", LastName: "Comer"}}, false},
		{"onboarding, an upper-case nickname", Request{Kind: KindUserCreate, Payload: Payload{
			User: "Newcomer", FirstName: "New", LastName: "Comer"}}, false},
		{"onboarding, a group path", Request{Kind: KindUserCreate, Payload: Payload{
			User: "/acme/web", FirstName: "New", LastName: "Comer"}}, false},
		// The machines' namespaces: a bot's credential is set by hand and a
		// service account exists because a client does, so an account created
		// in either is an account nobody can sign in as.
		{"onboarding a bot", Request{Kind: KindUserCreate, Payload: Payload{
			User: "bot-newthing", FirstName: "Bot", LastName: "Newthing"}}, false},
		{"onboarding a service account", Request{Kind: KindUserCreate, Payload: Payload{
			User: "service-account-newthing", FirstName: "Service", LastName: "Account"}}, false},
		{"offboarding a bot", Request{Kind: KindUserDelete, Payload: Payload{
			User: "bot-warrant"}}, false},

		// The names are required, single-line and bounded: they are written
		// straight into a YAML part and shown as somebody's identity.
		{"onboarding, no first name", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", LastName: "Comer"}}, false},
		{"onboarding, no last name", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: "New"}}, false},
		{"onboarding, an untrimmed name", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: "New ", LastName: "Comer"}}, false},
		{"onboarding, a name with a newline", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: "New\nComer", LastName: "Comer"}}, false},
		{"onboarding, a name past the cap", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: strings.Repeat("a", nameLimit+1), LastName: "Comer"}}, false},

		// Each kind refuses the fields it has no use for, in both directions.
		{"onboarding with a role", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: "New", LastName: "Comer",
			Role: "wiki:user:read"}}, false},
		{"onboarding with a group", Request{Kind: KindUserCreate, Payload: Payload{
			User: "newcomer", FirstName: "New", LastName: "Comer",
			Group: "/acme/web"}}, false},
		{"offboarding with a first name", Request{Kind: KindUserDelete, Payload: Payload{
			User: "bob", FirstName: "Nikolay"}}, false},
		{"offboarding with a path", Request{Kind: KindUserDelete, Payload: Payload{
			User: "bob", Path: "/acme"}}, false},

		// …and the kinds that predate the account lifecycle refuse the two new
		// fields, so a client that sends them is told rather than ignored.
		{"grant with a first name", Request{Kind: KindRoleGrant, Payload: Payload{
			Role: "wiki:group.web:read", Subject: "bob", FirstName: "Nikolay"}}, false},
		{"join with a last name", Request{Kind: KindGroupJoin, Payload: Payload{
			User: "bob", Group: "/acme/web", LastName: "S"}}, false},
		{"group create with a first name", Request{Kind: KindGroupCreate, Payload: Payload{
			Path: "/acme/web/reviewer", FirstName: "New"}}, false},

		{"an unknown kind", Request{Kind: "user.rename", Payload: Payload{User: "bob"}}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			err := tc.req.Validate()

			// Assert
			if tc.ok {
				if err != nil {
					t.Fatalf("Validate = %v, want it accepted", err)
				}
				return
			}
			if err == nil {
				t.Fatal("an invalid payload was accepted")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("error does not wrap ErrInvalid: %v", err)
			}
		})
	}
}

// Describe is what the commit message and every audit row carry, so the words
// have to match what actually happens — "disable", never "delete", because a
// trail claiming an account was deleted is one nobody can reconcile with the
// realm, where the entry is still there with enabled: false.
func TestDescribeTheAccountLifecycle(t *testing.T) {
	// Arrange
	cases := map[string]Request{
		"create the account newcomer (New Comer)": {Kind: KindUserCreate,
			Payload: Payload{User: "newcomer", FirstName: "New", LastName: "Comer"}},
		"disable the account bob": {Kind: KindUserDelete,
			Payload: Payload{User: "bob"}},
	}

	for want, r := range cases {
		t.Run(string(r.Kind), func(t *testing.T) {
			// Act + Assert
			if got := r.Describe(); got != want {
				t.Errorf("Describe = %q, want %q", got, want)
			}
		})
	}
}

// Kinds is what a UI lists and what a client picks from, so a kind missing from
// it is one nothing offers — and one nothing would notice was unreachable.
func TestKindsHoldsEveryKind(t *testing.T) {
	// Arrange
	want := []Kind{
		KindRoleGrant, KindRoleRevoke,
		KindGroupJoin, KindGroupLeave,
		KindGroupCreate, KindGroupDelete,
		KindUserCreate, KindUserDelete,
	}

	// Act
	got := Kinds()

	// Assert
	if len(got) != len(want) {
		t.Fatalf("Kinds() = %v, want %v", got, want)
	}
	for i, k := range want {
		if got[i] != k {
			t.Errorf("Kinds()[%d] = %q, want %q", i, got[i], k)
		}
	}
}
