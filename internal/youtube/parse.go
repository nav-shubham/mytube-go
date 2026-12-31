// Package youtube talks to YouTube Data API v3 over plain net/http.
// It uses channels.list, playlists.list, playlistItems.list, and videos.list
// (50 IDs per batch) and never calls search.list.
package youtube

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	isoDurationRe = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	channelIDRe   = regexp.MustCompile(`^UC[a-zA-Z0-9_-]{22}$`)
	channelURLRe  = regexp.MustCompile(`(?i)youtube\.com/channel/(UC[a-zA-Z0-9_-]{22})`)
	handleURLRe   = regexp.MustCompile(`(?i)youtube\.com/@([a-zA-Z0-9_.-]+)`)
	cUserURLRe    = regexp.MustCompile(`(?i)youtube\.com/(?:c|user)/([a-zA-Z0-9_.-]+)`)
	videoIDRe     = regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`)
	playlistIDRe  = regexp.MustCompile(`^(?:PL|OLAK5uy_)[a-zA-Z0-9_-]+$`)
	shortsPathRe  = regexp.MustCompile(`/shorts/([a-zA-Z0-9_-]{11})`)
	embedPathRe   = regexp.MustCompile(`/embed/([a-zA-Z0-9_-]{11})`)
)

// ParseISO8601Duration parses YouTube durations such as PT1H2M10S into seconds.
func ParseISO8601Duration(raw string) int64 {
	if !strings.HasPrefix(raw, "P") {
		return 0
	}
	m := isoDurationRe.FindStringSubmatch(raw)
	if m == nil {
		return 0
	}
	parse := func(s string) int64 {
		if s == "" {
			return 0
		}
		v, _ := strconv.ParseInt(s, 10, 64)
		return v
	}
	return parse(m[1])*86400 + parse(m[2])*3600 + parse(m[3])*60 + parse(m[4])
}

// ChannelQuery represents how to look up a channel via channels.list.
type ChannelQuery struct {
	Type  string // "id" | "handle" | "username"
	Value string
}

// ParseChannelInput extracts a channel lookup key from a URL, handle, or ID.
func ParseChannelInput(raw string) ChannelQuery {
	cleaned := strings.TrimSpace(raw)
	if channelIDRe.MatchString(cleaned) {
		return ChannelQuery{Type: "id", Value: cleaned}
	}
	if m := channelURLRe.FindStringSubmatch(cleaned); m != nil {
		return ChannelQuery{Type: "id", Value: m[1]}
	}
	if m := handleURLRe.FindStringSubmatch(cleaned); m != nil {
		return ChannelQuery{Type: "handle", Value: m[1]}
	}
	if m := cUserURLRe.FindStringSubmatch(cleaned); m != nil {
		return ChannelQuery{Type: "username", Value: m[1]}
	}
	if strings.HasPrefix(cleaned, "@") {
		return ChannelQuery{Type: "handle", Value: strings.TrimLeft(cleaned, "@")}
	}
	return ChannelQuery{Type: "handle", Value: cleaned}
}

// ParsedTarget describes what a pasted URL or ID points to.
type ParsedTarget struct {
	Type         string `json:"type"` // "ambiguous" | "playlist" | "video" | "channel" | "unknown"
	VideoID      string `json:"video_id,omitempty"`
	PlaylistID   string `json:"playlist_id,omitempty"`
	ChannelInput string `json:"channel_input,omitempty"`
}

// ParseURLTarget auto-detects whether user input is a channel, playlist, video, or ambiguous.
func ParseURLTarget(raw string) ParsedTarget {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return ParsedTarget{Type: "unknown"}
	}

	if videoIDRe.MatchString(cleaned) && !strings.HasPrefix(cleaned, "PL") && !strings.HasPrefix(cleaned, "UC") {
		return ParsedTarget{Type: "video", VideoID: cleaned}
	}
	if playlistIDRe.MatchString(cleaned) {
		return ParsedTarget{Type: "playlist", PlaylistID: cleaned}
	}

	target := cleaned
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") &&
		(strings.Contains(target, "youtube.com") || strings.Contains(target, "youtu.be")) {
		target = "https://" + target
	}

	u, err := url.Parse(target)
	if err == nil && u.Host != "" {
		host := strings.ToLower(u.Host)
		if strings.Contains(host, "youtube.com") || strings.Contains(host, "youtu.be") {
			qs := u.Query()
			vParam := qs.Get("v")
			listParam := qs.Get("list")

			if vParam != "" && listParam != "" && strings.HasPrefix(listParam, "PL") {
				return ParsedTarget{Type: "ambiguous", VideoID: vParam, PlaylistID: listParam}
			}
			if listParam != "" {
				return ParsedTarget{Type: "playlist", PlaylistID: listParam}
			}
			if vParam != "" {
				return ParsedTarget{Type: "video", VideoID: vParam}
			}
			if strings.Contains(host, "youtu.be") {
				vid := strings.Split(strings.Trim(u.Path, "/"), "/")[0]
				if videoIDRe.MatchString(vid) {
					if listParam != "" && strings.HasPrefix(listParam, "PL") {
						return ParsedTarget{Type: "ambiguous", VideoID: vid, PlaylistID: listParam}
					}
					return ParsedTarget{Type: "video", VideoID: vid}
				}
			}
			if m := shortsPathRe.FindStringSubmatch(u.Path); m != nil {
				return ParsedTarget{Type: "video", VideoID: m[1]}
			}
			if m := embedPathRe.FindStringSubmatch(u.Path); m != nil {
				return ParsedTarget{Type: "video", VideoID: m[1]}
			}
			if strings.Contains(u.Path, "/channel/") || strings.Contains(u.Path, "/@") ||
				strings.Contains(u.Path, "/c/") || strings.Contains(u.Path, "/user/") {
				return ParsedTarget{Type: "channel", ChannelInput: cleaned}
			}
		}
	}

	if strings.HasPrefix(cleaned, "@") || channelIDRe.MatchString(cleaned) {
		return ParsedTarget{Type: "channel", ChannelInput: cleaned}
	}
	return ParsedTarget{Type: "channel", ChannelInput: cleaned}
}
