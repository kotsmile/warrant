package provision

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kotsmile/warrant/internal/access"
)

// ArgoCD needs more than a realm role.
//
// Keycloak emits a user's effective realm roles in the `groups` claim, and
// ArgoCD maps a claim value to its own role through `policy.csv` — so a realm
// role nothing binds in that file is a role ArgoCD ignores completely. The
// binding is one `g,` line; what the bound role may DO is a block of `p,` lines,
// which for a project or an application scope has to be written too.
//
// A group scope needs one thing more: an AppProject. ArgoCD's RBAC object is
// `<project>/<app>`, so "the apps of the web team" is only a grantable thing
// once `web` is a project — the AppProject is what turns a namespace into
// something a policy line can name.
//
// Both files are edited as TEXT rather than through a YAML round trip. values.yaml
// is 200 lines of commented Helm values and projects.yaml is a multi-document
// manifest; re-serialising either would reformat the whole file and drop the
// comments that explain the policy — in the one commit whose purpose is being
// reviewed by a person.
const (
	// DefaultArgoCDValues is the chart values holding configs.rbac.policy.csv.
	DefaultArgoCDValues = "argocd/values.yaml"
	// DefaultArgoCDProjects is the AppProject manifest.
	DefaultArgoCDProjects = "argocd/projects.yaml"
	// policyKey is the values.yaml key whose literal block warrant edits.
	policyKey = "policy.csv"
	// warrantMark heads the lines warrant appended, so a reader of policy.csv can
	// tell what was granted through a request from what was written by hand.
	warrantMark = "# granted through warrant"
)

// ArgoCD is the argocd system's provisioner.
type ArgoCD struct {
	root     string
	values   string
	projects string
}

// NewArgoCD edits ArgoCD's RBAC inside a checkout.
func NewArgoCD(root, values, projects string) *ArgoCD {
	if values == "" {
		values = DefaultArgoCDValues
	}
	if projects == "" {
		projects = DefaultArgoCDProjects
	}
	return &ArgoCD{root: root, values: values, projects: projects}
}

// System reports argocd.
func (a *ArgoCD) System() access.System { return access.SystemArgoCD }

// ProjectsPath is the AppProject manifest this provisioner reads, relative to
// the checkout — what the service loads the project picker from.
func (a *ArgoCD) ProjectsPath() string { return a.projects }

// Ensure writes the policy lines the role needs, and the AppProject a group
// scope needs.
func (a *ArgoCD) Ensure(_ context.Context, g Grant) ([]FileChange, error) {
	var out []FileChange

	changed, err := a.editPolicy(func(lines []string) []string {
		return appendMissing(lines, policyLines(g.Role))
	})
	if err != nil {
		return nil, err
	}
	if changed != nil {
		out = append(out, *changed)
	}

	// No AppProject is written. warrant cannot CREATE a project — the list it
	// offers is read out of projects.yaml (see internal/projects), and a role
	// naming a project that is not there is refused when the request is filed,
	// with the known names in the message. Creating one is a decision about
	// where apps deploy and what namespace they own; it is not a side effect of
	// granting somebody read access.
	return out, nil
}

// Remove takes the BINDING away and leaves the role definition.
//
// A `p,` block may be reached by more than one `g,` line — the deprecated
// spellings are bound alongside the canonical one until the contract step — so
// deleting the block would silently strip access from whoever still carries the
// old name. The AppProject stays for the same reason and one more: apps deploy
// into it, and removing a project orphans every application in it.
func (a *ArgoCD) Remove(_ context.Context, g Grant) ([]FileChange, error) {
	drop := bindingLines(g.Role)
	changed, err := a.editPolicy(func(lines []string) []string {
		return removeLines(lines, drop)
	})
	if err != nil {
		return nil, err
	}
	if changed == nil {
		return nil, nil
	}
	return []FileChange{*changed}, nil
}

func (a *ArgoCD) editPolicy(edit func([]string) []string) (*FileChange, error) {
	path := filepath.Join(a.root, a.values)
	before, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.values, err)
	}
	after, err := editLiteralBlock(before, policyKey, edit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.values, err)
	}
	if string(after) == string(before) {
		return nil, nil
	}
	return &FileChange{Path: a.values, Content: after}, nil
}

// policyLines is everything policy.csv needs for one role: the `p,` block
// defining what the ArgoCD role may do, then the `g,` line binding the realm
// role to it.
//
// The `p,` lines are emitted even when the ArgoCD role already exists —
// appendMissing drops the duplicates — so a policy.csv that has drifted is
// repaired by the next grant instead of staying half-written.
func policyLines(r access.Role) []string {
	binding := bindingLines(r)
	// No binding means no ArgoCD role to reach — an `admin` grant, which
	// argoRole explains. Emitting the `p,` block anyway would leave policy.csv
	// carrying permissions nothing is bound to, which reads to whoever opens
	// the file as access somebody has.
	if len(binding) == 0 {
		return nil
	}
	switch r.Selector.Kind {
	case access.SelectorSystem:
		if r.Access == access.AccessRead {
			// role:readonly is ArgoCD's own built-in; there is nothing to define.
			return binding
		}
		return append(writeVerbs("argocd-write", "*/*"), binding...)

	case access.SelectorProject:
		// ArgoCD's RBAC object is `<project>/<app>`, so a project selector is
		// the one that maps straight onto it: no indirection through a group,
		// which is why the selector was renamed.
		p := r.Selector.Qualifier
		if r.Access == access.AccessRead {
			return append([]string{
				"p, role:" + p + "-read, applications, get, " + p + "/*, allow",
				"p, role:" + p + "-read, logs, get, " + p + "/*, allow",
				"p, role:" + p + "-read, projects, get, " + p + ", allow",
			}, binding...)
		}
		return append(writeVerbs(p+"-write", p+"/*"), binding...)

	case access.SelectorApp:
		app := r.Selector.Leaf()
		// `*/<app>` and not `<project>/<app>`: an application-scoped grant is
		// about ONE app, and which project it currently sits in is not part of
		// what was approved — moving an app between projects must not silently
		// revoke a grant somebody was given for the app itself.
		if r.Access == access.AccessRead {
			return append([]string{
				"p, role:app-" + app + "-read, applications, get, */" + app + ", allow",
				"p, role:app-" + app + "-read, logs, get, */" + app + ", allow",
			}, binding...)
		}
		return append(writeVerbs("app-"+app+"-write", "*/"+app), binding...)

	default:
		return nil
	}
}

// writeVerbs is the write half, everywhere it is used: sync, the resource
// actions, override, update, and the fine-grained update/delete of resources
// INSIDE an app. Never app create or delete, and never repo or cluster admin —
// those stay with the local admin account, which is the decision the committed
// policy.csv already documents.
func writeVerbs(role, object string) []string {
	verbs := []string{"sync", "action/*", "override", "update", "update/*", "delete/*"}
	out := make([]string, 0, len(verbs))
	for _, v := range verbs {
		out = append(out, "p, role:"+role+", applications, "+v+", "+object+", allow")
	}
	return out
}

// bindingLines is the `g,` line binding a realm role to an ArgoCD one.
//
// One line, because there is one spelling. It used to emit a line per
// deprecated spelling too — the realm and policy.csv are applied by separate
// syncs, so during a rename a binding that knew only the new name locked people
// out for whichever minute fell in between. The renames are done and the old
// names are deleted from both sides in the same change.
func bindingLines(r access.Role) []string {
	target := argoRole(r)
	if target == "" {
		return nil
	}
	return []string{"g, " + r.String() + ", " + target}
}

// argoRole is the ArgoCD role a realm role binds to, empty for one that binds
// to nothing.
//
// Only read and write have an answer. `argocd:system:admin` is approval and
// nothing else — it is what decides who holds an `argocd:` role, enforced by
// warrant alone, and it opens no endpoint of ArgoCD's — so it gets no binding
// and no permission block: writing one would turn the role that DECIDES grants
// into a grant. `manage` and `guest` are not argocd's accesses at all, and the
// same empty answer means a role somebody invents is a realm role and nothing
// more, rather than a half-written policy block nobody can read.
//
// The role names on the right are ARGOCD's own (role:readonly is its built-in),
// so they keep the spellings ArgoCD gives them whatever the realm side is
// called.
func argoRole(r access.Role) string {
	if r.Access != access.AccessRead && r.Access != access.AccessWrite {
		return ""
	}
	switch r.Selector.Kind {
	case access.SelectorSystem:
		if r.Access == access.AccessRead {
			return "role:readonly"
		}
		return "role:argocd-write"
	case access.SelectorProject:
		if r.Access == access.AccessRead {
			return "role:" + r.Selector.Qualifier + "-read"
		}
		return "role:" + r.Selector.Qualifier + "-write"
	case access.SelectorApp:
		if r.Access == access.AccessRead {
			return "role:app-" + r.Selector.Leaf() + "-read"
		}
		return "role:app-" + r.Selector.Leaf() + "-write"
	default:
		return ""
	}
}

// appendMissing adds the lines that are not already in the block, under a
// marker comment written once.
func appendMissing(lines, want []string) []string {
	have := map[string]bool{}
	for _, l := range lines {
		have[strings.TrimSpace(l)] = true
	}
	var add []string
	for _, w := range want {
		if !have[w] {
			add = append(add, w)
			have[w] = true
		}
	}
	if len(add) == 0 {
		return lines
	}

	out := append([]string{}, lines...)
	if !have[warrantMark] {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, warrantMark)
	}
	return append(out, add...)
}

func removeLines(lines, drop []string) []string {
	unwanted := map[string]bool{}
	for _, d := range drop {
		unwanted[d] = true
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if unwanted[strings.TrimSpace(l)] {
			continue
		}
		out = append(out, l)
	}
	return out
}

// editLiteralBlock rewrites the body of a `key: |` literal block, leaving every
// other byte of the file exactly as it was.
//
// The body is handed to edit with its indentation STRIPPED, so a caller writes
// plain policy lines and cannot get the nesting wrong; blank lines survive as
// blank lines rather than as lines of spaces, which is what the file already
// holds and what a diff would otherwise show.
func editLiteralBlock(content []byte, key string, edit func([]string) []string) ([]byte, error) {
	lines := strings.Split(string(content), "\n")

	start := -1
	keyIndent := 0
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == key+": |" || trimmed == key+": |-" {
			start = i + 1
			keyIndent = len(l) - len(strings.TrimLeft(l, " "))
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("no `%s: |` block", key)
	}

	// The block runs to the last line that is indented deeper than the key.
	// Trailing blank lines are NOT part of it: they separate it from whatever
	// comes next, and swallowing them would move that separator on every edit.
	end := start
	bodyIndent := -1
	for i := start; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		indent := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if indent <= keyIndent {
			break
		}
		if bodyIndent < 0 || indent < bodyIndent {
			bodyIndent = indent
		}
		end = i + 1
	}
	if bodyIndent < 0 {
		bodyIndent = keyIndent + 2
	}

	body := make([]string, 0, end-start)
	for _, l := range lines[start:end] {
		body = append(body, strings.TrimPrefix(l, strings.Repeat(" ", bodyIndent)))
	}

	edited := edit(body)
	pad := strings.Repeat(" ", bodyIndent)
	rebuilt := make([]string, 0, len(edited))
	for _, l := range edited {
		if strings.TrimSpace(l) == "" {
			rebuilt = append(rebuilt, "")
			continue
		}
		rebuilt = append(rebuilt, pad+l)
	}

	out := append([]string{}, lines[:start]...)
	out = append(out, rebuilt...)
	out = append(out, lines[end:]...)
	return []byte(strings.Join(out, "\n")), nil
}
