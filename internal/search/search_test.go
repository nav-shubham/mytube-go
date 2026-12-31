package search_test

import (
	"testing"

	"github.com/nav-shubham/mytube-go/internal/db"
	"github.com/nav-shubham/mytube-go/internal/search"
)

func TestNormalizeAndTransliterate(t *testing.T) {
	if got := search.TransliterateDevanagari("ज्ञान"); got != "gyan" {
		t.Fatalf("got %q, want gyan", got)
	}
	if got := search.NormalizeText("Ind AS 116 & E-Way Bill Tally Prime"); got != "indas 116 eway bill tallyprime" {
		t.Fatalf("got %q", got)
	}
	if search.PhoneticCode("gyaan") != search.PhoneticCode("gyan") {
		t.Fatalf("expected phonetic match for gyaan/gyan: %q vs %q", search.PhoneticCode("gyaan"), search.PhoneticCode("gyan"))
	}
	if search.PhoneticCode("sootra") != search.PhoneticCode("sutra") {
		t.Fatalf("expected phonetic match for sootra/sutra")
	}
}

func TestSearchTyposSynonymsPhoneticsAndOperators(t *testing.T) {
	docs := []db.SearchDoc{
		{
			VideoID:         "v1",
			TitleNorm:       search.NormalizeText("Depreciation and IndAS 116 Explained"),
			ChannelNorm:     search.NormalizeText("CA Shivam Mishra"),
			PlaylistsNorm:   search.NormalizeText("Audit Marathon"),
			DescNorm:        search.NormalizeText("Income tax return and GST basics"),
			RawTitle:        "Depreciation and IndAS 116 Explained",
			RawChannel:      "CA Shivam Mishra",
			PublishedAt:     "2026-11-01T00:00:00Z",
			DurationSeconds: 2400,
			Watched:         0,
		},
		{
			VideoID:         "v2",
			TitleNorm:       search.NormalizeText("Gyaan Sutra for Sleep Huberman"),
			ChannelNorm:     search.NormalizeText("Andrew Huberman"),
			PlaylistsNorm:   "",
			DescNorm:        "",
			RawTitle:        "Gyaan Sutra for Sleep Huberman",
			RawChannel:      "Andrew Huberman",
			PublishedAt:     "2026-10-01T00:00:00Z",
			DurationSeconds: 5400,
			Watched:         1,
		},
		{
			VideoID:         "v3",
			TitleNorm:       search.NormalizeText("Short Vlog About Chess Openings"),
			ChannelNorm:     search.NormalizeText("Chess Club"),
			PlaylistsNorm:   search.NormalizeText("Chess Course"),
			DescNorm:        "",
			RawTitle:        "Short Vlog About Chess Openings",
			RawChannel:      "Chess Club",
			PublishedAt:     "2026-12-01T00:00:00Z",
			DurationSeconds: 300,
			Watched:         0,
		},
	}

	syns := map[string][]string{
		"itr": {"income tax return"},
		"tax": {"kar"},
	}

	eng := search.NewEngine(0.25)
	eng.BuildVocabulary(docs)

	// Misspelled title word (Damerau-Levenshtein).
	res := eng.Search("depreceation", docs, syns, "relevance")
	if res.Total == 0 || res.Results[0].ID != "v1" {
		t.Fatalf("misspelled query failed: %+v", res)
	}

	// Phonetic Hinglish match.
	res = eng.Search("gyan sutra", docs, syns, "relevance")
	if res.Total == 0 || res.Results[0].ID != "v2" {
		t.Fatalf("phonetic query failed: %+v", res)
	}

	// Synonym match.
	res = eng.Search("itr", docs, syns, "relevance")
	if res.Total == 0 || res.Results[0].ID != "v1" {
		t.Fatalf("synonym query failed: %+v", res)
	}

	// Misspelled channel/title token.
	res = eng.Search("hubermna", docs, syns, "relevance")
	if res.Total == 0 || res.Results[0].ID != "v2" {
		t.Fatalf("transposition typo failed: %+v", res)
	}

	// Inline operator: duration:>1h unwatched.
	res = eng.Search("duration:>30m unwatched", docs, syns, "relevance")
	if res.Total != 1 || res.Results[0].ID != "v1" {
		t.Fatalf("operator filter failed: %+v", res)
	}

	// Exclusion operator.
	res = eng.Search("chess -vlog", docs, syns, "relevance")
	if res.Total != 0 {
		t.Fatalf("exclusion filter failed: %+v", res)
	}
}
