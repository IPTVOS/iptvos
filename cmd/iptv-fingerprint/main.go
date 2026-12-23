// Command iptv-fingerprint reads the invisible fingerprint (#108) from a
// recording or a stream: which line of which channel, sent by which stream
// server and when.
//
//	iptv-fingerprint [-key FILE] [-seconds N] [-max-mb N] [-json] <file or http(s) URL>...
//
// A URL is read for -seconds (a live MPEG-TS stream) or, for an HLS
// playlist, its newest segments. Without -key the marks are listed but not
// verified: anyone can write a record that names a line, only the panel's
// mark key proves it came from your servers. The panel's fingerprint page
// verifies with that key itself; -key takes it as a file (64 hex digits).
// Exit status: 0 marks found, 1 none, 2 an error.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
)

func main() {
	keyFile := flag.String("key", "", "file with the panel's mark key (64 hex digits); without it the marks are not verified")
	seconds := flag.Int("seconds", 20, "how long a URL is read")
	maxMB := flag.Int64("max-mb", 512, "the most bytes read per input (MB)")
	asJSON := flag.Bool("json", false, "print JSON")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: iptv-fingerprint [-key FILE] [-seconds N] [-max-mb N] [-json] <file or http(s) URL>...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	var key []byte
	if *keyFile != "" {
		b, err := os.ReadFile(*keyFile)
		if err == nil {
			key, err = hex.DecodeString(strings.TrimSpace(string(b)))
		}
		if err != nil || len(key) != 32 {
			fmt.Fprintln(os.Stderr, "iptv-fingerprint: -key: a file with 64 hex digits is needed")
			os.Exit(2)
		}
	}
	found := false
	for _, in := range flag.Args() {
		r, err := scan(in, key, time.Duration(*seconds)*time.Second, *maxMB<<20)
		if err != nil {
			fmt.Fprintf(os.Stderr, "iptv-fingerprint: %s: %v\n", in, err)
			os.Exit(2)
		}
		found = found || len(r.Groups) > 0
		if *asJSON {
			json.NewEncoder(os.Stdout).Encode(map[string]any{"input": in, "verified": key != nil, "result": r})
			continue
		}
		print(os.Stdout, in, r, key != nil)
	}
	if !found {
		os.Exit(1)
	}
}

func scan(in string, key []byte, d time.Duration, limit int64) (fpmark.Result, error) {
	s := &fpmark.Scanner{Key: key}
	if strings.HasPrefix(in, "http://") || strings.HasPrefix(in, "https://") {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		if err := fpmark.Fetch(ctx, http.DefaultClient, in, limit, s); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return fpmark.Result{}, err
		}
		return s.Close(), nil
	}
	f, err := os.Open(in)
	if err != nil {
		return fpmark.Result{}, err
	}
	defer f.Close()
	if _, err := io.Copy(s, io.LimitReader(f, limit)); err != nil {
		return fpmark.Result{}, err
	}
	return s.Close(), nil
}

func print(w io.Writer, in string, r fpmark.Result, verified bool) {
	format := "raw"
	if r.MPEGTS {
		format = "MPEG-TS"
	}
	fmt.Fprintf(w, "%s: %d bytes read (%s)\n", in, r.Bytes, format)
	if len(r.Groups) == 0 {
		fmt.Fprintln(w, "  no mark found (not marked, re-encoded, or not from this panel's servers)")
	}
	if len(r.Groups) > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  LINE\tCHANNEL\tSERVER\tMARKS\tFIRST (UTC)\tLAST (UTC)\tSIGNATURE")
		for _, g := range r.Groups {
			sig := "not verified (no -key)"
			if verified {
				sig = "valid"
			}
			fmt.Fprintf(tw, "  %d\t%d\t%d\t%d\t%s\t%s\t%s\n", g.Line, g.Channel, g.LB, g.Count,
				g.First.Format(time.DateTime), g.Last.Format(time.DateTime), sig)
		}
		tw.Flush()
	}
	if r.Invalid > 0 {
		fmt.Fprintf(w, "  %d marks with a wrong signature (forged, damaged or from another panel): ignored\n", r.Invalid)
	}
}
