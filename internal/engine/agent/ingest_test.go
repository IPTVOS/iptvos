package agent

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

const testIngestKey = "0123456789abcdefghij"

func TestCheckIngest(t *testing.T) {
	enc, file := source.Spec{URL: source.IngestSRT}, source.Spec{URL: "http://192.0.2.1/a.ts"}
	set := &source.Ingest{Key: testIngestKey}
	for _, c := range []struct {
		name string
		cfg  channel.Config
		ok   bool
	}{
		{"an encoder and a backup", channel.Config{Sources: []source.Spec{enc, file}, Ingest: set}, true},
		{"on a server that is not its home", channel.Config{Sources: []source.Spec{enc, file}}, true},
		{"an encoder as a backup", channel.Config{Sources: []source.Spec{file, enc}}, false},
		{"a direct stream", channel.Config{Sources: []source.Spec{enc}, DirectStream: true, Ingest: set}, false},
		{"settings without an encoder", channel.Config{Sources: []source.Spec{file}, Ingest: set}, false},
		{"a short key", channel.Config{Sources: []source.Spec{enc}, Ingest: &source.Ingest{Key: "short"}}, false},
		{"a short passphrase", channel.Config{Sources: []source.Spec{enc}, Ingest: &source.Ingest{Key: testIngestKey, Passphrase: "short"}}, false},
		{"an address that is none", channel.Config{Sources: []source.Spec{enc}, Ingest: &source.Ingest{Key: testIngestKey, Allow: []string{"example"}}}, false},
	} {
		c.cfg.ID = "c1"
		if err := checkChannel(c.cfg); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// The port listens while a channel here takes an encoder; the report names
// the ports and the waiting channel. Until the encoder sends, and on a
// server that is not the channel's home, the backup plays.
func TestIngestChannel(t *testing.T) {
	srv := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(srv.Close)
	a := New(Config{Ingest: ingest.Config{SRTListen: "127.0.0.1:0", RTMPListen: "127.0.0.1:0"}}, channel.Timing{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(a.Close)
	if rep := a.ingestReport(); rep == nil || len(rep.Channels) != 0 || a.ingest.Addr(ingest.RTMP) != "" {
		t.Fatalf("without a channel: %+v, listening on %q", rep, a.ingest.Addr(ingest.RTMP))
	}
	home := channel.Config{ID: "c1", Num: 1, Ingest: &source.Ingest{Key: testIngestKey},
		Sources: []source.Spec{{URL: source.IngestRTMP}, {URL: srv.URL + "/live/line/pw/1.ts"}}}
	other := home
	other.ID, other.Num, other.Ingest = "c2", 2, nil
	if n := a.ApplyChannels([]channel.Config{home, other}); n != 2 {
		t.Fatalf("%d channels taken", n)
	}
	waitUntil(t, "the port", 5*time.Second, func() bool { return a.ingest.Addr(ingest.RTMP) != "" })
	if a.ingest.Addr(ingest.SRT) != "" {
		t.Error("the SRT port listens though no channel uses it")
	}
	c, err := net.Dial("tcp", a.ingest.Addr(ingest.RTMP))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	rep := a.ingestReport()
	if len(rep.Channels) != 1 || rep.Channels[0].Channel != "c1" || rep.Channels[0].Receiving {
		t.Errorf("the report: %+v", rep.Channels)
	}
	for _, cfg := range []channel.Config{home, other} {
		ch := channel.Start(context.Background(), cfg, channel.Timing{}, a.relayRunner(cfg.ID, source.NewReader()), nil)
		_, release, err := ch.Attach(context.Background(), 5*time.Second)
		if err != nil {
			t.Fatalf("%s: the backup does not play: %v", cfg.ID, err)
		}
		if st := ch.Status(); st.ActiveSource != 1 {
			t.Errorf("%s plays source %d", cfg.ID, st.ActiveSource)
		}
		release()
		ch.Stop()
	}
	// a new key is not another stream: the channel is not started again
	again := home
	again.Ingest = &source.Ingest{Key: "another-key-0123456789"}
	if !sameStream(home, again) {
		t.Error("a new key makes the channel another stream")
	}
	a.ApplyChannels(nil)
	waitUntil(t, "the port to close", 5*time.Second, func() bool { return a.ingest.Addr(ingest.RTMP) == "" })
}
