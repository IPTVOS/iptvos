package vod

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// Resub stands for FFmedia's: the master playlist names the added subtitles.
func (fakeMedia) Resub(_ context.Context, dir string, out *ingest.Output) error {
	pl := "#EXTM3U\n"
	for _, s := range out.Subtitles {
		pl += "#SUB " + s.File + "\n"
	}
	return os.WriteFile(filepath.Join(dir, "hls", "master.m3u8"), []byte(pl+"index.m3u8\n"), 0o640)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// TestAddedSubtitles: the home node takes the subtitles Main names from
// Main, a mirror serves the master playlist that lists them and not an older
// one, and they go again when Main names none.
func TestAddedSubtitles(t *testing.T) {
	h, j := home(t, "movie.mkv", film(), nil)
	vtt := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHi\n"
	var fail atomic.Bool
	fail.Store(true)
	var mu sync.Mutex
	var urls []string
	asked := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(urls) }
	h.SetSubsFetch(func(_ context.Context, url string) ([]byte, error) {
		mu.Lock()
		urls = append(urls, url)
		mu.Unlock()
		if fail.Load() {
			return nil, errors.New("Main is away")
		}
		return json.Marshal(uplink.VODSubs{Rev: "00aa11bb", Subtitles: []uplink.VODSub{{Key: "0123456789abcdef", Language: "eng", VTT: vtt}}})
	})
	var masters atomic.Int32 // how often the home was asked for the master playlist
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, masterName) {
			masters.Add(1)
		}
		h.ServeOrigin(w, r, strings.TrimPrefix(r.URL.Path, "/o/"))
	}))
	defer origin.Close()
	l := lb(t)
	file := File{ID: j.ID, Num: 7, Size: j.Output.Size, ETag: j.Output.ETag, HLS: true}
	mirror := file
	mirror.Origins = []cache.Origin{{Name: "home", URL: origin.URL + "/o/"}}
	l.SetCatalog([]File{mirror}, nil, true)
	h.SetCatalog([]File{file}, nil, true)
	master := func(n *Node, f File) string {
		t.Helper()
		resp, b := serve(t, n, f, masterName, 0, "s=abc", "")
		if resp.StatusCode != 200 {
			t.Fatalf("master: %d %s", resp.StatusCode, b)
		}
		return string(b)
	}
	if pl := master(l, mirror); strings.Contains(pl, "#SUB") {
		t.Fatalf("%s", pl)
	}

	// Main names a set: the first try fails and is not repeated at once
	file.SubsRev, file.SubsURL, file.SubsAsk = "00aa11bb", "https://main.invalid/lb/v1/vod-subs/1", true
	h.SetCatalog([]File{file}, nil, true)
	waitFor(t, "not asked", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.subsRetry) == 1 })
	if got := h.SubsTaken(5); len(got) != 1 || got[0] != (SubsState{ID: j.ID}) { // Main hears that the home has none yet
		t.Fatalf("%+v", got)
	}
	// a mirror that is named a set the home does not have (Main does not do
	// that; a home may have lost it) serves the home's present playlist and
	// goes on keeping it: the home is not asked with every viewer
	mirror.SubsRev = file.SubsRev
	l.SetCatalog([]File{mirror}, nil, true)
	if pl := master(l, mirror); strings.Contains(pl, "#SUB") {
		t.Fatalf("%s", pl)
	}
	waitFor(t, "the mirror keeps no copy", func() bool { _, ok := l.store().Has(j.ID + "/" + masterName); return ok })
	asked0 := masters.Load()
	for range 5 {
		if pl := master(l, mirror); strings.Contains(pl, "#SUB") {
			t.Fatalf("%s", pl)
		}
	}
	if n := masters.Load() - asked0; n != 0 {
		t.Fatalf("the mirror asked the home %d times for a playlist it had", n)
	}
	l.mu.Lock()
	l.masterMissed = nil // the while is over
	l.mu.Unlock()
	fail.Store(false)
	h.mu.Lock()
	h.subsRetry = map[string]pinRetry{}
	h.mu.Unlock()
	h.kickSubs()
	waitFor(t, "not taken", func() bool { j, _ := h.Pipeline().Job(j.ID); return j.Output.SubsRev == "00aa11bb" })
	if a := asked(); len(a) != 2 || a[1] != file.SubsURL {
		t.Fatalf("%v", a)
	}
	if got := h.SubsTaken(5); len(got) != 1 || got[0] != (SubsState{ID: j.ID, Rev: "00aa11bb"}) {
		t.Fatalf("%+v", got)
	}
	file.SubsAsk = false // Main knows
	h.SetCatalog([]File{file}, nil, true)
	if got := h.SubsTaken(5); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	const name = "subs/a-0123456789abcdef-eng.vtt"
	if pl := master(h, file); !strings.Contains(pl, "#SUB "+name) {
		t.Fatalf("%s", pl)
	}
	if pl := master(l, mirror); !strings.Contains(pl, "#SUB "+name) { // not the one it kept
		t.Fatalf("mirror: %s", pl)
	}
	if resp, b := serve(t, l, mirror, name, 0, "s=abc", ""); resp.StatusCode != 200 || string(b) != vtt {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	// a new home copies the file's own subtitles only, and Main is told of those only
	rec := httptest.NewRecorder()
	h.ServeOrigin(rec, httptest.NewRequest(http.MethodGet, "/", nil), j.ID+"/"+SubsList)
	if strings.Contains(rec.Body.String(), "a-0123") {
		t.Fatalf("%s", rec.Body)
	}
	file.WantMedia = true
	h.SetCatalog([]File{file}, nil, true)
	if m := h.WantedMedia(5); len(m) != 1 || len(m[0].Probe.Of("subtitle")) != 0 {
		t.Fatalf("%+v", m)
	}

	// Main names none any more
	file.SubsRev, file.SubsURL, mirror.SubsRev = "", "", ""
	h.SetCatalog([]File{file}, nil, true)
	l.SetCatalog([]File{mirror}, nil, true)
	waitFor(t, "not removed", func() bool {
		j, _ := h.Pipeline().Job(j.ID)
		return j.Output.SubsRev == "" && len(j.Output.Subtitles) == 0
	})
	if pl := master(l, mirror); strings.Contains(pl, "#SUB") {
		t.Fatalf("mirror: %s", pl)
	}
	if _, err := os.Stat(filepath.Join(h.LibraryDir(), j.ID, filepath.FromSlash(name))); !os.IsNotExist(err) {
		t.Fatal("the file stayed")
	}
	if a := asked(); len(a) != 2 {
		t.Fatalf("%v", a)
	}
}
