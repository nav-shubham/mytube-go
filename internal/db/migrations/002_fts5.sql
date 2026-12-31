CREATE VIRTUAL TABLE IF NOT EXISTS videos_fts USING fts5(
    id UNINDEXED,
    title,
    content='videos',
    content_rowid='rowid'
);

CREATE TRIGGER IF NOT EXISTS videos_ai AFTER INSERT ON videos BEGIN
    INSERT INTO videos_fts(rowid, id, title) VALUES (new.rowid, new.id, new.title);
END;

CREATE TRIGGER IF NOT EXISTS videos_ad AFTER DELETE ON videos BEGIN
    INSERT INTO videos_fts(videos_fts, rowid, id, title) VALUES ('delete', old.rowid, old.id, old.title);
END;

CREATE TRIGGER IF NOT EXISTS videos_au AFTER UPDATE ON videos BEGIN
    INSERT INTO videos_fts(videos_fts, rowid, id, title) VALUES ('delete', old.rowid, old.id, old.title);
    INSERT INTO videos_fts(rowid, id, title) VALUES (new.rowid, new.id, new.title);
END;

CREATE VIRTUAL TABLE IF NOT EXISTS search_docs_fts USING fts5(
    video_id UNINDEXED,
    title_norm,
    channel_norm,
    playlists_norm,
    desc_norm,
    content='search_docs',
    content_rowid='rowid'
);

CREATE TRIGGER IF NOT EXISTS search_docs_ai AFTER INSERT ON search_docs BEGIN
    INSERT INTO search_docs_fts(rowid, video_id, title_norm, channel_norm, playlists_norm, desc_norm)
    VALUES (new.rowid, new.video_id, new.title_norm, new.channel_norm, new.playlists_norm, new.desc_norm);
END;

CREATE TRIGGER IF NOT EXISTS search_docs_ad AFTER DELETE ON search_docs BEGIN
    INSERT INTO search_docs_fts(search_docs_fts, rowid, video_id, title_norm, channel_norm, playlists_norm, desc_norm)
    VALUES ('delete', old.rowid, old.video_id, old.title_norm, old.channel_norm, old.playlists_norm, old.desc_norm);
END;

CREATE TRIGGER IF NOT EXISTS search_docs_au AFTER UPDATE ON search_docs BEGIN
    INSERT INTO search_docs_fts(search_docs_fts, rowid, video_id, title_norm, channel_norm, playlists_norm, desc_norm)
    VALUES ('delete', old.rowid, old.video_id, old.title_norm, old.channel_norm, old.playlists_norm, old.desc_norm);
    INSERT INTO search_docs_fts(rowid, video_id, title_norm, channel_norm, playlists_norm, desc_norm)
    VALUES (new.rowid, new.video_id, new.title_norm, new.channel_norm, new.playlists_norm, new.desc_norm);
END;
