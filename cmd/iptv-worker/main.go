// Command iptv-worker reads HTTPS, RTSP and RTSPS sources for the stream
// agent in a process of its own (see internal/engine/worker). The agent starts it; it is not meant
// to be run by hand.
//
//	iptv-worker -dir /run/iptvos/workers/w1a2b3c4d -id w1a2b3c4d
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

func main() {
	dir := flag.String("dir", "", "the worker's directory (sockets, pid file)")
	id := flag.String("id", "", "worker id")
	dedicated := flag.String("dedicated", "", "channel id when this worker runs one quarantined channel")
	orphan := flag.Duration("orphan", 60*time.Minute, "exit after this long without an agent")
	rlimitMB := flag.Int("rlimit-as-mb", 2048, "address-space limit in MB (Linux); 0 leaves it")
	caFile := flag.String("ca-file", "", "extra trusted root certificates (PEM)")
	flag.Parse()
	log := logsafe.New(os.Stderr).With("worker", *id)
	if *dir == "" {
		log.Error("no -dir")
		os.Exit(2)
	}
	// The agent may go away: a closed pipe or terminal must not end us.
	signal.Ignore(syscall.SIGPIPE, syscall.SIGHUP, syscall.SIGINT)
	if err := limitAddressSpace(*rlimitMB); err != nil {
		log.Warn("address-space limit not set", "err", err)
	}
	// A small heap: collect early rather than grow. No hard memory limit:
	// one below the live heap would make the GC run all the time.
	debug.SetGCPercent(50)

	rd := source.NewReader()
	tr := rd.Client.Transport.(*http.Transport)
	tr.WriteBufferSize, tr.ReadBufferSize = 1024, 4096 // a request is small; reads go through TLS records
	if *caFile != "" {
		pem, err := os.ReadFile(*caFile)
		if err != nil {
			log.Error("ca file", "err", err)
			os.Exit(2)
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			log.Error("ca file has no certificate", "file", *caFile)
			os.Exit(2)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: roots}
		rd.RTSPTLS = &tls.Config{RootCAs: roots}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	srv := &worker.Server{Dir: *dir, ID: *id, Dedicated: *dedicated, Orphan: *orphan, Reader: rd, Log: log}
	if err := srv.Run(ctx); err != nil {
		log.Error("worker", "err", err)
		os.Exit(1)
	}
}
