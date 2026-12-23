package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePlaylist(t *testing.T) {
	p, ok := parsePlaylist("#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:100\n#EXTINF:4.0,\n100.ts\n#EXT-X-DISCONTINUITY\n#EXTINF:2.0,\n101.ts\n")
	if !ok || p.seq != 100 || p.segments != 2 || p.disc != 1 || p.target != 4 {
		t.Fatalf("got %+v %v", p, ok)
	}
	if _, ok := parsePlaylist("<html>"); ok {
		t.Fatal("not a playlist accepted")
	}
}

func TestPacketStats(t *testing.T) {
	dir := t.TempDir()
	csv := "video,1.000000,K__\naudio,1.000000,K__\nvideo,1.040000,___\naudio,1.021000,K__\nvideo,2.540000,___\nvideo,2.500000,___\nvideo,N/A,___\n"
	path := filepath.Join(dir, "ts-0.pkt.csv")
	if err := os.WriteFile(path, []byte(csv), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "ts-0.err.txt"), []byte("bad\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "ts-0.dur.txt"), []byte("1.5\n"), 0o644)
	r, err := readRecording(dir, "ts")
	if err != nil {
		t.Fatal(err)
	}
	if r.Parts != 1 || r.Video != 5 || r.Audio != 2 || r.Keyframes != 1 || r.Backwards != 1 || r.Errors != 1 || r.Duration != 1.5 {
		t.Fatalf("got %+v", r)
	}
	if r.MaxVideoGap < 1.49 || r.MaxVideoGap > 1.51 {
		t.Fatalf("video gap %v", r.MaxVideoGap)
	}
}

func TestClientSilence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ts.progress")
	lines := []string{
		"1000 EVENT connect 0",
		"2000 total_size=100",
		"3000 total_size=200",
		"9000 total_size=300", // 6 s without data
		"10000 total_size=300",
		"11000 EVENT exit 0 0",
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := readClient(path, 1000, 12000, 3000)
	if err != nil {
		t.Fatal(err)
	}
	if c.Connects != 1 || len(c.Exits) != 1 || len(c.DataTimes) != 3 {
		t.Fatalf("got %+v", c)
	}
	if len(c.Silences) != 1 || c.Silences[0].From != 3000 || c.Silences[0].To != 9000 {
		t.Fatalf("silences %+v", c.Silences)
	}
	if s := c.longestSilence(12000); s != 6 {
		t.Fatalf("longest %v", s)
	}
	if d, ok := c.dataAfter(3500); !ok || d != 5.5 {
		t.Fatalf("dataAfter %v %v", d, ok)
	}
}

func TestPlaylistStuck(t *testing.T) {
	ss := []Sample{
		{T: 0, PlSeq: 10, PlSegments: 6},
		{T: 1000, PlSeq: 10, PlSegments: 6},
		{T: 2000, PlSeq: -1},
		{T: 3000, PlSeq: 10, PlSegments: 6},
		{T: 4000, PlSeq: 11, PlSegments: 6},
		{T: 5000, PlSeq: 11, PlSegments: 6},
	}
	if got := playlistStuck(ss, 0, 5000); got != 3 {
		t.Fatalf("stuck %v", got)
	}
}

func TestTimelineIsXML(t *testing.T) {
	tl := timeline{Title: "a < b", Start: 0, Stop: 10000,
		Events:   []event{{T: 5000, Name: "pause"}},
		TS:       clientStats{Bytes: map[int64]int64{1: 1000}, Silences: []span{{From: 2000, To: 6000}}},
		Samples:  []Sample{{T: 0, Up: true, Active: "A"}, {T: 4000, Up: true, Slate: true}},
		EventTag: eventTags}
	d := xml.NewDecoder(strings.NewReader(tl.SVG()))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() == "EOF" {
				return
			}
			t.Fatal(err)
		}
	}
}

// TestAVSync: flashes (black ends again within 100 ms) pair with the
// nearest beep; the end of black at a switch to a picture that is never
// black is no flash; a flash without a beep within 200 ms is missing.
func TestAVSync(t *testing.T) {
	base := filepath.Join(t.TempDir(), "ts-0")
	flash := "tag:lavfi.black_start=1.52\ntag:lavfi.black_end=2.48\ntag:lavfi.black_start=2.52\ntag:lavfi.black_end=3.48\n" +
		"tag:lavfi.black_start=3.52\ntag:lavfi.black_end=4.48\ntag:lavfi.black_start=4.52\ntag:lavfi.black_end=5.30\n"
	if err := os.WriteFile(base+".flash.txt", []byte(flash), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+".beep.txt", []byte("2.5\n3.46,\n5.36\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, off, miss, ok := avSync(base)
	if !ok || m != 2 || miss != 1 || off < 0.019 || off > 0.021 {
		t.Fatalf("matched %d, largest %.3f, missing %d, ok %v", m, off, miss, ok)
	}
}
