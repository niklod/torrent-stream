package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"time"

	internaltorrent "torrent-stream/internal/torrent"
	"torrent-stream/internal/transcode"
)

// TorrentClient is the interface the API depends on.
type TorrentClient interface {
	AddMagnet(magnet string) (*internaltorrent.ActiveTorrent, error)
	Get(id string) (*internaltorrent.ActiveTorrent, bool)
	List() []*internaltorrent.ActiveTorrent
	Remove(id string) error
}

// Handler is the REST API handler.
type Handler struct {
	client TorrentClient
}

// NewHandler creates a new API handler.
func NewHandler(client TorrentClient) *Handler {
	return &Handler{client: client}
}

// RegisterRoutes registers all API routes on the given mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/torrents", h.addTorrent)
	mux.HandleFunc("GET /api/torrents", h.listTorrents)
	mux.HandleFunc("GET /api/torrents/{id}", h.getTorrent)
	mux.HandleFunc("DELETE /api/torrents/{id}", h.deleteTorrent)
	mux.HandleFunc("GET /api/torrents/{id}/audio-tracks", h.getAudioTracks)
}

type addRequest struct {
	Magnet string `json:"magnet"`
}

type torrentResponse struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
	SelectedFile string    `json:"selected_file"`
	FileSize     int64     `json:"file_size"`
	Progress     float64   `json:"progress"`
	Downloaded   int64     `json:"downloaded"`
	AddedAt      time.Time `json:"added_at"`
	StreamURL    string    `json:"stream_url"`
}

func (h *Handler) addTorrent(w http.ResponseWriter, r *http.Request) {
	var req addRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Magnet == "" {
		writeError(w, "magnet is required", http.StatusBadRequest)
		return
	}

	// AddMagnet returns immediately; metadata is fetched in the background.
	at, err := h.client.AddMagnet(req.Magnet)
	if err != nil {
		writeError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusCreated, toResponse(at))
}

func (h *Handler) listTorrents(w http.ResponseWriter, r *http.Request) {
	torrents := h.client.List()
	resp := make([]torrentResponse, 0, len(torrents))
	for _, at := range torrents {
		resp = append(resp, toResponse(at))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) getTorrent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	at, ok := h.client.Get(id)
	if !ok {
		writeError(w, "torrent not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, toResponse(at))
}

func (h *Handler) deleteTorrent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.client.Remove(id); err != nil {
		writeError(w, err.Error(), http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const audioProbeBytes = 2 * 1024 * 1024

func (h *Handler) getAudioTracks(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	at, ok := h.client.Get(id)
	if !ok {
		writeError(w, "torrent not found", http.StatusNotFound)
		return
	}
	if at.SelectedFile() == nil {
		writeError(w, "torrent metadata not yet available", http.StatusServiceUnavailable)
		return
	}

	reader := at.SelectedFile().NewReader()
	defer reader.Close()

	buf := make([]byte, audioProbeBytes)
	n, _ := io.ReadFull(reader, buf)

	tracks, err := transcode.ProbeAudioTracks(r.Context(), bytes.NewReader(buf[:n]))
	if err != nil {
		writeError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if tracks == nil {
		tracks = []transcode.AudioTrack{}
	}
	writeJSON(w, http.StatusOK, tracks)
}

func toResponse(at *internaltorrent.ActiveTorrent) torrentResponse {
	file := at.SelectedFile()
	var filename string
	var fileSize int64
	if file != nil {
		filename = filepath.Base(file.DisplayPath())
		fileSize = file.Length()
	}
	return torrentResponse{
		ID:           at.ID,
		Name:         at.Torrent.Name(),
		Status:       string(at.Status()),
		Error:        at.Err(),
		SelectedFile: filename,
		FileSize:     fileSize,
		Progress:     at.Progress(),
		Downloaded:   at.BytesCompleted(),
		AddedAt:      at.AddedAt,
		StreamURL:    "/stream/" + at.ID,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, msg string, status int) {
	writeJSON(w, status, map[string]string{"error": msg})
}
