package harness

import (
	"context"
	"flag"
	"os"
	"testing"

	"github.com/zirachw/tether/internal/sqlite"
)

const t3CommandEnv = "TETHER_TEST_T3_COMMAND"

// The test binary itself stands in for the t3 command, so the test named here has to call
// RunT3Command. It starts in the folder of the caller, which is the data folder of T3 Code.
func UseT3Command(t *testing.T, p Paths, testName string) func(string) []string {
	t.Helper()
	t.Setenv(t3CommandEnv, "1")
	t.Chdir(p.T3Userdata)

	return func(string) []string { return []string{os.Args[0], "-test.run=^" + testName + "$"} }
}

func RunT3Command(t *testing.T) {
	t.Helper()

	if os.Getenv(t3CommandEnv) == "" {
		t.Skip("runs only as stand-in for t3 command")
	}

	args := flag.Args()
	if len(args) != 3 || args[0] != "project" || args[1] != "add" {
		t.Fatalf("t3 got %q, want project add with folder", args)
	}

	if _, err := os.Stat("refuse-project"); err == nil {
		t.Fatal("refused")
	}

	db, err := sqlite.OpenRW("statev2.sqlite")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(
		context.Background(),
		"INSERT INTO projection_projects (project_id, workspace_root, deleted_at)"+
			" VALUES (?, ?, NULL)",
		"project-"+args[2], args[2],
	); err != nil {
		t.Fatal(err)
	}
}

func QueryT3Projects(t *testing.T, dbPath string) []string {
	t.Helper()

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(
		context.Background(), "SELECT workspace_root FROM projection_projects",
	)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	var projects []string

	for rows.Next() {
		var root string
		if err := rows.Scan(&root); err != nil {
			t.Fatal(err)
		}

		projects = append(projects, root)
	}

	return projects
}
