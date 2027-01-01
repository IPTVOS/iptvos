package tstest

import (
	"encoding/binary"
)

// Synthetic fragmented MP4 (ISO/IEC 14496-12) for tests of the HLS reader.
// The pictures and sound in it are not decodable.

// Box is one MP4 box.
func Box(typ string, parts ...[]byte) []byte {
	b := make([]byte, 8)
	copy(b[4:], typ)
	for _, p := range parts {
		b = append(b, p...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// U32 is the numbers as big-endian 32-bit words.
func U32(v ...uint32) []byte {
	var b []byte
	for _, n := range v {
		b = binary.BigEndian.AppendUint32(b, n)
	}
	return b
}

// MP4Track describes a track of InitMP4.
type MP4Track struct {
	ID    uint32
	Video bool
	Scale uint32
	Entry []byte   // its stsd entry (AVC1, MP4A …)
	Edits [][2]int // edit list: duration (movie timescale 1000), media time
	// Trex: default sample duration and size
	DefDur, DefSize uint32
}

// InitMP4 is an initialization section (ftyp, moov).
func InitMP4(tracks ...MP4Track) []byte {
	moov := [][]byte{Box("mvhd", U32(0, 0, 0, 1000, 0), make([]byte, 80))}
	var trex [][]byte
	for _, t := range tracks {
		parts := [][]byte{Box("tkhd", U32(0, 0, 0, t.ID), make([]byte, 68))}
		if t.Edits != nil {
			e := U32(0, uint32(len(t.Edits)))
			for _, x := range t.Edits {
				e = append(e, U32(uint32(x[0]), uint32(int32(x[1])), 0x10000)...)
			}
			parts = append(parts, Box("edts", Box("elst", e)))
		}
		h := "soun"
		if t.Video {
			h = "vide"
		}
		parts = append(parts, Box("mdia",
			Box("mdhd", U32(0, 0, 0, t.Scale, 0, 0)),
			Box("hdlr", U32(0, 0), []byte(h), make([]byte, 13)),
			Box("minf", Box("stbl", Box("stsd", U32(0, 1), t.Entry)))))
		moov = append(moov, Box("trak", parts...))
		trex = append(trex, Box("trex", U32(0, t.ID, 1, t.DefDur, t.DefSize, 0)))
	}
	moov = append(moov, Box("mvex", trex...))
	return append(Box("ftyp", []byte("iso6\x00\x00\x00\x00iso6")), Box("moov", moov...)...)
}

// VideoEntry is a visual sample entry with a configuration box.
func VideoEntry(typ string, conf []byte) []byte { return Box(typ, make([]byte, 78), conf) }

// SPS and PPS are the parameter sets of AVC1.
var (
	SPS = []byte{0x67, 0x42, 0x00, 0x1E, 0xAB}
	PPS = []byte{0x68, 0xCE, 0x3C, 0x80}
)

// AVC1 is an H.264 sample entry with SPS and PPS and 4-byte NAL lengths.
func AVC1() []byte {
	c := []byte{1, 0x42, 0, 0x1E, 0xFF, 0xE1, 0, byte(len(SPS))}
	c = append(append(append(c, SPS...), 1, 0, byte(len(PPS))), PPS...)
	return VideoEntry("avc1", Box("avcC", c))
}

// MP4A is an AAC-LC sample entry, 48 kHz stereo.
func MP4A() []byte {
	head := make([]byte, 28)
	head[17], head[24], head[25] = 2, 0xBB, 0x80
	dec := append([]byte{0x04, 17, 0x40, 0x15}, make([]byte, 11)...)
	dec = append(dec, 0x05, 2, 0x11, 0x90)
	es := append([]byte{0x03, byte(3 + len(dec)), 0, 1, 0}, dec...)
	return Box("mp4a", head, Box("esds", U32(0), es))
}

// MP4Sample is one sample of a fragment.
type MP4Sample struct {
	Dur  uint32
	CTS  int32
	Data []byte
}

// MP4Run is a track's samples in a fragment.
type MP4Run struct {
	ID      uint32
	DTS     uint64
	Signed  bool // trun version 1
	Default bool // durations and sizes from the trex (every sample alike)
	NoTfdt  bool
	Samples []MP4Sample
}

// FragmentMP4 is a moof with the runs, and its mdat.
func FragmentMP4(runs ...MP4Run) []byte {
	build := func(off uint32) ([]byte, []byte) {
		parts := [][]byte{Box("mfhd", U32(0, 1))}
		var data []byte
		for _, r := range runs {
			traf := [][]byte{Box("tfhd", U32(0x020000, r.ID))}
			if !r.NoTfdt {
				traf = append(traf, Box("tfdt", U32(1<<24, uint32(r.DTS>>32), uint32(r.DTS))))
			}
			flags := uint32(0x1 | 0x100 | 0x200 | 0x800)
			if r.Default {
				flags = 0x1
			}
			if r.Signed {
				flags |= 1 << 24
			}
			trun := U32(flags, uint32(len(r.Samples)), off+uint32(len(data)))
			for _, s := range r.Samples {
				if !r.Default {
					trun = append(trun, U32(s.Dur, uint32(len(s.Data)), uint32(s.CTS))...)
				}
				data = append(data, s.Data...)
			}
			parts = append(parts, Box("traf", append(traf, Box("trun", trun))...))
		}
		return Box("moof", parts...), data
	}
	moof, _ := build(0)
	moof, data := build(uint32(len(moof)) + 8)
	return append(moof, Box("mdat", data)...)
}

// NAL is a NAL unit with its 4-byte length, as in an avc1 sample.
func NAL(b ...byte) []byte { return append(U32(uint32(len(b))), b...) }
