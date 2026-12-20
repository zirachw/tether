package harness

import (
	"github.com/zirachw/tether/internal/sessions"
)

type (
	ReviewItem = sessions.ReviewItem
)

func ParseSelection(raw string, total int) (map[int]bool, bool) {
	return sessions.ParseSelection(raw, total)
}

func ChooseItems(
	items []ReviewItem,
	in func(string) string,
	out func(string),
) map[string]bool {
	return sessions.ChooseItems(items, in, out)
}
