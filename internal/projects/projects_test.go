package projects

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The committed manifest is the list warrant offers, so it has to parse — and
// the names have to be the ones the roles use, or every `argocd:project.<p>`
// grant is refused for a project that plainly exists.
func TestCommittedManifest(t *testing.T) {
	// Arrange
	root := filepath.Join("..", "..", "example")

	// Act
	got, err := Load(root, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Assert
	names := Names(got)
	for _, want := range []string{"devtools", "web", "mobile"} {
		if !Has(got, want) {
			t.Errorf("%s is missing from %q", want, names)
		}
	}
	if !slices.IsSorted(names) {
		t.Errorf("the list is not sorted: %q", names)
	}
	for _, p := range got {
		if p.Description == "" || p.Namespace == "" {
			t.Errorf("%s has nothing to show in a picker: %+v", p.Name, p)
		}
	}
}

// A multi-document stream with things that are not AppProjects: the manifest is
// somebody else's to extend, so anything else is skipped rather than refused.
func TestLoadSkipsWhatIsNotAnAppProject(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	manifest := `# a comment
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: web
spec:
  description: Web product apps
  destinations:
    - server: https://kubernetes.default.svc
      namespace: web
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: something-else
---
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: alpha
spec:
  description: Alpha
  destinations:
    - server: https://kubernetes.default.svc
      namespace: alpha
`
	write(t, dir, manifest)

	// Act
	got, err := Load(dir, "projects.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Assert — sorted, and the ConfigMap ignored.
	if len(got) != 2 || got[0].Name != "alpha" || got[1].Name != "web" {
		t.Fatalf("projects = %+v", got)
	}
	if got[1].Namespace != "web" || got[1].Description != "Web product apps" {
		t.Errorf("the picker has nothing useful to show: %+v", got[1])
	}
}

// A manifest warrant cannot read is an ERROR, not an empty list: offering an
// empty picker would look exactly like a cluster with no projects, and every
// grant would be refused for a reason nobody could see.
func TestLoadRefusesAManifestItCannotRead(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	write(t, dir, "apiVersion: v1\n\tkind: bad indentation\n")

	// Act
	_, err := Load(dir, "projects.yaml")

	// Assert
	if err == nil {
		t.Fatal("a malformed manifest was read as an empty list")
	}

	// A missing file is an error for the same reason.
	if _, err := Load(dir, "nosuch.yaml"); err == nil {
		t.Error("a missing manifest was read as an empty list")
	}
}

func write(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "projects.yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
