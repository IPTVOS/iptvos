package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/admission"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestServeLiveAndMetrics(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 512, Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.URL}}}}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/live/demo.ts", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("status %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	buf := make([]byte, 200*ts.PacketSize)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ts.PID(buf) != ts.PIDPAT {
		t.Fatal("the stream does not start with the PAT")
	}
	if _, err := tstest.Check(buf, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}

	resp, err = http.Get(srv.URL + "/live/nope.ts")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("unknown channel: %d", resp.StatusCode)
	}

	resp, err = http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	m, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, want := range []string{`iptv_channel_up{channel="demo"} 1`, `iptv_channel_active_source{channel="demo"} 0`, "iptv_agent_channels_running 1"} {
		if !strings.Contains(string(m), want) {
			t.Errorf("metrics lack %q", want)
		}
	}
}

func TestAdmissionRefusal(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 1, MaxChannels: 5, Channels: []channel.Config{{ID: "x", Sources: []source.Spec{{URL: src.URL}}}}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/live/x.ts")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status %d: a 1 MB budget cannot take a channel", resp.StatusCode)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	os.WriteFile(good, []byte(`{"channels":[{"id":"a","sources":[{"url":"http://127.0.0.1:1/a.ts"}]}]}`), 0o600)
	c, err := LoadConfig(good)
	if err != nil || c.Listen != "127.0.0.1:8090" || c.BufferBudgetMB != int(admission.DefaultBudget()>>20) {
		t.Fatalf("%+v %v", c, err)
	}
	for name, body := range map[string]string{
		"dup":       `{"channels":[{"id":"a","sources":[{"url":"x"}]},{"id":"a","sources":[{"url":"y"}]}]}`,
		"nosources": `{"channels":[{"id":"a","sources":[]}]}`,
		"badid":     `{"channels":[{"id":"../a","sources":[{"url":"x"}]}]}`,
	} {
		p := filepath.Join(dir, name+".json")
		os.WriteFile(p, []byte(body), 0o600)
		if _, err := LoadConfig(p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// a VOD block that cannot work does not stop live: VOD reports it when it starts (#71)
	vodBad := filepath.Join(dir, "vodbad.json")
	os.WriteFile(vodBad, []byte(`{"vod":{"library":"relative/lib","state_dir":"/s"}}`), 0o600)
	if c, err := LoadConfig(vodBad); err != nil || c.VOD == nil || c.VOD.Validate() == nil {
		t.Fatalf("a bad VOD block: %+v %v", c.VOD, err)
	}
}
