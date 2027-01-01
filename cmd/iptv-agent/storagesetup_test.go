package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
)

const gb = 1 << 30

func setupDirs(t *testing.T) (dir, state, vol string, disk vod.DiskFunc) {
	t.Helper()
	dir = t.TempDir()
	state = filepath.Join(dir, "agent")
	vol = filepath.Join(dir, "volume")
	for _, d := range []string{state, vol} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	disk = func(d string) (uint64, uint64, error) {
		if strings.HasPrefix(d, vol) || d == vol {
			return 900 * gb, 1000 * gb, nil
		}
		return 40 * gb, 100 * gb, nil
	}
	return
}

func TestStorageSetup(t *testing.T) {
	dir, state, vol, disk := setupDirs(t)
	conf := filepath.Join(dir, "agent.json")
	main := `{"listen": "127.0.0.1:8090", "channels": [], "main": {"state_dir": "` + state + `"}}`
	if err := os.WriteFile(conf, []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := storageSetup(conf, state, filepath.Join(vol, "iptvos-vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(vol, "iptvos-vod")
	rec := filepath.Join(vol, "iptvos-record")
	want := "changed\n" + root + "/library\n" + root + "/state\n" + root + "/cache\n" + root + "/watch/movies\n" + root + "/watch/series\n" + rec + "\n"
	if out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
	for _, d := range strings.Split(strings.TrimSpace(want), "\n")[1:] {
		if st, err := os.Lstat(d); err != nil || !st.IsDir() {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if st, _ := os.Stat(rec); st.Mode().Perm() != 0o750 {
		t.Fatalf("record dir mode %v", st.Mode())
	}
	if st, _ := os.Stat(conf); st.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", st.Mode())
	}
	b, _ := os.ReadFile(conf)
	if !strings.HasSuffix(string(b), main[1:]) {
		t.Fatalf("the rest of the file changed:\n%s", b)
	}
	// the agent reads it: VOD with a library, a cache of 10 % of the
	// volume, derivatives and Watch Folders; recordings beside it
	cfg, err := agent.LoadConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.VOD == nil || cfg.VOD.Library != root+"/library" || cfg.VOD.Cache == nil || cfg.VOD.Cache.Hot.MaxMB != 100<<10 || cfg.Listen != "127.0.0.1:8090" ||
		!cfg.VOD.Derivatives.HLS || !cfg.VOD.Derivatives.Subtitles || len(cfg.VOD.WatchFolders) != 2 || cfg.Record.Dir != rec {
		t.Fatalf("%+v %+v", cfg.VOD, cfg.Record)
	}
	if err := cfg.VOD.Validate(); err != nil {
		t.Fatal(err)
	}
	// again (an update): the same, nothing moves; a removed directory comes back
	os.RemoveAll(filepath.Join(root, "cache"))
	os.RemoveAll(rec)
	out.Reset()
	if err := storageSetup(conf, state, filepath.Join(state, "vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "same"+want[len("changed"):] {
		t.Fatalf("second run: %q", out.String())
	}
	if b2, _ := os.ReadFile(conf); string(b2) != string(b) {
		t.Fatalf("second run changed the config")
	}
	for _, d := range []string{filepath.Join(root, "cache"), rec} {
		if _, err := os.Stat(d); err != nil {
			t.Fatal(err)
		}
	}
}

// An install of #71 (the VOD library only) updated: derivatives, Watch
// Folders and the recording directory come in beside its library; the
// library, its files and the rest of the config stay.
func TestStorageSetupExisting(t *testing.T) {
	dir, state, vol, disk := setupDirs(t)
	root := filepath.Join(state, "vod") // the library went to the state disk then
	for _, d := range []string{"library/ab", "state", "cache"} {
		os.MkdirAll(filepath.Join(root, d), 0o750)
	}
	os.WriteFile(filepath.Join(root, "library/ab/vod.mp4"), []byte("movie"), 0o640)
	conf := filepath.Join(dir, "agent.json")
	old := `{"vod": {"cache":{"hot":{"dir":"` + root + `/cache","max_mb":4096}},"library":"` + root + `/library","state_dir":"` + root + `/state"}, "listen": "127.0.0.1:8090", "channels": [],
 "main": {"state_dir": "` + state + `", "play_listen": ":8444", "http_listen": "127.0.0.1:8446", "proxy_listen": "127.0.0.1:8447"}}
`
	os.WriteFile(conf, []byte(old), 0o600)
	var out bytes.Buffer
	// the volume has more room now: the library stays where it is all the same
	if err := storageSetup(conf, state, filepath.Join(vol, "iptvos-vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	rec := filepath.Join(state, "record")
	want := "changed\n" + root + "/library\n" + root + "/state\n" + root + "/cache\n" + root + "/watch/movies\n" + root + "/watch/series\n" + rec + "\n"
	if out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
	if b, err := os.ReadFile(filepath.Join(root, "library/ab/vod.mp4")); err != nil || string(b) != "movie" {
		t.Fatalf("library file: %q %v", b, err)
	}
	b, _ := os.ReadFile(conf)
	if i := strings.Index(old, `, "listen"`); !strings.HasSuffix(string(b), old[i:]) {
		t.Fatalf("the rest of the file changed:\n%s", b)
	}
	if st, _ := os.Stat(conf); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	cfg, err := agent.LoadConfig(conf)
	if err != nil || cfg.VOD.Cache.Hot.MaxMB != 4096 || cfg.Record.Dir != rec || cfg.Main.ProxyListen != "127.0.0.1:8447" {
		t.Fatalf("%v %+v", err, cfg)
	}
	if _, err := os.Stat(filepath.Join(vol, "iptvos-vod")); !os.IsNotExist(err) {
		t.Fatalf("made on the volume: %v", err)
	}
	// a config with all of it (also set by hand) is left alone
	hand := `{"record": {"dir": "` + filepath.Join(vol, "rec") + `"}, "vod": {"library": "` + vol + `/lib", "state_dir": "` + vol + `/st", "derivatives": {}, "watch_folders": []}}`
	os.WriteFile(conf, []byte(hand), 0o644)
	out.Reset()
	if err := storageSetup(conf, state, filepath.Join(state, "vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(conf); string(b) != hand || out.String() != "same\n"+vol+"/lib\n"+vol+"/st\n"+vol+"/rec\n" {
		t.Fatalf("by hand: %q\n%s", out.String(), b)
	}
}

func TestStorageSetupRefuses(t *testing.T) {
	dir, state, _, disk := setupDirs(t)
	var out bytes.Buffer
	// a link planted where the storage goes (in a directory the service user
	// may write to): refused, nothing followed, the config stays
	for _, planted := range []string{"vod", "record"} {
		st2 := filepath.Join(dir, "agent-"+planted)
		os.MkdirAll(st2, 0o750)
		serviceOwned(t, st2)
		target := filepath.Join(dir, "elsewhere-"+planted)
		os.MkdirAll(target, 0o750)
		if err := os.Symlink(target, filepath.Join(st2, planted)); err != nil {
			t.Fatal(err)
		}
		linked := filepath.Join(dir, "linked.json")
		os.WriteFile(linked, []byte(`{}`), 0o644)
		if err := storageSetup(linked, st2, filepath.Join(st2, "vod"), "", disk, &out); err == nil || !strings.Contains(err.Error(), "link") {
			t.Fatalf("a planted link at %s: %v", planted, err)
		}
		if ents, _ := os.ReadDir(target); len(ents) != 0 {
			t.Fatalf("made through the link: %v", ents)
		}
		if b, _ := os.ReadFile(linked); string(b) != `{}` {
			t.Fatalf("changed: %s", b)
		}
	}
	// a link between the root and a Watch Folder (watch -> elsewhere)
	st3 := filepath.Join(dir, "agent3")
	os.MkdirAll(filepath.Join(st3, "vod"), 0o750)
	serviceOwned(t, filepath.Join(st3, "vod"))
	target := filepath.Join(dir, "elsewhere-watch")
	os.MkdirAll(target, 0o750)
	os.Symlink(target, filepath.Join(st3, "vod", "watch"))
	linked := filepath.Join(dir, "linked3.json")
	os.WriteFile(linked, []byte(`{}`), 0o644)
	if err := storageSetup(linked, st3, filepath.Join(st3, "vod"), "", disk, &out); err == nil || !strings.Contains(err.Error(), "watch is a link") {
		t.Fatalf("a link on the way: %v", err)
	}
	if ents, _ := os.ReadDir(target); len(ents) != 0 {
		t.Fatalf("made through the link: %v", ents)
	}
	// a config the agent could not read is not touched
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"vod": 1`), 0o644)
	if err := storageSetup(bad, state, filepath.Join(state, "vod"), "", disk, &out); err == nil {
		t.Fatal("a broken config accepted")
	}
	if b, _ := os.ReadFile(bad); string(b) != `{"vod": 1` {
		t.Fatalf("changed: %s", b)
	}
	badRec := filepath.Join(dir, "badrec.json")
	os.WriteFile(badRec, []byte(`{"record": "x"}`), 0o644)
	if err := storageSetup(badRec, state, filepath.Join(state, "vod"), "", disk, &out); err == nil {
		t.Fatal("a broken record block accepted")
	}
	if b, _ := os.ReadFile(badRec); string(b) != `{"record": "x"}` {
		t.Fatalf("changed: %s", b)
	}
	// an unknown owner: an error, the config stays
	fresh := filepath.Join(dir, "fresh.json")
	os.WriteFile(fresh, []byte(`{}`), 0o644)
	if err := storageSetup(fresh, state, filepath.Join(state, "vod"), "no-such-user-iptvos", disk, &out); err == nil {
		t.Fatal("unknown owner accepted")
	}
	if b, _ := os.ReadFile(fresh); string(b) != `{}` {
		t.Fatalf("changed: %s", b)
	}
}

func TestSafeMkdir(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "a", "b", "c")
	if err := safeMkdir(d, -1, -1); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(d); err != nil || st.Mode().Perm() != 0o750 {
		t.Fatalf("%v %v", st, err)
	}
	if st, _ := os.Lstat(filepath.Join(dir, "a")); !st.IsDir() || st.Mode().Perm()&0o022 != 0 {
		t.Fatalf("parent mode %v", st.Mode())
	}
	if err := safeMkdir(d, -1, -1); err != nil { // there already
		t.Fatal(err)
	}
	// a file in the way, a link in a directory the test user owns
	os.WriteFile(filepath.Join(dir, "f"), nil, 0o644)
	if err := safeMkdir(filepath.Join(dir, "f", "x"), -1, -1); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("file: %v", err)
	}
	serviceOwned(t, dir)
	os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "l"))
	for _, p := range []string{filepath.Join(dir, "l"), filepath.Join(dir, "l", "new")} {
		if err := safeMkdir(p, -1, -1); err == nil || !strings.Contains(err.Error(), "link") {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "a", "new")); !os.IsNotExist(err) {
		t.Fatal("made through the link")
	}
	for _, p := range []string{"rel/x", "/", filepath.Join(dir, "a") + "/"} {
		if err := safeMkdir(p, -1, -1); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
}

// serviceOwned gives dir to another user when the test runs as root: a
// directory the service user may write to (as root it would be trusted).
func serviceOwned(t *testing.T, dir string) {
	t.Helper()
	if os.Getuid() == 0 {
		if err := os.Chown(dir, 65534, 65534); err != nil {
			t.Fatal(err)
		}
	}
}

// As root (the installers run it so): new directories go to the owner,
// their parents stay root's; a link in a directory root owns alone (an
// operator's) is followed.
func TestStorageSetupAsRoot(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	dir, state, vol, disk := setupDirs(t)
	os.Chown(state, 65534, 65534)
	data := filepath.Join(dir, "data")
	os.MkdirAll(data, 0o755)
	if err := os.Symlink(data, filepath.Join(vol, "srv")); err != nil { // root's own link
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "agent.json")
	os.WriteFile(conf, []byte(`{}`), 0o644)
	var out bytes.Buffer
	if err := storageSetup(conf, state, filepath.Join(vol, "srv", "iptvos-vod"), "nobody", disk, &out); err != nil {
		t.Fatal(err)
	}
	for d, uid := range map[string]uint32{
		filepath.Join(data, "iptvos-vod"):              0,
		filepath.Join(data, "iptvos-vod/watch"):        0,
		filepath.Join(data, "iptvos-vod/library"):      65534,
		filepath.Join(data, "iptvos-vod/watch/movies"): 65534,
		filepath.Join(data, "iptvos-record"):           65534,
	} {
		st, err := os.Lstat(d)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Sys().(*syscall.Stat_t).Uid; got != uid {
			t.Errorf("%s: uid %d, want %d", d, got, uid)
		}
	}
	if !strings.Contains(out.String(), filepath.Join(vol, "srv", "iptvos-record")) {
		t.Fatalf("%q", out.String())
	}
}

// Paths set by hand in another spelling stay writable (cleaned, not left
// out); a VOD node gets no recording directory; a path the unit file would
// misread is refused; root's umask does not lock the service out.
func TestStorageSetupHandSpelling(t *testing.T) {
	dir, state, vol, disk := setupDirs(t)
	conf := filepath.Join(dir, "agent.json")
	hand := `{"record": {"dir": "` + vol + `/rec/"}, "vod": {"library": "` + vol + `//lib", "state_dir": "` + vol + `/st/", "derivatives": {}, "watch_folders": []}}`
	os.WriteFile(conf, []byte(hand), 0o644)
	var out bytes.Buffer
	if err := storageSetup(conf, state, filepath.Join(state, "vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "same\n"+vol+"/lib\n"+vol+"/st\n"+vol+"/rec\n" {
		t.Fatalf("%q", out.String())
	}
	// a VOD node: no record block
	node := `{"vod": {"node": true}}`
	os.WriteFile(conf, []byte(node), 0o644)
	out.Reset()
	if err := storageSetup(conf, state, filepath.Join(state, "vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(conf); strings.Contains(string(b), `"record"`) || strings.Contains(out.String(), "record") {
		t.Fatalf("a VOD node got a recording directory: %s", b)
	}
	// a newline or a systemd specifier in a path: refused, the config stays
	for _, bad := range []string{`/x\n/etc`, `/x%h`} {
		in := `{"record": {"dir": "` + bad + `"}}`
		os.WriteFile(conf, []byte(in), 0o644)
		if err := storageSetup(conf, state, filepath.Join(state, "vod"), "", disk, &out); err == nil {
			t.Errorf("%s accepted", bad)
		}
		if b, _ := os.ReadFile(conf); string(b) != in {
			t.Errorf("changed: %s", b)
		}
	}
	// a restrictive umask: the parents made are 0755 all the same
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	os.WriteFile(conf, []byte(`{}`), 0o644)
	if err := storageSetup(conf, state, filepath.Join(vol, "iptvos-vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"iptvos-vod", "iptvos-vod/watch"} {
		if st, _ := os.Stat(filepath.Join(vol, d)); st.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v", d, st.Mode())
		}
	}
}

// An update while the library's disk is not mounted: its directories are not
// made on the mount point, but stay the service's to write.
func TestStorageSetupUnmounted(t *testing.T) {
	dir, state, vol, disk := setupDirs(t)
	root := filepath.Join(vol, "iptvos-vod")
	conf := filepath.Join(dir, "agent.json")
	os.WriteFile(conf, []byte(`{"main": {"state_dir": "`+state+`"}}`), 0o644)
	var first, second bytes.Buffer
	if err := storageSetup(conf, state, root, "", disk, &first); err != nil {
		t.Fatal(err)
	}
	// what the agent keeps of a library it has seen
	os.WriteFile(filepath.Join(state, "vod-library.json"), []byte(`{"library": "`+root+`/library", "id": "ab"}`), 0o640)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := storageSetup(conf, state, root, "", disk, &second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("made on the mount point: %v", err)
	}
	if second.String() != "same"+strings.TrimPrefix(first.String(), "changed") {
		t.Fatalf("output %q", second.String())
	}
}
