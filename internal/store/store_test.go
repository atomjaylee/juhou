package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func legacyDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old ?#.db")
	db, err := sql.Open("sqlite", fileURL(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE user_pref(work_key TEXT PRIMARY KEY,state TEXT,title TEXT,updated_at TEXT); INSERT INTO user_pref VALUES ('sample','watching','film','today')"); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUpgradeAndBackup(t *testing.T) {
	path := legacyDB(t)
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var episode, version int
	if err := db.QueryRow("SELECT watched_ep FROM user_pref WHERE work_key='sample'").Scan(&episode); err != nil || episode != 0 {
		t.Fatal(episode, err)
	}
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != schemaVersion {
		t.Fatal(version, err)
	}
	if _, err := db.Exec("UPDATE user_pref SET watched_ep=7; INSERT INTO emby_ribbon_backup VALUES('sample','image/jpeg',x'010203','4k',0)"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	for day := 0; day <= 4; day++ {
		if err := DailyBackup(t.Context(), db, path, now.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("UPDATE user_pref SET watched_ep=9"); err != nil {
		t.Fatal(err)
	}
	if err := DailyBackup(t.Context(), db, path, now.AddDate(0, 0, 4)); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(path + ".backups")
	if err != nil || len(files) != 4 {
		t.Fatalf("files=%v err=%v", files, err)
	}
	for _, file := range files {
		name := file.Name()
		info, err := file.Info()
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("permissions %s", name)
		}
		backup, err := sql.Open("sqlite", fileURL(filepath.Join(path+".backups", name))+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer backup.Close()
		if err := backup.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
			t.Fatal(err)
		}
		if version == 0 {
			var title string
			if err := backup.QueryRow("SELECT title FROM user_pref").Scan(&title); err != nil || title != "film" {
				t.Fatal(title, err)
			}
			continue
		}
		if name < "daily-2026-12-12.db" {
			t.Fatal(name)
		}
		var data string
		if err := backup.QueryRow("SELECT watched_ep,hex(data) FROM user_pref,emby_ribbon_backup").Scan(&episode, &data); err != nil || episode != 7 || data != "010203" {
			t.Fatal(episode, data, err)
		}
	}
}

func TestBackupFailurePreventsMigration(t *testing.T) {
	path := legacyDB(t)
	if err := os.WriteFile(path+".backups", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(path); err == nil {
		db.Close()
		t.Fatal("upgraded without backup")
	}
	db, err := sql.Open("sqlite", fileURL(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 0 {
		t.Fatal(err, version)
	}
}

func TestCheckConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		conn, err := db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var syncMode int
		if err := conn.QueryRowContext(t.Context(), "PRAGMA synchronous").Scan(&syncMode); err != nil || syncMode != 2 {
			t.Fatal(syncMode, err)
		}
	}
	db.Close()
}

func TestNewerSchema(t *testing.T) {
	path := legacyDB(t)
	db, err := sql.Open("sqlite", fileURL(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = Open(path); err == nil {
		db.Close()
		t.Fatal("opened newer schema")
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	path := legacyDB(t)
	db, err := sql.Open("sqlite", fileURL(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE iqiyi_snapshot(missing TEXT)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = Open(path); err == nil {
		db.Close()
		t.Fatal("incomplete legacy table accepted")
	}
	db, err = sql.Open("sqlite", fileURL(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('user_pref') WHERE name='watched_ep'").Scan(&n); err != nil || n != 0 {
		t.Fatal("partial schema persisted", n, err)
	}
}
