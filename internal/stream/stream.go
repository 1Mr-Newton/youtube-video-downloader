package stream

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
)

const (
	chunkSize   = 8 * 1024 * 1024 // 8MB chunks like Cobalt
	maxRetries  = 3
	httpTimeout = 30 * time.Second
)

// Stream handles streaming based on type
func Stream(c *fiber.Ctx, info *StreamData) error {
	switch info.Type {
	case "proxy":
		return proxy(c, info)
	case "merge", "remux":
		return fastMerge(c, info)
	case "audio":
		return fastAudio(c, info)
	case "mute":
		return proxy(c, info)
	default:
		return proxy(c, info)
	}
}

// proxy streams content directly with chunked downloading
func proxy(c *fiber.Ctx, info *StreamData) error {
	url := getURL(info.URLs)
	if url == "" {
		return c.SendStatus(500)
	}

	// Get content info first
	client := newHTTPClient()
	headReq, _ := http.NewRequest("HEAD", url, nil)
	setHeaders(headReq)

	headResp, err := client.Do(headReq)
	if err != nil {
		return c.SendStatus(502)
	}
	headResp.Body.Close()

	contentLength, _ := strconv.ParseInt(headResp.Header.Get("Content-Length"), 10, 64)
	contentType := headResp.Header.Get("Content-Type")

	// Set response headers
	c.Set("Content-Type", contentType)
	c.Set("Content-Length", strconv.FormatInt(contentLength, 10))
	c.Set("Accept-Ranges", "bytes")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, info.Filename))

	// Handle range requests
	rangeHeader := info.Range
	if rangeHeader == "" {
		rangeHeader = c.Get("Range")
	}

	var start, end int64 = 0, contentLength - 1
	if rangeHeader != "" {
		rangeHeader = strings.TrimPrefix(rangeHeader, "bytes=")
		parts := strings.Split(rangeHeader, "-")
		if len(parts) == 2 {
			if parts[0] != "" {
				start, _ = strconv.ParseInt(parts[0], 10, 64)
			}
			if parts[1] != "" {
				end, _ = strconv.ParseInt(parts[1], 10, 64)
			}
		}
		c.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, contentLength))
		c.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		c.Status(206)
	}

	// Stream with chunked downloading
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		streamChunked(w, url, start, end)
	})

	return nil
}

// fastMerge downloads streams in parallel and pipes to FFmpeg
func fastMerge(c *fiber.Ctx, info *StreamData) error {
	urls := getURLs(info.URLs)
	if len(urls) < 2 {
		// Single URL, just proxy
		if len(urls) == 1 {
			info.URLs = urls[0]
			return proxy(c, info)
		}
		return c.SendStatus(500)
	}

	videoURL := urls[0]
	audioURL := urls[1]
	format := getFormat(info.Filename)

	// Create pipes for FFmpeg input
	videoReader, videoWriter, _ := os.Pipe()
	audioReader, audioWriter, _ := os.Pipe()

	// Build FFmpeg command with pipe inputs
	args := []string{
		"-loglevel", "error",
		"-i", "pipe:3", // Video from fd 3
		"-i", "pipe:4", // Audio from fd 4
		"-map", "0:v",
		"-map", "1:a",
		"-c:v", "copy",
		"-c:a", "copy",
	}

	if format == "mp4" {
		args = append(args, "-movflags", "faststart+frag_keyframe+empty_moov")
	}

	for key, value := range info.Metadata {
		args = append(args, "-metadata", fmt.Sprintf("%s=%s", key, value))
	}

	ffFormat := format
	if format == "mkv" {
		ffFormat = "matroska"
	}
	args = append(args, "-f", ffFormat, "pipe:1")

	cmd := exec.Command("ffmpeg", args...)
	cmd.ExtraFiles = []*os.File{videoReader, audioReader} // fd 3 and 4

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return c.SendStatus(500)
	}

	if err := cmd.Start(); err != nil {
		return c.SendStatus(500)
	}

	// Download streams in parallel and pipe to FFmpeg
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		defer videoWriter.Close()
		downloadStream(videoURL, videoWriter)
	}()

	go func() {
		defer wg.Done()
		defer audioWriter.Close()
		downloadStream(audioURL, audioWriter)
	}()

	// Close readers after writers are done
	go func() {
		wg.Wait()
		videoReader.Close()
		audioReader.Close()
	}()

	// Set headers
	contentType := "video/" + format
	c.Set("Content-Type", contentType)
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, info.Filename))
	c.Set("Transfer-Encoding", "chunked")

	// Stream FFmpeg output
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer cmd.Wait()
		buf := make([]byte, 64*1024)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				w.Write(buf[:n])
				w.Flush()
			}
			if err != nil {
				break
			}
		}
	})

	return nil
}

// fastAudio converts audio with fast downloading
func fastAudio(c *fiber.Ctx, info *StreamData) error {
	url := getURL(info.URLs)
	if url == "" {
		return c.SendStatus(500)
	}

	format := info.AudioFormat
	if format == "" {
		format = "mp3"
	}

	bitrate := info.AudioBitrate
	if bitrate == "" {
		bitrate = "128"
	}

	// Create pipe for FFmpeg input
	audioReader, audioWriter, _ := os.Pipe()

	args := []string{
		"-loglevel", "error",
		"-i", "pipe:0",
		"-vn",
	}

	outputFormat := format
	if info.AudioCopy {
		args = append(args, "-c:a", "copy")
	} else {
		switch format {
		case "mp3":
			args = append(args, "-c:a", "libmp3lame", "-b:a", bitrate+"k")
		case "ogg":
			args = append(args, "-c:a", "libvorbis", "-b:a", bitrate+"k")
		case "opus":
			args = append(args, "-c:a", "libopus", "-b:a", bitrate+"k", "-vbr", "off")
		case "wav":
			args = append(args, "-c:a", "pcm_s16le")
		case "m4a":
			args = append(args, "-c:a", "aac", "-b:a", bitrate+"k")
			outputFormat = "ipod"
		default:
			args = append(args, "-c:a", "libmp3lame", "-b:a", bitrate+"k")
			outputFormat = "mp3"
		}
	}

	for key, value := range info.Metadata {
		args = append(args, "-metadata", fmt.Sprintf("%s=%s", key, value))
	}

	args = append(args, "-f", outputFormat, "pipe:1")

	cmd := exec.Command("ffmpeg", args...)
	cmd.Stdin = audioReader

	stdout, _ := cmd.StdoutPipe()

	if err := cmd.Start(); err != nil {
		return c.SendStatus(500)
	}

	// Download and pipe in background
	go func() {
		defer audioWriter.Close()
		downloadStream(url, audioWriter)
	}()

	go func() {
		audioReader.Close()
	}()

	// Set headers
	contentType := "audio/" + format
	if format == "m4a" {
		contentType = "audio/mp4"
	}
	c.Set("Content-Type", contentType)
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, info.Filename))
	c.Set("Transfer-Encoding", "chunked")

	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer cmd.Wait()
		io.Copy(w, stdout)
		w.Flush()
	})

	return nil
}

// downloadStream downloads a URL in chunks and writes to writer
func downloadStream(url string, w io.Writer) error {
	client := newHTTPClient()

	// Get content length
	headReq, _ := http.NewRequest("HEAD", url, nil)
	setHeaders(headReq)

	headResp, err := client.Do(headReq)
	if err != nil {
		return err
	}
	headResp.Body.Close()

	contentLength, _ := strconv.ParseInt(headResp.Header.Get("Content-Length"), 10, 64)
	if contentLength == 0 {
		// Fallback to regular download
		return downloadFull(url, w)
	}

	// Download in chunks
	var offset int64 = 0
	for offset < contentLength {
		end := offset + chunkSize - 1
		if end >= contentLength {
			end = contentLength - 1
		}

		if err := downloadChunk(client, url, offset, end, w); err != nil {
			return err
		}

		offset = end + 1
	}

	return nil
}

// downloadChunk downloads a specific byte range
func downloadChunk(client *http.Client, url string, start, end int64, w io.Writer) error {
	var lastErr error

	for retry := 0; retry < maxRetries; retry++ {
		req, _ := http.NewRequest("GET", url, nil)
		setHeaders(req)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(retry+1) * 500 * time.Millisecond)
			continue
		}

		if resp.StatusCode == 403 {
			resp.Body.Close()
			lastErr = fmt.Errorf("forbidden")
			time.Sleep(time.Duration(retry+1) * time.Second)
			continue
		}

		_, err = io.Copy(w, resp.Body)
		resp.Body.Close()

		if err != nil {
			lastErr = err
			continue
		}

		return nil
	}

	return lastErr
}

// downloadFull downloads entire content without chunking
func downloadFull(url string, w io.Writer) error {
	client := newHTTPClient()
	req, _ := http.NewRequest("GET", url, nil)
	setHeaders(req)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	_, err = io.Copy(w, resp.Body)
	return err
}

// streamChunked streams content in chunks to writer
func streamChunked(w *bufio.Writer, url string, start, end int64) {
	client := newHTTPClient()
	offset := start

	for offset <= end {
		chunkEnd := offset + chunkSize - 1
		if chunkEnd > end {
			chunkEnd = end
		}

		req, _ := http.NewRequest("GET", url, nil)
		setHeaders(req)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, chunkEnd))

		resp, err := client.Do(req)
		if err != nil {
			return
		}

		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				w.Write(buf[:n])
				w.Flush()
			}
			if err != nil {
				break
			}
		}
		resp.Body.Close()

		offset = chunkEnd + 1
	}
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 0, // No timeout for streaming
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
			DisableCompression:  true,
			ForceAttemptHTTP2:   true,
		},
	}
}

func getURL(urls interface{}) string {
	switch v := urls.(type) {
	case string:
		return v
	case []string:
		if len(v) > 0 {
			return v[0]
		}
	case []interface{}:
		if len(v) > 0 {
			if s, ok := v[0].(string); ok {
				return s
			}
		}
	}
	return ""
}

func getURLs(urls interface{}) []string {
	switch v := urls.(type) {
	case string:
		return []string{v}
	case []string:
		return v
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, u := range v {
			if s, ok := u.(string); ok {
				result = append(result, s)
			}
		}
		return result
	}
	return nil
}

func getFormat(filename string) string {
	parts := strings.Split(filename, ".")
	if len(parts) > 1 {
		return parts[len(parts)-1]
	}
	return "mp4"
}

func setHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Origin", "https://www.youtube.com")
	req.Header.Set("Referer", "https://www.youtube.com/")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
}

// Context wrapper for cancellation
type streamContext struct {
	context.Context
	cancel context.CancelFunc
}
