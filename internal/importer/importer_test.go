package importer_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/nav-shubham/mytube-go/internal/db"
	"github.com/nav-shubham/mytube-go/internal/importer"
	_ "modernc.org/sqlite"
)

func createLegacyDB(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	schema := `
	CREATE TABLE channels (
		id TEXT PRIMARY KEY, title TEXT NOT NULL, handle TEXT, thumbnail TEXT,
		uploads_playlist_id TEXT NOT NULL, group_name TEXT, added_at TEXT NOT NULL,
		last_synced_at TEXT, max_videos INTEGER, backfill_status TEXT,
		backfill_next_page_token TEXT, backfill_fetched_count INTEGER,
		backfill_total_count INTEGER, backfill_last_run_at TEXT
	);
	CREATE TABLE playlists (
		id TEXT PRIMARY KEY, title TEXT NOT NULL, channel_id TEXT, channel_title TEXT,
		thumbnail TEXT, group_name TEXT, added_at TEXT NOT NULL, last_synced_at TEXT,
		backfill_status TEXT, backfill_next_page_token TEXT,
		backfill_fetched_count INTEGER, backfill_total_count INTEGER, backfill_last_run_at TEXT
	);
	CREATE TABLE videos (
		id TEXT PRIMARY KEY, channel_id TEXT NOT NULL, channel_title TEXT,
		title TEXT NOT NULL, description TEXT, thumbnail TEXT, published_at TEXT NOT NULL,
		duration_seconds INTEGER, embeddable INTEGER, live_status TEXT, is_short INTEGER
	);
	CREATE TABLE playlist_videos (playlist_id TEXT NOT NULL, video_id TEXT NOT NULL, position INTEGER, PRIMARY KEY (playlist_id, video_id));
	CREATE TABLE single_videos (video_id TEXT PRIMARY KEY, group_name TEXT, added_at TEXT NOT NULL);
	CREATE TABLE watch_state (video_id TEXT PRIMARY KEY, watched INTEGER, progress_seconds INTEGER, updated_at TEXT);
	CREATE TABLE watch_later (video_id TEXT PRIMARY KEY, added_at TEXT NOT NULL);
	CREATE TABLE quota_usage (date TEXT PRIMARY KEY, units INTEGER);
	CREATE TABLE synonyms (id INTEGER PRIMARY KEY AUTOINCREMENT, term TEXT NOT NULL, alias TEXT NOT NULL, UNIQUE(term, alias));
	CREATE TABLE saved_searches (id TEXT PRIMARY KEY, name TEXT NOT NULL, query TEXT NOT NULL, filters TEXT, created_at TEXT NOT NULL);
	CREATE TABLE search_docs (video_id TEXT PRIMARY KEY, title_norm TEXT NOT NULL, channel_norm TEXT NOT NULL, playlists_norm TEXT NOT NULL, desc_norm TEXT NOT NULL, embedding BLOB);

	INSERT INTO channels VALUES ('UC1', 'Test Ch', '@test', 'https://thumb', 'UU1', NULL, '2026-01-01T00:00:00Z', NULL, 200, 'done', NULL, 1, 1, NULL);
	INSERT INTO playlists VALUES ('PL1', 'Test Pl', 'UC1', 'Test Ch', NULL, NULL, '2026-01-01T00:00:00Z', NULL, 'done', NULL, 1, 1, NULL);
	INSERT INTO videos VALUES ('vid1', 'UC1', 'Test Ch', 'Hello Go', NULL, NULL, '2026-01-02T00:00:00Z', 120, 1, 'none', 0);
	INSERT INTO playlist_videos VALUES ('PL1', 'vid1', 0);
	INSERT INTO single_videos VALUES ('vid1', 'Saved', '2026-01-03T00:00:00Z');
	INSERT INTO watch_state VALUES ('vid1', 0, 42, '2026-01-03T00:00:00Z');
	INSERT INTO watch_state VALUES ('missing_vid', 1, 10, '2026-01-03T00:00:00Z');
	INSERT INTO watch_later VALUES ('vid1', '2026-01-03T00:00:00Z');
	INSERT INTO quota_usage VALUES ('2026-01-03', 15);
	INSERT INTO synonyms (term, alias) VALUES ('itr', 'income tax return');
	INSERT INTO saved_searches VALUES ('ss1', 'Tax', 'itr unwatched', NULL, '2026-01-03T00:00:00Z');
	INSERT INTO search_docs VALUES ('vid1', 'hello go', 'test ch', 'test pl', '', NULL);
	`
	if _, err := raw.Exec(schema); err != nil {
		t.Fatal(err)
	}
}

func TestImporterAllTablesAndIdempotent(t *testing.T) {
	ctx := context.Background()
	srcPath := filepath.Join(t.TempDir(), "legacy.db")
	createLegacyDB(t, srcPath)

	dstDir := t.TempDir()
	dst, err := db.InitNew(ctx, dstDir, filepath.Join(dstDir, "mytube.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()

	report1, err := importer.Run(ctx, srcPath, dst)
	if err != nil {
		t.Fatalf("first import failed: %v", err)
	}
	if report1.TotalSkipped() != 1 {
		t.Fatalf("expected 1 skipped orphan row, got %d", report1.TotalSkipped())
	}

	// Re-run import to verify idempotency.
	report2, err := importer.Run(ctx, srcPath, dst)
	if err != nil {
		t.Fatalf("second import failed: %v", err)
	}
	if report2.TotalSkipped() != 1 {
		t.Fatalf("expected 1 skipped orphan row on re-run, got %d", report2.TotalSkipped())
	}

	for _, s := range report2.Tables {
		switch s.Table {
		case "channels", "playlists", "videos", "playlist_videos", "single_videos",
			"watch_state", "watch_later", "quota_usage", "synonyms", "saved_searches",
			"search_docs", "videos_fts", "search_docs_fts":
			if s.NewCount != 1 {
				t.Errorf("table %s expected 1 row, got %d", s.Table, s.NewCount)
			}
		}
	}
}
