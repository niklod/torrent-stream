package stream

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	internaltorrent "torrent-stream/internal/torrent"
	"torrent-stream/internal/transcode"
)

// probeBytes is the amount read into memory for ffprobe.
// MKV Segment Info (which contains Duration) lives in the first few KB.
const probeBytes = 2 * 1024 * 1024

// TorrentStore is the interface for looking up active torrents.
type TorrentStore interface {
	Get(id string) (*internaltorrent.ActiveTorrent, bool)
}

// Handler handles video streaming requests.
type Handler struct {
	store      TorrentStore
	bufferSize int64
}

// NewHandler creates a streaming handler. bufferSize is the minimum bytes that
// must be downloaded before streaming begins (0 = no wait).
func NewHandler(store TorrentStore, bufferSize int64) *Handler {
	if bufferSize <= 0 {
		bufferSize = 5 * 1024 * 1024
	}
	return &Handler{store: store, bufferSize: bufferSize}
}

// ServeHTTP handles GET /stream/{id}[?start=<seconds>].
//
// Serving strategy by format:
//   - .webm            → direct (Range Requests, full seeking natively)
//   - .mp4 / .m4v      → ffmpeg remux with -c copy; supports ?start= seeking
//   - .mkv / .avi etc  → ffmpeg transcode to H.264; supports ?start= seeking
//
// For ffmpeg paths a local HTTP server is started so ffmpeg can use -ss with
// a seekable input, enabling fast keyframe-accurate seeking into large files.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		http.Error(w, "missing torrent id", http.StatusBadRequest)
		return
	}

	at, ok := h.store.Get(id)
	if !ok {
		http.Error(w, "torrent not found", http.StatusNotFound)
		return
	}

	if at.SelectedFile() == nil {
		log.Printf("stream %s: metadata not ready", id)
		http.Error(w, "torrent metadata not yet available", http.StatusServiceUnavailable)
		return
	}

	filename := filepath.Base(at.SelectedFile().DisplayPath())
	log.Printf("stream %s: request start=%s audio=%s file=%s downloaded=%d/%d",
		id,
		r.URL.Query().Get("start"),
		r.URL.Query().Get("audio"),
		filename,
		at.BytesCompleted(),
		at.SelectedFile().Length(),
	)

	if err := h.waitForBuffer(r.Context(), at); err != nil {
		log.Printf("stream %s: waitForBuffer error: %v (downloaded=%d)", id, err, at.BytesCompleted())
		http.Error(w, fmt.Sprintf("waiting for buffer: %v", err), http.StatusServiceUnavailable)
		return
	}

	ext := strings.ToLower(filepath.Ext(filename))
	startSecs := parseFloat(r.URL.Query().Get("start"))
	audioStream := parseInt(r.URL.Query().Get("audio"))

	switch {
	case transcode.NeedsTranscode(ext):
		h.serveFfmpeg(w, r, at, filename, false, startSecs, audioStream)
	case transcode.NeedsRemux(ext):
		h.serveFfmpeg(w, r, at, filename, true, startSecs, audioStream)
	default:
		// .webm — serve directly; browser handles seeking via Range Requests.
		reader := at.SelectedFile().NewReader()
		defer reader.Close()
		reader.SetReadahead(10 * 1024 * 1024)
		http.ServeContent(w, r, filename, time.Time{}, reader)
	}
}

func (h *Handler) serveFfmpeg(w http.ResponseWriter, r *http.Request, at *internaltorrent.ActiveTorrent, filename string, remuxOnly bool, startSecs float64, audioStream int) {
	duration := h.probeDuration(r.Context(), at)

	// Start a local HTTP server so ffmpeg can use -ss with a seekable input.
	inputURL, err := startLocalServer(r.Context(), at)
	if err != nil {
		http.Error(w, fmt.Sprintf("start local server: %v", err), http.StatusInternalServerError)
		return
	}

	outputName := strings.TrimSuffix(filename, filepath.Ext(filename)) + ".mp4"
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, outputName))

	var ffmpegErr error
	if remuxOnly {
		ffmpegErr = transcode.Remux(r.Context(), inputURL, startSecs, audioStream, w, duration)
	} else {
		ffmpegErr = transcode.Transcode(r.Context(), inputURL, startSecs, audioStream, w, duration)
	}
	if ffmpegErr != nil {
		log.Printf("ffmpeg error for %s (start=%.1fs): %v", filename, startSecs, ffmpegErr)
	}
}

// probeDuration reads the first probeBytes of the file into memory, then runs
// ffprobe on that buffer. Using bytes.Reader means ffprobe gets immediate EOF
// and never blocks on torrent pieces that are not yet downloaded.
func (h *Handler) probeDuration(ctx context.Context, at *internaltorrent.ActiveTorrent) float64 {
	r := at.SelectedFile().NewReader()
	defer r.Close()

	buf := make([]byte, probeBytes)
	n, _ := io.ReadFull(r, buf)
	if n == 0 {
		return 0
	}

	d, err := transcode.ProbeDuration(ctx, bytes.NewReader(buf[:n]))
	if err != nil {
		log.Printf("probeDuration error: %v", err)
	}
	log.Printf("probeDuration: read %d bytes, duration=%.3fs", n, d)
	return d
}

// waitForBuffer blocks until at least bufferSize bytes of the selected file
// have been downloaded, or the context is cancelled.
func (h *Handler) waitForBuffer(ctx context.Context, at *internaltorrent.ActiveTorrent) error {
	logTick := time.NewTicker(5 * time.Second)
	defer logTick.Stop()
	for {
		got := at.BytesCompleted()
		if got >= h.bufferSize {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		case <-logTick.C:
			log.Printf("waitForBuffer: %d / %d bytes (%.1f%%)",
				got, h.bufferSize, float64(got)/float64(h.bufferSize)*100)
		}
	}
}

func parseFloat(s string) float64 {
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// parseInt parses an integer query parameter; returns -1 when absent or invalid.
func parseInt(s string) int {
	if s == "" {
		return -1
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 0 {
		return -1
	}
	return v
}
