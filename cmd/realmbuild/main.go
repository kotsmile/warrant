// realmbuild assembles the realm JSON (realm.json) keycloak-config-cli reads
// from the parts beside it. --check re-runs the merge and fails when the
// committed file is stale, which is what CI asserts.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kotsmile/warrant/internal/realm"
)

func main() {
	check := flag.Bool("check", false, "fail when the generated realm file is stale")
	dir := flag.String("dir", "realm", "realm directory")
	flag.Parse()

	if err := run(*dir, *check); err != nil {
		fmt.Fprintln(os.Stderr, "realmbuild:", err)
		os.Exit(1)
	}
}

func run(dir string, check bool) error {
	merged, err := realm.Build(dir)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, realm.Generated)

	if check {
		committed, err := os.ReadFile(out)
		if err != nil {
			return err
		}
		if !bytes.Equal(committed, merged) {
			return fmt.Errorf("%s is stale — re-run: go run ./devtools/warrant/cmd/realmbuild", out)
		}
		return nil
	}
	return os.WriteFile(out, merged, 0o644)
}
