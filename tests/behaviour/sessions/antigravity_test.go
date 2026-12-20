package sessions_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestAgySyncCopiesAndPropagatesDeletes(t *testing.T) {
	env := harness.NewEnv(t)
	rootA := filepath.Join(env.Root, "agy-desktop")
	rootB := filepath.Join(env.Root, "antigravity-acp")
	backups := filepath.Join(env.Root, "backups")
	cid := "conv-001"

	harness.CreateAgyRoot(t, rootA, cid, "Fix Auth", 4, "2026-12-19T10:00:00Z", "/repo")
	harness.CreateAgyRoot(t, rootB, "", "", 0, "", "")

	ctx := context.Background()

	actions, err := harness.SyncAgyRoots(
		ctx, []string{rootA, rootB}, backups, false, env.Paths.StateDir, nil,
	)
	if err != nil || len(actions) != 1 || actions[0].Kind != "copy" {
		t.Fatalf("initial agy sync: err=%v actions=%+v", err, actions)
	}

	if !harness.FileExists(filepath.Join(rootB, "conversations", cid+".meta")) {
		t.Fatalf("expected .meta file in antigravity-acp root")
	}

	harness.ExecSQL(
		t, filepath.Join(rootB, "conversation_summaries.db"),
		"DELETE FROM conversation_summaries WHERE conversation_id = ?", cid,
	)
	_ = os.Remove(filepath.Join(rootB, "conversations", cid+".db"))

	delActions, err := harness.SyncAgyRoots(
		ctx, []string{rootA, rootB}, backups, false, env.Paths.StateDir, nil,
	)
	if err != nil || len(delActions) != 1 || delActions[0].Kind != "delete" {
		t.Fatalf("delete propagation: err=%v actions=%+v", err, delActions)
	}

	if harness.FileExists(filepath.Join(rootA, "conversations", cid+".db")) {
		t.Fatalf("expected conversation deleted from rootA")
	}
}
