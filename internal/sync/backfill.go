package syncmgr

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nav-shubham/mytube-go/internal/db"
	"github.com/nav-shubham/mytube-go/internal/youtube"
)

// BackfillConfig configures throttling and daily quota guardrails.
type BackfillConfig struct {
	Enabled           bool
	PagesPerBatch     int
	DelaySeconds      int
	BatchPauseSeconds int
	DailyQuota        int64
	ShortsMaxSeconds  int64
}

// BackfillStatus is returned by /api/backfill/status.
type BackfillStatus struct {
	Enabled            bool               `json:"enabled"`
	Status             string             `json:"status"` // disabled|idle|running|paused|paused_quota|all_done
	IsRunning          bool               `json:"is_running"`
	IsPaused           bool               `json:"is_paused"`
	QuotaExceeded      bool               `json:"quota_exceeded"`
	QuotaUsedToday     int64              `json:"quota_used_today"`
	QuotaLimit         int64              `json:"quota_limit"`
	CurrentItem        string             `json:"current_item"`
	ProgressMessage    string             `json:"progress_message"`
	SecondsToNextBatch int64              `json:"seconds_to_next_batch"`
	Summary            db.BackfillSummary `json:"summary"`
}

type priorityItem struct {
	targetType string
	targetID   string
}

// BackfillManager fetches full channel/playlist histories round-robin with
// persistent page tokens and strict daily quota limits.
type BackfillManager struct {
	db             *db.DB
	yt             *youtube.Client
	cfg            BackfillConfig
	onBatchIndexed func()

	mu                 sync.Mutex
	isRunning          bool
	isPaused           bool
	quotaExceeded      bool
	lastQuotaCheckDate string
	currentItem        string
	progressMessage    string
	nextBatchAt        time.Time
	priority           []priorityItem

	wakeCh chan struct{}
}

// NewBackfillManager constructs a BackfillManager.
func NewBackfillManager(database *db.DB, yt *youtube.Client, cfg BackfillConfig, onBatch func()) *BackfillManager {
	if cfg.PagesPerBatch < 1 {
		cfg.PagesPerBatch = 4
	}
	if cfg.DelaySeconds < 0 {
		cfg.DelaySeconds = 0
	}
	if cfg.BatchPauseSeconds < 0 {
		cfg.BatchPauseSeconds = 60
	}
	if cfg.DailyQuota < 100 {
		cfg.DailyQuota = 6000
	}
	if cfg.ShortsMaxSeconds <= 0 {
		cfg.ShortsMaxSeconds = 60
	}
	return &BackfillManager{
		db:                 database,
		yt:                 yt,
		cfg:                cfg,
		onBatchIndexed:     onBatch,
		lastQuotaCheckDate: db.PTDateString(),
		progressMessage:    "Idle",
		wakeCh:             make(chan struct{}, 1),
	}
}

// Start launches the background backfill worker until ctx is canceled.
func (b *BackfillManager) Start(ctx context.Context) {
	if !b.cfg.Enabled {
		return
	}
	go b.loop(ctx)
}

func (b *BackfillManager) wake() {
	select {
	case b.wakeCh <- struct{}{}:
	default:
	}
}

// Pause pauses backfill between pages.
func (b *BackfillManager) Pause() {
	b.mu.Lock()
	b.isPaused = true
	b.progressMessage = "Backfill paused by user"
	b.mu.Unlock()
	b.wake()
}

// Resume unpauses backfill.
func (b *BackfillManager) Resume() {
	b.mu.Lock()
	b.isPaused = false
	b.progressMessage = "Resuming backfill..."
	b.mu.Unlock()
	b.wake()
}

// Prioritize moves a channel or playlist to the front of the backfill queue.
func (b *BackfillManager) Prioritize(ctx context.Context, targetType, targetID string) error {
	if err := b.db.ResetTargetBackfill(ctx, targetType, targetID); err != nil {
		return err
	}
	b.mu.Lock()
	filtered := b.priority[:0]
	for _, it := range b.priority {
		if it.targetType != targetType || it.targetID != targetID {
			filtered = append(filtered, it)
		}
	}
	b.priority = append([]priorityItem{{targetType: targetType, targetID: targetID}}, filtered...)
	b.mu.Unlock()
	b.wake()
	return nil
}

// Status returns a UI-ready snapshot of backfill state.
func (b *BackfillManager) Status(ctx context.Context) BackfillStatus {
	summary, _ := b.db.BackfillSummary(ctx)
	used, _ := b.db.TodayQuotaUsage(ctx)

	b.mu.Lock()
	defer b.mu.Unlock()

	var nextIn int64
	if !b.nextBatchAt.IsZero() && time.Now().Before(b.nextBatchAt) {
		nextIn = int64(time.Until(b.nextBatchAt).Seconds())
	}

	display := "idle"
	switch {
	case !b.cfg.Enabled:
		display = "disabled"
	case b.isPaused:
		display = "paused"
	case b.quotaExceeded || used >= b.cfg.DailyQuota:
		display = "paused_quota"
	case b.isRunning:
		display = "running"
	case summary.TotalItems > 0 && summary.DoneItems == summary.TotalItems:
		display = "all_done"
	}

	return BackfillStatus{
		Enabled:            b.cfg.Enabled,
		Status:             display,
		IsRunning:          b.isRunning,
		IsPaused:           b.isPaused,
		QuotaExceeded:      b.quotaExceeded,
		QuotaUsedToday:     used,
		QuotaLimit:         b.cfg.DailyQuota,
		CurrentItem:        b.currentItem,
		ProgressMessage:    b.progressMessage,
		SecondsToNextBatch: nextIn,
		Summary:            summary,
	}
}

func (b *BackfillManager) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-b.wakeCh:
		return false
	case <-t.C:
		return true
	}
}

func (b *BackfillManager) nextTarget(ctx context.Context) (*db.BackfillTarget, error) {
	b.mu.Lock()
	for len(b.priority) > 0 {
		it := b.priority[0]
		b.priority = b.priority[1:]
		b.mu.Unlock()
		switch it.targetType {
		case "channel":
			if ch, err := b.db.Queries.GetChannel(ctx, it.targetID); err == nil && ch.UploadsPlaylistID != "" {
				return &db.BackfillTarget{
					Type:          "channel",
					ID:            ch.ID,
					Title:         ch.Title,
					PlaylistID:    ch.UploadsPlaylistID,
					Status:        ch.BackfillStatus,
					NextPageToken: ch.BackfillNextPageToken,
					FetchedCount:  ch.BackfillFetchedCount,
					TotalCount:    ch.BackfillTotalCount,
				}, nil
			}
		case "playlist":
			if pl, err := b.db.Queries.GetPlaylist(ctx, it.targetID); err == nil {
				return &db.BackfillTarget{
					Type:          "playlist",
					ID:            pl.ID,
					Title:         pl.Title,
					PlaylistID:    pl.ID,
					Status:        pl.BackfillStatus,
					NextPageToken: pl.BackfillNextPageToken,
					FetchedCount:  pl.BackfillFetchedCount,
					TotalCount:    pl.BackfillTotalCount,
				}, nil
			}
		}
		b.mu.Lock()
	}
	b.mu.Unlock()

	targets, err := b.db.PendingBackfillTargets(ctx)
	if err != nil || len(targets) == 0 {
		return nil, err
	}
	return &targets[0], nil
}

func (b *BackfillManager) loop(ctx context.Context) {
	if !b.sleep(ctx, 4*time.Second) && ctx.Err() != nil {
		return
	}
	for ctx.Err() == nil {
		if !b.yt.HasAPIKey() {
			b.mu.Lock()
			b.progressMessage = "YouTube API key not configured"
			b.mu.Unlock()
			b.sleep(ctx, 60*time.Second)
			continue
		}

		b.mu.Lock()
		paused := b.isPaused
		todayPT := db.PTDateString()
		if todayPT != b.lastQuotaCheckDate {
			b.lastQuotaCheckDate = todayPT
			b.quotaExceeded = false
		}
		quotaHit := b.quotaExceeded
		b.mu.Unlock()

		if paused {
			b.mu.Lock()
			b.isRunning = false
			b.mu.Unlock()
			b.sleep(ctx, 10*time.Second)
			continue
		}

		used, _ := b.db.TodayQuotaUsage(ctx)
		if quotaHit || used >= b.cfg.DailyQuota {
			wait := db.SecondsUntilPTMidnight()
			b.mu.Lock()
			b.isRunning = false
			b.progressMessage = fmt.Sprintf("Quota pause (%d/%d units). Resumes at midnight PT.", used, b.cfg.DailyQuota)
			b.mu.Unlock()
			b.sleep(ctx, wait)
			b.mu.Lock()
			b.quotaExceeded = false
			b.mu.Unlock()
			continue
		}

		target, err := b.nextTarget(ctx)
		if err != nil {
			log.Printf("backfill target query error: %v", err)
			b.sleep(ctx, 30*time.Second)
			continue
		}
		if target == nil {
			b.mu.Lock()
			b.isRunning = false
			b.currentItem = ""
			b.progressMessage = "All channels and playlists complete."
			b.mu.Unlock()
			b.sleep(ctx, 30*time.Second)
			continue
		}

		b.processBatch(ctx, *target)
	}
}

func (b *BackfillManager) processBatch(ctx context.Context, target db.BackfillTarget) {
	b.mu.Lock()
	b.isRunning = true
	b.currentItem = target.Title
	b.progressMessage = "Backfilling " + target.Title + "..."
	b.mu.Unlock()

	_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "running", nil, 0, nil)
	nextToken := target.NextPageToken
	batchErr := false
	reachedEnd := false

	for i := 0; i < b.cfg.PagesPerBatch; i++ {
		b.mu.Lock()
		paused := b.isPaused
		b.mu.Unlock()
		if ctx.Err() != nil || paused {
			_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "pending", &nextToken, 0, nil)
			b.mu.Lock()
			b.isRunning = false
			b.mu.Unlock()
			return
		}

		if used, _ := b.db.TodayQuotaUsage(ctx); used >= b.cfg.DailyQuota {
			_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "pending", &nextToken, 0, nil)
			break
		}

		page, err := b.yt.FetchPlaylistPage(ctx, target.PlaylistID, nextToken, b.cfg.ShortsMaxSeconds)
		if err != nil {
			switch {
			case errors.Is(err, youtube.ErrQuotaExceeded):
				b.mu.Lock()
				b.quotaExceeded = true
				b.progressMessage = "YouTube API quota exceeded. Paused until reset."
				b.mu.Unlock()
				_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "pending", &nextToken, 0, nil)
			case errors.Is(err, youtube.ErrInvalidKey):
				b.mu.Lock()
				b.isPaused = true
				b.progressMessage = err.Error()
				b.mu.Unlock()
				_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "error", &nextToken, 0, nil)
			default:
				log.Printf("backfill page error for %s: %v", target.Title, err)
				_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "error", &nextToken, 0, nil)
			}
			batchErr = true
			break
		}

		nextToken = page.NextPageToken
		total := page.TotalResults
		if len(page.Items) > 0 {
			var saveErr error
			if target.Type == "playlist" {
				saveErr = b.db.SyncPlaylistVideos(ctx, target.ID, page.Items, false)
			} else {
				saveErr = b.db.UpsertVideos(ctx, page.Items)
			}
			if saveErr != nil {
				log.Printf("backfill save error for %s: %v", target.Title, saveErr)
				_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "error", &nextToken, 0, nil)
				batchErr = true
				break
			}
			if b.onBatchIndexed != nil {
				b.onBatchIndexed()
			}
		}

		if nextToken == "" {
			empty := ""
			_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "done", &empty, int64(len(page.Items)), &total)
			reachedEnd = true
			break
		}

		_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "running", &nextToken, int64(len(page.Items)), &total)
		if i < b.cfg.PagesPerBatch-1 && b.cfg.DelaySeconds > 0 {
			b.mu.Lock()
			b.progressMessage = fmt.Sprintf("Backfilling %s (page %d/%d)...", target.Title, i+1, b.cfg.PagesPerBatch)
			b.mu.Unlock()
			if !b.sleep(ctx, time.Duration(b.cfg.DelaySeconds)*time.Second) {
				_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "pending", &nextToken, 0, nil)
				b.mu.Lock()
				b.isRunning = false
				b.mu.Unlock()
				return
			}
		}
	}

	if !batchErr && !reachedEnd {
		_ = b.db.UpdateBackfillProgress(ctx, target.Type, target.ID, "pending", &nextToken, 0, nil)
	}

	pause := time.Duration(b.cfg.BatchPauseSeconds) * time.Second
	b.mu.Lock()
	b.isRunning = false
	b.nextBatchAt = time.Now().Add(pause)
	b.progressMessage = fmt.Sprintf("Batch finished for %s. Next batch in %ds.", target.Title, b.cfg.BatchPauseSeconds)
	b.mu.Unlock()

	b.sleep(ctx, pause)
	b.mu.Lock()
	b.nextBatchAt = time.Time{}
	b.mu.Unlock()
}
