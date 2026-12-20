package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestRunBackupSavesOnceAndPrunesOldDirs(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	backups := filepath.Join(root, "backups")
	src := filepath.Join(home, ".claude", "CLAUDE.md")
	harness.WriteFile(t, src, "original\n")

	for _, stamp := range []string{"20261219-010000", "20261219-020000", "20261219-030000"} {
		if err := os.MkdirAll(filepath.Join(backups, "config-"+stamp), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	rb := harness.NewRunBackup(home, backups, "config", 2)
	rb.Stamp = "20261219-040000"

	if err := rb.Save(src); err != nil {
		t.Fatalf("Save first: %v", err)
	}

	harness.WriteFile(t, src, "modified\n")

	if err := rb.Save(src); err != nil {
		t.Fatalf("Save second: %v", err)
	}

	savedPath := filepath.Join(backups, "config-20261219-040000", ".claude", "CLAUDE.md")

	saved, err := os.ReadFile(savedPath)
	if err != nil || string(saved) != "original\n" {
		t.Fatalf("expected original backup content, got %q (%v)", string(saved), err)
	}

	entries, err := os.ReadDir(backups)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 backups after pruning, got %d (%v)", len(entries), err)
	}
}

func TestSQLiteBackupCopiesAllRows(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.sqlite")
	dst := filepath.Join(dir, "dst.sqlite")

	harness.ExecSQL(t, src, "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)")
	harness.ExecSQL(t, src, "INSERT INTO items VALUES (1, 'alpha'), (2, 'beta')")

	if err := harness.BackupSQLiteTo(context.Background(), src, dst); err != nil {
		t.Fatalf("BackupSQLiteTo: %v", err)
	}

	if got := harness.QueryIntSQL(t, dst, "SELECT COUNT(*) FROM items"); got != 2 {
		t.Fatalf("expected 2 rows in backup, got %d", got)
	}
}
