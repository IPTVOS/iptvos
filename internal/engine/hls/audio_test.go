package hls

import "testing"

type bitReader struct {
	b []byte
	n uint
}

func (r *bitReader) get(bits uint) uint32 {
	var v uint32
	for i := uint(0); i < bits; i++ {
		v = v<<1 | uint32(r.b[r.n/8]>>(7-r.n%8)&1)
		r.n++
	}
	return v
}

// walkBlock reads a raw data block of silence back by the AAC syntax and
// returns its element ids.
func walkBlock(t *testing.T, b []byte) []uint32 {
	t.Helper()
	r := &bitReader{b: b}
	var els []uint32
	ics := func() {
		r.get(8) // global_gain
		if r.get(1) != 0 || r.get(2) != 0 {
			t.Fatal("ics_info: reserved bit or window sequence")
		}
		r.get(1)
		if r.get(6) != 0 || r.get(1) != 0 {
			t.Fatal("max_sfb or predictor")
		}
		if r.get(3) != 0 {
			t.Fatal("pulse, tns or gain control data present")
		}
	}
	for {
		id := r.get(3)
		if id == aacEND {
			break
		}
		els = append(els, id)
		r.get(4)
		switch id {
		case aacCPE:
			if r.get(1) != 0 {
				t.Fatal("common window")
			}
			ics()
			ics()
		case aacSCE, aacLFE:
			ics()
		default:
			t.Fatalf("element %d", id)
		}
	}
	if pad := uint(len(b))*8 - r.n; pad >= 8 {
		t.Fatalf("%d bits after END", pad)
	}
	for ; r.n < uint(len(b))*8; r.n++ {
		if b[r.n/8]>>(7-r.n%8)&1 != 0 {
			t.Fatal("alignment bits not zero")
		}
	}
	return els
}

func TestADTSSilence(t *testing.T) {
	for ch := 1; ch <= 7; ch++ {
		src := []byte{0xFF, 0xF1, 0x50, byte(ch&3) << 6, 0, 0, 0} // LC, 44.1 kHz
		src[2] |= byte(ch >> 2)
		s, ok := silenceFor(0x0F, src)
		if !ok {
			t.Fatalf("channels %d: no silence", ch)
		}
		f := s.frame
		if f[0] != 0xFF || f[1] != 0xF1 || f[2]>>6 != 1 || f[2]>>2&0x0F != 4 || int(f[2]&1)<<2|int(f[3]>>6) != ch {
			t.Fatalf("channels %d: header % x", ch, f[:7])
		}
		if n := int(f[3]&3)<<11 | int(f[4])<<3 | int(f[5]>>5); n != len(f) {
			t.Fatalf("frame length %d, frame %d bytes", n, len(f))
		}
		if f[6]&3 != 0 {
			t.Fatal("more than one raw data block")
		}
		els := walkBlock(t, f[7:])
		if len(els) != len(aacElements[ch]) {
			t.Fatalf("channels %d: elements %v", ch, els)
		}
		if s.samples != 1024 || s.rate != 44100 {
			t.Fatalf("%+v", s)
		}
	}
	for name, src := range map[string][]byte{
		"HE-AAC main profile": {0xFF, 0xF1, 0x10, 0x80, 0, 0, 0},
		"PCE in band":         {0xFF, 0xF1, 0x50, 0x00, 0, 0, 0},
		"no sync":             {0x0B, 0x77, 0, 0, 0, 0, 0},
	} {
		if _, ok := silenceFor(0x0F, src); ok {
			t.Errorf("%s: silence made", name)
		}
	}
	if _, ok := silenceFor(0x81, []byte{0x0B, 0x77, 0, 0, 0, 0, 0}); ok {
		t.Error("AC-3 has no silent frame here")
	}
}

func TestMPEGAudioSilence(t *testing.T) {
	cases := []struct {
		hdr           []byte
		size, samples int64
		rate          int64
	}{
		{[]byte{0xFF, 0xFD, 0xA4, 0x00}, 576, 1152, 48000}, // MPEG-1 layer II 192 kbit/s
		{[]byte{0xFF, 0xFB, 0x90, 0x44}, 417, 1152, 44100}, // MPEG-1 layer III 128 kbit/s
		{[]byte{0xFF, 0xF3, 0x84, 0xC0}, 192, 576, 24000},  // MPEG-2 layer III 64 kbit/s
		{[]byte{0xFF, 0xFF, 0x40, 0x00}, 136, 384, 44100},  // MPEG-1 layer I 128 kbit/s
	}
	for _, c := range cases {
		s, ok := silenceFor(0x03, c.hdr)
		if !ok || int64(len(s.frame)) != c.size || s.samples != c.samples || s.rate != c.rate {
			t.Fatalf("% x: ok %v, %d bytes, %d samples, %d Hz", c.hdr, ok, len(s.frame), s.samples, s.rate)
		}
		if s.frame[1]&1 != 1 || s.frame[2]&2 != 0 {
			t.Fatalf("% x: CRC or padding left on", s.frame[:4])
		}
		for _, b := range s.frame[4:] {
			if b != 0 {
				t.Fatal("the body is not zero")
			}
		}
	}
	if got := (silence{samples: 1024, rate: 48000}).at(0, 3000); got != 3000*1920 {
		t.Fatalf("frame time %d", got)
	}
}
