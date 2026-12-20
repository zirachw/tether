package workspace_test

import (
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestBundleExportAndImportVerifyChecksums(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.WriteFile(t, filepath.Join(p.TetherHome, "convention.md"), "# Conv\n")
	harness.WriteFile(t, filepath.Join(p.TetherHome, "machine.md"), "# Local\n")

	archive, err := harness.ExportBundle(p, filepath.Join(env.Root, "out"), true, false)
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}

	dest := harness.NewEnv(t)

	actions, err := harness.ImportBundle(archive, dest.Paths, false, false, false, false)
	if err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}

	if !harness.FileExists(filepath.Join(dest.Paths.TetherHome, "convention.md")) {
		t.Fatalf("convention.md not imported: %+v", actions)
	}

	if harness.FileExists(filepath.Join(dest.Paths.TetherHome, "machine.md")) {
		t.Fatalf("machine.md should stay skipped without --include-machine")
	}
}
