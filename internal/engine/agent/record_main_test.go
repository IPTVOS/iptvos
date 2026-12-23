package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Main's channel list carries the recording settings (protocol 5): the
// recorder starts, takes a new retention without restarting the channel,
// stops when the settings go, and the report carries its state.
func TestRecordingFollowsMainsList(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 256, HLS: HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, nil)
	a.RecordTuning = recTuning()
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir(), Node: "n1"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.recordReport() == nil || a.recordReport().Disk != "ok" {
		t.Fatalf("report without channels: %+v", a.recordReport())
	}
	ch := uplink.Channel{ID: "c1", Num: 1, Sources: []uplink.Source{{URL: src.URL}}, Record: true, TimeshiftDays: 2, MinuteDelay: 5}
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	waitUntil(t, "recording", 10*time.Second, func() bool {
		arch := a.recr().archive("c1")
		if arch == nil {
			return false
		}
		_, _, ok := arch.Span()
		return ok
	})
	minute := recTuning().Minute.Milliseconds()
	if got := a.recr().archive("c1").Retention(); got != 2*24*60*minute {
		t.Fatalf("retention %d", got)
	}
	if a.recr().delayed("c1") == nil {
		t.Fatal("minute_delay not applied")
	}
	rep := a.recordReport()
	if len(rep.Channels) != 1 || rep.Channels[0].Channel != "c1" || rep.Channels[0].State != "recording" {
		t.Fatalf("report: %+v", rep)
	}
	a.mu.Lock()
	running := a.running["c1"]
	a.mu.Unlock()

	// a new retention and no delay: the same channel keeps running
	ch.TimeshiftDays, ch.MinuteDelay = 7, 0
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	if got := a.recr().archive("c1").Retention(); got != 7*24*60*minute {
		t.Fatalf("retention after the change %d", got)
	}
	if a.recr().delayed("c1") != nil {
		t.Fatal("minute_delay still on")
	}
	a.mu.Lock()
	same := a.running["c1"] == running
	a.mu.Unlock()
	if !same {
		t.Fatal("the channel restarted for a recording setting")
	}
	if c := a.recr().recorded("c1"); c == nil || c.stop == nil {
		t.Fatal("the recorder stopped")
	}

	// the settings go: the recording stops, the archive stays
	ch.Record, ch.TimeshiftDays = false, 0
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	if a.recr().recorded("c1") != nil {
		t.Fatal("still recorded")
	}
	if a.recr().store.Lookup("c1") == nil {
		t.Fatal("the archive was removed")
	}
	if rep := a.recordReport(); len(rep.Channels) != 0 {
		t.Fatalf("report after stop: %+v", rep)
	}

	// off and on again at once: the new recording waits for the old one
	// (no "error: busy" state)
	ch.Record, ch.TimeshiftDays = true, 1
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	ch.Record, ch.TimeshiftDays = false, 0
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	ch.Record, ch.TimeshiftDays = true, 1
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	waitUntil(t, "recording again", 10*time.Second, func() bool {
		c := a.recr().recorded("c1")
		if c == nil {
			return false
		}
		c.mu.Lock()
		st := c.state
		c.mu.Unlock()
		if len(st) >= 6 && st[:6] == "error:" {
			t.Fatalf("state after a quick off and on: %s", st)
		}
		return st == "recording"
	})

	// the Xtream PHP form goes to the path form
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	resp, _ := get(t, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		srv.URL+"/streaming/timeshift.php?username=u&password=p&stream=c1&start=2026-12-13:10-00&duration=30&s=abc")
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || loc != "/timeshift/u/p/30/2026-12-13:10-00/c1.ts?s=abc" {
		t.Fatalf("timeshift.php: %d %q", resp.StatusCode, loc)
	}
}

// Without a recording directory Main's channels are not recorded, and the
// report says why (Main raises the alarm); the agent keeps running.
func TestRecordingWithoutDirFromMain(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 256, HLS: HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, nil)
	a.RecordTuning = recTuning()
	a.ApplyChannels(fromUplink([]uplink.Channel{{ID: "c1", Num: 1, Sources: []uplink.Source{{URL: src.URL}}, Record: true, TimeshiftDays: 1}}))
	if err := a.StartRecording(RecordConfig{Node: "n1"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	rep := a.recordReport()
	if rep == nil || len(rep.Channels) != 1 || rep.Channels[0].State[:6] != "error:" || rep.Disk != "" {
		t.Fatalf("report: %+v", rep)
	}
	// a config file's channel still needs the directory
	rec := channel.Config{ID: "x", Sources: []source.Spec{{URL: src.URL}}}
	rec.Record, rec.TimeshiftDays = true, 1
	b := New(Config{Channels: []channel.Config{rec}}, channel.Timing{}, nil)
	defer b.Close()
	if err := b.StartRecording(RecordConfig{}); err == nil {
		t.Fatal("a config file's recorded channel without record.dir was accepted")
	}
}

func TestArchiveRanges(t *testing.T) {
	st := record.ArchiveStatus{First: 0, Last: 1000, Holes: []record.Hole{{From: 100, To: 110}, {From: 200, To: 400}, {From: 600, To: 700}}}
	got := archiveRanges(st, 60, 16)
	want := [][2]int64{{0, 200}, {400, 600}, {700, 1000}} // the 10 ms hole does not split
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%v, want %v", got, want)
	}
	if got := archiveRanges(st, 60, 2); fmt.Sprint(got) != fmt.Sprint([][2]int64{{0, 600}, {700, 1000}}) {
		t.Fatalf("capped: %v", got)
	}
}
