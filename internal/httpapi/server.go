// Package httpapi serves MyTube's JSON API and embedded SvelteKit SPA.
package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/nav-shubham/mytube-go/internal/config"
	"github.com/nav-shubham/mytube-go/internal/db"
	"github.com/nav-shubham/mytube-go/internal/db/sqlcdb"
	"github.com/nav-shubham/mytube-go/internal/search"
	syncmgr "github.com/nav-shubham/mytube-go/internal/sync"
	"github.com/nav-shubham/mytube-go/internal/youtube"
)

// Deps bundles optional background services used by HTTP handlers.
type Deps struct {
	Config   config.Config
	DB       *db.DB
	Static   fs.FS
	YouTube  *youtube.Client
	Sync     *syncmgr.SyncManager
	Backfill *syncmgr.BackfillManager
	Search   *search.Manager
}

// Server serves HTTP API routes and static SPA files.
type Server struct {
	cfg      config.Config
	db       *db.DB
	static   fs.FS
	yt       *youtube.Client
	sync     *syncmgr.SyncManager
	backfill *syncmgr.BackfillManager
	search   *search.Manager
}

// New constructs a Server with its HTTP handler ready to serve.
func New(deps Deps) http.Handler {
	srch := deps.Search
	if srch == nil {
		srch = search.NewManager(deps.DB)
	}
	s := &Server{
		cfg:      deps.Config,
		db:       deps.DB,
		static:   deps.Static,
		yt:       deps.YouTube,
		sync:     deps.Sync,
		backfill: deps.Backfill,
		search:   srch,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/config", s.handleConfig)
	mux.HandleFunc("GET /api/videos", s.handleListVideos)
	mux.HandleFunc("GET /api/videos/{id}", s.handleVideoDetail)

	// Channels
	mux.HandleFunc("GET /api/channels", s.handleListChannels)
	mux.HandleFunc("POST /api/channels", s.handleAddChannel)
	mux.HandleFunc("PATCH /api/channels/{id}", s.handleUpdateChannel)
	mux.HandleFunc("DELETE /api/channels/{id}", s.handleDeleteChannel)
	mux.HandleFunc("POST /api/channels/{id}/backfill", s.handlePrioritizeChannelBackfill)

	// Playlists
	mux.HandleFunc("GET /api/playlists", s.handleListPlaylists)
	mux.HandleFunc("POST /api/playlists", s.handleAddPlaylist)
	mux.HandleFunc("PATCH /api/playlists/{id}", s.handleUpdatePlaylist)
	mux.HandleFunc("DELETE /api/playlists/{id}", s.handleDeletePlaylist)
	mux.HandleFunc("POST /api/playlists/{id}/sync", s.handleSyncPlaylist)
	mux.HandleFunc("POST /api/playlists/{id}/backfill", s.handlePrioritizePlaylistBackfill)

	// Saved single videos
	mux.HandleFunc("GET /api/saved-videos", s.handleListSavedVideos)
	mux.HandleFunc("POST /api/saved-videos", s.handleAddSavedVideo)
	mux.HandleFunc("DELETE /api/saved-videos/{id}", s.handleRemoveSavedVideo)

	// Smart add & sync & backfill
	mux.HandleFunc("POST /api/add", s.handleSmartAdd)
	mux.HandleFunc("POST /api/sync", s.handleSyncAll)
	mux.HandleFunc("POST /api/sync/{id}", s.handleSyncChannel)
	mux.HandleFunc("GET /api/sync/status", s.handleSyncStatus)
	mux.HandleFunc("GET /api/backfill/status", s.handleBackfillStatus)
	mux.HandleFunc("POST /api/backfill/pause", s.handleBackfillPause)
	mux.HandleFunc("POST /api/backfill/resume", s.handleBackfillResume)

	// Search, synonyms & saved searches
	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/search/suggest", s.handleSearchSuggest)
	mux.HandleFunc("GET /api/search/status", s.handleSearchStatus)
	mux.HandleFunc("GET /api/synonyms", s.handleListSynonyms)
	mux.HandleFunc("POST /api/synonyms", s.handleAddSynonym)
	mux.HandleFunc("DELETE /api/synonyms/{id}", s.handleDeleteSynonym)
	mux.HandleFunc("GET /api/saved-searches", s.handleListSavedSearches)
	mux.HandleFunc("POST /api/saved-searches", s.handleAddSavedSearch)
	mux.HandleFunc("DELETE /api/saved-searches/{id}", s.handleDeleteSavedSearch)

	// Watch state & watch later
	mux.HandleFunc("POST /api/watch/{id}", s.handleSetWatchState)
	mux.HandleFunc("POST /api/watch-later/{id}", s.handleAddWatchLater)
	mux.HandleFunc("DELETE /api/watch-later/{id}", s.handleRemoveWatchLater)

	mux.HandleFunc("/api/", s.handleAPINotFound)
	mux.Handle("/", s.spaHandler())

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writeJSON error: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, out any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(out)
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "API endpoint not found")
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	hasKey := s.cfg.HasAPIKey()
	if s.yt != nil {
		hasKey = s.yt.HasAPIKey()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"has_api_key":                  hasKey,
		"refresh_minutes":              s.cfg.RefreshMinutes,
		"shorts_max_seconds":           s.cfg.ShortsMaxSeconds,
		"backfill_enabled":             s.cfg.BackfillEnabled,
		"backfill_pages_per_batch":     s.cfg.BackfillPagesPerBatch,
		"backfill_delay_seconds":       s.cfg.BackfillDelaySeconds,
		"backfill_batch_pause_seconds": s.cfg.BackfillBatchPauseSeconds,
		"backfill_daily_quota":         s.cfg.BackfillDailyQuota,
	})
}

func (s *Server) handleListVideos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	playlistID := q.Get("playlist")
	if playlistID == "" {
		playlistID = q.Get("list")
	}

	page := parsePositiveInt(q.Get("page"), 1)
	limit := parsePositiveInt(q.Get("limit"), 24)
	if limit > 100 {
		limit = 100
	}

	res, err := s.db.ListVideos(r.Context(), db.VideoFilter{
		ChannelID:      q.Get("channel"),
		PlaylistID:     playlistID,
		GroupName:      q.Get("group"),
		Source:         q.Get("source"),
		SavedOnly:      parseBoolParam(q.Get("saved")),
		WatchLaterOnly: parseBoolParam(q.Get("watch_later")),
		UnwatchedOnly:  parseBoolParam(q.Get("unwatched")),
		IncludeShorts:  parseBoolParam(q.Get("shorts")),
		DateRange:      q.Get("range"),
		Sort:           q.Get("sort"),
		Page:           page,
		Limit:          limit,
	})
	if err != nil {
		log.Printf("list videos failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Failed to load videos")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleVideoDetail(w http.ResponseWriter, r *http.Request) {
	videoID := r.PathValue("id")
	video, err := s.db.Queries.GetVideoDetail(r.Context(), videoID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Video not found in database")
			return
		}
		log.Printf("get video %s failed: %v", videoID, err)
		writeError(w, http.StatusInternalServerError, "Failed to load video")
		return
	}

	moreFromChannel, err := s.db.Queries.GetMoreFromChannel(r.Context(), sqlcdb.GetMoreFromChannelParams{
		ChannelID: video.ChannelID,
		ID:        videoID,
		Limit:     8,
	})
	if err != nil {
		moreFromChannel = []sqlcdb.GetMoreFromChannelRow{}
	}

	latestOther, err := s.db.Queries.GetLatestFromOtherChannels(r.Context(), sqlcdb.GetLatestFromOtherChannelsParams{
		ID:        videoID,
		ChannelID: video.ChannelID,
		Limit:     8,
	})
	if err != nil {
		latestOther = []sqlcdb.GetLatestFromOtherChannelsRow{}
	}

	playlistID := r.URL.Query().Get("playlist")
	if playlistID == "" {
		playlistID = r.URL.Query().Get("list")
	}

	var playlist any
	playlistQueue := []sqlcdb.GetPlaylistQueueRow{}
	if playlistID != "" {
		if pl, err := s.db.Queries.GetPlaylist(r.Context(), playlistID); err == nil {
			playlist = pl
		}
		if queue, err := s.db.Queries.GetPlaylistQueue(r.Context(), playlistID); err == nil {
			playlistQueue = queue
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"video":                   video,
		"more_from_channel":       moreFromChannel,
		"latest_from_my_channels": latestOther,
		"playlist":                playlist,
		"playlist_queue":          playlistQueue,
	})
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := s.db.Queries.ListChannels(r.Context())
	if err != nil {
		log.Printf("list channels failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Failed to load channels")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func (s *Server) handleListPlaylists(w http.ResponseWriter, r *http.Request) {
	playlists, err := s.db.Queries.ListPlaylists(r.Context())
	if err != nil {
		log.Printf("list playlists failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Failed to load playlists")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": playlists})
}

func (s *Server) handleListSavedVideos(w http.ResponseWriter, r *http.Request) {
	saved, err := s.db.Queries.ListSavedVideos(r.Context())
	if err != nil {
		log.Printf("list saved videos failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Failed to load saved videos")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved_videos": saved})
}

func (s *Server) handleSetWatchState(w http.ResponseWriter, r *http.Request) {
	videoID := r.PathValue("id")
	var req struct {
		Watched         *bool  `json:"watched"`
		ProgressSeconds *int64 `json:"progress_seconds"`
	}
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	res, err := s.db.SetWatchState(r.Context(), videoID, req.Watched, req.ProgressSeconds)
	if err != nil {
		log.Printf("set watch state %s failed: %v", videoID, err)
		writeError(w, http.StatusInternalServerError, "Failed to update watch state")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAddWatchLater(w http.ResponseWriter, r *http.Request) {
	videoID := r.PathValue("id")
	if err := s.db.Queries.AddWatchLater(r.Context(), sqlcdb.AddWatchLaterParams{
		VideoID: videoID,
		AddedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		log.Printf("add watch later %s failed: %v", videoID, err)
		writeError(w, http.StatusInternalServerError, "Failed to add to watch later")
		return
	}
	count, _ := s.db.Queries.CountWatchLater(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "in_watch_later": 1, "watch_later_count": count})
}

func (s *Server) handleRemoveWatchLater(w http.ResponseWriter, r *http.Request) {
	videoID := r.PathValue("id")
	if err := s.db.Queries.RemoveWatchLater(r.Context(), videoID); err != nil {
		log.Printf("remove watch later %s failed: %v", videoID, err)
		writeError(w, http.StatusInternalServerError, "Failed to remove from watch later")
		return
	}
	count, _ := s.db.Queries.CountWatchLater(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "in_watch_later": 0, "watch_later_count": count})
}

func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}

		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			s.serveIndex(w, r)
			return
		}

		if info, err := fs.Stat(s.static, clean); err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}

		// SPA fallback so refreshing /watch/<id> or /channels serves index.html.
		if !strings.Contains(path.Base(clean), ".") {
			s.serveIndex(w, r)
			return
		}

		http.NotFound(w, r)
	})
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		http.Error(w, "Frontend bundle missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(data)
}

func parsePositiveInt(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return fallback
	}
	return v
}

func parseBoolParam(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}
