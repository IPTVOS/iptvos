package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"
)

// serve is the HTTP server of an HLS source that FFmpeg writes into a
// directory (the hls-source scenario): playlists without caching, every
// request's path logged (which variant and key were asked for). It keeps
// serving when the FFmpeg writing the directory is frozen, so the playlist
// stops advancing while the server answers. With -cert and -key it serves
// HTTPS (the hls-audio scenario's segments of an HTTP playlist).
func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:0", "listen address")
	dir := fs.String("dir", ".", "directory")
	logPath := fs.String("log", "", "request log (one path per line)")
	cert := fs.String("cert", "", "TLS certificate (PEM): serve HTTPS")
	key := fs.String("key", "", "TLS key (PEM)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var mu sync.Mutex
	var logf *os.File
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		logf = f
	}
	files := http.FileServer(http.Dir(*dir))
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if logf != nil {
				mu.Lock()
				fmt.Fprintf(logf, "%d %s\n", time.Now().UnixMilli(), r.URL.Path)
				mu.Unlock()
			}
			w.Header().Set("Cache-Control", "no-cache")
			files.ServeHTTP(w, r)
		})}
	if *cert != "" {
		return srv.ListenAndServeTLS(*cert, *key)
	}
	return srv.ListenAndServe()
}
