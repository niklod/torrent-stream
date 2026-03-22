package transcode

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os/exec"
)

var remuxExtensions = map[string]bool{
	".mp4": true,
	".m4v": true,
}

var transcodeExtensions = map[string]bool{
	".mkv": true,
	".avi": true,
	".mov": true,
	".ts":  true,
}

// NeedsRemux returns true for formats that only need container remuxing.
func NeedsRemux(ext string) bool {
	return remuxExtensions[ext]
}

// NeedsTranscode returns true for formats that require full re-encoding.
func NeedsTranscode(ext string) bool {
	return transcodeExtensions[ext]
}

// Remux rewraps inputURL into a fragmented MP4 without re-encoding.
// startSecs positions the output using -ss fast input seeking.
// audioStream selects a specific audio track (0-based among audio streams); -1 = default.
// durationSecs is patched into the moov atom for correct browser duration display.
func Remux(ctx context.Context, inputURL string, startSecs float64, audioStream int, dst io.Writer, durationSecs float64) error {
	args := seekArgs(startSecs)
	args = append(args, "-i", inputURL)
	args = append(args, audioMapArgs(audioStream)...)
	args = append(args,
		"-c", "copy",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	)
	return runFFmpeg(ctx, args, newMoovPatcher(dst, durationSecs))
}

// Transcode re-encodes inputURL to H.264/AAC fragmented MP4.
// startSecs positions the output using -ss fast input seeking.
// audioStream selects a specific audio track (0-based among audio streams); -1 = default.
// durationSecs is patched into the moov atom for correct browser duration display.
func Transcode(ctx context.Context, inputURL string, startSecs float64, audioStream int, dst io.Writer, durationSecs float64) error {
	args := seekArgs(startSecs)
	args = append(args, "-i", inputURL)
	args = append(args, audioMapArgs(audioStream)...)
	args = append(args,
		// Scale down to max 1920px wide for real-time transcoding performance.
		// format=yuv420p converts HDR 10-bit sources to SDR 8-bit — libx264
		// 8-bit is ~4x faster than 10-bit and is universally browser-compatible.
		// Commas inside filter expressions must be escaped as \, because ffmpeg
		// splits -vf strings on unescaped commas.
		"-vf", "scale=min(iw\\,1920):-2,format=yuv420p",
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-crf", "23",
		"-c:a", "aac",
		"-ac", "2", // downmix to stereo — browsers don't reliably decode AAC 5.1 with PCE
		"-b:a", "192k",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	)
	return runFFmpeg(ctx, args, newMoovPatcher(dst, durationSecs))
}

// audioMapArgs returns the -map flags for stream selection.
// Always maps all video streams and all audio streams (with ? so ffmpeg
// ignores missing audio gracefully). Subtitles and data tracks are
// intentionally excluded — MP4 cannot contain ASS/SSA subtitles, which
// would cause ffmpeg to fail immediately with exit status 1.
// When audioStream >= 0 a specific audio track is selected instead of all.
func audioMapArgs(audioStream int) []string {
	// Use uppercase 0:V to select only real video streams; lowercase 0:v would
	// also include attached pictures (e.g. cover art JPEGs embedded in MKV),
	// causing ffmpeg to fail when trying to mux them into an MP4 container.
	if audioStream < 0 {
		return []string{"-map", "0:V", "-map", "0:a?"}
	}
	return []string{"-map", "0:V", "-map", fmt.Sprintf("0:a:%d", audioStream)}
}

// seekArgs returns [-ss <startSecs>] when startSecs > 0, placed before -i so
// ffmpeg uses fast demuxer-level seeking rather than slow output seeking.
func seekArgs(startSecs float64) []string {
	if startSecs <= 0 {
		return nil
	}
	return []string{"-ss", fmt.Sprintf("%.3f", startSecs)}
}

func runFFmpeg(ctx context.Context, args []string, dst io.Writer) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg not found in PATH: %w", err)
	}

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	// Input is via HTTP URL; no stdin needed.
	cmd.Stdout = dst
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s := stderr.String(); s != "" {
			log.Printf("ffmpeg stderr: %s", s)
		}
		return fmt.Errorf("ffmpeg: %w", err)
	}
	return nil
}
