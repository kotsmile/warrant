package realm

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// realmDir is the committed realm, relative to this package.
func realmDir() string {
	return filepath.Join("..", "..", "example", "realm")
}

// The load-bearing test of this package.
//
// Every part warrant OWNS has to survive parse + re-serialise byte for byte. A
// bot rewrites those three files on every approval, and the moment a rewrite
// reformats something it did not change, a warrant commit stops being a legible
// diff: the two lines that matter disappear into a reflow of the whole file,
// and the review that is supposed to catch a bad grant cannot be performed.
//
// If this fails, the serialiser is what is wrong. The committed files are the
// specification — they are what realm.Format produces, and they were generated
// by it.
func TestCommittedPartsRoundTripByteForByte(t *testing.T) {
	// Arrange
	paths, err := Parts(realmDir())
	if err != nil {
		t.Fatalf("Parts: %v", err)
	}
	if len(paths) < 4 {
		t.Fatalf("expected the four parts, got %d", len(paths))
	}

	for _, path := range paths {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			// Arrange
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read: %v", err)
			}

			// Act
			doc, err := parseYAML(want)
			if err != nil {
				t.Fatalf("parseYAML: %v", err)
			}
			got, err := Format(doc)
			if err != nil {
				t.Fatalf("Format: %v", err)
			}

			// Assert
			if string(got) == string(want) {
				return
			}
			// 00-core.yaml is the one part warrant never writes, and the one
			// that carries comments and blank lines. yaml.v3 keeps comments
			// through a round trip but NOT blank lines, so a hand-formatted
			// core is allowed to differ here — Model.Files merges it from its
			// original bytes and never re-serialises it. Every other part must
			// match exactly.
			if name == PartCore {
				t.Logf("%s does not round-trip byte for byte, which is expected and safe: "+
					"warrant merges it from source and never rewrites it", name)
				return
			}
			t.Errorf("re-serialising %s changed it:\n%s", name, firstDiff(want, got))
		})
	}
}

// The generated realm is what the cluster reads, so it has to be exactly what
// the committed parts produce — and it has to stay that way after a part has
// been through the document model, which is the path every approval takes.
func TestGeneratedRealmMatchesTheRoundTrippedParts(t *testing.T) {
	// Arrange
	dir := realmDir()
	committed, err := os.ReadFile(filepath.Join(dir, Generated))
	if err != nil {
		t.Fatalf("read generated: %v", err)
	}
	paths, err := Parts(dir)
	if err != nil {
		t.Fatalf("Parts: %v", err)
	}

	// Act — round-trip each warrant-owned part through the document model, then
	// merge THOSE bytes, which is exactly what an approval does.
	parts := make([]Part, 0, len(paths))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		name := filepath.Base(p)
		if name != PartCore {
			doc, err := parseYAML(raw)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			if raw, err = Format(doc); err != nil {
				t.Fatalf("format %s: %v", name, err)
			}
		}
		parts = append(parts, Part{Name: name, Data: raw})
	}
	merged, err := MergeParts(parts)
	if err != nil {
		t.Fatalf("MergeParts: %v", err)
	}

	// Assert
	if string(merged) != string(committed) {
		t.Errorf("the merged realm no longer matches the committed one — "+
			"run: go run ./devtools/warrant/cmd/realmbuild\n%s", firstDiff(committed, merged))
	}
}

// The merge is what keeps two owners from writing the same key. Silent
// last-one-wins would mean a person's edit to 00-core.yaml disappearing the
// next time a bot rewrote a part.
func TestAKeyDeclaredTwiceIsRefused(t *testing.T) {
	// Arrange
	parts := []Part{
		{Name: "00-core.yaml", Data: []byte("realm: acme\nroles: {}\n")},
		{Name: "10-roles.yaml", Data: []byte("roles: {}\n")},
	}

	// Act
	_, err := MergeParts(parts)

	// Assert
	if err == nil {
		t.Fatal("a key declared by two parts was accepted")
	}
	for _, want := range []string{"roles", "00-core.yaml", "10-roles.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %s: %v", want, err)
		}
	}
}

// The emitter turns YAML into JSON, and the thing that could silently change
// what Keycloak is told is a TYPE: a quoted "true" is a string, an unquoted
// 2592000 is a number, and a large integer that went via float64 is not the
// same number at all.
func TestEmittedTypesFollowTheYAMLTags(t *testing.T) {
	// Arrange
	part := Part{Name: "00-core.yaml", Data: []byte(`
realm: acme
enabled: true
quoted: "true"
eventsExpiration: 2592000
big: 9007199254740993
nothing: null
attributes:
  userProfileEnabled: "true"
empty: {}
none: []
`)}

	// Act
	got, err := MergeParts([]Part{part})
	if err != nil {
		t.Fatalf("MergeParts: %v", err)
	}

	// Assert
	for _, want := range []string{
		`"enabled": true`,
		`"quoted": "true"`,
		`"eventsExpiration": 2592000`,
		// Not 9007199254740992, which is what a float64 round trip gives.
		`"big": 9007199254740993`,
		`"nothing": null`,
		`"userProfileEnabled": "true"`,
		`"empty": {}`,
		`"none": []`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the emitted realm is missing %s:\n%s", want, got)
		}
	}
}

// Key order survives. Decoding YAML into `any` and handing that to json.Marshal
// would sort every object alphabetically and shuffle the whole realm — which is
// legal JSON and an unreadable diff forever after.
func TestEmittedKeyOrderFollowsTheSource(t *testing.T) {
	// Arrange
	part := Part{Name: "00-core.yaml", Data: []byte("zebra: 1\napple: 2\nmiddle: 3\n")}

	// Act
	got, err := MergeParts([]Part{part})
	if err != nil {
		t.Fatalf("MergeParts: %v", err)
	}

	// Assert
	z, a := strings.Index(string(got), "zebra"), strings.Index(string(got), "apple")
	if z > a {
		t.Errorf("the emitter sorted the keys:\n%s", got)
	}
}

// firstDiff reports where two documents part company, which for a file of this
// size is the only readable form of "these are not equal".
func firstDiff(want, got []byte) string {
	wl := strings.Split(string(want), "\n")
	gl := strings.Split(string(got), "\n")
	for i := 0; i < len(wl) && i < len(gl); i++ {
		if wl[i] != gl[i] {
			return "line " + strconv.Itoa(i+1) + "\n want: " + wl[i] + "\n  got: " + gl[i]
		}
	}
	return "one is longer: want " + strconv.Itoa(len(wl)) + " lines, got " + strconv.Itoa(len(gl))
}
