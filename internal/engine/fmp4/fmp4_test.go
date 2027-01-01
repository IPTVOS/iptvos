package fmp4_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/fmp4"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// body is the body of the first box of a type at the top of a file, with
// the box's size and offset.
func body(t testing.TB, file []byte, typ string) (b []byte, size, at int64) {
	t.Helper()
	for off := int64(0); off < int64(len(file)); {
		ty, h, n, ok, err := fmp4.BoxHeader(file[off:])
		if !ok || err != nil {
			break
		}
		if ty == typ {
			return file[off+int64(h) : off+n], n, off
		}
		off += n
	}
	t.Fatalf("no %s box", typ)
	return nil, 0, 0
}

func parseInit(t testing.TB, tracks ...tstest.MP4Track) (*fmp4.Init, error) {
	t.Helper()
	moov, _, _ := body(t, tstest.InitMP4(tracks...), "moov")
	return fmp4.ParseInit(moov)
}

var video = tstest.MP4Track{ID: 1, Video: true, Scale: 90000, Entry: tstest.AVC1()}

func TestInit(t *testing.T) {
	v, a := video, tstest.MP4Track{ID: 2, Scale: 48000, Entry: tstest.MP4A(), DefDur: 1024, DefSize: 7}
	v.Edits = [][2]int{{500, -1}, {250, -1}, {0, 7200}, {0, 99}}
	in, err := parseInit(t, v, a)
	if err != nil || len(in.Tracks) != 2 {
		t.Fatal(in, err)
	}
	e, err := in.Tracks[0].Usable()
	if err != nil || e.Codec != fmp4.H264 || e.NALSize != 4 || len(e.Params) != 2 || !bytes.Equal(e.Params[0], tstest.SPS) || !bytes.Equal(e.Params[1], tstest.PPS) {
		t.Fatalf("H.264 entry %+v, %v", e, err)
	}
	// 750 ms of empty edits, media from 7200 (80 ms)
	dts, pts := in.Tracks[0].Times(fmp4.Sample{DTS: 90000, CTS: 7200})
	if dts != 90000-7200+67500 || pts != 90000+67500 {
		t.Fatalf("edit list: dts %d pts %d", dts, pts)
	}
	e, err = in.Tracks[1].Usable()
	if err != nil || e.Codec != fmp4.AAC || e.AAC.SampleRate != 48000 || e.AAC.ChannelConfig != 2 {
		t.Fatalf("AAC entry %+v, %v", e, err)
	}
}

func TestEntries(t *testing.T) {
	hvcc := make([]byte, 23)
	hvcc[0], hvcc[21], hvcc[22] = 1, 0xFC|1, 3 // 2-byte lengths, three arrays, PPS first
	for _, p := range [][]byte{{0x44, 1, 9}, {0x40, 1, 7}, {0x42, 1, 8}} {
		hvcc = append(append(hvcc, p[0]>>1, 0, 1, 0, byte(len(p))), p...)
	}
	audio := func(typ string, conf ...[]byte) []byte {
		return tstest.Box(typ, append([][]byte{make([]byte, 28)}, conf...)...)
	}
	schm := tstest.Box("sinf", tstest.Box("frma", []byte("avc1")), tstest.Box("schm", tstest.U32(0), []byte("cbcs"), tstest.U32(0x10000)))
	for _, c := range []struct {
		name  string
		video bool
		entry []byte
		codec fmp4.Codec
		why   string // the refusal
	}{
		{"hvc1", true, tstest.VideoEntry("hvc1", tstest.Box("hvcC", hvcc)), fmp4.H265, ""},
		{"avc3", true, tstest.VideoEntry("avc3", tstest.Box("avcC", []byte{1, 0x42, 0, 0x1E, 0xFF, 0xE0, 0})), fmp4.H264, ""},
		{"encv", true, tstest.VideoEntry("encv", schm), 0, `scheme "cbcs"`},
		{"av01", true, tstest.VideoEntry("av01", nil), 0, `"av01"`},
		{"enca", false, audio("enca", schm), 0, "DRM"},
		{"Opus", false, audio("Opus"), 0, `"Opus"`},
		{"ac-3", false, audio("ac-3", tstest.Box("dac3", []byte{0x10, 0x3D, 0xE0})), fmp4.AC3, ""},
		{"ec-3", false, audio("ec-3", tstest.Box("dec3", []byte{6, 0, 0x20, 0x0F, 0})), fmp4.EAC3, ""},
		{".mp3", false, audio(".mp3"), fmp4.MP3, ""},
	} {
		in, err := parseInit(t, tstest.MP4Track{ID: 1, Video: c.video, Scale: 1000, Entry: c.entry})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		e, err := in.Tracks[0].Usable()
		if c.why != "" {
			var no fmp4.Unsupported
			if !errors.As(err, &no) || !strings.Contains(err.Error(), c.why) {
				t.Errorf("%s: %v, want a refusal with %q", c.name, err, c.why)
			}
			continue
		}
		if err != nil || e.Codec != c.codec {
			t.Errorf("%s: %+v, %v", c.name, e, err)
			continue
		}
		if c.name == "hvc1" && (e.NALSize != 2 || len(e.Params) != 3 || e.Params[0][0] != 0x40 || e.Params[1][0] != 0x42 || e.Params[2][0] != 0x44) {
			t.Errorf("hvcC: %+v (VPS, SPS, PPS wanted)", e)
		}
		if (c.codec == fmp4.AC3 || c.codec == fmp4.EAC3) && e.Channels != 6 {
			t.Errorf("%s: %d channels, want 6", c.name, e.Channels)
		}
	}
}

func TestFragment(t *testing.T) {
	a := tstest.MP4Track{ID: 2, Scale: 48000, Entry: tstest.MP4A(), DefDur: 1024, DefSize: 3}
	in, err := parseInit(t, video, a)
	if err != nil {
		t.Fatal(err)
	}
	next := map[uint32]int64{}
	parse := func(file []byte) *fmp4.Fragment {
		t.Helper()
		b, size, at := body(t, file, "moof")
		f, err := in.ParseFragment(b, size, at, next)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range f.Runs {
			for i, s := range r.Samples {
				got := file[at+s.Offset:][:s.Size]
				if got[0] != byte(r.Track.ID) || got[1] != byte(i) {
					t.Fatalf("track %d sample %d: data % x", r.Track.ID, i, got)
				}
			}
		}
		return f
	}
	s := func(id, i byte, n int) []byte { return append([]byte{id, i}, make([]byte, n-2)...) }
	file := tstest.FragmentMP4(
		tstest.MP4Run{ID: 1, DTS: 1 << 33, Signed: true, Samples: []tstest.MP4Sample{{Dur: 3600, CTS: 0, Data: s(1, 0, 9)}, {Dur: 3600, CTS: 7200, Data: s(1, 1, 4)}, {Dur: 3600, CTS: -3600, Data: s(1, 2, 2)}}},
		tstest.MP4Run{ID: 7, Samples: []tstest.MP4Sample{{Dur: 1, CTS: 0, Data: s(7, 0, 5)}}}, // not in the init: skipped
		tstest.MP4Run{ID: 2, DTS: 5, Default: true, Samples: []tstest.MP4Sample{{Data: s(2, 0, 3)}, {Data: s(2, 1, 3)}}})
	f := parse(append(tstest.Box("styp"), file...))
	if len(f.Runs) != 2 || !f.Runs[0].Signed || f.Runs[0].Samples[2].CTS != -3600 || f.Runs[0].Samples[2].DTS != 1<<33+7200 {
		t.Fatalf("%+v", f)
	}
	if r := f.Runs[1]; len(r.Samples) != 2 || r.Samples[1].DTS != 5+1024 || r.Samples[1].Size != 3 {
		t.Fatalf("trex defaults: %+v", r)
	}
	// without a tfdt the time goes on
	f = parse(tstest.FragmentMP4(tstest.MP4Run{ID: 2, NoTfdt: true, Default: true, Samples: []tstest.MP4Sample{{Data: s(2, 0, 3)}}}))
	if f.Runs[0].Samples[0].DTS != 5+2048 {
		t.Fatalf("no tfdt: %+v", f.Runs[0])
	}
}

// TestBounds: counts and sizes that are not backed by bytes end in an
// error, without a large allocation.
func TestBounds(t *testing.T) {
	in, err := parseInit(t, video)
	if err != nil {
		t.Fatal(err)
	}
	moof := func(tfhd, trun []byte) []byte {
		return tstest.Box("traf", tstest.Box("tfhd", tfhd), tstest.Box("trun", trun))
	}
	ok := tstest.U32(0x020000, 1)
	for name, b := range map[string][]byte{
		"samples without bytes":    moof(ok, tstest.U32(0x301, 1000, 200)),
		"4 billion default ones":   moof(ok, tstest.U32(0x1, 1<<32-1, 200)),
		"data inside the moof":     moof(ok, tstest.U32(0x1, 1, 4)),
		"data before the moof":     moof(ok, tstest.U32(0x1, 1, 1<<31)),
		"no such sample entry":     moof(tstest.U32(0x020002, 1, 9), tstest.U32(0x1, 1, 500)),
		"a short tfhd":             moof(tstest.U32(0x02003A, 1), nil),
		"overlapping runs":         bytes.Repeat(moof(ok, tstest.U32(0x201, 1, 5000, 9000)), 20),
		"a box past its container": append(tstest.U32(4000), "traf1234"...),
	} {
		if f, err := in.ParseFragment(b, int64(len(b)+8), 0, map[uint32]int64{}); err == nil {
			t.Errorf("%s: no error, %+v", name, f)
		}
	}
	many := make([]tstest.MP4Track, 40)
	for i := range many {
		many[i] = tstest.MP4Track{ID: uint32(i + 1), Scale: 1, Entry: tstest.MP4A()}
	}
	if _, err := parseInit(t, many...); err == nil {
		t.Error("40 tracks: no error")
	}
}

func TestTicks(t *testing.T) {
	for _, c := range []struct {
		v     int64
		scale uint32
		want  int64
	}{{1, 1, 90000}, {1024, 48000, 1920}, {-1024, 48000, -1920}, {-1, 1000000, -1}, {1_800_000_000 * 10_000_000, 10_000_000, 1_800_000_000 * 90000}, {5, 0, 0}} {
		if got := fmp4.Ticks(c.v, c.scale); got != c.want {
			t.Errorf("Ticks(%d, %d) = %d, want %d", c.v, c.scale, got, c.want)
		}
	}
}

// FuzzParse: no input makes the parser panic, and every sample it returns
// lies behind its moof, before the end it names.
func FuzzParse(f *testing.F) {
	a := tstest.MP4Track{ID: 2, Scale: 48000, Entry: tstest.MP4A(), DefDur: 1024, DefSize: 3, Edits: [][2]int{{10, -1}, {0, 1024}}}
	file := append(tstest.InitMP4(video, a), tstest.FragmentMP4(
		tstest.MP4Run{ID: 1, DTS: 1, Signed: true, Samples: []tstest.MP4Sample{{Dur: 3600, CTS: 0, Data: tstest.NAL(0x65, 1)}, {Dur: 3600, CTS: 1, Data: tstest.NAL(0x41, 2)}}},
		tstest.MP4Run{ID: 2, Default: true, Samples: []tstest.MP4Sample{{Data: []byte{1, 2, 3}}}})...)
	f.Add(file)
	hvcc := append(make([]byte, 22), 1, 32, 0, 1, 0, 1, 0x40)
	f.Add(tstest.InitMP4(tstest.MP4Track{ID: 1, Video: true, Scale: 1, Entry: tstest.VideoEntry("hev1", tstest.Box("hvcC", hvcc))}))
	f.Fuzz(func(t *testing.T, file []byte) {
		var in *fmp4.Init
		next := map[uint32]int64{}
		for at := int64(0); at < int64(len(file)); {
			typ, h, size, ok, err := fmp4.BoxHeader(file[at:])
			if !ok || err != nil {
				return
			}
			if size < 0 || size > int64(len(file))-at {
				size = int64(len(file)) - at
			}
			if size < int64(h) {
				return
			}
			b := file[at+int64(h) : at+size]
			switch typ {
			case "moov":
				if in, err = fmp4.ParseInit(b); err != nil {
					in = nil
				}
			case "moof":
				if in == nil {
					break
				}
				fr, err := in.ParseFragment(b, size, at, next)
				if err != nil {
					break
				}
				for _, r := range fr.Runs {
					for _, s := range r.Samples {
						if s.Offset < size || s.Offset+int64(s.Size) > fr.End {
							t.Fatalf("sample %+v outside %d..%d", s, size, fr.End)
						}
						r.Track.Times(s)
					}
				}
			}
			at += size
		}
	})
}

func BenchmarkFragment(b *testing.B) {
	in, _ := parseInit(b, video)
	run := tstest.MP4Run{ID: 1}
	for range 300 {
		run.Samples = append(run.Samples, tstest.MP4Sample{Dur: 3600, Data: binary.BigEndian.AppendUint32(nil, 0)})
	}
	moof, size, at := body(b, tstest.FragmentMP4(run), "moof")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := in.ParseFragment(moof, size, at, map[uint32]int64{}); err != nil {
			b.Fatal(err)
		}
	}
}
