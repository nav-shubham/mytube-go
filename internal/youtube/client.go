package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultBaseURL = "https://www.googleapis.com/youtube/v3"

// Sentinel errors returned by Client methods.
var (
	ErrQuotaExceeded    = errors.New("YouTube API daily quota exceeded; cached data is still available")
	ErrInvalidKey       = errors.New("YouTube API key is missing or invalid; check your .env file")
	ErrChannelNotFound  = errors.New("YouTube channel not found")
	ErrPlaylistNotFound = errors.New("YouTube playlist not found")
	ErrVideoNotFound    = errors.New("YouTube video not found (it may be private or deleted)")
)

// ChannelInfo holds resolved channel metadata.
type ChannelInfo struct {
	ID                string
	Title             string
	Handle            string
	Thumbnail         string
	UploadsPlaylistID string
}

// PlaylistInfo holds resolved playlist metadata.
type PlaylistInfo struct {
	ID           string
	Title        string
	ChannelID    string
	ChannelTitle string
	Thumbnail    string
}

// VideoInfo holds enriched video metadata returned by videos.list.
type VideoInfo struct {
	ID              string
	ChannelID       string
	ChannelTitle    string
	Title           string
	Description     string
	Thumbnail       string
	PublishedAt     string
	DurationSeconds int64
	Embeddable      int64
	LiveStatus      string
	IsShort         int64
	Position        int64
}

// PlaylistPage holds a single page of enriched playlist items.
type PlaylistPage struct {
	Items         []VideoInfo
	NextPageToken string
	TotalResults  int64
}

// Client performs quota-friendly YouTube Data API v3 requests via net/http.
type Client struct {
	APIKey     string
	BaseURL    string
	HTTPClient *http.Client
	OnQuotaUse func(units int64)
}

// NewClient constructs a Client for the given API key.
func NewClient(apiKey string, onQuotaUse func(units int64)) *Client {
	return &Client{
		APIKey:     strings.TrimSpace(apiKey),
		BaseURL:    defaultBaseURL,
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
		OnQuotaUse: onQuotaUse,
	}
}

// HasAPIKey reports whether a real key is configured.
func (c *Client) HasAPIKey() bool {
	return c.APIKey != "" && c.APIKey != "your_youtube_api_key_here"
}

func (c *Client) get(ctx context.Context, endpoint string, params url.Values, out any) error {
	if !c.HasAPIKey() {
		return ErrInvalidKey
	}

	reqParams := url.Values{}
	for k, v := range params {
		reqParams[k] = append([]string(nil), v...)
	}
	reqParams.Set("key", c.APIKey)

	base := c.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	fullURL := fmt.Sprintf("%s/%s?%s", strings.TrimRight(base, "/"), endpoint, reqParams.Encode())

	const maxRetries = 3
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(1<<(attempt-1)) * time.Second
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "MyTube-Go/1.0")

		client := c.HTTPClient
		if client == nil {
			client = http.DefaultClient
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}

		if resp.StatusCode == http.StatusOK {
			if c.OnQuotaUse != nil {
				c.OnQuotaUse(1)
			}
			return json.Unmarshal(body, out)
		}

		if resp.StatusCode >= 500 && resp.StatusCode < 600 && attempt < maxRetries {
			lastErr = fmt.Errorf("YouTube API HTTP %d", resp.StatusCode)
			continue
		}

		return classifyAPIError(resp.StatusCode, body)
	}
	return fmt.Errorf("YouTube API request failed after retries: %w", lastErr)
}

func classifyAPIError(status int, body []byte) error {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	reason := ""
	if len(parsed.Error.Errors) > 0 {
		reason = parsed.Error.Errors[0].Reason
	}
	msg := parsed.Error.Message
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}

	if status == http.StatusForbidden && (reason == "quotaExceeded" || reason == "rateLimitExceeded" || reason == "dailyLimitExceeded") {
		return fmt.Errorf("%w: %s", ErrQuotaExceeded, msg)
	}
	if status == http.StatusBadRequest && strings.Contains(reason, "keyInvalid") {
		return fmt.Errorf("%w: %s", ErrInvalidKey, msg)
	}
	return fmt.Errorf("YouTube API error (%d): %s", status, msg)
}

type thumbnailsJSON struct {
	Maxres   struct{ URL string } `json:"maxres"`
	Standard struct{ URL string } `json:"standard"`
	High     struct{ URL string } `json:"high"`
	Medium   struct{ URL string } `json:"medium"`
	Default  struct{ URL string } `json:"default"`
}

func (t thumbnailsJSON) best() string {
	for _, s := range []string{t.Maxres.URL, t.Standard.URL, t.High.URL, t.Medium.URL, t.Default.URL} {
		if s != "" {
			return s
		}
	}
	return ""
}

func (t thumbnailsJSON) bestAvatar() string {
	for _, s := range []string{t.High.URL, t.Medium.URL, t.Default.URL} {
		if s != "" {
			return s
		}
	}
	return ""
}

// ResolveChannel resolves a channel by ID, @handle, or legacy username using channels.list.
func (c *Client) ResolveChannel(ctx context.Context, rawInput string) (ChannelInfo, error) {
	q := ParseChannelInput(rawInput)
	type channelsResp struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title      string         `json:"title"`
				CustomURL  string         `json:"customUrl"`
				Thumbnails thumbnailsJSON `json:"thumbnails"`
			} `json:"snippet"`
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
		} `json:"items"`
	}

	lookup := func(param, value string) (channelsResp, error) {
		var r channelsResp
		params := url.Values{"part": {"snippet,contentDetails"}, param: {value}}
		err := c.get(ctx, "channels", params, &r)
		return r, err
	}

	var resp channelsResp
	var err error
	switch q.Type {
	case "id":
		resp, err = lookup("id", q.Value)
	case "username":
		resp, err = lookup("forUsername", q.Value)
		if err == nil && len(resp.Items) == 0 {
			resp, err = lookup("forHandle", q.Value)
		}
	default:
		resp, err = lookup("forHandle", strings.TrimLeft(q.Value, "@"))
		if err == nil && len(resp.Items) == 0 {
			resp, err = lookup("forUsername", strings.TrimLeft(q.Value, "@"))
		}
	}
	if err != nil {
		return ChannelInfo{}, err
	}
	if len(resp.Items) == 0 {
		return ChannelInfo{}, fmt.Errorf("%w for %q", ErrChannelNotFound, rawInput)
	}

	item := resp.Items[0]
	uploads := item.ContentDetails.RelatedPlaylists.Uploads
	if uploads == "" && strings.HasPrefix(item.ID, "UC") {
		uploads = "UU" + item.ID[2:]
	}
	if uploads == "" {
		return ChannelInfo{}, errors.New("could not determine uploads playlist ID for channel")
	}

	handle := item.Snippet.CustomURL
	if handle != "" && !strings.HasPrefix(handle, "@") {
		handle = "@" + handle
	} else if handle == "" && q.Type == "handle" {
		handle = "@" + strings.TrimLeft(q.Value, "@")
	}

	title := item.Snippet.Title
	if title == "" {
		title = "Untitled Channel"
	}

	return ChannelInfo{
		ID:                item.ID,
		Title:             title,
		Handle:            handle,
		Thumbnail:         item.Snippet.Thumbnails.bestAvatar(),
		UploadsPlaylistID: uploads,
	}, nil
}

// FetchPlaylistDetails fetches playlist metadata using playlists.list (1 unit).
func (c *Client) FetchPlaylistDetails(ctx context.Context, playlistID string) (PlaylistInfo, error) {
	var resp struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title        string         `json:"title"`
				ChannelID    string         `json:"channelId"`
				ChannelTitle string         `json:"channelTitle"`
				Thumbnails   thumbnailsJSON `json:"thumbnails"`
			} `json:"snippet"`
		} `json:"items"`
	}
	params := url.Values{"part": {"snippet,contentDetails"}, "id": {playlistID}}
	if err := c.get(ctx, "playlists", params, &resp); err != nil {
		return PlaylistInfo{}, err
	}
	if len(resp.Items) == 0 {
		return PlaylistInfo{}, fmt.Errorf("%w: %s", ErrPlaylistNotFound, playlistID)
	}
	item := resp.Items[0]
	title := item.Snippet.Title
	if title == "" {
		title = "Untitled Playlist"
	}
	return PlaylistInfo{
		ID:           item.ID,
		Title:        title,
		ChannelID:    item.Snippet.ChannelID,
		ChannelTitle: item.Snippet.ChannelTitle,
		Thumbnail:    item.Snippet.Thumbnails.bestAvatar(),
	}, nil
}

// FetchSingleVideo fetches and enriches one video via videos.list (1 unit).
func (c *Client) FetchSingleVideo(ctx context.Context, videoID string, shortsMaxSeconds int64) (VideoInfo, error) {
	items, err := c.EnrichVideos(ctx, []string{videoID}, shortsMaxSeconds)
	if err != nil {
		return VideoInfo{}, err
	}
	if len(items) == 0 {
		return VideoInfo{}, fmt.Errorf("%w: %s", ErrVideoNotFound, videoID)
	}
	return items[0], nil
}

// FetchPlaylistPage fetches one page (up to 50 items) of a playlist or uploads playlist
// and enriches the returned IDs with videos.list.
func (c *Client) FetchPlaylistPage(ctx context.Context, playlistID, pageToken string, shortsMaxSeconds int64) (PlaylistPage, error) {
	var resp struct {
		NextPageToken string `json:"nextPageToken"`
		PageInfo      struct {
			TotalResults int64 `json:"totalResults"`
		} `json:"pageInfo"`
		Items []struct {
			Snippet struct {
				Title      string `json:"title"`
				Position   int64  `json:"position"`
				ResourceID struct {
					VideoID string `json:"videoId"`
				} `json:"resourceId"`
			} `json:"snippet"`
			ContentDetails struct {
				VideoID string `json:"videoId"`
			} `json:"contentDetails"`
		} `json:"items"`
	}

	params := url.Values{
		"part":       {"snippet,contentDetails"},
		"playlistId": {playlistID},
		"maxResults": {"50"},
	}
	if pageToken != "" {
		params.Set("pageToken", pageToken)
	}
	if err := c.get(ctx, "playlistItems", params, &resp); err != nil {
		return PlaylistPage{}, err
	}

	ids := make([]string, 0, len(resp.Items))
	posMap := make(map[string]int64, len(resp.Items))
	for _, it := range resp.Items {
		vid := it.ContentDetails.VideoID
		if vid == "" {
			vid = it.Snippet.ResourceID.VideoID
		}
		if vid == "" || it.Snippet.Title == "Private video" || it.Snippet.Title == "Deleted video" {
			continue
		}
		if _, dup := posMap[vid]; !dup {
			ids = append(ids, vid)
			posMap[vid] = it.Snippet.Position
		}
	}

	if len(ids) == 0 {
		return PlaylistPage{
			Items:         []VideoInfo{},
			NextPageToken: resp.NextPageToken,
			TotalResults:  resp.PageInfo.TotalResults,
		}, nil
	}

	enriched, err := c.EnrichVideos(ctx, ids, shortsMaxSeconds)
	if err != nil {
		return PlaylistPage{}, err
	}
	for i := range enriched {
		enriched[i].Position = posMap[enriched[i].ID]
	}

	return PlaylistPage{
		Items:         enriched,
		NextPageToken: resp.NextPageToken,
		TotalResults:  resp.PageInfo.TotalResults,
	}, nil
}

// FetchPlaylistVideos walks playlistItems.list pages, stopping early when an existing video
// ID is encountered (unless fullSync is true) or maxVideos (>0) is reached.
func (c *Client) FetchPlaylistVideos(ctx context.Context, playlistID string, existing map[string]struct{}, maxVideos int, fullSync bool, shortsMaxSeconds int64) ([]VideoInfo, error) {
	var ids []string
	posMap := make(map[string]int64)
	seen := make(map[string]struct{})
	pageToken := ""

	for {
		var resp struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				Snippet struct {
					Title      string `json:"title"`
					Position   int64  `json:"position"`
					ResourceID struct {
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
				ContentDetails struct {
					VideoID string `json:"videoId"`
				} `json:"contentDetails"`
			} `json:"items"`
		}

		params := url.Values{
			"part":       {"snippet,contentDetails"},
			"playlistId": {playlistID},
			"maxResults": {"50"},
		}
		if pageToken != "" {
			params.Set("pageToken", pageToken)
		}
		if err := c.get(ctx, "playlistItems", params, &resp); err != nil {
			return nil, err
		}
		if len(resp.Items) == 0 {
			break
		}

		reachedExisting := false
		for _, it := range resp.Items {
			vid := it.ContentDetails.VideoID
			if vid == "" {
				vid = it.Snippet.ResourceID.VideoID
			}
			if vid == "" || it.Snippet.Title == "Private video" || it.Snippet.Title == "Deleted video" {
				continue
			}
			if !fullSync && existing != nil {
				if _, ok := existing[vid]; ok {
					reachedExisting = true
					break
				}
			}
			if _, dup := seen[vid]; dup {
				continue
			}
			seen[vid] = struct{}{}
			ids = append(ids, vid)
			posMap[vid] = it.Snippet.Position
			if maxVideos > 0 && len(ids) >= maxVideos {
				break
			}
		}

		if reachedExisting || (maxVideos > 0 && len(ids) >= maxVideos) || resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	if len(ids) == 0 {
		return []VideoInfo{}, nil
	}
	enriched, err := c.EnrichVideos(ctx, ids, shortsMaxSeconds)
	if err != nil {
		return nil, err
	}
	for i := range enriched {
		enriched[i].Position = posMap[enriched[i].ID]
	}
	return enriched, nil
}

// EnrichVideos calls videos.list in batches of 50 IDs to fetch durations, status, and metadata.
func (c *Client) EnrichVideos(ctx context.Context, videoIDs []string, shortsMaxSeconds int64) ([]VideoInfo, error) {
	if shortsMaxSeconds <= 0 {
		shortsMaxSeconds = 60
	}
	out := make([]VideoInfo, 0, len(videoIDs))
	const batchSize = 50

	for i := 0; i < len(videoIDs); i += batchSize {
		end := i + batchSize
		if end > len(videoIDs) {
			end = len(videoIDs)
		}
		batch := videoIDs[i:end]

		var resp struct {
			Items []struct {
				ID      string `json:"id"`
				Snippet struct {
					ChannelID            string         `json:"channelId"`
					ChannelTitle         string         `json:"channelTitle"`
					Title                string         `json:"title"`
					Description          string         `json:"description"`
					PublishedAt          string         `json:"publishedAt"`
					LiveBroadcastContent string         `json:"liveBroadcastContent"`
					Thumbnails           thumbnailsJSON `json:"thumbnails"`
				} `json:"snippet"`
				ContentDetails struct {
					Duration string `json:"duration"`
				} `json:"contentDetails"`
				Status struct {
					Embeddable *bool `json:"embeddable"`
				} `json:"status"`
				LiveStreamingDetails *struct {
					ActualStartTime    string `json:"actualStartTime"`
					ActualEndTime      string `json:"actualEndTime"`
					ScheduledStartTime string `json:"scheduledStartTime"`
				} `json:"liveStreamingDetails"`
			} `json:"items"`
		}

		params := url.Values{
			"part": {"snippet,contentDetails,status,liveStreamingDetails"},
			"id":   {strings.Join(batch, ",")},
		}
		if err := c.get(ctx, "videos", params, &resp); err != nil {
			return nil, err
		}

		for _, it := range resp.Items {
			dur := ParseISO8601Duration(it.ContentDetails.Duration)
			liveStatus := "none"
			switch it.Snippet.LiveBroadcastContent {
			case "live", "upcoming":
				liveStatus = it.Snippet.LiveBroadcastContent
			default:
				if ld := it.LiveStreamingDetails; ld != nil {
					if ld.ActualEndTime == "" && ld.ActualStartTime != "" {
						liveStatus = "live"
					} else if ld.ScheduledStartTime != "" && ld.ActualStartTime == "" {
						liveStatus = "upcoming"
					}
				}
			}

			embeddable := int64(1)
			if it.Status.Embeddable != nil && !*it.Status.Embeddable {
				embeddable = 0
			}
			isShort := int64(0)
			if dur > 0 && dur <= shortsMaxSeconds && liveStatus == "none" {
				isShort = 1
			}
			title := it.Snippet.Title
			if title == "" {
				title = "Untitled Video"
			}

			out = append(out, VideoInfo{
				ID:              it.ID,
				ChannelID:       it.Snippet.ChannelID,
				ChannelTitle:    it.Snippet.ChannelTitle,
				Title:           title,
				Description:     it.Snippet.Description,
				Thumbnail:       it.Snippet.Thumbnails.best(),
				PublishedAt:     it.Snippet.PublishedAt,
				DurationSeconds: dur,
				Embeddable:      embeddable,
				LiveStatus:      liveStatus,
				IsShort:         isShort,
			})
		}
	}
	return out, nil
}
