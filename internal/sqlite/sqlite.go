package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	sqlite3 "modernc.org/sqlite"
)

type backuper interface {
	NewBackup(dst string) (*sqlite3.Backup, error)
}

func OpenRO(dbPath string) (*sql.DB, error) {
	slash := filepath.ToSlash(dbPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}

	uri := "file://" + (&url.URL{Path: slash}).EscapedPath() + "?mode=ro"

	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, fmt.Errorf("open read-only sqlite %s: %w", dbPath, err)
	}

	db.SetMaxOpenConns(1)

	return db, nil
}

func OpenRW(dbPath string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return nil, fmt.Errorf("create sqlite parent %s: %w", dbPath, err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}

	db.SetMaxOpenConns(1)

	return db, nil
}

func BackupTo(ctx context.Context, srcPath string, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return fmt.Errorf("create backup directory for %s: %w", dstPath, err)
	}

	srcDB, err := OpenRO(srcPath)
	if err != nil {
		return err
	}

	defer func() { _ = srcDB.Close() }()

	conn, err := srcDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire sqlite connection: %w", err)
	}

	defer func() { _ = conn.Close() }()

	return conn.Raw(func(driverConn any) error {
		bck, ok := driverConn.(backuper)
		if !ok {
			return fmt.Errorf("sqlite driver does not support online backup")
		}

		job, err := bck.NewBackup(dstPath)
		if err != nil {
			return fmt.Errorf("start sqlite backup %s -> %s: %w", srcPath, dstPath, err)
		}

		_, stepErr := job.Step(-1)
		finishErr := job.Finish()

		if stepErr != nil {
			return fmt.Errorf("copy sqlite pages %s -> %s: %w", srcPath, dstPath, stepErr)
		}

		return finishErr
	})
}

func BackupTimestamped(
	ctx context.Context,
	dbPath string,
	backupRoot string,
	prefix string,
) (string, error) {
	stamp := time.Now().UTC().Format("20060102-150405")
	dest := filepath.Join(backupRoot, fmt.Sprintf("%s-%s", prefix, stamp), filepath.Base(dbPath))

	if err := BackupTo(ctx, dbPath, dest); err != nil {
		return "", err
	}

	return dest, nil
}

func TableNames(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, fmt.Errorf("list sqlite tables: %w", err)
	}

	defer func() { _ = rows.Close() }()

	names := make(map[string]bool)

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan table name: %w", err)
		}

		names[name] = true
	}

	return names, rows.Err()
}

func ColumnNames(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return nil, fmt.Errorf("inspect columns for %s: %w", table, err)
	}

	defer func() { _ = rows.Close() }()

	var cols []string

	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)

		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			return nil, fmt.Errorf("scan column for %s: %w", table, err)
		}

		cols = append(cols, name)
	}

	return cols, rows.Err()
}

func ScanRowMap(rows *sql.Rows, cols []string) (map[string]any, error) {
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))

	for i := range vals {
		ptrs[i] = &vals[i]
	}

	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}

	row := make(map[string]any, len(cols))
	for i, name := range cols {
		if b, ok := vals[i].([]byte); ok {
			row[name] = string(b)
		} else {
			row[name] = vals[i]
		}
	}

	return row, nil
}
