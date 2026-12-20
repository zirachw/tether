package workspace_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestUpdateHarnessesUsesInstalledBinary(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "claude")
	harness.WriteFile(t, binPath, "#!/bin/sh\n")

	var ran []string

	find := func(name string) string {
		if name == "claude" {
			return binPath
		}

		return ""
	}
	run := func(_ context.Context, cmd []string) int {
		ran = cmd

		return 0
	}

	results := harness.UpdateHarnesses(context.Background(), []string{"claude"}, false, find, run)
	if len(results) != 1 || results[0].Status != "updated" || len(ran) != 2 || ran[1] != "update" {
		t.Fatalf("unexpected update result: %+v, ran=%v", results, ran)
	}
}
