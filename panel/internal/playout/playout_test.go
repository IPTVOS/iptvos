package playout

import (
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
	got := Schedule(epoch, entries, from, from.Add(2*time.Minute), 0)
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
	got := Schedule(epoch, entries, from, from.Add(time.Minute), 1)
	if len(got) != 1 || got[0].Entry.ItemID != 1 || from.Sub(got[0].Start) != 45*time.Minute {
		t.Fatalf("unexpected %+v", got)
	}
}

func TestFallbackAndEmpty(t *testing.T) {
	e := store.PlayoutEntry{RuntimeMin: 42}
	if Duration(&e) != 42*time.Minute {
		t.Fatal("runtime fallback")
	}
	e = store.PlayoutEntry{DurationMS: -1}
	if Duration(&e) != fallbackDur {
		t.Fatal("unreadable file fallback")
	}
	if Schedule(time.Now(), []store.PlayoutEntry{{ItemID: 1}}, time.Now(), time.Now().Add(time.Hour), 0) != nil {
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

func TestEvaluate(t *testing.T) {
	mk := func() []store.PlayoutEntry {
		a, b, c, d, e := entry(1, 60_000), entry(2, 60_000), entry(3, 60_000), entry(4, 60_000), entry(5, 60_000)
		a.Media = media("h264", 1920, 1080, 8, "eng", "ger")
		b.Media = media("h264", 1920, 1080, 8, "ger")
		c.Media = media("h264", 1280, 720, 8, "eng")   // other resolution, no German
		d.Media = media("hevc", 1920, 1080, 10, "ger") // cannot be copied
		e.DurationMS = -1                              // unreadable
		return []store.PlayoutEntry{a, b, c, d, e}
	}
	ch := &store.PlayoutChannel{Mode: "copy", Height: 720, AudioLang: "ger"}
	es := mk()
	if enc := Evaluate(ch, es); enc != "copy" {
		t.Fatalf("copy mode gave %s", enc)
	}
	want := []string{"ok", "ok", "warn", "skip", "skip"}
	for i, e := range es {
		if e.Check.Status != want[i] {
			t.Errorf("entry %d: %s %v, want %s", i+1, e.Check.Status, e.Check.Reasons, want[i])
		}
	}
	if es[0].Check.AudioIndex != 1 || es[2].Check.AudioIndex != 0 {
		t.Errorf("audio tracks %d %d", es[0].Check.AudioIndex, es[2].Check.AudioIndex)
	}
	if n := len(Schedule(time.Unix(0, 0), es, time.Unix(0, 0), time.Unix(180, 0), 0)); n != 3 {
		t.Errorf("schedule should contain the 3 playable files, got %d", n)
	}
	ch.Mode = "auto"
	es = mk()
	if enc := Evaluate(ch, es); enc != "transcode:720" || es[3].Check.Status != "warn" {
		t.Fatalf("auto with an HEVC file: %s, hevc status %s", enc, es[3].Check.Status)
	}
}
