package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/nav-shubham/mytube-go/internal/youtube"
)

func (s *Server) requireYouTubeKey(w http.ResponseWriter) bool {
	if s.yt == nil || !s.yt.HasAPIKey() {
		writeError(w, http.StatusBadRequest, "YouTube API key is not configured in .env.")
		return false
	}
	return true
}

func writeYouTubeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, youtube.ErrChannelNotFound),
		errors.Is(err, youtube.ErrPlaylistNotFound),
		errors.Is(err, youtube.ErrVideoNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, youtube.ErrQuotaExceeded):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, youtube.ErrInvalidKey):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func (s *Server) handleAddChannel(w http.ResponseWriter, r *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	var req struct {
		Input     string `json:"input"`
		URL       string `json:"url"`
		Handle    string `json:"handle"`
		GroupName string `json:"group_name"`
		MaxVideos int64  `json:"max_videos"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	raw := firstNonEmpty(req.Input, req.URL, req.Handle)
	if raw == "" {
		writeError(w, http.StatusBadRequest, "Channel URL, handle, or ID is required.")
		return
	}
	s.addChannelFlow(w, r, raw, req.GroupName, req.MaxVideos, false)
}

func (s *Server) addChannelFlow(w http.ResponseWriter, r *http.Request, raw, group string, maxVideos int64, smartWrap bool) {
	resolved, err := s.yt.ResolveChannel(r.Context(), raw)
	if err != nil {
		writeYouTubeErr(w, err)
		return
	}
	if existing, err := s.db.Queries.GetChannel(r.Context(), resolved.ID); err == nil {
		msg := fmt.Sprintf("Channel '%s' is already in your channels.", existing.Title)
		if smartWrap {
			writeJSON(w, http.StatusOK, map[string]any{"type": "channel", "message": msg, "item": existing, "already_added": true})
		} else {
			writeJSON(w, http.StatusOK, map[string]any{"message": msg, "channel": existing, "already_added": true})
		}
		return
	}

	if err := s.db.AddChannel(r.Context(), resolved, strings.TrimSpace(group), maxVideos); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to save channel")
		return
	}
	if s.sync != nil {
		s.sync.Trigger(context.Background(), resolved.ID, "", false)
	}
	ch, _ := s.db.Queries.GetChannel(r.Context(), resolved.ID)
	msg := fmt.Sprintf("Channel '%s' added. Initial sync started.", resolved.Title)
	if smartWrap {
		writeJSON(w, http.StatusCreated, map[string]any{"type": "channel", "message": msg, "item": ch, "already_added": false})
	} else {
		writeJSON(w, http.StatusCreated, map[string]any{"message": msg, "channel": ch, "already_added": false})
	}
}

func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		GroupName *string `json:"group_name"`
		MaxVideos *int64  `json:"max_videos"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	ok, err := s.db.UpdateChannel(r.Context(), id, req.GroupName, req.MaxVideos, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update channel")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "Channel not found")
		return
	}
	ch, _ := s.db.Queries.GetChannel(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "channel": ch})
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ch, err := s.db.Queries.GetChannel(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Channel not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "Failed to load channel")
		return
	}
	if _, err := s.db.DeleteChannel(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to delete channel")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("Channel '%s' removed.", ch.Title)})
}

func (s *Server) handleAddPlaylist(w http.ResponseWriter, r *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	var req struct {
		Input      string `json:"input"`
		URL        string `json:"url"`
		PlaylistID string `json:"playlist_id"`
		GroupName  string `json:"group_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	raw := firstNonEmpty(req.Input, req.URL, req.PlaylistID)
	if raw == "" {
		writeError(w, http.StatusBadRequest, "Playlist URL or ID is required.")
		return
	}
	parsed := youtube.ParseURLTarget(raw)
	plID := parsed.PlaylistID
	if plID == "" {
		plID = raw
	}
	s.addPlaylistFlow(w, r, plID, req.GroupName, false)
}

func (s *Server) addPlaylistFlow(w http.ResponseWriter, r *http.Request, plID, group string, smartWrap bool) {
	if existing, err := s.db.Queries.GetPlaylist(r.Context(), plID); err == nil {
		msg := fmt.Sprintf("Playlist '%s' is already in your playlists.", existing.Title)
		if smartWrap {
			writeJSON(w, http.StatusOK, map[string]any{"type": "playlist", "message": msg, "item": existing, "already_added": true})
		} else {
			writeJSON(w, http.StatusOK, map[string]any{"message": msg, "playlist": existing, "already_added": true})
		}
		return
	}
	details, err := s.yt.FetchPlaylistDetails(r.Context(), plID)
	if err != nil {
		writeYouTubeErr(w, err)
		return
	}
	if err := s.db.AddPlaylist(r.Context(), details, strings.TrimSpace(group)); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to save playlist")
		return
	}
	if s.sync != nil {
		s.sync.Trigger(context.Background(), "", details.ID, true)
	}
	pl, _ := s.db.Queries.GetPlaylist(r.Context(), details.ID)
	msg := fmt.Sprintf("Playlist '%s' added. Syncing videos in background.", details.Title)
	if smartWrap {
		writeJSON(w, http.StatusCreated, map[string]any{"type": "playlist", "message": msg, "item": pl, "already_added": false})
	} else {
		writeJSON(w, http.StatusCreated, map[string]any{"message": msg, "playlist": pl, "already_added": false})
	}
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		GroupName *string `json:"group_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	ok, err := s.db.UpdatePlaylist(r.Context(), id, req.GroupName, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update playlist")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	pl, _ := s.db.Queries.GetPlaylist(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "playlist": pl})
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pl, err := s.db.Queries.GetPlaylist(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Playlist not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "Failed to load playlist")
		return
	}
	if _, err := s.db.DeletePlaylist(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to delete playlist")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("Playlist '%s' removed.", pl.Title)})
}

func (s *Server) handleAddSavedVideo(w http.ResponseWriter, r *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	var req struct {
		Input     string `json:"input"`
		URL       string `json:"url"`
		VideoID   string `json:"video_id"`
		GroupName string `json:"group_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	raw := firstNonEmpty(req.Input, req.URL, req.VideoID)
	if raw == "" {
		writeError(w, http.StatusBadRequest, "Video URL or ID is required.")
		return
	}
	parsed := youtube.ParseURLTarget(raw)
	vid := parsed.VideoID
	if vid == "" {
		vid = raw
	}
	s.addVideoFlow(w, r, vid, req.GroupName, false)
}

func (s *Server) addVideoFlow(w http.ResponseWriter, r *http.Request, vid, group string, smartWrap bool) {
	if existing, err := s.db.Queries.GetVideoDetail(r.Context(), vid); err == nil && existing.IsSaved == 1 {
		msg := fmt.Sprintf("Video '%s' is already in your saved videos.", existing.Title)
		if smartWrap {
			writeJSON(w, http.StatusOK, map[string]any{"type": "video", "message": msg, "item": existing, "already_added": true})
		} else {
			writeJSON(w, http.StatusOK, map[string]any{"message": msg, "video": existing, "already_added": true})
		}
		return
	}
	info, err := s.yt.FetchSingleVideo(r.Context(), vid, int64(s.cfg.ShortsMaxSeconds))
	if err != nil {
		writeYouTubeErr(w, err)
		return
	}
	if err := s.db.AddSingleVideo(r.Context(), info, strings.TrimSpace(group)); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to save video")
		return
	}
	if s.search != nil {
		s.search.TriggerIndex()
	}
	saved, _ := s.db.Queries.GetVideoDetail(r.Context(), vid)
	msg := fmt.Sprintf("Video '%s' saved successfully.", info.Title)
	if smartWrap {
		writeJSON(w, http.StatusCreated, map[string]any{"type": "video", "message": msg, "item": saved, "already_added": false})
	} else {
		writeJSON(w, http.StatusCreated, map[string]any{"message": msg, "video": saved, "already_added": false})
	}
}

func (s *Server) handleRemoveSavedVideo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok, err := s.db.RemoveSingleVideo(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to remove saved video")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "Saved video not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Removed from saved videos."})
}

func (s *Server) handleSmartAdd(w http.ResponseWriter, r *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	var req struct {
		Input      string `json:"input"`
		URL        string `json:"url"`
		GroupName  string `json:"group_name"`
		TargetType string `json:"target_type"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	raw := firstNonEmpty(req.Input, req.URL)
	if raw == "" {
		writeError(w, http.StatusBadRequest, "Link or identifier is required.")
		return
	}

	parsed := youtube.ParseURLTarget(raw)
	if parsed.Type == "ambiguous" && req.TargetType == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ambiguous":   true,
			"video_id":    parsed.VideoID,
			"playlist_id": parsed.PlaylistID,
			"message":     "This link contains both a video and a playlist. Choose which one to add.",
		})
		return
	}

	chosen := req.TargetType
	if chosen == "" {
		chosen = parsed.Type
	}
	switch chosen {
	case "playlist":
		plID := parsed.PlaylistID
		if plID == "" {
			plID = raw
		}
		s.addPlaylistFlow(w, r, plID, req.GroupName, true)
	case "video":
		vid := parsed.VideoID
		if vid == "" {
			vid = raw
		}
		s.addVideoFlow(w, r, vid, req.GroupName, true)
	default:
		chInput := parsed.ChannelInput
		if chInput == "" {
			chInput = raw
		}
		s.addChannelFlow(w, r, chInput, req.GroupName, 200, true)
	}
}

func (s *Server) handleSyncAll(w http.ResponseWriter, _ *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	if s.sync == nil {
		writeError(w, http.StatusServiceUnavailable, "Sync manager unavailable")
		return
	}
	if !s.sync.Trigger(context.Background(), "", "", false) {
		writeJSON(w, http.StatusConflict, map[string]any{"success": false, "message": "A sync is already in progress."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Sync started in background."})
}

func (s *Server) handleSyncChannel(w http.ResponseWriter, r *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	id := r.PathValue("id")
	if _, err := s.db.Queries.GetChannel(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "Channel not found")
		return
	}
	full := parseBoolParam(r.URL.Query().Get("full"))
	if s.sync == nil || !s.sync.Trigger(context.Background(), id, "", full) {
		writeJSON(w, http.StatusConflict, map[string]any{"success": false, "message": "A sync is already in progress."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Channel sync started."})
}

func (s *Server) handleSyncPlaylist(w http.ResponseWriter, r *http.Request) {
	if !s.requireYouTubeKey(w) {
		return
	}
	id := r.PathValue("id")
	if _, err := s.db.Queries.GetPlaylist(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	full := parseBoolParam(r.URL.Query().Get("full"))
	if s.sync == nil || !s.sync.Trigger(context.Background(), "", id, full) {
		writeJSON(w, http.StatusConflict, map[string]any{"success": false, "message": "A sync is already in progress."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Playlist sync started."})
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, _ *http.Request) {
	if s.sync == nil {
		writeJSON(w, http.StatusOK, map[string]any{"is_syncing": false, "has_api_key": s.cfg.HasAPIKey()})
		return
	}
	writeJSON(w, http.StatusOK, s.sync.Status())
}

func (s *Server) handleBackfillStatus(w http.ResponseWriter, r *http.Request) {
	if s.backfill == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "status": "disabled"})
		return
	}
	writeJSON(w, http.StatusOK, s.backfill.Status(r.Context()))
}

func (s *Server) handleBackfillPause(w http.ResponseWriter, r *http.Request) {
	if s.backfill == nil {
		writeError(w, http.StatusServiceUnavailable, "Backfill disabled")
		return
	}
	s.backfill.Pause()
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "status": s.backfill.Status(r.Context())})
}

func (s *Server) handleBackfillResume(w http.ResponseWriter, r *http.Request) {
	if s.backfill == nil {
		writeError(w, http.StatusServiceUnavailable, "Backfill disabled")
		return
	}
	s.backfill.Resume()
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "status": s.backfill.Status(r.Context())})
}

func (s *Server) handlePrioritizeChannelBackfill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ch, err := s.db.Queries.GetChannel(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "Channel not found")
		return
	}
	if s.backfill == nil {
		writeError(w, http.StatusServiceUnavailable, "Backfill disabled")
		return
	}
	if err := s.backfill.Prioritize(r.Context(), "channel", id); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to prioritize backfill")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("Channel '%s' prioritized for backfill.", ch.Title)})
}

func (s *Server) handlePrioritizePlaylistBackfill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pl, err := s.db.Queries.GetPlaylist(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "Playlist not found")
		return
	}
	if s.backfill == nil {
		writeError(w, http.StatusServiceUnavailable, "Backfill disabled")
		return
	}
	if err := s.backfill.Prioritize(r.Context(), "playlist", id); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to prioritize backfill")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("Playlist '%s' prioritized for backfill.", pl.Title)})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
