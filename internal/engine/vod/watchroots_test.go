package vod

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// TestWatchRootsDefault: where the panel may name Watch Folders on a server
// whose config says nothing: the "watch" directory of a default layout, and
// nowhere on a library set by hand; `"watch_roots": []` is nowhere, and a
// list set by hand is that list.
func TestWatchRootsDefault(t *testing.T) {
	cfg, _ := layout(t)
	root := cfg.LayoutRoot()
	if root == "" {
		t.Fatal("the test's layout is not a default one")
	}
	watch := filepath.Join(root, "watch")
	media := t.TempDir()
	for _, d := range []string{filepath.Join(watch, "movies"), filepath.Join(media, "films")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	roots := func(cfg Config) []string {
		t.Helper()
		n := open(t, cfg)
		defer n.Close()
		return n.Watch().State().Roots
	}
	if got := roots(cfg); !reflect.DeepEqual(got, []string{watch}) {
		t.Fatalf("a default layout: %v, want %v", got, watch)
	}
	none := cfg
	none.WatchRoots = []string{}
	if got := roots(none); len(got) != 0 {
		t.Fatalf("watch_roots []: %v", got)
	}
	own := cfg
	own.WatchRoots = []string{media, cfg.Library, "/usr"} // the library and a system directory are never a root
	if got := roots(own); !reflect.DeepEqual(got, []string{media}) {
		t.Fatalf("watch_roots set: %v", got)
	}
	byHand := cfg
	byHand.StateDir = filepath.Join(t.TempDir(), "elsewhere") // no default layout any more
	if got := roots(byHand); len(got) != 0 {
		t.Fatalf("a library set by hand: %v", got)
	}

	// the panel's folder in the default root is taken; one in the library is not
	n := open(t, cfg)
	n.Watch().Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{
		{ID: 1, Path: filepath.Join(watch, "movies"), Kind: "movie"}, {ID: 2, Path: filepath.Join(cfg.Library, "x"), Kind: "movie"}}})
	refused := map[int64]string{}
	for _, f := range n.Watch().State().Folders {
		refused[f.ID] = f.Refused
	}
	if refused[1] != "" || refused[2] == "" {
		t.Fatalf("refused: %v", refused)
	}
	n.Close()

	// `"watch_folders": []`: this server has no Watch Folders, so the panel
	// gets no root by itself; with "watch_roots" it gets those
	off := cfg
	off.WatchFolders = []ingest.Folder{}
	if got := roots(off); len(got) != 0 {
		t.Fatalf("watch_folders []: %v", got)
	}
	off.WatchRoots = []string{media}
	if got := roots(off); !reflect.DeepEqual(got, []string{media}) {
		t.Fatalf("watch_folders [] with watch_roots: %v", got)
	}

	// the agent's state is the server's own, also when the whole layout is
	// inside it: a folder in it is refused, one in the layout's "watch" is not
	state := filepath.Dir(root)
	in := cfg
	in.KeepDir = state
	in.WatchRoots = []string{state, watch}
	for _, d := range []string{filepath.Join(state, "play"), filepath.Join(watch, "series")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	m := open(t, in)
	defer m.Close()
	if got := m.Watch().State().Roots; !reflect.DeepEqual(got, []string{watch}) {
		t.Fatalf("roots with the state above the layout: %v", got)
	}
	m.Watch().Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{
		{ID: 1, Path: filepath.Join(watch, "series"), Kind: "series"}, {ID: 2, Path: filepath.Join(state, "play"), Kind: "movie"},
		{ID: 3, Path: watch, Kind: "movie"}}})
	refused = map[int64]string{}
	for _, f := range m.Watch().State().Folders {
		refused[f.ID] = f.Refused
	}
	if refused[1] != "" || refused[2] == "" || refused[3] != uplink.VODWatchErrOverlap {
		t.Fatalf("refused with the state above the layout: %v", refused)
	}
}
