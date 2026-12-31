package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
	_ "time/tzdata"

	"github.com/nav-shubham/mytube-go/internal/youtube"
)

var ptLocation = func() *time.Location {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return time.FixedZone("PST", -8*3600)
	}
	return loc
}()

// PTDateString returns the current date in Pacific Time (YouTube API quota reset zone).
func PTDateString() string {
	return time.Now().In(ptLocation).Format("2006-01-02")
}

// SecondsUntilPTMidnight returns seconds until midnight in Pacific Time (at least 60s).
func SecondsUntilPTMidnight() time.Duration {
	nowPT := time.Now().In(ptLocation)
	next := time.Date(nowPT.Year(), nowPT.Month(), nowPT.Day()+1, 0, 0, 0, 0, ptLocation)
	d := next.Sub(nowPT)
	if d < time.Minute {
		return time.Minute
	}
	return d
}

// RecordQuotaUsage increments daily API quota units for the PT date.
func (d *DB) RecordQuotaUsage(ctx context.Context, units int64) error {
	if units <= 0 {
		return nil
	}
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO quota_usage (date, units) VALUES (?, ?)
		ON CONFLICT (date) DO UPDATE SET units = units + excluded.units`,
		PTDateString(), units,
	)
	return err
}

// TodayQuotaUsage returns recorded YouTube API units for the current PT date.
func (d *DB) TodayQuotaUsage(ctx context.Context) (int64, error) {
	var units int64
	err := d.SQL.QueryRowContext(ctx, `SELECT units FROM quota_usage WHERE date = ?`, PTDateString()).Scan(&units)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return units, err
}

// AddChannel inserts or updates a channel record.
func (d *DB) AddChannel(ctx context.Context, ch youtube.ChannelInfo, groupName string, maxVideos int64) error {
	if groupName == "" {
		groupName = "General"
	}
	if maxVideos <= 0 {
		maxVideos = 200
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO channels (id, title, handle, thumbnail, uploads_playlist_id, group_name, added_at, max_videos, backfill_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'pending')
		ON CONFLICT (id) DO UPDATE SET
			title = excluded.title,
			handle = excluded.handle,
			thumbnail = excluded.thumbnail,
			uploads_playlist_id = excluded.uploads_playlist_id`,
		ch.ID, ch.Title, ch.Handle, ch.Thumbnail, ch.UploadsPlaylistID, groupName, now, maxVideos,
	)
	return err
}

// UpdateChannel updates optional channel fields (group_name, max_videos, last_synced_at).
func (d *DB) UpdateChannel(ctx context.Context, channelID string, groupName *string, maxVideos *int64, lastSyncedAt *string) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `
		UPDATE channels SET
			group_name = COALESCE(?, group_name),
			max_videos = COALESCE(?, max_videos),
			last_synced_at = COALESCE(?, last_synced_at)
		WHERE id = ?`,
		nullStrPtr(groupName), nullIntPtr(maxVideos), nullStrPtr(lastSyncedAt), channelID,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeleteChannel deletes a channel and cleans up orphaned videos.
func (d *DB) DeleteChannel(ctx context.Context, channelID string) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, channelID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	_, err = d.CleanupOrphanedVideos(ctx)
	return true, err
}

// ChannelExistingVideoIDs returns stored video IDs for a channel.
func (d *DB) ChannelExistingVideoIDs(ctx context.Context, channelID string) (map[string]struct{}, error) {
	return d.queryIDSet(ctx, `SELECT id FROM videos WHERE channel_id = ?`, channelID)
}

// AddPlaylist inserts or updates a playlist record.
func (d *DB) AddPlaylist(ctx context.Context, pl youtube.PlaylistInfo, groupName string) error {
	if groupName == "" {
		groupName = "Playlists"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO playlists (id, title, channel_id, channel_title, thumbnail, group_name, added_at, backfill_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'pending')
		ON CONFLICT (id) DO UPDATE SET
			title = excluded.title,
			channel_id = excluded.channel_id,
			channel_title = excluded.channel_title,
			thumbnail = excluded.thumbnail`,
		pl.ID, pl.Title, pl.ChannelID, pl.ChannelTitle, pl.Thumbnail, groupName, now,
	)
	return err
}

// UpdatePlaylist updates optional playlist fields (group_name, last_synced_at).
func (d *DB) UpdatePlaylist(ctx context.Context, playlistID string, groupName, lastSyncedAt *string) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `
		UPDATE playlists SET
			group_name = COALESCE(?, group_name),
			last_synced_at = COALESCE(?, last_synced_at)
		WHERE id = ?`,
		nullStrPtr(groupName), nullStrPtr(lastSyncedAt), playlistID,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeletePlaylist removes a playlist (cascading playlist_videos) and cleans up orphans.
func (d *DB) DeletePlaylist(ctx context.Context, playlistID string) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, playlistID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	_, err = d.CleanupOrphanedVideos(ctx)
	return true, err
}

// PlaylistExistingVideoIDs returns stored video IDs linked to a playlist.
func (d *DB) PlaylistExistingVideoIDs(ctx context.Context, playlistID string) (map[string]struct{}, error) {
	return d.queryIDSet(ctx, `SELECT video_id FROM playlist_videos WHERE playlist_id = ?`, playlistID)
}

// UpsertVideos inserts or updates enriched videos inside a transaction.
func (d *DB) UpsertVideos(ctx context.Context, videos []youtube.VideoInfo) error {
	if len(videos) == 0 {
		return nil
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := upsertVideosTx(ctx, tx, videos); err != nil {
		return err
	}
	return tx.Commit()
}

// SyncPlaylistVideos upserts videos and links them into playlist_videos.
// When fullSync is true, removes entries no longer present in the playlist.
func (d *DB) SyncPlaylistVideos(ctx context.Context, playlistID string, videos []youtube.VideoInfo, fullSync bool) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if len(videos) > 0 {
		if err := upsertVideosTx(ctx, tx, videos); err != nil {
			return err
		}
	}

	if fullSync {
		if _, err := tx.ExecContext(ctx, `DELETE FROM playlist_videos WHERE playlist_id = ?`, playlistID); err != nil {
			return err
		}
	}

	if len(videos) > 0 {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO playlist_videos (playlist_id, video_id, position)
			VALUES (?, ?, ?)
			ON CONFLICT (playlist_id, video_id) DO UPDATE SET position = excluded.position`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, v := range videos {
			if _, err := stmt.ExecContext(ctx, playlistID, v.ID, v.Position); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// AddSingleVideo upserts a single video and records it in single_videos.
func (d *DB) AddSingleVideo(ctx context.Context, v youtube.VideoInfo, groupName string) error {
	if groupName == "" {
		groupName = "Saved"
	}
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := upsertVideosTx(ctx, tx, []youtube.VideoInfo{v}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO single_videos (video_id, group_name, added_at)
		VALUES (?, ?, ?)
		ON CONFLICT (video_id) DO UPDATE SET group_name = excluded.group_name`,
		v.ID, groupName, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveSingleVideo removes a video from single_videos and cleans up orphans.
func (d *DB) RemoveSingleVideo(ctx context.Context, videoID string) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM single_videos WHERE video_id = ?`, videoID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	_, err = d.CleanupOrphanedVideos(ctx)
	return true, err
}

// CleanupOrphanedVideos deletes videos no longer referenced by any channel, playlist, or saved list.
func (d *DB) CleanupOrphanedVideos(ctx context.Context) (int64, error) {
	res, err := d.SQL.ExecContext(ctx, `
		DELETE FROM videos
		WHERE channel_id NOT IN (SELECT id FROM channels)
		  AND id NOT IN (SELECT video_id FROM playlist_videos)
		  AND id NOT IN (SELECT video_id FROM single_videos)`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// BackfillTarget represents a channel or playlist awaiting historical backfill.
type BackfillTarget struct {
	Type           string `json:"type"` // "channel" | "playlist"
	ID             string `json:"id"`
	Title          string `json:"title"`
	PlaylistID     string `json:"playlist_id"`
	Status         string `json:"backfill_status"`
	NextPageToken  string `json:"backfill_next_page_token"`
	FetchedCount   int64  `json:"backfill_fetched_count"`
	TotalCount     int64  `json:"backfill_total_count"`
	BackfillLastAt string `json:"backfill_last_run_at"`
}

// BackfillSummary aggregates backfill progress across channels and playlists.
type BackfillSummary struct {
	TotalItems   int64 `json:"total_items"`
	DoneItems    int64 `json:"done_items"`
	PendingItems int64 `json:"pending_items"`
	ErrorItems   int64 `json:"error_items"`
}

// PendingBackfillTargets returns channels and playlists not yet done/error, oldest run first.
func (d *DB) PendingBackfillTargets(ctx context.Context) ([]BackfillTarget, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT 'channel', id, title, uploads_playlist_id, backfill_status,
		       backfill_next_page_token, backfill_fetched_count, backfill_total_count, backfill_last_run_at
		FROM channels
		WHERE backfill_status IN ('pending', 'running')
		UNION ALL
		SELECT 'playlist', id, title, id, backfill_status,
		       backfill_next_page_token, backfill_fetched_count, backfill_total_count, backfill_last_run_at
		FROM playlists
		WHERE backfill_status IN ('pending', 'running')
		ORDER BY 9 ASC, 3 ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BackfillTarget
	for rows.Next() {
		var t BackfillTarget
		if err := rows.Scan(&t.Type, &t.ID, &t.Title, &t.PlaylistID, &t.Status, &t.NextPageToken, &t.FetchedCount, &t.TotalCount, &t.BackfillLastAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateBackfillProgress persists backfill checkpoint state for a channel or playlist.
func (d *DB) UpdateBackfillProgress(ctx context.Context, targetType, targetID, status string, nextToken *string, fetchedDelta int64, totalCount *int64) error {
	table := "channels"
	if targetType == "playlist" {
		table = "playlists"
	}
	now := time.Now().UTC().Format(time.RFC3339)

	query := fmt.Sprintf(`
		UPDATE %s SET
			backfill_status = ?,
			backfill_next_page_token = COALESCE(?, backfill_next_page_token),
			backfill_fetched_count = backfill_fetched_count + ?,
			backfill_total_count = COALESCE(?, backfill_total_count),
			backfill_last_run_at = ?
		WHERE id = ?`, table)
	_, err := d.SQL.ExecContext(ctx, query, status, nullStrPtr(nextToken), fetchedDelta, nullIntPtr(totalCount), now, targetID)
	return err
}

// ResetTargetBackfill marks a target pending so it is picked up immediately by the backfill worker.
func (d *DB) ResetTargetBackfill(ctx context.Context, targetType, targetID string) error {
	table := "channels"
	if targetType == "playlist" {
		table = "playlists"
	}
	query := fmt.Sprintf(`UPDATE %s SET backfill_status = 'pending', backfill_last_run_at = '' WHERE id = ?`, table)
	_, err := d.SQL.ExecContext(ctx, query, targetID)
	return err
}

// BackfillSummary returns aggregate backfill counts.
func (d *DB) BackfillSummary(ctx context.Context) (BackfillSummary, error) {
	var s BackfillSummary
	err := d.SQL.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			SUM(CASE WHEN backfill_status = 'done' THEN 1 ELSE 0 END),
			SUM(CASE WHEN backfill_status IN ('pending', 'running') THEN 1 ELSE 0 END),
			SUM(CASE WHEN backfill_status = 'error' THEN 1 ELSE 0 END)
		FROM (
			SELECT backfill_status FROM channels
			UNION ALL
			SELECT backfill_status FROM playlists
		)`).Scan(&s.TotalItems, &s.DoneItems, &s.PendingItems, &s.ErrorItems)
	return s, err
}

func upsertVideosTx(ctx context.Context, tx *sql.Tx, videos []youtube.VideoInfo) error {
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO videos (
			id, channel_id, channel_title, title, description, thumbnail,
			published_at, duration_seconds, embeddable, live_status, is_short
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			channel_id = excluded.channel_id,
			channel_title = excluded.channel_title,
			title = excluded.title,
			description = excluded.description,
			thumbnail = excluded.thumbnail,
			published_at = excluded.published_at,
			duration_seconds = excluded.duration_seconds,
			embeddable = excluded.embeddable,
			live_status = excluded.live_status,
			is_short = excluded.is_short`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, v := range videos {
		if _, err := stmt.ExecContext(ctx,
			v.ID, v.ChannelID, v.ChannelTitle, v.Title, v.Description, v.Thumbnail,
			v.PublishedAt, v.DurationSeconds, v.Embeddable, v.LiveStatus, v.IsShort,
		); err != nil {
			return fmt.Errorf("upsert video %s: %w", v.ID, err)
		}
	}
	return nil
}

func (d *DB) queryIDSet(ctx context.Context, query, arg string) (map[string]struct{}, error) {
	rows, err := d.SQL.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

func nullStrPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullIntPtr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
