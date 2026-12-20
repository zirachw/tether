package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
)

type SkillState struct {
	Name    string
	Status  string
	Harness string
	Detail  string
}

type canonicalSkill struct {
	bucket string
	folder string
	hash   string
	mtime  int64
}

const skillsManifestFile = "skills-sync.json"

var (
	skillBuckets = []string{"private", "public"}
	ignoredDirs  = map[string]bool{
		"__pycache__":   true,
		".ruff_cache":   true,
		".pytest_cache": true,
		".git":          true,
	}
)

func skillFingerprint(skillDir string) (string, int64) {
	var files []string

	_ = filepath.WalkDir(skillDir, func(curr string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}

		if d.IsDir() {
			if curr != skillDir && ignoredDirs[d.Name()] {
				return filepath.SkipDir
			}

			return nil
		}

		files = append(files, curr)

		return nil
	})

	sort.Strings(files)

	h := sha256.New()

	var newest int64

	for _, file := range files {
		rel, err := filepath.Rel(skillDir, file)
		if err != nil {
			continue
		}

		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		_, _ = h.Write([]byte(filepath.ToSlash(rel)))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})

		if info, err := os.Stat(file); err == nil {
			if ts := info.ModTime().UnixNano(); ts > newest {
				newest = ts
			}
		}
	}

	return hex.EncodeToString(h.Sum(nil)), newest
}

func listSkillDirs(root string) map[string]string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return map[string]string{}
	}

	found := map[string]string{}

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		folder := filepath.Join(root, entry.Name())
		if state.IsFile(filepath.Join(folder, "SKILL.md")) {
			found[entry.Name()] = folder
		}
	}

	return found
}

func listCanonicalSkills(p paths.Paths) (map[string]canonicalSkill, error) {
	found := map[string]canonicalSkill{}

	for _, bucket := range skillBuckets {
		bucketRoot := filepath.Join(p.TetherSkills(), bucket)
		for name, folder := range listSkillDirs(bucketRoot) {
			if _, exists := found[name]; exists {
				return nil, fmt.Errorf(
					"duplicate skill %q exists in both private/ and public/", name,
				)
			}

			hash, mtime := skillFingerprint(folder)
			found[name] = canonicalSkill{bucket: bucket, folder: folder, hash: hash, mtime: mtime}
		}
	}

	return found, nil
}

func copySkill(src string, dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("remove old skill %s: %w", dst, err)
	}

	return state.CopyDir(src, dst, func(name string) bool { return ignoredDirs[name] })
}

func InspectSkills(p paths.Paths) ([]SkillState, error) {
	canonical, err := listCanonicalSkills(p)
	if err != nil {
		return nil, err
	}

	var states []SkillState
	for _, h := range InstalledHarnesses(p) {
		states = append(states, inspectHarnessSkills(h, canonical)...)
	}

	return states, nil
}

func inspectHarnessSkills(h Harness, canonical map[string]canonicalSkill) []SkillState {
	installed := listSkillDirs(h.Skills)

	var states []SkillState

	for _, name := range sortedKeys(canonical) {
		c := canonical[name]
		folder, exists := installed[name]

		if !exists {
			states = append(states, SkillState{
				Name:    name,
				Status:  "missing",
				Harness: h.Name,
				Detail:  fmt.Sprintf("not installed (%s)", c.bucket),
			})

			continue
		}

		states = append(states, classifyInstalledSkill(h.Name, name, folder, c))
	}

	for _, name := range sortedKeys(installed) {
		if _, ok := canonical[name]; !ok {
			states = append(states, SkillState{
				Name:    name,
				Status:  "harness-only",
				Harness: h.Name,
				Detail:  "unmanaged",
			})
		}
	}

	return states
}

func classifyInstalledSkill(
	harness string,
	name string,
	folder string,
	c canonicalSkill,
) SkillState {
	hHash, hMtime := skillFingerprint(folder)
	if hHash == c.hash {
		return SkillState{
			Name: name, Status: "synced", Harness: harness, Detail: "matches " + c.bucket,
		}
	}

	if hMtime > c.mtime {
		return SkillState{
			Name:    name,
			Status:  "drifted-newer",
			Harness: harness,
			Detail:  "harness newer than " + c.bucket,
		}
	}

	return SkillState{
		Name: name, Status: "outdated", Harness: harness, Detail: c.bucket + " is newer",
	}
}

func SyncSkills(p paths.Paths, preview bool, pull bool) ([]SkillState, error) {
	canonical, err := listCanonicalSkills(p)
	if err != nil {
		return nil, err
	}

	manifestPath := filepath.Join(p.StateDir, skillsManifestFile)
	managed := loadStringSetMap(manifestPath)
	keep := config.Load(p.TetherConfig()).Sync.BackupKeep
	backup := state.NewRunBackup(p.Home, p.BackupsDir(), "skills", keep)

	var actions []SkillState
	if pull {
		actions, err = pullAllSkills(p, canonical, managed, backup, preview)
	} else {
		actions, err = pushAllSkills(p, canonical, managed, backup, preview)
	}

	if err != nil {
		return actions, err
	}

	if !preview {
		if err := saveStringSetMap(manifestPath, managed); err != nil {
			return actions, err
		}
	}

	return actions, nil
}

func pullAllSkills(
	p paths.Paths,
	canonical map[string]canonicalSkill,
	managed map[string]map[string]bool,
	backup *state.RunBackup,
	preview bool,
) ([]SkillState, error) {
	var actions []SkillState

	for _, h := range InstalledHarnesses(p) {
		installed := listSkillDirs(h.Skills)
		for _, name := range sortedKeys(installed) {
			act, err := pullOneSkill(
				p, h.Name, name, installed[name], canonical, managed, backup, preview,
			)
			if err != nil {
				return actions, err
			}

			if act != nil {
				actions = append(actions, *act)
			}
		}
	}

	return actions, nil
}

func pullOneSkill(
	p paths.Paths,
	harness string,
	name string,
	folder string,
	canonical map[string]canonicalSkill,
	managed map[string]map[string]bool,
	backup *state.RunBackup,
	preview bool,
) (*SkillState, error) {
	hHash, hMtime := skillFingerprint(folder)
	bucket := "private"

	if existing, ok := canonical[name]; ok {
		bucket = existing.bucket
		if hHash == existing.hash || hMtime <= existing.mtime {
			return nil, nil
		}
	}

	act := &SkillState{
		Name:    name,
		Status:  "pulled",
		Harness: harness,
		Detail:  "copied to " + bucket,
	}

	if preview {
		return act, nil
	}

	destRoot := filepath.Join(p.TetherSkills(), bucket)
	dest := filepath.Join(destRoot, name)

	if err := os.MkdirAll(destRoot, 0o750); err != nil {
		return act, err
	}

	if err := backup.Save(dest); err != nil {
		return act, err
	}

	if err := copySkill(folder, dest); err != nil {
		return act, err
	}

	canonical[name] = canonicalSkill{bucket: bucket, folder: dest, hash: hHash, mtime: hMtime}

	if managed[harness] == nil {
		managed[harness] = map[string]bool{}
	}

	managed[harness][name] = true

	return act, nil
}

func pushAllSkills(
	p paths.Paths,
	canonical map[string]canonicalSkill,
	managed map[string]map[string]bool,
	backup *state.RunBackup,
	preview bool,
) ([]SkillState, error) {
	var actions []SkillState

	for _, h := range InstalledHarnesses(p) {
		installed := listSkillDirs(h.Skills)
		previous := managed[h.Name]
		written := map[string]bool{}

		pushed, err := pushHarnessSkills(
			h, canonical, installed, previous, written, backup, preview,
		)
		actions = append(actions, pushed...)

		if err != nil {
			return actions, err
		}

		removed, err := removeStaleSkills(h, canonical, installed, previous, backup, preview)
		actions = append(actions, removed...)

		if err != nil {
			return actions, err
		}

		managed[h.Name] = written
	}

	return actions, nil
}

func pushHarnessSkills(
	h Harness,
	canonical map[string]canonicalSkill,
	installed map[string]string,
	previous map[string]bool,
	written map[string]bool,
	backup *state.RunBackup,
	preview bool,
) ([]SkillState, error) {
	var actions []SkillState

	for _, name := range sortedKeys(canonical) {
		c := canonical[name]
		act, shouldCopy := evaluateSkillPush(h.Name, name, c, installed, previous, written)

		if act != nil {
			actions = append(actions, *act)
		}

		if !shouldCopy || preview {
			continue
		}

		dest := filepath.Join(h.Skills, name)
		if err := os.MkdirAll(h.Skills, 0o750); err != nil {
			return actions, err
		}

		if err := backup.Save(dest); err != nil {
			return actions, err
		}

		if err := copySkill(c.folder, dest); err != nil {
			return actions, err
		}
	}

	return actions, nil
}

func evaluateSkillPush(
	harness string,
	name string,
	c canonicalSkill,
	installed map[string]string,
	previous map[string]bool,
	written map[string]bool,
) (*SkillState, bool) {
	if folder, exists := installed[name]; exists {
		hHash, hMtime := skillFingerprint(folder)
		if hHash == c.hash {
			written[name] = true

			return nil, false
		}

		if !previous[name] {
			return &SkillState{
				Name:    name,
				Status:  "conflict",
				Harness: harness,
				Detail:  "harness has its own skill with this name, rename one of them",
			}, false
		}

		written[name] = true
		if hMtime > c.mtime {
			return &SkillState{
				Name:    name,
				Status:  "conflict",
				Harness: harness,
				Detail: fmt.Sprintf(
					"harness copy is newer than %s, run pull-skills first", c.bucket,
				),
			}, false
		}
	}

	written[name] = true

	return &SkillState{
		Name:    name,
		Status:  "copied",
		Harness: harness,
		Detail:  "updated from " + c.bucket,
	}, true
}

func removeStaleSkills(
	h Harness,
	canonical map[string]canonicalSkill,
	installed map[string]string,
	previous map[string]bool,
	backup *state.RunBackup,
	preview bool,
) ([]SkillState, error) {
	var actions []SkillState

	for _, stale := range sortedKeys(previous) {
		if _, ok := canonical[stale]; ok {
			continue
		}

		folder, exists := installed[stale]
		if !exists {
			continue
		}

		actions = append(actions, SkillState{
			Name:    stale,
			Status:  "removed",
			Harness: h.Name,
			Detail:  "deleted in canonical",
		})

		if !preview {
			if err := backup.Save(folder); err != nil {
				return actions, err
			}

			if err := os.RemoveAll(folder); err != nil {
				return actions, err
			}
		}
	}

	return actions, nil
}
