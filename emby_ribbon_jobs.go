package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/jobs"
)

type ribbonBatchJobState struct {
	Running   bool   `json:"running"`
	LibraryID string `json:"library_id"`
	Total     int    `json:"total"`
	Scanned   int    `json:"scanned"`
	Applied   int    `json:"applied"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
	Current   string `json:"current,omitempty"`
	Error     string `json:"error,omitempty"`
	DoneAt    int64  `json:"done_at,omitempty"`
}

type ribbonAutoState struct {
	Enabled     bool   `json:"auto_stamp"`
	Running     bool   `json:"running"`
	LastRunAt   int64  `json:"last_run_at,omitempty"`
	LastApplied int    `json:"last_applied"`
	LastScanned int    `json:"last_scanned"`
	LastError   string `json:"last_error,omitempty"`
}

const ribbonAutoSettingKey = "emby_ribbon_auto"

type ribbonService struct {
	db *sql.DB
	em *embyManager
	// Manual, library and automatic jobs share one full-size image slot.
	stampSlot chan struct{}
	jobMu     sync.Mutex
	jobState  ribbonBatchJobState
	autoMu    sync.Mutex
	autoState ribbonAutoState
}

func newRibbonService(db *sql.DB, em *embyManager) *ribbonService {
	svc := &ribbonService{db: db, em: em, stampSlot: make(chan struct{}, 1)}
	if em != nil {
		em.SetOnSync(func(ctx context.Context) { svc.runAutoStamp(ctx, 50) })
	}
	return svc
}

func (svc *ribbonService) hasBackup(itemID string) bool {
	if svc.db == nil || itemID == "" {
		return false
	}
	var n int
	return svc.db.QueryRow(`SELECT COUNT(1) FROM emby_ribbon_backup WHERE item_id = ? AND length(data)>0`, itemID).Scan(&n) == nil && n > 0
}

func (svc *ribbonService) loadBackup(itemID string) ([]byte, string, bool) {
	if svc.db == nil || itemID == "" {
		return nil, "", false
	}
	var data []byte
	var ct string
	if err := svc.db.QueryRow(`SELECT data, content_type FROM emby_ribbon_backup WHERE item_id = ?`, itemID).Scan(&data, &ct); err != nil || len(data) == 0 {
		return nil, "", false
	}
	return data, ct, true
}

// stampOne stamps a single Emby movie poster with the given ribbon ("4k" or "bluray").
// Returns status: "applied" | "skipped" | "failed"
func (svc *ribbonService) stampOne(ctx context.Context, client *emby.Client, itemID, ribbonKind string, force bool) (string, error) {
	if !reSafeEmbyID.MatchString(itemID) {
		return "failed", fmt.Errorf("无效的项目 ID")
	}
	if ribbonKind != emby.Ribbon4K && ribbonKind != emby.RibbonBluRay {
		return "failed", fmt.Errorf("不支持的横标类型: %s", ribbonKind)
	}

	select {
	case svc.stampSlot <- struct{}{}:
		defer func() { <-svc.stampSlot }()
	case <-ctx.Done():
		return "failed", ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return "failed", err
	}
	var sourceBytes []byte
	var sourceCT string
	if orig, ct, ok := svc.loadBackup(itemID); ok {
		// Re-stamp cleanly from original untagged backup
		force = true
		sourceBytes = orig
		sourceCT = ct
	} else {
		raw, ct, err := client.FetchItemImageSized(ctx, itemID, 0)
		if err != nil {
			return "failed", err
		}
		sourceBytes = raw
		sourceCT = ct
	}

	stamped, outCT, err := emby.StampIfNeeded(sourceBytes, ribbonKind, force)
	if err != nil {
		return "failed", err
	}
	if stamped == nil {
		return "skipped", nil
	}
	if svc.db == nil {
		return "failed", fmt.Errorf("数据库未就绪，已停止覆盖")
	}
	_, err = svc.db.ExecContext(ctx, `INSERT INTO emby_ribbon_backup (item_id,content_type,data,ribbon_kind,updated_at)
            VALUES (?,?,?,?,?) ON CONFLICT(item_id) DO UPDATE SET
            ribbon_kind=excluded.ribbon_kind, updated_at=excluded.updated_at`,
		itemID, sourceCT, sourceBytes, ribbonKind, time.Now().Unix())
	if err != nil || !svc.hasBackup(itemID) {
		return "failed", fmt.Errorf("原海报备份失败，已停止覆盖")
	}
	if err := client.UploadItemImage(ctx, itemID, "Primary", outCT, stamped); err != nil {
		return "failed", err
	}
	return "applied", nil
}

func resolveDiscLibrary(ctx context.Context, client *emby.Client) (string, string, error) {
	folders, err := client.ListMediaFolders(ctx)
	if err != nil {
		return "", "", err
	}
	for _, f := range folders {
		if strings.Contains(f.Name, "原盘") {
			return f.ID, f.Name, nil
		}
	}
	for _, f := range folders {
		if strings.Contains(f.Name, "蓝光") {
			return f.ID, f.Name, nil
		}
	}
	return "", "", fmt.Errorf("未在 Emby 中找到「原盘」媒体库")
}

func (svc *ribbonService) loadAutoEnabled() bool {
	if svc.db == nil {
		return false
	}
	var v string
	if err := svc.db.QueryRow(`SELECT value FROM app_setting WHERE key = ?`, ribbonAutoSettingKey).Scan(&v); err != nil {
		return false
	}
	return strings.TrimSpace(v) == "1"
}

func (svc *ribbonService) saveAutoEnabled(enabled bool) error {
	if svc.db == nil {
		return fmt.Errorf("数据库未就绪")
	}
	val := "0"
	if enabled {
		val = "1"
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, err := svc.db.Exec(`INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, ribbonAutoSettingKey, val, nowStr)
	return err
}

func (svc *ribbonService) runAutoStamp(parentCtx context.Context, recentLimit int) {
	if svc.em == nil || !svc.loadAutoEnabled() {
		return
	}
	svc.jobMu.Lock()
	batchBusy := svc.jobState.Running
	svc.jobMu.Unlock()
	if batchBusy {
		return
	}
	svc.autoMu.Lock()
	if svc.autoState.Running {
		svc.autoMu.Unlock()
		return
	}
	svc.autoState.Enabled = true
	svc.autoState.Running = true
	svc.autoState.LastError = ""
	svc.autoMu.Unlock()

	var failure error
	defer func() {
		svc.autoMu.Lock()
		if failure != nil {
			svc.autoState.LastError = failure.Error()
		}
		svc.autoState.Running = false
		svc.autoState.LastRunAt = time.Now().Unix()
		svc.autoMu.Unlock()
	}()

	defer jobs.Recover("auto stamp", &failure)
	ctx, cancel := context.WithTimeout(parentCtx, 3*time.Minute)
	defer cancel()
	client, _, err := svc.em.clientFromConfig(ctx, nil)
	if err != nil {
		failure = err
		return
	}
	libID, _, err := resolveDiscLibrary(ctx, client)
	if err != nil {
		failure = err
		return
	}
	if recentLimit <= 0 || recentLimit > 100 {
		recentLimit = 50
	}
	items, _, err := client.ListLibraryMovies(ctx, libID, 0, recentLimit)
	if err != nil {
		failure = err
		return
	}

	scanned, applied := 0, 0
	for _, it := range items {
		if ctx.Err() != nil {
			failure = ctx.Err()
			return
		}
		if it.PrimaryImageTag == "" {
			continue
		}
		scanned++
		if svc.hasBackup(it.ID) {
			continue
		}
		thumb, _, err := client.FetchItemImageSized(ctx, it.ID, 240)
		if err == nil && emby.DetectThumbnailRibbon(thumb) != "" {
			continue
		}
		status, stampErr := svc.stampOne(ctx, client, it.ID, it.SuggestedRibbon, false)
		if stampErr != nil {
			failure = stampErr
		}
		if status == "applied" {
			applied++
		}
	}

	svc.autoMu.Lock()
	svc.autoState.LastScanned = scanned
	svc.autoState.LastApplied = applied
	svc.autoMu.Unlock()
	if applied > 0 {
		log.Printf("emby auto-ribbon: stamped %d new disc movie(s) (scanned %d)", applied, scanned)
	}
}

func (svc *ribbonService) startBatch(client *emby.Client, libID string) (ribbonBatchJobState, error) {
	svc.jobMu.Lock()
	defer svc.jobMu.Unlock()
	if svc.jobState.Running {
		return svc.jobState, fmt.Errorf("已有扫描打标任务正在运行")
	}
	if !svc.em.background.Go("library stamp", func(ctx context.Context) { svc.runBatch(ctx, client, libID) }) {
		return svc.jobState, context.Canceled
	}
	svc.jobState = ribbonBatchJobState{Running: true, LibraryID: libID}
	return svc.jobState, nil
}

func (svc *ribbonService) runBatch(parent context.Context, client *emby.Client, libID string) {
	var failure error
	defer func() {
		svc.jobMu.Lock()
		defer svc.jobMu.Unlock()
		svc.jobState.Running = false
		svc.jobState.Current = ""
		svc.jobState.DoneAt = time.Now().Unix()
		if failure != nil {
			svc.jobState.Error = failure.Error()
		}
	}()
	defer jobs.Recover("library stamp", &failure)
	ctx, cancel := context.WithTimeout(parent, 20*time.Minute)
	defer cancel()

	const pageSize = 100
	start := 0
	for {
		items, total, err := client.ListLibraryMovies(ctx, libID, start, pageSize)
		if err != nil {
			failure = err
			return
		}
		svc.jobMu.Lock()
		svc.jobState.Total = total
		svc.jobMu.Unlock()

		if len(items) == 0 {
			break
		}
		for _, it := range items {
			if ctx.Err() != nil {
				failure = ctx.Err()
				return
			}
			svc.jobMu.Lock()
			svc.jobState.Current = it.Name
			svc.jobMu.Unlock()

			if it.PrimaryImageTag == "" {
				svc.jobMu.Lock()
				svc.jobState.Scanned++
				svc.jobState.Skipped++
				svc.jobMu.Unlock()
				continue
			}
			// Fast thumbnail pre-check to avoid downloading 2MB full-res posters for already-tagged items
			thumb, _, err := client.FetchItemImageSized(ctx, it.ID, 240)
			if err == nil && emby.DetectThumbnailRibbon(thumb) != "" {
				svc.jobMu.Lock()
				svc.jobState.Scanned++
				svc.jobState.Skipped++
				svc.jobMu.Unlock()
				continue
			}

			status, stampErr := svc.stampOne(ctx, client, it.ID, it.SuggestedRibbon, false)
			if stampErr != nil {
				failure = stampErr
			}
			svc.jobMu.Lock()
			svc.jobState.Scanned++
			switch status {
			case "applied":
				svc.jobState.Applied++
			case "skipped":
				svc.jobState.Skipped++
			default:
				svc.jobState.Failed++
			}
			svc.jobMu.Unlock()
		}
		start += len(items)
		if start >= total {
			break
		}
	}

}
