package torrent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
)

// Status represents the lifecycle state of an active torrent.
type Status string

const (
	StatusFetchingMetadata Status = "fetching_metadata"
	StatusReady            Status = "ready"
	StatusError            Status = "error"
)

// ActiveTorrent represents a torrent being managed by the client.
type ActiveTorrent struct {
	ID      string
	Torrent *torrent.Torrent
	AddedAt time.Time
	cancel  context.CancelFunc // stops the background metadata goroutine

	mu           sync.RWMutex
	selectedFile *torrent.File
	status       Status
	err          string
}

// Status returns the current lifecycle state.
func (at *ActiveTorrent) Status() Status {
	at.mu.RLock()
	defer at.mu.RUnlock()
	return at.status
}

// SelectedFile returns the chosen video file, or nil if metadata is not yet ready.
func (at *ActiveTorrent) SelectedFile() *torrent.File {
	at.mu.RLock()
	defer at.mu.RUnlock()
	return at.selectedFile
}

// Err returns the error message if status is StatusError.
func (at *ActiveTorrent) Err() string {
	at.mu.RLock()
	defer at.mu.RUnlock()
	return at.err
}

// Progress returns download progress of the selected file as a value 0–1.
func (at *ActiveTorrent) Progress() float64 {
	at.mu.RLock()
	file := at.selectedFile
	at.mu.RUnlock()
	if file == nil {
		return 0
	}
	length := file.Length()
	if length == 0 {
		return 0
	}
	return float64(file.BytesCompleted()) / float64(length)
}

// BytesCompleted returns the number of bytes downloaded for the selected file.
func (at *ActiveTorrent) BytesCompleted() int64 {
	at.mu.RLock()
	file := at.selectedFile
	at.mu.RUnlock()
	if file == nil {
		return 0
	}
	return file.BytesCompleted()
}

// Client is a wrapper around anacrolix/torrent.Client.
type Client struct {
	client      *torrent.Client
	downloadDir string
	torrents    map[string]*ActiveTorrent
	mu          sync.RWMutex
	ctx         context.Context
	cancel      context.CancelFunc
}

// NewClient creates a new torrent client that stores downloaded data in downloadDir.
func NewClient(downloadDir string) (*Client, error) {
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = downloadDir
	cfg.Seed = false
	cfg.NoDefaultPortForwarding = true

	tc, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("create torrent client: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		client:      tc,
		downloadDir: downloadDir,
		torrents:    make(map[string]*ActiveTorrent),
		ctx:         ctx,
		cancel:      cancel,
	}, nil
}

// AddMagnet adds a torrent by magnet URI and returns immediately. Metadata is
// fetched in the background; poll ActiveTorrent.Status() to track progress.
func (c *Client) AddMagnet(magnet string) (*ActiveTorrent, error) {
	t, err := c.client.AddMagnet(magnet)
	if err != nil {
		return nil, fmt.Errorf("add magnet: %w", err)
	}

	atCtx, atCancel := context.WithCancel(c.ctx)
	at := &ActiveTorrent{
		ID:      generateID(),
		Torrent: t,
		AddedAt: time.Now(),
		cancel:  atCancel,
		status:  StatusFetchingMetadata,
	}

	c.mu.Lock()
	c.torrents[at.ID] = at
	c.mu.Unlock()

	go c.fetchMetadata(atCtx, at)

	return at, nil
}

// fetchMetadata waits for torrent info, selects the best video file, and starts
// downloading it. Runs as a background goroutine started by AddMagnet.
func (c *Client) fetchMetadata(ctx context.Context, at *ActiveTorrent) {
	select {
	case <-at.Torrent.GotInfo():
	case <-ctx.Done():
		return
	}

	file, err := SelectVideoFile(at.Torrent)
	if err != nil {
		at.mu.Lock()
		at.status = StatusError
		at.err = err.Error()
		at.mu.Unlock()
		return
	}

	file.Download()
	// Warm the sequential readahead so pieces start downloading immediately.
	r := file.NewReader()
	r.SetReadahead(5 * 1024 * 1024)
	r.Close()

	at.mu.Lock()
	at.selectedFile = file
	at.status = StatusReady
	at.mu.Unlock()
}

// Get returns an ActiveTorrent by ID.
func (c *Client) Get(id string) (*ActiveTorrent, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	at, ok := c.torrents[id]
	return at, ok
}

// List returns all active torrents.
func (c *Client) List() []*ActiveTorrent {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]*ActiveTorrent, 0, len(c.torrents))
	for _, at := range c.torrents {
		result = append(result, at)
	}
	return result
}

// Remove stops a torrent and deletes all of its downloaded files from disk.
func (c *Client) Remove(id string) error {
	c.mu.Lock()
	at, ok := c.torrents[id]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("torrent %s not found", id)
	}
	delete(c.torrents, id)
	c.mu.Unlock()

	at.cancel()

	// Collect file paths before Drop() releases torrent state.
	var filePaths []string
	var torrentDir string
	if at.Torrent.Info() != nil {
		for _, f := range at.Torrent.Files() {
			filePaths = append(filePaths, filepath.Join(c.downloadDir, f.Path()))
		}
		// For multi-file torrents the files live inside a named subdirectory.
		torrentDir = filepath.Join(c.downloadDir, at.Torrent.Name())
	}

	at.Torrent.Drop()

	for _, p := range filePaths {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			log.Printf("remove file %s: %v", p, err)
		}
	}
	// Remove the torrent directory if it is now empty (no-op for single-file
	// torrents where the directory equals the file itself).
	if torrentDir != "" {
		if err := os.Remove(torrentDir); err != nil && !os.IsNotExist(err) {
			log.Printf("remove dir %s: %v", torrentDir, err)
		}
	}

	return nil
}

// Close shuts down the torrent client and all background goroutines.
func (c *Client) Close() error {
	c.cancel()
	c.client.Close()
	return nil
}

func generateID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
