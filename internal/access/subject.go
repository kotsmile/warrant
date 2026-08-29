package access

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNotASubject is the base of every subject parse failure.
var ErrNotASubject = errors.New("not a subject")

// SubjectKind is what a grant is addressed to.
type SubjectKind string

// The subject kinds.
const (
	SubjectUser  SubjectKind = "user"
	SubjectGroup SubjectKind = "group"
)

// Subject is who a role is granted to: an account by handle, or a group by its
// full path.
//
// The two share one field in every request and every audit row, told apart by
// SHAPE — a group is always a full path (/acme/web/role-developer) and a
// Keycloak username cannot begin with a slash. That is wiki's rule
// (entity.IsGroupSubject) and warrant keeps it rather than adding a kind column,
// because the two must stay comparable across the services: a warrant request
// naming /acme/web and a wiki delegation naming /acme/web have to
// be the same string or neither tool can answer "who reaches this".
type Subject struct {
	Kind SubjectKind
	// Name is the handle for a user, the full path for a group.
	Name string
}

// String renders the subject as it is stored and displayed.
func (s Subject) String() string { return s.Name }

// IsGroup reports whether this grant is addressed to a group.
func (s Subject) IsGroup() bool { return s.Kind == SubjectGroup }

// User builds a user subject without parsing. For code that already knows.
func User(handle string) Subject { return Subject{Kind: SubjectUser, Name: handle} }

// Group builds a group subject without parsing.
func Group(path string) Subject { return Subject{Kind: SubjectGroup, Name: path} }

// ParseSubject reads a handle or a group path.
//
// It validates rather than accepting anything, because the failure mode of a
// mistyped subject is silent: a grant to `alice ` or to `/acme/Web`
// commits cleanly, syncs cleanly, and is invisible to the person it was written
// for — who has no way to tell it from a grant that was never made.
func ParseSubject(s string) (Subject, error) {
	if strings.HasPrefix(s, "/") {
		if err := ValidGroupPath(s); err != nil {
			return Subject{}, err
		}
		return Group(s), nil
	}
	if err := validUsername(s); err != nil {
		return Subject{}, err
	}
	return User(s), nil
}

// ValidGroupPath checks a full Keycloak group path.
//
// The rules are the realm's user profile plus one of ours: every segment is a
// group leaf name, and a leaf is what a role's `group.<name>` qualifier may
// carry, so the two use the same character set. A trailing slash is refused
// because "/acme/" and "/acme" would then be two spellings of one group,
// and every grant keyed by the string would depend on which one was typed.
func ValidGroupPath(path string) error {
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("group path %q must start with /: %w", path, ErrNotASubject)
	}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segments) == 0 {
		return fmt.Errorf("group path %q names no group: %w", path, ErrNotASubject)
	}
	for _, seg := range segments {
		if seg == "" {
			return fmt.Errorf("group path %q has an empty segment: %w", path, ErrNotASubject)
		}
		// A path SEGMENT carries the node's kind (`web`, `role-developer`)
		// where a selector qualifier does not — that is the whole split between
		// the two: the tree spells what a node is, and a role names it by the
		// bare name. So the prefix is stripped before the name is checked, and
		// a segment carrying neither prefix is still a name.
		if err := validQualifier(NodeName(seg)); err != nil {
			return fmt.Errorf("group path %q: %w", path, err)
		}
	}
	return nil
}

// The prefixes that mark a handle as a MACHINE's rather than a person's.
//
// They are a naming convention with teeth: a bot's credential is a password set
// by hand and a service account exists because a Keycloak client does, so
// neither is something the account lifecycle can create or retire — creating
// `bot-x` through warrant would produce an account nothing can sign in as, and
// disabling `service-account-wiki` would be undone by the next realm sync.
// Warrant therefore refuses both namespaces to user.create and user.delete, and
// says which namespace it refused.
const (
	// BotPrefix marks a bot identity (bot-warrant), declared per stack in
	// admin/ops and holding the credential its service deploys with.
	BotPrefix = "bot-"
	// ServiceAccountPrefix marks the account Keycloak creates for a
	// confidential client (service-account-wiki).
	ServiceAccountPrefix = "service-account-"
)

// IsMachineHandle reports whether a handle sits in one of the machines'
// namespaces. It is a check on the STRING; whether an account really is a
// client's service account is `serviceAccountClientId` in the realm, which
// realm.Model answers and this cannot.
func IsMachineHandle(s string) bool {
	return strings.HasPrefix(s, BotPrefix) || strings.HasPrefix(s, ServiceAccountPrefix)
}

// ValidUsername is validUsername for callers outside this package — the account
// lifecycle, which has to hold a nickname somebody typed to exactly the rules a
// handle already read off a token is held to. Exported rather than reimplemented
// there: two spellings of "what a username may look like" is one spelling too
// many, and the one that drifts is always the one nothing round-trips.
func ValidUsername(s string) error { return validUsername(s) }

// validUsername bounds a handle to what the realm's user profile accepts
// (length 3..255) narrowed to the characters our accounts actually use — the
// people (alice), the bots (bot-warrant) and the service accounts
// (service-account-warrant).
func validUsername(s string) error {
	if len(s) < 3 || len(s) > 255 {
		return fmt.Errorf("username %q: 3 to 255 characters: %w", s, ErrNotASubject)
	}
	for i, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '-' || c == '.' || c == '_') && i > 0 && i < len(s)-1:
		default:
			return fmt.Errorf("username %q: only a-z, 0-9 and inner - . _: %w", s, ErrNotASubject)
		}
	}
	return nil
}

// GroupLeaf is the last segment of a group path — the name a role qualifier
// carries. "" for a path that is not one.
func GroupLeaf(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return ""
}

// GroupParent is the path of the enclosing group, "" at the root.
func GroupParent(path string) string {
	i := strings.LastIndex(path, "/")
	if i <= 0 {
		return ""
	}
	return path[:i]
}

// GroupAncestors is path and every group enclosing it, nearest first — the
// same containment oidcx.ExpandGroups spells out for a session's memberships.
//
// It used to be the walk that found which TEAM a group belonged to, back when a
// role qualifier was a flat label and only groups with a tree-unique leaf name
// could be named by one. A selector carries the whole path now, so there is
// nothing to search for: the group a role is about IS the group the role names.
func GroupAncestors(path string) []string {
	var out []string
	for p := path; p != ""; p = GroupParent(p) {
		out = append(out, p)
	}
	return out
}
