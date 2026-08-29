package realm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Turning the YAML parts into the one JSON file keycloak-config-cli reads.
//
// The emitter walks the node tree rather than decoding into `any` and handing
// that to json.Marshal, for one reason: Go maps have no order, so that route
// would sort every object's keys alphabetically and turn a readable realm into
// a file where `access` sits above `realm` and the clients are shuffled. The
// walk keeps the order the parts were written in, which is the order a person
// chose.
//
// The output is byte-stable by construction — there is no map iteration in it
// anywhere — and it is exactly what the previous JSON-parts merge produced, so
// the move to YAML changed no byte of realm-acme.json.

// rolesJSON writes the roles part, which is the one place a part's shape and
// the realm's differ.
//
// Keycloak wants `roles.realm` as a list of objects, each repeating the word
// `name` above the word `description` — two lines and eleven characters of
// scaffolding per role, for a file that is nothing but a name and a sentence.
// The part writes it as a mapping instead, `<role>: <description>`, and this is
// where the two meet: one key, one entry.
//
// A role name is unique by definition — it is a Keycloak identifier — so the
// mapping loses nothing the list could express, and it gains what a mapping
// gives: a duplicate is a YAML error rather than two entries Keycloak resolves
// by whichever it read last.
func rolesJSON(buf *bytes.Buffer, n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("roles must be a mapping of role name to description")
	}
	buf.WriteString(`{"realm":[`)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if i > 0 {
			buf.WriteByte(',')
		}
		name := n.Content[i].Value
		desc, ok := text(n.Content[i+1])
		if !ok {
			return fmt.Errorf("%s: a role's value is its description, a string", name)
		}
		buf.WriteString(`{"name":`)
		buf.Write(encodeString(name))
		if desc != "" {
			buf.WriteString(`,"description":`)
			buf.Write(encodeString(desc))
		}
		buf.WriteByte('}')
	}
	buf.WriteString(`]}`)
	return nil
}

// compactJSON writes a node as JSON with no whitespace, preserving order.
func compactJSON(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return fmt.Errorf("a document must hold one value")
		}
		return compactJSON(buf, n.Content[0])

	case yaml.AliasNode:
		// An anchor is a YAML convenience with no JSON equivalent; following it
		// is the only honest thing to do, and it makes `<<:` merges and shared
		// blocks usable in 00-core.yaml.
		return compactJSON(buf, n.Alias)

	case yaml.MappingNode:
		buf.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			if i > 0 {
				buf.WriteByte(',')
			}
			// A JSON object key is always a string, whatever YAML made of it —
			// `on: true` parses as a boolean key, and writing that bare would
			// produce invalid JSON.
			buf.Write(encodeString(n.Content[i].Value))
			buf.WriteByte(':')
			if err := compactJSON(buf, n.Content[i+1]); err != nil {
				return fmt.Errorf("%s: %w", n.Content[i].Value, err)
			}
		}
		buf.WriteByte('}')
		return nil

	case yaml.SequenceNode:
		buf.WriteByte('[')
		for i, item := range n.Content {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := compactJSON(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil

	case yaml.ScalarNode:
		return compactScalar(buf, n)

	default:
		return fmt.Errorf("unsupported yaml node kind %v", n.Kind)
	}
}

// compactScalar writes one scalar with the JSON type its YAML tag implies.
//
// The tag is what decides, not the text: a value written `"true"` in the YAML
// is a string and must stay one, and an unquoted `2592000` is a number. Going
// via the tag means the realm's types survive the round trip through YAML,
// which is the only thing about this conversion that could silently change what
// Keycloak is told.
func compactScalar(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Tag {
	case "!!null":
		buf.WriteString("null")
	case "!!bool":
		var b bool
		if err := n.Decode(&b); err != nil {
			return fmt.Errorf("bool %q: %w", n.Value, err)
		}
		buf.WriteString(map[bool]string{true: "true", false: "false"}[b])
	case "!!int", "!!float":
		// Written as it stands. Decoding to float64 and printing it back turns
		// 2592000 into 2.592e+06, and a large id into something that is not the
		// same number at all.
		buf.WriteString(strings.TrimPrefix(n.Value, "+"))
	default:
		buf.Write(encodeString(n.Value))
	}
	return nil
}

// encodeString writes a JSON string with HTML escaping OFF. The default encoder
// turns `<`, `>` and `&` into < and friends, which would rewrite any
// description containing one — a difference nothing in a realm file needs and
// every reviewer would have to squint at.
func encodeString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		// Unreachable: a Go string is always encodable.
		panic(fmt.Sprintf("realm: encode %q: %v", s, err))
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}
