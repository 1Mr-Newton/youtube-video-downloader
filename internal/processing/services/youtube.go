package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	innertubeAPI = "https://www.youtube.com/youtubei/v1/player"
	innertubeKey = "AIzaSyA8eiZmM1FaDVjRy-df2KTyQ_vz_yYM39w"

	// Android client - no cipher needed
	clientName    = "ANDROID"
	clientVersion = "19.21.37"
)

// YouTubeParams contains parameters for YouTube extraction
type YouTubeParams struct {
	ID           string
	Quality      string
	Codec        string
	IsAudioOnly  bool
	IsAudioMuted bool
	AudioFormat  string
	AudioBitrate string
}

// FilenameAttributes contains data for building filenames
type FilenameAttributes struct {
	Service        string
	ID             string
	Title          string
	Author         string
	Resolution     string
	QualityLabel   string
	YoutubeFormat  string
	YoutubeDubName string
	Extension      string
}

// ServiceResult is the result from a service extraction
type ServiceResult struct {
	Type               string
	URLs               interface{} // string or []string
	Filename           string
	FileMetadata       map[string]string
	FilenameAttributes FilenameAttributes
	AudioFormat        string
	AudioBitrate       string
	AudioCopy          bool
	IsAudioOnly        bool
	IsHLS              bool
	Error              string
}

type innertubeRequest struct {
	Context struct {
		Client struct {
			ClientName    string `json:"clientName"`
			ClientVersion string `json:"clientVersion"`
		} `json:"client"`
	} `json:"context"`
	VideoID string `json:"videoId"`
}

type innertubeResponse struct {
	VideoDetails struct {
		VideoID          string `json:"videoId"`
		Title            string `json:"title"`
		LengthSeconds    string `json:"lengthSeconds"`
		Author           string `json:"author"`
		ShortDescription string `json:"shortDescription"`
	} `json:"videoDetails"`
	StreamingData struct {
		Formats         []streamFormat `json:"formats"`
		AdaptiveFormats []streamFormat `json:"adaptiveFormats"`
	} `json:"streamingData"`
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
}

type streamFormat struct {
	ITag          int    `json:"itag"`
	URL           string `json:"url"`
	MimeType      string `json:"mimeType"`
	Bitrate       int    `json:"bitrate"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	FPS           int    `json:"fps"`
	QualityLabel  string `json:"qualityLabel"`
	Quality       string `json:"quality"`
	ContentLength string `json:"contentLength"`
	AudioQuality  string `json:"audioQuality"`
	AudioChannels int    `json:"audioChannels"`
}

var codecMap = map[string]struct {
	videoCodec string
	audioCodec string
	container  string
}{
	"h264": {"avc1", "mp4a", "mp4"},
	"av1":  {"av01", "opus", "webm"},
	"vp9":  {"vp9", "opus", "webm"},
}

var qualityOrder = []int{144, 240, 360, 480, 720, 1080, 1440, 2160, 4320}

// YouTube extracts video/audio from YouTube
func YouTube(params YouTubeParams) (*ServiceResult, error) {
	// Build innertube request
	reqBody := innertubeRequest{}
	reqBody.Context.Client.ClientName = clientName
	reqBody.Context.Client.ClientVersion = clientVersion
	reqBody.VideoID = params.ID

	jsonBody, _ := json.Marshal(reqBody)

	// Make request
	url := fmt.Sprintf("%s?key=%s", innertubeAPI, innertubeKey)
	req, _ := http.NewRequest("POST", url, bytes.NewBuffer(jsonBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "com.google.android.youtube/19.21.37 (Linux; U; Android 11) gzip")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return &ServiceResult{Error: "fetch.fail"}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var data innertubeResponse
	if err := json.Unmarshal(body, &data); err != nil {
		return &ServiceResult{Error: "fetch.fail"}, nil
	}

	// Check playability
	switch data.PlayabilityStatus.Status {
	case "LOGIN_REQUIRED":
		if strings.Contains(data.PlayabilityStatus.Reason, "age") {
			return &ServiceResult{Error: "content.video.age"}, nil
		}
		return &ServiceResult{Error: "youtube.login"}, nil
	case "UNPLAYABLE":
		return &ServiceResult{Error: "content.video.unavailable"}, nil
	case "ERROR":
		return &ServiceResult{Error: "content.video.unavailable"}, nil
	}

	if data.PlayabilityStatus.Status != "OK" {
		return &ServiceResult{Error: "content.video.unavailable"}, nil
	}

	// Get codec info
	codec := params.Codec
	if codec == "" {
		codec = "h264"
	}
	codecInfo, ok := codecMap[codec]
	if !ok {
		codecInfo = codecMap["h264"]
		codec = "h264"
	}

	// Find best formats
	targetQuality := parseQuality(params.Quality)
	video := findBestVideo(data.StreamingData.AdaptiveFormats, targetQuality, codecInfo.videoCodec)
	audio := findBestAudio(data.StreamingData.AdaptiveFormats, codecInfo.audioCodec)

	// Fallback to h264 if preferred codec not available
	if video == nil && codec != "h264" {
		codecInfo = codecMap["h264"]
		video = findBestVideo(data.StreamingData.AdaptiveFormats, targetQuality, codecInfo.videoCodec)
		audio = findBestAudio(data.StreamingData.AdaptiveFormats, codecInfo.audioCodec)
	}

	// File metadata
	metadata := map[string]string{
		"title":  data.VideoDetails.Title,
		"artist": strings.TrimSuffix(data.VideoDetails.Author, " - Topic"),
	}

	// Filename attributes
	attrs := FilenameAttributes{
		Service: "youtube",
		ID:      params.ID,
		Title:   data.VideoDetails.Title,
		Author:  strings.TrimSuffix(data.VideoDetails.Author, " - Topic"),
	}

	// Audio only mode
	if params.IsAudioOnly {
		if audio == nil {
			return &ServiceResult{Error: "youtube.no_matching_format"}, nil
		}

		attrs.Extension = getAudioExtension(codecInfo.container)

		return &ServiceResult{
			Type:               "audio",
			URLs:               audio.URL,
			IsAudioOnly:        true,
			AudioFormat:        params.AudioFormat,
			AudioBitrate:       params.AudioBitrate,
			FileMetadata:       metadata,
			FilenameAttributes: attrs,
		}, nil
	}

	// Video mode
	if video == nil {
		return &ServiceResult{Error: "youtube.no_matching_format"}, nil
	}

	// Muted video (no audio)
	if params.IsAudioMuted || audio == nil {
		attrs.Resolution = fmt.Sprintf("%dx%d", video.Width, video.Height)
		attrs.QualityLabel = video.QualityLabel
		attrs.Extension = codecInfo.container

		return &ServiceResult{
			Type:               "proxy",
			URLs:               video.URL,
			FileMetadata:       metadata,
			FilenameAttributes: attrs,
		}, nil
	}

	// Merge video + audio
	attrs.Resolution = fmt.Sprintf("%dx%d", video.Width, video.Height)
	attrs.QualityLabel = video.QualityLabel
	attrs.YoutubeFormat = codec
	attrs.Extension = codecInfo.container

	return &ServiceResult{
		Type:               "merge",
		URLs:               []string{video.URL, audio.URL},
		FileMetadata:       metadata,
		FilenameAttributes: attrs,
	}, nil
}

func parseQuality(q string) int {
	q = strings.TrimSuffix(q, "p")
	if q == "max" || q == "best" {
		return 9999
	}
	quality, _ := strconv.Atoi(q)
	if quality == 0 {
		quality = 1080
	}
	return quality
}

func findBestVideo(formats []streamFormat, targetQuality int, codecPrefix string) *streamFormat {
	var best *streamFormat
	var bestDiff int = 99999

	for i := range formats {
		f := &formats[i]
		if f.URL == "" || f.Width == 0 {
			continue
		}
		if !strings.Contains(f.MimeType, codecPrefix) {
			continue
		}

		height := normalizeQuality(f.Height)
		diff := abs(height - targetQuality)

		if best == nil || diff < bestDiff || (diff == bestDiff && f.Bitrate > best.Bitrate) {
			best = f
			bestDiff = diff
		}
	}

	return best
}

func findBestAudio(formats []streamFormat, codecPrefix string) *streamFormat {
	var best *streamFormat

	for i := range formats {
		f := &formats[i]
		if f.URL == "" || f.AudioQuality == "" {
			continue
		}
		// Skip formats with video
		if f.Width > 0 {
			continue
		}

		if best == nil || f.Bitrate > best.Bitrate {
			best = f
		}
	}

	return best
}

func normalizeQuality(height int) int {
	for _, q := range qualityOrder {
		if q >= height {
			return q
		}
	}
	return height
}

func getAudioExtension(container string) string {
	switch container {
	case "webm":
		return "opus"
	case "mp4":
		return "m4a"
	default:
		return container
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
