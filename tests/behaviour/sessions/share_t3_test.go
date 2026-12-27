package sessions_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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

func TestLostFolderUsesRemainingParentInT3(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateT3DB(t, p.T3DB(), "", "")

	parent := filepath.Join(p.Home, "Documents", "Codex")
	if err := os.MkdirAll(parent, 0o750); err != nil {
		t.Fatal(err)
	}

	turns := [][3]string{{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"}}
	folders := map[string]string{
		"codex-1": filepath.Join(parent, "2026-09-07", "lost"),
		"codex-2": filepath.Join(p.Home, "Documents", "lost"),
	}

	for id, folder := range folders {
		harness.WriteCodexRollout(t, p.CodexSessions(), id, folder, turns)
	}

	want := map[string]string{"codex-1": "copy", "codex-2": "skip"}

	for _, preview := range []bool{true, false} {
		for _, plan := range shareToT3(t, env, preview) {
			if plan.Status != want[plan.Session.NativeID] {
				t.Fatalf("%s: got %s (%s)", plan.Session.CWD, plan.Status, plan.Detail)
			}
		}
	}

	if got := harness.QueryT3Projects(t, p.T3DB()); len(got) != 1 || got[0] != parent {
		t.Fatalf("got projects %v, want only %s", got, parent)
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

func TestDriveProjectTakesOnlyItsOwnChats(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateT3DB(t, p.T3DB(), "", "")

	root, _ := filepath.Abs(filepath.VolumeName(env.Root) + string(filepath.Separator))
	turns := [][3]string{{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"}}

	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", root, turns)
	harness.WriteCodexRollout(
		t, p.CodexSessions(), "codex-2", filepath.Join(env.Root, "lost"), turns,
	)
	writeChatInRealFolder(t, env, "codex-3", "alpha")

	want := map[string]string{"codex-1": "copy", "codex-2": "skip", "codex-3": "copy"}

	for _, plan := range shareToT3(t, env, false) {
		if plan.Status != want[plan.Session.NativeID] {
			t.Fatalf("%s: got %s (%s)", plan.Session.CWD, plan.Status, plan.Detail)
		}
	}

	if projects := harness.QueryT3Projects(t, p.T3DB()); len(projects) != 2 {
		t.Fatalf("got projects %v, want drive and folder alpha", projects)
	}
}

func TestArchiveAndNameFollowOriginalToT3(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateT3DB(t, p.T3DB(), "proj-alpha", "/work/alpha")
	writeMovableChat(t, env, "/work/alpha")

	for _, step := range []struct {
		title    string
		archived bool
		status   string
	}{{"Fruit", true, "copy"}, {"Fruit", false, "update"}, {"Ripe fruit", false, "update"}} {
		setClaudeChat(t, env, "/work/alpha", step.title, step.archived)

		chosen := harness.SelectSessions(
			p, harness.GatherSessions(context.Background(), p, env.Cfg, nil), nil, nil,
		)

		plans, err := harness.ShareToT3(
			context.Background(), p, env.Sys, env.Cfg, chosen, false, noCommand,
		)
		if err != nil || len(plans) != 1 || plans[0].Status != step.status {
			t.Fatalf("%+v: got %+v (%v)", step, plans, err)
		}

		for _, thread := range harness.QueryT3Threads(t, p.T3DB()) {
			archived := thread["archivedAt"] != nil && thread["archivedAt"] != ""
			if thread["title"] != step.title || archived != step.archived {
				t.Fatalf("got thread %+v, want %+v", thread, step)
			}
		}
	}
}

func TestArchivedCodexChatIsArchivedInClaude(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	ctx := context.Background()

	writeMovableChat(t, env, "/work/beta")

	const id = "66666666-6666-4666-8666-666666666666"

	folder := filepath.Join(p.ClaudeSessions(), "acct-a", "org")
	harness.WriteCodexRollout(t, p.CodexSessions(), id, "/work/alpha", [][3]string{
		{"user", "Remember MANGO", "2026-12-19T11:00:00Z"},
	})
	harness.ArchiveCodexChat(t, p, id, "/work/alpha", "Old fruit")

	for _, want := range []string{"copy", "skip"} {
		all := harness.GatherSessions(ctx, p, env.Cfg, nil)
		chosen := harness.SelectSessions(p, all, []string{"codex"}, nil)
		plans := harness.PlanShare(p, all, chosen, []string{"claude"})

		done, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil)
		if err != nil || len(done) != 1 || done[0].Status != want {
			t.Fatalf("got %+v (%v), want %s", done, err, want)
		}
	}

	files, _ := filepath.Glob(filepath.Join(folder, "local_*.json"))
	found := false

	for _, file := range files {
		raw, _ := os.ReadFile(file)

		var entry map[string]any

		_ = json.Unmarshal(raw, &entry)
		found = found || (entry["title"] == "Old fruit" && entry["isArchived"] == true)
	}

	if !found || len(files) != 2 {
		t.Fatalf("got %d chats in Claude, want 2 with Old fruit archived", len(files))
	}
}

func TestShareSaysWhatItIsDoing(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths

	var said []string

	ctx := harness.WithProgress(
		context.Background(), func(text string) { said = append(said, text) },
	)

	harness.CreateAgyRoot(t, p.AntigravityData(), "", "", 0, "", "")
	harness.CreateT3DB(t, p.T3DB(), "proj-alpha", "/work/alpha")
	writeMovableChat(t, env, "/work/alpha")

	all := harness.GatherSessions(ctx, p, env.Cfg, nil)
	chosen := harness.SelectSessions(p, all, nil, nil)
	plans := harness.PlanShare(p, all, chosen, []string{"antigravity"})

	if _, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := harness.ShareToT3(ctx, p, env.Sys, env.Cfg, chosen, false, noCommand); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"Reading the chats in Claude", "Antigravity: 1 of 1, Fruit", "T3 Code: 1 done, Fruit",
		"T3 Code: filling its list, 0 of 4 entries",
	} {
		if !slices.Contains(said, want) {
			t.Fatalf("got %q, want %q in it", said, want)
		}
	}
}

func TestT3KeepsTwoNewestBackups(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateT3DB(t, p.T3DB(), "proj-alpha", "/work/alpha")
	writeMovableChat(t, env, "/work/alpha")

	for _, day := range []string{"20260101", "20260102", "20260103"} {
		old := filepath.Join(p.T3Backups(), "statev2-"+day+"-120000", "statev2.sqlite")
		harness.WriteFile(t, old, day)
	}

	if _, err := harness.SyncT3Code(
		context.Background(), p, env.Sys, env.Cfg, false, nil,
	); err != nil {
		t.Fatal(err)
	}

	kept, _ := filepath.Glob(filepath.Join(p.T3Backups(), "statev2-*"))
	if len(kept) != 2 || filepath.Base(kept[0]) != "statev2-20260103-120000" {
		t.Fatalf("got backups %v, want new one and the one from 3 January", kept)
	}
}

func noCommand(string) []string { return nil }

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
