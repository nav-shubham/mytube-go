package search

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nav-shubham/mytube-go/internal/db"
)

// ParsedQuery holds structured tokens and inline operators extracted from a search query.
type ParsedQuery struct {
	RawQuery      string
	FreeTokens    []string
	ExactPhrases  []string
	ExcludedWords []string
	Channel       string
	Playlist      string
	Status        string // "unwatched" | "watched" | "later"
	MinDuration   *int64
	MaxDuration   *int64
	After         string
	Before        string
}

var (
	quotedRe   = regexp.MustCompile(`"([^"]+)"`)
	durationRe = regexp.MustCompile(`^(\d+)(s|m|h)?$`)
	dateRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
)

func parseDurationFilter(val string) (int64, bool) {
	m := durationRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(val)))
	if m == nil {
		return 0, false
	}
	num, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, false
	}
	switch m[2] {
	case "h":
		return num * 3600, true
	case "m":
		return num * 60, true
	default:
		return num, true
	}
}

// ParseQuery extracts quoted phrases, exclusions, and inline filters.
func ParseQuery(raw string) ParsedQuery {
	pq := ParsedQuery{RawQuery: strings.TrimSpace(raw)}
	if pq.RawQuery == "" {
		return pq
	}

	text := pq.RawQuery
	for _, m := range quotedRe.FindAllStringSubmatch(text, -1) {
		if n := NormalizeText(m[1]); n != "" {
			pq.ExactPhrases = append(pq.ExactPhrases, n)
		}
	}
	text = quotedRe.ReplaceAllString(text, " ")

	var freeParts []string
	for _, tok := range strings.Fields(text) {
		low := strings.ToLower(tok)
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			if ex := NormalizeText(tok[1:]); ex != "" {
				pq.ExcludedWords = append(pq.ExcludedWords, ex)
			}
			continue
		}
		switch low {
		case "unwatched", "watched", "later":
			pq.Status = low
			continue
		}
		if key, val, ok := strings.Cut(tok, ":"); ok {
			switch strings.ToLower(key) {
			case "channel":
				pq.Channel = NormalizeText(val)
				continue
			case "playlist":
				pq.Playlist = NormalizeText(val)
				continue
			case "after":
				if dateRe.MatchString(val) {
					pq.After = val[:10]
					continue
				}
			case "before":
				if dateRe.MatchString(val) {
					pq.Before = val[:10]
					continue
				}
			case "duration":
				if strings.HasPrefix(val, ">") {
					if sec, ok := parseDurationFilter(val[1:]); ok {
						pq.MinDuration = &sec
						continue
					}
				} else if strings.HasPrefix(val, "<") {
					if sec, ok := parseDurationFilter(val[1:]); ok {
						pq.MaxDuration = &sec
						continue
					}
				}
			}
		}
		freeParts = append(freeParts, tok)
	}

	if normFree := NormalizeText(strings.Join(freeParts, " ")); normFree != "" {
		pq.FreeTokens = strings.Fields(normFree)
	}
	return pq
}

func (pq ParsedQuery) hasFilters() bool {
	return pq.Channel != "" || pq.Playlist != "" || pq.Status != "" ||
		pq.MinDuration != nil || pq.MaxDuration != nil || pq.After != "" || pq.Before != ""
}

// ResultItem represents a ranked search hit returned by /api/search.
type ResultItem struct {
	ID               string   `json:"id"`
	ChannelID        string   `json:"channel_id"`
	ChannelTitle     string   `json:"channel_title"`
	ChannelThumbnail string   `json:"channel_thumbnail"`
	Title            string   `json:"title"`
	Thumbnail        string   `json:"thumbnail"`
	PublishedAt      string   `json:"published_at"`
	DurationSeconds  int64    `json:"duration_seconds"`
	Embeddable       int64    `json:"embeddable"`
	LiveStatus       string   `json:"live_status"`
	IsShort          int64    `json:"is_short"`
	Watched          int64    `json:"watched"`
	ProgressSeconds  int64    `json:"progress_seconds"`
	InWatchLater     int64    `json:"in_watch_later"`
	IsSaved          int64    `json:"is_saved"`
	Score            float64  `json:"score"`
	MatchReason      string   `json:"match_reason"`
	MatchReasons     []string `json:"match_reasons"`
	MatchedTokens    []string `json:"matched_tokens"`
	HighlightTokens  []string `json:"highlight_tokens"`
}

// Response is returned by Engine.Search.
type Response struct {
	Results        []ResultItem `json:"results"`
	Total          int          `json:"total"`
	DidYouMean     string       `json:"did_you_mean,omitempty"`
	AutoCorrected  bool         `json:"auto_corrected"`
	CorrectedQuery string       `json:"corrected_query,omitempty"`
	OriginalQuery  string       `json:"original_query,omitempty"`
	IgnoredTokens  []string     `json:"ignored_tokens"`
}

// Engine scores normalized search documents with multi-layer matching.
type Engine struct {
	MinScore float64
	mu       sync.RWMutex
	vocab    map[string]struct{}
}

// NewEngine constructs an Engine.
func NewEngine(minScore float64) *Engine {
	if minScore <= 0 {
		minScore = 0.25
	}
	return &Engine{
		MinScore: minScore,
		vocab:    make(map[string]struct{}),
	}
}

// BuildVocabulary refreshes the title+channel token vocabulary used for spelling suggestions.
func (e *Engine) BuildVocabulary(docs []db.SearchDoc) {
	vocab := make(map[string]struct{}, len(docs)*3)
	for _, d := range docs {
		for _, w := range strings.Fields(d.TitleNorm) {
			if len(w) >= 3 {
				vocab[w] = struct{}{}
			}
		}
		for _, w := range strings.Fields(d.ChannelNorm) {
			if len(w) >= 3 {
				vocab[w] = struct{}{}
			}
		}
	}
	e.mu.Lock()
	e.vocab = vocab
	e.mu.Unlock()
}

// FindDidYouMean returns the closest vocabulary word within edit distance 1 (len<=6) or 2 (len>=7).
func (e *Engine) FindDidYouMean(token string) string {
	if len(token) < 4 {
		return ""
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.vocab) == 0 {
		return ""
	}
	if _, exact := e.vocab[token]; exact {
		return ""
	}
	maxDist := 1
	if len(token) >= 7 {
		maxDist = 2
	}
	best := ""
	bestDist := maxDist + 1
	for cand := range e.vocab {
		diff := len(cand) - len(token)
		if diff < -maxDist || diff > maxDist {
			continue
		}
		if d := DamerauLevenshtein(token, cand); d <= maxDist && d < bestDist {
			bestDist = d
			best = cand
		}
	}
	return best
}

func maxEditDist(token string) int {
	if len(token) <= 6 {
		return 1
	}
	return 2
}

func fuzzyContains(needle, haystack string) bool {
	if strings.Contains(haystack, needle) {
		return true
	}
	nToks := strings.Fields(needle)
	hToks := strings.Fields(haystack)
	if len(nToks) == 0 || len(hToks) == 0 {
		return false
	}
	for _, nt := range nToks {
		md := maxEditDist(nt)
		found := false
		for _, ht := range hToks {
			if strings.Contains(ht, nt) || (len(nt) >= 3 && DamerauLevenshtein(nt, ht) <= md) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Search runs multi-layer ranking over candidate docs.
func (e *Engine) Search(rawQuery string, docs []db.SearchDoc, synonymsMap map[string][]string, sortMode string) Response {
	return e.searchInternal(rawQuery, docs, synonymsMap, sortMode, false)
}

func (e *Engine) searchInternal(rawQuery string, docs []db.SearchDoc, synonymsMap map[string][]string, sortMode string, isAutoRetry bool) Response {
	parsed := ParseQuery(rawQuery)
	if len(parsed.FreeTokens) == 0 && len(parsed.ExactPhrases) == 0 && !parsed.hasFilters() {
		items := make([]ResultItem, 0, len(docs))
		for _, d := range docs {
			items = append(items, docToResult(d, 0, "", nil))
		}
		return Response{Results: items, Total: len(items), IgnoredTokens: []string{}}
	}

	// Step A: Inline filters & exclusions.
	filtered := make([]db.SearchDoc, 0, len(docs))
	for _, d := range docs {
		if len(parsed.ExcludedWords) > 0 {
			combined := d.TitleNorm + " " + d.ChannelNorm + " " + d.DescNorm
			excluded := false
			for _, ex := range parsed.ExcludedWords {
				if strings.Contains(combined, ex) {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
		}
		switch parsed.Status {
		case "unwatched":
			if d.Watched == 1 {
				continue
			}
		case "watched":
			if d.Watched != 1 {
				continue
			}
		case "later":
			if d.InWatchLater != 1 {
				continue
			}
		}
		if parsed.MinDuration != nil && d.DurationSeconds < *parsed.MinDuration {
			continue
		}
		if parsed.MaxDuration != nil && d.DurationSeconds > *parsed.MaxDuration {
			continue
		}
		if len(d.PublishedAt) >= 10 {
			pub := d.PublishedAt[:10]
			if parsed.After != "" && pub < parsed.After {
				continue
			}
			if parsed.Before != "" && pub > parsed.Before {
				continue
			}
		}
		if parsed.Channel != "" && !fuzzyContains(parsed.Channel, d.ChannelNorm) {
			continue
		}
		if parsed.Playlist != "" && !fuzzyContains(parsed.Playlist, d.PlaylistsNorm) {
			continue
		}
		filtered = append(filtered, d)
	}

	// Step B: Did-you-mean detection.
	corrections := make(map[string]string)
	for _, t := range parsed.FreeTokens {
		if dym := e.FindDidYouMean(t); dym != "" && dym != t {
			corrections[t] = dym
		}
	}
	correctedQuery := ""
	didYouMean := ""
	if len(corrections) > 0 {
		parts := make([]string, len(parsed.FreeTokens))
		for i, t := range parsed.FreeTokens {
			if c, ok := corrections[t]; ok {
				parts[i] = c
			} else {
				parts[i] = t
			}
		}
		correctedQuery = strings.Join(parts, " ")
		didYouMean = correctedQuery
	}

	// Step C: Score documents.
	tokenHits := make(map[string]int, len(parsed.FreeTokens))
	scored := make([]ResultItem, 0)
	nowYear := time.Now().Year()

	for _, doc := range filtered {
		titleToks := strings.Fields(doc.TitleNorm)
		titleSet := make(map[string]struct{}, len(titleToks))
		titlePhonSet := make(map[string]struct{}, len(titleToks))
		for _, w := range titleToks {
			titleSet[w] = struct{}{}
			titlePhonSet[PhoneticCode(w)] = struct{}{}
		}
		chToks := strings.Fields(doc.ChannelNorm)
		chSet := make(map[string]struct{}, len(chToks))
		for _, w := range chToks {
			chSet[w] = struct{}{}
		}

		score := 0.0
		reasons := make(map[string]struct{})
		matchedToks := make([]string, 0, len(parsed.FreeTokens))

		for _, phrase := range parsed.ExactPhrases {
			switch {
			case strings.Contains(doc.TitleNorm, phrase):
				score += 3.5
				reasons["exact phrase"] = struct{}{}
			case strings.Contains(doc.ChannelNorm, phrase):
				score += 2.0
				reasons["channel"] = struct{}{}
			case strings.Contains(doc.PlaylistsNorm, phrase):
				score += 2.0
				reasons["playlist"] = struct{}{}
			case strings.Contains(doc.DescNorm, phrase):
				score += 1.0
				reasons["description"] = struct{}{}
			}
		}

		for _, qTok := range parsed.FreeTokens {
			qPhon := PhoneticCode(qTok)
			syns := synonymsMap[qTok]
			best := 0.0
			matched := false

			// Title matches (weight 3)
			if _, ok := titleSet[qTok]; ok {
				best = max(best, 3.0)
				reasons["title"] = struct{}{}
				matched = true
			} else if len(qTok) >= 3 && hasPrefixIn(titleToks, qTok) {
				best = max(best, 2.5)
				reasons["title"] = struct{}{}
				matched = true
			} else {
				if len(qTok) >= 4 {
					md := maxEditDist(qTok)
					for _, tt := range titleToks {
						diff := len(tt) - len(qTok)
						if diff < -md || diff > md {
							continue
						}
						if dist := DamerauLevenshtein(qTok, tt); dist <= md {
							sim := 1.0 - float64(dist)/float64(max(len(qTok), len(tt)))
							best = max(best, 2.3*sim)
							reasons["title"] = struct{}{}
							reasons["spelling corrected"] = struct{}{}
							matched = true
							break
						}
					}
				}
				if !matched {
					if _, ok := titlePhonSet[qPhon]; ok && len(qPhon) >= 2 {
						best = max(best, 2.1)
						reasons["title"] = struct{}{}
						reasons["phonetic"] = struct{}{}
						matched = true
					}
				}
				if !matched {
					for _, syn := range syns {
						if strings.Contains(doc.TitleNorm, syn) {
							best = max(best, 2.4)
							reasons["synonym"] = struct{}{}
							matched = true
							break
						}
					}
				}
			}

			// Channel & playlist matches (weight 2)
			_, inCh := chSet[qTok]
			if inCh || (len(qTok) >= 3 && hasPrefixIn(chToks, qTok)) {
				best = max(best, 2.0)
				reasons["channel"] = struct{}{}
				matched = true
			} else if strings.Contains(doc.PlaylistsNorm, qTok) {
				best = max(best, 1.8)
				reasons["playlist"] = struct{}{}
				matched = true
			} else {
				for _, syn := range syns {
					if strings.Contains(doc.ChannelNorm, syn) || strings.Contains(doc.PlaylistsNorm, syn) {
						best = max(best, 1.7)
						reasons["synonym"] = struct{}{}
						matched = true
						break
					}
				}
			}

			// Description matches (weight 1)
			if !matched {
				if strings.Contains(doc.DescNorm, qTok) {
					best = max(best, 1.0)
					reasons["description"] = struct{}{}
					matched = true
				} else {
					for _, syn := range syns {
						if strings.Contains(doc.DescNorm, syn) {
							best = max(best, 0.9)
							reasons["description"] = struct{}{}
							matched = true
							break
						}
					}
				}
			}

			if matched {
				score += best
				matchedToks = append(matchedToks, qTok)
				tokenHits[qTok]++
			}
		}

		// Filter-only query (e.g. "unwatched duration:>30m").
		if len(parsed.FreeTokens) == 0 && len(parsed.ExactPhrases) == 0 && parsed.hasFilters() {
			score = 1.0
			reasons["title"] = struct{}{}
		}

		// Multi-word coverage bonus.
		if len(parsed.FreeTokens) > 0 {
			coverage := float64(len(matchedToks)) / float64(len(parsed.FreeTokens))
			if coverage == 1.0 {
				score *= 1.4
			} else if coverage >= 0.5 {
				score *= 1.1
			}
		}

		// Small unwatched & recency boosts.
		if doc.Watched != 1 {
			score += 0.05
		}
		if len(doc.PublishedAt) >= 4 {
			if yr, err := strconv.Atoi(doc.PublishedAt[:4]); err == nil {
				daysOld := max(0, (nowYear-yr)*365)
				score += math.Max(0, 0.05*(1.0-math.Min(float64(daysOld)/365.0, 1.0)))
			}
		}

		if score >= e.MinScore && len(reasons) > 0 {
			primary := pickPrimaryReason(reasons)
			scored = append(scored, docToResult(doc, math.Round(score*1000)/1000, primary, matchedToks))
		}
	}

	ignored := make([]string, 0)
	if len(parsed.FreeTokens) > 1 {
		for _, t := range parsed.FreeTokens {
			if tokenHits[t] == 0 {
				ignored = append(ignored, t)
			}
		}
	}

	// Auto-correct on 0 results when a vocabulary correction exists.
	if !isAutoRetry && len(scored) == 0 && correctedQuery != "" && correctedQuery != rawQuery {
		auto := e.searchInternal(correctedQuery, docs, synonymsMap, sortMode, true)
		if len(auto.Results) > 0 {
			auto.AutoCorrected = true
			auto.CorrectedQuery = correctedQuery
			auto.OriginalQuery = rawQuery
			auto.DidYouMean = ""
			auto.IgnoredTokens = ignored
			return auto
		}
	}

	switch sortMode {
	case "newest":
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].PublishedAt > scored[j].PublishedAt })
	case "oldest":
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].PublishedAt < scored[j].PublishedAt })
	case "longest":
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].DurationSeconds > scored[j].DurationSeconds })
	default:
		sort.SliceStable(scored, func(i, j int) bool {
			if scored[i].Score != scored[j].Score {
				return scored[i].Score > scored[j].Score
			}
			return scored[i].PublishedAt > scored[j].PublishedAt
		})
	}

	return Response{
		Results:        scored,
		Total:          len(scored),
		DidYouMean:     didYouMean,
		CorrectedQuery: correctedQuery,
		IgnoredTokens:  ignored,
	}
}

func hasPrefixIn(words []string, prefix string) bool {
	for _, w := range words {
		if strings.HasPrefix(w, prefix) {
			return true
		}
	}
	return false
}

func pickPrimaryReason(reasons map[string]struct{}) string {
	order := []string{"title", "exact phrase", "spelling corrected", "synonym", "phonetic", "channel", "playlist", "description"}
	for _, pref := range order {
		if _, ok := reasons[pref]; ok {
			return pref
		}
	}
	return "title"
}

func docToResult(d db.SearchDoc, score float64, reason string, matched []string) ResultItem {
	reasons := []string{}
	if reason != "" {
		reasons = []string{reason}
	}
	if matched == nil {
		matched = []string{}
	}
	return ResultItem{
		ID:               d.VideoID,
		ChannelID:        d.ChannelID,
		ChannelTitle:     d.RawChannel,
		ChannelThumbnail: d.ChannelThumbnail,
		Title:            d.RawTitle,
		Thumbnail:        d.Thumbnail,
		PublishedAt:      d.PublishedAt,
		DurationSeconds:  d.DurationSeconds,
		Embeddable:       d.Embeddable,
		LiveStatus:       d.LiveStatus,
		IsShort:          d.IsShort,
		Watched:          d.Watched,
		ProgressSeconds:  d.ProgressSeconds,
		InWatchLater:     d.InWatchLater,
		IsSaved:          d.IsSaved,
		Score:            score,
		MatchReason:      reason,
		MatchReasons:     reasons,
		MatchedTokens:    matched,
		HighlightTokens:  matched,
	}
}
