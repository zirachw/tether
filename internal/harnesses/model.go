package harnesses

import (
	"crypto/rand"
	"crypto/sha1"
	"fmt"
	"strings"
	"time"
)

type TranscriptMessage struct {
	Role      string   `json:"role"`
	Text      string   `json:"text"`
	CreatedAt string   `json:"created_at"`
	UUID      string   `json:"uuid,omitempty"`
	Tools     []string `json:"tools,omitempty"`
}

type NormalizedSession struct {
	Driver             string              `json:"driver"`
	ProviderInstanceID string              `json:"provider_instance_id"`
	NativeID           string              `json:"native_id"`
	CWD                string              `json:"cwd"`
	Title              string              `json:"title"`
	Model              string              `json:"model"`
	CreatedAt          string              `json:"created_at"`
	UpdatedAt          string              `json:"updated_at"`
	Messages           []TranscriptMessage `json:"messages"`
	PriorNativeIDs     []string            `json:"prior_native_ids,omitempty"`
	ForkedFromNativeID string              `json:"forked_from_native_id,omitempty"`
	ForkedFromDriver   string              `json:"forked_from_driver,omitempty"`
	Archived           bool                `json:"archived,omitempty"`
	Unreadable         string              `json:"unreadable,omitempty"`
}

type RenderedMessage struct {
	Role      string
	Text      string
	CreatedAt string
}

type ShareJob struct {
	Session     NormalizedSession
	Texts       []RenderedMessage
	CopyID      string
	Moved       bool
	SameText    bool
	CopyHidden  bool
	ClaudeModel string
}

type ClaudeEntryState struct {
	Title    string
	Archived bool
}

type WriteResult struct {
	CopyID  string
	Error   string
	Deleted bool
}

const (
	toolDetailLimit = 160
	epochISO        = "1970-01-01T00:00:00.000Z"
)

var (
	EpochTime = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

	idNamespaceBytes = [16]byte{
		0x6f, 0x0e, 0x4b, 0xb1, 0x5d, 0x0e, 0x4b, 0x0c,
		0x9a, 0x55, 0x2f, 0x1f, 0x3c, 0x0f, 0x7e, 0x11,
	}
)

func ToolNote(name string, detail string) string {
	fields := strings.Fields(detail)
	text := strings.Join(fields, " ")

	if letters := []rune(text); len(letters) > toolDetailLimit {
		text = string(letters[:toolDetailLimit]) + "..."
	}

	if text != "" {
		return name + ": " + text
	}

	return name
}

func UTCISO(moment time.Time) string {
	if moment.IsZero() {
		moment = time.Now().UTC()
	}

	return moment.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Chats are read by time, and a message sent during a reply can carry an earlier one.
func RisingTimes(texts []RenderedMessage) []string {
	times := make([]string, len(texts))
	latest := EpochTime

	for idx, item := range texts {
		if moment := ParseISO(item.CreatedAt, latest); moment.After(latest) {
			latest = moment
		}

		times[idx] = UTCISO(latest)
	}

	return times
}

func ParseISO(raw string, fallback time.Time) time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}

	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC()
		}
	}

	return fallback
}

func ISOToMS(raw string) int64 {
	return ParseISO(raw, EpochTime).UnixMilli()
}

func StableUUID(parts ...any) string {
	strs := make([]string, len(parts))
	for i, part := range parts {
		strs[i] = fmt.Sprint(part)
	}

	h := sha1.New()
	_, _ = h.Write(idNamespaceBytes[:])
	_, _ = h.Write([]byte(strings.Join(strs, ":")))
	sum := h.Sum(nil)

	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func RandomUUID() string {
	var b [16]byte

	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
