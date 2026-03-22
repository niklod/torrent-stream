package main

import (
	"context"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"torrent-stream/internal/api"
	"torrent-stream/internal/static"
	"torrent-stream/internal/stream"
	internaltorrent "torrent-stream/internal/torrent"
)

func main() {
	addr := flag.String("addr", envOr("ADDR", ":8080"), "listen address")
	downloadDir := flag.String("data", envOr("DATA_DIR", "./data"), "torrent download directory")
	bufferSize := flag.Int64("buffer", 5*1024*1024, "bytes to buffer before streaming begins")
	flag.Parse()

	if err := os.MkdirAll(*downloadDir, 0o755); err != nil {
		log.Fatalf("create data dir: %v", err)
	}

	torrentClient, err := internaltorrent.NewClient(*downloadDir)
	if err != nil {
		log.Fatalf("create torrent client: %v", err)
	}
	defer torrentClient.Close()

	mux := http.NewServeMux()

	// REST API
	apiHandler := api.NewHandler(torrentClient)
	apiHandler.RegisterRoutes(mux)

	// Video streaming
	streamHandler := stream.NewHandler(torrentClient, *bufferSize)
	mux.Handle("GET /stream/{id}", streamHandler)

	// Static web UI — serve embedded files under /static/, index at /
	webSub, err := fs.Sub(static.FS, "web")
	if err != nil {
		log.Fatalf("embed web: %v", err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(webSub))))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, webSub, "index.html")
	})

	srv := &http.Server{
		Addr:         *addr,
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 0, // unlimited — streaming responses can be arbitrarily long
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		log.Printf("listening on http://%s", *addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("shutting down…")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
