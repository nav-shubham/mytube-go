package db_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nav-shubham/mytube-go/internal/db"
)

func TestOpenExistingErrorsWhenMissing(t *testing.T) {
	ctx := context.Background()
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	_, err := db.OpenExisting(ctx, missingDir, filepath.Join(missingDir, "mytube.db"))
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected missing directory error, got: %v", err)
	}

	emptyDir := t.TempDir()
	_, err = db.OpenExisting(ctx, emptyDir, filepath.Join(emptyDir, "mytube.db"))
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected missing database error, got: %v", err)
	}
}

func TestOpenExistingErrorsWhenReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mytube.db")
	d, err := db.InitNew(ctx, dir, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(dbPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dbPath, 0o644) })

	if _, err := db.OpenExisting(ctx, dir, dbPath); err == nil {
		t.Fatal("expected error for read-only database")
	}
}

func TestListVideosAndWatchState(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.InitNew(ctx, dir, filepath.Join(dir, "mytube.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := d.Close(); err != nil {
			t.Errorf("close failed: %v", err)
		}
	}()

	now := time.Now().UTC().Format(time.RFC3339)
	old := time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339)

	stmts := []string{
		`INSERT INTO channels (id, title, uploads_playlist_id, group_name, added_at) VALUES ('UC1', 'Alpha', 'UU1', 'Tech', '` + now + `')`,
		`INSERT INTO playlists (id, title, group_name, added_at) VALUES ('PL1', 'Course', 'Study', '` + now + `')`,
		`INSERT INTO videos (id, channel_id, channel_title, title, published_at, duration_seconds, is_short) VALUES ('v1', 'UC1', 'Alpha', 'Long Recent', '` + now + `', 600, 0)`,
		`INSERT INTO videos (id, channel_id, channel_title, title, published_at, duration_seconds, is_short) VALUES ('v2', 'UC1', 'Alpha', 'Short Unsaved', '` + now + `', 45, 1)`,
		`INSERT INTO videos (id, channel_id, channel_title, title, published_at, duration_seconds, is_short) VALUES ('v3', 'UC1', 'Alpha', 'Short Saved', '` + old + `', 30, 1)`,
		`INSERT INTO single_videos (video_id, group_name, added_at) VALUES ('v3', 'Saved', '` + now + `')`,
		`INSERT INTO playlist_videos (playlist_id, video_id, position) VALUES ('PL1', 'v3', 1), ('PL1', 'v1', 0)`,
	}
	for _, s := range stmts {
		if _, err := d.SQL.ExecContext(ctx, s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}

	// Default hides unsaved short (v2), keeps saved short (v3) and normal video (v1).
	page, err := d.ListVideos(ctx, db.VideoFilter{Page: 1, Limit: 24})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 {
		t.Fatalf("expected 2 videos (hiding unsaved short), got %d", page.Total)
	}

	// Including shorts returns all 3.
	page, err = d.ListVideos(ctx, db.VideoFilter{IncludeShorts: true, Page: 1, Limit: 24})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 {
		t.Fatalf("expected 3 videos with shorts, got %d", page.Total)
	}

	// Playlist order puts v1 (pos 0) before v3 (pos 1).
	page, err = d.ListVideos(ctx, db.VideoFilter{PlaylistID: "PL1", Sort: "playlist", IncludeShorts: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Videos) != 2 || page.Videos[0].ID != "v1" || page.Videos[1].ID != "v3" {
		t.Fatalf("unexpected playlist order: %+v", page.Videos)
	}

	// Date range "week" excludes old video v3.
	page, err = d.ListVideos(ctx, db.VideoFilter{DateRange: "week", IncludeShorts: false})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Videos[0].ID != "v1" {
		t.Fatalf("expected only v1 in last week, got %+v", page.Videos)
	}

	// SetWatchState preserves omitted fields.
	prog := int64(123)
	st, err := d.SetWatchState(ctx, "v1", nil, &prog)
	if err != nil {
		t.Fatal(err)
	}
	if st.ProgressSeconds != 123 || st.Watched != 0 {
		t.Fatalf("unexpected state: %+v", st)
	}
	watched := true
	st, err = d.SetWatchState(ctx, "v1", &watched, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.ProgressSeconds != 123 || st.Watched != 1 {
		t.Fatalf("expected progress preserved, got: %+v", st)
	}

	// Unwatched filter hides v1 now.
	page, err = d.ListVideos(ctx, db.VideoFilter{UnwatchedOnly: true, IncludeShorts: false})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Videos[0].ID != "v3" {
		t.Fatalf("expected only v3 unwatched, got %+v", page.Videos)
	}
}
