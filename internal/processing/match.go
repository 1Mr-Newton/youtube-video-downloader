package processing

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/scytheralpha/youtube-video-downloader/internal/processing/services"
	"github.com/scytheralpha/youtube-video-downloader/internal/stream"
)

// MatchParams contains parameters for processing a URL
type MatchParams struct {
	URL           string
	VideoQuality  string
	AudioFormat   string
	AudioBitrate  string
	DownloadMode  string // "auto", "audio", "mute"
	VideoCodec    string
	FilenameStyle string
}

// MatchResult is the response from processing
type MatchResult map[string]interface{}

// Match processes a URL and returns the appropriate response
func Match(params MatchParams) (MatchResult, error) {
	// Extract service and ID from URL
	host, id, err := extractURL(params.URL)
	if err != nil {
		return nil, fmt.Errorf("error.api.link.invalid")
	}

	var result *services.ServiceResult

	switch host {
	case "youtube":
		result, err = services.YouTube(services.YouTubeParams{
			ID:           id,
			Quality:      params.VideoQuality,
			Codec:        params.VideoCodec,
			IsAudioOnly:  params.DownloadMode == "audio",
			IsAudioMuted: params.DownloadMode == "mute",
			AudioFormat:  params.AudioFormat,
			AudioBitrate: params.AudioBitrate,
		})
	default:
		return nil, fmt.Errorf("error.api.service.unsupported")
	}

	if err != nil {
		return nil, err
	}

	if result.Error != "" {
		return nil, fmt.Errorf("error.api.%s", result.Error)
	}

	// Build response based on result type
	return buildResponse(result, params)
}

func buildResponse(r *services.ServiceResult, params MatchParams) (MatchResult, error) {
	filename := buildFilename(r.FilenameAttributes, params.FilenameStyle)

	// Determine stream type
	streamType := r.Type
	if streamType == "" {
		if r.IsAudioOnly {
			streamType = "audio"
		} else {
			streamType = "merge"
		}
	}

	// Create stream data
	streamData := stream.StreamData{
		Type:         streamType,
		URLs:         r.URLs,
		Service:      "youtube",
		Filename:     filename,
		AudioFormat:  params.AudioFormat,
		AudioBitrate: params.AudioBitrate,
		Metadata:     r.FileMetadata,
		IsHLS:        r.IsHLS,
	}

	// Create tunnel URL
	tunnelURL, err := stream.CreateStream(streamData)
	if err != nil {
		return nil, fmt.Errorf("error.api.fetch.critical")
	}

	return MatchResult{
		"status":   "tunnel",
		"url":      tunnelURL,
		"filename": filename,
	}, nil
}

func extractURL(rawURL string) (string, string, error) {
	// Direct video ID
	if len(rawURL) == 11 && regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`).MatchString(rawURL) {
		return "youtube", rawURL, nil
	}

	// YouTube patterns
	patterns := []string{
		`(?:youtube\.com/watch\?v=|youtu\.be/|youtube\.com/embed/|youtube\.com/v/|youtube\.com/shorts/|youtube\.com/live/)([a-zA-Z0-9_-]{11})`,
		`youtube\.com/.*[?&]v=([a-zA-Z0-9_-]{11})`,
	}

	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		matches := re.FindStringSubmatch(rawURL)
		if len(matches) > 1 {
			return "youtube", matches[1], nil
		}
	}

	return "", "", fmt.Errorf("unsupported URL")
}

func buildFilename(attrs services.FilenameAttributes, style string) string {
	var filename string

	switch style {
	case "basic":
		filename = fmt.Sprintf("%s_%s", attrs.Service, attrs.ID)
	case "pretty":
		if attrs.Title != "" && attrs.Author != "" {
			filename = fmt.Sprintf("%s - %s", attrs.Author, attrs.Title)
		} else if attrs.Title != "" {
			filename = attrs.Title
		} else {
			filename = fmt.Sprintf("%s_%s", attrs.Service, attrs.ID)
		}
	case "nerdy":
		parts := []string{attrs.Service, attrs.ID}
		if attrs.Resolution != "" {
			parts = append(parts, attrs.Resolution)
		}
		if attrs.YoutubeFormat != "" {
			parts = append(parts, attrs.YoutubeFormat)
		}
		filename = strings.Join(parts, "_")
	case "classic":
		fallthrough
	default:
		if attrs.Title != "" {
			filename = fmt.Sprintf("%s (%s)", attrs.Title, attrs.ID)
		} else {
			filename = fmt.Sprintf("%s_%s", attrs.Service, attrs.ID)
		}
	}

	// Sanitize
	reg := regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	filename = reg.ReplaceAllString(filename, "")
	filename = strings.TrimSpace(filename)
	filename = strings.Trim(filename, ".")

	if len(filename) > 200 {
		filename = filename[:200]
	}

	// Add extension
	if attrs.Extension != "" {
		filename = filename + "." + attrs.Extension
	}

	return filename
}
