package checks

import (
	"os"
	"regexp"
	"strings"

	"github.com/zirachw/tether/internal/config"
)

type LessonEntry struct {
	LessonID string
	Title    string
	Rule     string
	Checks   []string
}

type LessonAudit struct {
	Entry     LessonEntry
	Automated []string
	Manual    []string
}

const caughtByPrefix = "**Caught by**"

var (
	lessonHeadingRe = regexp.MustCompile(`^##\s+(L\d+)\s+(.+?)\s*$`)
	checkNameRe     = regexp.MustCompile("`([^`]+)`")

	knownExternalGates = map[string]bool{
		"TID251":      true,
		"S":           true,
		"ci-gates":    true,
		"decorder":    true,
		"errcheck":    true,
		"staticcheck": true,
	}
)

func (a LessonAudit) Covered() bool {
	return len(a.Automated) > 0
}

func ParseLessons(filePath string) []LessonEntry {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}

	text := strings.TrimPrefix(string(raw), "\ufeff")
	lines := strings.Split(text, "\n")

	var entries []LessonEntry

	idx := 0

	for idx < len(lines) {
		match := lessonHeadingRe.FindStringSubmatch(strings.TrimSpace(lines[idx]))
		if match == nil {
			idx++

			continue
		}

		lessonID, title := match[1], match[2]
		rule := ""

		var checks []string

		idx++

		for idx < len(lines) && !strings.HasPrefix(lines[idx], "## ") {
			stripped := strings.TrimSpace(lines[idx])

			if strings.HasPrefix(stripped, caughtByPrefix) {
				for _, m := range checkNameRe.FindAllStringSubmatch(stripped, -1) {
					checks = append(checks, m[1])
				}
			} else if strings.HasPrefix(stripped, ">") && rule == "" {
				rule = strings.TrimSpace(strings.TrimLeft(stripped, ">"))
			}

			idx++
		}

		entries = append(entries, LessonEntry{
			LessonID: lessonID,
			Title:    title,
			Rule:     rule,
			Checks:   checks,
		})
	}

	return entries
}

func AuditLessons(filePath string, cfg config.ChecksConfig) []LessonAudit {
	pool := make(map[string]bool, len(knownExternalGates)+5)
	for name := range knownExternalGates {
		pool[name] = true
	}

	for _, spec := range Describe(cfg) {
		if spec.Enabled {
			pool[spec.Rule] = true
		}
	}

	var results []LessonAudit

	for _, entry := range ParseLessons(filePath) {
		var auto []string

		var manual []string

		for _, name := range entry.Checks {
			if pool[name] {
				auto = append(auto, name)
			} else {
				manual = append(manual, name)
			}
		}

		results = append(results, LessonAudit{
			Entry:     entry,
			Automated: auto,
			Manual:    manual,
		})
	}

	return results
}
