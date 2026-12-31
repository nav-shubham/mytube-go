package syncmgr_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nav-shubham/mytube-go/internal/db"
	syncmgr "github.com/nav-shubham/mytube-go/internal/sync"
	"github.com/nav-shubham/mytube-go/internal/youtube"
)

func TestSyncStopsOnExistingAndQuotaExceeded(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.InitNew(ctx, dir, filepath.Join(dir, "mytube.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.AddChannel(ctx, youtube.ChannelInfo{
		ID: "UC1", Title: "Alpha", UploadsPlaylistID: "UU1",
	}, "Tech", 200); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertVideos(ctx, []youtube.VideoInfo{{
		ID: "old1", ChannelID: "UC1", ChannelTitle: "Alpha", Title: "Old Video",
		PublishedAt: "2026-01-01T00:00:00Z", DurationSeconds: 300, Embeddable: 1, LiveStatus: "none",
	}}); err != nil {
		t.Fatal(err)
	}

	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == 1 {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"message":"quotaExceeded","errors":[{"reason":"quotaExceeded"}]}}`)
			return
		}
		switch r.URL.Path {
		case "/playlistItems":
			if r.URL.Query().Get("pageToken") != "" {
				t.Errorf("should not paginate past existing video")
			}
			fmt.Fprint(w, `{
				"nextPageToken": "PAGE2",
				"items": [
					{"snippet":{"title":"New Video","position":0,"resourceId":{"videoId":"new1"}}},
					{"snippet":{"title":"Old Video","position":1,"resourceId":{"videoId":"old1"}}}
				]
			}`)
		case "/videos":
			ids := strings.Split(r.URL.Query().Get("id"), ",")
			if len(ids) != 1 || ids[0] != "new1" {
				t.Errorf("expected only new1 fetched, got %v", ids)
			}
			fmt.Fprint(w, `{"items":[{"id":"new1","snippet":{"channelId":"UC1","channelTitle":"Alpha","title":"New Video","publishedAt":"2026-02-01T00:00:00Z"},"contentDetails":{"duration":"PT10M"},"status":{"embeddable":true}}]}`)
		}
	}))
	defer srv.Close()

	yt := youtube.NewClient("test-key", func(u int64) { _ = d.RecordQuotaUsage(ctx, u) })
	yt.BaseURL = srv.URL
	sm := syncmgr.NewSyncManager(d, yt, 60, 60, nil)
	sm.SyncAll(ctx, false)

	st := sm.Status()
	if st.QuotaExceeded || st.LastError != "" {
		t.Fatalf("unexpected sync error: %+v", st)
	}
	ids, err := d.ChannelExistingVideoIDs(ctx, "UC1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ids["new1"]; !ok {
		t.Fatal("expected new1 to be inserted")
	}

	// Simulate quota exceeded on next sync.
	mode.Store(1)
	sm.SyncAll(ctx, false)
	st = sm.Status()
	if !st.QuotaExceeded {
		t.Fatalf("expected QuotaExceeded=true, got %+v", st)
	}
}
