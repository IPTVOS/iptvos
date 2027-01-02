package probe

import (
	"fmt"
	mathbits "math/bits"
	"strings"
)

// The video headers: H.264 and HEVC sequence parameter sets, the MPEG-1/2
// sequence header. Other codecs report their name only.

// parseVideo reads the size (and profile) from the elementary stream bytes
// of one PES packet; true once it did. A codec whose header is not read
// here is done at once.
func (s *stream) parseVideo() bool {
	switch s.st.Type {
	case 0x1B:
		return eachNAL(s.es, func(nal []byte) bool { return nal[0]&0x1F == 7 && h264SPS(nal[1:], &s.video) })
	case 0x24:
		return eachNAL(s.es, func(nal []byte) bool { return len(nal) > 2 && nal[0]>>1&0x3F == 33 && hevcSPS(nal[2:], &s.video) })
	case 0x01, 0x02:
		return mpeg2Seq(s.es, &s.video)
	}
	return true
}

// eachNAL calls f with each NAL unit (from its header byte to the next start
// code) until f returns true.
func eachNAL(b []byte, f func(nal []byte) bool) bool {
	i := nextStart(b, 0)
	for i < len(b) {
		j := nextStart(b, i+3)
		end := j
		for end > i+3 && b[end-1] == 0 { // a 4-byte start code's leading zero
			end--
		}
		if j == len(b) { // the last NAL may be cut: an SPS is short, so it is usually whole
			end = len(b)
		}
		if nal := b[i+3 : end]; len(nal) > 1 && f(nal) {
			return true
		}
		i = j
	}
	return false
}

func nextStart(b []byte, i int) int {
	for ; i+2 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			return i
		}
	}
	return len(b)
}

// bits reads a NAL unit's RBSP (emulation prevention bytes removed).
type bits struct {
	b   []byte
	pos int // in bits
	bad bool
}

func newBits(nal []byte) *bits {
	out := make([]byte, 0, len(nal))
	zeros := 0
	for _, c := range nal {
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
	return &bits{b: out}
}

func (r *bits) u(n int) uint64 {
	var v uint64
	for range n {
		if r.pos >= len(r.b)*8 {
			r.bad = true
			return 0
		}
		v = v<<1 | uint64(r.b[r.pos/8]>>(7-r.pos%8)&1)
		r.pos++
	}
	return v
}

func (r *bits) flag() bool { return r.u(1) == 1 }

func (r *bits) skip(n int) { r.u(n) }

// ue is an unsigned Exp-Golomb number.
func (r *bits) ue() uint64 {
	zeros := 0
	for !r.flag() {
		if zeros++; zeros > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.u(zeros)
}

func (r *bits) se() int64 {
	v := r.ue()
	if v&1 == 1 {
		return int64(v+1) / 2
	}
	return -int64(v / 2)
}

var h264Profiles = map[uint64]string{66: "Baseline", 77: "Main", 88: "Extended", 100: "High", 110: "High 10",
	122: "High 4:2:2", 244: "High 4:4:4 Predictive", 44: "CAVLC 4:4:4"}

// h264SPS reads an H.264 sequence parameter set (after the NAL header).
func h264SPS(nal []byte, v *Video) bool {
	r := newBits(nal)
	profile := r.u(8)
	constraints := r.u(8)
	level := r.u(8)
	r.ue() // seq_parameter_set_id
	chroma := uint64(1)
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		if chroma = r.ue(); chroma == 3 {
			r.skip(1) // separate_colour_plane_flag
		}
		r.ue() // bit_depth_luma_minus8
		r.ue() // bit_depth_chroma_minus8
		r.skip(1)
		if r.flag() { // seq_scaling_matrix_present_flag
			n := 8
			if chroma == 3 {
				n = 12
			}
			for i := range n {
				if r.flag() {
					size := 16
					if i >= 6 {
						size = 64
					}
					last, next := int64(8), int64(8)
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
	r.ue() // log2_max_frame_num_minus4
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.skip(1)
		r.se()
		r.se()
		for n := r.ue(); n > 0 && !r.bad; n-- {
			r.se()
		}
	}
	r.ue()    // max_num_ref_frames
	r.skip(1) // gaps_in_frame_num_value_allowed_flag
	w := r.ue() + 1
	h := r.ue() + 1
	frameOnly := r.flag()
	if !frameOnly {
		r.skip(1) // mb_adaptive_frame_field_flag
	}
	r.skip(1) // direct_8x8_inference_flag
	width, height := int(w*16), int(h*16)
	if !frameOnly {
		height *= 2
	}
	if r.flag() { // frame_cropping_flag
		l, rt, t, b := r.ue(), r.ue(), r.ue(), r.ue()
		cx, cy := 1, 1 // monochrome and 4:4:4
		switch chroma {
		case 1:
			cx, cy = 2, 2
		case 2:
			cx, cy = 2, 1
		}
		if !frameOnly {
			cy *= 2
		}
		width -= cx * int(l+rt)
		height -= cy * int(t+b)
	}
	if r.bad || width <= 0 || height <= 0 || width > 16384 || height > 16384 {
		return false
	}
	v.Width, v.Height = width, height
	v.Fields = !frameOnly
	v.Tag = fmt.Sprintf("avc1.%02X%02X%02X", profile, constraints, level)
	v.Profile = h264Profiles[profile]
	switch {
	case profile == 66 && constraints&0x40 != 0:
		v.Profile = "Constrained Baseline"
	case profile == 100 && constraints&0x0C == 0x0C:
		v.Profile = "Constrained High"
	}
	return true
}

var hevcProfiles = map[uint64]string{1: "Main", 2: "Main 10", 3: "Main Still Picture", 4: "Rext"}

// hevcSPS reads an HEVC sequence parameter set (after the 2-byte NAL header).
func hevcSPS(nal []byte, v *Video) bool {
	r := newBits(nal)
	r.skip(4) // sps_video_parameter_set_id
	sub := int(r.u(3))
	r.skip(1)
	// profile_tier_level(1, sub)
	space, tier := r.u(2), r.u(1)
	profile := r.u(5)
	compat := uint32(r.u(32))
	var flags [6]byte // source flags and reserved bits
	for i := range flags {
		flags[i] = byte(r.u(8))
	}
	level := r.u(8)
	prof, lvl := make([]bool, sub), make([]bool, sub)
	for i := range sub {
		prof[i], lvl[i] = r.flag(), r.flag()
	}
	if sub > 0 {
		for i := sub; i < 8; i++ {
			r.skip(2)
		}
	}
	for i := range sub {
		if prof[i] {
			r.skip(88)
		}
		if lvl[i] {
			r.skip(8)
		}
	}
	r.ue() // sps_seq_parameter_set_id
	chroma := r.ue()
	if chroma == 3 {
		r.skip(1)
	}
	width, height := int(r.ue()), int(r.ue())
	if r.flag() { // conformance_window_flag
		l, rt, t, b := r.ue(), r.ue(), r.ue(), r.ue()
		cx, cy := 1, 1
		switch chroma {
		case 1:
			cx, cy = 2, 2
		case 2:
			cx, cy = 2, 1
		}
		width -= cx * int(l+rt)
		height -= cy * int(t+b)
	}
	if r.bad || width <= 0 || height <= 0 || width > 16384 || height > 16384 {
		return false
	}
	v.Width, v.Height, v.Profile = width, height, hevcProfiles[profile]
	v.Tag = hevcTag(space, tier, profile, level, compat, flags)
	return true
}

// hevcTag is the codec's name in a playlist or a MIME type (ISO/IEC 14496-15,
// annex E).
func hevcTag(space, tier, profile, level uint64, compat uint32, flags [6]byte) string {
	t := "hvc1."
	if space > 0 {
		t += string(rune('A' + space - 1))
	}
	t += fmt.Sprintf("%d.%X.%c%d", profile, mathbits.Reverse32(compat), "LH"[tier], level)
	n := len(flags)
	for n > 0 && flags[n-1] == 0 {
		n--
	}
	var b strings.Builder
	for _, f := range flags[:n] {
		fmt.Fprintf(&b, ".%X", f)
	}
	return t + b.String()
}

var mpeg2Profiles = map[byte]string{1: "High", 2: "Spatially Scalable", 3: "SNR Scalable", 4: "Main", 5: "Simple"}

// mpeg2Seq reads an MPEG-1/2 sequence header (and the MPEG-2 extension's
// profile and size bits).
func mpeg2Seq(b []byte, v *Video) bool {
	for i := nextStart(b, 0); i+7 < len(b); i = nextStart(b, i+3) {
		if b[i+3] != 0xB3 {
			continue
		}
		h := b[i+4:]
		v.Width = int(h[0])<<4 | int(h[1])>>4
		v.Height = int(h[1]&0x0F)<<8 | int(h[2])
		for j := nextStart(b, i+4); j+9 < len(b); j = nextStart(b, j+3) {
			if b[j+3] == 0x00 { // the first picture: no extension follows
				break
			}
			if b[j+3] == 0xB5 && b[j+4]>>4 == 1 { // sequence extension
				x := b[j+4:]
				v.Profile = mpeg2Profiles[x[0]&0x07]
				v.Width |= int(x[1]&0x01)<<13 | int(x[2]>>7)<<12
				v.Height |= int(x[2]>>5&0x03) << 12
				break
			}
		}
		return v.Width > 0 && v.Height > 0
	}
	return false
}
