package harnesses

import (
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

func firstTitleLine(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "Untitled thread"
	}

	line, _, _ := strings.Cut(trimmed, "\n")
	line = strings.TrimSpace(line)

	if letters := []rune(line); len(letters) > 120 {
		return string(letters[:120])
	}

	if line == "" {
		return "Untitled thread"
	}

	return line
}

func firstUserMessageText(messages []TranscriptMessage) string {
	for _, m := range messages {
		if m.Role == "user" {
			return m.Text
		}
	}

	return ""
}

func isoFromEpoch(value any, fallback string) string {
	var raw float64

	switch v := value.(type) {
	case int64:
		raw = float64(v)
	case int:
		raw = float64(v)
	case float64:
		raw = v
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return fallback
		}

		if strings.Contains(trimmed, "T") {
			return trimmed
		}

		parsed, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return fallback
		}

		raw = parsed
	default:
		return fallback
	}

	if raw <= 0 {
		return fallback
	}

	if raw > 1e12 {
		raw /= 1000.0
	}

	sec := int64(raw)
	nsec := int64((raw - float64(sec)) * 1e9)

	return UTCISO(time.Unix(sec, nsec).UTC())
}

func asStr(v any) string {
	if v == nil {
		return ""
	}

	switch val := v.(type) {
	case string:
		return val
	case []byte:
		return string(val)
	case sql.NullString:
		return val.String
	default:
		return fmt.Sprint(v)
	}
}

func asBool(v any) bool {
	switch val := v.(type) {
	case bool:
		return val
	case int64:
		return val != 0
	case int:
		return val != 0
	case float64:
		return val != 0
	default:
		return false
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}

	return ""
}

func unionMapKeys[V1 any, V2 any](a map[string]V1, b map[string]V2) []string {
	seen := make(map[string]bool, len(a)+len(b))

	for k := range a {
		seen[k] = true
	}

	for k := range b {
		seen[k] = true
	}

	return slices.Sorted(maps.Keys(seen))
}
