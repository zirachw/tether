package sessions_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestT3StandIn(t *testing.T) {
	harness.RunT3Command(t)
}

func TestShareAddsMissingT3Project(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	folder := writeChatInRealFolder(t, env, "codex-1", "alpha")
	writeChatInRealFolder(t, env, "codex-2", filepath.Join("alpha", "part"))
	harness.CreateT3DB(t, p.T3DB(), "", "")

	for _, plan := range shareToT3(t, env, true) {
		if plan.Status != "copy" {
			t.Fatalf("preview without project: got %s (%s), want copy", plan.Status, plan.Detail)
		}
	}

	if threads := harness.QueryT3Threads(t, p.T3DB()); len(threads) != 0 {
		t.Fatalf("preview wrote %d threads", len(threads))
	}

	for _, plan := range shareToT3(t, env, false) {
		if plan.Status != "copy" {
			t.Fatalf("share without project: got %s (%s), want copy", plan.Status, plan.Detail)
		}
	}

	if threads := harness.QueryT3Threads(t, p.T3DB()); len(threads) != 2 {
		t.Fatalf("got %d threads, want both chats of %s", len(threads), folder)
	}

	for _, plan := range shareToT3(t, env, false) {
		if plan.Status != "skip" {
			t.Fatalf("second share: got %s (%s), want skip", plan.Status, plan.Detail)
		}
	}
}

func TestShareReportsRefusedT3Project(t *testing.T) {
	env := harness.NewEnv(t)
	writeChatInRealFolder(t, env, "codex-1", "alpha")
	harness.CreateT3DB(t, env.Paths.T3DB(), "", "")
	harness.WriteFile(t, filepath.Join(env.Paths.T3Userdata, "refuse-project"), "")

	if plans := shareToT3(t, env, false); len(plans) != 1 || plans[0].Status != "failed" {
		t.Fatalf("T3 Code refused project: got %+v, want one failed", plans)
	}
}

func TestShareAddsNoProjectForDriveOrLostFolder(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateT3DB(t, p.T3DB(), "", "")

	root, _ := filepath.Abs(filepath.VolumeName(env.Root) + string(filepath.Separator))
	turns := [][3]string{{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"}}

	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", root, turns)
	harness.WriteCodexRollout(
		t, p.CodexSessions(), "codex-2", filepath.Join(env.Root, "lost"), turns,
	)

	for _, plan := range shareToT3(t, env, false) {
		if plan.Status != "skip" {
			t.Fatalf("%s: got %s (%s), want skip", plan.Session.CWD, plan.Status, plan.Detail)
		}
	}
}

func writeChatInRealFolder(t *testing.T, env *harness.Env, id string, name string) string {
	t.Helper()

	folder := filepath.Join(env.Root, name)
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}

	harness.WriteCodexRollout(t, env.Paths.CodexSessions(), id, folder, [][3]string{
		{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
	})

	return folder
}

func shareToT3(t *testing.T, env *harness.Env, preview bool) []harness.SharePlan {
	t.Helper()

	ctx := context.Background()
	find := harness.UseT3Command(t, env.Paths, "TestT3StandIn")
	chosen := harness.SelectSessions(
		env.Paths, harness.GatherSessions(ctx, env.Paths, env.Cfg, nil), []string{"codex"}, nil,
	)

	plans, err := harness.ShareToT3(ctx, env.Paths, env.Sys, env.Cfg, chosen, preview, find)
	if err != nil {
		t.Fatal(err)
	}

	return plans
}
