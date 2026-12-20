package workspace

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zirachw/tether"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
)

type BundleEntry struct {
	ArchivePath string `json:"path"`
	Scope       string `json:"scope"`
	SHA256      string `json:"sha256"`
	Size        int    `json:"size"`
	MtimeUTC    string `json:"mtime_utc"`
}

type BundleManifest struct {
	SchemaVersion   int           `json:"schema_version"`
	CreatedAt       string        `json:"created_at"`
	SourceOS        string        `json:"source_os"`
	SourceHost      string        `json:"source_host"`
	TetherVersion   string        `json:"tether_version"`
	IncludeMachine  bool          `json:"include_machine"`
	IncludeSessions bool          `json:"include_sessions"`
	Files           []BundleEntry `json:"files"`
}

type ImportAction struct {
	ArchivePath string
	Scope       string
	Status      string
	Dest        string
}

type bundleSource struct {
	src     string
	arcPath string
	scope   string
}

const (
	bundleSchemaVersion = 1
	bundleManifestName  = "manifest.json"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func collectTetherFiles(p paths.Paths, includeMachine bool) []bundleSource {
	var collected []bundleSource

	_ = filepath.WalkDir(p.TetherHome, func(curr string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}

		if d.IsDir() {
			if curr != p.TetherHome && ignoredDirs[d.Name()] {
				return filepath.SkipDir
			}

			return nil
		}

		rel, err := filepath.Rel(p.TetherHome, curr)
		if err != nil {
			return nil
		}

		relSlash := filepath.ToSlash(rel)
		scope := "shared"

		if relSlash == "machine.md" {
			scope = "machine_local"

			if !includeMachine {
				return nil
			}
		}

		collected = append(collected, bundleSource{
			src: curr, arcPath: "tether/" + relSlash, scope: scope,
		})

		return nil
	})

	sort.Slice(collected, func(i, j int) bool {
		return collected[i].arcPath < collected[j].arcPath
	})

	return collected
}

func collectSessionFiles(p paths.Paths) []bundleSource {
	var collected []bundleSource

	claudePattern := filepath.Join(p.ClaudeProjects(), "*", "*.jsonl")
	if entries, err := filepath.Glob(claudePattern); err == nil {
		sort.Strings(entries)

		for _, item := range entries {
			if rel, err := filepath.Rel(p.ClaudeProjects(), item); err == nil {
				collected = append(collected, bundleSource{
					src:     item,
					arcPath: "sessions/claude/" + filepath.ToSlash(rel),
					scope:   "session",
				})
			}
		}
	}

	_ = filepath.WalkDir(p.CodexSessions(), func(curr string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}

		if rel, err := filepath.Rel(p.CodexSessions(), curr); err == nil {
			collected = append(collected, bundleSource{
				src:     curr,
				arcPath: "sessions/codex/" + filepath.ToSlash(rel),
				scope:   "session",
			})
		}

		return nil
	})

	return collected
}

func ExportBundle(
	p paths.Paths,
	outputDir string,
	includeMachine bool,
	includeSessions bool,
) (string, error) {
	info, err := os.Stat(p.TetherHome)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("nothing to export: %s does not exist", p.TetherHome)
	}

	targetDir := outputDir
	if targetDir == "" {
		cwd, _ := os.Getwd()
		targetDir = filepath.Join(cwd, "bundles")
	}

	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return "", fmt.Errorf("create bundle dir: %w", err)
	}

	now := time.Now().UTC()
	archive := filepath.Join(
		targetDir,
		fmt.Sprintf("tether-bundle-%s.zip", now.Format("20060102-150405")),
	)
	items := collectTetherFiles(p, includeMachine)

	if includeSessions {
		items = append(items, collectSessionFiles(p)...)
	}

	if err := writeBundleZip(archive, p, items, now, includeMachine, includeSessions); err != nil {
		return "", err
	}

	return archive, nil
}

func writeBundleZip(
	archive string,
	p paths.Paths,
	items []bundleSource,
	now time.Time,
	includeMachine bool,
	includeSessions bool,
) error {
	outFile, err := os.Create(archive)
	if err != nil {
		return fmt.Errorf("create bundle archive: %w", err)
	}

	defer func() { _ = outFile.Close() }()

	zw := zip.NewWriter(outFile)

	entries, err := writeBundleItems(zw, items, now)
	if err != nil {
		_ = zw.Close()

		return err
	}

	host, _ := os.Hostname()
	manifest := BundleManifest{
		SchemaVersion:   bundleSchemaVersion,
		CreatedAt:       now.Format(time.RFC3339),
		SourceOS:        p.SystemName,
		SourceHost:      host,
		TetherVersion:   tether.Version,
		IncludeMachine:  includeMachine,
		IncludeSessions: includeSessions,
		Files:           entries,
	}

	if err := writeBundleManifest(zw, manifest); err != nil {
		_ = zw.Close()

		return err
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("finalize zip: %w", err)
	}

	return nil
}

func writeBundleItems(
	zw *zip.Writer,
	items []bundleSource,
	now time.Time,
) ([]BundleEntry, error) {
	entries := make([]BundleEntry, 0, len(items))

	for _, item := range items {
		raw, err := os.ReadFile(item.src)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", item.src, err)
		}

		w, err := zw.Create(item.arcPath)
		if err != nil {
			return nil, fmt.Errorf("write zip entry %s: %w", item.arcPath, err)
		}

		if _, err := w.Write(raw); err != nil {
			return nil, err
		}

		mtime := now.Format(time.RFC3339)
		if fi, err := os.Stat(item.src); err == nil {
			mtime = fi.ModTime().UTC().Format(time.RFC3339)
		}

		entries = append(entries, BundleEntry{
			ArchivePath: item.arcPath,
			Scope:       item.scope,
			SHA256:      sha256Hex(raw),
			Size:        len(raw),
			MtimeUTC:    mtime,
		})
	}

	return entries, nil
}

func writeBundleManifest(zw *zip.Writer, manifest BundleManifest) error {
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	mw, err := zw.Create(bundleManifestName)
	if err != nil {
		return err
	}

	_, err = mw.Write(append(encoded, '\n'))

	return err
}

func destinationFor(entry BundleEntry, p paths.Paths) (string, error) {
	cleaned := filepath.ToSlash(entry.ArchivePath)
	if cleaned == "" || strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "..") {
		return "", fmt.Errorf("refusing unsafe archive entry: %s", entry.ArchivePath)
	}

	parts := strings.Split(cleaned, "/")

	var (
		root string
		dest string
	)

	switch {
	case len(parts) >= 2 && parts[0] == "tether":
		root = p.TetherHome
		dest = filepath.Join(append([]string{p.TetherHome}, parts[1:]...)...)
	case len(parts) >= 3 && parts[0] == "sessions" && parts[1] == "claude":
		root = p.ClaudeProjects()
		dest = filepath.Join(append([]string{p.ClaudeProjects()}, parts[2:]...)...)
	case len(parts) >= 3 && parts[0] == "sessions" && parts[1] == "codex":
		root = p.CodexSessions()
		dest = filepath.Join(append([]string{p.CodexSessions()}, parts[2:]...)...)
	default:
		return "", fmt.Errorf("unsupported archive path prefix: %s", entry.ArchivePath)
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}

	absDest, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}

	rel, err := filepath.Rel(absRoot, absDest)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("refusing unsafe archive entry: %s", entry.ArchivePath)
	}

	return absDest, nil
}

func ImportBundle(
	bundlePath string,
	p paths.Paths,
	preview bool,
	force bool,
	includeMachine bool,
	includeSessions bool,
) ([]ImportAction, error) {
	manifest, payloads, err := readVerifiedBundle(bundlePath)
	if err != nil {
		return nil, err
	}

	keep := config.Load(p.TetherConfig()).Sync.BackupKeep
	backup := state.NewRunBackup(p.Home, p.BackupsDir(), "import", keep)

	var actions []ImportAction

	for _, entry := range manifest.Files {
		dest, err := destinationFor(entry, p)
		if err != nil {
			return nil, err
		}

		status := classifyBundleAction(entry, dest, includeMachine, includeSessions, force)
		actions = append(actions, ImportAction{
			ArchivePath: entry.ArchivePath,
			Scope:       entry.Scope,
			Status:      status,
			Dest:        dest,
		})

		if preview || (status != "create" && status != "update") {
			continue
		}

		if err := writeRestoredFile(backup, dest, payloads[entry.ArchivePath]); err != nil {
			return actions, err
		}
	}

	return actions, nil
}

func readVerifiedBundle(bundlePath string) (BundleManifest, map[string][]byte, error) {
	zr, err := zip.OpenReader(bundlePath)
	if err != nil {
		return BundleManifest{}, nil, fmt.Errorf("open bundle %s: %w", bundlePath, err)
	}

	defer func() { _ = zr.Close() }()

	byName := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		byName[f.Name] = f
	}

	manifest, err := parseBundleManifest(byName)
	if err != nil {
		return BundleManifest{}, nil, err
	}

	payloads := make(map[string][]byte, len(manifest.Files))
	for _, entry := range manifest.Files {
		zf, ok := byName[entry.ArchivePath]
		if !ok {
			return BundleManifest{}, nil, fmt.Errorf(
				"bundle missing manifest file: %s", entry.ArchivePath,
			)
		}

		data, err := readZipFile(zf)
		if err != nil {
			return BundleManifest{}, nil, fmt.Errorf(
				"read archive entry %s: %w", entry.ArchivePath, err,
			)
		}

		if sha256Hex(data) != entry.SHA256 {
			return BundleManifest{}, nil, fmt.Errorf(
				"checksum mismatch for bundle entry: %s", entry.ArchivePath,
			)
		}

		payloads[entry.ArchivePath] = data
	}

	return manifest, payloads, nil
}

func parseBundleManifest(byName map[string]*zip.File) (BundleManifest, error) {
	mf, ok := byName[bundleManifestName]
	if !ok {
		return BundleManifest{}, fmt.Errorf("bundle is missing %s", bundleManifestName)
	}

	rawManifest, err := readZipFile(mf)
	if err != nil {
		return BundleManifest{}, fmt.Errorf("read %s: %w", bundleManifestName, err)
	}

	var manifest BundleManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return BundleManifest{}, fmt.Errorf("invalid %s: %w", bundleManifestName, err)
	}

	if manifest.SchemaVersion != bundleSchemaVersion {
		return BundleManifest{}, fmt.Errorf(
			"unsupported bundle schema_version: %d", manifest.SchemaVersion,
		)
	}

	return manifest, nil
}

func writeRestoredFile(backup *state.RunBackup, dest string, data []byte) error {
	if err := backup.Save(dest); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}

	return os.WriteFile(dest, data, 0o600)
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}

	defer func() { _ = rc.Close() }()

	return io.ReadAll(rc)
}

func classifyBundleAction(
	entry BundleEntry,
	dest string,
	includeMachine bool,
	includeSessions bool,
	force bool,
) string {
	if entry.Scope == "machine_local" && !includeMachine {
		return "skipped-machine"
	}

	if entry.Scope == "session" && !includeSessions {
		return "skipped-session"
	}

	info, err := os.Stat(dest)
	if err != nil {
		return "create"
	}

	if existing, err := os.ReadFile(dest); err == nil && sha256Hex(existing) == entry.SHA256 {
		return "identical"
	}

	if !force {
		if arcTime, err := time.Parse(time.RFC3339, entry.MtimeUTC); err == nil {
			if info.ModTime().UTC().After(arcTime.Add(time.Second)) {
				return "conflict"
			}
		}
	}

	return "update"
}
