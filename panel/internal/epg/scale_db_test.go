package epg

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// writeScaleGuide writes a made-up XMLTV guide (gzip) of the given size: every
// programme inside the window an import keeps, with a title, a sub-title for
// every second one, a description of some twenty words and a category. The
// names and texts are invented (no real channel or programme). more: further
// languages every title and description is given in.
func writeScaleGuide(w io.Writer, channels, programmes int, now time.Time, more ...string) error {
	gz := gzip.NewWriter(w)
	bw := bufio.NewWriterSize(gz, 1<<20)
	rnd := rand.New(rand.NewSource(551))
	words := make([]string, 3000)
	for i := range words {
		b := make([]byte, 3+rnd.Intn(8))
		for j := range b {
			b[j] = byte('a' + rnd.Intn(26))
		}
		words[i] = string(b)
	}
	text := func(n int) string {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			if i > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(words[rnd.Intn(len(words))])
		}
		var out strings.Builder
		_ = xml.EscapeText(&out, []byte(sb.String()))
		return out.String()
	}
	fmt.Fprint(bw, `<?xml version="1.0" encoding="UTF-8"?><tv>`)
	for c := 0; c < channels; c++ {
		fmt.Fprintf(bw, `<channel id="scale.%d.example"><display-name>Scale %d</display-name><icon src="https://img.example/scale/%d.png"/></channel>`, c, c, c)
	}
	per := (programmes + channels - 1) / channels
	span := 7 * 24 * time.Hour // from now on: inside every window the imports use
	step := span / time.Duration(per)
	const stamp = "20060102150405 +0000"
	n := 0
	for c := 0; c < channels && n < programmes; c++ {
		for i := 0; i < per && n < programmes; i++ {
			start := now.Add(time.Duration(i) * step)
			fmt.Fprintf(bw, `<programme start="%s" stop="%s" channel="scale.%d.example"><title lang="en">%s</title>`, start.Format(stamp), start.Add(step).Format(stamp), c, text(3))
			if n%2 == 0 {
				fmt.Fprintf(bw, `<sub-title lang="en">%s</sub-title>`, text(4))
			}
			for _, l := range more {
				fmt.Fprintf(bw, `<title lang="%s">%s</title><desc lang="%s">%s</desc>`, l, text(3), l, text(22))
			}
			fmt.Fprintf(bw, `<desc lang="en">%s</desc><category lang="en">%s</category></programme>`, text(22), text(1))
			n++
		}
	}
	fmt.Fprint(bw, `</tv>`)
	if err := bw.Flush(); err != nil {
		return err
	}
	return gz.Close()
}

// TestScaleImport measures the memory of an import of a guide as large as the
// largest guide seen so far (#551: about 24 800 channels and 2.09 million
// programmes), through the whole path – download, ParseEach, the database.
// Off unless asked for:
//
//	EPG_SCALE=24819x2087162 IPTVOS_TEST_DATABASE_URL=… go test ./internal/epg -run TestScaleImport -v -timeout 60m
//
// EPG_SCALE_FILE=/path writes the guide there first (to read it with another
// version of the code) and serves it from the file.
//
// EPG_SCALE_LANGS=de,fr gives every programme in these languages too and
// EPG_SCALE_KEEP=de keeps those of them (the setting); the size of the tables
// is reported. EPG_SCALE_STREAMS=20000 makes that many channels (half named
// like the guide's, a quarter as a "+1" feed of one, a quarter like nothing)
// and measures the matching.
func TestScaleImport(t *testing.T) {
	scale := os.Getenv("EPG_SCALE")
	if scale == "" {
		t.Skip("EPG_SCALE is not set (a measurement, not a check)")
	}
	a, b, _ := strings.Cut(scale, "x")
	channels, _ := strconv.Atoi(a)
	programmes, _ := strconv.Atoi(b)
	if channels <= 0 || programmes <= 0 {
		t.Fatalf("EPG_SCALE=%q, want <channels>x<programmes>", scale)
	}
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Scale import test'`) }
	clean()
	defer clean()

	now := time.Now().UTC().Truncate(time.Hour)
	var more, keep []string
	if v := os.Getenv("EPG_SCALE_LANGS"); v != "" {
		more = strings.Split(v, ",")
	}
	if v := os.Getenv("EPG_SCALE_KEEP"); v != "" {
		keep = strings.Split(v, ",")
	}
	file := os.Getenv("EPG_SCALE_FILE")
	if file != "" {
		if _, err := os.Stat(file); err != nil {
			f, err := os.Create(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeScaleGuide(f, channels, programmes, now, more...); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		if fi, err := os.Stat(file); err == nil {
			t.Logf("guide: %s, %.1f MB packed", file, float64(fi.Size())/(1<<20))
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if file != "" {
			http.ServeFile(w, r, file)
			return
		}
		if err := writeScaleGuide(w, channels, programmes, now, more...); err != nil {
			t.Logf("guide: %v", err)
		}
	}))
	defer srv.Close()
	bundle, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(bundle, "en", slog.Default()))
	s.client = srv.Client()
	s.SetLanguages(func() []string { return keep })
	s.SetAutoMap(func() bool { return false }) // measured on its own below
	var id int
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Scale import test', $1) RETURNING id`, srv.URL+"/scale.xml.gz").Scan(&id); err != nil {
		t.Fatal(err)
	}
	src, err := st.EPGSourceByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	var peakHeap, peakSys atomic.Uint64 // the Go heap in use and all memory taken from the system, sampled
	done := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peakHeap.Load() {
				peakHeap.Store(m.HeapInuse)
			}
			if m.Sys > peakSys.Load() {
				peakSys.Store(m.Sys)
			}
			select {
			case <-done:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	start := time.Now()
	nc, np, err := s.Import(ctx, src)
	took := time.Since(start)
	close(done)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("imported %d channels, %d programmes in %s; Go heap in use at most %.0f MB, memory from the system at most %.0f MB",
		nc, np, took.Round(time.Second), float64(peakHeap.Load())/(1<<20), float64(peakSys.Load())/(1<<20))
	if nc != channels || np != programmes {
		t.Fatalf("stored %d channels, %d programmes, want %d and %d", nc, np, channels, programmes)
	}
	var texts int
	var size, textSize int64
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM epg_programme_texts WHERE source_id = $1),
		pg_total_relation_size('epg_programmes'), pg_total_relation_size('epg_programme_texts')`, id).Scan(&texts, &size, &textSize); err != nil {
		t.Fatal(err)
	}
	t.Logf("tables: epg_programmes %.0f MB, epg_programme_texts %.0f MB (%d texts in further languages)", float64(size)/(1<<20), float64(textSize)/(1<<20), texts)

	streams, _ := strconv.Atoi(os.Getenv("EPG_SCALE_STREAMS"))
	if streams <= 0 {
		return
	}
	drop := func() { _, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'scale-match-%'`) }
	drop()
	defer drop()
	if _, err := pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type)
		SELECT CASE WHEN n % 4 < 2 THEN 'Scale ' || n % $2 || ' FHD' WHEN n % 4 = 2 THEN 'Scale ' || n % $2 || ' +1' ELSE 'Nothing like it ' || n END,
			'scale-match-' || n, 'http://src.example/scale/' || n, 'live' FROM generate_series(1, $1) n`, streams, channels); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	res, err := s.AutoMap(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("matching %d channels against %d guide channels took %s: %d sure, %d unsure, %d without a match",
		res.Checked, channels, time.Since(start).Round(time.Millisecond), res.Mapped, res.Unsure, res.NoMatch)
}
