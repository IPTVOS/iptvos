// Command evidence is the helper of scripts/evidence/run.sh (#28): it stamps
// lines with the wall clock, polls a running agent's status and HLS playlist,
// and turns a finished run into report.md and timeline SVGs.
//
//	evidence now
//	evidence stamp < lines > stamped
//	evidence poll -status URL -hls URL -channel ID -sources A=http://h:p,B=… -out file.jsonl
//	evidence report -work DIR -out DIR
//	evidence serve -addr HOST:PORT -dir DIR -log FILE
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "now":
		fmt.Println(time.Now().UnixMilli())
	case "stamp":
		err = stamp(os.Stdin, os.Stdout)
	case "poll":
		err = poll(os.Args[2:])
	case "report":
		err = report(os.Args[2:])
	case "serve":
		err = serve(os.Args[2:])
	default:
		usage()
	}
	if errors.Is(err, errFailed) {
		os.Exit(3)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "evidence:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: evidence now | stamp | poll [flags] | report -work DIR -out DIR | serve [flags]")
	os.Exit(2)
}

// stamp prefixes every input line with the wall clock in Unix milliseconds.
func stamp(r io.Reader, w io.Writer) error {
	bw := bufio.NewWriter(w)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		fmt.Fprintf(bw, "%d %s\n", time.Now().UnixMilli(), sc.Text())
		if err := bw.Flush(); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Sample is one poll of the agent: its status for one channel and the HLS
// media playlist as a viewer sees it.
type Sample struct {
	T             int64  `json:"t"`
	Up            bool   `json:"up"`
	Running       bool   `json:"running"`
	Active        string `json:"active"` // source label, "" when none
	Slate         bool   `json:"slate"`
	SlateSegments uint64 `json:"slate_segments"`
	Joints        uint64 `json:"joints"`
	Switches      uint64 `json:"switches"`
	Stalls        uint64 `json:"stalls"`
	Failures      uint64 `json:"failures"`
	Viewers       int    `json:"viewers"`
	PlSeq         int64  `json:"pl_seq"` // EXT-X-MEDIA-SEQUENCE; -1 when the playlist was not read
	PlSegments    int    `json:"pl_segments"`
	PlDisc        int    `json:"pl_disc"`
	PlTarget      int    `json:"pl_target"`
}

type statusDoc struct {
	Channels []struct {
		ID       string `json:"id"`
		Running  bool   `json:"running"`
		Viewers  int    `json:"viewers"`
		Joints   uint64 `json:"joints"`
		Switches uint64 `json:"source_switches"`
		Stalls   uint64 `json:"stalls"`
		Failures uint64 `json:"source_failures"`
		Sources  []struct {
			Address string `json:"address"`
			Active  bool   `json:"active"`
		} `json:"sources"`
		HLS *struct {
			Slate         bool   `json:"slate"`
			SlateSegments uint64 `json:"slate_segments"`
		} `json:"hls"`
	} `json:"channels"`
}

func poll(args []string) error {
	fs := flag.NewFlagSet("poll", flag.ContinueOnError)
	statusURL := fs.String("status", "", "agent /status.json URL")
	hlsURL := fs.String("hls", "", "master playlist URL")
	chID := fs.String("channel", "", "channel id")
	srcs := fs.String("sources", "", "labels: A=http://host:port,B=…")
	outPath := fs.String("out", "", "JSONL output")
	every := fs.Duration("every", time.Second, "poll interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	labels := map[string]string{}
	for _, kv := range strings.Split(*srcs, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			labels[v] = k
		}
	}
	f, err := os.Create(*outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	cl := &http.Client{Timeout: 900 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	enc := json.NewEncoder(f)
	media := ""
	tick := time.NewTicker(*every)
	defer tick.Stop()
	for {
		s := Sample{T: time.Now().UnixMilli(), PlSeq: -1}
		var st statusDoc
		if err := getJSON(ctx, cl, *statusURL, &st); err == nil {
			s.Up = true
			for _, c := range st.Channels {
				if c.ID != *chID {
					continue
				}
				s.Running, s.Viewers = c.Running, c.Viewers
				s.Joints, s.Switches, s.Stalls, s.Failures = c.Joints, c.Switches, c.Stalls, c.Failures
				for _, src := range c.Sources {
					if src.Active {
						s.Active = labels[src.Address]
						if s.Active == "" {
							s.Active = src.Address
						}
					}
				}
				if c.HLS != nil {
					s.Slate, s.SlateSegments = c.HLS.Slate, c.HLS.SlateSegments
				}
			}
		}
		if *hlsURL != "" {
			pl, ok := getPlaylist(ctx, cl, media)
			if !ok {
				media = variantURL(ctx, cl, *hlsURL)
				pl, ok = getPlaylist(ctx, cl, media)
			}
			if ok {
				s.PlSeq, s.PlSegments, s.PlDisc, s.PlTarget = int64(pl.seq), pl.segments, pl.disc, pl.target
			}
		}
		if err := enc.Encode(s); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func getJSON(ctx context.Context, cl *http.Client, u string, v any) error {
	b, err := get(ctx, cl, u)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func get(ctx context.Context, cl *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return b, nil
}

// variantURL reads the master playlist and returns its first variant.
func variantURL(ctx context.Context, cl *http.Client, master string) string {
	b, err := get(ctx, cl, master)
	if err != nil {
		return ""
	}
	base, err := url.Parse(master)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ref, err := url.Parse(line)
		if err != nil {
			return ""
		}
		return base.ResolveReference(ref).String()
	}
	return ""
}

type playlist struct{ seq, segments, disc, target int }

func getPlaylist(ctx context.Context, cl *http.Client, u string) (playlist, bool) {
	if u == "" {
		return playlist{}, false
	}
	b, err := get(ctx, cl, u)
	if err != nil {
		return playlist{}, false
	}
	return parsePlaylist(string(b))
}

func parsePlaylist(text string) (playlist, bool) {
	var p playlist
	if !strings.HasPrefix(text, "#EXTM3U") {
		return p, false
	}
	seen := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			p.seq, _ = strconv.Atoi(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"))
			seen = true
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			p.target, _ = strconv.Atoi(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"))
		case line == "#EXT-X-DISCONTINUITY":
			p.disc++
		case strings.HasPrefix(line, "#EXTINF:"):
			p.segments++
		}
	}
	return p, seen
}
