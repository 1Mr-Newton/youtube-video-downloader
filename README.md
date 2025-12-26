# youtube-video-downloader-go

A YouTube video downloader API in Go, following [cobalt](https://github.com/imputnet/cobalt)'s API design. Uses the Android client for direct stream URLs (no cipher/potoken needed).

## API

### `GET /`
Returns server info.

```json
{
  "youtube-video-downloader": {
    "version": "1.0.0",
    "services": ["youtube"]
  }
}
```

### `POST /`
Process a YouTube URL.

**Request:**
```json
{
  "url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
  "videoQuality": "1080",
  "audioFormat": "mp3",
  "downloadMode": "auto"
}
```

**Parameters:**
| Parameter | Default | Description |
|-----------|---------|-------------|
| `url` | required | YouTube URL or video ID |
| `videoQuality` | `1080` | `144`, `240`, `360`, `480`, `720`, `1080`, `1440`, `2160`, `max` |
| `audioFormat` | `mp3` | `mp3`, `ogg`, `opus`, `wav`, `m4a` |
| `downloadMode` | `auto` | `auto`, `audio`, `mute` |
| `youtubeVideoCodec` | `h264` | `h264`, `av1`, `vp9` |

**Response:**
```json
{
  "status": "tunnel",
  "url": "http://localhost:8084/tunnel?id=...&exp=...&sig=...&sec=...&iv=...",
  "filename": "Rick Astley - Never Gonna Give You Up (dQw4w9WgXcQ).mp4"
}
```

### `GET /tunnel`
Stream endpoint. Used internally by the tunnel URL.

## Running

```bash
# Build
go build -o youtube-video-downloader-go cmd/main.go

# Run
./youtube-video-downloader-go
```

### Environment Variables

Create a `.env` file:

```env
API_PORT=8084
API_URL=http://localhost:8084
```

| Variable | Default | Description |
|----------|---------|-------------|
| `API_URL` | `http://localhost:8084` | Public URL for tunnel links |
| `API_PORT` | `8084` | Server port |

## Usage

```bash
# Get video with merged audio
curl -X POST http://localhost:8084 \
  -H "Content-Type: application/json" \
  -d '{"url": "dQw4w9WgXcQ", "videoQuality": "720"}'

# Download audio only
curl -X POST http://localhost:8084 \
  -H "Content-Type: application/json" \
  -d '{"url": "dQw4w9WgXcQ", "downloadMode": "audio", "audioFormat": "mp3"}'
```

## Project Structure

```
├── cmd/main.go                     # Entry point
├── .env                            # Environment variables
├── internal/
│   ├── core/api.go                 # API handlers
│   ├── processing/
│   │   ├── match.go                # URL processing
│   │   └── services/youtube.go     # YouTube extractor
│   └── stream/
│       ├── manage.go               # Token management
│       └── stream.go               # Parallel chunked streaming + FFmpeg
└── go.mod
```

## Based on
- [cobalt](https://github.com/imputnet/cobalt)

## License
MIT
