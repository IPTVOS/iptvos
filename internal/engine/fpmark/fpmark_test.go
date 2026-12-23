package fpmark

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

var testPanelKey = PanelKey([]byte("test secret, not a real key"))

func marker(lb uint32, line, ch uint64, at time.Time) *Marker {
	m := NewMarker(NewSigner(LBKey(testPanelKey, lb), lb), line, ch)
	m.Now = func() time.Time { return at }
	return m
}

func scan(t *testing.T, key []byte, b []byte, chunk int) Result {
	t.Helper()
	s := &Scanner{Key: key}
	for len(b) > 0 {
		n := min(chunk, len(b))
		s.Write(b[:n])
		b = b[n:]
	}
	return s.Close()
}

// checkTS: whole packets, continuity counters in order on every PID.
func checkTS(t *testing.T, b []byte) {
	t.Helper()
	if len(b)%ts.PacketSize != 0 {
		t.Fatalf("output is %d bytes, not whole packets", len(b))
	}
	last := map[uint16]int{}
	for i := 0; i < len(b); i += ts.PacketSize {
		p := b[i : i+ts.PacketSize]
		if p[0] != ts.SyncByte {
			t.Fatalf("packet %d: no sync byte", i/ts.PacketSize)
		}
		pid := ts.PID(p)
		cc := int(ts.CC(p))
		if prev, ok := last[pid]; ok && ts.HasPayload(p) && cc != (prev+1)&0x0F {
			t.Fatalf("packet %d pid %#x: cc %d after %d", i/ts.PacketSize, pid, cc, prev)
		}
		if ts.HasPayload(p) {
			last[pid] = cc
		}
	}
}

func TestTwoViewersGetTheirOwnMark(t *testing.T) {
	for _, vt := range []uint8{TypeH264, TypeH265} {
		g := &tstest.Gen{VideoType: vt, GOP: 25}
		src := g.Frames(250) // 10 s, a keyframe every second
		at := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
		a := marker(3, 1, 42, at).Append(nil, src)
		b := marker(3, 1<<40+7, 42, at).Append(nil, src)
		checkTS(t, a)
		checkTS(t, b)
		if bytes.Equal(a, b) {
			t.Fatal("two lines got the same bytes")
		}
		for name, out := range map[string][]byte{"a": a, "b": b} {
			r := scan(t, testPanelKey, out, 1000)
			if len(r.Groups) != 1 || !r.Groups[0].Valid || r.Invalid != 0 || !r.MPEGTS {
				t.Fatalf("type %#x viewer %s: %+v", vt, name, r)
			}
			want := uint64(1)
			if name == "b" {
				want = 1<<40 + 7
			}
			g := r.Groups[0]
			if g.Line != want || g.Channel != 42 || g.LB != 3 || !g.First.Equal(at) || g.Count != 10 {
				t.Fatalf("type %#x viewer %s: %+v", vt, name, g)
			}
		}
		// the mark is the only change: without the SEI the streams are equal
		if len(a) != len(src)+10*ts.PacketSize {
			t.Fatalf("type %#x: %d bytes out of %d in, want one packet more per keyframe", vt, len(a), len(src))
		}
	}
}

func TestEveryNSeconds(t *testing.T) {
	g := &tstest.Gen{GOP: 250} // one keyframe in 10 s
	m := marker(1, 5, 6, time.Unix(1_800_000_000, 0))
	m.Every = 2 * ts.ClockHz
	out := m.Append(nil, g.Frames(250))
	checkTS(t, out)
	if m.Inserted != 5 { // 0, 2, 4, 6, 8 s
		t.Fatalf("%d marks in 10 s with one keyframe and every 2 s, want 5", m.Inserted)
	}
	if r := scan(t, testPanelKey, out, 188); len(r.Groups) != 1 || r.Groups[0].Count != 5 {
		t.Fatalf("%+v", r)
	}
}

func TestForgeryAndOtherPanel(t *testing.T) {
	g := &tstest.Gen{}
	src := g.Frames(100)
	at := time.Unix(1_800_000_000, 0)
	good := marker(2, 77, 9, at).Append(nil, src)

	// a server signing in another server's name: its own key, lb 3 in the record
	forged := NewMarker(NewSigner(LBKey(testPanelKey, 2), 3), 78, 9)
	forged.Now = func() time.Time { return at }
	bad := forged.Append(nil, src)
	if r := scan(t, testPanelKey, bad, 4096); len(r.Groups) != 0 || r.Invalid != 4 {
		t.Fatalf("a record signed with another server's key: %+v", r)
	}

	// a record with the line changed (no key to sign it again)
	tampered := append([]byte(nil), good...)
	i := bytes.Index(tampered, UUID[:])
	tampered[i+len(UUID)+12] ^= 0x01 // a byte of the line
	r := scan(t, testPanelKey, tampered, 4096)
	if r.Invalid != 1 || len(r.Groups) != 1 || r.Groups[0].Count != 3 {
		t.Fatalf("one tampered record: %+v", r)
	}

	// another panel's key: nothing valid
	if r := scan(t, PanelKey([]byte("another panel")), good, 4096); len(r.Groups) != 0 || r.Invalid != 4 {
		t.Fatalf("another panel's key: %+v", r)
	}
	// without a key: listed, not verified
	if r := scan(t, nil, good, 4096); len(r.Groups) != 1 || r.Groups[0].Valid || r.Groups[0].Line != 77 {
		t.Fatalf("without a key: %+v", r)
	}
}

func TestRealCodecSamples(t *testing.T) {
	for _, f := range []string{"h264_aac.ts", "h265_mp2.ts"} {
		src, err := os.ReadFile("../tstest/testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		m := marker(1, 123456, 99, time.Unix(1_800_000_000, 0))
		out := m.Append(nil, src)
		checkTS(t, out)
		if m.Inserted == 0 {
			t.Fatalf("%s: no mark inserted", f)
		}
		r := scan(t, testPanelKey, out, 7)
		if len(r.Groups) != 1 || r.Groups[0].Line != 123456 || r.Groups[0].Count != int(m.Inserted) {
			t.Fatalf("%s: %d inserted, found %+v", f, m.Inserted, r)
		}
	}
}

func TestEmulationPrevention(t *testing.T) {
	// a record full of zeros: lb 0, line 0, channel 0, time 0
	s := NewSigner(LBKey(testPanelKey, 0), 0)
	var rec [RecordSize]byte
	s.Record(rec[:], 0, 0, time.Unix(0, 0))
	nal := appendSEI(nil, TypeH264, rec[:])
	body := nal[5:]
	for i := 2; i < len(body); i++ {
		if body[i-2] == 0 && body[i-1] == 0 && body[i] <= 3 && body[i] != 3 {
			t.Fatalf("start code emulation at %d: % x", i, body)
		}
	}
	got, ok := unescape(nil, body[2+len(UUID):], RecordSize)
	if !ok || !bytes.Equal(got, rec[:]) || !Verify(testPanelKey, got) {
		t.Fatalf("unescaped % x, want % x", got, rec)
	}
}

func TestPESLengthAndPassThrough(t *testing.T) {
	g := &tstest.Gen{}
	src := g.Frames(50)
	// set a PES_packet_length on every video PES start and check it grows
	type pes struct{ at, length int }
	var starts []pes
	for i := 0; i < len(src); i += ts.PacketSize {
		p := src[i : i+ts.PacketSize]
		if ts.PID(p) == 0x0101 && ts.PUSI(p) {
			pay := ts.Payload(p)
			pay[4], pay[5] = 0x12, 0x34
			starts = append(starts, pes{i, 0x1234})
		}
	}
	m := marker(1, 2, 3, time.Unix(1_800_000_000, 0))
	out := m.Append(nil, src)
	grown := 0
	for i := 0; i < len(out); i += ts.PacketSize {
		p := out[i : i+ts.PacketSize]
		if ts.PID(p) == 0x0101 && ts.PUSI(p) {
			pay := ts.Payload(p)
			if l := int(pay[4])<<8 | int(pay[5]); l != 0x1234 {
				grown++
				if l <= 0x1234 || l > 0x1234+100 {
					t.Fatalf("PES length %#x", l)
				}
			}
		}
	}
	if grown != int(m.Inserted) || grown != 2 {
		t.Fatalf("%d PES lengths grown, %d marks", grown, m.Inserted)
	}
	// no H.264/H.265: the stream passes unchanged
	g2 := &tstest.Gen{NoVideo: true}
	a := g2.Frames(50)
	if b := marker(1, 2, 3, time.Now()).Append(nil, a); !bytes.Equal(a, b) {
		t.Fatal("an audio-only stream was changed")
	}
}

// BenchmarkMarker is the cost per packet of a viewer's output with the mark
// and without (the copy every viewer's write makes anyway): the real H.264
// sample (low bit rate, a few packets per frame: the per-frame work weighs
// most) and a synthetic 4 Mbit/s stream (a keyframe every 2 s).
func BenchmarkMarker(b *testing.B) {
	sample, err := os.ReadFile("../tstest/testdata/h264_aac.ts")
	if err != nil {
		b.Fatal(err)
	}
	g := &tstest.Gen{GOP: 50, KeySize: 60000, FrameSize: 18000}
	for _, c := range []struct {
		name string
		src  []byte
	}{{"sample", sample[:len(sample)/ts.PacketSize*ts.PacketSize]}, {"4mbit", g.Frames(250)}} {
		src := c.src
		pkts := len(src) / ts.PacketSize
		dst := make([]byte, 0, 2*len(src))
		b.Run(c.name+"/without", func(b *testing.B) {
			b.SetBytes(ts.PacketSize)
			for i := 0; i < b.N; i += pkts {
				dst = append(dst[:0], src...)
			}
		})
		b.Run(c.name+"/with", func(b *testing.B) {
			m := NewMarker(NewSigner(LBKey(testPanelKey, 1), 1), 2, 3)
			b.SetBytes(ts.PacketSize)
			b.ReportAllocs()
			for i := 0; i < b.N; i += pkts {
				dst = m.Append(dst[:0], src)
			}
		})
	}
}

func TestFetchStreamAndHLS(t *testing.T) {
	g := &tstest.Gen{}
	at := time.Unix(1_800_000_000, 0)
	marked := marker(5, 31, 32, at).Append(nil, g.Frames(300))
	seg := len(marked) / 4 / ts.PacketSize * ts.PacketSize
	mux := http.NewServeMux()
	mux.HandleFunc("/live.ts", func(w http.ResponseWriter, _ *http.Request) { w.Write(marked) })
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nv/index.m3u8\n")
	})
	mux.HandleFunc("/v/index.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\n0.ts\n#EXTINF:3,\n1.ts\n#EXTINF:3,\n2.ts\n")
	})
	mux.HandleFunc("/v/{n}", func(w http.ResponseWriter, r *http.Request) {
		n := int(r.PathValue("n")[0] - '0')
		w.Write(marked[n*seg : (n+1)*seg])
	})
	mux.HandleFunc("/enc.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:3,\n0.ts\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, path := range []string{"/live.ts", "/master.m3u8"} {
		s := &Scanner{Key: testPanelKey}
		if err := Fetch(context.Background(), srv.Client(), srv.URL+path, 64<<20, s); err != nil {
			t.Fatal(path, err)
		}
		r := s.Close()
		if len(r.Groups) != 1 || r.Groups[0].Line != 31 || !r.Groups[0].Valid {
			t.Fatalf("%s: %+v", path, r)
		}
	}
	if err := Fetch(context.Background(), srv.Client(), srv.URL+"/enc.m3u8", 1<<20, &Scanner{}); err == nil {
		t.Fatal("an encrypted playlist was read")
	}
	if err := Fetch(context.Background(), srv.Client(), "file:///etc/passwd", 1<<20, &Scanner{}); err == nil {
		t.Fatal("a file URL was read")
	}
}
