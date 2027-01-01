// Package fmp4 reads fragmented MP4 (ISO/IEC 14496-12, CMAF) as HLS sources
// carry it: the initialization section (moov) and the movie fragments
// (moof). It only finds the samples, their times and their codec
// configuration; the media bytes are the caller's.
//
// Everything here reads untrusted input. Sizes are checked against the
// bytes that are there before they are used, and the counts that a few
// bytes can claim (samples, tracks, sample entries, parameter sets) are
// bounded by the constants below.
package fmp4

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
)

// Bounds.
const (
	maxTracks     = 32
	maxEntries    = 16       // sample entries of a track
	maxParamSets  = 64       // parameter sets of a sample entry
	maxParamBytes = 16 << 10 // and their bytes together
	maxSamples    = 20_000   // samples of one moof (minutes of video)
	maxTime       = 1 << 60  // a decode time or edit, in any timescale
	maxOffset     = 1 << 40  // a data offset in the file
)

var errBad = errors.New("damaged MP4 data")

// Unsupported is why a well-formed file cannot be read (a codec, encryption).
type Unsupported string

func (u Unsupported) Error() string { return string(u) }

// Codec is a sample entry's codec.
type Codec uint8

// The codecs that are read.
const (
	None Codec = iota
	H264
	H265
	AAC
	AC3
	EAC3
	MP3
)

// Entry is one sample entry (stsd): a codec and its configuration.
type Entry struct {
	Codec Codec
	// Err is why samples of this entry cannot be read ("" when they can).
	Err Unsupported
	// Params are the parameter sets of H264 and H265, in the order they go
	// before a keyframe; empty when they are only in the samples (avc3, hev1).
	Params [][]byte
	// NALSize is the size of the length before each NAL unit: 1, 2 or 4.
	NALSize  int
	AAC      mpeg4audio.AudioSpecificConfig
	Channels int
	Rate     int
}

// Track is one track of an initialization section.
type Track struct {
	ID        uint32
	Video     bool
	Audio     bool
	Timescale uint32
	Entries   []Entry
	// MediaTime is where the edit list starts the track's media (in
	// Timescale), Empty the empty edit before it (in the movie's
	// MovieScale): a sample is shown at its composition time - MediaTime +
	// Empty.
	MediaTime  int64
	Empty      int64
	MovieScale uint32

	defEntry, defDur, defSize uint32 // trex
}

// Init is an initialization section.
type Init struct {
	Tracks []*Track
}

// Sample is one sample of a fragment.
type Sample struct {
	DTS    int64 // decode time in the track's timescale
	CTS    int64 // composition offset
	Dur    uint32
	Offset int64 // of its data, from the start of the moof box
	Size   uint32
}

// Run is the samples of one track run (trun).
type Run struct {
	Track   *Track
	Entry   *Entry
	Signed  bool // composition offsets may be negative (trun version 1)
	Samples []Sample
}

// BoxHeader reads a box header: its type, the size of the header and of
// the whole box (-1: to the end of the file). ok is false while b is too
// short; an impossible size is an error.
func BoxHeader(b []byte) (typ string, header int, size int64, ok bool, err error) {
	if len(b) < 8 {
		return "", 0, 0, false, nil
	}
	typ = string(b[4:8])
	size, header = int64(binary.BigEndian.Uint32(b)), 8
	switch size {
	case 0:
		return typ, header, -1, true, nil
	case 1:
		if len(b) < 16 {
			return "", 0, 0, false, nil
		}
		v := binary.BigEndian.Uint64(b[8:])
		if v > maxOffset {
			return "", 0, 0, false, errBad
		}
		size, header = int64(v), 16
	}
	if size < int64(header) {
		return "", 0, 0, false, errBad
	}
	return typ, header, size, true, nil
}

// boxes calls f for every box in b (the body of a container).
func boxes(b []byte, f func(typ string, body []byte) error) error {
	for len(b) >= 8 {
		typ, h, size, ok, err := BoxHeader(b)
		if err != nil || !ok {
			return errBad
		}
		if size < 0 {
			size = int64(len(b))
		}
		if size > int64(len(b)) {
			return errBad
		}
		if err := f(typ, b[h:size]); err != nil {
			return err
		}
		b = b[size:]
	}
	return nil
}

func u16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func u32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
func u64(b []byte) uint64 { return binary.BigEndian.Uint64(b) }

// ParseInit reads the body of a moov box.
func ParseInit(moov []byte) (*Init, error) {
	in := &Init{}
	scale := uint32(0)
	type trex struct{ entry, dur, size uint32 }
	defs := map[uint32]trex{}
	err := boxes(moov, func(typ string, b []byte) error {
		switch typ {
		case "mvhd":
			at := 12
			if len(b) > 0 && b[0] == 1 {
				at = 20
			}
			if len(b) < at+4 {
				return errBad
			}
			scale = u32(b[at:])
		case "trak":
			if len(in.Tracks) == maxTracks {
				return fmt.Errorf("more than %d tracks: %w", maxTracks, errBad)
			}
			t := &Track{}
			if err := t.parse(b); err != nil {
				return err
			}
			for _, o := range in.Tracks {
				if o.ID == t.ID {
					return fmt.Errorf("two tracks with one id: %w", errBad)
				}
			}
			in.Tracks = append(in.Tracks, t)
		case "mvex":
			return boxes(b, func(typ string, b []byte) error {
				if typ != "trex" {
					return nil
				}
				if len(b) < 24 {
					return errBad
				}
				if len(defs) < maxTracks {
					defs[u32(b[4:])] = trex{u32(b[8:]), u32(b[12:]), u32(b[16:])}
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(in.Tracks) == 0 {
		return nil, fmt.Errorf("no tracks: %w", errBad)
	}
	for _, t := range in.Tracks {
		d := defs[t.ID]
		t.defEntry, t.defDur, t.defSize = max(d.entry, 1), d.dur, d.size
		if t.MovieScale = scale; scale == 0 {
			t.Empty = 0
		}
	}
	return in, nil
}

func (t *Track) parse(trak []byte) error {
	var stsd []byte
	err := boxes(trak, func(typ string, b []byte) error {
		switch typ {
		case "tkhd":
			at := 12
			if len(b) > 0 && b[0] == 1 {
				at = 20
			}
			if len(b) < at+4 {
				return errBad
			}
			t.ID = u32(b[at:])
		case "edts":
			return boxes(b, func(typ string, b []byte) error {
				if typ == "elst" {
					return t.edits(b)
				}
				return nil
			})
		case "mdia":
			return boxes(b, func(typ string, b []byte) error {
				switch typ {
				case "mdhd":
					at := 12
					if len(b) > 0 && b[0] == 1 {
						at = 20
					}
					if len(b) < at+4 {
						return errBad
					}
					t.Timescale = u32(b[at:])
				case "hdlr":
					if len(b) < 12 {
						return errBad
					}
					h := string(b[8:12])
					t.Video, t.Audio = h == "vide", h == "soun"
				case "minf":
					return boxes(b, func(typ string, b []byte) error {
						if typ != "stbl" {
							return nil
						}
						return boxes(b, func(typ string, b []byte) error {
							if typ == "stsd" {
								stsd = b
							}
							return nil
						})
					})
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if t.ID == 0 || t.Timescale == 0 {
		return fmt.Errorf("a track without id or timescale: %w", errBad)
	}
	if t.Video || t.Audio {
		return t.sampleEntries(stsd)
	}
	return nil
}

// edits reads an edit list: the empty edits at its start and the first edit
// with media. Later edits have no meaning for a live stream.
func (t *Track) edits(b []byte) error {
	if len(b) < 8 {
		return errBad
	}
	size := 12
	if b[0] == 1 {
		size = 20
	}
	n := int64(u32(b[4:]))
	b = b[8:]
	for ; n > 0 && len(b) >= size; n-- {
		var dur, media int64
		if size == 20 {
			d := u64(b)
			if d > maxTime {
				return errBad
			}
			dur, media = int64(d), int64(u64(b[8:]))
		} else {
			dur, media = int64(u32(b)), int64(int32(u32(b[4:])))
		}
		b = b[size:]
		if media >= 0 {
			if media > maxTime {
				return errBad
			}
			t.MediaTime = media
			return nil
		}
		if t.Empty += dur; t.Empty > maxTime {
			return errBad
		}
	}
	return nil
}

func (t *Track) sampleEntries(b []byte) error {
	if len(b) < 8 {
		return fmt.Errorf("a track without sample entries: %w", errBad)
	}
	version := b[0]
	err := boxes(b[8:], func(typ string, b []byte) error {
		if len(t.Entries) == maxEntries {
			return fmt.Errorf("more than %d sample entries: %w", maxEntries, errBad)
		}
		var e Entry
		var err error
		if t.Video {
			err = e.video(typ, b)
		} else {
			err = e.audio(typ, b, version)
		}
		var no Unsupported
		if errors.As(err, &no) {
			e.Codec, e.Err, err = None, no, nil
		}
		t.Entries = append(t.Entries, e)
		return err
	})
	if err == nil && len(t.Entries) == 0 {
		err = fmt.Errorf("a track without sample entries: %w", errBad)
	}
	return err
}

// Usable is the first entry that can be read; without one, why not.
func (t *Track) Usable() (*Entry, error) {
	for i := range t.Entries {
		if t.Entries[i].Err == "" {
			return &t.Entries[i], nil
		}
	}
	if len(t.Entries) == 0 {
		return nil, errBad
	}
	return nil, t.Entries[0].Err
}

// name is a four-character code as text for an error message.
func name(typ string) string { return fmt.Sprintf("%q", typ) }

// encrypted names the protection scheme of an encv or enca entry.
func encrypted(b []byte) Unsupported {
	scheme := ""
	_ = boxes(b, func(typ string, b []byte) error {
		if typ != "sinf" {
			return nil
		}
		return boxes(b, func(typ string, b []byte) error {
			if typ == "schm" && len(b) >= 8 {
				scheme = ", scheme " + name(string(b[4:8]))
			}
			return nil
		})
	})
	return Unsupported("encrypted fMP4/CMAF segments (DRM, common encryption" + scheme + ") are not supported")
}

func (e *Entry) video(typ string, b []byte) error {
	const fixed = 78 // SampleEntry and VisualSampleEntry fields
	if len(b) < fixed {
		return errBad
	}
	b = b[fixed:]
	conf := ""
	switch typ {
	case "avc1", "avc3":
		e.Codec, conf = H264, "avcC"
	case "hvc1", "hev1":
		e.Codec, conf = H265, "hvcC"
	case "encv":
		return encrypted(b)
	default:
		return Unsupported("the video codec " + name(typ) + " in fMP4 segments is not supported (only H.264 and HEVC)")
	}
	err := boxes(b, func(typ string, b []byte) error {
		switch {
		case typ != conf:
			return nil
		case conf == "avcC":
			return e.avcC(b)
		}
		return e.hvcC(b)
	})
	if err == nil && e.NALSize == 0 {
		err = fmt.Errorf("no %s box: %w", conf, errBad)
	}
	return err
}

// param adds a parameter set.
func (e *Entry) param(b []byte) error {
	total := len(b)
	for _, p := range e.Params {
		total += len(p)
	}
	if len(e.Params) == maxParamSets || total > maxParamBytes {
		return fmt.Errorf("too many parameter sets: %w", errBad)
	}
	if len(b) > 0 {
		e.Params = append(e.Params, append([]byte(nil), b...))
	}
	return nil
}

func (e *Entry) nalSize(v byte) error {
	e.NALSize = int(v&3) + 1
	if e.NALSize == 3 {
		return fmt.Errorf("NAL unit lengths of 3 bytes: %w", errBad)
	}
	return nil
}

// avcC reads an AVCDecoderConfigurationRecord (ISO/IEC 14496-15, 5.3.3.1).
func (e *Entry) avcC(b []byte) error {
	if len(b) < 7 || b[0] != 1 {
		return errBad
	}
	e.Params = nil
	if err := e.nalSize(b[4]); err != nil {
		return err
	}
	n := int(b[5] & 0x1F)
	b = b[6:]
	for range 2 { // SPS, then PPS
		for ; n > 0; n-- {
			if len(b) < 2 || len(b)-2 < int(u16(b)) {
				return errBad
			}
			l := 2 + int(u16(b))
			if err := e.param(b[2:l]); err != nil {
				return err
			}
			b = b[l:]
		}
		if len(b) == 0 {
			break
		}
		n = int(b[0])
		b = b[1:]
	}
	return nil
}

// hvcC reads an HEVCDecoderConfigurationRecord (ISO/IEC 14496-15, 8.3.3.1).
func (e *Entry) hvcC(b []byte) error {
	if len(b) < 23 {
		return errBad
	}
	e.Params = nil
	if err := e.nalSize(b[21]); err != nil {
		return err
	}
	arrays := int(b[22])
	b = b[23:]
	var byType [64][][]byte
	for ; arrays > 0; arrays-- {
		if len(b) < 3 {
			return errBad
		}
		typ, n := b[0]&0x3F, int(u16(b[1:]))
		b = b[3:]
		for ; n > 0; n-- {
			if len(b) < 2 || len(b)-2 < int(u16(b)) {
				return errBad
			}
			l := 2 + int(u16(b))
			if len(byType[typ]) < maxParamSets {
				byType[typ] = append(byType[typ], b[2:l])
			}
			b = b[l:]
		}
	}
	for _, typ := range []int{32, 33, 34, 39} { // VPS, SPS, PPS, prefix SEI
		for _, p := range byType[typ] {
			if err := e.param(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// acmodChannels is the channel count of AC-3's audio coding mode.
var acmodChannels = [8]int{2, 1, 2, 3, 3, 4, 4, 5}

func (e *Entry) audio(typ string, b []byte, stsdVersion byte) error {
	fixed := 28 // SampleEntry and AudioSampleEntry fields
	if len(b) < fixed {
		return errBad
	}
	e.Channels, e.Rate = int(u16(b[16:])), int(u32(b[24:])>>16)
	if stsdVersion == 0 { // QuickTime's longer entries
		switch u16(b[8:]) {
		case 1:
			fixed += 16
		case 2:
			fixed += 36
		}
	}
	if len(b) < fixed {
		return errBad
	}
	b = b[fixed:]
	conf := ""
	switch typ {
	case "mp4a":
		conf = "esds"
	case "ac-3":
		e.Codec, conf = AC3, "dac3"
	case "ec-3":
		e.Codec, conf = EAC3, "dec3"
	case ".mp3":
		e.Codec = MP3
		return nil
	case "enca":
		return encrypted(b)
	default:
		return Unsupported("the audio codec " + name(typ) + " in fMP4 segments is not supported (only AAC, AC-3, E-AC-3 and MP3)")
	}
	read := func(typ string, b []byte) error {
		if typ != conf {
			return nil
		}
		switch conf {
		case "esds":
			return e.esds(b)
		case "dac3":
			if len(b) < 3 {
				return errBad
			}
			e.Channels = acmodChannels[b[1]>>3&7] + int(b[1]>>2&1)
		case "dec3":
			if len(b) < 4 {
				return errBad
			}
			e.Channels = acmodChannels[b[3]>>1&7] + int(b[3]&1)
		}
		return nil
	}
	err := boxes(b, func(typ string, b []byte) error {
		if typ == "wave" { // QuickTime keeps the esds in here
			return boxes(b, read)
		}
		return read(typ, b)
	})
	if err == nil && e.Codec == None {
		err = fmt.Errorf("no esds box: %w", errBad)
	}
	return err
}

// descriptor reads one MPEG-4 descriptor (ISO/IEC 14496-1, 8.3.3): its tag,
// its body and what follows it.
func descriptor(b []byte) (tag byte, body, rest []byte, ok bool) {
	if len(b) < 2 {
		return 0, nil, nil, false
	}
	tag = b[0]
	b = b[1:]
	n := 0
	for i := 0; ; i++ {
		if i == 4 || i >= len(b) {
			return 0, nil, nil, false
		}
		n = n<<7 | int(b[i]&0x7F)
		if b[i]&0x80 == 0 {
			b = b[i+1:]
			break
		}
	}
	if n > len(b) {
		return 0, nil, nil, false
	}
	return tag, b[:n], b[n:], true
}

// find returns the body of the first descriptor with a tag.
func find(b []byte, want byte) ([]byte, bool) {
	for {
		tag, body, rest, ok := descriptor(b)
		if !ok {
			return nil, false
		}
		if tag == want {
			return body, true
		}
		b = rest
	}
}

func (e *Entry) esds(b []byte) error {
	if len(b) < 4 {
		return errBad
	}
	es, ok := find(b[4:], 0x03)
	if !ok || len(es) < 3 {
		return errBad
	}
	flags := es[2]
	es = es[3:]
	skip := 0
	if flags&0x80 != 0 {
		skip += 2
	}
	if flags&0x40 != 0 {
		if len(es) <= skip {
			return errBad
		}
		skip += 1 + int(es[skip])
	}
	if flags&0x20 != 0 {
		skip += 2
	}
	if len(es) < skip {
		return errBad
	}
	dc, ok := find(es[skip:], 0x04)
	if !ok || len(dc) < 13 {
		return errBad
	}
	switch dc[0] {
	case 0x69, 0x6B:
		e.Codec = MP3
		return nil
	case 0x40, 0x66, 0x67, 0x68:
	default:
		return Unsupported(fmt.Sprintf("the audio codec mp4a.%02X in fMP4 segments is not supported (only AAC, AC-3, E-AC-3 and MP3)", dc[0]))
	}
	asc, ok := find(dc[13:], 0x05)
	if !ok {
		return fmt.Errorf("no AAC configuration: %w", errBad)
	}
	if err := e.AAC.Unmarshal(asc); err != nil {
		return Unsupported("this AAC variant in fMP4 segments is not supported: " + err.Error())
	}
	// what an ADTS header can say: a rate of the table, a channel
	// configuration, 1024 samples a frame
	if _, err := (mpeg4audio.ADTSPackets{{Type: e.AAC.Type, SampleRate: e.AAC.SampleRate, ChannelConfig: e.AAC.ChannelConfig, AU: []byte{0}}}).Marshal(); err != nil || e.AAC.ChannelConfig == 0 || e.AAC.FrameLengthFlag {
		return Unsupported("this AAC variant in fMP4 segments is not supported (its sample rate, channel layout or frame length does not fit ADTS)")
	}
	e.Codec = AAC
	return nil
}

// Fragment is a parsed moof.
type Fragment struct {
	Runs []Run
	// End is where the last byte of the samples' data ends, from the start
	// of the moof box.
	End int64
}

// ParseFragment reads the body of a moof box. size is the whole box's
// size and at its offset in the file (for the rare absolute data
// offsets). next holds the decode time after the last fragment per track
// id, for a fragment without a tfdt; it is updated. Runs of tracks that in
// does not have are left out.
func (in *Init) ParseFragment(moof []byte, size, at int64, next map[uint32]int64) (*Fragment, error) {
	f := &Fragment{}
	samples := 0
	dataEnd := int64(0) // where the previous traf's data ended
	first := true
	err := boxes(moof, func(typ string, b []byte) error {
		if typ != "traf" {
			return nil
		}
		err := in.traf(f, b, size, at, first, &dataEnd, &samples, next)
		first = false
		return err
	})
	if err != nil {
		return nil, err
	}
	// samples do not share bytes: runs that do would turn a small file
	// into a flood
	total := int64(0)
	for _, r := range f.Runs {
		for _, s := range r.Samples {
			total += int64(s.Size)
		}
	}
	if total > f.End-size {
		return nil, fmt.Errorf("samples that overlap: %w", errBad)
	}
	return f, nil
}

func (in *Init) traf(f *Fragment, traf []byte, size, at int64, first bool, dataEnd *int64, samples *int, next map[uint32]int64) error {
	var tfhd []byte
	dts, haveDTS := int64(0), false
	err := boxes(traf, func(typ string, b []byte) error {
		switch typ {
		case "tfhd":
			tfhd = b
		case "tfdt":
			if len(b) < 8 || b[0] == 1 && len(b) < 12 {
				return errBad
			}
			v := uint64(u32(b[4:]))
			if b[0] == 1 {
				v = u64(b[4:])
			}
			if v > maxTime {
				return errBad
			}
			dts, haveDTS = int64(v), true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(tfhd) < 8 {
		return fmt.Errorf("a track fragment without header: %w", errBad)
	}
	flags, id := u32(tfhd)&0xFFFFFF, u32(tfhd[4:])
	tfhd = tfhd[8:]
	var track *Track
	for _, t := range in.Tracks {
		if t.ID == id {
			track = t
		}
	}
	skipped := track == nil
	if skipped {
		track = &Track{ID: id, Timescale: 1}
	}
	entry, defDur, defSize := track.defEntry, track.defDur, track.defSize
	base := int64(0) // from the start of the moof
	if !first {
		base = *dataEnd
	}
	if flags&0x020000 != 0 { // default-base-is-moof
		base = 0
	}
	if flags&0x000001 != 0 {
		if len(tfhd) < 8 || u64(tfhd) > maxOffset {
			return errBad
		}
		base = int64(u64(tfhd)) - at
		tfhd = tfhd[8:]
	}
	for _, o := range []struct {
		flag uint32
		v    *uint32
	}{{0x2, &entry}, {0x8, &defDur}, {0x10, &defSize}} {
		if flags&o.flag != 0 {
			if len(tfhd) < 4 {
				return errBad
			}
			*o.v = u32(tfhd)
			tfhd = tfhd[4:]
		}
	}
	if !haveDTS {
		dts = next[id]
	}
	pos := base
	err = boxes(traf, func(typ string, b []byte) error {
		if typ != "trun" {
			return nil
		}
		if len(b) < 8 {
			return errBad
		}
		r := Run{Track: track, Signed: b[0] == 1}
		flags, count := u32(b)&0xFFFFFF, int64(u32(b[4:]))
		b = b[8:]
		if flags&0x1 != 0 {
			if len(b) < 4 {
				return errBad
			}
			pos = base + int64(int32(u32(b)))
			b = b[4:]
		}
		if flags&0x4 != 0 { // the first sample's flags
			if len(b) < 4 {
				return errBad
			}
			b = b[4:]
		}
		per := 0
		for _, fl := range []uint32{0x100, 0x200, 0x400, 0x800} {
			if flags&fl != 0 {
				per += 4
			}
		}
		if count > int64(maxSamples-*samples) {
			return fmt.Errorf("more than %d samples in a fragment: %w", maxSamples, errBad)
		}
		if count*int64(per) > int64(len(b)) {
			return errBad
		}
		*samples += int(count)
		if count == 0 {
			return nil
		}
		if !skipped && (track.Video || track.Audio) {
			if entry == 0 || int64(entry) > int64(len(track.Entries)) {
				return fmt.Errorf("a sample entry that is not there: %w", errBad)
			}
			r.Entry = &track.Entries[entry-1]
			r.Samples = make([]Sample, 0, count)
		}
		for range count {
			s := Sample{DTS: dts, Dur: defDur, Size: defSize, Offset: pos}
			if flags&0x100 != 0 {
				s.Dur, b = u32(b), b[4:]
			}
			if flags&0x200 != 0 {
				s.Size, b = u32(b), b[4:]
			}
			if flags&0x400 != 0 {
				b = b[4:]
			}
			if flags&0x800 != 0 {
				if r.Signed {
					s.CTS = int64(int32(u32(b)))
				} else {
					s.CTS = int64(u32(b))
				}
				b = b[4:]
			}
			dts += int64(s.Dur)
			pos += int64(s.Size)
			if r.Entry != nil {
				r.Samples = append(r.Samples, s)
			}
		}
		if r.Entry != nil {
			if r.Samples[0].Offset < size {
				return fmt.Errorf("sample data inside or before its moof: %w", errBad)
			}
			f.End = max(f.End, pos)
			f.Runs = append(f.Runs, r)
		}
		return nil
	})
	if err != nil {
		return err
	}
	*dataEnd = pos
	if !skipped {
		next[id] = dts
	}
	return nil
}

// Ticks converts a time in a timescale to 90 kHz, rounded down.
func Ticks(v int64, scale uint32) int64 {
	s := int64(scale)
	if s == 0 {
		return 0
	}
	q, r := v/s, v%s
	if r < 0 {
		q, r = q-1, r+s
	}
	return q*90000 + r*90000/s
}

// Times are a sample's decode and presentation time on the presentation's
// timeline in 90 kHz (not wrapped to 33 bits, possibly negative).
func (t *Track) Times(s Sample) (dts, pts int64) {
	empty := Ticks(t.Empty, t.MovieScale)
	return Ticks(s.DTS-t.MediaTime, t.Timescale) + empty, Ticks(s.DTS+s.CTS-t.MediaTime, t.Timescale) + empty
}
