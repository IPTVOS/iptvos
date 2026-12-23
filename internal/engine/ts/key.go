package ts

// Keyframe detection from the start of a video access unit's elementary
// stream bytes (the first bytes of a PES packet). The random access
// indicator alone is not trusted: many sources do not set it, and an open-GOP
// I-frame needs its own rules.

// KeyStart classifies the start of a video access unit. decided is false
// while too few bytes were seen; key reports a picture a decoder can start
// on (H.264 IDR or recovery point, HEVC IRAP, MPEG-2/MPEG-4 I-picture).
func KeyStart(streamType uint8, es []byte) (decided, key bool) {
	switch streamType {
	case 0x1B:
		return h264Key(es)
	case 0x24:
		return h265Key(es)
	case 0x01, 0x02:
		return mpeg2Key(es)
	case 0x10:
		return mpeg4Key(es)
	}
	return true, false
}

// KnownKey reports a video type KeyStart can classify; for others the
// random access indicator is used.
func KnownKey(streamType uint8) bool {
	switch streamType {
	case 0x1B, 0x24, 0x01, 0x02, 0x10:
		return true
	}
	return false
}

// nextStartCode returns the index of the next 00 00 01 at or after i.
func nextStartCode(b []byte, i int) int {
	for ; i+2 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			return i
		}
	}
	return len(b)
}

func h264Key(es []byte) (decided, key bool) {
	for i := nextStartCode(es, 0); i+3 < len(es); i = nextStartCode(es, i+3) {
		switch es[i+3] & 0x1F {
		case 5:
			return true, true
		case 6:
			if seiRecovery(es[i+4:]) {
				return true, true
			}
		case 1, 2, 3, 4:
			return true, false
		}
	}
	return false, false
}

// seiRecovery reports a recovery point message (payload type 6) at the start
// of an SEI NAL body.
func seiRecovery(b []byte) bool {
	for len(b) > 1 && b[0] != 0x80 {
		typ := 0
		for len(b) > 0 && b[0] == 0xFF {
			typ += 255
			b = b[1:]
		}
		if len(b) == 0 {
			return false
		}
		typ += int(b[0])
		b = b[1:]
		size := 0
		for len(b) > 0 && b[0] == 0xFF {
			size += 255
			b = b[1:]
		}
		if len(b) == 0 {
			return false
		}
		size += int(b[0])
		b = b[1:]
		if typ == 6 {
			return true
		}
		if size > len(b) {
			return false
		}
		b = b[size:]
	}
	return false
}

func h265Key(es []byte) (decided, key bool) {
	for i := nextStartCode(es, 0); i+3 < len(es); i = nextStartCode(es, i+3) {
		switch t := es[i+3] >> 1 & 0x3F; {
		case t >= 16 && t <= 21: // BLA, IDR, CRA
			return true, true
		case t < 32:
			return true, false
		}
	}
	return false, false
}

// mpeg2Key: the picture header's picture_coding_type (1 = I).
func mpeg2Key(es []byte) (decided, key bool) {
	for i := nextStartCode(es, 0); i+3 < len(es); i = nextStartCode(es, i+3) {
		if es[i+3] == 0x00 {
			if i+5 >= len(es) {
				return false, false
			}
			return true, es[i+5]>>3&0x07 == 1
		}
	}
	return false, false
}

// mpeg4Key: the VOP's vop_coding_type (0 = I).
func mpeg4Key(es []byte) (decided, key bool) {
	for i := nextStartCode(es, 0); i+3 < len(es); i = nextStartCode(es, i+3) {
		if es[i+3] == 0xB6 {
			if i+4 >= len(es) {
				return false, false
			}
			return true, es[i+4]>>6 == 0
		}
	}
	return false, false
}
