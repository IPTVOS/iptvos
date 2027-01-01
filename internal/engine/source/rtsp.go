package source

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/pion/rtp"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// RTSP sources (rtsp://, rtsps://) are read with gortsplib over TCP
// (interleaved RTP) and muxed into MPEG-TS with mediacommon, so the agent's
// pipeline sees the same packet-aligned MPEG-TS as from an HTTP source.
//
// Video: H.264, H.265. Audio: AAC (MPEG-4 audio, RFC 3640), MPEG-1 audio,
// AC-3. An RTSP source that carries MPEG-TS itself (MP2T/90000) is passed
// through as it is. Other tracks are not set up.

// rtspPTSBase moves every timestamp up by 10 s, so DTS (before PTS with B
// frames) and PCR (100 ms before DTS) start positive.
const rtspPTSBase = 10 * ts.ClockHz

// rtspPCRGap is the longest time between two PCRs on the video PID; the
// muxer writes one every third frame, so a slow frame rate gets
// adaptation-field-only PCR packets in between.
const rtspPCRGap = 50 * ts.ClockHz / 1000

// IsRTSP reports whether a source URL is rtsp:// or rtsps://.
func IsRTSP(rawURL string) bool {
	i := strings.Index(rawURL, "://")
	if i < 0 {
		return false
	}
	s := strings.ToLower(rawURL[:i])
	return s == "rtsp" || s == "rtsps"
}

// rtspStatus is the status of an RTSP error response, 0 when there was none.
func rtspStatus(err error) int {
	var bad liberrors.ErrClientBadStatusCode
	if errors.As(err, &bad) {
		return int(bad.Code)
	}
	return 0
}

// runRTSP is Run for rtsp:// and rtsps://.
func (r *Reader) runRTSP(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), batchN int) error {
	u, err := base.ParseURL(spec.URL)
	if err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	errStall := errors.New("stall")
	fail := func(err error) error {
		switch {
		case errors.Is(context.Cause(ctx), errStall):
			return &Error{Kind: KindStall}
		case errors.Is(context.Cause(ctx), errNoOutput):
			return &Error{Kind: KindTransient, Err: errNoOutput}
		case ctx.Err() != nil:
			return &Error{Kind: KindStopped, Err: ctx.Err()}
		}
		if st := rtspStatus(err); st != 0 {
			if st == 404 || st == 410 {
				return &Error{Kind: KindDead, Status: st}
			}
			return &Error{Kind: KindTransient, Status: st}
		}
		return &Error{Kind: KindTransient, Err: err}
	}

	timeout := r.ConnectTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	tcp := gortsplib.ProtocolTCP
	c := &gortsplib.Client{
		Scheme:            u.Scheme,
		Host:              u.Host,
		ReadTimeout:       timeout,
		WriteTimeout:      timeout,
		TLSConfig:         r.RTSPTLS,
		Protocol:          &tcp,
		UserAgent:         rtspUserAgent(spec.UserAgent),
		OnRequest:         rtspHeaders(spec),
		OnTransportSwitch: func(error) {},
		OnPacketsLost:     func(uint64) {},
		OnDecodeError:     func(error) {},
	}
	if r.Resolver != nil {
		c.DialContext = r.Resolver.DialContext
	}
	if err := c.Start(); err != nil {
		return &Error{Kind: KindTransient, Err: err}
	}
	defer c.Close()
	// Stopping (or a stall) closes the client; a request in flight returns.
	stopClose := context.AfterFunc(ctx, c.Close)
	defer stopClose()

	desc, _, err := c.Describe(u)
	if err != nil {
		return fail(err)
	}
	var last atomic.Int64
	m, err := newRTSPMux(c, desc, batchN, sink, &last)
	if err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	for _, md := range m.medias {
		if _, err := c.Setup(desc.BaseURL, md, 0, 0); err != nil {
			return fail(err)
		}
	}
	m.listen()
	if _, err := c.Play(nil); err != nil {
		return fail(err)
	}
	now := sinceStart(time.Now())
	last.Store(now)
	m.out.sent.Store(now)
	go func() {
		// stall: no RTP packet of a used track for the stall time; no
		// output: packets come, but none becomes MPEG-TS (no keyframe, no
		// parameter sets, audio the muxer cannot write) for RTSPNoOutput
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if sinceStart(time.Now())-last.Load() > int64(stall()) {
					cancel(errStall)
					return
				}
				if sinceStart(time.Now())-m.out.sent.Load() > int64(RTSPNoOutput) {
					cancel(errNoOutput)
					return
				}
			}
		}
	}()
	err = c.Wait()
	m.close()
	return fail(err)
}

// rtspHeaders adds the source's cookie and extra headers to every request.
// Headers the client sets itself (CSeq, Session, Transport, authorization
// and the like) are not replaced.
func rtspHeaders(spec Spec) func(*base.Request) {
	extra := map[string]string{}
	for k, v := range spec.Headers {
		extra[http.CanonicalHeaderKey(k)] = v
	}
	if spec.Cookie != "" {
		extra["Cookie"] = spec.Cookie
	}
	return func(req *base.Request) {
	next:
		for k, v := range extra {
			for have := range req.Header {
				if strings.EqualFold(have, k) {
					continue next
				}
			}
			req.Header[k] = base.HeaderValue{v}
		}
	}
}

// rtspMux turns the RTP packets of one session into MPEG-TS.
type rtspMux struct {
	c    *gortsplib.Client
	last *atomic.Int64

	medias []*description.Media

	mu  sync.Mutex
	out tsOut
	w   *mpegts.Writer

	// passthrough: an MP2T track
	tsMedia  *description.Media
	tsFormat *format.MPEGTS

	video       format.Format // *format.H264 or *format.H265, nil without video
	videoMedia  *description.Media
	videoTrack  *mpegts.Track
	sps, pps    []byte
	vps         []byte
	dts264      *h264.DTSExtractor
	dts265      *h265.DTSExtractor
	started     bool // a keyframe went out: audio may follow
	audio       format.Format
	audioMedia  *description.Media
	audioTrack  *mpegts.Track
	audioBroken bool
	decodeVideo func(*rtp.Packet) ([][]byte, error)
	decodeAudio func(*rtp.Packet) ([][]byte, error)
}

// RTSPNoOutput ends an RTSP session (transient) whose packets have made no
// MPEG-TS for this long. A variable for tests.
var RTSPNoOutput = 15 * time.Second

var errNoOutput = errors.New("rtsp: no usable media (no keyframe or parameter sets, or audio that cannot be muxed)")

var errNoTrack = errors.New("rtsp: no supported track (H.264, H.265, AAC, MPEG-1 audio, AC-3 or MPEG-TS)")

func newRTSPMux(c *gortsplib.Client, desc *description.Session, batchN int, sink func([]byte), last *atomic.Int64) (*rtspMux, error) {
	m := &rtspMux{c: c, last: last}
	m.out.n = batchN
	m.out.sink = sink
	for _, md := range desc.Medias {
		for _, f := range md.Formats {
			if tf, ok := f.(*format.MPEGTS); ok && m.tsFormat == nil {
				m.tsMedia, m.tsFormat = md, tf
			}
		}
	}
	if m.tsFormat != nil {
		dec, err := m.tsFormat.CreateDecoder()
		if err != nil {
			return nil, err
		}
		m.decodeVideo = dec.Decode
		m.medias = []*description.Media{m.tsMedia}
		return m, nil
	}
	for _, md := range desc.Medias {
		for _, f := range md.Formats {
			switch f := f.(type) {
			case *format.H264:
				if m.video != nil {
					continue
				}
				dec, err := f.CreateDecoder()
				if err != nil {
					continue
				}
				m.video, m.videoMedia, m.decodeVideo = f, md, dec.Decode
				m.sps, m.pps = f.SPS, f.PPS
				m.videoTrack = &mpegts.Track{Codec: &tscodecs.H264{}}
			case *format.H265:
				if m.video != nil {
					continue
				}
				dec, err := f.CreateDecoder()
				if err != nil {
					continue
				}
				m.video, m.videoMedia, m.decodeVideo = f, md, dec.Decode
				m.vps, m.sps, m.pps = f.VPS, f.SPS, f.PPS
				m.videoTrack = &mpegts.Track{Codec: &tscodecs.H265{}}
			case *format.MPEG4Audio:
				if m.audio != nil || f.Config == nil {
					continue
				}
				dec, err := f.CreateDecoder()
				if err != nil {
					continue
				}
				m.audio, m.audioMedia, m.decodeAudio = f, md, dec.Decode
				m.audioTrack = &mpegts.Track{Codec: &tscodecs.MPEG4Audio{Config: *f.Config}}
			case *format.MPEG1Audio:
				if m.audio != nil {
					continue
				}
				dec, err := f.CreateDecoder()
				if err != nil {
					continue
				}
				m.audio, m.audioMedia, m.decodeAudio = f, md, dec.Decode
				m.audioTrack = &mpegts.Track{Codec: &tscodecs.MPEG1Audio{}}
			case *format.AC3:
				if m.audio != nil {
					continue
				}
				dec, err := f.CreateDecoder()
				if err != nil {
					continue
				}
				m.audio, m.audioMedia, m.decodeAudio = f, md, dec.Decode
				m.audioTrack = &mpegts.Track{Codec: &tscodecs.AC3{SampleRate: f.SampleRate, ChannelCount: f.ChannelCount}}
			}
		}
	}
	var tracks []*mpegts.Track
	if m.video != nil {
		// the video track first: it gets PID 0x100 and carries the PCR
		tracks = append(tracks, m.videoTrack)
		m.medias = append(m.medias, m.videoMedia)
	}
	if m.audio != nil {
		tracks = append(tracks, m.audioTrack)
		if m.audioMedia != m.videoMedia {
			m.medias = append(m.medias, m.audioMedia)
		}
	}
	if len(tracks) == 0 {
		return nil, errNoTrack
	}
	if m.video == nil {
		m.started = true // audio only: the audio PID carries the PCR
	}
	m.w = &mpegts.Writer{W: &m.out, Tracks: tracks}
	if err := m.w.Initialize(); err != nil {
		return nil, err
	}
	if m.videoTrack != nil {
		m.out.pcrPID = m.videoTrack.PID
	}
	return m, nil
}

// listen registers the packet callbacks; call it after Setup.
func (m *rtspMux) listen() {
	if m.tsFormat != nil {
		m.c.OnPacketRTP(m.tsMedia, m.tsFormat, m.onTS)
		return
	}
	if m.video != nil {
		m.c.OnPacketRTP(m.videoMedia, m.video, m.onVideo)
	}
	if m.audio != nil {
		m.c.OnPacketRTP(m.audioMedia, m.audio, m.onAudio)
	}
}

func (m *rtspMux) close() {
	m.mu.Lock()
	m.out.drop()
	m.mu.Unlock()
}

// started gives the stall times a clock that a step of the server's time
// does not move.
var started = time.Now()

func sinceStart(t time.Time) int64 { return int64(t.Sub(started)) }

func (m *rtspMux) touch() { m.last.Store(sinceStart(time.Now())) }

// pts converts a decoded RTP time (clock rate units) to 90 kHz.
func pts90(v int64, rate int) int64 {
	if rate == ts.ClockHz {
		return v + rtspPTSBase
	}
	return v/int64(rate)*ts.ClockHz + v%int64(rate)*ts.ClockHz/int64(rate) + rtspPTSBase
}

func (m *rtspMux) onTS(pkt *rtp.Packet) {
	m.touch()
	pkts, err := m.decodeVideo(pkt)
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range pkts {
		if len(p) == ts.PacketSize && p[0] == ts.SyncByte {
			_, _ = m.out.Write(p)
		}
	}
	m.out.flushAfter(20 * time.Millisecond)
}

func (m *rtspMux) onVideo(pkt *rtp.Packet) {
	m.touch()
	pts, ok := m.c.PacketPTS(m.videoMedia, pkt)
	if !ok {
		return
	}
	au, err := m.decodeVideo(pkt)
	if err != nil || len(au) == 0 {
		return
	}
	pts = pts90(pts, m.video.ClockRate())
	m.mu.Lock()
	defer m.mu.Unlock()
	var dts int64
	switch m.video.(type) {
	case *format.H264:
		au, dts, ok = m.h264(au, pts)
	case *format.H265:
		au, dts, ok = m.h265(au, pts)
	}
	if !ok {
		return
	}
	m.out.pcrBefore(dts)
	switch m.video.(type) {
	case *format.H264:
		err = m.w.WriteH264(m.videoTrack, pts, dts, au)
	case *format.H265:
		err = m.w.WriteH265(m.videoTrack, pts, dts, au)
	}
	if err != nil {
		m.dts264, m.dts265 = nil, nil
		return
	}
	m.started = true
	m.out.flush()
}

// h264 keeps the parameter sets, puts them before every keyframe, waits for
// the first keyframe and computes the DTS.
func (m *rtspMux) h264(au [][]byte, pts int64) ([][]byte, int64, bool) {
	key := h264.IsRandomAccess(au)
	kept := make([][]byte, 0, len(au)+2)
	for _, n := range au {
		switch h264.NALUType(n[0] & 0x1F) {
		case h264.NALUTypeSPS:
			m.sps = keep(m.sps, n)
			continue
		case h264.NALUTypePPS:
			m.pps = keep(m.pps, n)
			continue
		case h264.NALUTypeAccessUnitDelimiter:
			continue
		}
		kept = append(kept, n)
	}
	if len(kept) == 0 {
		return nil, 0, false
	}
	if key {
		if m.sps == nil || m.pps == nil {
			return nil, 0, false
		}
		kept = append([][]byte{m.sps, m.pps}, kept...)
	}
	if m.dts264 == nil {
		if !key {
			return nil, 0, false
		}
		m.dts264 = &h264.DTSExtractor{}
		m.dts264.Initialize()
	}
	dts, err := m.dts264.Extract(kept, pts)
	if err != nil {
		m.dts264 = nil // wait for the next keyframe
		return nil, 0, false
	}
	return kept, dts, true
}

func (m *rtspMux) h265(au [][]byte, pts int64) ([][]byte, int64, bool) {
	key := h265.IsRandomAccess(au)
	kept := make([][]byte, 0, len(au)+3)
	for _, n := range au {
		switch h265.NALUType((n[0] >> 1) & 0x3F) {
		case h265.NALUType_VPS_NUT:
			m.vps = keep(m.vps, n)
			continue
		case h265.NALUType_SPS_NUT:
			m.sps = keep(m.sps, n)
			continue
		case h265.NALUType_PPS_NUT:
			m.pps = keep(m.pps, n)
			continue
		case h265.NALUType_AUD_NUT:
			continue
		}
		kept = append(kept, n)
	}
	if len(kept) == 0 {
		return nil, 0, false
	}
	if key {
		if m.vps == nil || m.sps == nil || m.pps == nil {
			return nil, 0, false
		}
		kept = append([][]byte{m.vps, m.sps, m.pps}, kept...)
	}
	if m.dts265 == nil {
		if !key {
			return nil, 0, false
		}
		m.dts265 = &h265.DTSExtractor{}
		m.dts265.Initialize()
	}
	dts, err := m.dts265.Extract(kept, pts)
	if err != nil {
		m.dts265 = nil
		return nil, 0, false
	}
	return kept, dts, true
}

// keep copies a parameter set when it changed (the decoder's buffers are
// not ours to keep).
func keep(old, n []byte) []byte {
	if bytes.Equal(old, n) {
		return old
	}
	return bytes.Clone(n)
}

func (m *rtspMux) onAudio(pkt *rtp.Packet) {
	m.touch()
	pts, ok := m.c.PacketPTS(m.audioMedia, pkt)
	if !ok {
		return
	}
	aus, err := m.decodeAudio(pkt)
	if err != nil || len(aus) == 0 {
		return
	}
	pts = pts90(pts, m.audio.ClockRate())
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started || m.audioBroken {
		return // nothing before the first video keyframe: the PCR stays on video
	}
	switch m.audio.(type) {
	case *format.MPEG4Audio:
		err = m.w.WriteMPEG4Audio(m.audioTrack, pts, aus)
	case *format.MPEG1Audio:
		err = m.w.WriteMPEG1Audio(m.audioTrack, pts, aus)
	case *format.AC3:
		err = m.w.WriteAC32(m.audioTrack, pts, aus)
	}
	if err != nil {
		// e.g. MPEG-2 (LSF) audio, which the muxer does not write
		m.audioBroken = true
		return
	}
	if m.video == nil {
		m.out.flush()
	}
}

// tsOut collects the muxer's output into batches of whole packets. Batches
// are cut only at a multiple of the packet size, so every packet lies in
// one batch; it watches the PCR and continuity counter of pcrPID.
type tsOut struct {
	n      int
	sink   func([]byte)
	sent   atomic.Int64 // sinceStart of the last batch handed to sink
	b      []byte
	seen   int // bytes of b already inspected
	at     time.Time
	pcrPID uint16
	pcr    int64
	hasPCR bool
	cc     uint8
	hasCC  bool
}

func (o *tsOut) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if o.b == nil {
			o.b = GetBatch(o.n)
			o.seen = 0
		}
		room := o.n*ts.PacketSize - len(o.b)
		k := min(room, len(p))
		o.b = append(o.b, p[:k]...)
		p = p[k:]
		o.inspect()
		if len(o.b) == o.n*ts.PacketSize {
			o.send()
		}
	}
	return total, nil
}

// inspect looks at the packets completed since the last call.
func (o *tsOut) inspect() {
	for o.seen+ts.PacketSize <= len(o.b) {
		pk := o.b[o.seen : o.seen+ts.PacketSize]
		o.seen += ts.PacketSize
		if o.pcrPID == 0 || ts.PID(pk) != o.pcrPID {
			continue
		}
		o.cc, o.hasCC = ts.CC(pk), true
		if v, ok := ts.PCR(pk); ok {
			o.pcr, o.hasPCR = v, true
		}
	}
}

func (o *tsOut) send() {
	if len(o.b) > 0 {
		o.sink(o.b)
		o.at = time.Now()
		o.sent.Store(sinceStart(o.at))
	} else if o.b != nil {
		PutBatch(o.b)
	}
	o.b = nil
}

// flush hands over what is collected (whole packets: the muxer has
// finished an access unit).
func (o *tsOut) flush() { o.send() }

// flushAfter flushes when the last batch went out at least d ago.
func (o *tsOut) flushAfter(d time.Duration) {
	if time.Since(o.at) >= d {
		o.send()
	}
}

func (o *tsOut) drop() {
	if o.b != nil {
		PutBatch(o.b)
		o.b = nil
	}
}

// pcrBefore writes, just before a frame, an adaptation-field-only packet
// with that frame's PCR (the muxer's rule: 100 ms before DTS) on the video
// PID when the last PCR is rtspPCRGap or more behind it. Its continuity
// counter repeats the last one (no payload). When the muxer puts a PCR on
// the frame as well, the two carry the same value.
func (o *tsOut) pcrBefore(dts int64) {
	if !o.hasCC || (o.hasPCR && ts.Diff((dts-9000)&ts.TimeMask, o.pcr) < rtspPCRGap) {
		return
	}
	var pk [ts.PacketSize]byte
	pk[0] = ts.SyncByte
	pk[1] = byte(o.pcrPID>>8) & 0x1F
	pk[2] = byte(o.pcrPID)
	pk[3] = 0x20 | o.cc
	pk[4] = 183
	pk[5] = 0x10
	base := (dts - 9000) & ts.TimeMask // the muxer's PCR is 100 ms before DTS
	pk[6] = byte(base >> 25)
	pk[7] = byte(base >> 17)
	pk[8] = byte(base >> 9)
	pk[9] = byte(base >> 1)
	pk[10] = byte(base<<7) | 0x7E
	pk[11] = 0
	for i := 12; i < ts.PacketSize; i++ {
		pk[i] = 0xFF
	}
	_, _ = o.Write(pk[:])
}

// rtspUserAgent is the same default as the HTTP reader's, so a source sees
// one client name whatever the protocol.
func rtspUserAgent(ua string) string {
	if ua == "" {
		return "Mozilla/5.0"
	}
	return ua
}
