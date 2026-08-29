package access

import (
	"slices"
	"strings"
)

// One spelling per role.
//
// There used to be a table here mapping every canonical role to the two older
// generations of its name — the flat `wiki:write` era and the 2026-08-13
// `wiki:scope.group:readwrite` one — because a rename lands in the realm and
// in the services that gate on it through different syncs, and a reader that
// knew only the new name would lock people out for whichever minute fell in
// between.
//
// That transition is over: the deprecated roles are deleted from the realm and
// the acceptance is deleted from every reader, together, in one change. What is
// left is the one rule that was never about spelling — CONTAINMENT, below,
// which is a fact about the group tree rather than about strings.
//
// The cost of the deletion is bounded and was accepted deliberately: a session
// minted before the sync carries the old names in its cookie for up to 8h, and
// its holder signs in again. The alternative was carrying three spellings of
// everything forever, which is the state that makes "why can this person do
// that" unanswerable.

// Gate flattens roles into the argument list for oidcx.RequireAnyRole.
//
// It survives the table's deletion because a gate still wants ONE place that
// turns "these roles open this service" into strings — and because it
// deduplicates, which a hand-written list does not.
func Gate(roles ...Role) []string {
	var out []string
	for _, r := range roles {
		if name := r.String(); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// Holds reports whether somebody carrying the role named `held` can do what
// `want` allows — the same role, or a wider one covering it.
//
// This is the authorisation question, and it is not string equality: an account
// with `org:group.ops:admin` may decide what happens in
// /acme/ops/devtools, and a check written with == would say no.
//
// `paths` is the group tree (realm.Model.GroupPaths). It has to be, because
// `group.ops` and `group.devtools` are two NAMES whose relationship is a fact
// about the tree and is invisible in either string. An empty tree answers on
// equality alone, which only ever narrows.
func Holds(held, want string, paths []string) bool {
	if held == want {
		return true
	}
	h, err := ParseRole(held)
	if err != nil {
		return false
	}
	w, err := ParseRole(want)
	if err != nil {
		return false
	}
	return h.Covers(w, paths)
}

// Describes reports whether a role name is one this package understands. A
// realm role that is not — one somebody added by hand, or one left behind by a
// rename — shows in no holder list and satisfies no gate, so a console has to
// be able to say so rather than drawing it as though it worked.
func Describes(name string) bool {
	_, err := ParseRole(name)
	return err == nil
}

// SelectorNames splits a dotted selector qualifier into its segments. It is
// here rather than on Selector because a caller sometimes has the string and
// not the parsed role.
func SelectorNames(qualifier string) []string {
	if qualifier == "" {
		return nil
	}
	return strings.Split(qualifier, ".")
}
