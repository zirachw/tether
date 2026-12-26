package harnesses

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

type AntigravitySummary struct {
	ConversationID   string
	Title            string
	StepCount        int
	LastModifiedTime string
	WorkspaceURIs    []string
	AppDataDir       string
	RootDir          string
	RawRow           map[string]any
}

type AntigravitySyncAction struct {
	ConversationID string
	SourceRoot     string
	TargetRoot     string
	Title          string
	StepCount      int
	Kind           string
	Conflict       bool
}

type agySnapshot struct {
	StepCount        int    `json:"step_count"`
	LastModifiedTime string `json:"last_modified_time"`
}

const (
	agyManifestFile   = "antigravity-sync.json"
	probeWorkspaceKey = "t3-antigravity-setup-"
)

var (
	userRequestBlockRe = regexp.MustCompile(`(?s)<USER_REQUEST>\s*(.*?)\s*</USER_REQUEST>`)
	safeIdentRe        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	subsecRe           = regexp.MustCompile(`(\.\d{6})\d+`)
)

func (a AntigravitySyncAction) Key() string {
	return fmt.Sprintf("agy:%s:%s:%s", a.Kind, a.ConversationID, filepath.Base(a.TargetRoot))
}

func normalizeAgyTimestamp(raw string, fallback string) string {
	text := strings.TrimSpace(raw)
	if text == "" || strings.HasPrefix(text, "0001-01-01") {
		return fallback
	}

	cleaned := strings.ReplaceAll(text, " ", "T")
	cleaned = subsecRe.ReplaceAllString(cleaned, "$1")
	parsed := ParseISO(cleaned, time.Time{})

	if parsed.IsZero() {
		return fallback
	}

	return UTCISO(parsed)
}

func parseWorkspaceURIs(raw string) []string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil
	}

	var uris []string
	if strings.HasPrefix(text, "[") {
		if err := json.Unmarshal([]byte(text), &uris); err != nil {
			uris = []string{text}
		}
	} else {
		uris = []string{text}
	}

	var out []string

	for _, uri := range uris {
		if converted := paths.URIToPath(uri); converted != "" {
			out = append(out, converted)
		}
	}

	return out
}

func isSyntheticProbe(s AntigravitySummary) bool {
	if s.StepCount == 0 {
		if strings.HasPrefix(s.LastModifiedTime, "0001-01-01") {
			return true
		}

		for _, ws := range s.WorkspaceURIs {
			if strings.Contains(ws, probeWorkspaceKey) {
				return true
			}
		}
	}

	return false
}

func ReadAntigravitySummaries(ctx context.Context, rootDir string) []AntigravitySummary {
	dbPath := filepath.Join(rootDir, "conversation_summaries.db")
	if info, err := os.Stat(dbPath); err != nil || info.IsDir() {
		return nil
	}

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		return nil
	}

	defer func() { _ = db.Close() }()

	tables, err := sqlite.TableNames(ctx, db)
	if err != nil || !tables["conversation_summaries"] {
		return nil
	}

	rows, err := db.QueryContext(ctx, "SELECT * FROM conversation_summaries")
	if err != nil {
		return nil
	}

	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return nil
	}

	var summaries []AntigravitySummary

	for rows.Next() {
		if summary, ok := scanAntigravitySummary(rows, cols, rootDir); ok {
			summaries = append(summaries, summary)
		}
	}

	return summaries
}

func scanAntigravitySummary(
	rows *sql.Rows,
	cols []string,
	rootDir string,
) (AntigravitySummary, bool) {
	data, err := sqlite.ScanRowMap(rows, cols)
	if err != nil {
		return AntigravitySummary{}, false
	}

	stepCount := 0
	if v, ok := data["step_count"].(int64); ok {
		stepCount = int(v)
	}

	summary := AntigravitySummary{
		ConversationID:   asStr(data["conversation_id"]),
		Title:            strings.TrimSpace(asStr(data["title"])),
		StepCount:        stepCount,
		LastModifiedTime: asStr(data["last_modified_time"]),
		WorkspaceURIs:    parseWorkspaceURIs(asStr(data["workspace_uris"])),
		AppDataDir:       firstNonEmpty(asStr(data["app_data_dir"]), filepath.Base(rootDir)),
		RootDir:          rootDir,
		RawRow:           data,
	}

	if summary.ConversationID == "" || isSyntheticProbe(summary) {
		return AntigravitySummary{}, false
	}

	return summary, true
}

func parseBrainTranscript(filePath string) (string, []TranscriptMessage) {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return "", nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return "", nil
	}

	defer func() { _ = f.Close() }()

	fallbackTS := UTCISO(info.ModTime().UTC())
	reader := bufio.NewReaderSize(f, 128*1024)

	var (
		model    string
		messages []TranscriptMessage
		tools    []string
	)

	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		if len(lineBytes) > 0 {
			model, messages, tools = applyBrainLine(lineBytes, fallbackTS, model, messages, tools)
		}

		if readErr != nil {
			break
		}
	}

	return model, messages
}

func applyBrainLine(
	lineBytes []byte,
	fallbackTS string,
	model string,
	messages []TranscriptMessage,
	tools []string,
) (string, []TranscriptMessage, []string) {
	var rec struct {
		Type      string `json:"type"`
		CreatedAt string `json:"created_at"`
		StepIndex *int   `json:"step_index"`
		Content   string `json:"content"`
		Response  string `json:"response"`
		Model     string `json:"model"`
		ToolCalls []struct {
			Name string         `json:"name"`
			Args map[string]any `json:"args"`
		} `json:"tool_calls"`
	}

	if json.Unmarshal(lineBytes, &rec) != nil {
		return model, messages, tools
	}

	ts := normalizeAgyTimestamp(rec.CreatedAt, fallbackTS)
	stepID := ""

	if rec.StepIndex != nil {
		stepID = fmt.Sprintf("step:%d", *rec.StepIndex)
	}

	switch rec.Type {
	case "USER_INPUT":
		text := strings.TrimSpace(rec.Content)
		if m := userRequestBlockRe.FindStringSubmatch(text); m != nil {
			text = strings.TrimSpace(m[1])
		}

		if text != "" {
			messages = append(messages, TranscriptMessage{
				Role: "user", Text: text, CreatedAt: ts, UUID: stepID, Tools: tools,
			})
			tools = nil
		}
	case "PLANNER_RESPONSE":
		if strings.TrimSpace(rec.Model) != "" {
			model = strings.TrimSpace(rec.Model)
		}

		text := strings.TrimSpace(firstNonEmpty(rec.Response, rec.Content))
		if text != "" {
			messages = append(messages, TranscriptMessage{
				Role: "assistant", Text: text, CreatedAt: ts, UUID: stepID, Tools: tools,
			})
			tools = nil
		}

		for _, call := range rec.ToolCalls {
			tools = append(tools, ToolNote(call.Name, firstBrainToolArg(call.Args)))
		}
	}

	return model, messages, tools
}

func firstBrainToolArg(args map[string]any) string {
	for _, k := range slices.Sorted(maps.Keys(args)) {
		if v := args[k]; k != "toolSummary" && v != nil {
			return strings.Trim(fmt.Sprint(v), `"`)
		}
	}

	return ""
}

func LoadAntigravitySessions(
	ctx context.Context,
	roots []string,
	models config.ModelsConfig,
) []NormalizedSession {
	if models.AntigravityDefault == "" {
		models = config.DefaultModels()
	}

	list := newestAgySummaries(ctx, roots)

	var sessions []NormalizedSession

	for _, summary := range list {
		if session, ok := buildAgySession(ctx, summary, models); ok {
			sessions = append(sessions, session)
		}
	}

	return sessions
}

func newestAgySummaries(ctx context.Context, roots []string) []AntigravitySummary {
	byID := map[string]AntigravitySummary{}

	for _, root := range roots {
		for _, summary := range ReadAntigravitySummaries(ctx, root) {
			prev, ok := byID[summary.ConversationID]
			if !ok || summary.StepCount > prev.StepCount ||
				(summary.StepCount == prev.StepCount &&
					summary.LastModifiedTime > prev.LastModifiedTime) {
				byID[summary.ConversationID] = summary
			}
		}
	}

	list := make([]AntigravitySummary, 0, len(byID))
	for _, s := range byID {
		list = append(list, s)
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].LastModifiedTime < list[j].LastModifiedTime
	})

	return list
}

func buildAgySession(
	ctx context.Context,
	summary AntigravitySummary,
	models config.ModelsConfig,
) (NormalizedSession, bool) {
	if len(summary.WorkspaceURIs) == 0 {
		return NormalizedSession{}, false
	}

	transcript := filepath.Join(
		summary.RootDir, "brain", summary.ConversationID,
		".system_generated", "logs", "transcript.jsonl",
	)

	model, messages := parseBrainTranscript(transcript)

	messages = withCopiedAgySteps(ctx, summary, messages)
	if len(messages) == 0 {
		return NormalizedSession{}, false
	}

	title := summary.Title
	if title == "" {
		title = firstTitleLine(messages[0].Text)
	}

	lastTS := messages[len(messages)-1].CreatedAt

	return NormalizedSession{
		Driver:             "antigravity",
		ProviderInstanceID: "antigravity",
		NativeID:           summary.ConversationID,
		CWD:                summary.WorkspaceURIs[0],
		Title:              title,
		Model:              firstNonEmpty(model, models.AntigravityDefault),
		CreatedAt:          messages[0].CreatedAt,
		UpdatedAt:          normalizeAgyTimestamp(summary.LastModifiedTime, lastTS),
		Messages:           messages,
	}, true
}

func upsertAgySummary(ctx context.Context, targetRoot string, summary AntigravitySummary) error {
	dbPath := filepath.Join(targetRoot, "conversation_summaries.db")
	if _, err := os.Stat(dbPath); err != nil {
		return nil
	}

	db, err := sqlite.OpenRW(dbPath)
	if err != nil {
		return err
	}

	defer func() { _ = db.Close() }()

	cols, err := sqlite.ColumnNames(ctx, db, "conversation_summaries")
	if err != nil {
		return err
	}

	stmt, args := buildAgyUpsertSQL(cols, summary.RawRow, filepath.Base(targetRoot))
	if stmt == "" {
		return nil
	}

	_, err = db.ExecContext(ctx, stmt, args...)

	return err
}

func buildAgyUpsertSQL(
	cols []string,
	rawRow map[string]any,
	appDataDir string,
) (string, []any) {
	var (
		quotedCols, placeholders, updates []string
		args                              []any
	)

	for _, col := range cols {
		if !safeIdentRe.MatchString(col) {
			continue
		}

		val, ok := rawRow[col]
		if col == "app_data_dir" {
			val, ok = appDataDir, true
		}

		if !ok {
			continue
		}

		quotedCols = append(quotedCols, `"`+col+`"`)
		placeholders = append(placeholders, "?")
		args = append(args, val)

		if col != "conversation_id" {
			updates = append(updates, fmt.Sprintf(`"%s" = excluded."%s"`, col, col))
		}
	}

	if len(quotedCols) == 0 {
		return "", nil
	}

	stmt := fmt.Sprintf(
		"INSERT INTO conversation_summaries (%s) VALUES (%s)"+
			" ON CONFLICT(conversation_id) DO UPDATE SET %s",
		strings.Join(quotedCols, ", "),
		strings.Join(placeholders, ", "),
		strings.Join(updates, ", "),
	)

	return stmt, args
}

func deleteAgyConversation(ctx context.Context, targetRoot string, cid string) error {
	dbPath := filepath.Join(targetRoot, "conversation_summaries.db")
	if _, err := os.Stat(dbPath); err == nil {
		if db, err := sqlite.OpenRW(dbPath); err == nil {
			q := "DELETE FROM conversation_summaries WHERE conversation_id = ?"
			_, _ = db.ExecContext(ctx, q, cid)
			_ = db.Close()
		}
	}

	for _, suffix := range []string{".db", ".db-wal", ".db-shm", ".meta"} {
		_ = os.Remove(filepath.Join(targetRoot, "conversations", cid+suffix))
	}

	return os.RemoveAll(filepath.Join(targetRoot, "brain", cid))
}

func SyncAntigravityRoots(
	ctx context.Context,
	roots []string,
	backupRoot string,
	preview bool,
	stateDir string,
	approvedKeys map[string]bool,
) ([]AntigravitySyncAction, error) {
	validRoots := filterValidAgyRoots(roots)
	if len(validRoots) < 2 {
		return nil, nil
	}

	perRoot, winners := collectAgyWinners(ctx, validRoots)
	prevManifest := loadAgyManifest(stateDir)
	nextManifest := map[string]agySnapshot{}
	backedUp := map[string]bool{}

	var actions []AntigravitySyncAction

	for _, cid := range slices.Sorted(maps.Keys(winners)) {
		got, err := syncOneAgyConversation(
			ctx, cid, validRoots, perRoot, winners[cid], prevManifest, nextManifest,
			backupRoot, backedUp, preview, approvedKeys,
		)
		actions = append(actions, got...)

		if err != nil {
			return actions, err
		}
	}

	if !preview && stateDir != "" {
		dst := filepath.Join(stateDir, agyManifestFile)
		if err := state.WriteJSONFile(dst, nextManifest); err != nil {
			return actions, err
		}
	}

	return actions, nil
}

func filterValidAgyRoots(roots []string) []string {
	var valid []string

	for _, root := range roots {
		if state.IsFile(filepath.Join(root, "conversation_summaries.db")) {
			valid = append(valid, root)
		}
	}

	return valid
}

func collectAgyWinners(
	ctx context.Context,
	validRoots []string,
) (map[string]map[string]AntigravitySummary, map[string]AntigravitySummary) {
	perRoot := make(map[string]map[string]AntigravitySummary, len(validRoots))
	winners := map[string]AntigravitySummary{}

	for _, root := range validRoots {
		m := map[string]AntigravitySummary{}
		for _, s := range ReadAntigravitySummaries(ctx, root) {
			m[s.ConversationID] = s
			hasDB := state.IsFile(filepath.Join(root, "conversations", s.ConversationID+".db"))
			prev, ok := winners[s.ConversationID]

			if !ok {
				winners[s.ConversationID] = s

				continue
			}

			prevDB := filepath.Join(prev.RootDir, "conversations", s.ConversationID+".db")
			prevHasDB := state.IsFile(prevDB)

			if agyRankGreater(
				hasDB, s.StepCount, s.LastModifiedTime,
				prevHasDB, prev.StepCount, prev.LastModifiedTime,
			) {
				winners[s.ConversationID] = s
			}
		}

		perRoot[root] = m
	}

	return perRoot, winners
}

func loadAgyManifest(stateDir string) map[string]agySnapshot {
	manifest := map[string]agySnapshot{}
	if stateDir != "" {
		_ = state.ReadJSONFile(filepath.Join(stateDir, agyManifestFile), &manifest)
	}

	return manifest
}

func backupAgyRootOnce(
	ctx context.Context,
	targetRoot string,
	backupRoot string,
	backedUp map[string]bool,
) error {
	if backedUp[targetRoot] {
		return nil
	}

	_, err := sqlite.BackupTimestamped(
		ctx,
		filepath.Join(targetRoot, "conversation_summaries.db"),
		backupRoot,
		"agy-"+filepath.Base(targetRoot),
	)
	if err != nil {
		return err
	}

	backedUp[targetRoot] = true

	return nil
}

func syncOneAgyConversation(
	ctx context.Context,
	cid string,
	validRoots []string,
	perRoot map[string]map[string]AntigravitySummary,
	winner AntigravitySummary,
	prevManifest map[string]agySnapshot,
	nextManifest map[string]agySnapshot,
	backupRoot string,
	backedUp map[string]bool,
	preview bool,
	approvedKeys map[string]bool,
) ([]AntigravitySyncAction, error) {
	missingRoots := missingAgyRoots(validRoots, perRoot, cid)
	prevSnap, wasSynced := prevManifest[cid]
	winnerSnap := agySnapshot{
		StepCount:        winner.StepCount,
		LastModifiedTime: winner.LastModifiedTime,
	}

	if wasSynced && len(missingRoots) > 0 && !agySnapGreater(winnerSnap, prevSnap) {
		return propagateAgyDelete(
			ctx, cid, validRoots, perRoot, winner, missingRoots[0],
			prevSnap, nextManifest, backupRoot, backedUp, preview, approvedKeys,
		)
	}

	srcDB := filepath.Join(winner.RootDir, "conversations", cid+".db")
	nextManifest[cid] = winnerSnap

	if !state.IsFile(srcDB) {
		return nil, nil
	}

	return propagateAgyCopy(
		ctx, cid, validRoots, perRoot, winner, winnerSnap, missingRoots,
		wasSynced && len(missingRoots) > 0, backupRoot, backedUp, preview, approvedKeys,
	)
}

func missingAgyRoots(
	validRoots []string,
	perRoot map[string]map[string]AntigravitySummary,
	cid string,
) []string {
	var missing []string

	for _, root := range validRoots {
		if _, ok := perRoot[root][cid]; !ok {
			missing = append(missing, root)
		}
	}

	return missing
}

func propagateAgyDelete(
	ctx context.Context,
	cid string,
	validRoots []string,
	perRoot map[string]map[string]AntigravitySummary,
	winner AntigravitySummary,
	sourceRoot string,
	prevSnap agySnapshot,
	nextManifest map[string]agySnapshot,
	backupRoot string,
	backedUp map[string]bool,
	preview bool,
	approvedKeys map[string]bool,
) ([]AntigravitySyncAction, error) {
	var actions []AntigravitySyncAction

	allDeleted := true

	for _, targetRoot := range validRoots {
		if _, ok := perRoot[targetRoot][cid]; !ok {
			continue
		}

		action := AntigravitySyncAction{
			ConversationID: cid,
			SourceRoot:     sourceRoot,
			TargetRoot:     targetRoot,
			Title:          firstNonEmpty(winner.Title, cid),
			StepCount:      winner.StepCount,
			Kind:           "delete",
		}
		actions = append(actions, action)

		if preview || (approvedKeys != nil && !approvedKeys[action.Key()]) {
			allDeleted = false

			continue
		}

		if err := backupAgyRootOnce(ctx, targetRoot, backupRoot, backedUp); err != nil {
			return actions, err
		}

		if err := deleteAgyConversation(ctx, targetRoot, cid); err != nil {
			return actions, err
		}
	}

	if !allDeleted {
		nextManifest[cid] = prevSnap
	}

	return actions, nil
}

func propagateAgyCopy(
	ctx context.Context,
	cid string,
	validRoots []string,
	perRoot map[string]map[string]AntigravitySummary,
	winner AntigravitySummary,
	winnerSnap agySnapshot,
	missingRoots []string,
	isResurrect bool,
	backupRoot string,
	backedUp map[string]bool,
	preview bool,
	approvedKeys map[string]bool,
) ([]AntigravitySyncAction, error) {
	missingSet := map[string]bool{}
	for _, r := range missingRoots {
		missingSet[r] = true
	}

	var actions []AntigravitySyncAction

	for _, targetRoot := range validRoots {
		if targetRoot == winner.RootDir {
			continue
		}

		action, ok := buildAgyCopyAction(
			cid, targetRoot, winner, winnerSnap, perRoot[targetRoot], missingSet, isResurrect,
		)
		if !ok {
			continue
		}

		actions = append(actions, action)
		if preview || (approvedKeys != nil && !approvedKeys[action.Key()]) {
			continue
		}

		if err := backupAgyRootOnce(ctx, targetRoot, backupRoot, backedUp); err != nil {
			return actions, err
		}

		dstDB := filepath.Join(targetRoot, "conversations", cid+".db")
		if err := copyAgyFilesAndSummary(ctx, cid, winner, targetRoot, dstDB); err != nil {
			return actions, err
		}
	}

	return actions, nil
}

func buildAgyCopyAction(
	cid string,
	targetRoot string,
	winner AntigravitySummary,
	winnerSnap agySnapshot,
	targetMap map[string]AntigravitySummary,
	missingSet map[string]bool,
	isResurrect bool,
) (AntigravitySyncAction, bool) {
	existing, hasExisting := targetMap[cid]
	dstDB := filepath.Join(targetRoot, "conversations", cid+".db")
	existingSnap := agySnapshot{
		StepCount:        existing.StepCount,
		LastModifiedTime: existing.LastModifiedTime,
	}

	if hasExisting && state.IsFile(dstDB) && !agySnapGreater(winnerSnap, existingSnap) {
		return AntigravitySyncAction{}, false
	}

	kind := "copy"
	conflict := false

	if isResurrect && missingSet[targetRoot] {
		kind = "resurrect"
		conflict = true
	}

	return AntigravitySyncAction{
		ConversationID: cid,
		SourceRoot:     winner.RootDir,
		TargetRoot:     targetRoot,
		Title:          firstNonEmpty(winner.Title, cid),
		StepCount:      winner.StepCount,
		Kind:           kind,
		Conflict:       conflict,
	}, true
}

func copyAgyFilesAndSummary(
	ctx context.Context,
	cid string,
	winner AntigravitySummary,
	targetRoot string,
	dstDB string,
) error {
	srcDB := filepath.Join(winner.RootDir, "conversations", cid+".db")
	if err := sqlite.BackupTo(ctx, srcDB, dstDB); err != nil {
		return err
	}

	if filepath.Base(targetRoot) == "antigravity-acp" && len(winner.WorkspaceURIs) > 0 {
		metaPath := filepath.Join(targetRoot, "conversations", cid+".meta")
		_ = state.WriteJSONFile(metaPath, map[string]string{"cwd": winner.WorkspaceURIs[0]})
	}

	srcBrain := filepath.Join(winner.RootDir, "brain", cid)
	if info, err := os.Stat(srcBrain); err == nil && info.IsDir() {
		_ = state.CopyDir(srcBrain, filepath.Join(targetRoot, "brain", cid), nil)
	}

	return upsertAgySummary(ctx, targetRoot, winner)
}

func SyncAntigravity(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	preview bool,
	approvedKeys map[string]bool,
) ([]AntigravitySyncAction, error) {
	roots := append([]string{p.AntigravityData()}, p.AntigravityExtraRoots...)
	roots = append(roots, p.T3AntigravityACPDirs()...)

	var active []string

	for _, root := range roots {
		if state.IsFile(filepath.Join(root, "conversation_summaries.db")) {
			active = append(active, root)
		}
	}

	if len(active) < 2 {
		return nil, nil
	}

	if !preview {
		findT3 := func() []int { return system.T3PIDs(ctx, sys, p.T3Userdata) }
		if err := system.EnsureClosed(ctx, sys, "T3 Code", findT3, nil); err != nil {
			return nil, err
		}

		findAgy := func() []int { return sys.MatchingPIDs(ctx, sys.AntigravityProcessNames()) }
		if err := system.EnsureClosed(ctx, sys, "Antigravity", findAgy, nil); err != nil {
			return nil, err
		}
	}

	actions, err := SyncAntigravityRoots(
		ctx, active, p.BackupsDir(), preview, p.StateDir, approvedKeys,
	)
	if err != nil {
		return actions, err
	}

	if !preview {
		keep := config.Load(p.TetherConfig()).Sync.BackupKeep
		seenNames := map[string]bool{}

		for _, root := range active {
			name := filepath.Base(root)
			if !seenNames[name] {
				seenNames[name] = true
				_ = state.PruneBackups(p.BackupsDir(), "agy-"+name, keep)
			}
		}
	}

	return actions, nil
}

func agyRankGreater(aDB bool, aSteps int, aMod string, bDB bool, bSteps int, bMod string) bool {
	if aDB != bDB {
		return aDB
	}

	if aSteps != bSteps {
		return aSteps > bSteps
	}

	return aMod > bMod
}

func agySnapGreater(a agySnapshot, b agySnapshot) bool {
	if a.StepCount != b.StepCount {
		return a.StepCount > b.StepCount
	}

	return a.LastModifiedTime > b.LastModifiedTime
}
