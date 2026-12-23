package hls

// Silent audio frames for the slate, built from the bitstream syntax of the
// codec (ISO/IEC 14496-3 for AAC, ISO/IEC 11172-3 / 13818-3 for MPEG audio).
// Only the header of a source frame is read; the silent frame has the same
// sample rate and channel layout. Codecs without a safe silent frame here
// (AC-3, E-AC-3, DTS, LATM, AAC other than LC, AAC with a program config
// element) get no audio in the slate.

// silence makes silent frames of one audio stream.
type silence struct {
	frame   []byte // one complete silent frame, header included
	samples int64  // samples per frame
	rate    int64  // sample rate
}

// at returns the 90 kHz time of frame k after base: computed from k, so a
// long slate does not drift.
func (s silence) at(base int64, k int64) int64 { return base + k*s.samples*90000/s.rate }

var aacRates = [...]int64{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// silenceFor reads the first audio frame of a PES packet (es: its
// elementary stream bytes) and returns how to make silent frames like it.
func silenceFor(streamType uint8, es []byte) (silence, bool) {
	switch streamType {
	case 0x0F, 0x06:
		return adtsSilence(es)
	case 0x03, 0x04:
		return mpegAudioSilence(es)
	}
	return silence{}, false
}

// bitWriter writes MSB first.
type bitWriter struct {
	b []byte
	n uint // bits written
}

func (w *bitWriter) put(v uint32, bits uint) {
	for i := int(bits) - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>uint(i)&1 != 0 {
			w.b[len(w.b)-1] |= 0x80 >> (w.n % 8)
		}
		w.n++
	}
}

// AAC syntactic element ids.
const (
	aacSCE = 0
	aacCPE = 1
	aacLFE = 3
	aacEND = 7
)

// aacElements lists the elements of a raw data block per channel
// configuration (ISO/IEC 14496-3, table 1.19).
var aacElements = [8][]uint32{
	nil,
	{aacSCE},
	{aacCPE},
	{aacSCE, aacCPE},
	{aacSCE, aacCPE, aacSCE},
	{aacSCE, aacCPE, aacCPE},
	{aacSCE, aacCPE, aacCPE, aacLFE},
	{aacSCE, aacCPE, aacCPE, aacCPE, aacLFE},
}

// silentICS writes an individual_channel_stream without spectral data:
// global_gain, ics_info with a long window and max_sfb 0 (so no sections,
// no scale factors, no spectral data), and no pulse, TNS or gain control
// data.
func silentICS(w *bitWriter) {
	w.put(100, 8) // global_gain: unused without bands
	w.put(0, 1)   // ics_reserved_bit
	w.put(0, 2)   // window_sequence ONLY_LONG_SEQUENCE
	w.put(0, 1)   // window_shape
	w.put(0, 6)   // max_sfb
	w.put(0, 1)   // predictor_data_present
	w.put(0, 1)   // pulse_data_present
	w.put(0, 1)   // tns_data_present
	w.put(0, 1)   // gain_control_data_present
}

// aacSilentBlock is one raw_data_block of silence for a channel
// configuration (1..7).
func aacSilentBlock(chanConfig int) []byte {
	var w bitWriter
	tags := map[uint32]uint32{}
	for _, el := range aacElements[chanConfig] {
		w.put(el, 3)
		w.put(tags[el], 4) // element_instance_tag
		tags[el]++
		switch el {
		case aacCPE:
			w.put(0, 1) // common_window: each channel has its own ics_info
			silentICS(&w)
			silentICS(&w)
		default: // SCE, LFE
			silentICS(&w)
		}
	}
	w.put(aacEND, 3)
	return w.b // byte aligned with zero bits
}

// adtsSilence: an ADTS frame without CRC around a silent raw data block.
func adtsSilence(es []byte) (silence, bool) {
	if len(es) < 7 || es[0] != 0xFF || es[1]&0xF6 != 0xF0 { // syncword, layer 0
		return silence{}, false
	}
	profile := es[2] >> 6
	sfi := int(es[2] >> 2 & 0x0F)
	ch := int(es[2]&1)<<2 | int(es[3]>>6)
	if profile != 1 || sfi >= len(aacRates) || ch < 1 || ch > 7 { // LC only; 0 = PCE in band
		return silence{}, false
	}
	block := aacSilentBlock(ch)
	n := 7 + len(block)
	f := make([]byte, 7, n)
	f[0] = 0xFF
	f[1] = es[1]&0x08 | 0xF1 // keep the MPEG version bit, layer 0, no CRC
	f[2] = profile<<6 | byte(sfi)<<2 | byte(ch>>2)
	f[3] = byte(ch&3)<<6 | byte(n>>11)&0x03
	f[4] = byte(n >> 3)
	f[5] = byte(n&7)<<5 | 0x1F // buffer fullness 0x7FF: variable rate
	f[6] = 0xFC                // one raw data block
	f = append(f, block...)
	return silence{frame: f, samples: 1024, rate: aacRates[sfi]}, true
}

var mpegRates = [4][3]int64{ // [version][index]; version 0 = 2.5, 2 = 2, 3 = 1
	{11025, 12000, 8000}, {}, {22050, 24000, 16000}, {44100, 48000, 32000},
}

// kbit/s by [MPEG-1?][layer 1..3][index 1..14]
var mpegBitrates = [2][4][15]int64{
	{ // MPEG-2 and 2.5
		{},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
	},
	{ // MPEG-1
		{},
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
	},
}

// mpegAudioSilence: the source's header (no CRC, no padding) and zero bits
// for the rest of the frame. In layers I and II that is a bit allocation of
// zero in every subband; in layer III side information with no main data.
// Either decodes to silence.
func mpegAudioSilence(es []byte) (silence, bool) {
	if len(es) < 4 || es[0] != 0xFF || es[1]&0xE0 != 0xE0 {
		return silence{}, false
	}
	version := es[1] >> 3 & 3
	layer := 4 - int(es[1]>>1&3) // 1, 2, 3; 4 = reserved
	bri := int(es[2] >> 4)
	sri := int(es[2] >> 2 & 3)
	if version == 1 || layer == 4 || bri == 0 || bri == 15 || sri == 3 {
		return silence{}, false
	}
	mpeg1 := 0
	if version == 3 {
		mpeg1 = 1
	}
	rate := mpegRates[version][sri]
	br := mpegBitrates[mpeg1][layer][bri] * 1000
	var size, samples int64
	switch {
	case layer == 1:
		size, samples = 12*br/rate*4, 384
	case layer == 3 && mpeg1 == 0:
		size, samples = 72*br/rate, 576
	default:
		size, samples = 144*br/rate, 1152
	}
	f := make([]byte, size)
	copy(f, es[:4])
	f[1] |= 0x01  // protection_bit 1: no CRC
	f[2] &^= 0x02 // no padding
	return silence{frame: f, samples: samples, rate: rate}, true
}
