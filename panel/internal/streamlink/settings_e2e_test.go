package streamlink

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestChannelSettingsRoundTrip: a channel's settings of plan §8 (#102) go
// from the store into the channels message the stream servers get; Allow
// Recording off (and a direct channel) leaves no catch-up; a Direct Stream
// channel saved in the panel plays the source's bytes unchanged through a
// stream server, admitted with the line like any viewer.
func TestChannelSettingsRoundTrip(t *testing.T) {
	r := newRig(t)
	src := (&tstest.Gen{Base: 4_000_000}).Frames(1500)
	var backupHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		rc := http.NewResponseController(w)
		for i := 0; i < len(src); i += 20 * ts.PacketSize {
			if _, err := w.Write(src[i:min(i+20*ts.PacketSize, len(src))]); err != nil {
				return
			}
			_ = rc.Flush()
			time.Sleep(2 * time.Millisecond)
		}
		<-q.Context().Done()
	}))
	t.Cleanup(srv.Close)
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { backupHits.Add(1); http.NotFound(w, nil) }))
	t.Cleanup(backup.Close)

	slug := fmt.Sprintf("settings-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, 2) RETURNING id`,
		slug, srv.URL+"/live.ts").Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	if _, err := r.st.Pool().Exec(r.ctx, `INSERT INTO stream_sources (stream_id, source_url, sort_order) VALUES ($1, $2, 1)`, ch, backup.URL+"/b.ts"); err != nil {
		t.Fatal(err)
	}

	// the defaults of a channel never edited
	got, err := r.st.StreamByID(r.ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	if !got.EngineOptions.Equal(store.DefaultChannelOptions()) {
		t.Fatalf("defaults %+v", got.EngineOptions)
	}

	// every setting, Allow Recording off: the catch-up goes
	o := store.DefaultChannelOptions()
	o.NativeFrames, o.AllStreams, o.FPSThreshold, o.CustomSID, o.Probesize = true, true, 70, "2B66", 1_000_000
	o.AutoRestart, o.AutoRestartTime, o.LLOD, o.RestartOnEdit, o.AllowRecording = true, "05:30", "v3", true, false
	o.Transcode, o.Qualities, o.QualitiesReady = "720p", []string{"480p"}, true
	if got, err = r.st.UpdateStream(r.ctx, ch, store.StreamPatch{EngineOptions: &o}); err != nil {
		t.Fatal(err)
	}
	if !got.EngineOptions.Equal(o) || got.ArchiveDays != 0 {
		t.Fatalf("saved %+v, catch-up %d days", got.EngineOptions, got.ArchiveDays)
	}
	days := 3
	if got, _ = r.st.UpdateStream(r.ctx, ch, store.StreamPatch{ArchiveDays: &days}); got.ArchiveDays != 0 {
		t.Fatalf("catch-up of a channel that may not be recorded: %d days", got.ArchiveDays)
	}
	msg := r.message(ch)
	want := uplink.Channel{ID: msg.ID, Num: uint64(ch), Sources: msg.Sources, AllStreams: true, GenPTS: true, NativeFrames: true,
		Probesize: 1_000_000, FPSRestart: true, FPSThreshold: 70, AutoRestart: "05:30", LLOD: "v3", RestartOnEdit: true, Race: true, LeavePoor: true, Transcode: "720p", StartBuffer: -1,
		Qualities: []string{"480p"}, QualitiesReady: true}
	if fmt.Sprint(msg) != fmt.Sprint(want) || len(msg.Sources) != 2 {
		t.Fatalf("channels message\n%+v\nwant\n%+v", msg, want)
	}

	// the start buffer: automatic unless the panel's setting says otherwise,
	// and a channel's own setting before the panel's
	off, five, auto, odd := "off", "5", "auto", "4"
	if err := r.e.SetSettings(r.ctx, SettingsIn{StartBuffer: &off}); err != nil || r.e.GetSettings().StartBuffer != "off" {
		t.Fatalf("start buffer off: %v, %+v", err, r.e.GetSettings())
	}
	if msg = r.message(ch); msg.StartBuffer != 0 {
		t.Fatalf("the panel's setting is off, the channel gets %d", msg.StartBuffer)
	}
	o.StartBuffer = five
	if _, err = r.st.UpdateStream(r.ctx, ch, store.StreamPatch{EngineOptions: &o}); err != nil {
		t.Fatal(err)
	}
	if msg = r.message(ch); msg.StartBuffer != 5 {
		t.Fatalf("the channel's own 5 s: it gets %d", msg.StartBuffer)
	}
	if err := r.e.SetSettings(r.ctx, SettingsIn{StartBuffer: &odd}); !errors.Is(err, errBadSetting) {
		t.Fatalf("a start buffer that is not offered: %v", err)
	}
	if err := r.e.SetSettings(r.ctx, SettingsIn{StartBuffer: &auto}); err != nil {
		t.Fatal(err)
	}
	if msg = r.message(ch); msg.StartBuffer != 5 {
		t.Fatalf("the panel's setting changed the channel's own: %d", msg.StartBuffer)
	}

	// Direct Stream: the first source only, through a stream server, bytes untouched
	o = store.DefaultChannelOptions()
	o.DirectStream = true
	if _, err = r.st.UpdateStream(r.ctx, ch, store.StreamPatch{EngineOptions: &o}); err != nil {
		t.Fatal(err)
	}
	if msg = r.message(ch); !msg.DirectStream || len(msg.Sources) != 2 || msg.Record {
		t.Fatalf("direct stream message %+v", msg)
	}
	r.line("direct", "directpass", 1)
	l := r.addServer("settings-one")
	waitUntil(t, "connected", 10*time.Second, func() bool { return r.servers()[l.id].Connected })
	var code int
	var loc string
	waitUntil(t, "a viewer sent to the server", 10*time.Second, func() bool {
		code, loc = r.panelPlay("direct", "directpass", ch, "127.0.0.1")
		return code == http.StatusFound
	})
	resp, err := http.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	n := 2000 * ts.PacketSize
	out := make([]byte, n)
	if _, err := io.ReadFull(resp.Body, out); err != nil {
		t.Fatalf("%d: %v", resp.StatusCode, err)
	}
	if !bytes.Equal(out, src[:n]) {
		t.Fatal("the viewer did not get the source's bytes unchanged")
	}
	if backupHits.Load() != 0 {
		t.Fatal("a direct stream read its backup")
	}
}

// message is the channels message entry of stream ch as the engine builds it.
func (r *rig) message(ch int64) uplink.Channel {
	r.t.Helper()
	if err := r.e.Build(r.ctx); err != nil {
		r.t.Fatal(err)
	}
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	for _, c := range r.e.chans {
		if c.Num == uint64(ch) {
			return c
		}
	}
	r.t.Fatalf("channel %d not in the list", ch)
	return uplink.Channel{}
}
