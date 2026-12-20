package harness

import (
	"github.com/zirachw/tether/internal/checks"
)

type (
	LessonAudit = checks.LessonAudit
)

func AuditLessons(path string, cfg ChecksConfig) []LessonAudit {
	return checks.AuditLessons(path, cfg)
}
