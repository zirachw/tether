package harnesses

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
)

type ClaudeTranscript struct {
	SessionID     string              `json:"session_id"`
	Path          string              `json:"path"`
	ModifiedUnix  int64               `json:"modified_unix"`
	CWD           string              `json:"cwd,omitempty"`
	Title         string              `json:"title,omitempty"`
	LastTitle     string              `json:"last_title,omitempty"`
	AITitle       string              `json:"ai_title,omitempty"`
	Model         string              `json:"model,omitempty"`
	Desktop       bool                `json:"desktop,omitempty"`
	LastAssistant string              `json:"last_assistant,omitempty"`
	NotesParent   string              `json:"notes_parent,omitempty"`
	UUIDs         []string            `json:"uuids,omitempty"`
	TimesUnix     []int64             `json:"times_unix,omitempty"`
	Index         map[string]int      `json:"-"`
	Messages      []TranscriptMessage `json:"messages,omitempty"`
}

type ClaudeChat struct {
	IDs   []string
	Title string
}

type CopyEnd struct {
	UUID string
	Time time.Time
}

type ClaudeCatalog struct {
	Transcripts map[string]*ClaudeTranscript
	Previous    map[string]string
	CopyEnd     map[string]CopyEnd
	ForkOf      map[string]string
}

type claudeCacheEntry struct {
	MtimeNS    int64             `json:"mtime_ns"`
	Size       int64             `json:"size"`
	Transcript *ClaudeTranscript `json:"transcript,omitempty"`
	Skipped    bool              `json:"skipped,omitempty"`
}

type claudeCacheFile struct {
	Version int                         `json:"version"`
	Entries map[string]claudeCacheEntry `json:"entries"`
}

type claudeLineRecord struct {
	Type             string           `json:"type"`
	Entrypoint       string           `json:"entrypoint"`
	CWD              string           `json:"cwd"`
	SessionID        string           `json:"sessionId"`
	CustomTitle      string           `json:"customTitle"`
	AITitle          string           `json:"aiTitle"`
	UUID             string           `json:"uuid"`
	Timestamp        string           `json:"timestamp"`
	IsSidechain      bool             `json:"isSidechain"`
	IsMeta           bool             `json:"isMeta"`
	IsCompactSummary bool             `json:"isCompactSummary"`
	Message          json.RawMessage  `json:"message"`
	Attachment       claudeAttachment `json:"attachment"`
}

type claudeAttachment struct {
	Type        string          `json:"type"`
	CommandMode string          `json:"commandMode"`
	Prompt      json.RawMessage `json:"prompt"`
	IsMeta      bool            `json:"isMeta"`
}

type claudeMsgPayload struct {
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
}

type claudeParseResult struct {
	file  string
	mtime int64
	size  int64
	tr    *ClaudeTranscript
}

const (
	claudeCacheFileName = "claude-scan-cache.json"
	claudeCacheVersion  = 2
	copyTailTolerance   = 25
	forkMinWork         = 30 * time.Minute
)

var (
	ClaudeGenericTitles = []string{"New session", "New session (fork)"}
	ClaudeForkTitleRe   = regexp.MustCompile(` \(fork( \d+)?\)$`)
	uuidPatternRe       = regexp.MustCompile(
		`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
	)
	systemReminderRe = regexp.MustCompile(
		`(?s)^\s*(?:<system-reminder>.*?</system-reminder>\s*)+`,
	)
	leadingUIBlockRe = regexp.MustCompile(
		`(?s)^(?:<(local-command-stdout|local-command-stderr|` +
			`local-command-caveat|bash-stdout|bash-stderr)>` +
			`.*?</(?:local-command-stdout|local-command-stderr|` +
			`local-command-caveat|bash-stdout|bash-stderr)>\s*)+`,
	)
	commandNameRe = regexp.MustCompile(`<command-name>([^<]*)</command-name>`)
	commandMsgRe  = regexp.MustCompile(`<command-message>([^<]*)</command-message>`)
	commandArgsRe = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	bashInputRe   = regexp.MustCompile(`(?s)^<bash-input>(.*)</bash-input>$`)
	interruptedRe = regexp.MustCompile(`^\[Request interrupted by user(?: for tool use)?\]$`)
	notesParentRe = regexp.MustCompile(
		`"additionalWorkingDirectories":\["[^"]*side-session-notes[\\/]+(local_[0-9a-f-]{36})"`,
	)
	nonAlnumRe     = regexp.MustCompile(`[^A-Za-z0-9]`)
	toolDetailKeys = []string{
		"command", "file_path", "notebook_path", "pattern", "query", "url",
	}
	desktopEntrypoints = map[string]bool{"claude-desktop": true, "claude-desktop-3p": true}
)

func (t *ClaudeTranscript) Modified() time.Time {
	return time.Unix(0, t.ModifiedUnix).UTC()
}

func (t *ClaudeTranscript) RebuildIndex() {
	t.Index = make(map[string]int, len(t.UUIDs))
	for i, id := range t.UUIDs {
		t.Index[id] = i
	}
}

func (c *ClaudeCatalog) Chain(transcriptID string) []string {
	items := []string{transcriptID}
	seen := map[string]bool{transcriptID: true}
	curr := transcriptID

	for {
		prev, ok := c.Previous[curr]
		if !ok || prev == "" || seen[prev] {
			break
		}

		items = append(items, prev)
		seen[prev] = true
		curr = prev
	}

	return items
}

func NormalizeClaudeModel(raw string, models config.ModelsConfig) string {
	if models.ClaudeDefault == "" {
		models = config.DefaultModels()
	}

	if raw == "" {
		return models.ClaudeDefault
	}

	slug := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), ".", "-")
	if slices.Contains(models.KnownClaudeModels, slug) {
		return slug
	}

	for _, known := range models.KnownClaudeModels {
		if strings.HasPrefix(slug, known) {
			return known
		}
	}

	return models.ClaudeDefault
}

func extractClaudeTextAndTools(raw json.RawMessage) (string, []string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", nil
	}

	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			return strings.TrimRight(strings.TrimLeft(text, "\n"), " \t\r\n"), nil
		}

		return "", nil
	}

	if trimmed[0] != '[' {
		return "", nil
	}

	var blocks []struct {
		Type  string         `json:"type"`
		Text  string         `json:"text"`
		Name  string         `json:"name"`
		Input map[string]any `json:"input"`
	}

	if err := json.Unmarshal(trimmed, &blocks); err != nil {
		return "", nil
	}

	var (
		parts []string
		tools []string
	)

	for _, b := range blocks {
		switch b.Type {
		case "text", "input_text", "output_text":
			cleaned := strings.TrimRight(strings.TrimLeft(b.Text, "\n"), " \t\r\n")
			if cleaned != "" {
				parts = append(parts, cleaned)
			}
		case "tool_use":
			detail := ""

			for _, key := range toolDetailKeys {
				if val, ok := b.Input[key]; ok && val != nil {
					s := fmt.Sprint(val)
					if s != "" {
						detail = s

						break
					}
				}
			}

			tools = append(tools, ToolNote(b.Name, detail))
		}
	}

	return strings.Join(parts, "\n"), tools
}

func cleanClaudeUserText(raw string) string {
	stripped := strings.TrimSpace(systemReminderRe.ReplaceAllString(raw, ""))
	if stripped == "" {
		return ""
	}

	if strings.HasPrefix(stripped, "<task-notification>") || interruptedRe.MatchString(stripped) {
		return ""
	}

	if strings.HasPrefix(stripped, "<bash-stdout>") ||
		strings.HasPrefix(stripped, "<bash-stderr>") {
		return ""
	}

	if m := bashInputRe.FindStringSubmatch(stripped); m != nil {
		return "!" + strings.TrimSpace(m[1])
	}

	if cmd := parseClaudeCommandTag(stripped); cmd != "" {
		return cmd
	}

	return strings.TrimSpace(leadingUIBlockRe.ReplaceAllString(stripped, ""))
}

func parseClaudeCommandTag(stripped string) string {
	if !strings.HasPrefix(stripped, "<command-") || !strings.HasSuffix(stripped, ">") {
		return ""
	}

	name := ""
	if m := commandNameRe.FindStringSubmatch(stripped); m != nil {
		name = strings.TrimSpace(m[1])
	}

	if name == "" {
		if m := commandMsgRe.FindStringSubmatch(stripped); m != nil {
			name = "/" + strings.TrimSpace(m[1])
		}
	}

	args := ""
	if m := commandArgsRe.FindStringSubmatch(stripped); m != nil {
		args = strings.TrimSpace(m[1])
	}

	return strings.TrimSpace(name + " " + args)
}

func ParseClaudeTranscript(filePath string) *ClaudeTranscript {
	stem := strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
	if !uuidPatternRe.MatchString(stem) {
		return nil
	}

	info, err := os.Stat(filePath)
	if err != nil {
		return nil
	}

	modified := info.ModTime().UTC()
	fallbackTS := UTCISO(modified)

	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}

	defer func() { _ = f.Close() }()

	tr := &ClaudeTranscript{
		SessionID:    stem,
		Path:         filePath,
		ModifiedUnix: modified.UnixNano(),
		Index:        map[string]int{},
	}
	reader := bufio.NewReaderSize(f, 256*1024)

	var tools []string

	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		if len(lineBytes) > 0 {
			tools = parseClaudeLine(tr, bytes.TrimSpace(lineBytes), modified, fallbackTS, tools)
		}

		if readErr != nil {
			break
		}
	}

	if tr.LastTitle == "T3 Code (background compaction)" {
		return nil
	}

	return tr
}

func parseClaudeLine(
	tr *ClaudeTranscript,
	trimmed []byte,
	modified time.Time,
	fallbackTS string,
	tools []string,
) []string {
	if len(trimmed) == 0 {
		return tools
	}

	if tr.NotesParent == "" && bytes.Contains(trimmed, []byte("side-session-notes")) {
		if m := notesParentRe.FindSubmatch(trimmed); m != nil {
			tr.NotesParent = string(m[1])
		}
	}

	var rec claudeLineRecord
	if json.Unmarshal(trimmed, &rec) != nil {
		return tools
	}

	applyClaudeMetadata(tr, &rec, modified)
	rec.readQueuedPrompt()

	if rec.IsSidechain || rec.IsMeta || rec.IsCompactSummary ||
		(rec.Type != "user" && rec.Type != "assistant") || len(rec.Message) == 0 {
		return tools
	}

	return applyClaudeMessage(tr, &rec, fallbackTS, tools)
}

func (rec *claudeLineRecord) readQueuedPrompt() {
	sent := rec.Attachment
	if rec.Type != "attachment" || sent.Type != "queued_command" ||
		sent.CommandMode != "prompt" || sent.IsMeta || len(sent.Prompt) == 0 {
		return
	}

	message, err := json.Marshal(claudeMsgPayload{Content: sent.Prompt})
	if err != nil {
		return
	}

	rec.Type = "user"
	rec.Message = message
}

func applyClaudeMetadata(tr *ClaudeTranscript, rec *claudeLineRecord, modified time.Time) {
	if desktopEntrypoints[rec.Entrypoint] {
		tr.Desktop = true
	}

	if tr.CWD == "" && strings.TrimSpace(rec.CWD) != "" {
		tr.CWD = strings.TrimSpace(rec.CWD)
	}

	if uuidPatternRe.MatchString(rec.SessionID) {
		tr.SessionID = rec.SessionID
	}

	if custom := strings.TrimSpace(rec.CustomTitle); custom != "" {
		tr.LastTitle = custom
		if custom != "New session" && !strings.HasPrefix(custom, "Recovered - ") {
			tr.Title = custom
		}
	}

	if ai := strings.TrimSpace(rec.AITitle); ai != "" {
		tr.AITitle = ai
	}

	if rec.UUID != "" && rec.Timestamp != "" {
		if _, exists := tr.Index[rec.UUID]; !exists {
			tr.Index[rec.UUID] = len(tr.UUIDs)
			tr.UUIDs = append(tr.UUIDs, rec.UUID)
			tr.TimesUnix = append(tr.TimesUnix, ParseISO(rec.Timestamp, modified).UnixNano())
		}
	}
}

func applyClaudeMessage(
	tr *ClaudeTranscript,
	rec *claudeLineRecord,
	fallbackTS string,
	tools []string,
) []string {
	var msg claudeMsgPayload
	if json.Unmarshal(rec.Message, &msg) != nil {
		return tools
	}

	if rec.Type == "assistant" {
		if rec.UUID != "" {
			tr.LastAssistant = rec.UUID
		}

		if msg.Model == "<synthetic>" {
			return tools
		}

		if msg.Model != "" {
			tr.Model = msg.Model
		}
	}

	rawText, usedTools := extractClaudeTextAndTools(msg.Content)
	text := strings.TrimSpace(rawText)

	if rec.Type == "user" {
		text = cleanClaudeUserText(rawText)
	}

	tools = append(tools, usedTools...)
	if text == "" {
		return tools
	}

	ts := rec.Timestamp
	if ts == "" {
		ts = fallbackTS
	}

	tr.Messages = append(tr.Messages, TranscriptMessage{
		Role:      rec.Type,
		Text:      text,
		CreatedAt: ts,
		UUID:      rec.UUID,
		Tools:     tools,
	})

	return nil
}

func ScanClaudeCatalog(projectsDir string, desktopOnly bool, stateDir string) *ClaudeCatalog {
	files, err := filepath.Glob(filepath.Join(projectsDir, "*", "*.jsonl"))
	if err != nil || len(files) == 0 {
		return emptyClaudeCatalog()
	}

	sort.Strings(files)

	cachePath, cache := loadClaudeScanCache(stateDir)
	results := parseClaudeFilesParallel(files, cache)

	nextCache, parsedList, dirty := collectClaudeParseResults(files, cache, results)
	if cachePath != "" && (dirty || len(nextCache.Entries) != len(cache.Entries)) {
		_ = state.WriteJSONFile(cachePath, nextCache)
	}

	return chainClaudeTranscripts(dedupeClaudeTranscripts(parsedList, desktopOnly))
}

func emptyClaudeCatalog() *ClaudeCatalog {
	return &ClaudeCatalog{
		Transcripts: map[string]*ClaudeTranscript{},
		Previous:    map[string]string{},
		CopyEnd:     map[string]CopyEnd{},
		ForkOf:      map[string]string{},
	}
}

func loadClaudeScanCache(stateDir string) (string, claudeCacheFile) {
	cache := claudeCacheFile{
		Version: claudeCacheVersion,
		Entries: map[string]claudeCacheEntry{},
	}
	if stateDir == "" {
		return "", cache
	}

	cachePath := filepath.Join(stateDir, claudeCacheFileName)

	var loaded claudeCacheFile

	if err := state.ReadJSONFile(cachePath, &loaded); err == nil &&
		loaded.Version == claudeCacheVersion && loaded.Entries != nil {
		cache = loaded
	}

	return cachePath, cache
}

func parseClaudeFilesParallel(files []string, cache claudeCacheFile) <-chan claudeParseResult {
	workers := min(max(runtime.NumCPU(), 2), len(files))
	jobs := make(chan string, len(files))
	results := make(chan claudeParseResult, len(files))

	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for file := range jobs {
				if res, ok := parseOrUseCachedClaude(file, cache); ok {
					results <- res
				}
			}
		}()
	}

	for _, file := range files {
		jobs <- file
	}

	close(jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	return results
}

func parseOrUseCachedClaude(file string, cache claudeCacheFile) (claudeParseResult, bool) {
	info, err := os.Stat(file)
	if err != nil {
		return claudeParseResult{}, false
	}

	mtime := info.ModTime().UnixNano()
	size := info.Size()

	if cached, ok := cache.Entries[file]; ok && cached.MtimeNS == mtime && cached.Size == size {
		if cached.Transcript != nil {
			cached.Transcript.RebuildIndex()
		}

		return claudeParseResult{file: file, mtime: mtime, size: size, tr: cached.Transcript}, true
	}

	return claudeParseResult{
		file:  file,
		mtime: mtime,
		size:  size,
		tr:    ParseClaudeTranscript(file),
	}, true
}

func collectClaudeParseResults(
	files []string,
	cache claudeCacheFile,
	results <-chan claudeParseResult,
) (claudeCacheFile, []*ClaudeTranscript, bool) {
	nextCache := claudeCacheFile{
		Version: claudeCacheVersion,
		Entries: make(map[string]claudeCacheEntry, len(files)),
	}
	parsedList := make([]*ClaudeTranscript, 0, len(files))
	dirty := false

	for res := range results {
		old, had := cache.Entries[res.file]
		if !had || old.MtimeNS != res.mtime || old.Size != res.size {
			dirty = true
		}

		nextCache.Entries[res.file] = claudeCacheEntry{
			MtimeNS:    res.mtime,
			Size:       res.size,
			Transcript: res.tr,
			Skipped:    res.tr == nil,
		}

		if res.tr != nil {
			parsedList = append(parsedList, res.tr)
		}
	}

	return nextCache, parsedList, dirty
}

func dedupeClaudeTranscripts(
	parsedList []*ClaudeTranscript,
	desktopOnly bool,
) map[string]*ClaudeTranscript {
	sort.Slice(parsedList, func(i, j int) bool { return parsedList[i].Path < parsedList[j].Path })

	transcripts := map[string]*ClaudeTranscript{}

	for _, parsed := range parsedList {
		if parsed.CWD == "" || (desktopOnly && !parsed.Desktop) ||
			(len(parsed.UUIDs) == 0 && len(parsed.Messages) == 0) {
			continue
		}

		existing, ok := transcripts[parsed.SessionID]
		if !ok || lastTranscriptTime(parsed) > lastTranscriptTime(existing) {
			transcripts[parsed.SessionID] = parsed
		}
	}

	return transcripts
}

func lastTranscriptTime(tr *ClaudeTranscript) int64 {
	if len(tr.TimesUnix) > 0 {
		return tr.TimesUnix[len(tr.TimesUnix)-1]
	}

	return tr.ModifiedUnix
}

func chainClaudeTranscripts(transcripts map[string]*ClaudeTranscript) *ClaudeCatalog {
	previous := map[string]string{}
	copyEnd := map[string]CopyEnd{}
	forkOf := map[string]string{}
	ids := slices.Sorted(maps.Keys(transcripts))

	for _, laterID := range ids {
		later := transcripts[laterID]
		if len(later.UUIDs) == 0 {
			continue
		}

		best, bestLen := bestClaudePredecessor(laterID, later, ids, transcripts)
		if best == "" {
			continue
		}

		copyEnd[laterID] = CopyEnd{
			UUID: later.UUIDs[bestLen-1],
			Time: time.Unix(0, later.TimesUnix[bestLen]).UTC(),
		}

		isFork := ClaudeForkTitleRe.MatchString(later.LastTitle) &&
			transcripts[best].LastTitle != later.LastTitle
		if isFork {
			forkOf[laterID] = best
		} else {
			previous[laterID] = best
		}
	}

	return &ClaudeCatalog{
		Transcripts: transcripts,
		Previous:    previous,
		CopyEnd:     copyEnd,
		ForkOf:      forkOf,
	}
}

func bestClaudePredecessor(
	laterID string,
	later *ClaudeTranscript,
	ids []string,
	transcripts map[string]*ClaudeTranscript,
) (string, int) {
	best := ""
	bestLen := 0

	for _, earlierID := range ids {
		if earlierID == laterID {
			continue
		}

		earlier := transcripts[earlierID]
		if filepath.Dir(earlier.Path) != filepath.Dir(later.Path) || len(earlier.UUIDs) == 0 {
			continue
		}

		length := sharedPrefixLength(earlier, later)
		if length == 0 || length >= len(later.UUIDs) {
			continue
		}

		tailGap := len(earlier.UUIDs) - 1 - earlier.Index[later.UUIDs[length-1]]
		if tailGap > copyTailTolerance {
			continue
		}

		earlierEnd := earlier.TimesUnix[len(earlier.TimesUnix)-1] - int64(5*time.Second)
		if later.TimesUnix[length] < earlierEnd {
			continue
		}

		if length > bestLen {
			best = earlierID
			bestLen = length
		}
	}

	return best, bestLen
}

func sharedPrefixLength(earlier *ClaudeTranscript, later *ClaudeTranscript) int {
	if _, ok := earlier.Index[later.UUIDs[0]]; !ok {
		return 0
	}

	length := 0
	for length < len(later.UUIDs) {
		if _, ok := earlier.Index[later.UUIDs[length]]; !ok {
			break
		}

		length++
	}

	return length
}

func SplitClaudeBranches(catalog *ClaudeCatalog, chats [][]string, deleted map[string]bool) {
	owner := map[string]int{}

	for idx, ids := range chats {
		for _, cid := range ids {
			if _, exists := owner[cid]; !exists {
				owner[cid] = idx
			}
		}
	}

	gone := map[string]bool{}

	for item := range deleted {
		if _, ok := catalog.Transcripts[item]; ok {
			for _, cid := range catalog.Chain(item) {
				gone[cid] = true
			}
		}
	}

	for laterID, earlierID := range catalog.Previous {
		laterOwner, ok := owner[laterID]
		if !ok {
			continue
		}

		if earlierOwner, hasEarlier := owner[earlierID]; hasEarlier && earlierOwner == laterOwner {
			continue
		}

		if _, hasEarlier := owner[earlierID]; hasEarlier || gone[earlierID] {
			delete(catalog.Previous, laterID)
			catalog.ForkOf[laterID] = earlierID
		}
	}
}

func LoadClaudeSessions(
	projectsDir string,
	deletedIDs map[string]bool,
	models config.ModelsConfig,
	archivedIDs map[string]bool,
	chats []ClaudeChat,
	stateDir string,
) []NormalizedSession {
	catalog := ScanClaudeCatalog(projectsDir, false, stateDir)
	idLists, titles := indexClaudeChats(chats)
	SplitClaudeBranches(catalog, idLists, deletedIDs)

	var sessions []NormalizedSession

	parents := map[string]string{}

	for _, tips := range groupClaudeByChat(catalog, idLists) {
		session, ok := buildClaudeSession(
			catalog, tips, deletedIDs, archivedIDs, titles, models, parents,
		)
		if ok {
			sessions = append(sessions, session)
		}
	}

	resolveClaudeForkParents(sessions, parents)

	return sessions
}

func indexClaudeChats(chats []ClaudeChat) ([][]string, map[string]string) {
	idLists := make([][]string, len(chats))
	titles := map[string]string{}

	for i, chat := range chats {
		idLists[i] = chat.IDs
		for _, cid := range chat.IDs {
			titles[cid] = chat.Title
		}
	}

	return idLists, titles
}

func buildClaudeSession(
	catalog *ClaudeCatalog,
	tips []string,
	deletedIDs map[string]bool,
	archivedIDs map[string]bool,
	titles map[string]string,
	models config.ModelsConfig,
	parents map[string]string,
) (NormalizedSession, bool) {
	chains, ids := collectClaudeChains(catalog, tips)
	if anyIDInSet(ids, deletedIDs) {
		return NormalizedSession{}, false
	}

	var histories [][]TranscriptMessage
	for i := len(tips) - 1; i >= 0; i-- {
		histories = append(histories, fullClaudeHistory(catalog, tips[i]))
	}

	messages := mergeClaudeMessages(histories)
	if len(messages) == 0 {
		return NormalizedSession{}, false
	}

	tip := catalog.Transcripts[tips[0]]
	transcripts := make([]*ClaudeTranscript, len(ids))

	for i, cid := range ids {
		transcripts[i] = catalog.Transcripts[cid]
		parents[cid] = tip.SessionID
	}

	title := firstMappedTitle(ids, titles)
	if title == "" {
		title = deriveClaudeTitle(transcripts)
	}

	return NormalizedSession{
		Driver:             "claudeAgent",
		ProviderInstanceID: "claudeAgent",
		NativeID:           tip.SessionID,
		CWD:                tip.CWD,
		Title:              title,
		Model:              NormalizeClaudeModel(firstClaudeModel(transcripts), models),
		CreatedAt:          messages[0].CreatedAt,
		UpdatedAt:          tip.Messages[len(tip.Messages)-1].CreatedAt,
		Messages:           messages,
		PriorNativeIDs:     ids[1:],
		ForkedFromNativeID: findClaudeForkParent(catalog, chains),
		Archived:           anyIDInSet(ids, archivedIDs),
	}, true
}

func collectClaudeChains(catalog *ClaudeCatalog, tips []string) ([][]string, []string) {
	chains := make([][]string, len(tips))

	var ids []string

	seen := map[string]bool{}

	for i, tipID := range tips {
		chains[i] = catalog.Chain(tipID)
		for _, cid := range chains[i] {
			if !seen[cid] {
				seen[cid] = true
				ids = append(ids, cid)
			}
		}
	}

	return chains, ids
}

func anyIDInSet(ids []string, set map[string]bool) bool {
	for _, cid := range ids {
		if set[cid] {
			return true
		}
	}

	return false
}

func firstClaudeModel(transcripts []*ClaudeTranscript) string {
	for _, item := range transcripts {
		if item.Model != "" {
			return item.Model
		}
	}

	return ""
}

func firstMappedTitle(ids []string, titles map[string]string) string {
	for _, cid := range ids {
		if titles[cid] != "" {
			return titles[cid]
		}
	}

	return ""
}

func findClaudeForkParent(catalog *ClaudeCatalog, chains [][]string) string {
	for i := len(chains) - 1; i >= 0; i-- {
		root := chains[i][len(chains[i])-1]
		if p, ok := catalog.ForkOf[root]; ok {
			return p
		}
	}

	return ""
}

func resolveClaudeForkParents(sessions []NormalizedSession, parents map[string]string) {
	for i := range sessions {
		if sessions[i].ForkedFromNativeID == "" {
			continue
		}

		if mapped, ok := parents[sessions[i].ForkedFromNativeID]; ok {
			sessions[i].ForkedFromNativeID = mapped
		}

		if sessions[i].ForkedFromNativeID == sessions[i].NativeID {
			sessions[i].ForkedFromNativeID = ""
		}
	}
}

func groupClaudeByChat(catalog *ClaudeCatalog, chats [][]string) [][]string {
	superseded := map[string]bool{}
	for _, earlier := range catalog.Previous {
		superseded[earlier] = true
	}

	owner := map[string]int{}

	for idx, ids := range chats {
		for _, cid := range ids {
			owner[cid] = idx
		}
	}

	groups := map[string][]string{}

	for tipID, tr := range catalog.Transcripts {
		if superseded[tipID] || tr.CWD == "" || len(tr.Messages) == 0 {
			continue
		}

		key := "tip:" + tipID
		for _, cid := range catalog.Chain(tipID) {
			if idx, ok := owner[cid]; ok {
				key = fmt.Sprintf("chat:%d", idx)

				break
			}
		}

		groups[key] = append(groups[key], tipID)
	}

	ended := func(tipID string) string {
		msgs := catalog.Transcripts[tipID].Messages

		return msgs[len(msgs)-1].CreatedAt
	}

	ordered := make([][]string, 0, len(groups))
	for _, tips := range groups {
		sort.Slice(tips, func(i, j int) bool { return ended(tips[i]) > ended(tips[j]) })
		ordered = append(ordered, tips)
	}

	sort.Slice(ordered, func(i, j int) bool { return ended(ordered[i][0]) < ended(ordered[j][0]) })

	return ordered
}

func fullClaudeHistory(catalog *ClaudeCatalog, tipID string) []TranscriptMessage {
	chain := catalog.Chain(tipID)
	slices.Reverse(chain)

	var history []TranscriptMessage

	for pos, tid := range chain {
		tr := catalog.Transcripts[tid]
		cut := len(tr.UUIDs)

		if pos+1 < len(chain) {
			if end, ok := catalog.CopyEnd[chain[pos+1]]; ok {
				if idx, found := tr.Index[end.UUID]; found {
					cut = idx
				}
			}
		}

		for _, msg := range tr.Messages {
			idx := 0

			if msg.UUID != "" {
				if v, ok := tr.Index[msg.UUID]; ok {
					idx = v
				}
			}

			if idx <= cut {
				history = append(history, msg)
			}
		}
	}

	return history
}

func mergeClaudeMessages(histories [][]TranscriptMessage) []TranscriptMessage {
	var merged []TranscriptMessage

	seen := map[string]bool{}

	for _, h := range histories {
		for _, msg := range h {
			if msg.UUID != "" {
				if seen[msg.UUID] {
					continue
				}

				seen[msg.UUID] = true
			}

			merged = append(merged, msg)
		}
	}

	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].CreatedAt < merged[j].CreatedAt
	})

	return merged
}

func deriveClaudeTitle(chain []*ClaudeTranscript) string {
	for _, item := range chain {
		if item.Title != "" && !slices.Contains(ClaudeGenericTitles, item.Title) {
			return item.Title
		}
	}

	for _, item := range chain {
		if item.AITitle != "" {
			return item.AITitle
		}
	}

	if len(chain) == 0 {
		return "Untitled thread"
	}

	for _, m := range chain[0].Messages {
		if m.Role == "user" &&
			!strings.HasPrefix(m.Text, "This session is being continued from a previous") {
			return firstTitleLine(m.Text)
		}
	}

	for _, m := range chain[0].Messages {
		if m.Role == "user" {
			return firstTitleLine(m.Text)
		}
	}

	return "Untitled thread"
}

func ClaudeProjectFile(projectsDir string, cwd string, copyID string) string {
	slug := nonAlnumRe.ReplaceAllString(cwd, "-")

	return filepath.Join(projectsDir, slug, copyID+".jsonl")
}

func ClaudeRecords(job ShareJob, copyID string) (string, error) {
	model := job.ClaudeModel
	if model == "" {
		model = config.DefaultModels().ClaudeDefault
	}

	var buf strings.Builder
	if err := writeJSONLine(&buf, map[string]any{
		"type":        "custom-title",
		"customTitle": job.Session.Title,
		"sessionId":   copyID,
	}); err != nil {
		return "", err
	}

	var parent any

	latest := EpochTime

	for idx, item := range job.Texts {
		// Claude chats are read by time, and a message sent during a reply can carry an earlier one
		if moment := ParseISO(item.CreatedAt, latest); moment.After(latest) {
			latest = moment
		}

		item.CreatedAt = UTCISO(latest)

		recordID := StableUUID(copyID, idx)
		rec := buildClaudeRecord(job.Session.CWD, copyID, model, parent, recordID, item)

		if err := writeJSONLine(&buf, rec); err != nil {
			return "", err
		}

		parent = recordID
	}

	return buf.String(), nil
}

func writeJSONLine(buf *strings.Builder, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}

	buf.Write(b)
	buf.WriteByte('\n')

	return nil
}

func buildClaudeRecord(
	cwd string,
	copyID string,
	model string,
	parent any,
	recordID string,
	item RenderedMessage,
) map[string]any {
	hexID := strings.ReplaceAll(recordID, "-", "")

	var msg map[string]any

	if item.Role == "assistant" {
		msg = map[string]any{
			"id":            "msg_" + hexID[:24],
			"type":          "message",
			"role":          item.Role,
			"model":         model,
			"content":       []map[string]any{{"type": "text", "text": item.Text}},
			"stop_reason":   "end_turn",
			"stop_sequence": nil,
			"usage":         map[string]int{"input_tokens": 0, "output_tokens": 0},
		}
	} else {
		msg = map[string]any{"role": item.Role, "content": item.Text}
	}

	return map[string]any{
		"parentUuid":  parent,
		"isSidechain": false,
		"userType":    "external",
		"entrypoint":  "claude-desktop",
		"cwd":         cwd,
		"sessionId":   copyID,
		"type":        item.Role,
		"message":     msg,
		"uuid":        recordID,
		"timestamp":   item.CreatedAt,
	}
}

func WriteClaude(p paths.Paths, jobs []ShareJob, backup *state.RunBackup) []WriteResult {
	results := make([]WriteResult, 0, len(jobs))

	for _, job := range jobs {
		copyID := job.CopyID
		if copyID == "" {
			copyID = RandomUUID()
		}

		target := ClaudeProjectFile(p.ClaudeProjects(), job.Session.CWD, copyID)

		content, err := ClaudeRecords(job, copyID)
		if err != nil {
			results = append(results, WriteResult{Error: err.Error()})

			continue
		}

		if backup != nil {
			if err := backup.Save(target); err != nil {
				results = append(results, WriteResult{Error: err.Error()})

				continue
			}
		}

		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			results = append(results, WriteResult{Error: err.Error()})

			continue
		}

		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			results = append(results, WriteResult{Error: err.Error()})

			continue
		}

		results = append(results, WriteResult{CopyID: copyID})
	}

	return results
}
