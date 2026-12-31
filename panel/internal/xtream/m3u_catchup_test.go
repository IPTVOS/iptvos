package xtream

import (
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestM3UCatchup(t *testing.T) {
	s := store.Stream{StreamType: "live"}
	if a := m3uCatchup(s); a != "" {
		t.Errorf("without catch-up: %q", a)
	}
	s.ArchiveDays, s.EngineOptions.AllowRecording = 7, true
	if a := m3uCatchup(s); a != ` catchup="shift" catchup-days="7"` {
		t.Errorf("%q", a)
	}
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		q       string
		minutes int
	}{{"", 0}, {"?utc=x", 0}, {"?utc=0", 0}, {"?utc=" + ago(now, 30), 0}, {"?utc=" + ago(now, -3600), 0},
		{"?utc=" + ago(now, 3600) + "&lutc=" + ago(now, 0), 60}, {"?utc=" + ago(now, 3*86400), maxShiftMinutes}} {
		start, m, ok := shiftOf(httptest.NewRequest("GET", "/play/x/ts"+c.q, nil), now)
		if ok != (c.minutes > 0) || m != c.minutes || ok && !start.Before(now) {
			t.Errorf("%s: %v %d %v", c.q, start, m, ok)
		}
	}
	for p, hls := range map[string]bool{"/play/tok/m3u8": true, "/play/tok/ts": false, "/live/u/p/5.m3u8": true, "/live/u/p/5.ts": false} {
		if timeshiftHLS(httptest.NewRequest("GET", p, nil)) != hls {
			t.Errorf("%s: hls %v", p, !hls)
		}
	}
}

func ago(now time.Time, s int64) string { return strconv.FormatInt(now.Unix()-s, 10) }
