package harnesses

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

type SidebarEntry struct {
	Data    map[string]any
	File    string
	Dirty   bool
	Removed bool
}

type ClaudeSyncAction struct {
	Kind      string
	Name      string
	SessionID string
	Title     string
	IDs       map[string]bool
	Conflict  bool
}

type claudeEntryRank struct {
	activity int64
	mtime    int64
}

type rankedEntry struct {
	rank claudeEntryRank
	path string
}

type claudeDesktopSync struct {
	paths        paths.Paths
	sys          system.Adapter
	source       string
	days         int
	includeCLI   bool
	catalog      *ClaudeCatalog
	entries      []*SidebarEntry
	byTranscript map[string][]*SidebarEntry
	revived      map[string]bool
}

const (
	claudeRecoveredBy = "tether-claude-desktop"
	claudeSyncFile    = "sidebar-sync.json"
)

var (
	claudePerAccountItems = map[string]bool{
		"scheduled-tasks.json":      true,
		"account-plugins-sent.json": true,
	}

	claudeReusableDefaults = []string{
		"permissionMode",
		"remoteMcpServersConfig",
		"enabledMcpTools",
		"effort",
	}
)

func (e *SidebarEntry) Recovered() bool {
	title, _ := e.Data["title"].(string)
	if strings.HasPrefix(title, "Recovered - ") {
		return true
	}

	rec, _ := e.Data["recoveredBy"].(string)

	return rec != ""
}

func (e *SidebarEntry) TranscriptIDs() []string {
	var items []string

	seen := map[string]bool{}

	if cur, ok := e.Data["cliSessionId"].(string); ok && cur != "" {
		items = append(items, cur)
		seen[cur] = true
	}

	if prior, ok := e.Data["priorCliSessionIds"].([]any); ok {
		for _, raw := range prior {
			if id, ok := raw.(string); ok && id != "" && !seen[id] {
				items = append(items, id)
				seen[id] = true
			}
		}
	}

	return items
}

func (a ClaudeSyncAction) Key() string {
	// A restored entry gets a random file name on each run, so its transcript names it
	if a.Kind == "create" {
		return "claude:" + a.Kind + ":" + a.SessionID
	}

	return "claude:" + a.Kind + ":" + a.Name
}

func (s *claudeDesktopSync) roots() []string {
	var out []string

	for _, root := range []string{s.paths.ClaudeSessions(), s.paths.GatewaySessions()} {
		if state.IsDir(root) {
			out = append(out, root)
		}
	}

	return out
}

func (s *claudeDesktopSync) leaves() []string {
	var found []string

	for _, root := range s.roots() {
		found = append(found, listClaudeLeaves(root, s.source)...)
	}

	return found
}

func listClaudeLeaves(root string, skip string) []string {
	var found []string

	accounts, err := os.ReadDir(root)
	if err != nil {
		return nil
	}

	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Name() < accounts[j].Name() })

	for _, acc := range accounts {
		if !acc.IsDir() || strings.HasPrefix(acc.Name(), "_backup-") {
			continue
		}

		accDir := filepath.Join(root, acc.Name())

		leaves, err := os.ReadDir(accDir)
		if err != nil {
			continue
		}

		sort.Slice(leaves, func(i, j int) bool { return leaves[i].Name() < leaves[j].Name() })

		for _, leaf := range leaves {
			if !leaf.IsDir() || strings.Contains(leaf.Name(), ".bak") {
				continue
			}

			full := filepath.Join(accDir, leaf.Name())
			if full != skip {
				found = append(found, full)
			}
		}
	}

	return found
}

func (s *claudeDesktopSync) backup(keep int) error {
	stamp := time.Now().UTC().Format("20060102-150405")
	folder := filepath.Join(s.paths.BackupsDir(), "claude-desktop-"+stamp)

	if err := os.MkdirAll(folder, 0o750); err != nil {
		return fmt.Errorf("create claude backup dir: %w", err)
	}

	for _, root := range s.roots() {
		prefix := "Claude"
		if root == s.paths.GatewaySessions() {
			prefix = "Claude-3p"
		}

		if err := s.backupRoot(root, filepath.Join(folder, prefix)); err != nil {
			return err
		}
	}

	_ = state.PruneBackups(s.paths.BackupsDir(), "claude-desktop", keep)

	return nil
}

func (s *claudeDesktopSync) backupRoot(root string, destPrefix string) error {
	accounts, err := os.ReadDir(root)
	if err != nil {
		return nil
	}

	for _, acc := range accounts {
		if !acc.IsDir() {
			continue
		}

		accDir := filepath.Join(root, acc.Name())

		leaves, err := os.ReadDir(accDir)
		if err != nil {
			continue
		}

		for _, leaf := range leaves {
			leafPath := filepath.Join(accDir, leaf.Name())
			if !leaf.IsDir() || s.sys.IsLink(leafPath) {
				continue
			}

			dst := filepath.Join(destPrefix, acc.Name(), leaf.Name())
			if err := state.CopyDir(leafPath, dst, nil); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *claudeDesktopSync) unlinkLegacyLeaves() error {
	for _, leaf := range s.leaves() {
		if !s.sys.IsLink(leaf) {
			continue
		}

		if err := s.sys.RemoveLink(leaf); err != nil {
			return err
		}

		ignore := func(name string) bool { return claudePerAccountItems[name] }
		if err := state.CopyDir(s.source, leaf, ignore); err != nil {
			return err
		}

		bak := leaf + ".bak"
		for item := range claudePerAccountItems {
			saved := filepath.Join(bak, item)
			if state.IsFile(saved) {
				if err := state.CopyFile(saved, filepath.Join(leaf, item)); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (s *claudeDesktopSync) syncedManifest() map[string]int64 {
	raw, err := os.ReadFile(filepath.Join(s.paths.StateDir, claudeSyncFile))
	if err != nil {
		return map[string]int64{}
	}

	var asMap map[string]int64
	if err := json.Unmarshal(raw, &asMap); err == nil && asMap != nil {
		return asMap
	}

	var asList []string
	if err := json.Unmarshal(raw, &asList); err == nil {
		out := make(map[string]int64, len(asList))
		for _, name := range asList {
			out[name] = 0
		}

		return out
	}

	return map[string]int64{}
}

func (s *claudeDesktopSync) gather() {
	folders := append([]string{s.source}, s.leaves()...)
	synced := s.syncedManifest()
	newest := newestClaudeEntries(folders)
	missingSome := findPartiallyMissing(folders, synced, newest)
	resurrectedIDs := map[string]bool{}
	removedIDs := map[string]bool{}

	for _, name := range slices.Sorted(maps.Keys(newest)) {
		best := newest[name]
		target := filepath.Join(s.source, name)

		if missingSome[name] {
			prevAct := synced[name]
			// Keep and revive entries whose activity advanced after the last sync
			if prevAct > 0 && best.rank.activity > prevAct {
				s.revived[name] = true

				for _, sid := range ReadClaudeEntrySessionIDs(best.path) {
					resurrectedIDs[sid] = true
				}
			} else {
				for _, tid := range ReadClaudeTranscriptIDs(best.path) {
					removedIDs[tid] = true
				}

				_ = os.Remove(target)

				continue
			}
		}

		if best.path != target {
			_ = state.CopyFile(best.path, target)
		}
	}

	s.syncDeletedMarkers(folders, resurrectedIDs, removedIDs)
}

func newestClaudeEntries(folders []string) map[string]rankedEntry {
	newest := map[string]rankedEntry{}

	for _, folder := range folders {
		files, _ := filepath.Glob(filepath.Join(folder, "local_*.json"))
		for _, file := range files {
			name := filepath.Base(file)
			rank := readClaudeEntryActivity(file)

			prev, ok := newest[name]
			if !ok || rankGreater(rank, prev.rank) {
				newest[name] = rankedEntry{rank: rank, path: file}
			}
		}
	}

	return newest
}

func findPartiallyMissing(
	folders []string,
	synced map[string]int64,
	newest map[string]rankedEntry,
) map[string]bool {
	missing := map[string]bool{}

	for name := range newest {
		if _, ok := synced[name]; !ok {
			continue
		}

		for _, folder := range folders {
			if !state.Exists(filepath.Join(folder, name)) {
				missing[name] = true

				break
			}
		}
	}

	return missing
}

func (s *claudeDesktopSync) syncDeletedMarkers(
	folders []string,
	resurrectedIDs map[string]bool,
	removedIDs map[string]bool,
) {
	for _, folder := range folders {
		for sid := range resurrectedIDs {
			_ = os.Remove(filepath.Join(folder, "deleted_"+sid))
		}
	}

	for _, leaf := range s.leaves() {
		markers, _ := filepath.Glob(filepath.Join(leaf, "deleted_*"))
		for _, marker := range markers {
			name := filepath.Base(marker)
			if resurrectedIDs[strings.TrimPrefix(name, "deleted_")] {
				continue
			}

			target := filepath.Join(s.source, name)
			if !state.Exists(target) {
				_ = state.CopyFile(marker, target)
			}
		}
	}

	files, _ := filepath.Glob(filepath.Join(s.source, "local_*.json"))
	for _, file := range files {
		for _, tid := range ReadClaudeTranscriptIDs(file) {
			delete(removedIDs, tid)
		}
	}

	// Claude marks only the current transcript, so older pieces would come back as new chats
	nowMS := strconv.FormatInt(time.Now().UTC().UnixMilli(), 10)

	for sid := range removedIDs {
		marker := filepath.Join(s.source, "deleted_"+sid)
		if !state.Exists(marker) {
			_ = os.WriteFile(marker, []byte(nowMS), 0o600)
		}
	}
}

func (s *claudeDesktopSync) buildTemplateDefaults() map[string]any {
	defaults := map[string]any{
		"permissionMode": "default",
		"effort":         "high",
		"isArchived":     false,
	}

	if len(s.entries) > 0 {
		for _, key := range claudeReusableDefaults {
			if val, ok := s.entries[0].Data[key]; ok {
				defaults[key] = val
			}
		}
	}

	defaults["isArchived"] = false

	return defaults
}

func (s *claudeDesktopSync) splitSiblingContinuations() {
	var owned []string

	for _, entry := range s.entries {
		if !entry.Recovered() {
			owned = append(owned, entry.TranscriptIDs()...)
		}
	}

	copies := map[string][]string{}
	for laterID, earlierID := range s.catalog.Previous {
		copies[earlierID] = append(copies[earlierID], laterID)
	}

	for earlierID, laterIDs := range copies {
		followed := map[string]bool{}

		for _, lid := range laterIDs {
			for _, item := range owned {
				if _, ok := s.catalog.Transcripts[item]; ok &&
					slices.Contains(s.catalog.Chain(item), lid) {
					followed[lid] = true

					break
				}
			}
		}

		if len(followed) == 0 {
			continue
		}

		s.detachUnfollowedSiblings(earlierID, laterIDs, followed)
	}
}

func (s *claudeDesktopSync) detachUnfollowedSiblings(
	earlierID string,
	laterIDs []string,
	followed map[string]bool,
) {
	for _, lid := range laterIDs {
		if followed[lid] {
			continue
		}

		tr := s.catalog.Transcripts[lid]
		ce, hasEnd := s.catalog.CopyEnd[lid]

		if tr == nil || len(tr.TimesUnix) == 0 || !hasEnd {
			continue
		}

		lastTime := time.Unix(0, tr.TimesUnix[len(tr.TimesUnix)-1]).UTC()
		if lastTime.Sub(ce.Time) < forkMinWork {
			continue
		}

		delete(s.catalog.Previous, lid)
		s.catalog.ForkOf[lid] = earlierID
	}
}

func (s *claudeDesktopSync) loadState() {
	s.catalog = ScanClaudeCatalog(s.paths.ClaudeProjects(), !s.includeCLI, s.paths.StateDir)
	s.entries = nil

	files, _ := filepath.Glob(filepath.Join(s.source, "local_*.json"))
	sort.Slice(files, func(i, j int) bool {
		si, _ := os.Stat(files[i])
		sj, _ := os.Stat(files[j])

		if si == nil || sj == nil {
			return files[i] < files[j]
		}

		return si.Size() < sj.Size()
	})

	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		bom := bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf})
		trimmed := bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})

		var data map[string]any
		if err := json.Unmarshal(trimmed, &data); err != nil || data == nil {
			continue
		}

		s.entries = append(s.entries, &SidebarEntry{Data: data, File: file, Dirty: bom})
	}

	var nonRec [][]string

	for _, entry := range s.entries {
		if !entry.Recovered() {
			nonRec = append(nonRec, entry.TranscriptIDs())
		}
	}

	SplitClaudeBranches(s.catalog, nonRec, deletedMarkersIn(s.source))
	s.splitSiblingContinuations()
	s.rebuildTranscriptIndex()
}

func (s *claudeDesktopSync) rebuildTranscriptIndex() {
	s.byTranscript = map[string][]*SidebarEntry{}
	for _, entry := range s.entries {
		for _, tid := range entry.TranscriptIDs() {
			s.byTranscript[tid] = append(s.byTranscript[tid], entry)
		}
	}
}

func (s *claudeDesktopSync) repairEntries() {
	deleted := deletedMarkersIn(s.source)
	cutoff := EpochTime

	if s.days > 0 {
		cutoff = time.Now().UTC().AddDate(0, 0, -s.days)
	}

	claimed := map[string]bool{}
	superseded := map[string]bool{}

	for _, earlier := range s.catalog.Previous {
		superseded[earlier] = true
	}

	var tips []string

	for sid := range s.catalog.Transcripts {
		if !superseded[sid] {
			tips = append(tips, sid)
		}
	}

	sort.Slice(tips, func(i, j int) bool {
		ti := s.catalog.Transcripts[tips[i]].ModifiedUnix
		tj := s.catalog.Transcripts[tips[j]].ModifiedUnix

		return ti > tj
	})

	for _, tipID := range tips {
		chain := s.catalog.Chain(tipID)
		if chainHasDeleted(chain, deleted) {
			continue
		}

		group := s.entriesForChain(chain)
		if anyEntryClaimed(group, claimed) {
			continue
		}

		for _, entry := range group {
			if sid, _ := entry.Data["sessionId"].(string); sid != "" {
				claimed[sid] = true
			}
		}

		if len(group) == 0 {
			s.restoreEntry(tipID, chain, cutoff)
		} else {
			s.mergeGroup(tipID, chain, group)
		}
	}
}

func (s *claudeDesktopSync) entriesForChain(chain []string) []*SidebarEntry {
	var group []*SidebarEntry

	for _, cid := range chain {
		for _, entry := range s.byTranscript[cid] {
			if !slices.Contains(group, entry) {
				group = append(group, entry)
			}
		}
	}

	return group
}

func (s *claudeDesktopSync) restoreEntry(tipID string, chain []string, cutoff time.Time) {
	tip := s.catalog.Transcripts[tipID]
	if tip == nil || tip.Modified().Before(cutoff) || len(s.byTranscript[tipID]) > 0 ||
		tip.CWD == "" {
		return
	}

	title := s.pickChainTitle(chain)
	earliest := s.catalog.Transcripts[chain[len(chain)-1]]
	createdDT := earliest.Modified()

	if len(earliest.TimesUnix) > 0 {
		createdDT = time.Unix(0, earliest.TimesUnix[0]).UTC()
	}

	lastMS := tip.Modified().UnixMilli()
	data := s.buildTemplateDefaults()
	data["sessionId"] = "local_" + RandomUUID()
	data["cliSessionId"] = tipID
	data["cwd"] = tip.CWD
	data["originCwd"] = tip.CWD
	data["createdAt"] = createdDT.UnixMilli()
	data["lastActivityAt"] = lastMS
	data["lastFocusedAt"] = lastMS
	data["latestUserFrameAt"] = lastMS
	data["title"] = title
	data["titleSource"] = "user"
	data["titleTurn"] = 0
	data["recoveredBy"] = claudeRecoveredBy
	data["lastAssistantUuid"] = nullableString(tip.LastAssistant)

	if tip.LastAssistant != "" {
		data["lastAssistantCliSessionId"] = tipID
	}

	if tip.Model != "" {
		data["model"] = tip.Model
	}

	if len(chain) > 1 {
		data["priorCliSessionIds"] = chain[1:]
	}

	entry := &SidebarEntry{Data: data, Dirty: true}
	s.entries = append(s.entries, entry)

	for _, cid := range chain {
		s.byTranscript[cid] = append(s.byTranscript[cid], entry)
	}
}

func (s *claudeDesktopSync) pickChainTitle(chain []string) string {
	for _, cid := range chain {
		if tr := s.catalog.Transcripts[cid]; tr != nil && tr.Title != "" {
			return tr.Title
		}
	}

	for _, cid := range chain {
		if tr := s.catalog.Transcripts[cid]; tr != nil && tr.AITitle != "" {
			return tr.AITitle
		}
	}

	return "New session"
}

func (s *claudeDesktopSync) mergeGroup(tipID string, chain []string, group []*SidebarEntry) {
	pos := func(entry *SidebarEntry) int {
		cli, _ := entry.Data["cliSessionId"].(string)

		return slices.Index(chain, cli)
	}

	keep := group[0]
	for _, cand := range group[1:] {
		if compareMergeCandidate(cand, keep, pos) < 0 {
			keep = cand
		}
	}

	var extra []*SidebarEntry

	for _, entry := range group {
		if entry != keep {
			extra = append(extra, entry)
		}
	}

	title := ""

	for _, cid := range chain {
		if tr := s.catalog.Transcripts[cid]; tr != nil && tr.Title != "" {
			title = tr.Title

			break
		}
	}

	advance := pos(keep) > 0
	keepCLI, _ := keep.Data["cliSessionId"].(string)
	newTip := keepCLI

	if advance || newTip == "" {
		newTip = tipID
	}

	prior := collectPriorIDs(keep, extra, chain[1:], tipID, newTip)
	keepTitle, _ := keep.Data["title"].(string)
	rename := title != "" && strings.HasPrefix(keepTitle, "Recovered - ")

	if !advance && len(extra) == 0 && !rename {
		return
	}

	s.applyGroupMerge(keep, extra, tipID, prior, title, advance, rename)
}

func (s *claudeDesktopSync) applyGroupMerge(
	keep *SidebarEntry,
	extra []*SidebarEntry,
	tipID string,
	prior []string,
	title string,
	advance bool,
	rename bool,
) {
	keep.Dirty = true
	keep.Data["priorCliSessionIds"] = prior

	if rename && title != "" {
		keep.Data["title"] = title
		keep.Data["recoveredBy"] = claudeRecoveredBy
	}

	if advance {
		tip := s.catalog.Transcripts[tipID]
		keep.Data["cliSessionId"] = tipID

		curAct := toInt64(keep.Data["lastActivityAt"])
		if modMS := tip.Modified().UnixMilli(); modMS > curAct {
			keep.Data["lastActivityAt"] = modMS
		}

		keep.Data["lastAssistantUuid"] = nullableString(tip.LastAssistant)
		if tip.LastAssistant != "" {
			keep.Data["lastAssistantCliSessionId"] = tipID
		}
	}

	for _, entry := range extra {
		if entry.Recovered() {
			entry.Removed = true
		}
	}
}

func (s *claudeDesktopSync) linkForks() {
	byTID := map[string]*SidebarEntry{}

	var live []*SidebarEntry

	for _, entry := range s.entries {
		if entry.Removed {
			continue
		}

		live = append(live, entry)
		if cli, _ := entry.Data["cliSessionId"].(string); cli != "" {
			byTID[cli] = entry
		}
	}

	for _, entry := range live {
		if hasNonEmpty(entry.Data, "forkedFromSessionId") ||
			hasNonEmpty(entry.Data, "spawnedFrom") {
			continue
		}

		cli, _ := entry.Data["cliSessionId"].(string)
		if _, ok := s.catalog.Transcripts[cli]; !ok {
			continue
		}

		chain := s.catalog.Chain(cli)
		root := chain[len(chain)-1]
		parentTID := s.catalog.ForkOf[root]
		parent := byTID[parentTID]

		if parent == nil || parent == entry {
			continue
		}

		pTitle, _ := parent.Data["title"].(string)
		eTitle, _ := entry.Data["title"].(string)

		if ClaudeForkTitleRe.MatchString(pTitle) && !ClaudeForkTitleRe.MatchString(eTitle) {
			continue
		}

		entry.Data["forkedFromSessionId"] = parent.Data["sessionId"]
		if ce, ok := s.catalog.CopyEnd[root]; ok {
			entry.Data["forkedAtMessageUuid"] = ce.UUID
		}

		entry.Dirty = true
	}
}

func (s *claudeDesktopSync) save() error {
	for _, entry := range s.entries {
		if entry.Removed {
			if entry.File != "" {
				_ = os.Remove(entry.File)
			}

			continue
		}

		if !entry.Dirty {
			continue
		}

		sid, _ := entry.Data["sessionId"].(string)
		dst := filepath.Join(s.source, sid+".json")

		encoded, err := encodeCompactJSON(entry.Data)
		if err != nil {
			return err
		}

		if err := os.WriteFile(dst, encoded, 0o600); err != nil {
			return err
		}

		if entry.File != "" && entry.File != dst {
			_ = os.Remove(entry.File)
		}
	}

	return nil
}

func (s *claudeDesktopSync) reconcile() error {
	s.gather()
	s.loadState()
	s.repairEntries()
	s.linkForks()

	return s.save()
}

func SyncClaudeDesktop(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	preview bool,
	includeCLI bool,
	days int,
	approvedKeys map[string]bool,
	prompt system.PromptFunc,
) ([]ClaudeSyncAction, error) {
	source := DefaultClaudeSource(p, sys)
	if source == "" {
		return nil, nil
	}

	if !preview {
		findPIDs := func() []int { return sys.MatchingPIDs(ctx, sys.ClaudeProcessNames()) }
		if err := system.EnsureClosed(ctx, sys, "Claude Desktop", findPIDs, prompt); err != nil {
			return nil, err
		}
	}

	live := newClaudeDesktopSync(p, sys, source, days, includeCLI)
	folders := append([]string{source}, live.leaves()...)

	return runStagedClaudeSync(p, sys, live, folders, preview, approvedKeys)
}

func newClaudeDesktopSync(
	p paths.Paths,
	sys system.Adapter,
	source string,
	days int,
	includeCLI bool,
) *claudeDesktopSync {
	return &claudeDesktopSync{
		paths:      p,
		sys:        sys,
		source:     source,
		days:       days,
		includeCLI: includeCLI,
		revived:    map[string]bool{},
	}
}

func runStagedClaudeSync(
	p paths.Paths,
	sys system.Adapter,
	live *claudeDesktopSync,
	folders []string,
	preview bool,
	approvedKeys map[string]bool,
) ([]ClaudeSyncAction, error) {
	tmpDir, err := os.MkdirTemp("", "tether-claude-*")
	if err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmpDir) }()

	stagedPaths, staged, err := stageClaudeFolders(p, folders, tmpDir)
	if err != nil {
		return nil, err
	}

	syncer := newClaudeDesktopSync(stagedPaths, sys, staged[0], live.days, live.includeCLI)
	previous := syncer.syncedManifest()

	if err := syncer.reconcile(); err != nil {
		return nil, err
	}

	planned := planClaudeActions(folders, staged[0], syncer.revived)
	if preview {
		return planned, nil
	}

	approved, rejected := splitApprovedClaude(planned, approvedKeys)
	if err := commitClaudeActions(
		p, live, folders, staged[0], previous, approved, rejected,
	); err != nil {
		return nil, err
	}

	return approved, nil
}

func commitClaudeActions(
	p paths.Paths,
	live *claudeDesktopSync,
	folders []string,
	stagedRoot string,
	previous map[string]int64,
	approved []ClaudeSyncAction,
	rejected []ClaudeSyncAction,
) error {
	cfg := config.Load(p.TetherConfig())
	if err := live.backup(cfg.Sync.BackupKeep); err != nil {
		return err
	}

	if err := live.unlinkLegacyLeaves(); err != nil {
		return err
	}

	applyClaudeActions(folders, stagedRoot, approved, rejected)

	return saveClaudeManifest(p.StateDir, stagedRoot, previous, rejected)
}

func stageClaudeFolders(
	p paths.Paths,
	folders []string,
	staging string,
) (paths.Paths, []string, error) {
	stagedPaths := p
	stagedPaths.TetherHome = filepath.Join(staging, "tether")
	stagedPaths.StateDir = filepath.Join(staging, "state")
	stagedPaths.ClaudeDesktopData = filepath.Join(staging, "desktop")
	stagedPaths.ClaudeGatewayData = filepath.Join(staging, "gateway")
	staged := make([]string, 0, len(folders))

	for _, folder := range folders {
		target := stagedTargetFolder(p, stagedPaths, folder)
		if err := os.MkdirAll(target, 0o750); err != nil {
			return stagedPaths, nil, err
		}

		staged = append(staged, target)
		copyClaudeSessionFiles(folder, target)
	}

	if err := os.MkdirAll(stagedPaths.StateDir, 0o750); err != nil {
		return stagedPaths, nil, err
	}

	srcManifest := filepath.Join(p.StateDir, claudeSyncFile)
	if state.IsFile(srcManifest) {
		_ = state.CopyFile(srcManifest, filepath.Join(stagedPaths.StateDir, claudeSyncFile))
	}

	return stagedPaths, staged, nil
}

func stagedTargetFolder(orig paths.Paths, staged paths.Paths, folder string) string {
	if rel, err := filepath.Rel(orig.GatewaySessions(), folder); err == nil &&
		!strings.HasPrefix(rel, "..") {
		return filepath.Join(staged.GatewaySessions(), rel)
	}

	rel, _ := filepath.Rel(orig.ClaudeSessions(), folder)

	return filepath.Join(staged.ClaudeSessions(), rel)
}

func copyClaudeSessionFiles(srcDir string, dstDir string) {
	for _, pat := range []string{"local_*.json", "deleted_*"} {
		files, _ := filepath.Glob(filepath.Join(srcDir, pat))
		for _, f := range files {
			_ = state.CopyFile(f, filepath.Join(dstDir, filepath.Base(f)))
		}
	}
}

func planClaudeActions(
	folders []string,
	result string,
	revived map[string]bool,
) []ClaudeSyncAction {
	current := map[string][]string{}

	for _, folder := range folders {
		files, _ := filepath.Glob(filepath.Join(folder, "local_*.json"))
		for _, f := range files {
			name := filepath.Base(f)
			current[name] = append(current[name], f)
		}
	}

	wanted := map[string]string{}
	resFiles, _ := filepath.Glob(filepath.Join(result, "local_*.json"))

	for _, f := range resFiles {
		wanted[filepath.Base(f)] = f
	}

	names := unionMapKeys(current, wanted)

	var actions []ClaudeSyncAction

	for _, name := range names {
		copies := current[name]
		wantFile, hasWant := wanted[name]

		switch {
		case !hasWant:
			actions = append(actions, describeClaudeAction("delete", copies[0], false))
		case len(copies) == 0:
			actions = append(actions, describeClaudeAction("create", wantFile, false))
		case revived[name]:
			actions = append(actions, describeClaudeAction("resurrect", wantFile, true))
		case len(copies) < len(folders):
			actions = append(actions, describeClaudeAction("copy", wantFile, false))
		case anyFileDiffers(copies, wantFile):
			actions = append(actions, describeClaudeAction("update", wantFile, false))
		}
	}

	return actions
}

func describeClaudeAction(kind string, file string, conflict bool) ClaudeSyncAction {
	ids := ReadClaudeEntrySessionIDs(file)
	stem := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	title := stem

	if entry := readSidebarEntry(file); entry != nil {
		if t, _ := entry.Data["title"].(string); t != "" {
			title = t
		}
	}

	sid := stem
	if len(ids) > 0 {
		sid = ids[0]
	}

	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}

	return ClaudeSyncAction{
		Kind:      kind,
		Name:      filepath.Base(file),
		SessionID: sid,
		Title:     title,
		IDs:       idSet,
		Conflict:  conflict,
	}
}

func splitApprovedClaude(
	planned []ClaudeSyncAction,
	approvedKeys map[string]bool,
) ([]ClaudeSyncAction, []ClaudeSyncAction) {
	var approved, rejected []ClaudeSyncAction

	for _, act := range planned {
		if approvedKeys == nil || approvedKeys[act.Key()] {
			approved = append(approved, act)
		} else {
			rejected = append(rejected, act)
		}
	}

	return approved, rejected
}

func applyClaudeActions(
	folders []string,
	result string,
	approved []ClaudeSyncAction,
	rejected []ClaudeSyncAction,
) {
	rejectedIDs := map[string]bool{}

	for _, act := range rejected {
		for id := range act.IDs {
			rejectedIDs[id] = true
		}
	}

	markers, _ := filepath.Glob(filepath.Join(result, "deleted_*"))

	for _, folder := range folders {
		for _, act := range approved {
			if act.Kind == "delete" {
				_ = os.Remove(filepath.Join(folder, act.Name))
			} else {
				srcFile := filepath.Join(result, act.Name)
				_ = state.CopyFile(srcFile, filepath.Join(folder, act.Name))
			}

			if act.Kind == "resurrect" {
				for sid := range act.IDs {
					_ = os.Remove(filepath.Join(folder, "deleted_"+sid))
				}
			}
		}

		for _, marker := range markers {
			name := filepath.Base(marker)
			sid := strings.TrimPrefix(name, "deleted_")
			dst := filepath.Join(folder, name)

			if rejectedIDs[sid] || state.Exists(dst) {
				continue
			}

			_ = state.CopyFile(marker, dst)
		}
	}
}

func saveClaudeManifest(
	stateDir string,
	result string,
	previous map[string]int64,
	rejected []ClaudeSyncAction,
) error {
	manifest := map[string]int64{}
	files, _ := filepath.Glob(filepath.Join(result, "local_*.json"))

	for _, f := range files {
		manifest[filepath.Base(f)] = readClaudeEntryActivity(f).activity
	}

	// A rejected change keeps its last synced state, so the next sync offers it again
	for _, act := range rejected {
		delete(manifest, act.Name)

		if prev, ok := previous[act.Name]; ok {
			manifest[act.Name] = prev
		}
	}

	return state.WriteJSONFile(filepath.Join(stateDir, claudeSyncFile), manifest)
}

func chainHasDeleted(chain []string, deleted map[string]bool) bool {
	for _, cid := range chain {
		if deleted[cid] {
			return true
		}
	}

	return false
}

func anyEntryClaimed(group []*SidebarEntry, claimed map[string]bool) bool {
	for _, entry := range group {
		if sid, _ := entry.Data["sessionId"].(string); claimed[sid] {
			return true
		}
	}

	return false
}

func compareMergeCandidate(a *SidebarEntry, b *SidebarEntry, pos func(*SidebarEntry) int) int {
	ra, rb := 0, 0
	if a.Recovered() {
		ra = 1
	}

	if b.Recovered() {
		rb = 1
	}

	if ra != rb {
		return ra - rb
	}

	return pos(a) - pos(b)
}

func collectPriorIDs(
	keep *SidebarEntry,
	extra []*SidebarEntry,
	chainTail []string,
	tipID string,
	newTip string,
) []string {
	var prior []string

	seen := map[string]bool{tipID: true, newTip: true, "": true}

	add := func(ids []string) {
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				prior = append(prior, id)
			}
		}
	}

	add(keep.TranscriptIDs())
	add(chainTail)

	for _, entry := range extra {
		add(entry.TranscriptIDs())
	}

	return prior
}

func encodeCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)

	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func anyFileDiffers(copies []string, wantFile string) bool {
	want, err := os.ReadFile(wantFile)
	if err != nil {
		return true
	}

	for _, f := range copies {
		got, err := os.ReadFile(f)
		if err != nil || !bytes.Equal(got, want) {
			return true
		}
	}

	return false
}

func hasNonEmpty(m map[string]any, key string) bool {
	val, ok := m[key]
	if !ok || val == nil {
		return false
	}

	if s, ok := val.(string); ok {
		return s != ""
	}

	return true
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}

	return s
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		parsed, _ := n.Int64()

		return parsed
	default:
		return 0
	}
}
