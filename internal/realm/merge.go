// Package realm assembles the Keycloak realm file from its parts.
//
// The realm is split by OWNERSHIP: parts/00-core.yaml is edited by hand (realm
// settings, clients, identity providers, flows), parts/10-roles.yaml,
// 20-groups.yaml and 30-users.yaml are written by warrant when a request is
// approved. keycloak-config-cli still reads ONE file, realm-acme.json,
// generated from the parts and committed beside them.
//
// The single file is not a convenience: config-cli updates a realm by PUTting
// the representation it was handed, patching only a couple of null fields from
// the live realm, and Keycloak resets some unset realm-level settings on that
// PUT (keycloak#25225). A parts file carrying only "roles" would therefore drop
// loginTheme, the user profile and the session timings — locking everybody out.
//
// The parts are YAML and the generated file is JSON, and the asymmetry is the
// point. A part is read and reviewed by people, and JSON cannot carry a
// comment: every explanation had to live in README.md, a scroll away from the
// line it was about. The generated file is read by a program, so it stays
// exactly what it was — which means kustomization.yaml, the ConfigMap and
// IMPORT_FILES_LOCATIONS did not change, and the cluster sees the same bytes it
// saw before.
package realm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// Generated is the file keycloak-config-cli reads.
const Generated = "realm.json"

// PartsDir holds the by-owner sources, merged in file-name order.
const PartsDir = "parts"

// PartExt is what a part file is. The numeric prefix carries the merge order,
// so the set is a sorted glob and nothing has to list them.
const PartExt = ".yaml"

// RolesKey is the one top-level key whose part shape is not the realm's: a
// mapping of role name to description, emitted as the list Keycloak expects.
// See rolesJSON.
const RolesKey = "roles"

// Part is one source file, in memory.
//
// It exists because warrant merges parts it has just REWRITTEN and not yet
// committed: an approval edits 10-roles.yaml and 20-groups.yaml in memory,
// regenerates the realm from those bytes, and hands all three to git as one
// commit. Reading the parts back off disk in between would merge the versions
// that are still there — the ones the approval was about to replace.
type Part struct {
	// Name is the file name, used in error messages and nowhere else. Merge
	// order is the caller's, not this field's.
	Name string
	Data []byte
}

// Parts lists the part files of a realm directory in merge order.
func Parts(dir string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, PartsDir, "*"+PartExt))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no parts in %s", filepath.Join(dir, PartsDir))
	}
	sort.Strings(paths)
	return paths, nil
}

// Build merges the parts of a realm directory into its generated file.
func Build(dir string) ([]byte, error) {
	paths, err := Parts(dir)
	if err != nil {
		return nil, err
	}
	return Merge(paths)
}

// Merge concatenates the parts' top-level keys, in part order and, within a
// part, in file order.
func Merge(paths []string) ([]byte, error) {
	parts := make([]Part, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		parts = append(parts, Part{Name: filepath.Base(path), Data: data})
	}
	return MergeParts(parts)
}

// MergeParts is Merge over parts already in memory. Every key belongs to
// exactly one part — a key declared twice is an error rather than a silent
// last-one-wins, since the two parts have different owners.
func MergeParts(parts []Part) ([]byte, error) {
	var compact bytes.Buffer
	compact.WriteByte('{')

	seen := map[string]string{}
	first := true

	for _, p := range parts {
		doc, err := parseYAML(p.Data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		mapping := root(doc)
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			key := mapping.Content[i].Value
			if other, ok := seen[key]; ok {
				return nil, fmt.Errorf("%s: key %q already declared in %s", p.Name, key, other)
			}
			seen[key] = p.Name

			if !first {
				compact.WriteByte(',')
			}
			first = false
			compact.Write(encodeString(key))
			compact.WriteByte(':')
			emit := compactJSON
			if key == RolesKey {
				emit = rolesJSON
			}
			if err := emit(&compact, mapping.Content[i+1]); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", p.Name, key, err)
			}
		}
	}
	compact.WriteByte('}')

	// One indent pass over the whole document, which is what produces the
	// layout the generated file has always had: two spaces per level, every
	// key and every element on its own line. Nothing hand-edits this file, so
	// it only has to be deterministic and readable — there is no line width to
	// respect and no author's formatting to preserve.
	var out bytes.Buffer
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, fmt.Errorf("indent merged realm: %w", err)
	}
	out.WriteByte('\n')

	if !json.Valid(out.Bytes()) {
		return nil, fmt.Errorf("merged realm is not valid JSON")
	}
	return out.Bytes(), nil
}

// docOf is parseYAML for callers that already know the bytes are good — used by
// the model, which parses each part exactly once.
func docOf(data []byte) (*yaml.Node, error) { return parseYAML(data) }
