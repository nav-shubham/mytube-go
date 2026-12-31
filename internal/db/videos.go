package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nav-shubham/mytube-go/internal/db/sqlcdb"
)

// VideoFilter defines filters and pagination options for the home feed.
type VideoFilter struct {
	ChannelID      string
	PlaylistID     string
	GroupName      string
	Source         string
	SavedOnly      bool
	WatchLaterOnly bool
	UnwatchedOnly  bool
	IncludeShorts  bool
	DateRange      string
	Sort           string
	Page           int
	Limit          int
}

// VideoItem represents a video card returned by /api/videos.
type VideoItem struct {
	ID               string `json:"id"`
	ChannelID        string `json:"channel_id"`
	ChannelTitle     string `json:"channel_title"`
	ChannelThumbnail string `json:"channel_thumbnail"`
	Title            string `json:"title"`
	Thumbnail        string `json:"thumbnail"`
	PublishedAt      string `json:"published_at"`
	DurationSeconds  int64  `json:"duration_seconds"`
	Embeddable       int64  `json:"embeddable"`
	LiveStatus       string `json:"live_status"`
	IsShort          int64  `json:"is_short"`
	Watched          int64  `json:"watched"`
	ProgressSeconds  int64  `json:"progress_seconds"`
	InWatchLater     int64  `json:"in_watch_later"`
	IsSaved          int64  `json:"is_saved"`
	Position         *int64 `json:"position,omitempty"`
}

// VideoPage is the paginated response for /api/videos.
type VideoPage struct {
	Videos  []VideoItem `json:"videos"`
	Total   int64       `json:"total"`
	Page    int         `json:"page"`
	Limit   int         `json:"limit"`
	HasMore bool        `json:"has_more"`
}

// ListVideos returns filtered and paginated videos from SQLite only.
func (d *DB) ListVideos(ctx context.Context, f VideoFilter) (VideoPage, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Limit < 1 {
		f.Limit = 24
	}
	if f.Limit > 100 {
		f.Limit = 100
	}

	var joins []string
	var where []string
	var args []any

	joins = append(joins,
		"LEFT JOIN channels c ON c.id = v.channel_id",
		"LEFT JOIN watch_state ws ON ws.video_id = v.id",
		"LEFT JOIN watch_later wl ON wl.video_id = v.id",
		"LEFT JOIN single_videos sv ON sv.video_id = v.id",
	)

	selectPos := "NULL AS position"
	if f.PlaylistID != "" {
		joins = append(joins, "JOIN playlist_videos pv ON pv.video_id = v.id AND pv.playlist_id = ?")
		args = append(args, f.PlaylistID)
		selectPos = "pv.position AS position"
	}

	if f.ChannelID != "" {
		where = append(where, "v.channel_id = ?")
		args = append(args, f.ChannelID)
	}

	if f.SavedOnly || strings.EqualFold(f.Source, "saved") {
		where = append(where, "sv.video_id IS NOT NULL")
	} else if f.PlaylistID == "" && f.ChannelID == "" {
		switch strings.ToLower(f.Source) {
		case "channels":
			where = append(where, "c.id IS NOT NULL")
		case "playlists":
			where = append(where, "EXISTS (SELECT 1 FROM playlist_videos pv2 WHERE pv2.video_id = v.id)")
		}
	}

	if f.GroupName != "" {
		where = append(where, `(
			c.group_name = ?
			OR sv.group_name = ?
			OR EXISTS (
				SELECT 1 FROM playlist_videos pvg
				JOIN playlists pg ON pg.id = pvg.playlist_id
				WHERE pvg.video_id = v.id AND pg.group_name = ?
			)
		)`)
		args = append(args, f.GroupName, f.GroupName, f.GroupName)
	}

	if f.WatchLaterOnly {
		where = append(where, "wl.video_id IS NOT NULL")
	}

	if f.UnwatchedOnly {
		where = append(where, "COALESCE(ws.watched, 0) = 0")
	}

	// Shorts are hidden by default unless explicitly toggled on or viewing saved videos.
	if !f.IncludeShorts && !f.SavedOnly && !strings.EqualFold(f.Source, "saved") {
		where = append(where, "(v.is_short = 0 OR sv.video_id IS NOT NULL)")
	}

	if cutoff := dateRangeCutoff(f.DateRange); cutoff != "" {
		where = append(where, "v.published_at >= ?")
		args = append(args, cutoff)
	}

	joinSQL := strings.Join(joins, "\n")
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}

	var total int64
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM videos v\n%s\n%s", joinSQL, whereSQL)
	if err := d.SQL.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return VideoPage{}, fmt.Errorf("count videos: %w", err)
	}

	orderBy := "v.published_at DESC"
	switch {
	case f.PlaylistID != "" && (f.Sort == "" || f.Sort == "playlist"):
		orderBy = "pv.position ASC, v.published_at ASC"
	case f.WatchLaterOnly && f.Sort == "":
		orderBy = "wl.added_at DESC"
	case f.Sort == "oldest":
		orderBy = "v.published_at ASC"
	case f.Sort == "longest":
		orderBy = "v.duration_seconds DESC, v.published_at DESC"
	}

	offset := (f.Page - 1) * f.Limit
	queryArgs := append(append([]any{}, args...), f.Limit, offset)
	dataQuery := fmt.Sprintf(`
		SELECT
			v.id,
			v.channel_id,
			v.channel_title,
			COALESCE(c.thumbnail, '') AS channel_thumbnail,
			v.title,
			v.thumbnail,
			v.published_at,
			v.duration_seconds,
			v.embeddable,
			v.live_status,
			v.is_short,
			COALESCE(ws.watched, 0) AS watched,
			COALESCE(ws.progress_seconds, 0) AS progress_seconds,
			CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END AS in_watch_later,
			CASE WHEN sv.video_id IS NOT NULL THEN 1 ELSE 0 END AS is_saved,
			%s
		FROM videos v
		%s
		%s
		ORDER BY %s
		LIMIT ? OFFSET ?`,
		selectPos, joinSQL, whereSQL, orderBy,
	)

	rows, err := d.SQL.QueryContext(ctx, dataQuery, queryArgs...)
	if err != nil {
		return VideoPage{}, fmt.Errorf("list videos: %w", err)
	}
	defer rows.Close()

	videos := make([]VideoItem, 0, f.Limit)
	for rows.Next() {
		var item VideoItem
		var pos sql.NullInt64
		if err := rows.Scan(
			&item.ID,
			&item.ChannelID,
			&item.ChannelTitle,
			&item.ChannelThumbnail,
			&item.Title,
			&item.Thumbnail,
			&item.PublishedAt,
			&item.DurationSeconds,
			&item.Embeddable,
			&item.LiveStatus,
			&item.IsShort,
			&item.Watched,
			&item.ProgressSeconds,
			&item.InWatchLater,
			&item.IsSaved,
			&pos,
		); err != nil {
			return VideoPage{}, fmt.Errorf("scan video: %w", err)
		}
		if pos.Valid {
			p := pos.Int64
			item.Position = &p
		}
		videos = append(videos, item)
	}
	if err := rows.Err(); err != nil {
		return VideoPage{}, err
	}

	return VideoPage{
		Videos:  videos,
		Total:   total,
		Page:    f.Page,
		Limit:   f.Limit,
		HasMore: int64(offset+len(videos)) < total,
	}, nil
}

// WatchStateResult represents the saved watch state of a video.
type WatchStateResult struct {
	VideoID         string `json:"video_id"`
	Watched         int64  `json:"watched"`
	ProgressSeconds int64  `json:"progress_seconds"`
	UpdatedAt       string `json:"updated_at"`
}

// SetWatchState updates watched and/or progress_seconds while preserving the omitted field.
func (d *DB) SetWatchState(ctx context.Context, videoID string, watched *bool, progressSeconds *int64) (WatchStateResult, error) {
	var curWatched, curProgress int64
	existing, err := d.Queries.GetWatchState(ctx, videoID)
	if err == nil {
		curWatched = existing.Watched
		curProgress = existing.ProgressSeconds
	} else if !errors.Is(err, sql.ErrNoRows) {
		return WatchStateResult{}, err
	}

	if watched != nil {
		if *watched {
			curWatched = 1
		} else {
			curWatched = 0
		}
	}
	if progressSeconds != nil {
		if *progressSeconds < 0 {
			curProgress = 0
		} else {
			curProgress = *progressSeconds
		}
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := d.Queries.UpsertWatchState(ctx, sqlcdb.UpsertWatchStateParams{
		VideoID:         videoID,
		Watched:         curWatched,
		ProgressSeconds: curProgress,
		UpdatedAt:       now,
	}); err != nil {
		return WatchStateResult{}, err
	}

	return WatchStateResult{
		VideoID:         videoID,
		Watched:         curWatched,
		ProgressSeconds: curProgress,
		UpdatedAt:       now,
	}, nil
}

func dateRangeCutoff(dateRange string) string {
	now := time.Now().UTC()
	switch strings.ToLower(dateRange) {
	case "today":
		return now.Add(-24 * time.Hour).Format(time.RFC3339)
	case "week":
		return now.Add(-7 * 24 * time.Hour).Format(time.RFC3339)
	case "month":
		return now.Add(-30 * 24 * time.Hour).Format(time.RFC3339)
	default:
		return ""
	}
}
