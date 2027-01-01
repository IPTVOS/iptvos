package source

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fmp4"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

var (
	avTracks = []tstest.MP4Track{
		{ID: 1, Video: true, Scale: 25, Entry: tstest.AVC1()},
		{ID: 2, Scale: 48000, Entry: tstest.MP4A(), DefDur: 1024, DefSize: 32}}
	avInit = tstest.InitMP4(avTracks...)
)

// pictures is n H.264 samples of one tick, the first a keyframe; each
// carries its number.
func pictures(first, n int) (out []tstest.MP4Sample) {
	for i := range n {
		typ := byte(0x41)
		if i == 0 {
			typ = 0x65
		}
		out = append(out, tstest.MP4Sample{Dur: 1, Data: tstest.NAL(append([]byte{typ, 0x88, byte(first + i)}, make([]byte, 400)...)...)})
	}
	return out
}

func sound(n int) (out []tstest.MP4Sample) {
	for range n {
		out = append(out, tstest.MP4Sample{Data: bytes.Repeat([]byte{0x21}, 32)})
	}
	return out
}

// avSeg is second i of a muxed fMP4 stream.
func avSeg(i int) []byte {
	a := uint64(i) * 48000 / 1024
	return tstest.FragmentMP4(
		tstest.MP4Run{ID: 1, DTS: uint64(i) * 25, Samples: pictures(i*25, 25)},
		tstest.MP4Run{ID: 2, DTS: a * 1024, Default: true, Samples: sound(int(uint64(i+1)*48000/1024 - a))})
}

func avSegs(n int) (segs []tstest.HLSSegment) {
	for i := range n {
		segs = append(segs, tstest.HLSSegment{Data: avSeg(i), Dur: 1, Init: avInit})
	}
	return segs
}

// pes is one PES packet of a muxed stream.
type pes struct {
	pid      uint16
	dts, pts int64
	es       []byte
}

// demux returns the PES packets of a stream in order of their start and
// checks the continuity counters.
func demux(t testing.TB, b []byte) (out []pes) {
	t.Helper()
	at := map[uint16]int{}
	cc := map[uint16]uint8{}
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if p[0] != ts.SyncByte {
			t.Fatal("packets not aligned")
		}
		pid := ts.PID(p)
		if last, ok := cc[pid]; ok && ts.HasPayload(p) && ts.CC(p) != (last+1)&0x0F {
			t.Fatalf("PID %#x: counter %d after %d", pid, ts.CC(p), last)
		}
		if ts.HasPayload(p) {
			cc[pid] = ts.CC(p)
		}
		if ts.PUSI(p) {
			if pts, dts, ok := ts.PESTimes(p); ok {
				at[pid] = len(out)
				out = append(out, pes{pid: pid, dts: dts, pts: pts, es: bytes.Clone(ts.PESData(p))})
			}
		} else if i, ok := at[pid]; ok && ts.HasPayload(p) {
			out[i].es = append(out[i].es, ts.Payload(p)...)
		}
	}
	return out
}

// remux runs segments through a converter of their own.
func remux(t testing.TB, init []byte, segs ...[]byte) (out []byte, err error) {
	t.Helper()
	m := newHLSRemux(context.Background(), 7, func(b []byte) bool { out = append(out, b...); PutBatch(b); return true })
	if init != nil {
		if err := m.setInit("x", init); err != nil {
			return nil, err
		}
	}
	for _, s := range segs {
		f := sniffSegment(s[:min(len(s), 16)], init != nil)
		if f == segTS {
			t.Fatal("taken for MPEG-TS")
		}
		if err := m.segment(f, bufio.NewReader(bytes.NewReader(s)), 0); err != nil {
			return out, err
		}
	}
	return out, nil
}

// TestRemuxMP4: access units with delimiter, parameter sets before the
// keyframe only, ADTS, times and the interleaving of the tracks.
func TestRemuxMP4(t *testing.T) {
	split := append(tstest.FragmentMP4(tstest.MP4Run{ID: 1, DTS: 50, Samples: pictures(50, 25)}), // one fragment per track
		tstest.FragmentMP4(tstest.MP4Run{ID: 2, DTS: 2 * 48000, Default: true, Samples: sound(46)})...)
	out, err := remux(t, avInit, avSeg(0), avSeg(1), split)
	if err != nil {
		t.Fatal(err)
	}
	var v, a int
	last := int64(-1)
	sps, pps := append([]byte{0, 0, 0, 1}, tstest.SPS...), append([]byte{0, 0, 0, 1}, tstest.PPS...)
	for _, p := range demux(t, out) {
		if ts.Diff(p.dts, last) < 0 && last >= 0 && !(v%25 == 0 && ts.Diff(last, p.dts) < 2*1920) { // (a segment's sound may run a little past its pictures)
			t.Fatalf("picture %d, frame %d: DTS %d after %d", v, a, p.dts, last)
		}
		last = p.dts
		if p.pid == 256 {
			want := append([]byte{0, 0, 0, 1, 9, 240}, nil...)
			typ := byte(0x41)
			if v%25 == 0 {
				want = append(append(want, sps...), pps...)
				typ = 0x65
			}
			want = append(want, 0, 0, 0, 1, typ, 0x88, byte(v))
			if p.dts != int64(v)*3600 || !bytes.HasPrefix(p.es, want) || len(p.es) != len(want)+400 {
				t.Fatalf("picture %d: dts %d, % x", v, p.dts, p.es[:min(len(p.es), 40)])
			}
			v++
		} else {
			if !bytes.HasPrefix(p.es, []byte{0xFF, 0xF1, 0x4C, 0x80, 0x04, 0xFF, 0xFC, 0x21}) || len(p.es) != 39 {
				t.Fatalf("frame %d: % x", a, p.es)
			}
			a++
		}
	}
	if v != 75 || a != 93+46 {
		t.Fatalf("%d pictures, %d audio frames", v, a)
	}
}

// TestRemuxNegativeOffsets: with signed composition offsets a picture can
// be shown before its decode time; the DTS go back for all of them, the
// PTS stay.
func TestRemuxNegativeOffsets(t *testing.T) {
	s := pictures(0, 8)
	for i, cts := range []int32{0, 2, -1, -1, 2, -1, -1, 0} {
		s[i].CTS = cts
	}
	// single-picture fragments: the offsets are not known from the first
	var seg []byte
	for i := range s {
		seg = append(seg, tstest.FragmentMP4(tstest.MP4Run{ID: 1, DTS: uint64(100 + i), Signed: true, Samples: s[i : i+1]})...)
	}
	out, err := remux(t, tstest.InitMP4(avTracks[0]), seg)
	if err != nil {
		t.Fatal(err)
	}
	ps := demux(t, out)
	if len(ps) != 8 {
		t.Fatalf("%d pictures", len(ps))
	}
	for i, p := range ps {
		if p.dts != int64(99+i)*3600 || p.pts != int64(100+i+int(s[i].CTS))*3600 || p.pts < p.dts {
			t.Errorf("picture %d: dts %d pts %d", i, p.dts/3600, p.pts/3600)
		}
	}
}

// TestRemuxRefusals: what cannot be read is dead and says why; damaged
// data is transient (asked for once more).
func TestRemuxRefusals(t *testing.T) {
	enc := tstest.MP4Track{ID: 1, Video: true, Scale: 25, Entry: tstest.VideoEntry("encv", tstest.Box("sinf", tstest.Box("schm", tstest.U32(0), []byte("cenc"), tstest.U32(1))))}
	opus := tstest.MP4Track{ID: 2, Scale: 48000, Entry: tstest.Box("Opus", make([]byte, 28))}
	for _, c := range []struct {
		name string
		init []byte
		seg  []byte
		kind Kind
		why  string
	}{
		{"encrypted", tstest.InitMP4(enc, avTracks[1]), nil, KindDead, `scheme "cenc"`},
		{"opus", tstest.InitMP4(avTracks[0], opus), nil, KindDead, `"Opus"`},
		{"no map", nil, avSeg(0), KindDead, "EXT-X-MAP"},
		{"cut short", avInit, avSeg(0)[:3000], KindTransient, "middle"},
		{"half an init", avInit[:200], nil, KindTransient, "moov"},
		{"a 4 GB fragment", avInit, append(tstest.U32(0xFFFFFFF0), "moof"...), KindTransient, "moof"},
		{"huge samples", tstest.InitMP4(tstest.MP4Track{ID: 1, Video: true, Scale: 1, Entry: tstest.AVC1(), DefSize: 1 << 30}),
			tstest.FragmentMP4(tstest.MP4Run{ID: 1, Default: true, Samples: pictures(0, 3)}), KindTransient, "fragment of"},
		{"no frames", nil, append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), make([]byte, 100)...), KindTransient, "no audio frames"},
	} {
		segs := [][]byte{}
		if c.seg != nil {
			segs = append(segs, c.seg)
		}
		_, err := remux(t, c.init, segs...)
		if KindOf(err) != c.kind || !strings.Contains(fmt.Sprint(err), c.why) {
			t.Errorf("%s: %v, want %v with %q", c.name, err, c.kind, c.why)
		}
	}
	// a track of subtitles beside the picture is left out
	text := tstest.MP4Track{ID: 9, Scale: 1000, Entry: tstest.Box("wvtt")}
	init := bytes.Replace(tstest.InitMP4(avTracks[0], text), []byte("soun"), []byte("text"), 1)
	if out, err := remux(t, init, avSeg(0)); err != nil || len(demux(t, out)) != 25 {
		t.Errorf("with a subtitle track: %v", err)
	}
}

func adtsFrame(n int) []byte {
	b := append([]byte{0xFF, 0xF1, 0x4C, 0x80, byte(n >> 3), byte(n<<5) | 0x1F, 0xFC}, make([]byte, n-7)...)
	return b
}

func id3(at int64, more ...byte) []byte {
	priv := append([]byte("com.apple.streaming.transportStreamTimestamp\x00"), binary.BigEndian.AppendUint64(nil, uint64(at))...)
	f := append([]byte("TXXX\x00\x00\x00\x02\x00\x00\x00xPRIV\x00\x00\x00"), byte(len(priv)), 0, 0)
	f = append(append(f, priv...), more...)
	return append([]byte("ID3\x04\x00\x00\x00\x00\x00"), append([]byte{byte(len(f))}, f...)...)
}

// TestRemuxPacked: the timestamp of the ID3 tag, rounded ones taken for
// where the last segment ended, a real step followed, and the 33-bit wrap.
func TestRemuxPacked(t *testing.T) {
	ten := bytes.Repeat(adtsFrame(100), 10)
	seg := func(tag []byte) []byte { return append(tag, ten...) }
	const f = 1920 // 1024 samples at 48 kHz
	start := int64(1<<33 - 5*f)
	out, err := remux(t, nil, seg(id3(start)),
		seg(id3((start+10*f+700)&ts.TimeMask, make([]byte, 10)...)), // rounded, with padding
		append(append([]byte(nil), ten...), 0xFF, 0xF1),             // no timestamp, a cut frame at the end
		seg(id3(ts.Add(start, 50*f))))
	if err != nil {
		t.Fatal(err)
	}
	ps := demux(t, out)
	if len(ps) != 40 {
		t.Fatalf("%d frames", len(ps))
	}
	for i, p := range ps {
		want := int64(i)
		if i >= 30 {
			want += 20
		}
		if p.pts != ts.Add(start, want*f) || len(p.es) != 100 {
			t.Fatalf("frame %d at %d, want %d", i, p.pts, ts.Add(start, want*f))
		}
	}
}

func TestParseAudioFrame(t *testing.T) {
	for _, c := range []struct {
		name                string
		b                   []byte
		size, samples, rate int
	}{
		{"adts", adtsFrame(300), 300, 1024, 48000},
		{"mp3 128k 44100", []byte{0xFF, 0xFB, 0x90, 0, 0, 0, 0, 0, 0, 0}, 417, 1152, 44100},
		{"ac-3 192k", []byte{0x0B, 0x77, 0, 0, 0x14, 0x40, 0x43, 0, 0, 0}, 768, 1536, 48000},
		{"e-ac-3", []byte{0x0B, 0x77, 0x01, 0x7F, 0x34, 0x87, 0, 0, 0, 0}, 768, 1536, 48000},
	} {
		f, ok := parseAudioFrame(c.b)
		if !ok || f.size != c.size || f.samples != c.samples || f.rate != c.rate {
			t.Errorf("%s: %+v %v", c.name, f, ok)
		}
	}
	if _, ok := parseAudioFrame([]byte("<html><body>")); ok {
		t.Error("HTML is no audio")
	}
}

// TestHLSFormatChanges: a track that goes from fMP4 to packed audio and back
// without a discontinuity plays all of it.
func TestHLSFormatChanges(t *testing.T) {
	t.Parallel()
	init := tstest.InitMP4(avTracks[1])
	mp4 := func(i int) []byte {
		return tstest.FragmentMP4(tstest.MP4Run{ID: 2, DTS: uint64(i) * 46 * 1024, Default: true, Samples: sound(46)})
	}
	h := &tstest.HLS{Ended: true, Target: 1, Segs: []tstest.HLSSegment{{Data: mp4(0), Dur: 1, Init: init},
		{Data: append(id3(46*1920), bytes.Repeat(adtsFrame(64), 46)...), Dur: 1, Init: init}, {Data: mp4(2), Dur: 1, Init: init}}}
	data, _, err := liveHLS(t, h, "/live/index.m3u8", 8*time.Second)
	if n := len(demux(t, data)); !strings.Contains(fmt.Sprint(err), "ENDLIST") || n != 3*46 {
		t.Fatalf("%v, %d frames", err, n)
	}
}

// liveHLS runs a handler for d and returns the output and how it ended.
func liveHLS(t *testing.T, h http.Handler, path string, d time.Duration) ([]byte, int, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	bs, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + path}, d, 2500*time.Millisecond)
	data, joints := joined(bs)
	return data, joints, err
}

// TestHLSMP4Live: fMP4 through the whole reader: paced, one joint at a
// discontinuity with a rewritten initialization section, a timeline that
// starts at 0 clear of the 33-bit wrap, AES-128 segments.
func TestHLSMP4Live(t *testing.T) {
	t.Parallel()
	segs := append(avSegs(5), avSegs(20)...)
	for i := 5; i < len(segs); i++ {
		segs[i].Init = append(bytes.Clone(avInit), tstest.Box("free", []byte("2"))...)
	}
	segs[5].Disc = true
	h := &tstest.HLS{Segs: segs, Window: 5, Initial: 3, Target: 1, Start: time.Now(), Key: bytes.Repeat([]byte{3}, 16)}
	data, joints, err := liveHLS(t, h, "/live/index.m3u8", 5*time.Second)
	if KindOf(err) != KindStopped || joints != 1 {
		t.Fatalf("ended %v, %d joints", err, joints)
	}
	if h.Hits("/live/init/0.mp4") != 1 || h.Hits("/live/init/5.mp4") != 1 {
		t.Fatalf("the initialization sections were asked for %d and %d times", h.Hits("/live/init/0.mp4"), h.Hits("/live/init/5.mp4"))
	}
	n, pictures := 0, 0
	for i := 0; i < len(data); i += ts.PacketSize {
		if p := data[i : i+ts.PacketSize]; ts.PID(p) == 256 && ts.PUSI(p) {
			pictures++
		}
		if pcr, ok := ts.PCR(data[i : i+ts.PacketSize]); ok {
			if pcr < 9*ts.ClockHz || pcr > 20*ts.ClockHz {
				t.Fatalf("PCR %d", pcr)
			}
			n++
		}
	}
	if n < 60 || pictures < 5*25 || pictures > 9*25 { // three segments behind the edge, two seconds of lead
		t.Fatalf("%d PCRs, %d pictures in 5 s", n, pictures)
	}
}

// TestHLSMP4ByteRanges: one file with the initialization section and every
// segment (EXT-X-MAP and EXT-X-BYTERANGE), from a server that knows ranges
// and from one that does not.
func TestHLSMP4ByteRanges(t *testing.T) {
	t.Parallel()
	file := bytes.Clone(avInit)
	pl := fmt.Sprintf("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MAP:URI=\"all.mp4\",BYTERANGE=\"%d@0\"\n", len(avInit))
	for i := range 2 {
		s := avSeg(i)
		pl += fmt.Sprintf("#EXTINF:1,\n#EXT-X-BYTERANGE:%d@%d\nall.mp4\n", len(s), len(file))
		file = append(file, s...)
	}
	pl += "#EXT-X-ENDLIST\n"
	for _, ranges := range []bool{true, false} {
		data, _, err := liveHLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".m3u8") {
				io.WriteString(w, pl)
			} else if ranges {
				http.ServeContent(w, r, "all.mp4", time.Time{}, bytes.NewReader(file))
			} else {
				w.Write(file)
			}
		}), "/x.m3u8", 8*time.Second)
		if n := len(demux(t, data)); KindOf(err) != KindTransient || !strings.Contains(err.Error(), "ENDLIST") || n != 50+93 {
			t.Errorf("ranges %v: %v, %d frames", ranges, err, n)
		}
	}
}

// TestHLSMP4EncryptedMap: an initialization section encrypted like its
// segments, with the IV of the tag.
func TestHLSMP4EncryptedMap(t *testing.T) {
	t.Parallel()
	key, iv := bytes.Repeat([]byte{7}, 16), make([]byte, 16)
	iv[15] = 9
	data, _, err := liveHLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\",IV=0x09\n#EXT-X-MAP:URI=\"i\"\n#EXTINF:1,\ns\n#EXT-X-ENDLIST\n")
		case "/k":
			w.Write(key)
		case "/i":
			w.Write(tstest.EncryptCBC(key, iv, avInit))
		case "/s":
			w.Write(tstest.EncryptCBC(key, iv, avSeg(0)))
		}
	}), "/x.m3u8", 6*time.Second)
	if n := len(demux(t, data)); !strings.Contains(fmt.Sprint(err), "ENDLIST") || n != 25+46 {
		t.Fatalf("%v, %d frames", err, n)
	}
}

// TestHLSMP4Retry: a segment whose download breaks off before anything of
// it went out is asked for once more; nothing is missing or twice.
func TestHLSMP4Retry(t *testing.T) {
	t.Parallel()
	h := &tstest.HLS{Segs: avSegs(3), Ended: true, Target: 1}
	var broke atomic.Bool
	data, _, err := liveHLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/live/seg/1.ts" && !broke.Swap(true) {
			w.Header().Set("Content-Length", fmt.Sprint(len(h.Segs[1].Data)))
			w.Write(h.Segs[1].Data[:5000])
			return
		}
		h.ServeHTTP(w, r)
	}), "/live/index.m3u8", 8*time.Second)
	if n := len(demux(t, data)); !strings.Contains(fmt.Sprint(err), "ENDLIST") || n != 75+140 {
		t.Fatalf("%v, %d frames", err, n)
	}
}

// TestHLSMixedRenditions: an MPEG-TS video with a packed AAC rendition: the
// audio's times stay and its PID carries no PCR. Without timestamps the
// audio starts where the playlists put it.
func TestHLSMixedRenditions(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{Base: 100 * ts.ClockHz}
	video := g.Frames(75)
	frames := bytes.Repeat(adtsFrame(64), 150)
	for _, c := range []struct {
		name  string
		audio []byte
		lead  time.Duration // the audio's playlist starts this much earlier
	}{{"timestamp", append(id3(100*ts.ClockHz), frames...), 0}, {"none", frames, 0}} {
		data, _, err := liveHLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/m.m3u8":
				io.WriteString(w, "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"x\",URI=\"a.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=1,AUDIO=\"a\"\nv.m3u8\n")
			case "/v.m3u8", "/a.m3u8":
				fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\n%s.seg\n#EXT-X-ENDLIST\n", r.URL.Path[1:2])
			case "/v.seg":
				w.Write(video)
			case "/a.seg":
				w.Write(c.audio)
			}
		}), "/m.m3u8", 8*time.Second)
		if !strings.Contains(fmt.Sprint(err), "ENDLIST") {
			t.Fatalf("%s: %v", c.name, err)
		}
		n := 0
		var v0 int64 = -1
		for _, p := range demux(t, data) {
			if v0 < 0 {
				v0 = p.pts
			}
			if bytes.HasPrefix(p.es, []byte{0xFF, 0xF1, 0x4C, 0x80, 8}) {
				from := int64(100 * ts.ClockHz)
				if c.name == "none" {
					from = v0
				}
				if d := ts.Diff(p.pts, from); d%1920 != 0 || d < 0 || d > 3*ts.ClockHz {
					t.Fatalf("%s: audio frame at %d, the video starts at %d", c.name, p.pts, v0)
				}
				n++
			}
		}
		if n < 130 {
			t.Fatalf("%s: %d audio frames", c.name, n)
		}
	}
}

func TestAudioLead(t *testing.T) {
	pl := func(seq int64, durs ...int) *hlsMedia {
		m := &hlsMedia{seq: seq}
		for i, d := range durs {
			m.segs = append(m.segs, hlsSegment{seq: seq + int64(i), dur: time.Duration(d) * time.Second})
		}
		return m
	}
	v, a := pl(10, 2, 2, 2, 2), pl(10, 2, 2, 2, 2, 2) // the audio's playlist is one segment ahead
	if d := audioLead(v, a, 4*time.Second, a.segs[1:]); d != -2*time.Second {
		t.Errorf("the same numbers: %v", d)
	}
	a.seq = 500
	if d := audioLead(v, a, 4*time.Second, a.segs[2:]); d != -2*time.Second {
		t.Errorf("other numbers, from the edges: %v", d)
	}
}

// FuzzRemux: no segment makes the converter panic or write a broken packet
// stream.
func FuzzRemux(f *testing.F) {
	f.Add(avInit, avSeg(0))
	f.Add([]byte{}, append(append([]byte{}, avInit...), avSeg(1)...))
	f.Add([]byte{}, append(id3(5), bytes.Repeat(adtsFrame(40), 3)...))
	f.Add([]byte{}, append([]byte{0x0B, 0x77, 0x01, 0x04, 0x34, 0x87}, make([]byte, 20)...))
	f.Fuzz(func(t *testing.T, init, seg []byte) {
		var out []byte
		m := newHLSRemux(context.Background(), 7, func(b []byte) bool { out = append(out, b...); PutBatch(b); return true })
		if len(init) > 0 {
			_ = m.setInit("x", init)
		}
		for range 2 {
			format := sniffSegment(seg[:min(len(seg), 16)], len(init) > 0)
			if format != segTS {
				_ = m.segment(format, bufio.NewReader(bytes.NewReader(seg)), 0)
			}
		}
		if len(out)%ts.PacketSize != 0 {
			t.Fatalf("%d bytes", len(out))
		}
		for i := 0; i < len(out); i += ts.PacketSize {
			if out[i] != ts.SyncByte {
				t.Fatal("packets not aligned")
			}
		}
	})
}

// BenchmarkRemuxMP4: one second of 25 pictures of 40 kB (8 Mbit/s).
func BenchmarkRemuxMP4(b *testing.B) {
	s := pictures(0, 25)
	for i := range s {
		s[i].Data = tstest.NAL(append([]byte{s[i].Data[4]}, make([]byte, 40_000)...)...)
	}
	seg := tstest.FragmentMP4(tstest.MP4Run{ID: 1, Samples: s})
	m := newHLSRemux(context.Background(), 7, func(p []byte) bool { PutBatch(p); return true })
	if err := m.setInit("x", avInit); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(seg)))
	b.ReportAllocs()
	for b.Loop() {
		if err := m.segment(segMP4, bufio.NewReader(bytes.NewReader(seg)), 0); err != nil {
			b.Fatal(err)
		}
	}
}

// Fragments with one tiny sample and nothing for the other track wait until
// the segment ends: of each only the sample is kept, and many samples count
// by what they take, not by their bytes.
func TestRemuxMemoryBound(t *testing.T) {
	m := newHLSRemux(context.Background(), 7, func(b []byte) bool { PutBatch(b); return true })
	if err := m.setInit("k", avInit); err != nil {
		t.Fatal(err)
	}
	audio := m.tracks[len(m.tracks)-1]
	entry, err := audio.src.Usable()
	if err != nil {
		t.Fatal(err)
	}
	add := func(size, samples int) {
		t.Helper()
		run := fmp4.Run{Track: audio.src, Entry: entry}
		for i := range samples {
			run.Samples = append(run.Samples, fmp4.Sample{Offset: int64(i), Size: 1})
		}
		if err := m.fragment(&fmp4.Fragment{Runs: []fmp4.Run{run}}, make([]byte, size)); err != nil {
			t.Fatal(err)
		}
		if err := m.drain(false); err != nil {
			t.Fatal(err)
		}
	}
	for range 20 {
		if add(8<<20, 1); m.held > 9<<20 {
			t.Fatalf("%d MB held for %d bytes", m.held>>20, m.queued)
		}
	}
	for range 100 {
		if add(20_000, 20_000); m.held+m.waiting*remuxSampleCost > remuxMaxQueue {
			t.Fatalf("%d samples wait", m.waiting)
		}
	}
}
