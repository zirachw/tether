package rules_test

import (
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestAuditLessonsClassifiesCards(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "home [work]")

	harness.WriteFile(t, filepath.Join(folder, "go.md"), harness.Dedent(
		"## G01 Second",
		"",
		"**Caught by** `browser-test`.",
	))
	harness.WriteFile(t, filepath.Join(folder, "frontend.md"), harness.Dedent(
		"## L01 First",
		"",
		"> Keep rules checked.",
		"",
		"**Caught by** `file-order`, `manual-review`.",
	))

	audits, err := harness.AuditLessons(folder, harness.DefaultChecks())
	if err != nil || len(audits) != 2 {
		t.Fatalf("want the cards of both files, got %+v (%v)", audits, err)
	}

	first := audits[0]
	if first.Entry.LessonID != "L01" || !first.Covered() || len(first.Manual) != 1 {
		t.Errorf("unexpected audit of L01: %+v", first)
	}

	second := audits[1]
	if second.Entry.LessonID != "G01" || second.Covered() {
		t.Errorf("unexpected audit of G01: %+v", second)
	}
}
