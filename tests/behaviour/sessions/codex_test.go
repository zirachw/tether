package sessions_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestLongCodexChatKeepsMessagesOfEveryPart(t *testing.T) {
	env := harness.NewEnv(t)
	writeLongCodexChat(t, env, "chat-1")

	want := []string{"Remember PINEAPPLE", "Noted PINEAPPLE", "Add MANGO", "Add PAPAYA"}
	if got := codexTexts(env); len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("three parts of one chat: got %v, want one chat with %v", got, want)
	}
}

func TestCodexChatWithLostPartIsReportedAndKept(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	ctx := context.Background()

	harness.CreateT3DB(t, p.T3DB(), "proj-alpha", "/work/alpha")
	files := writeLongCodexChat(t, env, "chat-1")
	harness.WriteCodexRollout(t, p.CodexSessions(), "chat-2", "/work/alpha", [][3]string{
		{"user", "Another chat", "2026-12-04T10:00:00Z"},
	})

	if _, err := harness.SyncT3Code(ctx, p, env.Sys, env.Cfg, false, nil); err != nil {
		t.Fatalf("first T3 sync: %v", err)
	}

	files = append(files, writeLongCodexChat(t, env, "chat-3")...)
	for _, lost := range []string{files[1], files[4]} {
		if err := os.Remove(lost); err != nil {
			t.Fatal(err)
		}
	}

	all := harness.GatherSessions(ctx, p, env.Cfg, nil)
	chosen := harness.SelectSessions(p, all, []string{"codex"}, nil)

	status := map[string]string{}
	for _, plan := range harness.PlanShare(p, all, chosen, []string{"claude"}) {
		status[plan.Session.NativeID] = plan.Status
	}

	if status["chat-1"] != "failed" || status["chat-2"] != "copy" {
		t.Fatalf("lost part of chat-1: got %v, want chat-1 failed and chat-2 copy", status)
	}

	actions, err := harness.SyncT3Code(ctx, p, env.Sys, env.Cfg, false, nil)
	if err != nil || len(actions) != 0 {
		t.Fatalf("lost parts of two chats: got T3 changes %+v (%v), want none", actions, err)
	}
}

func writeLongCodexChat(t *testing.T, env *harness.Env, chatID string) []string {
	t.Helper()

	return harness.WriteCodexParts(
		t, env.Paths.CodexSessions(), chatID, "/work/alpha", []harness.CodexPart{
			{ID: chatID, EndsAfter: 2, Messages: [][3]string{
				{"user", "Remember PINEAPPLE", "2026-12-01T10:00:00Z"},
				{"assistant", "Noted PINEAPPLE", "2026-12-01T10:00:05Z"},
				{"user", "Taken back", "2026-12-01T10:01:00Z"},
			}},
			{ID: chatID + "-b", EndsAfter: 1, Messages: [][3]string{
				{"user", "Add MANGO", "2026-12-02T10:00:00Z"},
			}},
			{ID: chatID + "-c", Messages: [][3]string{
				{"user", "Add PAPAYA", "2026-12-03T10:00:00Z"},
			}},
		},
	)
}

func codexTexts(env *harness.Env) [][]string {
	var chats [][]string

	for _, s := range harness.GatherSessions(context.Background(), env.Paths, env.Cfg, nil) {
		if s.Driver != "codex" {
			continue
		}

		var texts []string
		for _, m := range s.Messages {
			texts = append(texts, m.Text)
		}

		chats = append(chats, texts)
	}

	return chats
}
