package httpapi

import (
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/nav-shubham/mytube-go/internal/search"
)

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	sortMode := q.Get("sort")
	if sortMode == "" {
		sortMode = "relevance"
	}
	page := parsePositiveInt(q.Get("page"), 1)
	limit := parsePositiveInt(q.Get("limit"), 24)
	if limit > 100 {
		limit = 100
	}

	res, err := s.search.Search(r.Context(), query, sortMode)
	if err != nil {
		log.Printf("search failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Search failed")
		return
	}

	start := (page - 1) * limit
	if start > len(res.Results) {
		start = len(res.Results)
	}
	end := start + limit
	if end > len(res.Results) {
		end = len(res.Results)
	}
	st := s.search.Status(r.Context())

	writeJSON(w, http.StatusOK, map[string]any{
		"results":              res.Results[start:end],
		"total":                res.Total,
		"page":                 page,
		"limit":                limit,
		"has_more":             end < res.Total,
		"did_you_mean":         res.DidYouMean,
		"auto_corrected":       res.AutoCorrected,
		"corrected_query":      res.CorrectedQuery,
		"original_query":       res.OriginalQuery,
		"ignored_tokens":       res.IgnoredTokens,
		"indexing_in_progress": st.IsIndexing || st.PendingVideos > 0,
	})
}

func (s *Server) handleSearchSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	suggestions := s.search.Suggestions(r.Context(), q, 8)
	if suggestions == nil {
		suggestions = []search.Suggestion{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": suggestions})
}

func (s *Server) handleSearchStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.search.Status(r.Context()))
}

func (s *Server) handleListSynonyms(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListSynonyms(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to load synonyms")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"synonyms": list})
}

func (s *Server) handleAddSynonym(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Term  string `json:"term"`
		Alias string `json:"alias"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Term) == "" || strings.TrimSpace(req.Alias) == "" {
		writeError(w, http.StatusBadRequest, "Both term and alias are required.")
		return
	}
	syn, err := s.db.AddSynonym(r.Context(), req.Term, req.Alias)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to add synonym")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"success": true, "synonym": syn})
}

func (s *Server) handleDeleteSynonym(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid synonym ID")
		return
	}
	ok, err := s.db.DeleteSynonym(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to delete synonym")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "Synonym not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) handleListSavedSearches(w http.ResponseWriter, r *http.Request) {
	searches, err := s.db.Queries.ListSavedSearches(r.Context())
	if err != nil {
		log.Printf("list saved searches failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Failed to load saved searches")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved_searches": searches})
}

func (s *Server) handleAddSavedSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Query   string `json:"query"`
		Filters string `json:"filters"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Query) == "" {
		writeError(w, http.StatusBadRequest, "Name and query are required.")
		return
	}
	ss, err := s.db.AddSavedSearch(r.Context(), req.Name, req.Query, req.Filters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to save search")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"success": true, "saved_search": ss})
}

func (s *Server) handleDeleteSavedSearch(w http.ResponseWriter, r *http.Request) {
	ok, err := s.db.DeleteSavedSearch(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to delete saved search")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "Saved search not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
