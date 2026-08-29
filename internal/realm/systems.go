package realm

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kotsmile/warrant/internal/access"
)

// SystemsFile declares the app systems, one `<name>: <Title>` per line under a
// `systems:` mapping. It sits BESIDE the parts rather than among them because
// everything in parts/ merges into the generated realm, and "system" is
// warrant's word, not Keycloak's.
//
// People own it and warrant never writes it: adding a system is a one-line
// merge request, which is the whole point — the set used to be compiled into
// this binary, and every new system cost a release of warrant and its UI.
const SystemsFile = "systems.yaml"

// SystemDef is one declared system: the name a role spells and the title a
// generated description opens with.
type SystemDef struct {
	Name  string `json:"system"`
	Title string `json:"title"`
}

// loadSystems reads the declaration. The file is REQUIRED: a realm directory
// without one is a checkout warrant cannot answer "which systems exist" from,
// and an empty default would refuse every grant while looking healthy.
func loadSystems(dir string) ([]SystemDef, error) {
	raw, err := os.ReadFile(filepath.Join(dir, SystemsFile))
	if err != nil {
		return nil, fmt.Errorf("read %s (the app systems warrant manages — "+
			"`systems:` mapping, one `<name>: <Title>` per system): %w", SystemsFile, err)
	}
	doc, err := docOf(raw)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", SystemsFile, err)
	}
	pairs := mapGet(root(doc), "systems")
	if pairs == nil {
		return nil, fmt.Errorf("%s has no systems mapping", SystemsFile)
	}

	out := make([]SystemDef, 0, len(pairs.Content)/2)
	for i := 0; i+1 < len(pairs.Content); i += 2 {
		name := pairs.Content[i].Value
		title, _ := text(pairs.Content[i+1])
		if access.BuiltinSystem(access.System(name)) {
			return nil, fmt.Errorf("%s: %s is built into warrant — its semantics are code, "+
				"and a second declaration would be a second owner", SystemsFile, name)
		}
		if err := (access.Role{
			System: access.System(name), Selector: access.SystemWide, Access: access.AccessRead,
		}).Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", SystemsFile, err)
		}
		if title == "" {
			return nil, fmt.Errorf("%s: %s has no title", SystemsFile, name)
		}
		out = append(out, SystemDef{Name: name, Title: title})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s declares no systems", SystemsFile)
	}
	return out, nil
}

// Systems is the declared app systems, in file order — which is the order a UI
// lists them in, after the two built-in ones.
func (m *Model) Systems() []SystemDef { return m.systems }

// HasSystem reports whether a role naming this system may be granted: one of
// the two built-in systems, or one the realm declares.
func (m *Model) HasSystem(s access.System) bool {
	if access.BuiltinSystem(s) {
		return true
	}
	for _, def := range m.systems {
		if def.Name == string(s) {
			return true
		}
	}
	return false
}

// SystemTitle is the declared title, or "" for a system the file does not name
// — the caller's cue to fall back to its own spelling.
func (m *Model) SystemTitle(s access.System) string {
	for _, def := range m.systems {
		if def.Name == string(s) {
			return def.Title
		}
	}
	return ""
}
