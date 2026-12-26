package harness

import (
	"github.com/zirachw/tether/internal/checks"
)

type (
	LessonAudit = checks.LessonAudit
)

func AuditLessons(folder string, cfg ChecksConfig) ([]LessonAudit, error) {
	return checks.AuditLessons(folder, cfg)
}
