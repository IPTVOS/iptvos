package probe

// Minimal MPEG-TS analysis: PAT -> PMT -> elementary stream types, then the
// H.264 / HEVC sequence parameter set of the video track for the resolution.

const tsPacket = 188

type tsInfo struct {
	video  string
	audio  []string
	width  int
	height int
}

func (i tsInfo) apply(r *Result) {
	r.Video, r.Audio = i.video, i.audio
	if i.width > 0 {
		r.Width, r.Height = i.width, i.height
	}
}

// syncOffset finds the first offset where three TS packets line up.
func syncOffset(b []byte) int {
	for off := 0; off < tsPacket && off+2*tsPacket < len(b); off++ {
		if b[off] == 0x47 && b[off+tsPacket] == 0x47 && b[off+2*tsPacket] == 0x47 {
			return off
		}
	}
	return -1
}

func analyzeTS(b []byte) tsInfo {
	var info tsInfo
	off := syncOffset(b)
	if off < 0 {
		return info
	}
	pmtPID := -1
	videoPID, videoType := -1, 0
	gotPMT := false
	var es []byte // video elementary stream bytes (PES payloads)

	for ; off+tsPacket <= len(b); off += tsPacket {
		pkt := b[off : off+tsPacket]
		if pkt[0] != 0x47 {
			// lost sync: search again
			n := syncOffset(b[off:])
			if n < 0 {
				break
			}
			off += n - tsPacket
			continue
		}
		pusi := pkt[1]&0x40 != 0
		pid := int(pkt[1]&0x1F)<<8 | int(pkt[2])
		afc := (pkt[3] >> 4) & 0x3
		p := 4
		if afc == 2 {
			continue // adaptation field only
		}
		if afc == 3 {
			p += 1 + int(pkt[4])
		}
		if p >= tsPacket {
			continue
		}
		payload := pkt[p:]

		switch {
		case pid == 0 && pusi && pmtPID < 0:
			pmtPID = parsePAT(payload)
		case pid == pmtPID && pusi && !gotPMT:
			if v, vt, audio, ok := parsePMT(payload); ok {
				gotPMT = true
				videoPID, videoType = v, vt
				info.audio = audio
				info.video = videoName(vt)
			}
		case pid == videoPID && len(es) < 1<<20:
			if pusi {
				// skip the PES header
				if len(payload) >= 9 && payload[0] == 0 && payload[1] == 0 && payload[2] == 1 {
					h := 9 + int(payload[8])
					if h < len(payload) {
						es = append(es, payload[h:]...)
					}
				}
			} else if len(es) > 0 {
				es = append(es, payload...)
			}
			if info.width == 0 && len(es) > 1024 {
				info.width, info.height = spsSize(es, videoType)
			}
		}
		if gotPMT && (videoPID < 0 || info.width > 0) {
			break
		}
	}
	if info.width == 0 && len(es) > 0 {
		info.width, info.height = spsSize(es, videoType)
	}
	return info
}

// section returns the PSI section after the pointer field.
func section(payload []byte) []byte {
	if len(payload) < 1 {
		return nil
	}
	ptr := int(payload[0])
	if 1+ptr >= len(payload) {
		return nil
	}
	s := payload[1+ptr:]
	if len(s) < 3 {
		return nil
	}
	l := int(s[1]&0x0F)<<8 | int(s[2])
	if 3+l > len(s) {
		return s // truncated (multi-packet section): use what we have
	}
	return s[:3+l]
}

func parsePAT(payload []byte) int {
	s := section(payload)
	if len(s) < 12 || s[0] != 0x00 {
		return -1
	}
	for i := 8; i+4 <= len(s)-4; i += 4 {
		prog := int(s[i])<<8 | int(s[i+1])
		pid := int(s[i+2]&0x1F)<<8 | int(s[i+3])
		if prog != 0 {
			return pid
		}
	}
	return -1
}

func parsePMT(payload []byte) (videoPID, videoType int, audio []string, ok bool) {
	videoPID = -1
	s := section(payload)
	if len(s) < 12 || s[0] != 0x02 {
		return
	}
	progInfo := int(s[10]&0x0F)<<8 | int(s[11])
	i := 12 + progInfo
	end := len(s) - 4 // CRC
	for i+5 <= end {
		st := int(s[i])
		pid := int(s[i+1]&0x1F)<<8 | int(s[i+2])
		esLen := int(s[i+3]&0x0F)<<8 | int(s[i+4])
		desc := []byte{}
		if i+5+esLen <= len(s) {
			desc = s[i+5 : i+5+esLen]
		}
		switch {
		case videoName(st) != "":
			if videoPID < 0 {
				videoPID, videoType = pid, st
			}
		default:
			if a := audioName(st, desc); a != "" {
				audio = append(audio, a)
			}
		}
		i += 5 + esLen
	}
	return videoPID, videoType, audio, true
}

func videoName(st int) string {
	switch st {
	case 0x01:
		return "MPEG-1"
	case 0x02:
		return "MPEG-2"
	case 0x10:
		return "MPEG-4"
	case 0x1B:
		return "H.264"
	case 0x24:
		return "HEVC"
	case 0x33:
		return "VVC"
	case 0x42:
		return "AVS2"
	}
	return ""
}

func audioName(st int, desc []byte) string {
	switch st {
	case 0x03, 0x04:
		return "MP2"
	case 0x0F:
		return "AAC"
	case 0x11:
		return "AAC-LATM"
	case 0x81:
		return "AC-3"
	case 0x87:
		return "E-AC-3"
	case 0x06: // private data: identified by descriptors
		for j := 0; j+2 <= len(desc); j += 2 + int(desc[j+1]) {
			switch desc[j] {
			case 0x6A:
				return "AC-3"
			case 0x7A:
				return "E-AC-3"
			case 0x7C:
				return "AAC"
			}
		}
	}
	return ""
}

// spsSize finds the first SPS NAL unit in an Annex-B stream and returns the
// coded picture size after cropping.
func spsSize(es []byte, videoType int) (int, int) {
	for i := 0; i+4 < len(es); i++ {
		if es[i] != 0 || es[i+1] != 0 || es[i+2] != 1 {
			continue
		}
		nal := es[i+3:]
		switch videoType {
		case 0x1B:
			if nal[0]&0x1F == 7 {
				return h264SPS(unescape(nal[1:]))
			}
		case 0x24:
			if len(nal) > 2 && (nal[0]>>1)&0x3F == 33 {
				return hevcSPS(unescape(nal[2:]))
			}
		default:
			return 0, 0
		}
	}
	return 0, 0
}

// unescape removes emulation-prevention bytes (00 00 03 -> 00 00).
func unescape(b []byte) []byte {
	if len(b) > 512 {
		b = b[:512] // an SPS is small
	}
	out := make([]byte, 0, len(b))
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

type bitReader struct {
	b   []byte
	pos int
	bad bool
}

func (r *bitReader) u(n int) int {
	v := 0
	for range n {
		if r.pos >= len(r.b)*8 {
			r.bad = true
			return 0
		}
		bit := (r.b[r.pos/8] >> (7 - r.pos%8)) & 1
		v = v<<1 | int(bit)
		r.pos++
	}
	return v
}

func (r *bitReader) ue() int {
	zeros := 0
	for r.u(1) == 0 {
		zeros++
		if zeros > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return (1<<zeros - 1) + r.u(zeros)
}

func (r *bitReader) se() int {
	v := r.ue()
	if v%2 == 0 {
		return -v / 2
	}
	return (v + 1) / 2
}

func h264SPS(b []byte) (int, int) {
	r := &bitReader{b: b}
	profile := r.u(8)
	r.u(16) // constraint flags + level
	r.ue()  // sps id
	chroma := 1
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		chroma = r.ue()
		if chroma == 3 {
			r.u(1)
		}
		r.ue()
		r.ue()
		r.u(1)
		if r.u(1) == 1 { // scaling matrices
			n := 8
			if chroma == 3 {
				n = 12
			}
			for i := range n {
				if r.u(1) == 1 {
					size := 16
					if i >= 6 {
						size = 64
					}
					last, next := 8, 8
					for range size {
						if next != 0 {
							next = (last + r.se() + 256) % 256
						}
						if next != 0 {
							last = next
						}
					}
				}
			}
		}
	}
	r.ue() // log2_max_frame_num
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.u(1)
		r.se()
		r.se()
		for range min(r.ue(), 255) { // the most the standard allows
			r.se()
		}
	}
	r.ue()
	r.u(1)
	wMbs := r.ue() + 1
	hMap := r.ue() + 1
	frameOnly := r.u(1)
	if frameOnly == 0 {
		r.u(1)
	}
	r.u(1)
	var cl, cr, ct, cb int
	if r.u(1) == 1 {
		cl, cr, ct, cb = r.ue(), r.ue(), r.ue(), r.ue()
	}
	if r.bad {
		return 0, 0
	}
	cropX, cropY := 1, 2-frameOnly
	if chroma == 1 || chroma == 2 {
		cropX = 2
	}
	if chroma == 1 {
		cropY *= 2
	}
	w := wMbs*16 - (cl+cr)*cropX
	h := (2-frameOnly)*hMap*16 - (ct+cb)*cropY
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return 0, 0
	}
	return w, h
}

func hevcSPS(b []byte) (int, int) {
	r := &bitReader{b: b}
	r.u(4) // vps id
	maxSub := r.u(3)
	r.u(1)
	// profile_tier_level(1, maxSub)
	r.u(2 + 1 + 5 + 32 + 48 + 8)
	subProfile := make([]int, maxSub)
	subLevel := make([]int, maxSub)
	for i := range maxSub {
		subProfile[i] = r.u(1)
		subLevel[i] = r.u(1)
	}
	if maxSub > 0 {
		for i := maxSub; i < 8; i++ {
			r.u(2)
		}
	}
	for i := range maxSub {
		if subProfile[i] == 1 {
			r.u(88)
		}
		if subLevel[i] == 1 {
			r.u(8)
		}
	}
	r.ue() // sps id
	chroma := r.ue()
	if chroma == 3 {
		r.u(1)
	}
	w, h := r.ue(), r.ue()
	if r.u(1) == 1 { // conformance window
		l, rr, t, bb := r.ue(), r.ue(), r.ue(), r.ue()
		sx, sy := 1, 1
		if chroma == 1 || chroma == 2 {
			sx = 2
		}
		if chroma == 1 {
			sy = 2
		}
		w -= (l + rr) * sx
		h -= (t + bb) * sy
	}
	if r.bad || w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return 0, 0
	}
	return w, h
}
