package tstest

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/pion/rtp"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// RTSPOptions describe the stream of an RTSPServer.
type RTSPOptions struct {
	// File is an MPEG-TS file (testdata/*.ts: FFmpeg test patterns) whose
	// H.264 or H.265 video and AAC or MPEG-1 audio are served, looped. Empty:
	// a synthetic H.264 stream (pic_order_cnt_type 2, filler slices) with
	// filler AAC frames.
	File string
	// MPEGTS serves Gen's MPEG-TS as one MP2T/90000 track instead.
	MPEGTS bool
	// FPS and FrameSize (bytes per video frame) shape the synthetic stream
	// (default 25 and 4000: 800 kbit/s).
	FPS       int
	FrameSize int
	// NoKeyframes sends the synthetic stream without its IDR frames.
	NoKeyframes bool
	// TLS makes it an RTSPS server.
	TLS *tls.Config
	// User and Pass, when set, are required (basic or digest).
	User, Pass string
	// Status answers DESCRIBE with this status for a path (e.g. 404).
	Status map[string]int
}

// RTSPServer is an in-process RTSP server for tests. Every path serves the
// same stream, paced in real time.
type RTSPServer struct {
	Addr string

	opt     RTSPOptions
	srv     *gortsplib.Server
	stream  *gortsplib.ServerStream
	video   *description.Media
	audio   *description.Media
	units   []unit
	trk     tracks
	loopDur int64 // 90 kHz
	paused  atomic.Bool
	sent    atomic.Int64
	reqs    atomic.Int32
	mu      sync.Mutex
	lastReq *base.Request
	stop    chan struct{}
	done    chan struct{}
}

// unit is one access unit (or a batch of TS packets) to send.
type unit struct {
	audio bool
	pts   int64 // 90 kHz
	data  [][]byte
}

// StartRTSP starts a server on 127.0.0.1.
func StartRTSP(o RTSPOptions) (*RTSPServer, error) {
	if o.FPS <= 0 {
		o.FPS = 25
	}
	if o.FrameSize <= 0 {
		o.FrameSize = 4000
	}
	s := &RTSPServer{opt: o, stop: make(chan struct{}), done: make(chan struct{})}
	desc, err := s.load()
	if err != nil {
		return nil, err
	}
	s.srv = &gortsplib.Server{Handler: s, RTSPAddress: "127.0.0.1:0", TLSConfig: o.TLS,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	if err := s.srv.Start(); err != nil {
		return nil, err
	}
	s.Addr = s.srv.NetListener().Addr().String()
	s.stream = &gortsplib.ServerStream{Server: s.srv, Desc: desc}
	if err := s.stream.Initialize(); err != nil {
		s.srv.Close()
		return nil, err
	}
	go s.pump()
	return s, nil
}

// URL is the address of a path, with user info when given.
func (s *RTSPServer) URL(userinfo, path string) string {
	scheme := "rtsp"
	if s.opt.TLS != nil {
		scheme = "rtsps"
	}
	if userinfo != "" {
		userinfo += "@"
	}
	return fmt.Sprintf("%s://%s%s/%s", scheme, userinfo, s.Addr, path)
}

// Pause stops (true) or resumes (false) sending packets; the session stays.
func (s *RTSPServer) Pause(p bool) { s.paused.Store(p) }

// Sent counts the RTP packets written.
func (s *RTSPServer) Sent() int64 { return s.sent.Load() }

// Describes counts the DESCRIBE requests.
func (s *RTSPServer) Describes() int { return int(s.reqs.Load()) }

// LastDescribe is the last DESCRIBE request.
func (s *RTSPServer) LastDescribe() *base.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastReq
}

// Close stops the server and ends every session.
func (s *RTSPServer) Close() {
	close(s.stop)
	<-s.done
	s.stream.Close()
	s.srv.Close()
}

func (s *RTSPServer) auth(c *gortsplib.ServerConn, req *base.Request) (*base.Response, error) {
	if s.opt.User != "" && !c.VerifyCredentials(req, s.opt.User, s.opt.Pass) {
		return &base.Response{StatusCode: base.StatusUnauthorized}, liberrors.ErrServerAuth{}
	}
	return nil, nil
}

// OnDescribe implements gortsplib.ServerHandlerOnDescribe.
func (s *RTSPServer) OnDescribe(ctx *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	s.reqs.Add(1)
	s.mu.Lock()
	s.lastReq = ctx.Request
	s.mu.Unlock()
	if res, err := s.auth(ctx.Conn, ctx.Request); res != nil {
		return res, nil, err
	}
	if st := s.opt.Status[strings.TrimPrefix(ctx.Path, "/")]; st != 0 {
		return &base.Response{StatusCode: base.StatusCode(st)}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, s.stream, nil
}

// OnSetup implements gortsplib.ServerHandlerOnSetup.
func (s *RTSPServer) OnSetup(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	if res, err := s.auth(ctx.Conn, ctx.Request); res != nil {
		return res, nil, err
	}
	return &base.Response{StatusCode: base.StatusOK}, s.stream, nil
}

// OnPlay implements gortsplib.ServerHandlerOnPlay.
func (s *RTSPServer) OnPlay(*gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	return &base.Response{StatusCode: base.StatusOK}, nil
}

// encoder turns one unit into RTP packets.
type encoder func([][]byte) ([]*rtp.Packet, error)

func (s *RTSPServer) load() (*description.Session, error) {
	switch {
	case s.opt.MPEGTS:
		return s.loadTS()
	case s.opt.File != "":
		return s.loadFile()
	}
	return s.loadSynthetic()
}

// tracks are the encoders and clock rates of a server; set by load.
type tracks struct {
	videoEnc, audioEnc   encoder
	videoRate, audioRate int
}

func (s *RTSPServer) loadTS() (*description.Session, error) {
	f := &format.MPEGTS{}
	enc, err := f.CreateEncoder()
	if err != nil {
		return nil, err
	}
	s.video = &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{f}}
	s.setEncoders(func(d [][]byte) ([]*rtp.Packet, error) { return enc.Encode(d) }, nil, 90000, 0)
	return &description.Session{Medias: []*description.Media{s.video}}, nil
}

func (s *RTSPServer) loadSynthetic() (*description.Session, error) {
	sps := syntheticSPS()
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	vf := &format.H264{PayloadTyp: 96, SPS: sps, PPS: pps, PacketizationMode: 1}
	af := &format.MPEG4Audio{PayloadTyp: 97, SizeLength: 13, IndexLength: 3, IndexDeltaLength: 3,
		Config: &mpeg4audio.AudioSpecificConfig{Type: mpeg4audio.ObjectTypeAACLC, SampleRate: 48000, ChannelCount: 2}}
	if err := s.encoders(vf, af); err != nil {
		return nil, err
	}
	frame := int64(90000 / s.opt.FPS)
	gop := s.opt.FPS
	var apts int64
	for i := 0; i < gop*2; i++ {
		pts := int64(i) * frame
		var au [][]byte
		if i%gop == 0 && !s.opt.NoKeyframes {
			au = [][]byte{sps, pps, slice(5, s.opt.FrameSize)}
		} else {
			au = [][]byte{slice(1, s.opt.FrameSize)}
		}
		s.units = append(s.units, unit{pts: pts, data: au})
		for ; apts < pts+frame; apts += 1024 * 90000 / 48000 {
			s.units = append(s.units, unit{audio: true, pts: apts, data: [][]byte{filler(200)}})
		}
	}
	s.loopDur = int64(gop*2) * frame
	return &description.Session{Medias: []*description.Media{s.video, s.audio}}, nil
}

func (s *RTSPServer) loadFile() (*description.Session, error) {
	fh, err := os.Open(s.opt.File)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	r := &mpegts.Reader{R: bufio.NewReader(fh)}
	if err := r.Initialize(); err != nil {
		return nil, err
	}
	var vf, af format.Format
	var first int64 = -1
	var auTicks int64 // duration of one audio frame
	add := func(audio bool, pts int64, data [][]byte) {
		if first < 0 && !audio {
			first = pts
		}
		if first < 0 || pts < first {
			return // audio before the first video frame
		}
		cp := make([][]byte, len(data))
		for i, d := range data {
			cp[i] = append([]byte(nil), d...)
		}
		s.units = append(s.units, unit{audio: audio, pts: pts - first, data: cp})
	}
	for _, tr := range r.Tracks() {
		switch c := tr.Codec.(type) {
		case *tscodecs.H264:
			vf = &format.H264{PayloadTyp: 96, PacketizationMode: 1}
			r.OnDataH264(tr, func(pts, _ int64, au [][]byte) error { add(false, pts, au); return nil })
		case *tscodecs.H265:
			vf = &format.H265{PayloadTyp: 96}
			r.OnDataH265(tr, func(pts, _ int64, au [][]byte) error { add(false, pts, au); return nil })
		case *tscodecs.MPEG4Audio:
			cfg := c.Config
			af = &format.MPEG4Audio{PayloadTyp: 97, SizeLength: 13, IndexLength: 3, IndexDeltaLength: 3, Config: &cfg}
			auTicks = 1024 * 90000 / int64(cfg.SampleRate)
			r.OnDataMPEG4Audio(tr, func(pts int64, aus [][]byte) error { add(true, pts, aus); return nil })
		case *tscodecs.MPEG1Audio:
			af = &format.MPEG1Audio{}
			auTicks = 1152 * 90000 / 48000 // the test files have 48 kHz
			// one frame per unit: gortsplib's MPEG-1 audio encoder steps the
			// RTP time of later packets in samples, not in 90 kHz
			r.OnDataMPEG1Audio(tr, func(pts int64, fr [][]byte) error {
				for i, f := range fr {
					add(true, pts+int64(i)*auTicks, [][]byte{f})
				}
				return nil
			})
		}
	}
	for {
		if err := r.Read(); err != nil {
			break
		}
	}
	if vf == nil {
		return nil, fmt.Errorf("%s: no video", s.opt.File)
	}
	// The units stay in file order (video in decode order); a loop lasts
	// until the end of the last video and the last audio frame.
	for _, u := range s.units {
		if u.audio {
			s.loopDur = max(s.loopDur, u.pts+int64(len(u.data))*auTicks)
		} else {
			s.loopDur = max(s.loopDur, u.pts+90000/25)
		}
	}
	if err := s.encoders(vf, af); err != nil {
		return nil, err
	}
	medias := []*description.Media{s.video}
	if s.audio != nil {
		medias = append(medias, s.audio)
	}
	return &description.Session{Medias: medias}, nil
}

func (s *RTSPServer) encoders(vf, af format.Format) error {
	var ve, ae encoder
	switch f := vf.(type) {
	case *format.H264:
		e, err := f.CreateEncoder()
		if err != nil {
			return err
		}
		ve = e.Encode
	case *format.H265:
		e, err := f.CreateEncoder()
		if err != nil {
			return err
		}
		ve = e.Encode
	}
	s.video = &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{vf}}
	rate := 0
	switch f := af.(type) {
	case *format.MPEG4Audio:
		e, err := f.CreateEncoder()
		if err != nil {
			return err
		}
		ae, rate = e.Encode, f.ClockRate()
	case *format.MPEG1Audio:
		e, err := f.CreateEncoder()
		if err != nil {
			return err
		}
		ae, rate = e.Encode, f.ClockRate()
	}
	if af != nil {
		s.audio = &description.Media{Type: description.MediaTypeAudio, Formats: []format.Format{af}}
	}
	s.setEncoders(ve, ae, 90000, rate)
	return nil
}

func (s *RTSPServer) setEncoders(ve, ae encoder, vr, ar int) {
	s.trk = tracks{videoEnc: ve, audioEnc: ae, videoRate: vr, audioRate: ar}
}

// pumpTS sends Gen's MPEG-TS, seven packets per RTP packet, one frame
// every frame time.
func (s *RTSPServer) pumpTS() {
	g := &Gen{FPS: s.opt.FPS}
	frame := g.FrameTicks()
	start := time.Now()
	for i := int64(0); ; i++ {
		if wait := time.Until(start.Add(time.Duration(i*frame) * time.Second / 90000)); wait > 0 {
			select {
			case <-s.stop:
				return
			case <-time.After(wait):
			}
		}
		b := g.Next()
		if s.paused.Load() {
			continue
		}
		var pkts [][]byte
		for j := 0; j+ts.PacketSize <= len(b); j += ts.PacketSize {
			pkts = append(pkts, b[j:j+ts.PacketSize])
		}
		for len(pkts) > 0 {
			k := min(7, len(pkts))
			out, err := s.trk.videoEnc(pkts[:k])
			pkts = pkts[k:]
			if err != nil {
				continue
			}
			for _, p := range out {
				p.Timestamp = uint32(i * frame)
				if s.stream.WritePacketRTP(s.video, p) == nil {
					s.sent.Add(1)
				}
			}
		}
	}
}

// pump sends the units in real time, looping with running timestamps.
func (s *RTSPServer) pump() {
	defer close(s.done)
	if s.opt.MPEGTS {
		s.pumpTS()
		return
	}
	start := time.Now()
	const vBase, aBase = 123456, 654321 // RTP timestamps do not start at 0
	var off int64
	for {
		for _, u := range s.units {
			pts := u.pts + off
			if wait := time.Until(start.Add(time.Duration(pts) * time.Second / 90000)); wait > 0 {
				select {
				case <-s.stop:
					return
				case <-time.After(wait):
				}
			}
			select {
			case <-s.stop:
				return
			default:
			}
			if s.paused.Load() {
				continue
			}
			media, enc, rate, base := s.video, s.trk.videoEnc, s.trk.videoRate, uint32(vBase)
			if u.audio {
				media, enc, rate, base = s.audio, s.trk.audioEnc, s.trk.audioRate, aBase
			}
			pkts, err := enc(u.data)
			if err != nil {
				continue
			}
			for _, p := range pkts {
				p.Timestamp += base + uint32(pts*int64(rate)/90000) // plus the encoder's offset inside the unit
				if s.stream.WritePacketRTP(media, p) == nil {
					s.sent.Add(1)
				}
			}
		}
		off += s.loopDur
	}
}

// syntheticSPS is a baseline H.264 SPS: 320x240, pic_order_cnt_type 2 (no
// reordering, DTS = PTS), frame_mbs_only.
func syntheticSPS() []byte {
	var w bitWriter
	w.bits(0x67, 8) // NAL header: SPS
	w.bits(66, 8)   // profile_idc baseline
	w.bits(0xC0, 8) // constraint flags
	w.bits(30, 8)   // level_idc 3.0
	w.ue(0)         // seq_parameter_set_id
	w.ue(0)         // log2_max_frame_num_minus4
	w.ue(2)         // pic_order_cnt_type
	w.ue(1)         // max_num_ref_frames
	w.bits(0, 1)    // gaps_in_frame_num_value_allowed_flag
	w.ue(19)        // pic_width_in_mbs_minus1
	w.ue(14)        // pic_height_in_map_units_minus1
	w.bits(1, 1)    // frame_mbs_only_flag
	w.bits(1, 1)    // direct_8x8_inference_flag
	w.bits(0, 1)    // frame_cropping_flag
	w.bits(0, 1)    // vui_parameters_present_flag
	w.bits(1, 1)    // rbsp_stop_one_bit
	return w.bytes()
}

// slice is a filler slice NAL unit of type typ (5 IDR, 1 non-IDR) with a
// valid start of its header.
func slice(typ byte, size int) []byte {
	var w bitWriter
	w.bits(uint64(0x60|typ), 8)
	w.ue(0) // first_mb_in_slice
	if typ == 5 {
		w.ue(7) // slice_type I
	} else {
		w.ue(5) // slice_type P
	}
	w.ue(0)      // pic_parameter_set_id
	w.bits(0, 4) // frame_num
	if typ == 5 {
		w.ue(0) // idr_pic_id
	}
	b := w.bytes()
	for len(b) < size {
		b = append(b, 0xA5)
	}
	return b
}

type bitWriter struct {
	b []byte
	n int // bits used in the last byte
}

func (w *bitWriter) bits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n == 0 {
			w.b = append(w.b, 0)
		}
		if v>>uint(i)&1 != 0 {
			w.b[len(w.b)-1] |= 0x80 >> uint(w.n)
		}
		w.n = (w.n + 1) % 8
	}
}

func (w *bitWriter) ue(v uint64) {
	v++
	n := 0
	for x := v; x > 1; x >>= 1 {
		n++
	}
	w.bits(0, n)
	w.bits(v, n+1)
}

func (w *bitWriter) bytes() []byte { return w.b }
