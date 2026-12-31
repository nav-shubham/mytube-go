// Package syncmgr coordinates periodic incremental YouTube sync and resumable
// round-robin historical backfill.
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

// Status represents the current state of background/manual sync.
type Status struct {
	IsSyncing       bool   `json:"is_syncing"`
	LastSyncedAt    string `json:"last_synced_at"`
	LastError       string `json:"last_error"`
	QuotaExceeded   bool   `json:"quota_exceeded"`
	CurrentItem     string `json:"current_item"`
	ProgressMessage string `json:"progress_message"`
	HasAPIKey       bool   `json:"has_api_key"`
	RefreshMinutes  int    `json:"refresh_minutes"`
}

// SyncManager runs incremental channel and playlist syncs against YouTube Data API v3.
type SyncManager struct {
	db               *db.DB
	yt               *youtube.Client
	refreshMinutes   int
	shortsMaxSeconds int64
	onVideosSynced   func()

	mu              sync.Mutex
	runMu           sync.Mutex
	isSyncing       bool
	lastSyncedAt    string
	lastError       string
	quotaExceeded   bool
	currentItem     string
	progressMessage string
	loopCount       int

	wakeCh chan struct{}
}

// NewSyncManager constructs a SyncManager.
func NewSyncManager(database *db.DB, yt *youtube.Client, refreshMinutes int, shortsMaxSeconds int64, onVideosSynced func()) *SyncManager {
	if refreshMinutes < 1 {
		refreshMinutes = 60
	}
	if shortsMaxSeconds <= 0 {
		shortsMaxSeconds = 60
	}
	return &SyncManager{
		db:               database,
		yt:               yt,
		refreshMinutes:   refreshMinutes,
		shortsMaxSeconds: shortsMaxSeconds,
		onVideosSynced:   onVideosSynced,
		progressMessage:  "Idle",
		wakeCh:           make(chan struct{}, 1),
	}
}

// Status returns a snapshot of the sync manager state.
func (m *SyncManager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{
		IsSyncing:       m.isSyncing,
		LastSyncedAt:    m.lastSyncedAt,
		LastError:       m.lastError,
		QuotaExceeded:   m.quotaExceeded,
		CurrentItem:     m.currentItem,
		ProgressMessage: m.progressMessage,
		HasAPIKey:       m.yt.HasAPIKey(),
		RefreshMinutes:  m.refreshMinutes,
	}
}

// Start runs the periodic sync loop until ctx is canceled.
func (m *SyncManager) Start(ctx context.Context) {
	go func() {
		// Short grace period so the HTTP server binds immediately.
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}

		if m.yt.HasAPIKey() {
			m.SyncAll(ctx, false)
		}

		ticker := time.NewTicker(time.Duration(m.refreshMinutes) * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.loopCount++
				every := 1440 / m.refreshMinutes
				if every < 1 {
					every = 1
				}
				fullPlaylist := m.loopCount%every == 0
				if m.yt.HasAPIKey() {
					m.SyncAll(ctx, fullPlaylist)
				}
			case <-m.wakeCh:
			}
		}
	}()
}

// Trigger starts an asynchronous sync if one is not already running.
func (m *SyncManager) Trigger(ctx context.Context, channelID, playlistID string, fullHistory bool) bool {
	m.mu.Lock()
	if m.isSyncing {
		m.mu.Unlock()
		return false
	}
	m.isSyncing = true
	m.mu.Unlock()

	go func() {
		switch {
		case playlistID != "":
			m.syncPlaylistLocked(ctx, playlistID, fullHistory)
		case channelID != "":
			m.syncChannelLocked(ctx, channelID, fullHistory)
		default:
			m.syncAllLocked(ctx, fullHistory)
		}
	}()
	return true
}

// SyncAll syncs all channels and playlists sequentially.
func (m *SyncManager) SyncAll(ctx context.Context, fullPlaylistCheck bool) {
	m.mu.Lock()
	if m.isSyncing {
		m.mu.Unlock()
		return
	}
	m.isSyncing = true
	m.mu.Unlock()
	m.syncAllLocked(ctx, fullPlaylistCheck)
}

func (m *SyncManager) setState(fn func()) {
	m.mu.Lock()
	fn()
	m.mu.Unlock()
}

func (m *SyncManager) notifySynced() {
	if m.onVideosSynced != nil {
		m.onVideosSynced()
	}
}

func (m *SyncManager) finish() {
	m.setState(func() {
		m.isSyncing = false
		m.currentItem = ""
	})
}

func (m *SyncManager) syncChannelLocked(ctx context.Context, channelID string, fullHistory bool) {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	defer m.finish()

	if !m.yt.HasAPIKey() {
		m.setState(func() { m.lastError = youtube.ErrInvalidKey.Error() })
		return
	}

	ch, err := m.db.Queries.GetChannel(ctx, channelID)
	if err != nil {
		m.setState(func() { m.lastError = fmt.Sprintf("channel %s not found", channelID) })
		return
	}

	m.setState(func() {
		m.currentItem = ch.Title
		m.progressMessage = "Syncing channel " + ch.Title + "..."
	})

	var existing map[string]struct{}
	if !fullHistory {
		existing, _ = m.db.ChannelExistingVideoIDs(ctx, channelID)
	}
	maxVideos := 0
	if len(existing) == 0 && !fullHistory {
		// Brand-new channel: grab latest 50 now, let backfill fetch the rest.
		maxVideos = 50
	}

	videos, err := m.yt.FetchPlaylistVideos(ctx, ch.UploadsPlaylistID, existing, maxVideos, fullHistory, m.shortsMaxSeconds)
	if err != nil {
		m.handleErr(ch.Title, err)
		return
	}

	if len(videos) > 0 {
		if err := m.db.UpsertVideos(ctx, videos); err != nil {
			m.handleErr(ch.Title, err)
			return
		}
		m.notifySynced()
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = m.db.UpdateChannel(ctx, channelID, nil, nil, &now)
	m.setState(func() {
		m.lastSyncedAt = now
		m.quotaExceeded = false
		m.lastError = ""
		m.progressMessage = fmt.Sprintf("Synced %d videos from %s", len(videos), ch.Title)
	})
}

func (m *SyncManager) syncPlaylistLocked(ctx context.Context, playlistID string, fullSync bool) {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	defer m.finish()

	if !m.yt.HasAPIKey() {
		m.setState(func() { m.lastError = youtube.ErrInvalidKey.Error() })
		return
	}

	pl, err := m.db.Queries.GetPlaylist(ctx, playlistID)
	if err != nil {
		m.setState(func() { m.lastError = fmt.Sprintf("playlist %s not found", playlistID) })
		return
	}

	m.setState(func() {
		m.currentItem = pl.Title
		m.progressMessage = "Syncing playlist " + pl.Title + "..."
	})

	var existing map[string]struct{}
	if !fullSync {
		existing, _ = m.db.PlaylistExistingVideoIDs(ctx, playlistID)
	}

	videos, err := m.yt.FetchPlaylistVideos(ctx, playlistID, existing, 0, fullSync, m.shortsMaxSeconds)
	if err != nil {
		m.handleErr(pl.Title, err)
		return
	}

	if len(videos) > 0 || fullSync {
		if err := m.db.SyncPlaylistVideos(ctx, playlistID, videos, fullSync); err != nil {
			m.handleErr(pl.Title, err)
			return
		}
		m.notifySynced()
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = m.db.UpdatePlaylist(ctx, playlistID, nil, &now)
	m.setState(func() {
		m.lastSyncedAt = now
		m.quotaExceeded = false
		m.lastError = ""
		m.progressMessage = fmt.Sprintf("Synced %d videos from playlist %s", len(videos), pl.Title)
	})
}

func (m *SyncManager) syncAllLocked(ctx context.Context, fullPlaylistCheck bool) {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	defer m.finish()

	if !m.yt.HasAPIKey() {
		m.setState(func() { m.lastError = youtube.ErrInvalidKey.Error() })
		return
	}

	channels, err := m.db.Queries.ListChannels(ctx)
	if err != nil {
		m.handleErr("channels", err)
		return
	}
	playlists, err := m.db.Queries.ListPlaylists(ctx)
	if err != nil {
		m.handleErr("playlists", err)
		return
	}

	total := len(channels) + len(playlists)
	if total == 0 {
		m.setState(func() { m.progressMessage = "Nothing to sync" })
		return
	}

	m.setState(func() { m.lastError = "" })
	syncedCount := 0
	step := 0

	for _, ch := range channels {
		if ctx.Err() != nil {
			return
		}
		step++
		m.setState(func() {
			m.currentItem = ch.Title
			m.progressMessage = fmt.Sprintf("[%d/%d] Channel: %s...", step, total, ch.Title)
		})

		existing, _ := m.db.ChannelExistingVideoIDs(ctx, ch.ID)
		maxVideos := 0
		if len(existing) == 0 {
			maxVideos = 50
		}

		videos, err := m.yt.FetchPlaylistVideos(ctx, ch.UploadsPlaylistID, existing, maxVideos, false, m.shortsMaxSeconds)
		if err != nil {
			m.handleErr(ch.Title, err)
			if errors.Is(err, youtube.ErrQuotaExceeded) || errors.Is(err, youtube.ErrInvalidKey) {
				return
			}
			continue
		}
		if len(videos) > 0 {
			if err := m.db.UpsertVideos(ctx, videos); err != nil {
				log.Printf("sync upsert videos for %s: %v", ch.Title, err)
				continue
			}
			syncedCount += len(videos)
			m.notifySynced()
		}
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = m.db.UpdateChannel(ctx, ch.ID, nil, nil, &now)
	}

	for _, pl := range playlists {
		if ctx.Err() != nil {
			return
		}
		step++
		m.setState(func() {
			m.currentItem = pl.Title
			m.progressMessage = fmt.Sprintf("[%d/%d] Playlist: %s...", step, total, pl.Title)
		})

		var existing map[string]struct{}
		if !fullPlaylistCheck {
			existing, _ = m.db.PlaylistExistingVideoIDs(ctx, pl.ID)
		}
		videos, err := m.yt.FetchPlaylistVideos(ctx, pl.ID, existing, 0, fullPlaylistCheck, m.shortsMaxSeconds)
		if err != nil {
			m.handleErr(pl.Title, err)
			if errors.Is(err, youtube.ErrQuotaExceeded) || errors.Is(err, youtube.ErrInvalidKey) {
				return
			}
			continue
		}
		if len(videos) > 0 || fullPlaylistCheck {
			if err := m.db.SyncPlaylistVideos(ctx, pl.ID, videos, fullPlaylistCheck); err != nil {
				log.Printf("sync playlist %s: %v", pl.Title, err)
				continue
			}
			syncedCount += len(videos)
			m.notifySynced()
		}
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = m.db.UpdatePlaylist(ctx, pl.ID, nil, &now)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	m.setState(func() {
		m.lastSyncedAt = now
		m.quotaExceeded = false
		m.progressMessage = fmt.Sprintf("Sync complete. %d videos processed.", syncedCount)
	})
}

func (m *SyncManager) handleErr(label string, err error) {
	m.setState(func() {
		switch {
		case errors.Is(err, youtube.ErrQuotaExceeded):
			m.quotaExceeded = true
			m.lastError = err.Error()
			m.progressMessage = "Quota exceeded"
		case errors.Is(err, youtube.ErrInvalidKey):
			m.lastError = err.Error()
			m.progressMessage = "Invalid API key"
		default:
			m.lastError = fmt.Sprintf("Error syncing %s: %v", label, err)
			m.progressMessage = "Failed to sync " + label
		}
	})
}
