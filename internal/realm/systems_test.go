package realm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kotsmile/warrant/internal/access"
)

// The committed declaration is what every deployed warrant answers "which
// systems exist" from, so the committed file itself has to load — and warrant,
// whose own roles gate the console, has to be in it.
func TestCommittedSystemsLoad(t *testing.T) {
	// Arrange + Act
	m := loadCommitted(t)

	// Assert
	if len(m.Systems()) == 0 {
		t.Fatal("the committed systems.yaml declares nothing")
	}
	if !m.HasSystem("warrant") {
		t.Errorf("warrant is not declared: %v", m.Systems())
	}
	if m.SystemTitle("warrant") == "" {
		t.Error("warrant has no title")
	}
	// The built-in two are systems whether or not the file says so.
	for _, s := range []access.System{access.SystemOrg, access.SystemArgoCD} {
		if !m.HasSystem(s) {
			t.Errorf("built-in system %s is not a system", s)
		}
	}
	if m.HasSystem("vault") {
		t.Error("an undeclared system counts as declared")
	}
}

// A realm directory without the declaration is one warrant cannot answer from,
// and the failure has to say what the file is — an empty default would refuse
// every grant while looking healthy.
func TestLoadRequiresTheSystemsFile(t *testing.T) {
	// Arrange — the committed parts, without systems.yaml.
	root := t.TempDir()
	src := filepath.Join(repoRoot(t), committedRealmDir)
	dst := filepath.Join(root, committedRealmDir)
	if err := os.MkdirAll(filepath.Join(dst, PartsDir), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	parts, err := Parts(src)
	if err != nil {
		t.Fatalf("Parts: %v", err)
	}
	for _, p := range parts {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if err := os.WriteFile(filepath.Join(dst, PartsDir, filepath.Base(p)), data, 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	// Act
	_, err = Load(root, committedRealmDir)

	// Assert
	if err == nil {
		t.Fatal("a realm without systems.yaml loaded")
	}
	if !strings.Contains(err.Error(), SystemsFile) {
		t.Errorf("the error does not name the missing file: %v", err)
	}
}

// The built-in systems' semantics are code, so a declaration claiming one
// would be a second owner — refused at load, where the reviewer of the file
// finds out, rather than shadowed at runtime.
func TestSystemsFileRefusesABuiltinSystem(t *testing.T) {
	// Arrange
	root := t.TempDir()
	dir := filepath.Join(root, "realm")
	if err := os.MkdirAll(filepath.Join(dir, PartsDir), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, SystemsFile),
		[]byte("systems:\n  argocd: ArgoCD\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Act
	_, err := loadSystems(dir)

	// Assert
	if err == nil {
		t.Fatal("a declaration of argocd was accepted")
	}
	if !strings.Contains(err.Error(), "argocd") {
		t.Errorf("the error does not name the system: %v", err)
	}
}
