package sessions

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/aggregators/t3code"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

type SharePlan struct {
	Status  string
	Target  string
	Session harnesses.NormalizedSession
	Detail  string
	Copy    *ChatCopy
	Texts   []harnesses.RenderedMessage
	Changes CopyChanges
}

type CopyChanges struct {
	Added    int
	Moved    bool
	Renamed  bool
	Archived bool
	Redated  bool
	// The copy is archived right now, and its name in the note of the first message
	Hidden    bool
	NoteTitle string
}

type ShareWriter func(
	ctx context.Context,
	p paths.Paths,
	jobs []harnesses.ShareJob,
	command []string,
	backup *state.RunBackup,
) ([]harnesses.WriteResult, error)

type ShareTarget struct {
	Driver  string
	Command string
	Write   ShareWriter
}

type CommandFinder func(name string) []string

type copyTripleKey struct {
	originDriver string
	originID     string
	targetDriver string
}

type newT3Project struct {
	folder  string
	refused string
}

type t3ShareMatch struct {
	key   string
	kind  string
	added int
}

const toolLinesLimit = 12

var (
	titlePrefixRe = regexp.MustCompile(`^\[[^\]]*\]`)

	ShareTargetOrder = []string{"claude", "codex", "opencode", "antigravity"}
	ShareTargetsAll  = []string{"claude", "codex", "opencode", "antigravity", "t3"}

	SourceDrivers = map[string]string{
		"claude":      "claudeAgent",
		"codex":       "codex",
		"antigravity": "antigravity",
		"opencode":    "opencode",
	}

	AppLabels = map[string]string{
		"claudeAgent": "Claude",
		"codex":       "Codex",
		"antigravity": "Antigravity",
		"opencode":    "OpenCode",
	}

	shareTargets = map[string]ShareTarget{
		"claude": {
			Driver: "claudeAgent",
			Write: func(
				ctx context.Context,
				p paths.Paths,
				jobs []harnesses.ShareJob,
				_ []string,
				backup *state.RunBackup,
			) ([]harnesses.WriteResult, error) {
				return harnesses.WriteClaude(ctx, p, jobs, backup), nil
			},
		},
		"codex": {
			Driver:  "codex",
			Command: "codex",
			Write: func(
				ctx context.Context,
				p paths.Paths,
				jobs []harnesses.ShareJob,
				cmd []string,
				backup *state.RunBackup,
			) ([]harnesses.WriteResult, error) {
				return harnesses.WriteCodex(ctx, p, jobs, cmd, backup)
			},
		},
		"opencode": {
			Driver:  "opencode",
			Command: "opencode",
			Write: func(
				ctx context.Context,
				_ paths.Paths,
				jobs []harnesses.ShareJob,
				cmd []string,
				_ *state.RunBackup,
			) ([]harnesses.WriteResult, error) {
				return harnesses.WriteOpenCode(ctx, jobs, cmd), nil
			},
		},
		"antigravity": {
			Driver: "antigravity",
			Write: func(
				ctx context.Context,
				p paths.Paths,
				jobs []harnesses.ShareJob,
				_ []string,
				backup *state.RunBackup,
			) ([]harnesses.WriteResult, error) {
				return harnesses.WriteAntigravity(ctx, p, jobs, backup)
			},
		},
	}
)

func DefaultFindCommand(name string) []string {
	if name == "" {
		return nil
	}

	found, err := exec.LookPath(name)
	if err != nil {
		return nil
	}

	return []string{found}
}

func RenderTexts(session harnesses.NormalizedSession) []harnesses.RenderedMessage {
	label := AppLabels[session.Driver]
	note := fmt.Sprintf("[Copied by tether from the %s chat: %s]", label, session.Title)

	var rendered []harnesses.RenderedMessage

	if len(session.Messages) == 0 {
		return rendered
	}

	opening := session.Messages[0]
	noteFirst := opening.Role != "user" || len(opening.Tools) > 0

	if noteFirst {
		rendered = append(rendered, harnesses.RenderedMessage{
			Role:      "user",
			Text:      note,
			CreatedAt: opening.CreatedAt,
		})
	}

	for idx, msg := range session.Messages {
		text := msg.Text
		work := renderToolWork(msg.Tools)

		if work != "" && msg.Role == "assistant" {
			text = "[Steps taken]\n" + work + "\n\n" + text
		} else if work != "" {
			rendered = append(rendered, harnesses.RenderedMessage{
				Role:      "assistant",
				Text:      "[Steps taken]\n" + work,
				CreatedAt: msg.CreatedAt,
			})
		}

		if idx == 0 && !noteFirst {
			text = text + "\n\n" + note
		}

		rendered = append(rendered, harnesses.RenderedMessage{
			Role:      msg.Role,
			Text:      text,
			CreatedAt: msg.CreatedAt,
		})
	}

	return rendered
}

func renderToolWork(tools []string) string {
	if len(tools) == 0 {
		return ""
	}

	shown := tools
	if len(tools) > toolLinesLimit {
		shown = tools[len(tools)-toolLinesLimit:]
	}

	lines := make([]string, 0, len(shown)+1)
	if len(tools) > len(shown) {
		lines = append(lines, fmt.Sprintf("- %d earlier steps", len(tools)-len(shown)))
	}

	for _, line := range shown {
		lines = append(lines, "- "+line)
	}

	return strings.Join(lines, "\n")
}

func MarkWritten(texts []harnesses.RenderedMessage) string {
	pairs := make([][2]string, len(texts))
	for i, item := range texts {
		pairs[i] = [2]string{item.Role, item.Text}
	}

	return MarkTexts(pairs)
}

func ImportedByCodex(p paths.Paths) map[string]string {
	raw := state.ReadJSONDict(filepath.Join(p.CodexHome, "external_agent_session_imports.json"))
	records, _ := raw["records"].([]any)
	own := filepath.Join(p.StateDir, "share")
	found := map[string]string{}

	for _, entry := range records {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		source, _ := item["source_path"].(string)
		source = strings.TrimPrefix(source, `\\?\`)

		if strings.HasPrefix(source, own) {
			continue
		}

		stem := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
		if tid, ok := item["imported_thread_id"].(string); ok && stem != "" {
			found[stem] = tid
		}
	}

	return found
}

func SelectSessions(
	p paths.Paths,
	sessions []harnesses.NormalizedSession,
	sources []string,
	days *int,
) []harnesses.NormalizedSession {
	copies := map[copyLookupKey]ChatCopy{}
	for _, item := range LoadCopies(p) {
		copies[copyLookupKey{driver: item.TargetDriver, id: item.CopyID}] = item
	}

	drivers := map[string]bool{}

	for _, name := range sources {
		if drv, ok := SourceDrivers[name]; ok {
			drivers[drv] = true
		}
	}

	if len(drivers) == 0 {
		for _, drv := range SourceDrivers {
			drivers[drv] = true
		}
	}

	cutoff := harnesses.EpochTime
	if days != nil {
		cutoff = time.Now().UTC().AddDate(0, 0, -*days)
	}

	var chosen []harnesses.NormalizedSession

	for _, session := range sessions {
		if len(session.Messages) == 0 && session.Unreadable == "" {
			continue
		}

		if !drivers[session.Driver] {
			continue
		}

		// A copy is shared again only after it became a chat of its own
		if rec, ok := copies[copyLookupKey{driver: session.Driver, id: session.NativeID}]; ok &&
			MarkSession(session) == rec.CopyMark {
			continue
		}

		last := harnesses.ParseISO(lastMessageTime(session), harnesses.EpochTime)
		if !last.Before(cutoff) {
			chosen = append(chosen, session)
		}
	}

	sort.Slice(chosen, func(i, j int) bool {
		return lastMessageTime(chosen[i]) > lastMessageTime(chosen[j])
	})

	return chosen
}

func lastMessageTime(session harnesses.NormalizedSession) string {
	if len(session.Messages) == 0 {
		return session.UpdatedAt
	}

	return session.Messages[len(session.Messages)-1].CreatedAt
}

func PlanShare(
	p paths.Paths,
	sessions []harnesses.NormalizedSession,
	chosen []harnesses.NormalizedSession,
	targets []string,
) []SharePlan {
	copies := map[copyTripleKey]ChatCopy{}

	for _, item := range LoadCopies(p) {
		key := copyTripleKey{
			originDriver: item.OriginDriver,
			originID:     item.OriginID,
			targetDriver: item.TargetDriver,
		}
		copies[key] = item
	}

	live := map[copyLookupKey]harnesses.NormalizedSession{}
	for _, item := range sessions {
		live[copyLookupKey{driver: item.Driver, id: item.NativeID}] = item
		for _, pid := range item.PriorNativeIDs {
			live[copyLookupKey{driver: item.Driver, id: pid}] = item
		}
	}

	byCodex := ImportedByCodex(p)

	var plans []SharePlan

	for _, name := range targets {
		target, ok := shareTargets[name]
		if !ok {
			continue
		}

		for _, session := range chosen {
			if session.Driver == target.Driver {
				continue
			}

			plans = append(plans, planOneShare(name, target.Driver, session, copies, live, byCodex))
		}
	}

	return plans
}

func planOneShare(
	name string,
	driver string,
	session harnesses.NormalizedSession,
	copies map[copyTripleKey]ChatCopy,
	live map[copyLookupKey]harnesses.NormalizedSession,
	byCodex map[string]string,
) SharePlan {
	if session.Unreadable != "" {
		return SharePlan{
			Status: "failed", Target: name, Session: session, Detail: session.Unreadable,
		}
	}

	ids := append([]string{session.NativeID}, session.PriorNativeIDs...)

	var copyPtr *ChatCopy

	for _, cid := range ids {
		key := copyTripleKey{originDriver: session.Driver, originID: cid, targetDriver: driver}
		if rec, ok := copies[key]; ok {
			copyCopy := rec
			copyPtr = &copyCopy

			break
		}
	}

	texts := RenderTexts(session)
	plan := SharePlan{
		Status:  "copy",
		Target:  name,
		Session: session,
		Detail:  fmt.Sprintf("%d messages", len(texts)),
		Copy:    copyPtr,
		Texts:   texts,
		Changes: CopyChanges{NoteTitle: session.Title},
	}

	if session.Archived {
		plan.Detail += ", archived"
	}

	if copyPtr == nil {
		if driver == "codex" && anyInMap(ids, byCodex) {
			plan.Status = "skip"
			plan.Detail = "Codex already imported this chat itself"
		}

		return plan
	}

	classifyExistingCopy(&plan, copyPtr, live)

	return plan
}

func classifyExistingCopy(
	plan *SharePlan,
	copyRec *ChatCopy,
	live map[copyLookupKey]harnesses.NormalizedSession,
) {
	current, exists := live[copyLookupKey{driver: copyRec.TargetDriver, id: copyRec.CopyID}]
	if exists {
		keepNoteTitle(plan, copyRec, firstTitle(copyRec.NoteTitle, current.Title))
	}

	texts := plan.Texts
	grown := MarkWritten(texts) != copyRec.WrittenMark

	switch {
	case !exists:
		// A deleted copy comes back only when the original has new messages
		plan.Copy = nil
		if !grown {
			plan.Status = "skip"
			plan.Detail = "the copy was deleted"
		}
	case MarkSession(current) != copyRec.CopyMark:
		plan.Status = "skip"
		plan.Detail = "the copy was continued, so it is a chat of its own"
	case grown && (copyRec.WrittenCount > len(texts) ||
		MarkWritten(texts[:copyRec.WrittenCount]) != copyRec.WrittenMark):
		plan.Copy = nil
		plan.Detail = "the original was rewound, so it gets a new copy"
	default:
		plan.Changes = findCopyChanges(plan, copyRec, current)
		plan.Detail = describeChanges(plan)
		plan.Status = "update"

		if plan.Detail == "" {
			plan.Status = "skip"
			plan.Detail = "already up to date"
		}
	}
}

// The note names the chat as it was, or a new name would look like another first message.
func keepNoteTitle(plan *SharePlan, copyRec *ChatCopy, title string) {
	if title == plan.Session.Title {
		return
	}

	named := plan.Session
	named.Title = title
	texts := RenderTexts(named)

	if copyRec.WrittenCount <= len(texts) &&
		MarkWritten(texts[:copyRec.WrittenCount]) == copyRec.WrittenMark {
		plan.Texts = texts
		plan.Changes.NoteTitle = title
	}
}

func firstTitle(titles ...string) string {
	for _, title := range titles {
		if title != "" {
			return title
		}
	}

	return ""
}

func findCopyChanges(
	plan *SharePlan,
	copyRec *ChatCopy,
	current harnesses.NormalizedSession,
) CopyChanges {
	shown := firstTitle(copyRec.WrittenTitle, current.Title)

	return CopyChanges{
		Added:     len(plan.Texts) - copyRec.WrittenCount,
		Moved:     originalMoved(plan.Session, copyRec, current),
		Renamed:   shown != plan.Session.Title,
		Archived:  copyRec.WrittenArchived != plan.Session.Archived,
		Redated:   copyRec.TargetDriver == "codex" && !sameDates(plan.Texts, current),
		Hidden:    current.Archived,
		NoteTitle: plan.Changes.NoteTitle,
	}
}

func sameDates(texts []harnesses.RenderedMessage, current harnesses.NormalizedSession) bool {
	for i, moment := range harnesses.RisingTimes(texts) {
		if i >= len(current.Messages) {
			break
		}

		wanted := harnesses.ParseISO(moment, harnesses.EpochTime)
		if !harnesses.ParseISO(current.Messages[i].CreatedAt, harnesses.EpochTime).Equal(wanted) {
			return false
		}
	}

	return true
}

func describeChanges(plan *SharePlan) string {
	var parts []string

	if plan.Changes.Added > 0 {
		parts = append(parts, fmt.Sprintf("%d new messages", plan.Changes.Added))
	}

	if plan.Changes.Moved {
		parts = append(parts, "moved to "+plan.Session.CWD)
	}

	if plan.Changes.Renamed {
		parts = append(parts, "renamed")
	}

	if plan.Changes.Archived && plan.Session.Archived {
		parts = append(parts, "archived")
	} else if plan.Changes.Archived {
		parts = append(parts, "opened again")
	}

	if plan.Changes.Redated {
		parts = append(parts, "with the original dates")
	}

	return strings.Join(parts, ", ")
}

func originalMoved(
	original harnesses.NormalizedSession,
	copyRec *ChatCopy,
	current harnesses.NormalizedSession,
) bool {
	// Claude Desktop moves its chats itself, and their files have to follow its own records
	if copyRec.TargetDriver == "claudeAgent" {
		return false
	}

	written := copyRec.WrittenFolder
	if written == "" {
		written = current.CWD
	}

	return paths.NormalizeFSPath(written, "") != paths.NormalizeFSPath(original.CWD, "")
}

func ShareChats(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	cfg config.TetherConfig,
	plans []SharePlan,
	find CommandFinder,
	prompt system.PromptFunc,
) ([]SharePlan, error) {
	if find == nil {
		find = DefaultFindCommand
	}

	names := activeTargetNames(plans)

	commands, err := resolveShareCommands(names, find)
	if err != nil {
		return plans, err
	}

	showsClaude := slices.Contains(names, "claude") && harnesses.DefaultClaudeSource(p, sys) != ""
	if showsClaude {
		findPIDs := func() []int { return sys.MatchingPIDs(ctx, sys.ClaudeProcessNames()) }
		if err := system.EnsureClosed(ctx, sys, "Claude Desktop", findPIDs, prompt); err != nil {
			return plans, err
		}
	}

	if slices.Contains(names, "antigravity") && harnesses.AntigravityShareRoot(p) != "" {
		findPIDs := func() []int { return sys.MatchingPIDs(ctx, sys.AntigravityProcessNames()) }
		if err := system.EnsureClosed(ctx, sys, "Antigravity", findPIDs, prompt); err != nil {
			return plans, err
		}
	}

	backup := state.NewRunBackup(p.Home, p.BackupsDir(), "share", cfg.Sync.BackupKeep)
	claudeCreated := map[string]bool{}
	claudeStates := map[string]harnesses.ClaudeEntryState{}

	for _, name := range names {
		recorded := executeTargetShare(ctx, p, cfg, name, plans, commands[name], backup)
		if name == "claude" {
			for _, cid := range recorded {
				claudeCreated["claude:create:"+cid] = true
			}

			claudeStates = claudeEntryStates(plans, LoadCopies(p))
		}
	}

	if showsClaude && len(claudeCreated) > 0 {
		_, err := harnesses.SyncClaudeDesktop(
			ctx, p, sys, false, false, cfg.Sync.ClaudeDesktopDays, claudeCreated, prompt,
		)
		if err != nil {
			return plans, err
		}

		if err := harnesses.SetClaudeEntryStates(p, claudeStates, backup); err != nil {
			return plans, err
		}
	}

	return plans, nil
}

// The name and the archive of a chat are kept in the records of Claude Desktop.
func claudeEntryStates(
	plans []SharePlan,
	copies []ChatCopy,
) map[string]harnesses.ClaudeEntryState {
	states := map[string]harnesses.ClaudeEntryState{}

	for _, plan := range plans {
		if plan.Target != "claude" || (plan.Status != "copy" && plan.Status != "update") {
			continue
		}

		for _, item := range copies {
			if item.TargetDriver == "claudeAgent" && item.OriginDriver == plan.Session.Driver &&
				item.OriginID == plan.Session.NativeID {
				entry := harnesses.ClaudeEntryState{Archived: plan.Session.Archived}
				if plan.Status == "copy" || plan.Changes.Renamed {
					entry.Title = plan.Session.Title
				}

				states[item.CopyID] = entry
			}
		}
	}

	return states
}

// Antigravity cannot archive a chat, so the copy says it in its name.
func sessionForTarget(
	p paths.Paths,
	session harnesses.NormalizedSession,
	target string,
) harnesses.NormalizedSession {
	// Codex and OpenCode refuse a chat whose folder is gone
	if nearest := paths.NearestFolder(session.CWD, p.Home); nearest != "" {
		session.CWD = nearest
	}

	if target != "antigravity" || !session.Archived {
		return session
	}

	name := strings.TrimSpace(titlePrefixRe.ReplaceAllString(session.Title, ""))
	if name == "" {
		name = strings.Trim(session.Title, "[] ")
	}

	session.Title = "[Archived] " + name

	return session
}

func activeTargetNames(plans []SharePlan) []string {
	var names []string

	for _, name := range ShareTargetOrder {
		for _, plan := range plans {
			if plan.Target == name && (plan.Status == "copy" || plan.Status == "update") {
				names = append(names, name)

				break
			}
		}
	}

	return names
}

func resolveShareCommands(names []string, find CommandFinder) (map[string][]string, error) {
	commands := map[string][]string{}

	for _, name := range names {
		wanted := shareTargets[name].Command
		if wanted == "" {
			commands[name] = nil

			continue
		}

		found := find(wanted)
		if len(found) == 0 {
			return nil, fmt.Errorf("%s is not installed, so nothing was shared", name)
		}

		commands[name] = found
	}

	return commands, nil
}

func executeTargetShare(
	ctx context.Context,
	p paths.Paths,
	cfg config.TetherConfig,
	name string,
	plans []SharePlan,
	command []string,
	backup *state.RunBackup,
) []string {
	var (
		indices []int
		jobs    []harnesses.ShareJob
	)

	for i := range plans {
		plan := &plans[i]
		if plan.Target != name || (plan.Status != "copy" && plan.Status != "update") {
			continue
		}

		copyID := ""
		if plan.Copy != nil {
			copyID = plan.Copy.CopyID
		}

		indices = append(indices, i)
		jobs = append(jobs, harnesses.ShareJob{
			Session:     sessionForTarget(p, plan.Session, name),
			Texts:       plan.Texts,
			CopyID:      copyID,
			Moved:       plan.Changes.Moved,
			SameText:    copyID != "" && plan.Changes.Added == 0,
			CopyHidden:  plan.Changes.Hidden,
			ClaudeModel: cfg.Models.ClaudeDefault,
		})
	}

	results, err := shareTargets[name].Write(ctx, p, jobs, command, backup)
	if err != nil {
		for _, idx := range indices {
			plans[idx].Status = "failed"
			plans[idx].Detail = err.Error()
		}

		return nil
	}

	return recordCopies(ctx, p, cfg, name, plans, indices, results)
}

func recordCopies(
	ctx context.Context,
	p paths.Paths,
	cfg config.TetherConfig,
	name string,
	plans []SharePlan,
	indices []int,
	results []harnesses.WriteResult,
) []string {
	driver := shareTargets[name].Driver

	system.Progress(ctx, "%s: reading the copies back to check them", AppLabels[driver])

	found := indexSessionsByID(Gather(ctx, p, cfg, []string{name}, nil))
	copies := loadCopyIndex(p)

	var recorded []string

	for i, planIdx := range indices {
		cid := verifyAndRecordCopy(driver, &plans[planIdx], results, i, found, copies)
		if cid != "" {
			recorded = append(recorded, cid)
		}
	}

	list := make([]ChatCopy, 0, len(copies))
	for _, rec := range copies {
		list = append(list, rec)
	}

	_ = SaveCopies(p, list)

	return recorded
}

func indexSessionsByID(list []harnesses.NormalizedSession) map[string]harnesses.NormalizedSession {
	found := make(map[string]harnesses.NormalizedSession, len(list))
	for _, item := range list {
		found[item.NativeID] = item
	}

	return found
}

func loadCopyIndex(p paths.Paths) map[copyTripleKey]ChatCopy {
	copies := map[copyTripleKey]ChatCopy{}

	for _, item := range LoadCopies(p) {
		key := copyTripleKey{
			originDriver: item.OriginDriver,
			originID:     item.OriginID,
			targetDriver: item.TargetDriver,
		}
		copies[key] = item
	}

	return copies
}

func verifyAndRecordCopy(
	driver string,
	plan *SharePlan,
	results []harnesses.WriteResult,
	idx int,
	found map[string]harnesses.NormalizedSession,
	copies map[copyTripleKey]ChatCopy,
) string {
	// Without its record, a copy that is gone is made again by the next share
	if idx < len(results) && results[idx].Deleted {
		forgetCopies(copies, plan.Session, driver)
	}

	if idx >= len(results) || results[idx].Error != "" || results[idx].CopyID == "" {
		plan.Status = "failed"
		plan.Detail = "the app did not return a chat ID"

		if idx < len(results) && results[idx].Error != "" {
			plan.Detail = results[idx].Error
		}

		return ""
	}

	copyID := results[idx].CopyID
	current, ok := found[copyID]

	// Reading the chat back proves that the app holds every message
	if !ok || !messagesMatchRendered(current.Messages, plan.Texts) {
		plan.Status = "failed"
		plan.Detail = "the app did not keep every message"

		return ""
	}

	forgetCopies(copies, plan.Session, driver)

	key := copyTripleKey{
		originDriver: plan.Session.Driver,
		originID:     plan.Session.NativeID,
		targetDriver: driver,
	}
	copies[key] = ChatCopy{
		OriginDriver: plan.Session.Driver,
		OriginID:     plan.Session.NativeID,
		TargetDriver: driver,
		CopyID:       copyID,
		WrittenCount: len(plan.Texts),
		WrittenMark:  MarkWritten(plan.Texts),
		CopyMark:     MarkSession(current),

		WrittenFolder: plan.Session.CWD,
		WrittenTitle:  plan.Session.Title,
		NoteTitle:     plan.Changes.NoteTitle,
		WrittenArchived: plan.Session.Archived &&
			(current.Archived || !archivesWhileWriting(driver)),
	}

	return copyID
}

// Claude Desktop archives after all copies are written, and Antigravity only changes the name.
func archivesWhileWriting(driver string) bool {
	return driver == "codex" || driver == "opencode"
}

func forgetCopies(
	copies map[copyTripleKey]ChatCopy,
	original harnesses.NormalizedSession,
	driver string,
) {
	for _, cid := range append([]string{original.NativeID}, original.PriorNativeIDs...) {
		delete(copies, copyTripleKey{
			originDriver: original.Driver,
			originID:     cid,
			targetDriver: driver,
		})
	}
}

func messagesMatchRendered(
	actual []harnesses.TranscriptMessage,
	wanted []harnesses.RenderedMessage,
) bool {
	if len(actual) != len(wanted) {
		return false
	}

	for i := range actual {
		if strings.TrimSpace(actual[i].Text) != strings.TrimSpace(wanted[i].Text) {
			return false
		}
	}

	return true
}

func ShareToT3(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	cfg config.TetherConfig,
	chosen []harnesses.NormalizedSession,
	preview bool,
	find CommandFinder,
	prompt system.PromptFunc,
) ([]SharePlan, error) {
	wanted, order := indexChosenSessions(chosen)

	added, err := addT3Projects(ctx, p, sys, cfg, chosen, preview, find, prompt)
	if err != nil {
		return nil, err
	}

	allPlanned, err := syncT3(ctx, p, sys, cfg, t3code.SyncOptions{
		Preview: true, WithArchived: true, Prompt: prompt,
	}, nil)
	if err != nil {
		return nil, err
	}

	planned := map[copyLookupKey]t3ShareMatch{}

	for _, act := range allPlanned {
		key := copyLookupKey{driver: act.Driver, id: act.NativeID}
		if _, ok := wanted[key]; ok {
			planned[key] = t3ShareMatch{key: act.Key(), kind: act.Kind, added: act.AddedMessages}
		}
	}

	if len(planned) > 0 && !preview {
		keys := make(map[string]bool, len(planned))
		for _, item := range planned {
			keys[item.key] = true
		}

		if _, err := syncT3(ctx, p, sys, cfg, t3code.SyncOptions{
			ApprovedKeys: keys, WithArchived: true, Prompt: prompt,
		}, nil); err != nil {
			return nil, err
		}
	}

	plans := buildT3SharePlans(order, wanted, planned)
	explainT3Projects(plans, added, preview)

	return plans, nil
}

func addT3Projects(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	cfg config.TetherConfig,
	chosen []harnesses.NormalizedSession,
	preview bool,
	find CommandFinder,
	prompt system.PromptFunc,
) (map[string]newT3Project, error) {
	if find == nil {
		find = DefaultFindCommand
	}

	command := find("t3")
	if len(command) == 0 {
		return nil, nil
	}

	var folders []string

	for _, session := range chosen {
		if session.Unreadable == "" {
			folders = append(folders, session.CWD)
		}
	}

	missing, err := t3code.MissingProjects(ctx, p, folders, cfg.Sync.T3MatchSubfolders)
	if err != nil {
		return nil, err
	}

	refused := map[string]string{}

	if !preview {
		projects := slices.Compact(slices.Sorted(maps.Values(missing)))

		refused, err = t3code.AddProjects(ctx, p, sys, projects, command, prompt)
		if err != nil {
			return nil, err
		}
	}

	added := map[string]newT3Project{}
	for folder, project := range missing {
		added[folder] = newT3Project{folder: project, refused: refused[project]}
	}

	return added, nil
}

func explainT3Projects(
	plans []SharePlan,
	added map[string]newT3Project,
	preview bool,
) {
	for i := range plans {
		plan := &plans[i]

		project, isNew := added[plan.Session.CWD]
		if plan.Status != "skip" || !isNew {
			continue
		}

		switch {
		case preview:
			plan.Status = "copy"
			plan.Detail = fmt.Sprintf(
				"%d messages, with a new project for %s",
				len(plan.Session.Messages), project.folder,
			)
		case project.refused != "":
			plan.Status = "failed"
			plan.Detail = project.refused
		}
	}
}

func indexChosenSessions(
	chosen []harnesses.NormalizedSession,
) (map[copyLookupKey]harnesses.NormalizedSession, []copyLookupKey) {
	wanted := make(map[copyLookupKey]harnesses.NormalizedSession, len(chosen))
	order := make([]copyLookupKey, 0, len(chosen))

	for _, item := range chosen {
		key := copyLookupKey{driver: item.Driver, id: item.NativeID}
		if _, exists := wanted[key]; !exists {
			order = append(order, key)
		}

		wanted[key] = item
	}

	return wanted, order
}

func buildT3SharePlans(
	order []copyLookupKey,
	wanted map[copyLookupKey]harnesses.NormalizedSession,
	planned map[copyLookupKey]t3ShareMatch,
) []SharePlan {
	plans := make([]SharePlan, 0, len(order))

	for _, key := range order {
		session := wanted[key]
		act, ok := planned[key]

		if session.Unreadable != "" {
			plans = append(plans, SharePlan{
				Status: "failed", Target: "t3", Session: session, Detail: session.Unreadable,
			})

			continue
		}

		if !ok {
			plans = append(plans, SharePlan{
				Status:  "skip",
				Target:  "t3",
				Session: session,
				Detail:  "already there, or T3 Code has no project for its folder",
			})

			continue
		}

		status := "update"
		if act.kind == "create" {
			status = "copy"
		}

		plans = append(plans, SharePlan{
			Status:  status,
			Target:  "t3",
			Session: session,
			Detail:  describeT3Match(act),
		})
	}

	return plans
}

func describeT3Match(act t3ShareMatch) string {
	switch act.kind {
	case "archive":
		return "archived"
	case "resurrect", "unarchive":
		return "opened again"
	case "update":
		if act.added == 0 {
			return "renamed"
		}
	}

	return fmt.Sprintf("%d messages", act.added)
}

func anyInMap(ids []string, m map[string]string) bool {
	for _, id := range ids {
		if _, ok := m[id]; ok {
			return true
		}
	}

	return false
}
