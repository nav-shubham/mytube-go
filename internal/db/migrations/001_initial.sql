CREATE TABLE IF NOT EXISTS channels (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    handle TEXT NOT NULL DEFAULT '',
    thumbnail TEXT NOT NULL DEFAULT '',
    uploads_playlist_id TEXT NOT NULL,
    group_name TEXT NOT NULL DEFAULT 'General',
    added_at TEXT NOT NULL,
    last_synced_at TEXT NOT NULL DEFAULT '',
    max_videos INTEGER NOT NULL DEFAULT 200,
    backfill_status TEXT NOT NULL DEFAULT 'pending',
    backfill_next_page_token TEXT NOT NULL DEFAULT '',
    backfill_fetched_count INTEGER NOT NULL DEFAULT 0,
    backfill_total_count INTEGER NOT NULL DEFAULT 0,
    backfill_last_run_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS playlists (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    channel_id TEXT NOT NULL DEFAULT '',
    channel_title TEXT NOT NULL DEFAULT '',
    thumbnail TEXT NOT NULL DEFAULT '',
    group_name TEXT NOT NULL DEFAULT 'Playlists',
    added_at TEXT NOT NULL,
    last_synced_at TEXT NOT NULL DEFAULT '',
    backfill_status TEXT NOT NULL DEFAULT 'pending',
    backfill_next_page_token TEXT NOT NULL DEFAULT '',
    backfill_fetched_count INTEGER NOT NULL DEFAULT 0,
    backfill_total_count INTEGER NOT NULL DEFAULT 0,
    backfill_last_run_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS videos (
    id TEXT PRIMARY KEY,
    channel_id TEXT NOT NULL,
    channel_title TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    thumbnail TEXT NOT NULL DEFAULT '',
    published_at TEXT NOT NULL,
    duration_seconds INTEGER NOT NULL DEFAULT 0,
    embeddable INTEGER NOT NULL DEFAULT 1,
    live_status TEXT NOT NULL DEFAULT 'none',
    is_short INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS playlist_videos (
    playlist_id TEXT NOT NULL,
    video_id TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (playlist_id, video_id),
    FOREIGN KEY (playlist_id) REFERENCES playlists (id) ON DELETE CASCADE,
    FOREIGN KEY (video_id) REFERENCES videos (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS single_videos (
    video_id TEXT PRIMARY KEY,
    group_name TEXT NOT NULL DEFAULT 'Saved',
    added_at TEXT NOT NULL,
    FOREIGN KEY (video_id) REFERENCES videos (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS watch_state (
    video_id TEXT PRIMARY KEY,
    watched INTEGER NOT NULL DEFAULT 0,
    progress_seconds INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT '',
    FOREIGN KEY (video_id) REFERENCES videos (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS watch_later (
    video_id TEXT PRIMARY KEY,
    added_at TEXT NOT NULL,
    FOREIGN KEY (video_id) REFERENCES videos (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS quota_usage (
    date TEXT PRIMARY KEY,
    units INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS search_docs (
    video_id TEXT PRIMARY KEY,
    title_norm TEXT NOT NULL,
    channel_norm TEXT NOT NULL,
    playlists_norm TEXT NOT NULL,
    desc_norm TEXT NOT NULL,
    embedding BLOB,
    FOREIGN KEY (video_id) REFERENCES videos (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS synonyms (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    term TEXT NOT NULL,
    alias TEXT NOT NULL,
    UNIQUE (term, alias)
);

CREATE TABLE IF NOT EXISTS saved_searches (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    query TEXT NOT NULL,
    filters TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_videos_channel_published ON videos(channel_id, published_at DESC);
CREATE INDEX IF NOT EXISTS idx_videos_published ON videos(published_at DESC);
CREATE INDEX IF NOT EXISTS idx_videos_is_short ON videos(is_short);
CREATE INDEX IF NOT EXISTS idx_playlist_videos_pos ON playlist_videos(playlist_id, position ASC);
CREATE INDEX IF NOT EXISTS idx_single_videos_added ON single_videos(added_at DESC);
CREATE INDEX IF NOT EXISTS idx_watch_state_watched ON watch_state(watched);
CREATE INDEX IF NOT EXISTS idx_watch_later_added ON watch_later(added_at DESC);
CREATE INDEX IF NOT EXISTS idx_channels_backfill ON channels(backfill_status);
CREATE INDEX IF NOT EXISTS idx_playlists_backfill ON playlists(backfill_status);
CREATE INDEX IF NOT EXISTS idx_synonyms_term ON synonyms(term);
CREATE INDEX IF NOT EXISTS idx_saved_searches_created ON saved_searches(created_at DESC);
