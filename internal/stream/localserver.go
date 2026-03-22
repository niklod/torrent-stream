package stream

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	internaltorrent "torrent-stream/internal/torrent"
)

// startLocalServer starts an ephemeral HTTP server on a random loopback port
// that serves the torrent file with full Range Request support. This lets
// ffmpeg open the file as a seekable HTTP input and use -ss for fast seeking.
//
// Each incoming request creates its own torrent reader so that ffmpeg's
// multiple Range requests (for headers, index, then media data) are all served
// correctly and concurrently.
//
// The server shuts down when ctx is cancelled.
func startLocalServer(ctx context.Context, at *internaltorrent.ActiveTorrent) (url string, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("listen: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		file := at.SelectedFile()
		reader := file.NewReader()
		defer reader.Close()
		reader.SetReadahead(20 * 1024 * 1024)
		http.ServeContent(w, r, file.DisplayPath(), time.Time{}, reader)
	})

	srv := &http.Server{Handler: mux}
	go srv.Serve(ln) //nolint:errcheck
	go func() {
		<-ctx.Done()
		srv.Close()
	}()

	return fmt.Sprintf("http://%s/file", ln.Addr()), nil
}
