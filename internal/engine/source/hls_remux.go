package source

// HLS segments that are not MPEG-TS: fMP4/CMAF (EXT-X-MAP) and packed
// audio (raw AAC, MP3, AC-3 or E-AC-3 frames after an ID3 tag, RFC 8216
// 3.4) are written as MPEG-TS here, in the process, so everything after the
// reader sees one format. The muxer is the RTSP reader's (mediacommon's
// mpegts.Writer behind tsOut).
//
// Times: both formats name the time of their samples on the presentation's
// timeline (tfdt and edit list; the ID3 timestamp), and the packets carry
// exactly that time modulo 2^33 at 90 kHz. So two renditions stay as far
// apart as their packager put them, whatever format each one has, and the
// merger (hls_mux.go) interleaves them like two MPEG-TS renditions.
//
// Nothing of a segment's size is believed before its bytes are there; what
// is held in memory is bounded by remuxMaxFragment and remuxMaxQueue.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/ac3"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/eac3"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg1audio"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"

	"github.com/IPTVOS/iptvos/internal/engine/fmp4"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

const (
	remuxMaxMoov     = 4 << 20  // an initialization section
	remuxMaxMoof     = 8 << 20  // a movie fragment's header
	remuxMaxFragment = 64 << 20 // from a moof to the end of its samples
	remuxMaxQueue    = 64 << 20 // memory of the samples waiting for the other track's
	remuxMaxAudio    = 8        // audio tracks of one file
	remuxMaxID3      = 1 << 20  // an ID3 tag
	remuxMaxJunk     = 64 << 10 // bytes skipped in a packed audio segment to find a frame
	remuxMaxNALs     = 4096     // NAL units of one access unit
)

// segFormat is a media segment's format.
type segFormat int

const (
	segTS segFormat = iota // also anything unknown: the TS reader looks for packets
	segMP4
	segPacked
)

// sniffSegment tells a segment's format by its first bytes (the extension
// and Content-Type of segments are often wrong). mapped: the playlist has
// an EXT-X-MAP for it.
func sniffSegment(b []byte, mapped bool) segFormat {
	if len(b) > 0 && b[0] == ts.SyncByte {
		return segTS
	}
	if len(b) >= 8 {
		switch string(b[4:8]) {
		case "ftyp", "styp", "moof", "sidx", "moov", "emsg", "prft", "mdat", "free", "skip", "uuid", "ssix":
			return segMP4
		}
	}
	if bytes.HasPrefix(b, []byte("ID3")) {
		return segPacked
	}
	if mapped {
		return segMP4
	}
	if _, ok := parseAudioFrame(b); ok {
		return segPacked
	}
	return segTS
}

// hlsRemux writes one track's fMP4 or packed audio segments as MPEG-TS. It
// lives as long as the track; a joint starts its timing again (reset).
type hlsRemux struct {
	ctx  context.Context
	send func([]byte) bool // hands a batch on; false: the session ended

	out    tsOut
	w      *mpegts.Writer
	layout string // the streams w was made for
	tracks []*remuxTrack
	gone   bool // send returned false
	sent   bool // a batch of the current segment went out
	lead   bool // a frame of the first track went out: others may follow

	// fMP4
	shift   int64  // added to the samples' times (hlsSegment.shift)
	initKey string // the EXT-X-MAP init is from
	init    *fmp4.Init
	next    map[uint32]int64 // decode time after the last fragment per track id
	queued  int              // bytes of samples waiting
	waiting int              // … and how many there are
	held    int              // bytes of the fragments they are part of

	// packed audio
	clock audioClock
	guess func() (int64, bool) // the first frame's time when the segment has none
}

// audioClock counts packed audio's time in samples, so rounding does not
// add up.
type audioClock struct {
	ok      bool
	base    int64 // 90 kHz, not wrapped
	samples int64 // since base
	rate    int64
	frame   int64 // the last frame's length, 90 kHz
}

func (c *audioClock) now() int64 {
	if c.rate == 0 {
		return c.base
	}
	return c.base + c.samples*ts.ClockHz/c.rate
}

// set takes a segment's timestamp (33 bits). One less than a frame away
// from where the last segment ended is that place: packagers round it.
func (c *audioClock) set(t int64) {
	now := c.now()
	d := ts.Diff(t, now&ts.TimeMask)
	if c.ok && d < c.frame && d > -c.frame {
		return
	}
	*c = audioClock{ok: true, base: now + d, rate: c.rate, frame: c.frame}
}

// next is the time of the frame f, and steps past it.
func (c *audioClock) next(f audioFrame) int64 {
	if int64(f.rate) != c.rate {
		c.base, c.samples, c.rate = c.now(), 0, int64(f.rate)
	}
	t := c.now()
	c.samples += int64(f.samples)
	c.frame = int64(f.samples) * ts.ClockHz / c.rate
	return t
}

// remuxTrack is one output stream.
type remuxTrack struct {
	out   *mpegts.Track
	video bool
	h265  bool

	src   *fmp4.Track
	queue []remuxSample
	// back is how much earlier than in the file the samples are decoded:
	// negative composition offsets (trun version 1) show a picture before
	// its decode time, which MPEG-TS cannot say.
	back      int64
	backKnown bool // a whole segment was looked at
	signed    bool // the composition offsets may be negative
	last      int64
	haveLast  bool
	catchUp   bool // back grew while the track runs: its DTS must not go back
}

type remuxSample struct {
	entry    *fmp4.Entry
	dts, pts int64
	data     []byte
}

func newHLSRemux(ctx context.Context, batchN int, send func([]byte) bool) *hlsRemux {
	m := &hlsRemux{ctx: ctx, send: send, next: map[uint32]int64{}}
	m.out.n = batchN
	m.out.sink = func(b []byte) {
		if m.gone {
			PutBatch(b)
			return
		}
		m.sent = true
		m.gone = !m.send(b)
	}
	return m
}

// reset forgets the timeline and the initialization section (a joint: a
// restarted packager may have written another one at the same address).
func (m *hlsRemux) reset() {
	m.initKey, m.init, m.w, m.layout, m.tracks = "", nil, nil, "", nil
	m.lead, m.clock = false, audioClock{}
	m.next = map[uint32]int64{}
	m.begin()
}

// begin drops what an earlier, failed try of a segment left.
func (m *hlsRemux) begin() {
	m.sent = false
	m.out.drop()
	for _, t := range m.tracks {
		t.queue = nil
	}
	m.queued, m.waiting, m.held = 0, 0, 0
}

func deadErr(err error) error      { return &Error{Kind: KindDead, Err: err} }
func transientErr(err error) error { return &Error{Kind: KindTransient, Err: err} }

// mp4Err is a parser error as an *Error: what is not supported is dead,
// damaged data may be whole in the next try.
func mp4Err(err error) error {
	var no fmp4.Unsupported
	if errors.As(err, &no) {
		return deadErr(err)
	}
	return transientErr(err)
}

// setStreams makes the muxer for the tracks, video first (it carries the
// PCR). The muxer stays when the streams are the same ones.
func (m *hlsRemux) setStreams(tracks []*remuxTrack, codecs []tscodecs.Codec) error {
	layout := ""
	for _, c := range codecs {
		switch c := c.(type) {
		case *tscodecs.AC3:
			layout += fmt.Sprintf("ac3/%d ", c.ChannelCount)
		case *tscodecs.EAC3:
			layout += fmt.Sprintf("eac3/%d ", c.ChannelCount)
		default:
			layout += fmt.Sprintf("%T ", c)
		}
	}
	if m.w != nil && m.layout == layout {
		for i, t := range tracks { // another initialization section, the same streams
			o := m.tracks[i]
			t.out, t.back, t.backKnown, t.last, t.haveLast, t.catchUp = o.out, o.back, o.backKnown, o.last, o.haveLast, o.catchUp
		}
		m.tracks = tracks
		return nil
	}
	var all []*mpegts.Track
	for i, t := range tracks {
		t.out = &mpegts.Track{Codec: codecs[i]}
		all = append(all, t.out)
	}
	w := &mpegts.Writer{W: &m.out, Tracks: all}
	if err := w.Initialize(); err != nil {
		return deadErr(err)
	}
	m.w, m.layout, m.tracks, m.lead = w, layout, tracks, false
	m.out.pcrPID, m.out.hasCC, m.out.hasPCR = tracks[0].out.PID, false, false
	return nil
}

// write muxes one frame (an access unit as NAL units, or audio frames as
// they stand in MPEG-TS).
func (m *hlsRemux) write(t *remuxTrack, dts, pts int64, au [][]byte) error {
	if !m.lead {
		if t != m.tracks[0] {
			return nil // nothing before the first picture: the first packets carry the PCR
		}
		m.lead = true
	}
	dts, pts = (dts+m.shift)&ts.TimeMask, (pts+m.shift)&ts.TimeMask
	if t == m.tracks[0] {
		m.out.pcrBefore(dts)
	}
	var err error
	switch {
	case t.h265:
		err = m.w.WriteH265(t.out, pts, dts, au)
	case t.video:
		err = m.w.WriteH264(t.out, pts, dts, au)
	default: // (this one writes any audio frames as they are)
		err = m.w.WriteAC32(t.out, pts, au)
	}
	if err != nil {
		return transientErr(err)
	}
	if m.gone {
		return context.Cause(m.ctx)
	}
	return nil
}

// --- fMP4 ---

// setInit takes an initialization section: a file with a moov box.
func (m *hlsRemux) setInit(key string, file []byte) error {
	for len(file) > 0 {
		typ, h, size, ok, err := fmp4.BoxHeader(file)
		if size < 0 {
			size = int64(len(file))
		}
		if err != nil || !ok || size > int64(len(file)) {
			break
		}
		if typ == "moov" {
			return m.setMoov(key, file[h:size])
		}
		file = file[size:]
	}
	return transientErr(errors.New("the EXT-X-MAP section has no whole moov box"))
}

func (m *hlsRemux) setMoov(key string, moov []byte) error {
	in, err := fmp4.ParseInit(moov)
	if err != nil {
		return mp4Err(err)
	}
	var video, audio []*remuxTrack
	var vc, ac []tscodecs.Codec
	var why error // the first track that cannot be read, per kind
	var noVideo, noAudio error
	for _, t := range in.Tracks {
		if !t.Video && !t.Audio {
			continue // subtitles, metadata
		}
		e, err := t.Usable()
		if err != nil {
			if t.Video && noVideo == nil {
				noVideo = err
			} else if t.Audio && noAudio == nil {
				noAudio = err
			}
			continue
		}
		rt := &remuxTrack{src: t, video: t.Video, h265: e.Codec == fmp4.H265}
		switch e.Codec {
		case fmp4.H264:
			vc = append(vc, &tscodecs.H264{})
		case fmp4.H265:
			vc = append(vc, &tscodecs.H265{})
		case fmp4.AAC:
			ac = append(ac, &tscodecs.MPEG4Audio{Config: e.AAC})
		case fmp4.MP3:
			ac = append(ac, &tscodecs.MPEG1Audio{})
		case fmp4.AC3:
			ac = append(ac, &tscodecs.AC3{SampleRate: e.Rate, ChannelCount: e.Channels})
		case fmp4.EAC3:
			ac = append(ac, &tscodecs.EAC3{SampleRate: e.Rate, ChannelCount: e.Channels})
		}
		if t.Video {
			video = append(video, rt)
		} else {
			audio = append(audio, rt)
		}
	}
	// a kind of track that is there but cannot be read ends the source: a
	// channel without its picture or sound must say why
	if len(video) == 0 && noVideo != nil {
		why = noVideo
	} else if len(audio) == 0 && noAudio != nil {
		why = noAudio
	}
	if why != nil {
		return mp4Err(why)
	}
	if len(video)+len(audio) == 0 {
		return deadErr(errors.New("the fMP4 segments have no video or audio track"))
	}
	if len(video) > 1 {
		video, vc = video[:1], vc[:1]
	}
	if len(audio) > remuxMaxAudio {
		audio, ac = audio[:remuxMaxAudio], ac[:remuxMaxAudio]
	}
	if err := m.drain(true); err != nil { // (a moov inside a segment)
		return err
	}
	if err := m.setStreams(append(video, audio...), append(vc, ac...)); err != nil {
		return err
	}
	m.initKey, m.init = key, in
	return nil
}

// readUpTo appends n bytes of r to b; it allocates as they come.
func readUpTo(b *bytes.Buffer, r io.Reader, n int64) error {
	got, err := io.CopyN(b, r, n)
	if err == io.EOF && got < n {
		return io.ErrUnexpectedEOF
	}
	return err
}

// mp4 reads one fMP4 segment; at is its offset in the file (a byte range).
func (m *hlsRemux) mp4(r io.Reader, at int64) error {
	m.begin()
	boxes := 0
	for {
		// a box header: 8 bytes, 16 with a long size
		var buf bytes.Buffer
		if n, err := io.CopyN(&buf, r, 8); err != nil {
			if err == io.EOF && n == 0 {
				break
			}
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return segErr(err)
		}
		typ, header, size, ok, err := fmp4.BoxHeader(buf.Bytes())
		if err == nil && !ok {
			if err := readUpTo(&buf, r, 8); err != nil {
				return segErr(err)
			}
			typ, header, size, _, err = fmp4.BoxHeader(buf.Bytes())
		}
		if err != nil {
			return transientErr(err)
		}
		boxes++
		switch typ {
		case "moov", "moof":
			most := int64(remuxMaxMoof)
			if typ == "moov" {
				most = remuxMaxMoov
			}
			if size < 0 || size > most {
				return transientErr(fmt.Errorf("a %s box of %d bytes", typ, size))
			}
			if err := readUpTo(&buf, r, size-int64(header)); err != nil {
				return segErr(err)
			}
			if typ == "moov" { // a segment that initializes itself
				if err := m.setMoov("", buf.Bytes()[header:]); err != nil {
					return err
				}
				at += size
				continue
			}
			if m.init == nil {
				return deadErr(errors.New("fMP4 segments without an initialization section (EXT-X-MAP)"))
			}
			f, err := m.init.ParseFragment(buf.Bytes()[header:], size, at, m.next)
			if err != nil {
				return mp4Err(err)
			}
			if f.End > remuxMaxFragment {
				return transientErr(fmt.Errorf("a movie fragment of %d bytes", f.End))
			}
			// the samples' bytes, in whatever boxes follow; then on from
			// the end of the last box they reach into
			end := size
			for end < f.End {
				have := int64(buf.Len())
				if have < end+16 { // (a box at the end of the file may be shorter)
					if _, err := io.CopyN(&buf, r, end+16-have); err != nil && err != io.EOF {
						return segErr(err)
					}
				}
				if int64(buf.Len()) < end {
					return segErr(io.ErrUnexpectedEOF)
				}
				_, _, bs, ok, err := fmp4.BoxHeader(buf.Bytes()[end:])
				if err != nil {
					return transientErr(err)
				}
				if !ok {
					return segErr(io.ErrUnexpectedEOF)
				}
				if bs < 0 { // to the end of the file
					end = -1
					break
				}
				end += bs
			}
			if short := f.End - int64(buf.Len()); short > 0 {
				if err := readUpTo(&buf, r, short); err != nil {
					return segErr(err)
				}
			}
			data := buf.Bytes()
			if err := m.fragment(f, data); err != nil {
				return err
			}
			if err := m.drain(false); err != nil {
				return err
			}
			if end < 0 {
				_, err := io.Copy(io.Discard, r)
				if err != nil {
					return segErr(err)
				}
				continue
			}
			have := int64(len(data))
			if have > end { // the start of the next box was read already
				r = io.MultiReader(bytes.NewReader(data[end:]), r)
			} else if _, err := io.CopyN(io.Discard, r, end-have); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return segErr(err)
			}
			at += end
		default:
			if size < 0 {
				if _, err := io.Copy(io.Discard, r); err != nil {
					return segErr(err)
				}
				continue
			}
			rest := size - int64(buf.Len())
			if rest < 0 {
				return transientErr(errors.New("a damaged box"))
			}
			if _, err := io.CopyN(io.Discard, r, rest); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return segErr(err)
			}
			at += size
		}
	}
	if boxes == 0 {
		return transientErr(errors.New("an empty fMP4 segment"))
	}
	// (boxes without a fragment are no failure: FFmpeg writes such a first
	// segment when it puts the fragment into the EXT-X-MAP file)
	return m.drain(true)
}

// segErr keeps an *Error and the context's end, and makes anything else
// transient.
func segErr(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return transientErr(errors.New("the segment ends in the middle of a box or frame"))
	}
	return transientErr(err)
}

// fragment queues a fragment's samples.
func (m *hlsRemux) fragment(f *fmp4.Fragment, data []byte) error {
	before := m.waiting
	defer func() {
		if m.waiting > before {
			m.held += len(data)
		}
	}()
	for _, run := range f.Runs {
		var t *remuxTrack
		for _, o := range m.tracks {
			if o.src == run.Track {
				t = o
			}
		}
		if t == nil {
			continue // a track that is not read
		}
		if run.Entry.Err != "" {
			return deadErr(run.Entry.Err)
		}
		usable, err := t.src.Usable()
		if err != nil || usable.Codec != run.Entry.Codec {
			return deadErr(errors.New("the fMP4 segments change the codec inside a track"))
		}
		t.signed = t.signed || run.Signed
		for _, s := range run.Samples {
			if s.Size == 0 || s.Offset < 0 || s.Offset+int64(s.Size) > int64(len(data)) {
				continue
			}
			dts, pts := t.src.Times(s)
			if early := dts - pts; early > t.back && early < 10*ts.ClockHz {
				t.back = early
				t.catchUp = t.haveLast
			}
			t.queue = append(t.queue, remuxSample{entry: run.Entry, dts: dts, pts: pts, data: data[s.Offset : s.Offset+int64(s.Size)]})
			m.queued += int(s.Size)
			m.waiting++
		}
	}
	return nil
}

// drain muxes the queued samples in the order of their decode times. Until
// the segment's end (final) it stops when a track has none left: that
// track's next samples may come before the others'.
func (m *hlsRemux) drain(final bool) error {
	defer m.compact()
	over := m.held+m.waiting*remuxSampleCost > remuxMaxQueue
	if !final && !over {
		for _, t := range m.tracks {
			if t.video && t.signed && !t.backKnown {
				return nil // how early its pictures are shown is known after the segment
			}
		}
	}
	at := make([]int, len(m.tracks))
	var err error
	for err == nil {
		var best *remuxTrack
		bi := 0
		empty := false
		for i, t := range m.tracks {
			if at[i] == len(t.queue) {
				empty = true
				continue
			}
			if best == nil || t.queue[at[i]].dts-t.back < best.queue[at[bi]].dts-best.back {
				best, bi = t, i
			}
		}
		if best == nil || empty && !final && !over {
			break
		}
		s := best.queue[at[bi]]
		at[bi]++
		m.queued -= len(s.data)
		m.waiting--
		err = m.sample(best, s)
	}
	for i, t := range m.tracks {
		if t.queue = t.queue[at[i]:]; len(t.queue) == 0 {
			t.queue = nil // lets the fragment's bytes go
		}
		if final && t.haveLast {
			t.backKnown = true
		}
	}
	if err == nil {
		m.out.flush()
		if m.gone {
			err = context.Cause(m.ctx)
		}
	}
	return err
}

// remuxSampleCost is what a waiting sample takes beside its bytes.
const remuxSampleCost = 128

// compact copies the waiting samples out of their fragments when those are
// mostly something else (sent already, or never a sample): a few bytes must
// not keep many megabytes.
func (m *hlsRemux) compact() {
	if m.waiting == 0 {
		m.held = 0
		return
	}
	if m.held <= 2*m.queued+1<<20 {
		return
	}
	for _, t := range m.tracks {
		for i := range t.queue {
			t.queue[i].data = bytes.Clone(t.queue[i].data)
		}
	}
	m.held = m.queued
}

// sample muxes one sample.
func (m *hlsRemux) sample(t *remuxTrack, s remuxSample) error {
	if !t.video {
		b := s.data
		if s.entry.Codec == fmp4.AAC {
			if len(b) > 0x1FFF-7 {
				return nil // does not fit an ADTS frame
			}
			c := s.entry.AAC
			adts, err := mpeg4audio.ADTSPackets{{Type: c.Type, SampleRate: c.SampleRate, ChannelConfig: c.ChannelConfig, AU: b}}.Marshal()
			if err != nil {
				return transientErr(err)
			}
			b = adts
		}
		return m.write(t, s.pts, s.pts, [][]byte{b})
	}
	au := accessUnit(s.entry, s.data)
	if len(au) == 0 {
		return nil // damaged: the decoder misses a picture, as after a lost packet
	}
	dts, pts := s.dts-t.back, s.pts
	if t.catchUp {
		if t.haveLast && dts <= t.last && t.last-dts < 10*ts.ClockHz {
			dts = t.last + 1
		} else {
			t.catchUp = false
		}
	}
	t.last, t.haveLast = dts, true
	return m.write(t, dts, max(pts, dts), au)
}

// accessUnit splits a video sample into its NAL units, without access unit
// delimiters (the muxer writes its own), and puts the parameter sets of
// the sample entry before a picture that decoding can start on, unless it
// brings its own. nil: the sample is damaged.
func accessUnit(e *fmp4.Entry, b []byte) [][]byte {
	h265 := e.Codec == fmp4.H265
	streamType := uint8(0x1B)
	if h265 {
		streamType = 0x24
	}
	au := make([][]byte, 0, 8)
	key, vcl := false, false
	sps, pps, vps := false, false, !h265
	for len(b) > 0 {
		if len(b) < e.NALSize || len(au) == remuxMaxNALs {
			return nil
		}
		n := uint64(0)
		for _, c := range b[:e.NALSize] {
			n = n<<8 | uint64(c)
		}
		b = b[e.NALSize:]
		if n > uint64(len(b)) {
			return nil
		}
		nal := b[:n]
		b = b[n:]
		if h265 && n < 2 || n == 0 {
			continue
		}
		var typ byte
		if h265 {
			typ = nal[0] >> 1 & 0x3F
			switch typ {
			case 32:
				vps = true
			case 33:
				sps = true
			case 34:
				pps = true
			case 35:
				continue
			}
			vcl = vcl || typ < 32
		} else {
			typ = nal[0] & 0x1F
			switch typ {
			case 7:
				sps = true
			case 8:
				pps = true
			case 9:
				continue
			}
			vcl = vcl || typ >= 1 && typ <= 5
		}
		if !key {
			// the engine's own rule (the normalizer starts viewers by it)
			start := append([]byte{0, 0, 1}, nal[:min(len(nal), 256)]...)
			_, key = ts.KeyStart(streamType, start)
		}
		au = append(au, nal)
	}
	if !vcl {
		return nil
	}
	if key && !(sps && pps && vps) && len(e.Params) > 0 {
		au = append(append(make([][]byte, 0, len(e.Params)+len(au)), e.Params...), au...)
	}
	return au
}

// --- packed audio ---

// audioFrame is the header of one packed audio frame.
type audioFrame struct {
	codec    fmp4.Codec
	size     int
	samples  int // 0: belongs to the frame before it (an E-AC-3 dependent substream)
	rate     int
	channels int
	adts     mpeg4audio.AudioSpecificConfig
}

var adtsRates = [13]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// audioHeader is how many bytes parseAudioFrame needs.
const audioHeader = 10

// parseAudioFrame reads the frame header at the start of b.
func parseAudioFrame(b []byte) (f audioFrame, ok bool) {
	if len(b) < audioHeader {
		return f, false
	}
	switch {
	case b[0] == 0xFF && b[1]&0xF6 == 0xF0: // ADTS (ISO/IEC 14496-3, 1.A.2.2)
		ri := b[2] >> 2 & 0x0F
		f = audioFrame{codec: fmp4.AAC, size: int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5), samples: 1024 * (int(b[6]&3) + 1)}
		if int(ri) >= len(adtsRates) || f.size < 8 {
			return f, false
		}
		f.rate, f.channels = adtsRates[ri], int(b[2]&1)<<2|int(b[3]>>6)
		f.adts = mpeg4audio.AudioSpecificConfig{Type: mpeg4audio.ObjectType(b[2]>>6 + 1), SampleRate: f.rate, ChannelConfig: uint8(f.channels)}
		return f, true
	case b[0] == 0xFF && b[1]&0xE0 == 0xE0:
		if b[1]&0x18 == 0 || b[1]&0x18 == 8 { // MPEG-2.5 and reserved
			return f, false
		}
		var h mpeg1audio.FrameHeader
		if h.Unmarshal(b) != nil {
			return f, false
		}
		f = audioFrame{codec: fmp4.MP3, size: h.FrameLen(), samples: h.SampleCount(), rate: h.SampleRate}
	case b[0] == 0x0B && b[1] == 0x77 && b[5]>>3 <= 10:
		var s ac3.SyncInfo
		if s.Unmarshal(b) != nil {
			return f, false
		}
		f = audioFrame{codec: fmp4.AC3, size: s.FrameSize(), samples: 1536, rate: s.SampleRate(), channels: 2} // (the count is only a hint in the PMT)
	case b[0] == 0x0B && b[1] == 0x77:
		var s eac3.SyncInfo
		if s.Unmarshal(b) != nil {
			return f, false
		}
		f = audioFrame{codec: fmp4.EAC3, size: s.FrameSize(), samples: 256 * s.NumBlocks(), rate: s.SampleRate(), channels: s.ChannelCount()}
		if s.Strmtyp == 1 {
			f.samples = 0
		}
	}
	return f, f.size >= audioHeader && f.rate > 0
}

// readID3 reads the ID3v2 tag at the start of r and returns the timestamp
// of its first sample (RFC 8216 3.4), if it has one.
func readID3(r *bufio.Reader) (t int64, ok bool, err error) {
	h, err := r.Peek(10)
	if err != nil {
		return 0, false, segErr(io.ErrUnexpectedEOF)
	}
	version, flags := h[3], h[5]
	size := int64(syncsafe(h[6:10]))
	if size > remuxMaxID3 {
		return 0, false, transientErr(errors.New("an ID3 tag over 1 MB"))
	}
	_, _ = r.Discard(10)
	var buf bytes.Buffer
	if err := readUpTo(&buf, r, size); err != nil {
		return 0, false, segErr(err)
	}
	if flags&0x10 != 0 { // a footer
		if _, err := r.Discard(10); err != nil {
			return 0, false, segErr(err)
		}
	}
	t, ok = id3Timestamp(version, flags, buf.Bytes())
	return t, ok, nil
}

func syncsafe(b []byte) uint32 {
	return uint32(b[0]&0x7F)<<21 | uint32(b[1]&0x7F)<<14 | uint32(b[2]&0x7F)<<7 | uint32(b[3]&0x7F)
}

// id3Timestamp finds the PRIV frame with the MPEG-TS timestamp in a tag's
// frames (ID3v2.3 and 2.4).
func id3Timestamp(version, flags byte, b []byte) (int64, bool) {
	const owner = "com.apple.streaming.transportStreamTimestamp\x00"
	length := func(b []byte) uint64 {
		if version >= 4 {
			return uint64(syncsafe(b))
		}
		return uint64(binary.BigEndian.Uint32(b))
	}
	if flags&0x40 != 0 { // an extended header (2.3 does not count its own size field)
		if len(b) < 4 {
			return 0, false
		}
		n := length(b)
		if version < 4 {
			n += 4
		}
		if n > uint64(len(b)) {
			return 0, false
		}
		b = b[n:]
	}
	for len(b) >= 10 && b[0] != 0 {
		id, n := string(b[:4]), length(b[4:8])
		b = b[10:]
		if n > uint64(len(b)) {
			return 0, false
		}
		if body := b[:n]; id == "PRIV" && bytes.HasPrefix(body, []byte(owner)) && len(body) >= len(owner)+8 {
			return int64(binary.BigEndian.Uint64(body[len(owner):]) & ts.TimeMask), true
		}
		b = b[n:]
	}
	return 0, false
}

// packedStream makes the muxer for a packed audio stream.
func (m *hlsRemux) packedStream(f audioFrame) error {
	var c tscodecs.Codec
	switch f.codec {
	case fmp4.AAC:
		c = &tscodecs.MPEG4Audio{Config: f.adts}
	case fmp4.MP3:
		c = &tscodecs.MPEG1Audio{}
	case fmp4.AC3:
		c = &tscodecs.AC3{SampleRate: f.rate, ChannelCount: f.channels}
	case fmp4.EAC3:
		c = &tscodecs.EAC3{SampleRate: f.rate, ChannelCount: f.channels}
	}
	m.initKey, m.init = "", nil // the next fMP4 segment sets its tracks again
	return m.setStreams([]*remuxTrack{{}}, []tscodecs.Codec{c})
}

// segment reads one segment of a format sniffSegment found. A try that
// fails before anything went out leaves the timing as it was, for the next
// one.
func (m *hlsRemux) segment(format segFormat, r *bufio.Reader, at int64) error {
	next, clock := maps.Clone(m.next), m.clock
	var err error
	if format == segPacked {
		err = m.packed(r)
	} else {
		err = m.mp4(r, at)
	}
	if err != nil && !m.sent {
		m.next, m.clock = next, clock
	}
	return err
}

// packed reads one packed audio segment.
func (m *hlsRemux) packed(r *bufio.Reader) error {
	m.begin()
	timed := false
	var pend []byte // the frame being collected (with its dependent substreams)
	var pendAt int64
	flush := func() error {
		if pend == nil {
			return nil
		}
		b := pend
		pend = nil
		return m.write(m.tracks[0], pendAt, pendAt, [][]byte{b})
	}
	frames, junk := 0, 0
	for {
		b, err := r.Peek(audioHeader)
		if err != nil && err != io.EOF {
			return segErr(err)
		}
		if len(b) < audioHeader {
			break
		}
		if string(b[:3]) == "ID3" {
			t, ok, err := readID3(r)
			if err != nil {
				return err
			}
			if ok && frames == 0 {
				timed = true
				m.clock.set(t)
			}
			continue
		}
		f, ok := parseAudioFrame(b)
		if !ok {
			if junk++; junk > remuxMaxJunk {
				return transientErr(errors.New("no audio frames in a packed audio segment"))
			}
			_, _ = r.Discard(1)
			continue
		}
		data, err := r.Peek(f.size)
		if err != nil {
			if err == io.EOF {
				break // a frame cut short at the end
			}
			return segErr(err)
		}
		if frames == 0 {
			if f.samples == 0 {
				_, _ = r.Discard(f.size)
				continue
			}
			if err := m.packedStream(f); err != nil {
				return err
			}
			if !timed && !m.clock.ok {
				m.clock.ok = true // without a timestamp: on from the last segment, the first one where guess says
				if m.guess != nil {
					if t, ok := m.guess(); ok {
						m.clock.base = t
					}
				}
			}
		}
		frames++
		if f.samples == 0 {
			if len(pend) < remuxMaxJunk {
				pend = append(pend, data...)
			}
		} else {
			if err := flush(); err != nil {
				return err
			}
			pend = append(make([]byte, 0, len(data)), data...)
			pendAt = m.clock.next(f)
		}
		_, _ = r.Discard(f.size)
	}
	if frames == 0 {
		return transientErr(errors.New("no audio frames in a packed audio segment"))
	}
	if err := flush(); err != nil {
		return err
	}
	m.out.flush()
	if m.gone {
		return context.Cause(m.ctx)
	}
	return nil
}
