package rules_test

import (
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestCommandGateDecisions(t *testing.T) {
	cfg := harness.DefaultCommandGate()
	heredoc := harness.Dedent(
		"cat << 'EOF' > notes.md",
		"git push --force",
		"EOF",
	)

	cases := []struct {
		name string
		cmd  string
		want string
	}{
		{name: "no_verify", cmd: "git commit --no-verify -m 'fix: ok'", want: "deny"},
		{
			name: "no_verify_after_long_message",
			cmd:  "git commit -m 'fix: ok\n\nTwo lines; one break.' --no-verify",
			want: "deny",
		},
		{name: "no_verify_set_first", cmd: "F=--no-verify; git commit $F", want: "deny"},
		{name: "no_verify_without_git", cmd: "python note.py '--no-verify'", want: "allow"},
		{name: "bad_subject", cmd: "git commit -m 'Updated stuff.'", want: "deny"},
		{
			name: "ai_footer",
			cmd:  "git commit -m 'feat: add\n\nCo-Authored-By: Claude'",
			want: "deny",
		},
		{name: "scoped_ok", cmd: "git commit -m 'feat(t3): add sync'", want: "allow"},
		{name: "push_asks", cmd: "git push origin main", want: "ask"},
		{name: "broad_add", cmd: "git add -A", want: "ask"},
		{name: "install_asks", cmd: "npm install left-pad", want: "ask"},
		{name: "heredoc_ok", cmd: heredoc, want: "allow"},
	}

	for _, tc := range cases {
		decision, _ := harness.DecideCommand(tc.cmd, cfg)
		if decision != tc.want {
			t.Errorf("%s: Decide(%q) = %q, want %q", tc.name, tc.cmd, decision, tc.want)
		}
	}
}
