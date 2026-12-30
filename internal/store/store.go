// Package store owns SQLite initialization and versioned schema changes.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

func fileURL(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	return u.String()
}

func Open(path string) (*sql.DB, error) {
	dsn := path
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		path = absolute
		dsn = fileURL(path) + "?_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initialize(db, path); err != nil {
		db.Close()
		return nil, err
	}
	if path != ":memory:" {
		db.SetMaxOpenConns(4)
	}
	return db, nil
}

func initialize(db *sql.DB, path string) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion || version < 0 {
		return fmt.Errorf("unsupported database version %d (expected %d)", version, schemaVersion)
	}
	if path != ":memory:" {
		if version < schemaVersion {
			var existing bool
			if err := db.QueryRow("SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table')").Scan(&existing); err != nil {
				return err
			}
			if existing {
				name := fmt.Sprintf("before-v%d-%s.db", schemaVersion, time.Now().UTC().Format("20060102T150405.000000000"))
				if err := backup(context.Background(), db, path+".backups", name); err != nil {
					return fmt.Errorf("backup before migration: %w", err)
				}
			}
		}
		var mode string
		if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil || !strings.EqualFold(mode, "wal") {
			return fmt.Errorf("enable SQLite WAL (mode %q): %v", mode, err)
		}
	}
	if version == schemaVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if version == 0 {
		if err := migrateV1(tx); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func migrateV1(tx *sql.Tx) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS source_snapshot (
		id TEXT PRIMARY KEY NOT NULL, last_success TEXT,
		payload TEXT NOT NULL DEFAULT '[]', failed INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS user_pref (
		work_key TEXT PRIMARY KEY NOT NULL,
		state TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		watched_ep INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	hasWatchedEp, err := hasColumn(tx, "user_pref", "watched_ep")
	if err != nil {
		return err
	}
	if !hasWatchedEp {
		if _, err := tx.Exec(`ALTER TABLE user_pref ADD COLUMN watched_ep INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS app_setting (
		key TEXT PRIMARY KEY NOT NULL,
		value TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE IF EXISTS lists_kv_cache`); err != nil {
		return err
	}
	var legacy bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'iqiyi_snapshot')`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO source_snapshot (id, last_success, payload, failed)
			SELECT 'iqiyi', last_success, payload, failed FROM iqiyi_snapshot WHERE id = 1`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS emby_banner_backup (
			library_id TEXT PRIMARY KEY,
			content_type TEXT NOT NULL,
			data BLOB NOT NULL,
			updated_at INTEGER NOT NULL
		)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS emby_ribbon_backup (
			item_id TEXT PRIMARY KEY,
			content_type TEXT NOT NULL,
			data BLOB NOT NULL,
			ribbon_kind TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		)`); err != nil {
		return err
	}
	return nil
}

func hasColumn(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
