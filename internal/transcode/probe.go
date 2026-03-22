package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"os/exec"
	"strconv"
	"time"
)

// AudioTrack represents a single audio stream inside a media file.
type AudioTrack struct {
	Index    int    `json:"index"`    // 0-based index among audio streams
	Title    string `json:"title"`    // from tags.title (may be empty)
	Language string `json:"language"` // from tags.language (may be empty)
}

// ProbeAudioTracks runs ffprobe on src and returns metadata for each audio stream.
// src must return EOF on its own (e.g. a bytes.Reader).
// Returns nil (no error) when ffprobe is unavailable or the file has no audio streams.
func ProbeAudioTracks(ctx context.Context, src io.Reader) ([]AudioTrack, error) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return nil, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-analyzeduration", "0",
		"-select_streams", "a",
		"-show_streams",
		"-print_format", "json",
		"-i", "pipe:0",
	)
	cmd.Stdin = src
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	_ = cmd.Run()

	if s := stderr.String(); s != "" {
		log.Printf("ffprobe (audio tracks) stderr: %s", s)
	}

	out := stdout.Bytes()
	if len(out) == 0 {
		return nil, nil
	}

	var result struct {
		Streams []struct {
			Tags struct {
				Title    string `json:"title"`
				Language string `json:"language"`
			} `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		log.Printf("ffprobe (audio tracks) json unmarshal error: %v", err)
		return nil, nil
	}

	tracks := make([]AudioTrack, 0, len(result.Streams))
	for i, s := range result.Streams {
		tracks = append(tracks, AudioTrack{
			Index:    i,
			Title:    s.Tags.Title,
			Language: s.Tags.Language,
		})
	}
	return tracks, nil
}

// ProbeDuration runs ffprobe on src and returns the video duration in seconds.
// src must return EOF on its own (e.g. a bytes.Reader).
// The exit code is intentionally ignored: ffprobe may exit non-zero on a
// truncated stream but still emit valid JSON with duration in stdout.
// Returns 0 with no error when duration cannot be determined.
func ProbeDuration(ctx context.Context, src io.Reader) (float64, error) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return 0, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		// Do not analyze actual media packets — rely solely on container
		// headers (Segment Info in MKV). This allows fast exit on a
		// truncated stream without waiting for codec frames.
		"-analyzeduration", "0",
		"-print_format", "json",
		"-show_format",
		"-i", "pipe:0",
	)
	cmd.Stdin = src
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	_ = cmd.Run() // ignore exit code; truncated input often gives non-zero

	if s := stderr.String(); s != "" {
		log.Printf("ffprobe stderr: %s", s)
	}

	out := stdout.Bytes()
	if len(out) == 0 {
		log.Printf("ffprobe: empty stdout")
		return 0, nil
	}

	var result struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		log.Printf("ffprobe: json unmarshal error: %v (output: %s)", err, out)
		return 0, nil
	}
	if result.Format.Duration == "" {
		log.Printf("ffprobe: duration field missing in output: %s", out)
		return 0, nil
	}

	d, err := strconv.ParseFloat(result.Format.Duration, 64)
	if err != nil {
		return 0, nil
	}
	return d, nil
}
