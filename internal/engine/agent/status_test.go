package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestStatusShowsSourcesWithoutCredentials(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	a := New(Config{BufferBudgetMB: 512, Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{
		{URL: dead.URL + "/live/someuser/secretpass/1.ts"}, {URL: live.URL + "/x.ts"}}}}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/live/demo.ts")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 188*20)
	io.ReadFull(resp.Body, buf)
	resp.Body.Close()

	resp, err = http.Get(srv.URL + "/status.json")
	if err != nil {
		t.Fatal(err)
	}
	var v StatusView
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	ch := v.Channels[0]
	if !ch.Running || len(ch.Sources) != 2 || !ch.Sources[1].Active || !ch.Sources[0].BreakerOpen || ch.LastFailure == "" {
		t.Fatalf("channel view %+v", ch)
	}
	if v.ChannelsRunning != 1 {
		t.Fatalf("running %d", v.ChannelsRunning)
	}

	resp, err = http.Get(srv.URL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, leak := range []string{"someuser", "secretpass", "/live/"} {
		if strings.Contains(string(page), leak) {
			t.Fatalf("status page shows %q", leak)
		}
	}
	if !strings.Contains(string(page), "demo") || !strings.Contains(string(page), "breaker") {
		t.Fatal("status page lacks the channel or the breaker")
	}
}
