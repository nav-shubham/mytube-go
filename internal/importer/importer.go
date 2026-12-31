// Package importer copies all data from the legacy Python MyTube SQLite database
// into the Go MyTube database. The source DB is opened strictly read-only and the
// import is safe to re-run (idempotent upserts).
package importer

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"

	"github.com/nav-shubham/mytube-go/internal/db"
)

// TableStat summarizes row counts for a single table.
type TableStat struct {
	Table       string
	OldCount    int64
	NewCount    int64
	Skipped     int64
	Missing     bool
	SkipReasons []string
}

// Report summarizes an entire import run.
type Report struct {
	SourcePath string
	DestPath   string
	Tables     []TableStat
}

// TotalSkipped returns the sum of skipped rows across all tables.
func (r Report) TotalSkipped() int64 {
	var total int64
	for _, t := range r.Tables {
		total += t.Skipped
	}
	return total
}

// Print writes a formatted summary table of old, new, and skipped row counts.
func (r Report) Print(w io.Writer) {
	fmt.Fprintf(w, "Import summary\n  from: %s (read-only)\n  to:   %s\n\n", r.SourcePath, r.DestPath)
	fmt.Fprintf(w, "%-20s %8s %8s %8s\n", "TABLE", "OLD", "NEW", "SKIPPED")
	fmt.Fprintf(w, "%-20s %8s %8s %8s\n", strings.Repeat("-", 20), "--------", "--------", "--------")
	for _, t := range r.Tables {
		if t.Missing {
			fmt.Fprintf(w, "%-20s %8s %8d %8s  (not present in source)\n", t.Table, "-", t.NewCount, "-")
			continue
		}
		fmt.Fprintf(w, "%-20s %8d %8d %8d\n", t.Table, t.OldCount, t.NewCount, t.Skipped)
		for _, reason := range t.SkipReasons {
			fmt.Fprintf(w, "  skipped: %s\n", reason)
		}
	}
}

// Run opens srcPath read-only and idempotently imports every table into dst.
func Run(ctx context.Context, srcPath string, dst *db.DB) (Report, error) {
	src, err := db.OpenReadOnly(ctx, srcPath)
	if err != nil {
		return Report{}, err
	}
	defer src.Close()

	report := Report{
		SourcePath: srcPath,
		DestPath:   dst.Path,
	}

	tx, err := dst.SQL.BeginTx(ctx, nil)
	if err != nil {
		return Report{}, fmt.Errorf("begin destination transaction: %w", err)
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	steps := []func(context.Context, *sql.DB, *sql.Tx) (TableStat, error){
		importChannels,
		importPlaylists,
		importVideos,
		importPlaylistVideos,
		importSingleVideos,
		importWatchState,
		importWatchLater,
		importQuotaUsage,
		importSynonyms,
		importSavedSearches,
		importSearchDocs,
	}

	for _, step := range steps {
		stat, err := step(ctx, src, tx)
		if err != nil {
			return Report{}, err
		}
		report.Tables = append(report.Tables, stat)
	}

	if err := tx.Commit(); err != nil {
		return Report{}, fmt.Errorf("commit import transaction: %w", err)
	}
	tx = nil

	// Verify FTS5 virtual table counts match their content tables.
	for _, pair := range []struct {
		base string
		fts  string
	}{
		{"videos", "videos_fts"},
		{"search_docs", "search_docs_fts"},
	} {
		baseCount, err := countTable(ctx, dst.SQL, pair.base)
		if err != nil {
			return report, err
		}
		ftsCount, err := countTable(ctx, dst.SQL, pair.fts)
		if err != nil {
			return report, err
		}
		if ftsCount != baseCount {
			if _, err := dst.SQL.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s(%s) VALUES ('rebuild')", pair.fts, pair.fts)); err != nil {
				return report, fmt.Errorf("rebuild %s: %w", pair.fts, err)
			}
			ftsCount, _ = countTable(ctx, dst.SQL, pair.fts)
		}
		report.Tables = append(report.Tables, TableStat{
			Table:    pair.fts,
			OldCount: baseCount,
			NewCount: ftsCount,
		})
	}

	return report, nil
}

func tableExists(ctx context.Context, q *sql.DB, name string) (bool, error) {
	var found int
	err := q.QueryRowContext(ctx,
		"SELECT 1 FROM sqlite_master WHERE type='table' AND name = ?",
		name,
	).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func countTable(ctx context.Context, q queryRower, name string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, name)).Scan(&n)
	return n, err
}

func nullStr(ns sql.NullString, fallback string) string {
	if ns.Valid {
		return ns.String
	}
	return fallback
}

func nullInt(ni sql.NullInt64, fallback int64) int64 {
	if ni.Valid {
		return ni.Int64
	}
	return fallback
}

func recordSkip(stat *TableStat, msg string) {
	stat.Skipped++
	if len(stat.SkipReasons) < 20 {
		stat.SkipReasons = append(stat.SkipReasons, msg)
	}
}

func importChannels(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "channels"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `
		SELECT id, title, handle, thumbnail, uploads_playlist_id, group_name, added_at,
		       last_synced_at, max_videos, backfill_status, backfill_next_page_token,
		       backfill_fetched_count, backfill_total_count, backfill_last_run_at
		FROM channels`)
	if err != nil {
		return stat, fmt.Errorf("read channels: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO channels (
			id, title, handle, thumbnail, uploads_playlist_id, group_name, added_at,
			last_synced_at, max_videos, backfill_status, backfill_next_page_token,
			backfill_fetched_count, backfill_total_count, backfill_last_run_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			title = excluded.title,
			handle = excluded.handle,
			thumbnail = excluded.thumbnail,
			uploads_playlist_id = excluded.uploads_playlist_id,
			group_name = excluded.group_name,
			added_at = excluded.added_at,
			last_synced_at = excluded.last_synced_at,
			max_videos = excluded.max_videos,
			backfill_status = excluded.backfill_status,
			backfill_next_page_token = excluded.backfill_next_page_token,
			backfill_fetched_count = excluded.backfill_fetched_count,
			backfill_total_count = excluded.backfill_total_count,
			backfill_last_run_at = excluded.backfill_last_run_at`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var id, title, uploadsID, addedAt string
		var handle, thumb, group, lastSynced, bfStatus, bfToken, bfLastRun sql.NullString
		var maxVideos, bfFetched, bfTotal sql.NullInt64
		if err := rows.Scan(
			&id, &title, &handle, &thumb, &uploadsID, &group, &addedAt,
			&lastSynced, &maxVideos, &bfStatus, &bfToken, &bfFetched, &bfTotal, &bfLastRun,
		); err != nil {
			return stat, err
		}
		if _, err := stmt.ExecContext(ctx,
			id, title, nullStr(handle, ""), nullStr(thumb, ""), uploadsID,
			nullStr(group, "General"), addedAt, nullStr(lastSynced, ""),
			nullInt(maxVideos, 200), nullStr(bfStatus, "pending"),
			nullStr(bfToken, ""), nullInt(bfFetched, 0), nullInt(bfTotal, 0),
			nullStr(bfLastRun, ""),
		); err != nil {
			return stat, fmt.Errorf("upsert channel %s: %w", id, err)
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importPlaylists(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "playlists"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `
		SELECT id, title, channel_id, channel_title, thumbnail, group_name, added_at,
		       last_synced_at, backfill_status, backfill_next_page_token,
		       backfill_fetched_count, backfill_total_count, backfill_last_run_at
		FROM playlists`)
	if err != nil {
		return stat, fmt.Errorf("read playlists: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO playlists (
			id, title, channel_id, channel_title, thumbnail, group_name, added_at,
			last_synced_at, backfill_status, backfill_next_page_token,
			backfill_fetched_count, backfill_total_count, backfill_last_run_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			title = excluded.title,
			channel_id = excluded.channel_id,
			channel_title = excluded.channel_title,
			thumbnail = excluded.thumbnail,
			group_name = excluded.group_name,
			added_at = excluded.added_at,
			last_synced_at = excluded.last_synced_at,
			backfill_status = excluded.backfill_status,
			backfill_next_page_token = excluded.backfill_next_page_token,
			backfill_fetched_count = excluded.backfill_fetched_count,
			backfill_total_count = excluded.backfill_total_count,
			backfill_last_run_at = excluded.backfill_last_run_at`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var id, title, addedAt string
		var chID, chTitle, thumb, group, lastSynced, bfStatus, bfToken, bfLastRun sql.NullString
		var bfFetched, bfTotal sql.NullInt64
		if err := rows.Scan(
			&id, &title, &chID, &chTitle, &thumb, &group, &addedAt,
			&lastSynced, &bfStatus, &bfToken, &bfFetched, &bfTotal, &bfLastRun,
		); err != nil {
			return stat, err
		}
		if _, err := stmt.ExecContext(ctx,
			id, title, nullStr(chID, ""), nullStr(chTitle, ""), nullStr(thumb, ""),
			nullStr(group, "Playlists"), addedAt, nullStr(lastSynced, ""),
			nullStr(bfStatus, "pending"), nullStr(bfToken, ""),
			nullInt(bfFetched, 0), nullInt(bfTotal, 0), nullStr(bfLastRun, ""),
		); err != nil {
			return stat, fmt.Errorf("upsert playlist %s: %w", id, err)
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importVideos(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "videos"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `
		SELECT id, channel_id, channel_title, title, description, thumbnail,
		       published_at, duration_seconds, embeddable, live_status, is_short
		FROM videos`)
	if err != nil {
		return stat, fmt.Errorf("read videos: %w", err)
	}
	defer rows.Close()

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
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var id, chID, title, publishedAt string
		var chTitle, desc, thumb, liveStatus sql.NullString
		var dur, embeddable, isShort sql.NullInt64
		if err := rows.Scan(
			&id, &chID, &chTitle, &title, &desc, &thumb,
			&publishedAt, &dur, &embeddable, &liveStatus, &isShort,
		); err != nil {
			return stat, err
		}
		if _, err := stmt.ExecContext(ctx,
			id, chID, nullStr(chTitle, ""), title, nullStr(desc, ""), nullStr(thumb, ""),
			publishedAt, nullInt(dur, 0), nullInt(embeddable, 1),
			nullStr(liveStatus, "none"), nullInt(isShort, 0),
		); err != nil {
			return stat, fmt.Errorf("upsert video %s: %w", id, err)
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func rowExists(ctx context.Context, tx *sql.Tx, query, key string) (bool, error) {
	var found int
	err := tx.QueryRowContext(ctx, query, key).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func importPlaylistVideos(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "playlist_videos"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT playlist_id, video_id, position FROM playlist_videos`)
	if err != nil {
		return stat, fmt.Errorf("read playlist_videos: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO playlist_videos (playlist_id, video_id, position)
		VALUES (?, ?, ?)
		ON CONFLICT (playlist_id, video_id) DO UPDATE SET position = excluded.position`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var plID, vid string
		var pos sql.NullInt64
		if err := rows.Scan(&plID, &vid, &pos); err != nil {
			return stat, err
		}
		hasPl, err := rowExists(ctx, tx, "SELECT 1 FROM playlists WHERE id = ?", plID)
		if err != nil {
			return stat, err
		}
		hasVid, err := rowExists(ctx, tx, "SELECT 1 FROM videos WHERE id = ?", vid)
		if err != nil {
			return stat, err
		}
		if !hasPl || !hasVid {
			recordSkip(&stat, fmt.Sprintf("missing FK for playlist=%s video=%s", plID, vid))
			continue
		}
		if _, err := stmt.ExecContext(ctx, plID, vid, nullInt(pos, 0)); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importSingleVideos(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "single_videos"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT video_id, group_name, added_at FROM single_videos`)
	if err != nil {
		return stat, fmt.Errorf("read single_videos: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO single_videos (video_id, group_name, added_at)
		VALUES (?, ?, ?)
		ON CONFLICT (video_id) DO UPDATE SET
			group_name = excluded.group_name,
			added_at = excluded.added_at`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var vid, addedAt string
		var group sql.NullString
		if err := rows.Scan(&vid, &group, &addedAt); err != nil {
			return stat, err
		}
		hasVid, err := rowExists(ctx, tx, "SELECT 1 FROM videos WHERE id = ?", vid)
		if err != nil {
			return stat, err
		}
		if !hasVid {
			recordSkip(&stat, fmt.Sprintf("missing video_id=%s", vid))
			continue
		}
		if _, err := stmt.ExecContext(ctx, vid, nullStr(group, "Saved"), addedAt); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importWatchState(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "watch_state"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT video_id, watched, progress_seconds, updated_at FROM watch_state`)
	if err != nil {
		return stat, fmt.Errorf("read watch_state: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO watch_state (video_id, watched, progress_seconds, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (video_id) DO UPDATE SET
			watched = excluded.watched,
			progress_seconds = excluded.progress_seconds,
			updated_at = excluded.updated_at`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var vid string
		var watched, progress sql.NullInt64
		var updatedAt sql.NullString
		if err := rows.Scan(&vid, &watched, &progress, &updatedAt); err != nil {
			return stat, err
		}
		hasVid, err := rowExists(ctx, tx, "SELECT 1 FROM videos WHERE id = ?", vid)
		if err != nil {
			return stat, err
		}
		if !hasVid {
			recordSkip(&stat, fmt.Sprintf("missing video_id=%s", vid))
			continue
		}
		if _, err := stmt.ExecContext(ctx, vid, nullInt(watched, 0), nullInt(progress, 0), nullStr(updatedAt, "")); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importWatchLater(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "watch_later"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT video_id, added_at FROM watch_later`)
	if err != nil {
		return stat, fmt.Errorf("read watch_later: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO watch_later (video_id, added_at)
		VALUES (?, ?)
		ON CONFLICT (video_id) DO UPDATE SET added_at = excluded.added_at`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var vid, addedAt string
		if err := rows.Scan(&vid, &addedAt); err != nil {
			return stat, err
		}
		hasVid, err := rowExists(ctx, tx, "SELECT 1 FROM videos WHERE id = ?", vid)
		if err != nil {
			return stat, err
		}
		if !hasVid {
			recordSkip(&stat, fmt.Sprintf("missing video_id=%s", vid))
			continue
		}
		if _, err := stmt.ExecContext(ctx, vid, addedAt); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importQuotaUsage(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "quota_usage"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT date, units FROM quota_usage`)
	if err != nil {
		return stat, fmt.Errorf("read quota_usage: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO quota_usage (date, units)
		VALUES (?, ?)
		ON CONFLICT (date) DO UPDATE SET units = MAX(quota_usage.units, excluded.units)`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var date string
		var units sql.NullInt64
		if err := rows.Scan(&date, &units); err != nil {
			return stat, err
		}
		if _, err := stmt.ExecContext(ctx, date, nullInt(units, 0)); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importSynonyms(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "synonyms"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT term, alias FROM synonyms ORDER BY id ASC`)
	if err != nil {
		return stat, fmt.Errorf("read synonyms: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO synonyms (term, alias)
		VALUES (?, ?)
		ON CONFLICT (term, alias) DO NOTHING`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var term, alias string
		if err := rows.Scan(&term, &alias); err != nil {
			return stat, err
		}
		if strings.TrimSpace(term) == "" || strings.TrimSpace(alias) == "" {
			recordSkip(&stat, fmt.Sprintf("empty term/alias (%q, %q)", term, alias))
			continue
		}
		if _, err := stmt.ExecContext(ctx, term, alias); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importSavedSearches(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "saved_searches"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `SELECT id, name, query, filters, created_at FROM saved_searches`)
	if err != nil {
		return stat, fmt.Errorf("read saved_searches: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO saved_searches (id, name, query, filters, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			query = excluded.query,
			filters = excluded.filters,
			created_at = excluded.created_at`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var id, name, query, createdAt string
		var filters sql.NullString
		if err := rows.Scan(&id, &name, &query, &filters, &createdAt); err != nil {
			return stat, err
		}
		if _, err := stmt.ExecContext(ctx, id, name, query, nullStr(filters, ""), createdAt); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}

func importSearchDocs(ctx context.Context, src *sql.DB, tx *sql.Tx) (TableStat, error) {
	stat := TableStat{Table: "search_docs"}
	exists, err := tableExists(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}
	if !exists {
		stat.Missing = true
		stat.NewCount, err = countTable(ctx, tx, stat.Table)
		return stat, err
	}
	stat.OldCount, err = countTable(ctx, src, stat.Table)
	if err != nil {
		return stat, err
	}

	rows, err := src.QueryContext(ctx, `
		SELECT video_id, title_norm, channel_norm, playlists_norm, desc_norm, embedding
		FROM search_docs`)
	if err != nil {
		return stat, fmt.Errorf("read search_docs: %w", err)
	}
	defer rows.Close()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO search_docs (video_id, title_norm, channel_norm, playlists_norm, desc_norm, embedding)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (video_id) DO UPDATE SET
			title_norm = excluded.title_norm,
			channel_norm = excluded.channel_norm,
			playlists_norm = excluded.playlists_norm,
			desc_norm = excluded.desc_norm,
			embedding = excluded.embedding`)
	if err != nil {
		return stat, err
	}
	defer stmt.Close()

	for rows.Next() {
		var vid, titleNorm, chNorm, plNorm, descNorm string
		var emb []byte
		if err := rows.Scan(&vid, &titleNorm, &chNorm, &plNorm, &descNorm, &emb); err != nil {
			return stat, err
		}
		hasVid, err := rowExists(ctx, tx, "SELECT 1 FROM videos WHERE id = ?", vid)
		if err != nil {
			return stat, err
		}
		if !hasVid {
			recordSkip(&stat, fmt.Sprintf("missing video_id=%s", vid))
			continue
		}
		var embArg any
		if len(emb) > 0 {
			embArg = emb
		}
		if _, err := stmt.ExecContext(ctx, vid, titleNorm, chNorm, plNorm, descNorm, embArg); err != nil {
			return stat, err
		}
	}
	if err := rows.Err(); err != nil {
		return stat, err
	}
	stat.NewCount, err = countTable(ctx, tx, stat.Table)
	return stat, err
}
