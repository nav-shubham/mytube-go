package search

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/nav-shubham/mytube-go/internal/db"
)

// Suggestion represents an autocomplete item for the search dropdown.
type Suggestion struct {
	Type      string `json:"type"` // "channel" | "playlist" | "history"
	ID        string `json:"id,omitempty"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
}

// StatusResponse reports search indexing state.
type StatusResponse struct {
	TotalVideos   int64 `json:"total_videos"`
	IndexedVideos int64 `json:"indexed_videos"`
	PendingVideos int64 `json:"pending_videos"`
	IsIndexing    bool  `json:"is_indexing"`
}

// Manager coordinates background indexing, FTS5 candidate retrieval, ranking, and suggestions.
type Manager struct {
	db     *db.DB
	engine *Engine

	mu         sync.Mutex
	isIndexing bool
	recent     []string
	wakeCh     chan struct{}
}

// NewManager constructs a search Manager.
func NewManager(database *db.DB) *Manager {
	return &Manager{
		db:     database,
		engine: NewEngine(0.25),
		wakeCh: make(chan struct{}, 1),
	}
}

// TriggerIndex wakes the background indexer.
func (m *Manager) TriggerIndex() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

// Start runs the background search indexer loop until ctx is canceled.
func (m *Manager) Start(ctx context.Context) {
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(1 * time.Second):
		}

		m.IndexAllUnindexed(ctx)
		m.RefreshVocabulary(ctx)

		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-m.wakeCh:
				m.IndexAllUnindexed(ctx)
			case <-ticker.C:
				m.IndexAllUnindexed(ctx)
			}
		}
	}()
}

// IndexAllUnindexed builds search_docs rows for any videos missing from the index.
func (m *Manager) IndexAllUnindexed(ctx context.Context) int {
	ids, err := m.db.UnindexedSearchVideoIDs(ctx)
	if err != nil || len(ids) == 0 {
		return 0
	}

	m.mu.Lock()
	m.isIndexing = true
	m.mu.Unlock()

	count := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		raw, err := m.db.GetVideoRawSearchFields(ctx, id)
		if err != nil || raw == nil {
			continue
		}
		if err := m.db.UpsertSearchDoc(
			ctx,
			id,
			NormalizeText(raw.Title),
			NormalizeText(raw.ChannelTitle),
			NormalizeText(strings.Join(raw.Playlists, " ")),
			NormalizeText(raw.Description),
		); err == nil {
			count++
		}
	}

	m.mu.Lock()
	m.isIndexing = false
	m.mu.Unlock()

	if count > 0 {
		m.RefreshVocabulary(ctx)
	}
	return count
}

// RefreshVocabulary reloads title/channel vocabulary for spelling correction.
func (m *Manager) RefreshVocabulary(ctx context.Context) {
	docs, err := m.db.SearchDocsData(ctx, nil)
	if err != nil {
		log.Printf("search vocabulary refresh failed: %v", err)
		return
	}
	m.engine.BuildVocabulary(docs)
}

// Status returns indexing coverage and activity.
func (m *Manager) Status(ctx context.Context) StatusResponse {
	st, _ := m.db.SearchIndexingStatus(ctx)
	m.mu.Lock()
	busy := m.isIndexing
	m.mu.Unlock()
	return StatusResponse{
		TotalVideos:   st.TotalVideos,
		IndexedVideos: st.IndexedVideos,
		PendingVideos: st.PendingVideos,
		IsIndexing:    busy,
	}
}

func (m *Manager) recordRecent(q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make([]string, 0, 10)
	next = append(next, q)
	for _, prev := range m.recent {
		if prev != q && len(next) < 10 {
			next = append(next, prev)
		}
	}
	m.recent = next
}

// Suggestions returns live dropdown suggestions (channels, playlists, recent searches).
func (m *Manager) Suggestions(ctx context.Context, partial string, limit int) []Suggestion {
	if limit <= 0 {
		limit = 8
	}
	pq := NormalizeText(partial)
	out := make([]Suggestion, 0, limit)

	if channels, err := m.db.Queries.ListChannels(ctx); err == nil {
		for _, ch := range channels {
			chNorm := NormalizeText(ch.Title)
			hNorm := NormalizeText(ch.Handle)
			if pq == "" || strings.Contains(chNorm, pq) || strings.Contains(hNorm, pq) {
				out = append(out, Suggestion{
					Type:      "channel",
					ID:        ch.ID,
					Title:     ch.Title,
					Subtitle:  ch.Handle,
					Thumbnail: ch.Thumbnail,
				})
				if len(out) >= 4 {
					break
				}
			}
		}
	}

	if playlists, err := m.db.Queries.ListPlaylists(ctx); err == nil {
		for _, pl := range playlists {
			if pq == "" || strings.Contains(NormalizeText(pl.Title), pq) {
				out = append(out, Suggestion{
					Type:      "playlist",
					ID:        pl.ID,
					Title:     pl.Title,
					Subtitle:  pl.ChannelTitle,
					Thumbnail: pl.Thumbnail,
				})
				if len(out) >= 7 {
					break
				}
			}
		}
	}

	m.mu.Lock()
	recentCopy := append([]string(nil), m.recent...)
	m.mu.Unlock()

	for _, s := range recentCopy {
		if len(out) >= limit {
			break
		}
		if pq == "" || strings.Contains(NormalizeText(s), pq) {
			dup := false
			for _, ex := range out {
				if ex.Title == s {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, Suggestion{
					Type:     "history",
					Title:    s,
					Subtitle: "Recent search",
				})
			}
		}
	}
	if len(out) > limit {
		return out[:limit]
	}
	return out
}

// Search executes FTS5 pre-filtering with typo-safe fallback and multi-layer scoring.
func (m *Manager) Search(ctx context.Context, rawQuery, sortMode string) (Response, error) {
	q := strings.TrimSpace(rawQuery)
	synonyms, err := m.db.SynonymsMap(ctx)
	if err != nil {
		synonyms = map[string][]string{}
	}

	if q == "" {
		docs, err := m.db.SearchDocsData(ctx, nil)
		if err != nil {
			return Response{}, err
		}
		return m.engine.Search("", docs, synonyms, sortMode), nil
	}

	m.recordRecent(q)
	st, _ := m.db.SearchIndexingStatus(ctx)
	if st.IndexedVideos == 0 && st.TotalVideos > 0 {
		m.IndexAllUnindexed(ctx)
		st, _ = m.db.SearchIndexingStatus(ctx)
	}

	parsed := ParseQuery(q)
	expanded := append([]string(nil), parsed.FreeTokens...)
	for _, t := range parsed.FreeTokens {
		syns := synonyms[t]
		if len(syns) > 3 {
			syns = syns[:3]
		}
		expanded = append(expanded, syns...)
	}

	// Use FTS5 prefix pre-filtering when library is large and exact/prefix tokens match.
	var docs []db.SearchDoc
	if st.TotalVideos > 200 && len(expanded) > 0 && !parsed.hasFilters() {
		if candIDs, err := m.db.CandidateVideoIDsFTS(ctx, expanded, 1000); err == nil && len(candIDs) > 0 {
			docs, err = m.db.SearchDocsData(ctx, candIDs)
			if err != nil {
				return Response{}, err
			}
			res := m.engine.Search(q, docs, synonyms, sortMode)
			// If FTS5 yielded hits, return them; if 0 (e.g. severe typo or phonetic spelling),
			// fall through to full normalized scan so Damerau-Levenshtein & phonetics catch it.
			if res.Total > 0 {
				return res, nil
			}
		}
	}

	docs, err = m.db.SearchDocsData(ctx, nil)
	if err != nil {
		return Response{}, err
	}
	return m.engine.Search(q, docs, synonyms, sortMode), nil
}
