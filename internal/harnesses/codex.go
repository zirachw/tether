package harnesses

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zirachw/tether"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

type codexRolloutState struct {
	fallbackTS string
	firstLine  bool
	threadID   string
	cwd        string
	model      string
	forkParent string
	messages   []TranscriptMessage
	tools      []string
	unreadable string
}

type codexPart struct {
	path string
	end  int64
}

type codexHistoryBase struct {
	RolloutID string `json:"thread_id"`
	End       int64  `json:"end_byte_offset"`
}

type codexMeta struct {
	id          string
	rolloutPath string
	cwd         string
	title       string
	name        string
	model       string
	createdAt   any
	updatedAt   any
	archived    bool
}

type codexServer struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	replies chan map[string]any
	waiting []map[string]any
	nextID  int
}

const (
	codexTimeout   = 120 * time.Second
	codexBatchSize = 5
	guardianPrefix = "The following is the Codex agent history" +
		" whose request action you are assessing."
)

var (
	codexInjectedTags = []string{
		"INSTRUCTIONS",
		"environment_context",
		"recommended_plugins",
		"codex_internal_context",
		"external_codex_apps_open_page",
	}
	codexRolloutNameRe  = regexp.MustCompile(`^rollout-[\d-]+T[\d-]{8}-(?:[^_]+_)?([^_]+)\.jsonl$`)
	codexAgentsHeaderRe = regexp.MustCompile(`^# AGENTS\.md instructions[^\n]*\s*`)
	codexQuestionRe     = regexp.MustCompile(
		`(?s)^<send_user_message_question_reply>(.*?)</send_user_message_question_reply>$`,
	)
	codexToolTypes = map[string]bool{
		"function_call":    true,
		"custom_tool_call": true,
		"local_shell_call": true,
	}
)

func cleanCodexUserText(raw string) string {
	text := strings.TrimSpace(raw)

	for {
		trimmed := codexAgentsHeaderRe.ReplaceAllString(text, "")
		stripped := false

		for _, tag := range codexInjectedTags {
			openTag := "<" + tag
			closeTag := "</" + tag + ">"

			if strings.HasPrefix(trimmed, openTag) {
				if end := strings.Index(trimmed, closeTag); end >= 0 {
					text = strings.TrimSpace(trimmed[end+len(closeTag):])
					stripped = true

					break
				}
			}
		}

		if !stripped {
			break
		}
	}

	if m := codexQuestionRe.FindStringSubmatch(text); m != nil {
		var answers []struct {
			Question string `json:"question"`
			Answer   string `json:"answer"`
		}

		if err := json.Unmarshal([]byte(m[1]), &answers); err == nil {
			var parts []string

			for _, item := range answers {
				combined := strings.TrimSpace(item.Question + "\n" + item.Answer)
				if combined != "" {
					parts = append(parts, combined)
				}
			}

			return strings.Join(parts, "\n\n")
		}
	}

	return text
}

func extractCodexText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return ""
	}

	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return strings.TrimSpace(s)
		}

		return ""
	}

	var items []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}

	if err := json.Unmarshal(raw, &items); err != nil {
		return ""
	}

	var parts []string

	for _, item := range items {
		if item.Type == "input_text" || item.Type == "output_text" || item.Type == "text" {
			if t := strings.TrimSpace(item.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}

	return strings.Join(parts, "\n")
}

func loadCodexThreadNames(indexPath string) map[string]string {
	names := map[string]string{}

	f, err := os.Open(indexPath)
	if err != nil {
		return names
	}

	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		var rec struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
		}

		if json.Unmarshal(scanner.Bytes(), &rec) == nil && rec.ID != "" && rec.ThreadName != "" {
			names[rec.ID] = rec.ThreadName
		}
	}

	return names
}

func indexCodexRollouts(sessionsDir string) map[string]string {
	byID := map[string]string{}
	archivedDir := filepath.Join(filepath.Dir(sessionsDir), "archived_sessions")

	for _, dir := range []string{sessionsDir, archivedDir} {
		_ = filepath.WalkDir(dir, func(curr string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}

			if m := codexRolloutNameRe.FindStringSubmatch(d.Name()); m != nil {
				byID[m[1]] = curr
			}

			return nil
		})
	}

	return byID
}

func readCodexHistoryBase(filePath string) (*codexHistoryBase, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	line, err := bufio.NewReaderSize(f, 256*1024).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	var rec struct {
		Payload struct {
			HistoryBase *codexHistoryBase `json:"history_base"`
		} `json:"payload"`
	}

	if json.Unmarshal(line, &rec) != nil {
		return nil, nil
	}

	return rec.Payload.HistoryBase, nil
}

func codexPartsOldestFirst(newest string, byID map[string]string) ([]codexPart, error) {
	info, err := os.Stat(newest)
	if err != nil {
		return nil, err
	}

	parts := []codexPart{{path: newest, end: info.Size()}}
	seen := map[string]bool{newest: true}

	for {
		base, err := readCodexHistoryBase(parts[len(parts)-1].path)
		if err != nil {
			return nil, err
		}

		if base == nil {
			slices.Reverse(parts)

			return parts, nil
		}

		earlier := byID[base.RolloutID]
		if earlier == "" || seen[earlier] {
			return nil, fmt.Errorf("find earlier part %s of %s", base.RolloutID, newest)
		}

		seen[earlier] = true
		parts = append(parts, codexPart{path: earlier, end: base.End})
	}
}

func parseCodexRollout(filePath string, byID map[string]string) (*codexRolloutState, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}

	st := &codexRolloutState{fallbackTS: UTCISO(info.ModTime().UTC()), firstLine: true}

	parts, partsErr := codexPartsOldestFirst(filePath, byID)
	if partsErr != nil {
		parts = []codexPart{{path: filePath, end: info.Size()}}
	}

	for _, part := range parts {
		if err := st.consumePart(part); err != nil {
			partsErr = err
		}
	}

	if partsErr != nil {
		st.messages = nil
		st.unreadable = "a part of this chat is missing or cannot be read"
	}

	return st, nil
}

func (st *codexRolloutState) firstTime() string {
	if len(st.messages) == 0 {
		return st.fallbackTS
	}

	return st.messages[0].CreatedAt
}

func (st *codexRolloutState) lastTime() string {
	if len(st.messages) == 0 {
		return st.fallbackTS
	}

	return st.messages[len(st.messages)-1].CreatedAt
}

func (st *codexRolloutState) consumePart(part codexPart) error {
	f, err := os.Open(part.path)
	if err != nil {
		return err
	}

	defer func() { _ = f.Close() }()

	reader := bufio.NewReaderSize(io.LimitReader(f, part.end), 256*1024)

	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		if len(lineBytes) > 0 {
			st.consumeLine(lineBytes)
		}

		if errors.Is(readErr, io.EOF) {
			return nil
		}

		if readErr != nil {
			return readErr
		}
	}
}

func (st *codexRolloutState) consumeLine(lineBytes []byte) {
	var rec struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
	}

	if json.Unmarshal(lineBytes, &rec) != nil || len(rec.Payload) == 0 {
		return
	}

	if st.firstLine {
		st.firstLine = false

		var meta struct {
			ForkedFromID string `json:"forked_from_id"`
		}

		if json.Unmarshal(rec.Payload, &meta) == nil {
			st.forkParent = meta.ForkedFromID
		}
	}

	switch rec.Type {
	case "session_meta":
		st.consumeSessionMeta(rec.Payload)
	case "turn_context":
		st.consumeTurnContext(rec.Payload)
	case "response_item":
		st.consumeResponseItem(rec.Timestamp, rec.Payload)
	}
}

func (st *codexRolloutState) consumeSessionMeta(payload json.RawMessage) {
	var p struct {
		ID           string `json:"id"`
		CWD          string `json:"cwd"`
		ForkedFromID string `json:"forked_from_id"`
	}

	if json.Unmarshal(payload, &p) != nil {
		return
	}

	if p.ID != "" {
		st.threadID = p.ID
	}

	if strings.TrimSpace(p.CWD) != "" {
		st.cwd = paths.PlainPath(p.CWD)
	}

	if p.ForkedFromID != "" && st.forkParent == "" {
		st.forkParent = p.ForkedFromID
	}
}

func (st *codexRolloutState) consumeTurnContext(payload json.RawMessage) {
	var p struct {
		CWD   string `json:"cwd"`
		Model string `json:"model"`
	}

	if json.Unmarshal(payload, &p) != nil {
		return
	}

	if st.cwd == "" && strings.TrimSpace(p.CWD) != "" {
		st.cwd = paths.PlainPath(p.CWD)
	}

	if strings.TrimSpace(p.Model) != "" {
		st.model = strings.TrimSpace(p.Model)
	}
}

func (st *codexRolloutState) consumeResponseItem(ts string, payload json.RawMessage) {
	var p struct {
		Type      string          `json:"type"`
		Name      string          `json:"name"`
		Arguments any             `json:"arguments"`
		Input     any             `json:"input"`
		Role      string          `json:"role"`
		ID        string          `json:"id"`
		Content   json.RawMessage `json:"content"`
	}

	if json.Unmarshal(payload, &p) != nil {
		return
	}

	if codexToolTypes[p.Type] {
		detail := ""
		if p.Arguments != nil {
			detail = fmt.Sprint(p.Arguments)
		} else if p.Input != nil {
			detail = fmt.Sprint(p.Input)
		}

		st.tools = append(st.tools, ToolNote(p.Name, detail))

		return
	}

	if p.Type != "message" || (p.Role != "user" && p.Role != "assistant") {
		return
	}

	text := extractCodexText(p.Content)
	if p.Role == "user" {
		text = cleanCodexUserText(text)
	}

	if text == "" || strings.HasPrefix(text, guardianPrefix) {
		return
	}

	if ts == "" {
		ts = st.fallbackTS
	}

	st.messages = append(st.messages, TranscriptMessage{
		Role: p.Role, Text: text, CreatedAt: ts, UUID: p.ID, Tools: st.tools,
	})
	st.tools = nil
}

func loadCodexStateMeta(ctx context.Context, stateDB string) (map[string]codexMeta, bool) {
	info, err := os.Stat(stateDB)
	if err != nil || info.IsDir() {
		return nil, false
	}

	db, err := sqlite.OpenRO(stateDB)
	if err != nil {
		return nil, false
	}

	defer func() { _ = db.Close() }()

	cols, err := sqlite.ColumnNames(ctx, db, "threads")
	if err != nil {
		return nil, false
	}

	colSet := make(map[string]bool, len(cols))
	for _, c := range cols {
		colSet[c] = true
	}

	if !colSet["id"] || !colSet["rollout_path"] || !colSet["cwd"] {
		return nil, false
	}

	rows, err := db.QueryContext(ctx, "SELECT * FROM threads")
	if err != nil {
		return nil, false
	}

	defer func() { _ = rows.Close() }()

	colNames, err := rows.Columns()
	if err != nil {
		return nil, false
	}

	meta := map[string]codexMeta{}

	for rows.Next() {
		if m, ok := scanCodexMetaRow(rows, colNames, colSet); ok {
			meta[m.id] = m
		}
	}

	return meta, true
}

func scanCodexMetaRow(rows *sql.Rows, colNames []string, colSet map[string]bool) (codexMeta, bool) {
	row, err := sqlite.ScanRowMap(rows, colNames)
	if err != nil {
		return codexMeta{}, false
	}

	if !isUserCodexRow(row, colSet) {
		return codexMeta{}, false
	}

	id := asStr(row["id"])
	if id == "" {
		return codexMeta{}, false
	}

	return codexMeta{
		id:          id,
		rolloutPath: asStr(row["rollout_path"]),
		cwd:         asStr(row["cwd"]),
		title:       asStr(row["title"]),
		name:        asStr(row["name"]),
		model:       asStr(row["model"]),
		createdAt:   firstNonNil(row["created_at_ms"], row["created_at"]),
		updatedAt:   firstNonNil(row["updated_at_ms"], row["updated_at"]),
		archived:    asBool(row["archived"]),
	}, true
}

func isUserCodexRow(row map[string]any, colSet map[string]bool) bool {
	if asStr(row["agent_path"]) != "" || asStr(row["attached_thread_parent_id"]) != "" {
		return false
	}

	if colSet["thread_source"] {
		if src := asStr(row["thread_source"]); src != "" && src != "user" {
			return false
		}
	} else if colSet["has_user_event"] && !asBool(row["has_user_event"]) {
		return false
	}

	title := strings.TrimSpace(firstNonEmpty(asStr(row["title"]), asStr(row["name"])))

	return !strings.HasPrefix(title, guardianPrefix)
}

func firstNonNil(a any, b any) any {
	if a != nil {
		return a
	}

	return b
}

func LoadCodexSessions(
	ctx context.Context,
	sessionsDir string,
	stateDB string,
	models config.ModelsConfig,
) []NormalizedSession {
	if models.CodexDefault == "" {
		models = config.DefaultModels()
	}

	names := loadCodexThreadNames(filepath.Join(filepath.Dir(sessionsDir), "session_index.jsonl"))
	if metaByID, hasDB := loadCodexStateMeta(ctx, stateDB); hasDB {
		return loadCodexFromDB(metaByID, indexCodexRollouts(sessionsDir), names, models)
	}

	return loadCodexFromRollouts(sessionsDir, names, models)
}

func loadCodexFromDB(
	metaByID map[string]codexMeta,
	byID map[string]string,
	names map[string]string,
	models config.ModelsConfig,
) []NormalizedSession {
	var sessions []NormalizedSession

	for _, id := range slices.Sorted(maps.Keys(metaByID)) {
		m := metaByID[id]

		st, err := parseCodexRollout(m.rolloutPath, byID)
		if err != nil {
			continue
		}

		messages := st.messages
		cwd := paths.PlainPath(firstNonEmpty(m.cwd, st.cwd))

		if cwd == "" || (len(messages) == 0 && st.unreadable == "") {
			continue
		}

		title := strings.TrimSpace(firstNonEmpty(m.name, names[id], m.title))
		if title == "" {
			title = firstUserMessageText(messages)
		}

		sessions = append(sessions, NormalizedSession{
			Driver:             "codex",
			ProviderInstanceID: "codex",
			NativeID:           id,
			CWD:                cwd,
			Title:              firstTitleLine(title),
			Model:              firstNonEmpty(m.model, st.model, models.CodexDefault),
			CreatedAt:          isoFromEpoch(m.createdAt, st.firstTime()),
			UpdatedAt:          isoFromEpoch(m.updatedAt, st.lastTime()),
			Messages:           messages,
			ForkedFromNativeID: st.forkParent,
			Archived:           m.archived,
			Unreadable:         st.unreadable,
		})
	}

	return sessions
}

func loadCodexFromRollouts(
	sessionsDir string,
	names map[string]string,
	models config.ModelsConfig,
) []NormalizedSession {
	var rollouts []string

	_ = filepath.WalkDir(sessionsDir, func(curr string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".jsonl") {
			rollouts = append(rollouts, curr)
		}

		return nil
	})

	sort.Strings(rollouts)
	slices.Reverse(rollouts)

	var sessions []NormalizedSession

	byID := indexCodexRollouts(sessionsDir)

	seen := map[string]bool{}

	for _, rollout := range rollouts {
		st, err := parseCodexRollout(rollout, byID)
		if err != nil || st.threadID == "" || seen[st.threadID] || st.cwd == "" {
			continue
		}

		if len(st.messages) == 0 && st.unreadable == "" {
			continue
		}

		title := strings.TrimSpace(names[st.threadID])
		if title == "" {
			title = firstUserMessageText(st.messages)
		}

		seen[st.threadID] = true
		sessions = append(sessions, NormalizedSession{
			Driver:             "codex",
			ProviderInstanceID: "codex",
			NativeID:           st.threadID,
			CWD:                st.cwd,
			Title:              firstTitleLine(title),
			Model:              firstNonEmpty(st.model, models.CodexDefault),
			CreatedAt:          st.firstTime(),
			UpdatedAt:          st.lastTime(),
			Messages:           st.messages,
			ForkedFromNativeID: st.forkParent,
			Unreadable:         st.unreadable,
		})
	}

	return sessions
}

func codexImportSources(p paths.Paths) map[string]string {
	raw := state.ReadJSONDict(filepath.Join(p.CodexHome, "external_agent_session_imports.json"))
	records, _ := raw["records"].([]any)
	out := map[string]string{}

	for _, item := range records {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}

		tid := asStr(m["imported_thread_id"])
		src := paths.PlainPath(asStr(m["source_path"]))

		if tid != "" && src != "" {
			out[tid] = src
		}
	}

	return out
}

func startCodexServer(ctx context.Context, command []string, env []string) (*codexServer, error) {
	args := append(append([]string{}, command[1:]...), "app-server")
	cmd := exec.CommandContext(ctx, command[0], args...)
	cmd.Env = env

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("codex stdin pipe: %w", err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start codex app-server: %w", err)
	}

	srv := &codexServer{
		cmd:     cmd,
		stdin:   stdin,
		replies: make(chan map[string]any, 64),
	}

	go func() {
		defer close(srv.replies)

		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)

		for scanner.Scan() {
			var msg map[string]any
			if json.Unmarshal(scanner.Bytes(), &msg) == nil && msg != nil {
				srv.replies <- msg
			}
		}
	}()

	return srv, nil
}

func (s *codexServer) send(msg map[string]any) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	_, err = s.stdin.Write(append(raw, '\n'))

	return err
}

func (s *codexServer) waitFor(matches func(map[string]any) bool) (map[string]any, error) {
	for i, msg := range s.waiting {
		if matches(msg) {
			s.waiting = append(s.waiting[:i], s.waiting[i+1:]...)

			return msg, nil
		}
	}

	timer := time.NewTimer(codexTimeout)
	defer timer.Stop()

	for {
		select {
		case msg, ok := <-s.replies:
			if !ok {
				return nil, fmt.Errorf("codex stopped before it answered")
			}

			if matches(msg) {
				return msg, nil
			}

			s.waiting = append(s.waiting, msg)
		case <-timer.C:
			return nil, fmt.Errorf("codex did not answer in time")
		}
	}
}

func (s *codexServer) call(method string, params map[string]any) (map[string]any, error) {
	s.nextID++
	wanted := s.nextID

	if err := s.send(map[string]any{"id": wanted, "method": method, "params": params}); err != nil {
		return nil, err
	}

	reply, err := s.waitFor(func(m map[string]any) bool {
		if id, ok := m["id"].(float64); ok {
			return int(id) == wanted
		}

		return false
	})
	if err != nil {
		return nil, err
	}

	if errObj, hasErr := reply["error"]; hasErr && errObj != nil {
		return nil, fmt.Errorf("codex refused %s: %v", method, errObj)
	}

	res, _ := reply["result"].(map[string]any)

	return res, nil
}

func (s *codexServer) close() {
	_ = s.stdin.Close()

	done := make(chan struct{})

	go func() {
		_ = s.cmd.Wait()

		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}

		<-done
	}
}

// Codex imports chats only from a Claude folder under the home folder, so it gets its own.
func WriteCodex(
	ctx context.Context,
	p paths.Paths,
	jobs []ShareJob,
	command []string,
	backup *state.RunBackup,
) ([]WriteResult, error) {
	home := filepath.Join(p.StateDir, "share", "codex-home")

	staged, err := stageCodexShareFiles(p, home, jobs)
	if err != nil {
		return nil, err
	}

	env := mergeEnv(os.Environ(), map[string]string{
		"CODEX_HOME": p.CodexHome, "HOME": home, "USERPROFILE": home,
	})

	server, err := startCodexServer(ctx, command, env)
	if err != nil {
		return nil, err
	}

	results, err := shareWithCodex(ctx, p, server, jobs, staged, backup)

	server.close()

	if err != nil {
		return nil, err
	}

	// A copy whose dates could not be corrected is tried again by the next share
	for i, result := range results {
		system.Progress(
			ctx, "Codex: %d of %d, dates of %s", i+1, len(jobs), jobs[i].Session.Title,
		)

		if result.Error == "" {
			_ = dateCodexCopy(ctx, p, result.CopyID, jobs[i].Texts, backup)
		}
	}

	return results, nil
}

func shareWithCodex(
	ctx context.Context,
	p paths.Paths,
	server *codexServer,
	jobs []ShareJob,
	staged []string,
	backup *state.RunBackup,
) ([]WriteResult, error) {
	if err := initCodexServer(server); err != nil {
		return nil, err
	}

	results := make([]WriteResult, len(jobs))
	files := map[string]ShareJob{}

	var order []string

	for i, job := range jobs {
		results[i] = prepareCodexCopy(p, server, job, backup)
		if results[i].Error == "" && staged[i] != "" {
			files[filepath.Base(staged[i])] = job
			order = append(order, staged[i])
		}
	}

	threads, refused, err := importCodexBatches(ctx, server, files, order)

	for i, job := range jobs {
		result := &results[i]
		if name := filepath.Base(staged[i]); result.Error == "" && staged[i] != "" {
			result.CopyID = threads[name]
			if result.CopyID == "" && err != nil {
				result.Error = err.Error()
			} else if result.CopyID == "" {
				result.Error = firstNonEmpty(
					refused[name], "Codex did not report the imported chat.",
				)
			}
		}

		if result.Error == "" {
			finishCodexCopy(server, result.CopyID, job)
		}
	}

	return results, nil
}

// Codex ignores an import into an archived chat, and it keeps the folder of a chat for good.
func prepareCodexCopy(
	p paths.Paths,
	server *codexServer,
	job ShareJob,
	backup *state.RunBackup,
) WriteResult {
	result := WriteResult{CopyID: job.CopyID}
	if job.CopyID == "" {
		return result
	}

	if job.CopyHidden {
		if _, err := server.call(
			"thread/unarchive", map[string]any{"threadId": job.CopyID},
		); err != nil {
			return WriteResult{Error: err.Error()}
		}
	}

	if job.Moved {
		if err := deleteCodexCopy(p, server, job.CopyID, backup); err != nil {
			return WriteResult{Error: err.Error()}
		}

		result.Deleted = true
	}

	return result
}

func finishCodexCopy(server *codexServer, copyID string, job ShareJob) {
	_, _ = server.call("thread/name/set", map[string]any{
		"threadId": copyID, "name": job.Session.Title,
	})

	if job.Session.Archived {
		_, _ = server.call("thread/archive", map[string]any{"threadId": copyID})
	}
}

func deleteCodexCopy(
	p paths.Paths,
	server *codexServer,
	copyID string,
	backup *state.RunBackup,
) error {
	pattern := filepath.Join(p.CodexSessions(), "*", "*", "*", "*"+copyID+"*.jsonl")
	histories, _ := filepath.Glob(pattern)

	for _, item := range histories {
		if err := backup.Save(item); err != nil {
			return err
		}
	}

	_, err := server.call("thread/delete", map[string]any{"threadId": copyID})

	return err
}

func stageCodexShareFiles(p paths.Paths, home string, jobs []ShareJob) ([]string, error) {
	priorSources := codexImportSources(p)
	staged := make([]string, len(jobs))

	for i, job := range jobs {
		// Codex has nothing to import when only the name, the dates, or the archive changed
		if job.SameText && !job.Moved {
			continue
		}

		sessionID, target := resolveCodexStagingPath(home, priorSources, job)

		content, err := ClaudeRecords(job, sessionID)
		if err != nil {
			return nil, err
		}

		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return nil, err
		}

		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			return nil, err
		}

		staged[i] = target
	}

	return staged, nil
}

func resolveCodexStagingPath(
	home string,
	priorSources map[string]string,
	job ShareJob,
) (string, string) {
	// Codex does not import a file again after its chat was deleted
	if job.Moved {
		job.CopyID = ""
	}

	if job.CopyID != "" {
		if existing, ok := priorSources[job.CopyID]; ok && isSubpath(existing, home) {
			sid := strings.TrimSuffix(filepath.Base(existing), filepath.Ext(existing))

			return sid, existing
		}
	}

	projects := filepath.Join(home, ".claude", "projects")
	sessionID := StableUUID("codex", job.Session.Driver, job.Session.NativeID)
	target := ClaudeProjectFile(projects, job.Session.CWD, sessionID)

	if job.CopyID == "" {
		if _, err := os.Stat(target); err == nil {
			sessionID = RandomUUID()
			target = ClaudeProjectFile(projects, job.Session.CWD, sessionID)
		}
	}

	return sessionID, target
}

func initCodexServer(server *codexServer) error {
	if _, err := server.call("initialize", map[string]any{
		"clientInfo": map[string]any{"name": "tether", "version": tether.Version},
	}); err != nil {
		return err
	}

	return server.send(map[string]any{"method": "initialized"})
}

func importCodexBatches(
	ctx context.Context,
	server *codexServer,
	files map[string]ShareJob,
	order []string,
) (map[string]string, map[string]string, error) {
	threads := map[string]string{}
	errorsMap := map[string]string{}

	for start := 0; start < len(order); start += codexBatchSize {
		end := min(start+codexBatchSize, len(order))
		batch := order[start:end]

		system.Progress(ctx, "Codex: importing chats %d to %d of %d", start+1, end, len(order))

		if err := importCodexBatch(server, files, batch, threads, errorsMap); err != nil {
			return nil, nil, err
		}
	}

	return threads, errorsMap, nil
}

func importCodexBatch(
	server *codexServer,
	files map[string]ShareJob,
	batch []string,
	threads map[string]string,
	errorsMap map[string]string,
) error {
	sessions := make([]map[string]any, 0, len(batch))
	now := time.Now()

	for _, item := range batch {
		_ = os.Chtimes(item, now, now)
		job := files[filepath.Base(item)]
		sessions = append(sessions, map[string]any{
			"path": item, "cwd": job.Session.CWD, "title": job.Session.Title,
		})
	}

	if _, err := server.call("externalAgentConfig/import", map[string]any{
		"source": "tether",
		"migrationItems": []map[string]any{{
			"itemType":    "SESSIONS",
			"description": "Chats shared by tether",
			"details":     map[string]any{"sessions": sessions},
		}},
	}); err != nil {
		return err
	}

	done, err := server.waitFor(func(m map[string]any) bool {
		return m["method"] == "externalAgentConfig/import/completed"
	})
	if err != nil {
		return err
	}

	collectCodexBatchResults(done, threads, errorsMap)

	return nil
}

func collectCodexBatchResults(
	done map[string]any,
	threads map[string]string,
	errorsMap map[string]string,
) {
	params, _ := done["params"].(map[string]any)
	itemResults, _ := params["itemTypeResults"].([]any)

	for _, rawRes := range itemResults {
		res, ok := rawRes.(map[string]any)
		if !ok {
			continue
		}

		collectCodexItemEntries(res, threads, errorsMap)
	}
}

func collectCodexItemEntries(
	res map[string]any,
	threads map[string]string,
	errorsMap map[string]string,
) {
	if successes, ok := res["successes"].([]any); ok {
		for _, rawSuc := range successes {
			if suc, ok := rawSuc.(map[string]any); ok {
				threads[filepath.Base(asStr(suc["source"]))] = asStr(suc["target"])
			}
		}
	}

	failures, ok := res["failures"].([]any)
	if !ok {
		return
	}

	for _, rawFail := range failures {
		fail, ok := rawFail.(map[string]any)
		if !ok {
			continue
		}

		if name := filepath.Base(asStr(fail["source"])); name != "" {
			errorsMap[name] = firstNonEmpty(
				asStr(fail["message"]), "Codex could not import the chat.",
			)
		}
	}
}

func isSubpath(child string, parent string) bool {
	rel, err := filepath.Rel(parent, child)

	return err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}

func mergeEnv(base []string, overrides map[string]string) []string {
	merged := make([]string, 0, len(base)+len(overrides))
	seen := map[string]bool{}

	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}

		if val, replaced := overrides[key]; replaced {
			merged = append(merged, key+"="+val)
			seen[key] = true
		} else {
			merged = append(merged, entry)
		}
	}

	for k, v := range overrides {
		if !seen[k] {
			merged = append(merged, k+"="+v)
		}
	}

	return merged
}
