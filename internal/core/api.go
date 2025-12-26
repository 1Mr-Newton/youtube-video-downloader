package core

import (
	"github.com/gofiber/fiber/v2"

	"github.com/scytheralpha/youtube-video-downloader/internal/processing"
	"github.com/scytheralpha/youtube-video-downloader/internal/stream"
)

const version = "1.0.0"

// GetServerInfo returns server information (GET /)
func GetServerInfo(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"cobalt": fiber.Map{
			"version":  version,
			"services": []string{"youtube"},
		},
	})
}

// ProcessRequest is the request body for POST /
type ProcessRequest struct {
	URL               string `json:"url"`
	VideoQuality      string `json:"videoQuality,omitempty"`
	AudioFormat       string `json:"audioFormat,omitempty"`
	AudioBitrate      string `json:"audioBitrate,omitempty"`
	FilenameStyle     string `json:"filenameStyle,omitempty"`
	DownloadMode      string `json:"downloadMode,omitempty"`
	YoutubeVideoCodec string `json:"youtubeVideoCodec,omitempty"`
	YoutubeDubLang    string `json:"youtubeDubLang,omitempty"`
	DisableMetadata   bool   `json:"disableMetadata,omitempty"`
	TiktokFullAudio   bool   `json:"tiktokFullAudio,omitempty"`
	TiktokH265        bool   `json:"tiktokH265,omitempty"`
	TwitterGif        bool   `json:"twitterGif,omitempty"`
	AlwaysProxy       bool   `json:"alwaysProxy,omitempty"`
}

// ProcessURL handles the main download endpoint (POST /)
func ProcessURL(c *fiber.Ctx) error {
	var req ProcessRequest
	if err := c.BodyParser(&req); err != nil {
		return errorResponse(c, "error.api.body.invalid")
	}

	if req.URL == "" {
		return errorResponse(c, "error.api.link.missing")
	}

	// Set defaults
	if req.VideoQuality == "" {
		req.VideoQuality = "1080"
	}
	if req.AudioFormat == "" {
		req.AudioFormat = "mp3"
	}
	if req.AudioBitrate == "" {
		req.AudioBitrate = "128"
	}
	if req.YoutubeVideoCodec == "" {
		req.YoutubeVideoCodec = "h264"
	}
	if req.FilenameStyle == "" {
		req.FilenameStyle = "classic"
	}

	// Process the URL
	result, err := processing.Match(processing.MatchParams{
		URL:           req.URL,
		VideoQuality:  req.VideoQuality,
		AudioFormat:   req.AudioFormat,
		AudioBitrate:  req.AudioBitrate,
		DownloadMode:  req.DownloadMode,
		VideoCodec:    req.YoutubeVideoCodec,
		FilenameStyle: req.FilenameStyle,
	})

	if err != nil {
		return errorResponse(c, err.Error())
	}

	return c.JSON(result)
}

// Tunnel handles stream requests (GET /tunnel)
func Tunnel(c *fiber.Ctx) error {
	id := c.Query("id")
	exp := c.Query("exp")
	sig := c.Query("sig")
	sec := c.Query("sec")
	iv := c.Query("iv")

	if id == "" || exp == "" || sig == "" || sec == "" || iv == "" {
		return c.SendStatus(400)
	}

	// Verify and get stream info
	streamInfo, err := stream.VerifyStream(id, sig, exp, sec, iv)
	if err != nil {
		return c.SendStatus(streamInfo.Status)
	}

	// Handle range header for proxy streams
	if streamInfo.Type == "proxy" {
		streamInfo.Range = c.Get("Range")
	}

	return stream.Stream(c, streamInfo)
}

func errorResponse(c *fiber.Ctx, code string) error {
	return c.Status(400).JSON(fiber.Map{
		"status": "error",
		"error": fiber.Map{
			"code": code,
		},
	})
}
