package playout

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func entry(id int64, ms int64) store.PlayoutEntry {
	f := id
	return store.PlayoutEntry{ItemID: id, FileID: &f, DurationMS: ms, Title: "t"}
}

func TestScheduleLoops(t *testing.T) {
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []store.PlayoutEntry{entry(1, 60_000), entry(2, 120_000), {ItemID: 9}, entry(3, 30_000)} // 3.5 min loop, item 9 has no file
	// 10 minutes in: 10 - 7 (two loops) = 3 min -> item 3 (starts at 3:00), then the loop restarts.
	from := epoch.Add(10 * time.Minute)
	got := Schedule(epoch, "", entries, from, from.Add(2*time.Minute), 0)
	if len(got) < 3 {
		t.Fatalf("got %d slots", len(got))
	}
	if got[0].Entry.ItemID != 3 || !got[0].Start.Equal(epoch.Add(10*time.Minute)) {
		t.Fatalf("first slot = item %d at %v", got[0].Entry.ItemID, got[0].Start.Sub(epoch))
	}
	if got[1].Entry.ItemID != 1 || !got[1].Start.Equal(epoch.Add(10*time.Minute+30*time.Second)) {
		t.Fatalf("second slot = item %d at %v", got[1].Entry.ItemID, got[1].Start.Sub(epoch))
	}
	if got[2].Entry.ItemID != 2 {
		t.Fatalf("third slot = item %d", got[2].Entry.ItemID)
	}
}

func TestScheduleMidProgramme(t *testing.T) {
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []store.PlayoutEntry{entry(1, 3_600_000), entry(2, 1_800_000)}
	from := epoch.Add(45 * time.Minute)
	got := Schedule(epoch, "", entries, from, from.Add(time.Minute), 1)
	if len(got) != 1 || got[0].Entry.ItemID != 1 || from.Sub(got[0].Start) != 45*time.Minute {
		t.Fatalf("unexpected %+v", got)
	}
}

func TestFallbackAndEmpty(t *testing.T) {
	e := store.PlayoutEntry{RuntimeMin: 42}
	if Duration(&e) != 42*time.Minute {
		t.Fatal("runtime fallback")
	}
	e = store.PlayoutEntry{}
	if Duration(&e) != fallbackDur {
		t.Fatal("nothing known: the fallback")
	}
	if Schedule(time.Now(), "", []store.PlayoutEntry{{ItemID: 1}}, time.Now(), time.Now().Add(time.Hour), 0) != nil {
		t.Fatal("no playable items must give no schedule")
	}
}

func media(codec string, w, h, depth int, langs ...string) *mediainfo.Info {
	m := &mediainfo.Info{DurationMS: 60_000, Video: &mediainfo.Video{Codec: codec, Width: w, Height: h, BitDepth: depth, Chroma: "4:2:0"}}
	for _, l := range langs {
		m.Audio = append(m.Audio, mediainfo.Audio{Codec: "aac", Lang: l})
	}
	return m
}

// TestEvaluate: the check says why a title does not play, and what to know
// about one that does. The servers copy the files and take their first audio
// track, so neither a codec nor a language asks for a transcode.
func TestEvaluate(t *testing.T) {
	a, b, c, d, e, f := entry(1, 60_000), entry(2, 60_000), entry(3, 60_000), entry(4, 60_000), entry(5, 60_000), entry(6, 60_000)
	a.Media = media("hevc", 1920, 1080, 8, "eng", "ger")
	b.Media = media("hevc", 1920, 1080, 10, "ger")
	c.Media = media("hevc", 1280, 720, 8)
	d.Media, d.Skip = media("h264", 1920, 1080, 8, "ger"), "codec"
	e.Skip = "other_server"
	es := []store.PlayoutEntry{a, b, c, d, e, f} // f: its server has not said what is in it
	Evaluate(es)
	want := []string{"ok []", "warn [profile]", "warn [resolution no_audio]", "skip [codec]", "skip [other_server]", "ok []"}
	for i, e := range es {
		if got := fmt.Sprint(e.Check.Status, " ", e.Check.Reasons); got != want[i] {
			t.Errorf("entry %d: %s, want %s", i+1, got, want[i])
		}
	}
	if es[0].Check.AudioIndex != 0 || es[2].Check.AudioIndex != -1 {
		t.Errorf("audio tracks %d %d", es[0].Check.AudioIndex, es[2].Check.AudioIndex)
	}
	if n := len(Schedule(time.Unix(0, 0), "", es, time.Unix(0, 0), time.Unix(240, 0), 0)); n != 4 {
		t.Errorf("the schedule has the 4 titles that play, got %d", n)
	}
	if s := Summarize(es); s.OK != 2 || s.Warn != 2 || s.Skip != 2 || s.Reasons["codec"] != 1 {
		t.Errorf("summary %+v", s)
	}
}
