package youtube_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nav-shubham/mytube-go/internal/youtube"
)

func TestParseDurationAndTargets(t *testing.T) {
	if got := youtube.ParseISO8601Duration("PT1H2M10S"); got != 3730 {
		t.Fatalf("got %d, want 3730", got)
	}
	if got := youtube.ParseISO8601Duration("PT45S"); got != 45 {
		t.Fatalf("got %d, want 45", got)
	}

	cases := []struct {
		in   string
		want string
	}{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL1234567890", "ambiguous"},
		{"https://www.youtube.com/playlist?list=PL1234567890", "playlist"},
		{"https://youtu.be/dQw4w9WgXcQ", "video"},
		{"https://www.youtube.com/shorts/dQw4w9WgXcQ", "video"},
		{"dQw4w9WgXcQ", "video"},
		{"PLabcdef123456", "playlist"},
		{"@SomeHandle", "channel"},
		{"UC2D2CMWXMOVWx7giW1n3LIg", "channel"},
	}
	for _, tc := range cases {
		got := youtube.ParseURLTarget(tc.in)
		if got.Type != tc.want {
			t.Errorf("ParseURLTarget(%q).Type = %q, want %q", tc.in, got.Type, tc.want)
		}
	}
}

func TestEnrichBatchingAndQuotaExceeded(t *testing.T) {
	var videoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/videos":
			videoCalls.Add(1)
			ids := strings.Split(r.URL.Query().Get("id"), ",")
			if len(ids) > 50 {
				t.Errorf("videos.list called with %d IDs (>50)", len(ids))
			}
			fmt.Fprint(w, `{"items":[{"id":"`+ids[0]+`","snippet":{"channelId":"UC1","channelTitle":"C","title":"T","publishedAt":"2026-01-01T00:00:00Z"},"contentDetails":{"duration":"PT5M"},"status":{"embeddable":true}}]}`)
		case "/playlistItems":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"message":"quota","errors":[{"reason":"quotaExceeded"}]}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var quota int64
	c := youtube.NewClient("test-key", func(u int64) { quota += u })
	c.BaseURL = srv.URL

	ids := make([]string, 75)
	for i := range ids {
		ids[i] = fmt.Sprintf("vid%07d", i)
	}
	if _, err := c.EnrichVideos(context.Background(), ids, 60); err != nil {
		t.Fatal(err)
	}
	if videoCalls.Load() != 2 || quota != 2 {
		t.Fatalf("expected 2 batched calls and 2 quota units, got calls=%d quota=%d", videoCalls.Load(), quota)
	}

	_, err := c.FetchPlaylistPage(context.Background(), "UU1", "", 60)
	if !errors.Is(err, youtube.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
}
