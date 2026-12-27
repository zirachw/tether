package t3code

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

type Action struct {
	Kind          string
	Driver        string
	ThreadID      string
	NativeID      string
	ProjectID     string
	Title         string
	AddedMessages int
	Conflict      bool
}

type SyncOptions struct {
	Preview         bool
	MatchSubfolders bool
	WithArchived    bool
	BackupKeep      int
	ApprovedKeys    map[string]bool
	Prompt          system.PromptFunc
}

type syncContext struct {
	db              *sql.DB
	projects        []projectRow
	existing        map[threadKey]activeThreadRef
	deleted         map[threadKey]deletedThreadRef
	systemName      string
	dryRun          bool
	matchSubfolders bool
	withArchived    bool
	approvedKeys    map[string]bool
}

// Each backup holds the whole database, which can take hundreds of megabytes
const maxBackups = 2

func (a Action) Key() string {
	return fmt.Sprintf("t3:%s:%s:%s", a.Kind, a.Driver, a.NativeID)
}

func LoadSeen(stateDir string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	if stateDir == "" {
		return out
	}

	raw, err := os.ReadFile(filepath.Join(stateDir, seenFile))
	if err != nil {
		return out
	}

	var parsed map[string]map[string][]string
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed == nil {
		return out
	}

	return parsed
}

func ParentsFirst(sessions []harnesses.NormalizedSession) []harnesses.NormalizedSession {
	waiting := make(map[threadKey]harnesses.NormalizedSession, len(sessions))
	for _, s := range sessions {
		waiting[threadKey{driver: s.Driver, nativeID: s.NativeID}] = s
	}

	ordered := make([]harnesses.NormalizedSession, 0, len(sessions))
	for _, s := range sessions {
		var line []harnesses.NormalizedSession

		currKey := threadKey{driver: s.Driver, nativeID: s.NativeID}

		for {
			item, ok := waiting[currKey]
			if !ok {
				break
			}

			delete(waiting, currKey)

			line = append(line, item)
			currKey = parentKey(item)
		}

		for i := len(line) - 1; i >= 0; i-- {
			ordered = append(ordered, line[i])
		}
	}

	return ordered
}

func parentKey(session harnesses.NormalizedSession) threadKey {
	driver := session.ForkedFromDriver
	if driver == "" {
		driver = session.Driver
	}

	return threadKey{driver: driver, nativeID: session.ForkedFromNativeID}
}

func SyncWithBackup(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	sessions []harnesses.NormalizedSession,
	opts SyncOptions,
) ([]Action, error) {
	if _, err := os.Stat(p.T3DB()); err != nil {
		return nil, nil
	}

	if !opts.Preview {
		findPIDs := func() []int { return system.T3PIDs(ctx, sys, p.T3Userdata) }
		if err := system.EnsureClosed(ctx, sys, "T3 Code", findPIDs, opts.Prompt); err != nil {
			return nil, err
		}

		if _, err := sqlite.BackupTimestamped(ctx, p.T3DB(), p.T3Backups(), "statev2"); err != nil {
			return nil, fmt.Errorf("backup t3 sqlite: %w", err)
		}

		_ = state.PruneBackups(p.T3Backups(), "statev2", min(opts.BackupKeep, maxBackups))
	}

	return syncSessionsToDB(ctx, p, sessions, opts)
}

func syncSessionsToDB(
	ctx context.Context,
	p paths.Paths,
	sessions []harnesses.NormalizedSession,
	opts SyncOptions,
) ([]Action, error) {
	db, err := openT3DB(p.T3DB(), opts.Preview)
	if err != nil {
		return nil, err
	}

	defer func() { _ = db.Close() }()

	sc, err := newSyncContext(ctx, db, p.SystemName, opts)
	if err != nil {
		return nil, err
	}

	seen := LoadSeen(p.StateDir)

	actions, err := sc.archiveRemoved(ctx, sessions, seen)
	if err != nil {
		return nil, err
	}

	written := 0

	for _, session := range ParentsFirst(sessions) {
		act, err := sc.syncSession(ctx, session)
		if err != nil {
			return nil, err
		}

		if act == nil {
			continue
		}

		actions = append(actions, *act)

		if sc.shouldApply(act.Key()) {
			written++
			system.Progress(ctx, "T3 Code: %d done, %s", written, act.Title)
		}
	}

	if !opts.Preview {
		if _, err := projectUnprojectedEvents(ctx, db); err != nil {
			return nil, err
		}

		if err := saveSeen(p.StateDir, seen, sessions, sc.existing); err != nil {
			return nil, err
		}
	}

	return actions, nil
}

func openT3DB(dbPath string, dryRun bool) (*sql.DB, error) {
	if dryRun {
		return sqlite.OpenRO(dbPath)
	}

	return sqlite.OpenRW(dbPath)
}

func newSyncContext(
	ctx context.Context,
	db *sql.DB,
	systemName string,
	opts SyncOptions,
) (*syncContext, error) {
	projects, err := loadProjects(ctx, db, systemName)
	if err != nil {
		return nil, err
	}

	existingMap, deletedMap, err := loadExistingThreads(ctx, db)
	if err != nil {
		return nil, err
	}

	return &syncContext{
		db:              db,
		projects:        projects,
		existing:        existingMap,
		deleted:         deletedMap,
		systemName:      systemName,
		dryRun:          opts.Preview,
		matchSubfolders: opts.MatchSubfolders,
		withArchived:    opts.WithArchived,
		approvedKeys:    opts.ApprovedKeys,
	}, nil
}

func (sc *syncContext) archiveRemoved(
	ctx context.Context,
	sessions []harnesses.NormalizedSession,
	seen map[string]map[string][]string,
) ([]Action, error) {
	present := map[threadKey]bool{}
	drivers := map[string]bool{}

	for _, item := range sessions {
		drivers[item.Driver] = true
		present[threadKey{driver: item.Driver, nativeID: item.NativeID}] = true

		for _, pid := range item.PriorNativeIDs {
			present[threadKey{driver: item.Driver, nativeID: pid}] = true
		}
	}

	liveThreads := map[string]bool{}

	for key, ref := range sc.existing {
		if present[key] {
			liveThreads[ref.threadID] = true
		}
	}

	var actions []Action

	for driver, chats := range seen {
		// A harness that returns no session at all is unreadable rather than emptied
		if !drivers[driver] {
			continue
		}

		for nativeID := range chats {
			key := threadKey{driver: driver, nativeID: nativeID}
			ref, ok := sc.existing[key]

			if present[key] || !ok || ref.archivedAt != "" || liveThreads[ref.threadID] {
				continue
			}

			title := queryThreadTitle(ctx, sc.db, ref.threadID, nativeID)
			act := Action{
				Kind:      "archive",
				Driver:    driver,
				ThreadID:  ref.threadID,
				NativeID:  nativeID,
				ProjectID: ref.projectID,
				Title:     title,
			}
			actions = append(actions, act)

			if sc.shouldApply(act.Key()) {
				now := harnesses.UTCISO(time.Now().UTC())
				if err := setThreadLifecycle(ctx, sc.db, ref.threadID, now, false); err != nil {
					return nil, err
				}
			}
		}
	}

	return actions, nil
}

func (sc *syncContext) syncSession(
	ctx context.Context,
	session harnesses.NormalizedSession,
) (*Action, error) {
	if session.Unreadable != "" {
		return nil, nil
	}

	allIDs := append([]string{session.NativeID}, session.PriorNativeIDs...)

	for _, cid := range allIDs {
		if delRef, ok := sc.deleted[threadKey{driver: session.Driver, nativeID: cid}]; ok {
			return sc.handleDeleted(ctx, session, delRef)
		}
	}

	for _, cid := range allIDs {
		if ref, ok := sc.existing[threadKey{driver: session.Driver, nativeID: cid}]; ok {
			return sc.handleExisting(ctx, session, cid, ref)
		}
	}

	return sc.handleNew(ctx, session)
}

func (sc *syncContext) handleDeleted(
	ctx context.Context,
	session harnesses.NormalizedSession,
	ref deletedThreadRef,
) (*Action, error) {
	existingMsgs, maxOrd, err := loadThreadMessagesAndOrdinal(ctx, sc.db, ref.threadID)
	if err != nil {
		return nil, err
	}

	missing := findMissingMessages(existingMsgs, session.Messages)
	// Revive soft-deleted T3 threads only when the source continued with new turns
	if len(missing) == 0 || session.Archived {
		return nil, nil
	}

	act := Action{
		Kind:          "resurrect",
		Driver:        session.Driver,
		ThreadID:      ref.threadID,
		NativeID:      session.NativeID,
		ProjectID:     ref.projectID,
		Title:         session.Title,
		AddedMessages: len(missing),
		Conflict:      true,
	}

	if sc.shouldApply(act.Key()) {
		if err := setThreadLifecycle(ctx, sc.db, ref.threadID, nil, true); err != nil {
			return nil, err
		}

		if err := appendMissingTurns(
			ctx, sc.db, session, ref.threadID, missing, maxOrd,
		); err != nil {
			return nil, err
		}
	}

	sc.existing[threadKey{driver: session.Driver, nativeID: session.NativeID}] = activeThreadRef{
		threadID:  ref.threadID,
		projectID: ref.projectID,
	}

	return &act, nil
}

func (sc *syncContext) handleExisting(
	ctx context.Context,
	session harnesses.NormalizedSession,
	matchedID string,
	ref activeThreadRef,
) (*Action, error) {
	existingMsgs, maxOrd, err := loadThreadMessagesAndOrdinal(ctx, sc.db, ref.threadID)
	if err != nil {
		return nil, err
	}

	missing := findMissingMessages(existingMsgs, session.Messages)
	if session.Archived && ref.archivedAt == "" {
		return sc.archiveExisting(ctx, session, matchedID, ref, missing, maxOrd)
	}

	if !session.Archived && ref.archivedAt != "" {
		return sc.resurrectExisting(ctx, session, matchedID, ref, missing, maxOrd)
	}

	// A share keeps the names alike, while the regular sync leaves a name chosen in T3 Code
	renamed := sc.withArchived && session.Title != "" &&
		queryThreadTitle(ctx, sc.db, ref.threadID, session.Title) != session.Title

	if len(missing) == 0 && matchedID == session.NativeID && !renamed {
		return nil, nil
	}

	act := Action{
		Kind:          "update",
		Driver:        session.Driver,
		ThreadID:      ref.threadID,
		NativeID:      session.NativeID,
		ProjectID:     ref.projectID,
		Title:         session.Title,
		AddedMessages: len(missing),
	}

	if sc.shouldApply(act.Key()) {
		if err := appendMissingTurns(
			ctx, sc.db, session, ref.threadID, missing, maxOrd,
		); err != nil {
			return nil, err
		}
	}

	sc.existing[threadKey{driver: session.Driver, nativeID: session.NativeID}] = ref

	return &act, nil
}

func (sc *syncContext) archiveExisting(
	ctx context.Context,
	session harnesses.NormalizedSession,
	matchedID string,
	ref activeThreadRef,
	missing []harnesses.TranscriptMessage,
	maxOrd int,
) (*Action, error) {
	act := Action{
		Kind:          "archive",
		Driver:        session.Driver,
		ThreadID:      ref.threadID,
		NativeID:      session.NativeID,
		ProjectID:     ref.projectID,
		Title:         session.Title,
		AddedMessages: len(missing),
	}

	if sc.shouldApply(act.Key()) {
		if len(missing) > 0 || matchedID != session.NativeID {
			if err := appendMissingTurns(
				ctx, sc.db, session, ref.threadID, missing, maxOrd,
			); err != nil {
				return nil, err
			}
		}

		if err := setThreadLifecycle(
			ctx, sc.db, ref.threadID, session.UpdatedAt, false,
		); err != nil {
			return nil, err
		}
	}

	ref.archivedAt = session.UpdatedAt
	sc.existing[threadKey{driver: session.Driver, nativeID: session.NativeID}] = ref

	return &act, nil
}

func (sc *syncContext) resurrectExisting(
	ctx context.Context,
	session harnesses.NormalizedSession,
	matchedID string,
	ref activeThreadRef,
	missing []harnesses.TranscriptMessage,
	maxOrd int,
) (*Action, error) {
	act := Action{
		Kind:          "resurrect",
		Driver:        session.Driver,
		ThreadID:      ref.threadID,
		NativeID:      session.NativeID,
		ProjectID:     ref.projectID,
		Title:         session.Title,
		AddedMessages: len(missing),
		Conflict:      len(missing) > 0,
	}

	if sc.shouldApply(act.Key()) {
		if err := setThreadLifecycle(ctx, sc.db, ref.threadID, nil, false); err != nil {
			return nil, err
		}

		if len(missing) > 0 || matchedID != session.NativeID {
			if err := appendMissingTurns(
				ctx, sc.db, session, ref.threadID, missing, maxOrd,
			); err != nil {
				return nil, err
			}
		}
	}

	ref.archivedAt = ""
	sc.existing[threadKey{driver: session.Driver, nativeID: session.NativeID}] = ref

	return &act, nil
}

func (sc *syncContext) handleNew(
	ctx context.Context,
	session harnesses.NormalizedSession,
) (*Action, error) {
	if session.Archived && !sc.withArchived {
		return nil, nil
	}

	projectID, workspaceRoot, ok := matchProject(
		session.CWD, sc.projects, sc.systemName, sc.matchSubfolders,
	)
	if !ok {
		return nil, nil
	}

	threadID := fmt.Sprintf("import:%s:%s", session.Driver, session.NativeID)
	parentThreadID := ""

	if session.ForkedFromNativeID != "" {
		if parentRef, found := sc.existing[parentKey(session)]; found {
			parentThreadID = parentRef.threadID
		}
	}

	act := Action{
		Kind:          "create",
		Driver:        session.Driver,
		ThreadID:      threadID,
		NativeID:      session.NativeID,
		ProjectID:     projectID,
		Title:         session.Title,
		AddedMessages: len(session.Messages),
	}

	sc.existing[threadKey{driver: session.Driver, nativeID: session.NativeID}] = activeThreadRef{
		threadID:  threadID,
		projectID: projectID,
	}

	if sc.shouldApply(act.Key()) {
		if err := createImportedThread(
			ctx, sc.db, session, threadID, projectID, workspaceRoot, parentThreadID,
		); err != nil {
			return nil, err
		}
	}

	return &act, nil
}

func (sc *syncContext) shouldApply(key string) bool {
	if sc.dryRun {
		return false
	}

	return sc.approvedKeys == nil || sc.approvedKeys[key]
}

func queryThreadTitle(ctx context.Context, db *sql.DB, threadID string, fallback string) string {
	var title sql.NullString

	err := db.QueryRowContext(
		ctx,
		"SELECT title FROM orchestration_v2_projection_threads WHERE thread_id = ?",
		threadID,
	).Scan(&title)

	if err == nil && title.Valid && title.String != "" {
		return title.String
	}

	return fallback
}

func saveSeen(
	stateDir string,
	seen map[string]map[string][]string,
	sessions []harnesses.NormalizedSession,
	existing map[threadKey]activeThreadRef,
) error {
	if stateDir == "" {
		return nil
	}

	for _, session := range sessions {
		if _, ok := existing[threadKey{driver: session.Driver, nativeID: session.NativeID}]; !ok {
			continue
		}

		chats := seen[session.Driver]
		if chats == nil {
			chats = map[string][]string{}
			seen[session.Driver] = chats
		}

		prior := session.PriorNativeIDs
		if prior == nil {
			prior = []string{}
		}

		chats[session.NativeID] = prior
	}

	return state.WriteJSONFile(filepath.Join(stateDir, seenFile), seen)
}
