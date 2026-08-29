package service

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	warrant "github.com/kotsmile/warrant"
	"github.com/kotsmile/warrant/internal/access"
	"github.com/kotsmile/warrant/internal/request/entity"
)

// The approval map.
//
// It is a FILE, in git, and not a table. Who may approve is itself an access
// decision, and access decisions in this platform are reviewed commits — a
// warrant whose own rules lived in its database would be the one system exempt
// from the process it exists to run.
//
// What the file cannot express is the self-approval rule, and that is
// deliberate: Approvers answers "which roles may decide this", and the code
// owns "and holding one of them decides your own request too". A policy file
// that could widen that would be a policy file that could switch the check off.

// The placeholders a policy entry may carry. Two, and there is one spelling of
// each: a `{team}` was accepted here for as long as a role qualifier was a flat
// team label rather than a path, and it went with the vocabulary it belonged to
// — a second spelling of one placeholder is a rule that can be written two ways
// and tested one.
const (
	// tokenGroup is the GROUP SELECTOR the request is about — the dotted path
	// below the root, so `{group}` in `org:group.{group}:admin` becomes
	// `web.developer` for a request about /acme/web/role-developer, and the
	// empty string for one about the root.
	tokenGroup = "{group}"
	// tokenSystem is the SYSTEM of the role being requested — `wiki` for a
	// request about wiki:group.web:write. It is what lets one line say
	// "the admin of whichever system this role belongs to decides it", instead
	// of seven near-identical rules that would drift the day a system is added.
	tokenSystem = "{system}"
)

// Policy is the parsed map.
type Policy struct {
	// Role is keyed by the SELECTOR KIND of the requested role: system, app,
	// project, group, user. Keyed by the selector rather than by the system
	// because the question an approval asks is "whose things does this reach",
	// and that is what a selector says — argocd:group.web:write and
	// wiki:group.web:write are the same decision for the same people.
	Role map[string][]string `yaml:"role"`

	GroupJoin   []string `yaml:"group.join"`
	GroupLeave  []string `yaml:"group.leave"`
	GroupCreate []string `yaml:"group.create"`
	GroupDelete []string `yaml:"group.delete"`
	// UserCreate and UserDelete are the account lifecycle, and they are two
	// keys rather than one for the reason the two ACCESSES are separate: may
	// hire and may fire are different powers, and a single key would make
	// whoever can onboard able to lock a colleague out.
	UserCreate []string `yaml:"user.create"`
	UserDelete []string `yaml:"user.delete"`
}

// LoadPolicy reads the map from a file, or the committed default when the path
// is empty.
//
// The default is EMBEDDED from devtools/warrant/policy.yml — the same document
// the chart mounts — so a local run and a deployment cannot be following
// different rules, and a service whose ConfigMap failed to mount refuses to
// boot rather than falling back to something more permissive.
func LoadPolicy(path string) (Policy, error) {
	raw := warrant.DefaultPolicy
	if path != "" {
		var err error
		if raw, err = os.ReadFile(path); err != nil {
			return Policy{}, fmt.Errorf("read approval policy %s: %w", path, err)
		}
	}

	var p Policy
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return Policy{}, fmt.Errorf("parse approval policy: %w", err)
	}
	if err := p.Validate(); err != nil {
		return Policy{}, fmt.Errorf("approval policy %s: %w", orDefault(path), err)
	}
	return p, nil
}

func orDefault(path string) string {
	if path == "" {
		return "(built-in)"
	}
	return path
}

// Validate refuses a policy that cannot be enforced.
//
// Every entry has to parse as a role once its placeholder is filled in, and
// every kind has to have at least one approver. Both failures are silent
// otherwise: a rule whose approver role nobody can hold is a request nobody can
// ever approve, and it looks exactly like a queue people are slow to clear.
func (p Policy) Validate() error {
	scopes := []string{
		string(access.SelectorSystem), string(access.SelectorApp),
		string(access.SelectorProject), string(access.SelectorGroup),
		string(access.SelectorUser),
	}
	for _, scope := range scopes {
		entries, ok := p.Role[scope]
		if !ok || len(entries) == 0 {
			return fmt.Errorf("role scope %q has no approvers", scope)
		}
		if err := validEntries(entries, "role."+scope); err != nil {
			return err
		}
	}
	for scope := range p.Role {
		if !slices.Contains(scopes, scope) {
			return fmt.Errorf("role scope %q is not a scope", scope)
		}
	}
	for _, kind := range []struct {
		where   string
		entries []string
	}{
		{"group.join", p.GroupJoin},
		{"group.leave", p.GroupLeave},
		{"group.create", p.GroupCreate},
		{"group.delete", p.GroupDelete},
		{"user.create", p.UserCreate},
		{"user.delete", p.UserDelete},
	} {
		if len(kind.entries) == 0 {
			return fmt.Errorf("%s has no approvers", kind.where)
		}
		if err := validEntries(kind.entries, kind.where); err != nil {
			return err
		}
	}
	return nil
}

// validEntries checks each entry by substituting a stand-in for whichever
// placeholder it carries and parsing the result. The stand-in is a legal group
// name, so a template that is well formed passes and one that is not — a typo
// in the role, a placeholder in the wrong segment — fails here rather than at
// the request it would have blocked.
func validEntries(entries []string, where string) error {
	for _, e := range entries {
		filled := strings.NewReplacer(
			tokenGroup, "example",
			// Any well-formed name parses now that the system set lives in the
			// realm's declaration, but the stand-in stays a plain app system
			// rather than org: org refuses most accesses outright, so a
			// `{system}:system:read` entry would fail for the wrong reason.
			tokenSystem, "wiki",
		).Replace(e)
		if _, err := access.ParseRole(filled); err != nil {
			return fmt.Errorf("%s: %q: %w", where, e, err)
		}
	}
	return nil
}

// Resolution is what a request's approver roles depend on beyond the request
// itself: which groups it is about. The policy file therefore never has to name
// a group path or know the tree's shape.
type Resolution struct {
	// Groups are the SELECTOR qualifiers a `{group}` placeholder expands to. A
	// group-scoped role has exactly one — its own; a user-scoped role has one
	// per group the SUBJECT belongs to, and any of their admins may decide; a
	// join has the group being joined.
	//
	// It is a list of selector qualifiers rather than of paths because that is
	// what goes into a role name, and converting in one direction only means
	// there is one place where /acme becomes "".
	Groups []string
	// Note explains an EMPTY Groups when the emptiness is a fallback rather
	// than the rule — an ArgoCD project with no usable owner. It travels to the
	// request view, because a silently narrowed approver list is
	// indistinguishable from a deliberate one.
	Note string
}

// Approvers is every role that may decide this request, with the placeholders
// filled in. An empty answer means nobody but a system admin can — which the
// policy already spells out, so an empty answer is a policy that has drifted.
func (p Policy) Approvers(r entity.Request, res Resolution) ([]string, error) {
	var entries []string
	// system is what `{system}` fills in — the system of the role being asked
	// for. A request about the group tree belongs to no system, which is what
	// makes the empty string meaningful rather than missing.
	var system string
	switch r.Kind {
	case entity.KindRoleGrant, entity.KindRoleRevoke:
		role, err := r.Role()
		if err != nil {
			return nil, err
		}
		entries = p.Role[string(role.Selector.Kind)]
		system = string(role.System)
	case entity.KindGroupJoin:
		entries = p.GroupJoin
	case entity.KindGroupLeave:
		entries = p.GroupLeave
	case entity.KindGroupCreate:
		entries = p.GroupCreate
	case entity.KindGroupDelete:
		entries = p.GroupDelete
	case entity.KindUserCreate:
		entries = p.UserCreate
	case entity.KindUserDelete:
		entries = p.UserDelete
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", entity.ErrInvalid, r.Kind)
	}

	var out []string
	add := func(role string) {
		if !slices.Contains(out, role) {
			out = append(out, role)
		}
	}
	for _, e := range entries {
		// A placeholder with nothing to fill it is DROPPED rather than filled
		// with something wider. An entry that resolved to the ROOT group
		// selector when the request named no group would hand every request to
		// every group admin, which is the opposite of what a placeholder is
		// for; a `{system}` entry on a group.join names no system at all.
		if strings.Contains(e, tokenSystem) {
			if system == "" {
				continue
			}
			e = strings.ReplaceAll(e, tokenSystem, system)
		}
		if !strings.Contains(e, tokenGroup) {
			add(e)
			continue
		}
		for _, group := range res.Groups {
			add(fillGroup(e, group))
		}
	}
	return out, nil
}

// fillGroup substitutes a selector qualifier into a template, collapsing
// `group.` to `group` for the root — `org:group.:admin` is not a role, and the
// root group is spelled by the bare selector.
func fillGroup(entry, qualifier string) string {
	if qualifier == "" {
		return strings.NewReplacer(
			"group."+tokenGroup, "group",
			tokenGroup, "",
		).Replace(entry)
	}
	return strings.ReplaceAll(entry, tokenGroup, qualifier)
}
