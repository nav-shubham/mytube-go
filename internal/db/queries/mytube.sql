-- name: ListChannels :many
SELECT
    c.id,
    c.title,
    c.handle,
    c.thumbnail,
    c.uploads_playlist_id,
    c.group_name,
    c.added_at,
    c.last_synced_at,
    c.max_videos,
    c.backfill_status,
    c.backfill_next_page_token,
    c.backfill_fetched_count,
    c.backfill_total_count,
    c.backfill_last_run_at,
    COUNT(v.id) AS video_count,
    SUM(CASE WHEN v.id IS NOT NULL AND COALESCE(ws.watched, 0) = 0 AND v.is_short = 0 THEN 1 ELSE 0 END) AS unwatched_count
FROM channels c
LEFT JOIN videos v ON v.channel_id = c.id
LEFT JOIN watch_state ws ON ws.video_id = v.id
GROUP BY c.id
ORDER BY c.group_name ASC, LOWER(c.title) ASC;

-- name: GetChannel :one
SELECT * FROM channels WHERE id = ?;

-- name: ListPlaylists :many
SELECT
    p.id,
    p.title,
    p.channel_id,
    p.channel_title,
    p.thumbnail,
    p.group_name,
    p.added_at,
    p.last_synced_at,
    p.backfill_status,
    p.backfill_next_page_token,
    p.backfill_fetched_count,
    p.backfill_total_count,
    p.backfill_last_run_at,
    COUNT(pv.video_id) AS video_count,
    SUM(CASE WHEN pv.video_id IS NOT NULL AND COALESCE(ws.watched, 0) = 0 AND v.is_short = 0 THEN 1 ELSE 0 END) AS unwatched_count
FROM playlists p
LEFT JOIN playlist_videos pv ON pv.playlist_id = p.id
LEFT JOIN videos v ON v.id = pv.video_id
LEFT JOIN watch_state ws ON ws.video_id = v.id
GROUP BY p.id
ORDER BY p.group_name ASC, LOWER(p.title) ASC;

-- name: GetPlaylist :one
SELECT * FROM playlists WHERE id = ?;

-- name: GetPlaylistQueue :many
SELECT
    v.id,
    v.channel_id,
    v.channel_title,
    v.title,
    v.thumbnail,
    v.published_at,
    v.duration_seconds,
    v.embeddable,
    v.live_status,
    v.is_short,
    pv.position,
    COALESCE(ws.watched, 0) AS watched,
    COALESCE(ws.progress_seconds, 0) AS progress_seconds,
    CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END AS in_watch_later
FROM playlist_videos pv
JOIN videos v ON v.id = pv.video_id
LEFT JOIN watch_state ws ON ws.video_id = v.id
LEFT JOIN watch_later wl ON wl.video_id = v.id
WHERE pv.playlist_id = ?
ORDER BY pv.position ASC, v.published_at ASC;

-- name: ListSavedVideos :many
SELECT
    v.id,
    v.channel_id,
    v.channel_title,
    v.title,
    v.description,
    v.thumbnail,
    v.published_at,
    v.duration_seconds,
    v.embeddable,
    v.live_status,
    v.is_short,
    COALESCE(c.thumbnail, '') AS channel_thumbnail,
    COALESCE(ws.watched, 0) AS watched,
    COALESCE(ws.progress_seconds, 0) AS progress_seconds,
    CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END AS in_watch_later,
    sv.group_name AS saved_group,
    sv.added_at AS saved_at
FROM single_videos sv
JOIN videos v ON v.id = sv.video_id
LEFT JOIN channels c ON c.id = v.channel_id
LEFT JOIN watch_state ws ON ws.video_id = v.id
LEFT JOIN watch_later wl ON wl.video_id = v.id
ORDER BY sv.added_at DESC;

-- name: GetVideoDetail :one
SELECT
    v.id,
    v.channel_id,
    v.channel_title,
    v.title,
    v.description,
    v.thumbnail,
    v.published_at,
    v.duration_seconds,
    v.embeddable,
    v.live_status,
    v.is_short,
    COALESCE(c.thumbnail, '') AS channel_thumbnail,
    COALESCE(c.handle, '') AS channel_handle,
    COALESCE(ws.watched, 0) AS watched,
    COALESCE(ws.progress_seconds, 0) AS progress_seconds,
    CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END AS in_watch_later,
    CASE WHEN sv.video_id IS NOT NULL THEN 1 ELSE 0 END AS is_saved
FROM videos v
LEFT JOIN channels c ON c.id = v.channel_id
LEFT JOIN watch_state ws ON ws.video_id = v.id
LEFT JOIN watch_later wl ON wl.video_id = v.id
LEFT JOIN single_videos sv ON sv.video_id = v.id
WHERE v.id = ?;

-- name: GetMoreFromChannel :many
SELECT
    v.id,
    v.channel_id,
    v.channel_title,
    v.title,
    v.thumbnail,
    v.published_at,
    v.duration_seconds,
    v.embeddable,
    v.live_status,
    v.is_short,
    COALESCE(ws.watched, 0) AS watched,
    COALESCE(ws.progress_seconds, 0) AS progress_seconds,
    CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END AS in_watch_later
FROM videos v
LEFT JOIN watch_state ws ON ws.video_id = v.id
LEFT JOIN watch_later wl ON wl.video_id = v.id
WHERE v.channel_id = ?
  AND v.id != ?
  AND v.is_short = 0
ORDER BY v.published_at DESC
LIMIT ?;

-- name: GetLatestFromOtherChannels :many
SELECT
    v.id,
    v.channel_id,
    v.channel_title,
    v.title,
    v.thumbnail,
    v.published_at,
    v.duration_seconds,
    v.embeddable,
    v.live_status,
    v.is_short,
    COALESCE(ws.watched, 0) AS watched,
    COALESCE(ws.progress_seconds, 0) AS progress_seconds,
    CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END AS in_watch_later
FROM videos v
JOIN channels c ON c.id = v.channel_id
LEFT JOIN watch_state ws ON ws.video_id = v.id
LEFT JOIN watch_later wl ON wl.video_id = v.id
WHERE v.id != ?
  AND v.channel_id != ?
  AND v.is_short = 0
ORDER BY v.published_at DESC
LIMIT ?;

-- name: GetWatchState :one
SELECT video_id, watched, progress_seconds, updated_at
FROM watch_state
WHERE video_id = ?;

-- name: UpsertWatchState :exec
INSERT INTO watch_state (video_id, watched, progress_seconds, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (video_id) DO UPDATE SET
    watched = excluded.watched,
    progress_seconds = excluded.progress_seconds,
    updated_at = excluded.updated_at;

-- name: AddWatchLater :exec
INSERT OR IGNORE INTO watch_later (video_id, added_at)
VALUES (?, ?);

-- name: RemoveWatchLater :exec
DELETE FROM watch_later WHERE video_id = ?;

-- name: CountWatchLater :one
SELECT COUNT(*) AS count FROM watch_later;

-- name: ListSavedSearches :many
SELECT id, name, query, filters, created_at
FROM saved_searches
ORDER BY created_at DESC;
