package fpmark

// SEI NAL units (ITU-T H.264 7.3.2.3 and 7.4.1, H.265 7.3.2.4 and 7.4.2):
// a start code, the NAL unit header, the sei_message (payloadType 5,
// payloadSize, payload), rbsp_trailing_bits, and emulation prevention bytes
// wherever two zero bytes would be followed by a byte up to 3.

// Codecs a marker writes for (PMT stream types).
const (
	TypeH264 = 0x1B
	TypeH265 = 0x24
)

// appendSEI appends the SEI NAL unit with the mark's payload (UUID and
// record), with a four-byte start code, for the stream type.
func appendSEI(dst []byte, streamType uint8, rec []byte) []byte {
	dst = append(dst, 0, 0, 0, 1)
	if streamType == TypeH265 {
		dst = append(dst, 39<<1, 1) // PREFIX_SEI_NUT, nuh_layer_id 0, nuh_temporal_id_plus1 1
	} else {
		dst = append(dst, 0x06) // forbidden_zero_bit 0, nal_ref_idc 0, nal_unit_type 6
	}
	zeros := 0
	put := func(b byte) {
		if zeros >= 2 && b <= 3 {
			dst = append(dst, 3)
			zeros = 0
		}
		dst = append(dst, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	put(5)
	put(byte(PayloadSize))
	for _, b := range UUID {
		put(b)
	}
	for _, b := range rec[:RecordSize] {
		put(b)
	}
	put(0x80) // rbsp_stop_one_bit and alignment
	return dst
}

// unescape copies n bytes of RBSP from ebsp (emulation prevention bytes
// removed) into dst; ok is false when ebsp ends first.
func unescape(dst []byte, ebsp []byte, n int) ([]byte, bool) {
	zeros := 0
	for _, b := range ebsp {
		if len(dst) == n {
			return dst, true
		}
		if zeros >= 2 && b == 3 {
			zeros = 0
			continue
		}
		dst = append(dst, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return dst, len(dst) == n
}
