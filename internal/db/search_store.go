package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// SearchDoc holds a normalized document joined with video metadata for ranking.
type SearchDoc struct {
	VideoID          string
	TitleNorm        string
	ChannelNorm      string
	PlaylistsNorm    string
	DescNorm         string
	RawTitle         string
	RawChannel       string
	ChannelID        string
	ChannelThumbnail string
	Thumbnail        string
	PublishedAt      string
	DurationSeconds  int64
	Embeddable       int64
	LiveStatus       string
	IsShort          int64
	Watched          int64
	ProgressSeconds  int64
	InWatchLater     int64
	IsSaved          int64
}

// RawSearchFields holds unnormalized source text for building a search_docs entry.
type RawSearchFields struct {
	VideoID      string
	Title        string
	ChannelTitle string
	Description  string
	Playlists    []string
}

// Synonym represents a search alias pair.
type Synonym struct {
	ID    int64  `json:"id"`
	Term  string `json:"term"`
	Alias string `json:"alias"`
}

// SavedSearch represents a pinned search smart list.
type SavedSearch struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Query     string `json:"query"`
	Filters   string `json:"filters"`
	CreatedAt string `json:"created_at"`
}

// SearchIndexingStatus reports search index coverage.
type SearchIndexingStatus struct {
	TotalVideos   int64 `json:"total_videos"`
	IndexedVideos int64 `json:"indexed_videos"`
	PendingVideos int64 `json:"pending_videos"`
}

// UpsertSearchDoc inserts or updates a normalized search document.
func (d *DB) UpsertSearchDoc(ctx context.Context, videoID, titleNorm, channelNorm, playlistsNorm, descNorm string) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO search_docs (video_id, title_norm, channel_norm, playlists_norm, desc_norm)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (video_id) DO UPDATE SET
			title_norm = excluded.title_norm,
			channel_norm = excluded.channel_norm,
			playlists_norm = excluded.playlists_norm,
			desc_norm = excluded.desc_norm`,
		videoID, titleNorm, channelNorm, playlistsNorm, descNorm,
	)
	return err
}

// UnindexedSearchVideoIDs returns video IDs missing from search_docs.
func (d *DB) UnindexedSearchVideoIDs(ctx context.Context) ([]string, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT v.id FROM videos v
		LEFT JOIN search_docs sd ON sd.video_id = v.id
		WHERE sd.video_id IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetVideoRawSearchFields fetches raw text fields for building a search_docs entry.
func (d *DB) GetVideoRawSearchFields(ctx context.Context, videoID string) (*RawSearchFields, error) {
	var r RawSearchFields
	err := d.SQL.QueryRowContext(ctx, `SELECT id, title, channel_title, description FROM videos WHERE id = ?`, videoID).
		Scan(&r.VideoID, &r.Title, &r.ChannelTitle, &r.Description)
	if err != nil {
		return nil, err
	}

	rows, err := d.SQL.QueryContext(ctx, `
		SELECT p.title FROM playlist_videos pv
		JOIN playlists p ON p.id = pv.playlist_id
		WHERE pv.video_id = ?`, videoID)
	if err != nil {
		return &r, nil
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err == nil {
			r.Playlists = append(r.Playlists, t)
		}
	}
	return &r, nil
}

// SearchIndexingStatus returns total vs indexed video counts.
func (d *DB) SearchIndexingStatus(ctx context.Context) (SearchIndexingStatus, error) {
	var st SearchIndexingStatus
	if err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM videos`).Scan(&st.TotalVideos); err != nil {
		return st, err
	}
	if err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM search_docs`).Scan(&st.IndexedVideos); err != nil {
		return st, err
	}
	if st.TotalVideos > st.IndexedVideos {
		st.PendingVideos = st.TotalVideos - st.IndexedVideos
	}
	return st, nil
}

// CandidateVideoIDsFTS runs a hand-written FTS5 prefix MATCH query against search_docs_fts.
func (d *DB) CandidateVideoIDsFTS(ctx context.Context, tokens []string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 1000
	}
	var parts []string
	seen := make(map[string]struct{})
	for _, raw := range tokens {
		tok := sanitizeFTSToken(raw)
		if len(tok) < 2 {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		seen[tok] = struct{}{}
		parts = append(parts, `"`+tok+`"*`)
	}
	if len(parts) == 0 {
		return nil, nil
	}

	matchExpr := strings.Join(parts, " OR ")
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT video_id FROM search_docs_fts
		WHERE search_docs_fts MATCH ?
		ORDER BY bm25(search_docs_fts, 0.0, 3.0, 2.0, 2.0, 1.0)
		LIMIT ?`, matchExpr, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func sanitizeFTSToken(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SearchDocsData loads normalized search documents joined with video/watch metadata.
// If videoIDs is non-empty, only those IDs are loaded.
func (d *DB) SearchDocsData(ctx context.Context, videoIDs []string) ([]SearchDoc, error) {
	baseQuery := `
		SELECT
			sd.video_id, sd.title_norm, sd.channel_norm, sd.playlists_norm, sd.desc_norm,
			v.title, v.channel_title, v.channel_id, COALESCE(c.thumbnail, ''),
			v.thumbnail, v.published_at, v.duration_seconds, v.embeddable,
			v.live_status, v.is_short,
			COALESCE(ws.watched, 0), COALESCE(ws.progress_seconds, 0),
			CASE WHEN wl.video_id IS NOT NULL THEN 1 ELSE 0 END,
			CASE WHEN sv.video_id IS NOT NULL THEN 1 ELSE 0 END
		FROM search_docs sd
		JOIN videos v ON v.id = sd.video_id
		LEFT JOIN channels c ON c.id = v.channel_id
		LEFT JOIN watch_state ws ON ws.video_id = v.id
		LEFT JOIN watch_later wl ON wl.video_id = v.id
		LEFT JOIN single_videos sv ON sv.video_id = v.id`

	var args []any
	if len(videoIDs) > 0 {
		placeholders := make([]string, len(videoIDs))
		for i, id := range videoIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		baseQuery += " WHERE sd.video_id IN (" + strings.Join(placeholders, ",") + ")"
	}

	rows, err := d.SQL.QueryContext(ctx, baseQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var docs []SearchDoc
	for rows.Next() {
		var doc SearchDoc
		if err := rows.Scan(
			&doc.VideoID, &doc.TitleNorm, &doc.ChannelNorm, &doc.PlaylistsNorm, &doc.DescNorm,
			&doc.RawTitle, &doc.RawChannel, &doc.ChannelID, &doc.ChannelThumbnail,
			&doc.Thumbnail, &doc.PublishedAt, &doc.DurationSeconds, &doc.Embeddable,
			&doc.LiveStatus, &doc.IsShort,
			&doc.Watched, &doc.ProgressSeconds, &doc.InWatchLater, &doc.IsSaved,
		); err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	return docs, rows.Err()
}

// ListSynonyms returns all stored search synonyms.
func (d *DB) ListSynonyms(ctx context.Context) ([]Synonym, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT id, term, alias FROM synonyms ORDER BY LOWER(term) ASC, LOWER(alias) ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Synonym, 0)
	for rows.Next() {
		var s Synonym
		if err := rows.Scan(&s.ID, &s.Term, &s.Alias); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AddSynonym inserts a synonym pair (idempotent on duplicates).
func (d *DB) AddSynonym(ctx context.Context, term, alias string) (Synonym, error) {
	t := strings.ToLower(strings.TrimSpace(term))
	a := strings.ToLower(strings.TrimSpace(alias))
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO synonyms (term, alias) VALUES (?, ?)
		ON CONFLICT (term, alias) DO NOTHING`, t, a)
	if err != nil {
		return Synonym{}, err
	}
	var s Synonym
	err = d.SQL.QueryRowContext(ctx, `SELECT id, term, alias FROM synonyms WHERE term = ? AND alias = ?`, t, a).
		Scan(&s.ID, &s.Term, &s.Alias)
	return s, err
}

// DeleteSynonym removes a synonym by ID.
func (d *DB) DeleteSynonym(ctx context.Context, id int64) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM synonyms WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SynonymsMap returns a bidirectional lowercase lookup map of synonyms.
func (d *DB) SynonymsMap(ctx context.Context) (map[string][]string, error) {
	list, err := d.ListSynonyms(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string][]string)
	appendUnique := func(k, v string) {
		for _, existing := range m[k] {
			if existing == v {
				return
			}
		}
		m[k] = append(m[k], v)
	}
	for _, s := range list {
		t := strings.ToLower(strings.TrimSpace(s.Term))
		a := strings.ToLower(strings.TrimSpace(s.Alias))
		if t != "" && a != "" {
			appendUnique(t, a)
			appendUnique(a, t)
		}
	}
	return m, nil
}

// AddSavedSearch creates a new saved search smart list.
func (d *DB) AddSavedSearch(ctx context.Context, name, query, filters string) (SavedSearch, error) {
	id, err := randomID(8)
	if err != nil {
		return SavedSearch{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = d.SQL.ExecContext(ctx, `
		INSERT INTO saved_searches (id, name, query, filters, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		id, strings.TrimSpace(name), strings.TrimSpace(query), strings.TrimSpace(filters), now,
	)
	if err != nil {
		return SavedSearch{}, err
	}
	return SavedSearch{
		ID:        id,
		Name:      strings.TrimSpace(name),
		Query:     strings.TrimSpace(query),
		Filters:   strings.TrimSpace(filters),
		CreatedAt: now,
	}, nil
}

// DeleteSavedSearch deletes a saved search by ID.
func (d *DB) DeleteSavedSearch(ctx context.Context, id string) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM saved_searches WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func randomID(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
