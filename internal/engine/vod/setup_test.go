package vod

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

const gb = 1 << 30

func TestParseMounts(t *testing.T) {
	in := `/dev/sda1 / ext4 rw,relatime 0 0
proc /proc proc rw,nosuid 0 0
/dev/sdb1 /mnt/HC_Volume_1 ext4 rw,discard 0 0
/dev/sdc1 /mnt/my\040disk xfs ro,relatime 0 0
short line
`
	got := ParseMounts(strings.NewReader(in))
	want := []Mount{{"/", "ext4", false}, {"/proc", "proc", false}, {"/mnt/HC_Volume_1", "ext4", false}, {"/mnt/my disk", "xfs", true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestDefaultRoot(t *testing.T) {
	const state = "/var/lib/iptvos/agent"
	disk := func(free map[string]uint64) DiskFunc {
		return func(dir string) (uint64, uint64, error) {
			if f, ok := free[dir]; ok {
				return f, 4 * f, nil
			}
			return 0, 0, errors.New("no such dir")
		}
	}
	root := Mount{"/", "ext4", false}
	cases := []struct {
		name   string
		mounts []Mount
		free   map[string]uint64
		want   string
	}{
		{"one disk", []Mount{root, {"/proc", "proc", false}}, map[string]uint64{"/": 50 * gb, state: 50 * gb}, state + "/vod"},
		{"a bigger volume", []Mount{root, {"/mnt/HC_Volume_1", "ext4", false}}, map[string]uint64{"/": 50 * gb, state: 50 * gb, "/mnt/HC_Volume_1": 900 * gb},
			"/mnt/HC_Volume_1/iptvos-vod"},
		{"a smaller volume", []Mount{root, {"/srv", "xfs", false}}, map[string]uint64{"/": 50 * gb, state: 50 * gb, "/srv": 10 * gb}, state + "/vod"},
		{"read-only, home, boot, tmpfs and Docker are no places", []Mount{root, {"/data", "ext4", true}, {"/home", "ext4", false},
			{"/boot", "ext4", false}, {"/srv/ram", "tmpfs", false}, {"/var/lib/docker", "ext4", false}},
			map[string]uint64{"/": 50 * gb, state: 50 * gb, "/data": 900 * gb, "/home": 900 * gb, "/boot": 900 * gb, "/srv/ram": 900 * gb, "/var/lib/docker": 900 * gb},
			state + "/vod"},
		{"/var/lib on its own disk", []Mount{root, {"/var/lib", "ext4", false}, {"/data", "ext4", false}},
			map[string]uint64{"/": 5 * gb, "/var/lib": 900 * gb, state: 900 * gb, "/data": 100 * gb}, state + "/vod"},
		{"a container (overlay root)", []Mount{{"/", "overlay", false}}, map[string]uint64{state: 50 * gb}, state + "/vod"},
		{"a path with a space is left out", []Mount{root, {"/mnt/my disk", "ext4", false}}, map[string]uint64{"/": 5 * gb, state: 5 * gb, "/mnt/my disk": 900 * gb}, state + "/vod"},
	}
	for _, c := range cases {
		if got := DefaultRoot(state, c.mounts, disk(c.free)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDefaultCacheMB(t *testing.T) {
	for _, c := range []struct {
		total uint64
		want  int64
	}{{20 * gb, 0}, {100 * gb, 10 << 10}, {80 << 40, 500 << 10}} {
		if got := DefaultCacheMB(c.total); got != c.want {
			t.Errorf("%d: %d, want %d", c.total, got, c.want)
		}
	}
}

func TestSetDefaults(t *testing.T) {
	// a fresh LB config: library, state dir, cache, derivatives and Watch
	// Folders come in, the rest stays
	conf := `{"listen": "127.0.0.1:8090", "channels": [], "workers": {"runtime_dir": "/run/iptvos-agent/workers"},
 "main": {"state_dir": "/var/lib/iptvos/agent", "play_listen": ":443", "http_listen": ":80"}}`
	out, changed, dirs, err := SetDefaults([]byte(conf), "/mnt/v/iptvos-vod", 10240)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	r := "/mnt/v/iptvos-vod"
	if want := []string{r + "/library", r + "/state", r + "/cache", r + "/watch/movies", r + "/watch/series"}; !reflect.DeepEqual(dirs, want) {
		t.Fatalf("dirs %v", dirs)
	}
	var got struct {
		Listen string          `json:"listen"`
		Main   json.RawMessage `json:"main"`
		VOD    Config          `json:"vod"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Listen != "127.0.0.1:8090" || !strings.Contains(string(got.Main), `":443"`) || got.VOD.Library != r+"/library" ||
		got.VOD.StateDir != r+"/state" || got.VOD.Cache == nil || got.VOD.Cache.Hot.MaxMB != 10240 {
		t.Fatalf("%s", out)
	}
	if got.VOD.Derivatives != DefaultDerivatives || !got.VOD.Derivatives.HLS || !got.VOD.Derivatives.Subtitles || !got.VOD.Derivatives.Poster || got.VOD.Derivatives.Trickplay {
		t.Fatalf("derivatives %+v", got.VOD.Derivatives)
	}
	if want := []ingest.Folder{{Path: r + "/watch/movies", Kind: "movie"}, {Path: r + "/watch/series", Kind: "series"}}; !reflect.DeepEqual(got.VOD.WatchFolders, want) {
		t.Fatalf("watch folders %+v", got.VOD.WatchFolders)
	}
	if err := got.VOD.Validate(); err != nil {
		t.Fatal(err)
	}
	if got.VOD.LayoutRoot() != r {
		t.Fatalf("layout root %q", got.VOD.LayoutRoot())
	}
	// the rest of the file is kept byte for byte (the host command edits "main" by its text)
	if !strings.HasPrefix(string(out), `{"vod": {`) || !strings.HasSuffix(string(out), conf[1:]) {
		t.Fatalf("not kept as it was:\n%s", out)
	}
	// again: nothing changes (an update keeps the library where it is)
	out2, changed, dirs2, err := SetDefaults(out, "/elsewhere", 1)
	if err != nil || changed || string(out2) != string(out) || !reflect.DeepEqual(dirs2, dirs) {
		t.Fatalf("second run: %v %v %v", changed, dirs2, err)
	}
	// an install of #71 (library, state, cache; nothing else): derivatives and
	// Watch Folders come in under its own root, the library stays where it is,
	// the rest of the file byte for byte
	old := `{"vod": {"library":"/data/iptvos-vod/library","state_dir":"/data/iptvos-vod/state","cache":{"hot":{"dir":"/data/iptvos-vod/cache","max_mb":9}}}, "listen": "x",
 "main": {"state_dir": "/s", "play_listen": "127.0.0.1:8445", "http_listen": "127.0.0.1:8446"}}`
	out, changed, dirs, err = SetDefaults([]byte(old), "/var/lib/iptvos/agent/vod", 10)
	if err != nil || !changed || !reflect.DeepEqual(dirs, []string{"/data/iptvos-vod/library", "/data/iptvos-vod/state", "/data/iptvos-vod/cache",
		"/data/iptvos-vod/watch/movies", "/data/iptvos-vod/watch/series"}) {
		t.Fatalf("#71 install: %v %v", dirs, err)
	}
	if i := strings.Index(old, `}}}, "listen"`); !strings.HasSuffix(string(out), old[i+3:]) {
		t.Fatalf("not kept as it was:\n%s", out)
	}
	got.VOD = Config{}
	if err := json.Unmarshal(out, &got); err != nil || got.VOD.Cache.Hot.MaxMB != 9 || got.VOD.Derivatives != DefaultDerivatives || len(got.VOD.WatchFolders) != 2 {
		t.Fatalf("#71 install: %s", out)
	}
	// a library set by hand is kept, with its own cache tiers reported; the
	// Watch Folders go under the default root
	hand := `{"vod": {"library": "/srv/lib", "state_dir": "/srv/state", "cache": {"hot": {"dir": "/ssd/c", "max_mb": 9}, "cold": {"dir": "/hdd/c", "max_mb": 99}}}}`
	out, changed, dirs, err = SetDefaults([]byte(hand), "/x", 10)
	if err != nil || !changed || !reflect.DeepEqual(dirs, []string{"/srv/lib", "/srv/state", "/ssd/c", "/hdd/c", "/x/watch/movies", "/x/watch/series"}) ||
		!strings.Contains(string(out), `"library":"/srv/lib"`) {
		t.Fatalf("by hand: %v %v %v", changed, dirs, err)
	}
	// switched off on purpose, or set by hand: left alone (a hand-set Watch
	// Folder is only read, not listed)
	off := `{"vod": {"library": "/srv/lib", "state_dir": "/srv/state", "derivatives": {}, "watch_folders": []}}`
	out, changed, dirs, err = SetDefaults([]byte(off), "/x", 10)
	if err != nil || changed || string(out) != off || !reflect.DeepEqual(dirs, []string{"/srv/lib", "/srv/state"}) {
		t.Fatalf("off: %v %v %v", changed, dirs, err)
	}
	own := `{"vod": {"library": "/r/library", "state_dir": "/r/state", "derivatives": {"hls": true}, "watch_folders": [{"path": "/ftp/in", "kind": "movie"}, {"path": "/r/watch/series/", "kind": "series"}]}}`
	_, changed, dirs, err = SetDefaults([]byte(own), "/x", 10)
	if err != nil || changed || !reflect.DeepEqual(dirs, []string{"/r/library", "/r/state", "/r/watch/series"}) {
		t.Fatalf("own: %v %v %v", changed, dirs, err)
	}
	// a cache-only block gets a library, its cache and other keys stay
	cacheOnly := `{"vod": {"cache": {"hot": {"dir": "/ssd/c", "max_mb": 9}}, "retry_after": 7}}`
	out, changed, dirs, err = SetDefaults([]byte(cacheOnly), "/r", 10)
	if err != nil || !changed || !reflect.DeepEqual(dirs, []string{"/r/library", "/r/state", "/ssd/c", "/r/watch/movies", "/r/watch/series"}) || !strings.Contains(string(out), `"retry_after":7`) {
		t.Fatalf("cache only: %s %v %v", out, dirs, err)
	}
	// no room for a cache: none
	empty, _, dirs, _ := SetDefaults([]byte(" { }\n"), "/r", 0)
	if !reflect.DeepEqual(dirs, []string{"/r/library", "/r/state", "/r/watch/movies", "/r/watch/series"}) || !json.Valid(empty) {
		t.Fatalf("no cache: %v %s", dirs, empty)
	}
	// vod: null is no VOD
	if _, changed, _, err := SetDefaults([]byte(`{"vod": null}`), "/r", 0); err != nil || !changed {
		t.Fatalf("null: %v %v", changed, err)
	}
	for _, bad := range []string{``, `[]`, `{"vod": 3}`, `null`, `{"vod": {"library": 3}}`} {
		if _, _, _, err := SetDefaults([]byte(bad), "/r", 0); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
