package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
)

// `iptv-agent status` (#186): the summary, one field, one channel, and the
// exit codes the iptvos command on a load balancer reads.
func TestStatusCmd(t *testing.T) {
	st := agent.StatusView{Viewers: 3, ChannelsRunning: 1,
		Link:     &agent.LinkView{State: "connected", Decision: "viewers with Main's tokens", Version: "2.0.9", MainVersion: "2.1.0", BridgeSeconds: 300},
		Channels: []agent.ChannelView{{ID: "c12", Running: true, Viewers: 3, Sources: []agent.SourceView{{Address: "http://src.example.com", Active: true}}}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status.json" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(st)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := runStatus(append([]string{"-addr", addr}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}
	code, out, _ := run()
	if code != 0 || !strings.Contains(out, "connected · panel 2.1.0 (this agent differs") || !strings.Contains(out, "Viewers:") {
		t.Fatalf("summary %d:\n%s", code, out)
	}
	if code, out, _ = run("-field", "link.main_version"); code != 0 || out != "2.1.0\n" {
		t.Fatalf("field: %d %q", code, out)
	}
	if code, out, _ = run("-channel", "12"); code != 0 || !strings.Contains(out, "running · 3 viewer(s)") || !strings.Contains(out, "source 1: playing") {
		t.Fatalf("channel: %d\n%s", code, out)
	}
	if code, _, _ = run("-channel", "99"); code != 4 {
		t.Fatalf("missing channel: %d", code)
	}
	if code, _, _ = run("-field", "nope"); code != 2 {
		t.Fatalf("unknown field: %d", code)
	}
	if _, out, _ = run(); strings.Contains(out, "Old process") {
		t.Fatalf("an old process without one:\n%s", out)
	}
	if code, out, _ = run("-field", "previous.pid"); code != 0 || out != "\n" {
		t.Fatalf("no old process: %d %q", code, out)
	}
	st.Previous = &agent.KeptView{PID: 4711, Viewers: 2}
	if code, out, _ = run("-field", "previous.pid"); code != 0 || out != "4711\n" {
		t.Fatalf("old process: %d %q", code, out)
	}
	if code, out, _ = run("-field", "previous.viewers"); code != 0 || out != "2\n" {
		t.Fatalf("its viewers: %d %q", code, out)
	}
	if _, out, _ = run(); !strings.Contains(out, "Old process") || !strings.Contains(out, "4711") {
		t.Fatalf("summary without the old process:\n%s", out)
	}
	var out2, errOut bytes.Buffer
	if code := runStatus([]string{"-addr", "127.0.0.1:1"}, &out2, &errOut); code != 3 {
		t.Fatalf("no agent: %d", code)
	}
}
