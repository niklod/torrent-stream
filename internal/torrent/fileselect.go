package torrent

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/anacrolix/torrent"
)

var videoExtensions = map[string]bool{
	".mp4":  true,
	".mkv":  true,
	".avi":  true,
	".webm": true,
	".mov":  true,
	".m4v":  true,
	".ts":   true,
}

// SelectVideoFile returns the largest video file in the torrent.
func SelectVideoFile(t *torrent.Torrent) (*torrent.File, error) {
	files := t.Files()
	var selected *torrent.File
	var maxSize int64

	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.DisplayPath()))
		if !videoExtensions[ext] {
			continue
		}
		if f.Length() > maxSize {
			maxSize = f.Length()
			selected = f
		}
	}

	if selected == nil {
		return nil, fmt.Errorf("no video file found in torrent %q", t.Name())
	}
	return selected, nil
}

// IsVideoFile returns true if the file path has a recognized video extension.
func IsVideoFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return videoExtensions[ext]
}
