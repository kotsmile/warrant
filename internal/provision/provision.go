// Package provision turns an approved request into file changes.
//
// One interface per system, so adding a system is one implementation and not an
// edit to the approval path:
//
//	type Provisioner interface {
//	    System() access.System
//	    Ensure(ctx context.Context, g Grant) ([]FileChange, error)
//	    Remove(ctx context.Context, g Grant) ([]FileChange, error)
//	}
//
// Two properties hold for every implementation, and both are load-bearing.
//
// **Nothing here writes to git.** A provisioner returns the bytes it wants each
// file to hold and stops. Committing them is gitrepo's job, and it re-runs the
// whole computation on every push attempt (see gitrepo.Apply) — which only
// works because a provisioner is a pure function of the checkout it reads. One
// that wrote as it went would leave half a grant behind on a losing attempt.
//
// **A change is idempotent.** Ensure on a grant that is already true returns no
// changes rather than a duplicate line, so re-approving something, or retrying
// after a failed push, is a no-op instead of a second grant.
package provision

import (
	"context"
	"fmt"

	"github.com/kotsmile/warrant/internal/access"
	"github.com/kotsmile/warrant/internal/gitrepo"
)

// FileChange is one file as a provisioner wants it written. It is gitrepo's
// type rather than a copy: the two would otherwise have to be converted at the
// one boundary where a mistake means writing the right bytes to the wrong path.
type FileChange = gitrepo.FileChange

// Grant is what a provisioner is asked to make true — or to make false.
//
// The brief's interface takes a Role. It takes a Grant instead because a role
// on its own is not something that can be written down: `wiki:group.web:write`
// is a role DEFINITION, and the file that changes depends entirely on who holds
// it — parts/20-groups.yaml for a group, parts/30-users.yaml for an account. A
// provisioner handed only the role would have to be told the subject some other
// way, and "some other way" is where the two get out of step.
type Grant struct {
	Role    access.Role
	Subject access.Subject
}

// String is what an audit line and a commit message say.
func (g Grant) String() string { return g.Role.String() + " to " + g.Subject.String() }

// Provisioner makes one system's half of a grant true.
type Provisioner interface {
	// System is the role system this implementation serves.
	System() access.System
	// Ensure makes the grant true, returning the files it changed. No changes
	// means it already was.
	Ensure(ctx context.Context, g Grant) ([]FileChange, error)
	// Remove makes it false, the same way.
	Remove(ctx context.Context, g Grant) ([]FileChange, error)
}

// Set is the provisioners a deployment has, plus the one that always runs.
//
// Keycloak is not in the map and is not optional: every grant is a realm role
// before it is anything else, so the realm is edited for a wiki grant that
// needs nothing else done and for an argocd grant that needs a policy line too.
// A map entry could be forgotten; a field cannot.
type Set struct {
	keycloak *Keycloak
	bySystem map[access.System]Provisioner
}

// NewSet wires the always-run Keycloak provisioner to the per-system ones.
//
// A system with no entry needs nothing done beyond the realm role — which is
// the answer for every system the realm DECLARES (systems.yaml): declaring one
// there is saying "my services read the role out of the token". There used to
// be a NoOp per system here instead, and it is gone with the compiled system
// list it guarded: the pair is exactly what made adding a system cost a warrant
// release. A system that needs a second file written — argocd's policy.csv —
// is compiled in with a Provisioner, and that is what makes it built-in.
func NewSet(keycloak *Keycloak, ps ...Provisioner) (*Set, error) {
	s := &Set{keycloak: keycloak, bySystem: map[access.System]Provisioner{}}
	if keycloak == nil {
		return nil, fmt.Errorf("provision: the keycloak provisioner is not optional")
	}
	for _, p := range ps {
		if _, dup := s.bySystem[p.System()]; dup {
			return nil, fmt.Errorf("provision: two provisioners for %s", p.System())
		}
		s.bySystem[p.System()] = p
	}
	return s, nil
}

// Keycloak is the realm provisioner, for the two operations that are not
// grants: joining a group and creating one.
func (s *Set) Keycloak() *Keycloak { return s.keycloak }

// Ensure applies a grant across every system it touches: the realm always, then
// whatever else that system needs.
func (s *Set) Ensure(ctx context.Context, g Grant) ([]FileChange, error) {
	return s.apply(ctx, g, false)
}

// Remove is Ensure's inverse.
func (s *Set) Remove(ctx context.Context, g Grant) ([]FileChange, error) {
	return s.apply(ctx, g, true)
}

func (s *Set) apply(ctx context.Context, g Grant, remove bool) ([]FileChange, error) {
	if err := g.Role.Validate(); err != nil {
		// Belt and braces: every path here parses the role first, but a Grant
		// is a struct anybody can build, and the one thing that must not happen
		// is writing a malformed name into the realm — Keycloak would accept
		// it, and no service would ever match it.
		return nil, fmt.Errorf("provision: %w", err)
	}
	run := func(p interface {
		Ensure(context.Context, Grant) ([]FileChange, error)
		Remove(context.Context, Grant) ([]FileChange, error)
	},
	) ([]FileChange, error) {
		if remove {
			return p.Remove(ctx, g)
		}
		return p.Ensure(ctx, g)
	}

	realm, err := run(s.keycloak)
	if err != nil {
		return nil, fmt.Errorf("keycloak: %w", err)
	}
	// A system with no provisioner of its own is complete with the realm role —
	// that the system exists at all was the service's question, answered
	// against the realm's declaration before anything reached this far.
	sys, ok := s.bySystem[g.Role.System]
	if !ok {
		return realm, nil
	}
	extra, err := run(sys)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", g.Role.System, err)
	}
	return merge(realm, extra), nil
}

// merge concatenates two change sets, letting a later write of the same path
// replace an earlier one. Two provisioners writing one file is not a shape
// anything here has today; silently keeping both versions is how it would
// become one.
func merge(sets ...[]FileChange) []FileChange {
	var out []FileChange
	index := map[string]int{}
	for _, set := range sets {
		for _, fc := range set {
			if i, ok := index[fc.Path]; ok {
				out[i] = fc
				continue
			}
			index[fc.Path] = len(out)
			out = append(out, fc)
		}
	}
	return out
}

// ArgoCD is the argocd provisioner of this Set, when the deployment has one.
// The service asks for it to find the AppProject manifest; a Set without it is
// a deployment that manages the realm only, and offers no projects.
func (s *Set) ArgoCD() (*ArgoCD, bool) {
	p, ok := s.bySystem[access.SystemArgoCD].(*ArgoCD)
	return p, ok
}
