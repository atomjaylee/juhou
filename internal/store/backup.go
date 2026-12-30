package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// VACUUM INTO includes committed WAL changes. Publish only a checked, complete file.
func backup(ctx context.Context, db *sql.DB, dir, name string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", tmp.Name()); err != nil {
		return err
	}
	if err := checkBackup(ctx, tmp.Name()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

func checkBackup(ctx context.Context, path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	copyDB, err := sql.Open("sqlite", fileURL(absolute)+"?mode=ro")
	if err != nil {
		return err
	}
	defer copyDB.Close()
	var status string
	if err := copyDB.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&status); err != nil {
		return err
	}
	if status != "ok" {
		return fmt.Errorf("backup check: %s", status)
	}
	return nil
}

// DailyBackup rotates only the application's dated files, never pre-upgrade copies.
func DailyBackup(ctx context.Context, db *sql.DB, path string, now time.Time) error {
	dir := path + ".backups"
	name := "daily-" + now.UTC().Format(time.DateOnly) + ".db"
	if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
		if err := backup(ctx, db, dir, name); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var older []string
	for _, file := range files {
		n := file.Name()
		if !file.Type().IsRegular() || n >= name || !strings.HasPrefix(n, "daily-") || !strings.HasSuffix(n, ".db") {
			continue
		}
		if _, err := time.Parse(time.DateOnly, strings.TrimSuffix(strings.TrimPrefix(n, "daily-"), ".db")); err == nil {
			older = append(older, n)
		}
	}
	for len(older) > 2 {
		if err := os.Remove(filepath.Join(dir, older[0])); err != nil {
			return err
		}
		older = older[1:]
	}
	return nil
}
