// Package projects reads ArgoCD's AppProjects out of the checkout.
//
// A role like `argocd:project.web:write` names a project, so warrant has
// to know which projects exist — to offer them in the picker, and to refuse a
// grant against one that does not.
//
// It reads the manifest, not ArgoCD's API. Three reasons, in order of how much
// they matter:
//
//   - No credential. warrant holds one GitLab token and its own client secret,
//     and asking ArgoCD would mean a third — for a list that is nine lines of
//     YAML in a file warrant already has on disk.
//   - It is the same file an approval would EDIT if creating a project ever
//     becomes a request kind. Reading and writing the same artifact is what
//     keeps the two from disagreeing.
//   - It is the DECLARED state. ArgoCD's API answers what is applied, and
//     warrant's whole model is the checkout — a project someone added to the
//     manifest an hour ago is one a grant can be written against now.
//
// warrant cannot create a project. That is deliberate rather than unfinished:
// an AppProject decides which namespace apps deploy into and which cluster
// resources they may own, which is a different kind of decision from handing
// somebody read access to what is already there.
package projects

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultPath is where the AppProjects live in this repository.
const DefaultPath = "argocd/projects.yaml"

// OwnerAnnotation names the Keycloak group an AppProject belongs to.
//
// It is DECLARED on the project rather than inferred from its name, and that is
// the whole point: matching `project.web` against a group called `web` is
// the indirection the selector rename took out, and a project and a group
// sharing a name is a coincidence rather than a relationship. An annotation is
// something a person wrote down and a reviewer approved.
const OwnerAnnotation = "warrant/owner"

// Project is one AppProject, as the picker shows it.
type Project struct {
	Name string `json:"name"`
	// Description is the manifest's own sentence about what the project is for.
	Description string `json:"description,omitempty"`
	// Namespace is where its apps deploy, which is the thing a person is
	// actually choosing between when two projects have similar names.
	Namespace string `json:"namespace,omitempty"`
	// Owner is the group path from OwnerAnnotation, and what routes an approval
	// for a role over this project. Empty when the manifest declares none, which
	// is a state the approval map handles loudly rather than guessing around.
	Owner string `json:"owner,omitempty"`
}

// appProject is the narrow shape read out of the manifest. ArgoCD's types are
// not vendored to read three strings, and a field they add cannot change what
// this parses.
type appProject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name        string            `yaml:"name"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Description  string `yaml:"description"`
		Destinations []struct {
			Namespace string `yaml:"namespace"`
		} `yaml:"destinations"`
	} `yaml:"spec"`
}

// Load reads the AppProjects from a checkout, sorted by name.
//
// The file is a multi-document stream, so it is decoded document by document
// and anything that is not an AppProject is skipped rather than refused — the
// manifest is somebody else's to extend.
func Load(root, path string) ([]Project, error) {
	if path == "" {
		path = DefaultPath
	}
	raw, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	out := []Project{}
	for {
		var doc appProject
		err := dec.Decode(&doc)
		if err != nil {
			// io.EOF ends the stream; anything else is a manifest warrant
			// cannot read, and guessing at a partial list would offer a picker
			// that silently omits a project.
			if err.Error() == "EOF" {
				break
			}
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if doc.Kind != "AppProject" || doc.Metadata.Name == "" {
			continue
		}
		p := Project{
			Name:        doc.Metadata.Name,
			Description: doc.Spec.Description,
			Owner:       strings.TrimSpace(doc.Metadata.Annotations[OwnerAnnotation]),
		}
		if len(doc.Spec.Destinations) > 0 {
			p.Namespace = doc.Spec.Destinations[0].Namespace
		}
		out = append(out, p)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Names is just the names, for a membership check.
func Names(ps []Project) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

// Has reports whether a project of this name is declared.
func Has(ps []Project, name string) bool {
	_, ok := Find(ps, name)
	return ok
}

// Find is the declared project of this name.
func Find(ps []Project, name string) (Project, bool) {
	for _, p := range ps {
		if p.Name == name {
			return p, true
		}
	}
	return Project{}, false
}
