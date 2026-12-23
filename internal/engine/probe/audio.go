package probe

// The audio headers: ADTS (AAC), AC-3 and E-AC-3 sync frames, MPEG audio
// frame headers. Other codecs report their name and language only.

// parseAudio reads channels and sample rate from the first frame header in
// the bytes so far; true once it did (or when the codec has none read here).
func (s *stream) parseAudio() bool {
	a := &s.audio
	switch a.Codec {
	case "aac":
		return adts(s.es, a)
	case "ac3", "eac3":
		return ac3(s.es, a)
	case "mp2":
		return mpa(s.es, a)
	}
	return true
}

var adtsRates = []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

func adts(b []byte, a *Audio) bool {
	for i := 0; i+7 <= len(b); i++ {
		if b[i] != 0xFF || b[i+1]&0xF6 != 0xF0 {
			continue
		}
		rate := int(b[i+2] >> 2 & 0x0F)
		ch := int(b[i+2]&0x01)<<2 | int(b[i+3]>>6)
		if rate >= len(adtsRates) {
			continue
		}
		a.SampleRate = adtsRates[rate]
		a.Channels = ch
		if ch == 7 {
			a.Channels = 8
		}
		return true
	}
	return false
}

var ac3Rates = []int{48000, 44100, 32000}

// acmod → full-range channels.
var ac3Channels = []int{2, 1, 2, 3, 3, 4, 4, 5}

func ac3(b []byte, a *Audio) bool {
	for i := 0; i+8 <= len(b); i++ {
		if b[i] != 0x0B || b[i+1] != 0x77 {
			continue
		}
		bsid := b[i+5] >> 3
		r := &bits{b: b[i+2 : min(len(b), i+16)]}
		if bsid > 10 { // E-AC-3: strmtyp, substreamid, frmsiz, fscod
			r.skip(2 + 3 + 11)
			fscod := int(r.u(2))
			if fscod == 3 {
				a.SampleRate = []int{24000, 22050, 16000, 0}[r.u(2)]
			} else {
				a.SampleRate = ac3Rates[fscod]
				r.skip(2) // numblkscod
			}
			acmod := r.u(3)
			lfe := r.u(1)
			a.Channels = ac3Channels[acmod] + int(lfe)
			return !r.bad
		}
		// AC-3: crc1, fscod, frmsizecod, bsid, bsmod, acmod
		r.skip(16)
		fscod := int(r.u(2))
		r.skip(6 + 5 + 3)
		acmod := r.u(3)
		if acmod&1 != 0 && acmod != 1 {
			r.skip(2) // cmixlev
		}
		if acmod&4 != 0 {
			r.skip(2) // surmixlev
		}
		if acmod == 2 {
			r.skip(2) // dsurmod
		}
		lfe := r.u(1)
		if fscod < len(ac3Rates) {
			a.SampleRate = ac3Rates[fscod]
		}
		a.Channels = ac3Channels[acmod] + int(lfe)
		return !r.bad
	}
	return false
}

var mpaRates = [4][3]int{{11025, 12000, 8000}, {0, 0, 0}, {22050, 24000, 16000}, {44100, 48000, 32000}}

func mpa(b []byte, a *Audio) bool {
	for i := 0; i+4 <= len(b); i++ {
		if b[i] != 0xFF || b[i+1]&0xE0 != 0xE0 {
			continue
		}
		version := b[i+1] >> 3 & 0x03 // 3: MPEG-1, 2: MPEG-2, 0: MPEG-2.5
		layer := b[i+1] >> 1 & 0x03   // 1: III, 2: II, 3: I
		rate := b[i+2] >> 2 & 0x03
		if version == 1 || layer == 0 || rate == 3 {
			continue
		}
		a.SampleRate = mpaRates[version][rate]
		a.Channels = 2
		if b[i+3]>>6 == 3 {
			a.Channels = 1
		}
		switch layer {
		case 1:
			a.Codec = "mp3"
		case 3:
			a.Codec = "mp1"
		}
		return true
	}
	return false
}
