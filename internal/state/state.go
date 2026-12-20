package state

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type RunBackup struct {
	Home       string
	BackupsDir string
	Prefix     string
	Keep       int
	Stamp      string
}

func NewRunBackup(home string, backupsDir string, prefix string, keep int) *RunBackup {
	return &RunBackup{
		Home:       home,
		BackupsDir: backupsDir,
		Prefix:     prefix,
		Keep:       keep,
		Stamp:      time.Now().UTC().Format("20060102-150405"),
	}
}

func (b *RunBackup) Save(source string) error {
	info, err := os.Stat(source)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		return fmt.Errorf("stat backup source %s: %w", source, err)
	}

	tail := relativeTail(source, b.Home)
	dest := filepath.Join(b.BackupsDir, fmt.Sprintf("%s-%s", b.Prefix, b.Stamp), tail)

	// Two runs can share one second, and the first copy is the original.
	if _, err := os.Stat(dest); err == nil {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}

	if info.IsDir() {
		if err := CopyDir(source, dest, nil); err != nil {
			return err
		}
	} else {
		if err := CopyFile(source, dest); err != nil {
			return err
		}
	}

	return PruneBackups(b.BackupsDir, b.Prefix, b.Keep)
}

func relativeTail(source string, home string) string {
	if home != "" {
		rel, err := filepath.Rel(home, source)
		if err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
			return rel
		}
	}

	vol := filepath.VolumeName(source)
	trimmed := strings.TrimPrefix(source, vol)

	return strings.TrimLeft(trimmed, `/\`)
}

func ReadJSONDict(filePath string) map[string]any {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return map[string]any{}
	}

	text := strings.TrimPrefix(string(raw), "\ufeff")

	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil || out == nil {
		return map[string]any{}
	}

	return out
}

func ReadJSONFile(filePath string, dst any) error {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	text := strings.TrimPrefix(string(raw), "\ufeff")

	return json.Unmarshal([]byte(text), dst)
}

func WriteJSONFile(filePath string, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON for %s: %w", filePath, err)
	}

	if err := os.MkdirAll(filepath.Dir(filePath), 0o750); err != nil {
		return fmt.Errorf("create directory for %s: %w", filePath, err)
	}

	return os.WriteFile(filePath, append(encoded, '\n'), 0o600)
}

func PruneBackups(backupRoot string, prefix string, keep int) error {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		return fmt.Errorf("read backup directory %s: %w", backupRoot, err)
	}

	pattern := regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `-\d{8}-\d{6}$`)

	var matched []string

	for _, entry := range entries {
		if pattern.MatchString(entry.Name()) {
			matched = append(matched, entry.Name())
		}
	}

	sort.Sort(sort.Reverse(sort.StringSlice(matched)))

	limit := max(keep, 1)
	if len(matched) <= limit {
		return nil
	}

	for _, name := range matched[limit:] {
		if err := os.RemoveAll(filepath.Join(backupRoot, name)); err != nil {
			return fmt.Errorf("prune old backup %s: %w", name, err)
		}
	}

	return nil
}

func IsDir(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.IsDir()
}

func IsFile(path string) bool {
	info, err := os.Stat(path)

	return err == nil && !info.IsDir()
}

func Exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func CopyFile(src string, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat %s: %w", src, err)
	}

	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}

	defer func() { _ = in.Close() }()

	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return fmt.Errorf("create parent for %s: %w", dst, err)
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}

	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()

		return fmt.Errorf("copy %s to %s: %w", src, dst, err)
	}

	if err := out.Close(); err != nil {
		return fmt.Errorf("close %s: %w", dst, err)
	}

	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())

	return nil
}

func CopyDir(src string, dst string, ignore func(name string) bool) error {
	return filepath.WalkDir(src, func(curr string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		rel, err := filepath.Rel(src, curr)
		if err != nil {
			return err
		}

		if rel == "." {
			return os.MkdirAll(dst, 0o750)
		}

		if ignore != nil && ignore(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}

			return nil
		}

		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}

		return CopyFile(curr, target)
	})
}
