package sessions_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

const movedChatID = "55555555-5555-4555-8555-555555555555"

func TestCodexStandIn(t *testing.T) {
	harness.RunCodexServer(t)
}

func TestMovedChatGetsNewCopyInCodex(t *testing.T) {
	env := harness.NewEnv(t)
	writeMovableChat(t, env, "/work/alpha")

	expectShare(t, shareToCodex(t, env), "copy", "1 messages")
	expectShare(t, shareToCodex(t, env), "skip", "already up to date")
	moveClaudeChat(t, env, "/work/beta")
	expectShare(t, shareToCodex(t, env), "update", "moved to /work/beta")
	expectCodexCopy(t, env, "/work/beta", 1)
	expectShare(t, shareToCodex(t, env), "skip", "already up to date")

	copyID := codexChats(env)[0].NativeID
	harness.WriteCodexRollout(t, env.Paths.CodexSessions(), copyID, "/work/beta", [][3]string{
		{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
		{"user", "Continue in Codex", "2026-12-19T12:00:00Z"},
	})
	moveClaudeChat(t, env, "/work/gamma")

	const own = "the copy was continued, so it is a chat of its own"
	expectShare(t, shareToCodex(t, env), "skip", own)
	expectCodexCopy(t, env, "/work/beta", 2)
}

func TestMovedCopyStaysWhenCodexRefusesDelete(t *testing.T) {
	env := harness.NewEnv(t)
	writeMovableChat(t, env, "/work/alpha")
	shareToCodex(t, env)
	moveClaudeChat(t, env, "/work/beta")

	harness.RefuseInCodex(t, env.Paths, "thread/delete", true)

	if plan := shareToCodex(t, env); plan.Status != "failed" {
		t.Fatalf("Codex refused to delete old copy: got %+v, want failed", plan)
	}

	expectCodexCopy(t, env, "/work/alpha", 1)
	harness.RefuseInCodex(t, env.Paths, "thread/delete", false)
	expectShare(t, shareToCodex(t, env), "update", "moved to /work/beta")
	expectCodexCopy(t, env, "/work/beta", 1)
}

func TestMovedChatIsCopiedAfterFailedImport(t *testing.T) {
	env := harness.NewEnv(t)
	writeMovableChat(t, env, "/work/alpha")
	shareToCodex(t, env)
	moveClaudeChat(t, env, "/work/beta")

	harness.RefuseInCodex(t, env.Paths, "externalAgentConfig/import", true)

	if plan := shareToCodex(t, env); plan.Status != "failed" {
		t.Fatalf("Codex refused import: got %+v, want failed", plan)
	}

	harness.RefuseInCodex(t, env.Paths, "externalAgentConfig/import", false)
	expectShare(t, shareToCodex(t, env), "copy", "1 messages")
	expectCodexCopy(t, env, "/work/beta", 1)
}

func TestMovedChatMovesAntigravityCopy(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	turns := [][3]string{{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"}}

	harness.CreateAgyRoot(t, p.AntigravityData(), "", "", 0, "", "")
	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", "/work/alpha", turns)
	shareToAntigravity(t, env)
	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", "/work/beta", turns)

	expectShare(t, shareToAntigravity(t, env), "update", "moved to /work/beta")

	if chats := antigravityChats(env); len(chats) != 1 || chats[0].CWD != "/work/beta" {
		t.Fatalf("original moved from alpha to beta: got %+v, want one copy in /work/beta", chats)
	}

	expectShare(t, shareToAntigravity(t, env), "skip", "already up to date")
}

func TestMovedChatLeavesClaudeCopyInPlace(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	ctx := context.Background()
	turns := [][3]string{{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"}}

	for _, step := range [][2]string{{"/work/alpha", "copy"}, {"/work/beta", "skip"}} {
		harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", step[0], turns)

		all := harness.GatherSessions(ctx, p, env.Cfg, nil)
		chosen := harness.SelectSessions(p, all, []string{"codex"}, nil)
		plans := harness.PlanShare(p, all, chosen, []string{"claude"})

		done, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil)
		if err != nil || len(done) != 1 || done[0].Status != step[1] {
			t.Fatalf("original in %s: got %+v (%v), want %s", step[0], done, err, step[1])
		}
	}
}

func TestCodexImportsManyChatsInGroups(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths

	for i := range 7 {
		id := fmt.Sprintf("77777777-7777-4777-8777-77777777777%d", i)
		harness.WriteClaudeTranscript(
			t, p.ClaudeProjects(), "-work-alpha", id, "/work/alpha", fmt.Sprintf("Fruit %d", i),
			[][3]string{{"user", fmt.Sprintf("Remember %d", i), "2026-12-19T11:00:00Z"}},
		)
	}

	var said []string

	ctx := harness.WithProgress(
		context.Background(), func(text string) { said = append(said, text) },
	)
	find := harness.UseCodexServer(t, p, "TestCodexStandIn")
	all := harness.GatherSessions(ctx, p, env.Cfg, nil)
	plans := harness.PlanShare(p, all, all, []string{"codex"})

	if _, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, find); err != nil {
		t.Fatal(err)
	}

	if chats := codexChats(env); len(chats) != 7 {
		t.Fatalf("got %d chats in Codex, want 7", len(chats))
	}

	for _, want := range []string{"chats 1 to 5 of 7", "chats 6 to 7 of 7"} {
		if !slices.Contains(said, "Codex: importing "+want) {
			t.Fatalf("got %q, want %q in it", said, want)
		}
	}
}

func TestLostFolderCopyGoesToNearestParent(t *testing.T) {
	env := harness.NewEnv(t)
	parent := filepath.Join(env.Paths.Home, "Documents")

	if err := os.MkdirAll(parent, 0o750); err != nil {
		t.Fatal(err)
	}

	writeMovableChat(t, env, filepath.Join(parent, "lost", "deeper"))
	expectShare(t, shareToCodex(t, env), "copy", "1 messages")
	expectCodexCopy(t, env, parent, 1)
	expectShare(t, shareToCodex(t, env), "skip", "already up to date")
}

func TestArchiveAndNameFollowOriginalToCodex(t *testing.T) {
	env := harness.NewEnv(t)
	writeMovableChat(t, env, "/work/alpha")
	shareToCodex(t, env)

	steps := []struct {
		title    string
		archived bool
		detail   string
	}{
		{"Fruit", true, "archived"},
		{"Ripe fruit", true, "renamed"},
		{"Ripe fruit", false, "opened again"},
		{"Fresh fruit", true, "renamed, archived"},
	}

	for _, step := range steps {
		setClaudeChat(t, env, "/work/alpha", step.title, step.archived)
		expectShare(t, shareToCodex(t, env), "update", step.detail)
		expectShare(t, shareToCodex(t, env), "skip", "already up to date")

		chats := codexChats(env)
		if len(chats) != 1 || chats[0].Title != step.title || chats[0].Archived != step.archived {
			t.Fatalf("got %+v, want one copy like %+v", chats, step)
		}
	}
}

func TestArchivedCodexCopyStillGrows(t *testing.T) {
	env := harness.NewEnv(t)
	writeMovableChat(t, env, "/work/alpha")
	setClaudeChat(t, env, "/work/alpha", "Fruit", true)
	expectShare(t, shareToCodex(t, env), "copy", "1 messages, archived")
	growMovableChat(t, env)
	expectShare(t, shareToCodex(t, env), "update", "1 new messages")

	chats := codexChats(env)
	if len(chats) != 1 || len(chats[0].Messages) != 2 || !chats[0].Archived {
		t.Fatalf("got %+v, want one archived copy with 2 messages", chats)
	}
}

func TestCodexCopyKeepsOriginalDates(t *testing.T) {
	env := harness.NewEnv(t)
	writeMovableChat(t, env, "/work/alpha")
	shareToCodex(t, env)
	growMovableChat(t, env)
	shareToCodex(t, env)

	want := []string{"2026-12-19T11:00:00", "2026-12-20T12:00:00"}
	for i, msg := range codexChats(env)[0].Messages {
		if !strings.HasPrefix(msg.CreatedAt, want[i]) {
			t.Fatalf("message %d has date %s, want %s", i+1, msg.CreatedAt, want[i])
		}
	}
}

func TestArchivedChatIsNamedSoInAntigravity(t *testing.T) {
	for title, want := range map[string]string{
		"[Work] Fruit": "[Archived] Fruit",
		"Fruit":        "[Archived] Fruit",
		"[Fruit]":      "[Archived] Fruit",
	} {
		env := harness.NewEnv(t)
		harness.CreateAgyRoot(t, env.Paths.AntigravityData(), "", "", 0, "", "")
		writeMovableChat(t, env, "/work/alpha")

		for _, step := range []struct {
			archived bool
			shown    string
		}{{false, title}, {true, want}, {false, title}} {
			setClaudeChat(t, env, "/work/alpha", title, step.archived)
			shareClaudeTo(t, env, "antigravity", nil)

			if chats := antigravityChats(env); len(chats) != 1 || chats[0].Title != step.shown {
				t.Fatalf("archived %v: got %+v, want one chat %s", step.archived, chats, step.shown)
			}
		}
	}
}

func growMovableChat(t *testing.T, env *harness.Env) {
	t.Helper()
	harness.WriteClaudeTranscript(
		t, env.Paths.ClaudeProjects(), "-work-alpha", movedChatID, "/work/alpha", "Fruit",
		[][3]string{
			{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
			{"assistant", "Noted PINEAPPLE", "2026-12-20T12:00:00Z"},
		},
	)
}

func writeMovableChat(t *testing.T, env *harness.Env, folder string) {
	t.Helper()
	harness.WriteClaudeTranscript(
		t, env.Paths.ClaudeProjects(), "-work-alpha", movedChatID, folder, "Fruit", [][3]string{
			{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
		},
	)
	moveClaudeChat(t, env, folder)
}

func moveClaudeChat(t *testing.T, env *harness.Env, folder string) {
	t.Helper()
	setClaudeChat(t, env, folder, "Fruit", false)
}

func setClaudeChat(
	t *testing.T,
	env *harness.Env,
	folder string,
	title string,
	archived bool,
) {
	t.Helper()

	entry, _ := json.Marshal(map[string]any{
		"sessionId": "local_" + movedChatID, "cliSessionId": movedChatID,
		"cwd": folder, "lastActivityAt": 1000, "title": title, "isArchived": archived,
	})
	file := filepath.Join(
		env.Paths.ClaudeSessions(), "acct-a", "org", "local_"+movedChatID+".json",
	)
	harness.WriteFile(t, file, string(entry))
}

func shareToCodex(t *testing.T, env *harness.Env) harness.SharePlan {
	t.Helper()

	find := harness.UseCodexServer(t, env.Paths, "TestCodexStandIn")

	return shareClaudeTo(t, env, "codex", find)
}

func shareClaudeTo(
	t *testing.T,
	env *harness.Env,
	target string,
	find func(string) []string,
) harness.SharePlan {
	t.Helper()

	ctx := context.Background()
	all := harness.GatherSessions(ctx, env.Paths, env.Cfg, nil)
	chosen := harness.SelectSessions(env.Paths, all, []string{"claude"}, nil)
	plans := harness.PlanShare(env.Paths, all, chosen, []string{target})

	done, err := harness.ShareChats(ctx, env.Paths, env.Sys, env.Cfg, plans, find)
	if err != nil || len(done) != 1 {
		t.Fatalf("share to %s: err=%v plans=%+v", target, err, done)
	}

	return done[0]
}

func codexChats(env *harness.Env) []harness.NormalizedChat {
	return harness.GatherSessions(context.Background(), env.Paths, env.Cfg, []string{"codex"})
}

func expectShare(t *testing.T, plan harness.SharePlan, status string, detail string) {
	t.Helper()

	if plan.Status != status || plan.Detail != detail {
		t.Fatalf("got %s (%s), want %s (%s)", plan.Status, plan.Detail, status, detail)
	}
}

func expectCodexCopy(t *testing.T, env *harness.Env, folder string, messages int) {
	t.Helper()

	chats := codexChats(env)
	if len(chats) != 1 || chats[0].CWD != folder || len(chats[0].Messages) != messages {
		t.Fatalf("got %+v, want one copy in %s with %d messages", chats, folder, messages)
	}
}
