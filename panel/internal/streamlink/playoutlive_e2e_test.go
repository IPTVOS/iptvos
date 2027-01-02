package streamlink

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCustomChannelModes: a custom channel of a title the server prepared
// itself, with FFmpeg: on demand it runs with its viewer, Live without one,
// stopped not at all.
func TestCustomChannelModes(t *testing.T) {
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("needs " + p)
		}
	}
	r := newLiveRig(t, 1)
	dir := t.TempDir()
	film := filepath.Join(dir, "Harbour.Lights.2020.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "40", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", film).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	web := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(web.Close)
	pc := newPlayoutRig(r.rig, "pm", 0)
	lb := r.addVODServer("custom", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), VariantPrebuild: -1})
	var made VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": pc.lib, "url": web.URL + "/" + filepath.Base(film)}, &made); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(r.ctx, `DELETE FROM engine_vod_files WHERE id = $1`, made.ID) })
	waitUntil(t, "the title is ready", 60*time.Second, func() bool {
		f := r.vodFile(made.ID)
		if f.State == vodReady && f.ItemID != nil {
			pc.ids["film"] = *f.ItemID
		}
		return pc.ids["film"] != 0
	})
	pc.servers = []int{int(lb.id)}
	pc.save("film")
	r.e.Replan(r.ctx)
	mode := func(m string) {
		t.Helper()
		if res, err := r.st.SetRunMode(r.ctx, []int64{pc.ch}, m, nil, 0); err != nil || len(res.Changed) != 1 {
			t.Fatalf("%s: %+v %v", m, res, err)
		}
		r.e.Replan(r.ctx)
	}
	r.is("on demand, nobody watches", pc.ch, RunIdle, 20*time.Second)
	u := r.line("customline", "custom-pass", 1)
	code, loc := r.panelPlay(u.Username, "custom-pass", pc.ch, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("the viewer: %d", code)
	}
	v := r.play(loc, false)
	v.playing(t)
	r.is("on demand, somebody watches", pc.ch, RunRunning, 20*time.Second)
	v.leave()
	mode(store.RunStopped)
	r.is("stopped", pc.ch, RunStopped, 5*time.Second)
	if code, _ := r.panelPlay(u.Username, "custom-pass", pc.ch, "127.0.0.1"); code != http.StatusForbidden {
		t.Fatalf("a viewer of a stopped channel: %d", code)
	}
	waitUntil(t, "nothing runs", 20*time.Second, func() bool { return !r.readsOn(lb, pc.ch) })
	mode(store.RunLive)
	waitUntil(t, "Live without a viewer", 30*time.Second, func() bool { return r.readsOn(lb, pc.ch) })
	r.is("Live", pc.ch, RunRunning, 5*time.Second)
	list, err := r.st.ListPlayout(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.StreamID == pc.ch && c.RunMode != store.RunLive {
			t.Fatalf("the list says %q", c.RunMode)
		}
	}
}
