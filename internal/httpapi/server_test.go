package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nav-shubham/mytube-go/internal/config"
	"github.com/nav-shubham/mytube-go/internal/db"
	"github.com/nav-shubham/mytube-go/internal/httpapi"
)

func TestAPIAndSPAFallback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.InitNew(ctx, dir, filepath.Join(dir, "mytube.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	_, err = d.SQL.ExecContext(ctx, `
		INSERT INTO channels (id, title, uploads_playlist_id, added_at) VALUES ('UC1', 'Ch1', 'UU1', '2026-01-01T00:00:00Z');
		INSERT INTO videos (id, channel_id, channel_title, title, published_at, duration_seconds, is_short) VALUES ('vid1', 'UC1', 'Ch1', 'Demo', '2026-01-02T00:00:00Z', 300, 0);
	`)
	if err != nil {
		t.Fatal(err)
	}

	staticFS := fstest.MapFS{
		"index.html":          {Data: []byte("<html>SPA_INDEX</html>")},
		"_app/immutable/a.js": {Data: []byte("console.log('ok')")},
	}

	h := httpapi.New(httpapi.Deps{
		Config: config.Config{Port: 5000, ShortsMaxSeconds: 60},
		DB:     d,
		Static: staticFS,
	})

	// Referrer-Policy header + SPA fallback on /watch/vid1 and /channels.
	for _, path := range []string{"/", "/watch/vid1", "/channels"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
			t.Fatalf("%s Referrer-Policy=%q", path, got)
		}
		if !strings.Contains(rec.Body.String(), "SPA_INDEX") {
			t.Fatalf("%s did not serve SPA index", path)
		}
	}

	// _app asset served directly.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_app/immutable/a.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("_app asset failed: %d %q", rec.Code, rec.Body.String())
	}

	// Unknown /api route returns JSON 404.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/unknown", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("/api/unknown failed: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// Watch state update + Watch Later add/remove.
	body := bytes.NewBufferString(`{"watched":true,"progress_seconds":150}`)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/watch/vid1", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/watch/vid1 status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/watch-later/vid1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/watch-later/vid1 status=%d", rec.Code)
	}
	var wlResp struct {
		InWatchLater    int `json:"in_watch_later"`
		WatchLaterCount int `json:"watch_later_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wlResp); err != nil {
		t.Fatal(err)
	}
	if wlResp.InWatchLater != 1 || wlResp.WatchLaterCount != 1 {
		t.Fatalf("unexpected watch later response: %+v", wlResp)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/watch-later/vid1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/watch-later/vid1 status=%d", rec.Code)
	}
}
