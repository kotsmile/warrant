package realm

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"
)

// The parts are YAML; the generated realm is JSON.
//
// The split is by AUDIENCE. A part is what a person reads and reviews, and JSON
// cannot carry a comment — every "why" had to be exiled to README.md, away from
// the line it explained. YAML also matches everything else in this repository:
// lai.yaml, values.yaml, config.yml. The GENERATED file stays JSON because it
// is what keycloak-config-cli reads, and leaving it alone means
// kustomization.yaml, the ConfigMap and IMPORT_FILES_LOCATIONS do not change at
// all — the cluster keeps seeing exactly what it saw before.
//
// This file is the node model warrant reads and rewrites the parts through. It
// is yaml.v3's own *yaml.Node rather than a model of our own: it preserves key
// order, which every part depends on, and it preserves comments, which is the
// whole point of the move. What it does NOT preserve is blank lines, and that
// is worth knowing before editing a part — see the note on Format.

// parseYAML reads a part into its document node.
func parseYAML(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, fmt.Errorf("parse yaml: a part must be one document")
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("parse yaml: a part must be a mapping of top-level keys")
	}
	return &doc, nil
}

// Format renders a document back to YAML, two-space indented.
//
// It round-trips the three parts warrant owns byte for byte, which is what keeps
// an approval's diff down to the lines it changed — there is a test that says
// so. It does NOT round-trip blank lines, because yaml.v3 does not record them:
// a blank line between two entries of 10-roles.yaml survives until warrant next
// rewrites the file, and then it is gone. That is why the warrant-owned parts
// carry no hand formatting and no comments, and why 00-core.yaml — which warrant
// never writes — is where explanation belongs.
func Format(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode yaml: %w", err)
	}
	return buf.Bytes(), nil
}

// root is the document's mapping.
func root(doc *yaml.Node) *yaml.Node { return doc.Content[0] }

// ---------------------------------------------------------------- accessors
//
// A mapping node stores its pairs as a flat Content slice — key, value, key,
// value — so every read and write here is a stride of two. Wrapping that once
// is worth it: an off-by-one on that slice silently reads a key as a value.

// mapGet is one property of a mapping, nil when absent.
func mapGet(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// mapSet writes a property, APPENDING a new key rather than sorting it in. Key
// order inside an object is somebody's decision — `name` comes before
// `description` because that reads as a sentence — and re-sorting it would
// rewrite every object warrant touches for no gain.
func mapSet(n *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content[i+1] = value
			return
		}
	}
	n.Content = append(n.Content, newString(key), value)
}

// mapInsertSorted writes a NEW key at its collated position among the existing
// ones, moving nothing that is already there. It is mapSet's counterpart for
// the one mapping whose keys are data rather than a schema — the roles.
func mapInsertSorted(n *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if Collate(n.Content[i].Value, key) > 0 {
			pairs := append([]*yaml.Node{}, n.Content[:i]...)
			pairs = append(pairs, newString(key), value)
			n.Content = append(pairs, n.Content[i:]...)
			return
		}
	}
	n.Content = append(n.Content, newString(key), value)
}

// seqItems is a sequence's elements, or nil for anything else. Callers here are
// inside one package and mutate the result deliberately.
func seqItems(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

// seqSet replaces a sequence's elements.
func seqSet(n *yaml.Node, items []*yaml.Node) { n.Content = items }

// text is a scalar's value, and whether the node is a scalar at all.
func text(n *yaml.Node) (string, bool) {
	if n == nil || n.Kind != yaml.ScalarNode {
		return "", false
	}
	return n.Value, true
}

// ---------------------------------------------------------------- builders

// newString is a plain scalar. The style is left unset so the encoder quotes
// only what has to be quoted, which is what makes the files readable.
func newString(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

// newBool is a boolean scalar.
func newBool(b bool) *yaml.Node {
	v := "false"
	if b {
		v = "true"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: v}
}

// newMapping is an empty mapping.
func newMapping() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
}

// newSequence is an empty sequence.
func newSequence() *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
}
