package source

// An HLS session that goes to the next agent process (handoff.go): this
// process begins no further segment, finishes the one it is downloading and
// passes everything that was not played yet on through a local socket. The
// next one plays that, reads the same media playlist and begins with the
// segment after the last one begun here, once this process has downloaded
// everything: no segment is fetched or played twice, and the provider never
// has two segment requests of the session at once.
//
// A session with an audio rendition, or with segments that are written as
// MPEG-TS here (fMP4), has more state than a position: it goes on after a
// joint.

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

type handedHLS struct {
	Begun     int64          `json:"begun"` // the last segment the process before reads
	Media     string         `json:"media"` // the media playlist's address
	Variant   string         `json:"variant,omitempty"`
	Bandwidth int64          `json:"bandwidth,omitempty"`
	Joint     bool           `json:"joint,omitempty"` // it cannot go on exactly (see above)
	Cookies   []handedCookie `json:"cookies,omitempty"`
	Pace      *handedPace    `json:"pace,omitempty"`
}

type handedCookie struct {
	URL   string `json:"url"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// handedPace is an hlsPacer, so that the next process is no further ahead of
// real time.
type handedPace struct {
	PID  uint16 `json:"pid"`
	Base int64  `json:"base"`
	Wall int64  `json:"wall"` // Unix time in ns
	Last int64  `json:"last"`
}

// A frame on the socket: its type, the length of its data, the data.
const (
	frameData  = 'd' // packets
	frameJoint = 'j'
	frameStart = 's' // a segment begins (its number)
	frameEnd   = 'e' // everything was downloaded and passed on

	maxFrame = 1 << 20
)

func writeFrame(w io.Writer, typ byte, data []byte) error {
	var head [5]byte
	head[0] = typ
	binary.BigEndian.PutUint32(head[1:], uint32(len(data)))
	bufs := net.Buffers{head[:], data}
	_, err := bufs.WriteTo(w)
	return err
}

func (s *hlsSession) leaving() bool {
	select {
	case <-s.leave:
		return true
	default:
		return false
	}
}

// halt makes the track's producer stop after the segment it is at.
func (t *hlsTrack) halt() {
	t.mu.Lock()
	t.halted = true
	t.mu.Unlock()
	t.signal()
}

// handOver makes what the next process gets, and this one's end of the
// socket.
func (s *hlsSession) handOver(v *hlsTrack, joint bool, y hlsPlay) (*Handed, net.Conn, error) {
	fds, err := socketpair()
	if err != nil {
		return nil, nil, err
	}
	mine, theirs := os.NewFile(uintptr(fds[0]), "hls-tail"), os.NewFile(uintptr(fds[1]), "hls-tail")
	pipe, err := net.FileConn(mine)
	mine.Close()
	if err != nil {
		theirs.Close()
		return nil, nil, err
	}
	v.mu.Lock()
	media := v.url
	st := &handedHLS{Begun: v.begun, Media: media.String(), Joint: joint}
	v.mu.Unlock()
	s.renewMu.Lock()
	if s.variant.uri != nil {
		st.Variant, st.Bandwidth = s.variant.uri.String(), s.variant.bandwidth
	}
	s.renewMu.Unlock()
	if y.p.ok {
		st.Pace = &handedPace{PID: y.p.pid, Base: y.p.base, Wall: y.p.wall.UnixNano(), Last: y.p.last}
	}
	if s.client.Jar != nil {
		seen := map[string]bool{}
		for _, raw := range []string{s.spec.URL, st.Variant, st.Media} {
			u, err := url.Parse(raw)
			if err != nil || raw == "" {
				continue
			}
			for _, c := range s.client.Jar.Cookies(u) {
				if key := u.Host + "\n" + c.Name; !seen[key] {
					seen[key] = true
					st.Cookies = append(st.Cookies, handedCookie{URL: raw, Name: c.Name, Value: c.Value})
				}
			}
		}
	}
	return &Handed{File: theirs, State: HandedState{Kind: kindHLS, HLS: st}}, pipe, nil
}

func socketpair() ([2]int, error) {
	syscall.ForkLock.RLock() // no exec may inherit it before close-on-exec is set
	defer syscall.ForkLock.RUnlock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	return fds, err
}

// tailWrite: the next process plays what it gets in real time; one that takes
// nothing for this long is gone.
const tailWrite = 30 * time.Second

// passOn sends what the session still has; false: not all of it.
func (s *hlsSession) passOn(pipe net.Conn, left []byte, out <-chan hlsChunk, y *hlsPlay) bool {
	send := func(typ byte, data []byte) bool {
		_ = pipe.SetWriteDeadline(time.Now().Add(tailWrite))
		return writeFrame(pipe, typ, data) == nil
	}
	if len(left) > 0 {
		ok := send(frameData, left)
		PutBatch(left)
		if !ok {
			return false
		}
	}
	for c := range out {
		ok := false
		switch {
		case c.start:
			ok = send(frameStart, binary.BigEndian.AppendUint64(nil, uint64(c.seq)))
		case c.joint:
			*y = hlsPlay{}
			ok = send(frameJoint, nil)
		default:
			y.move(c.b, s.remuxed.Load())
			ok = send(frameData, c.b)
			PutBatch(c.b)
		}
		if !ok {
			return false
		}
	}
	return s.ctx.Err() == nil
}

// hlsFront is what the process before still passes on.
type hlsFront struct {
	played chan struct{} // closed when it went to the sink
	cut    bool          // it was not complete (after played)
}

// goOn takes over what belongs to the whole session and begins to play what
// the process before passes on.
func (s *hlsSession) goOn(from *Handed, depth int, y *hlsPlay, sink func([]byte)) (*hlsFront, error) {
	st := from.State.HLS
	pipe, err := net.FileConn(from.File)
	from.Close()
	if err != nil {
		return nil, err
	}
	for _, c := range st.Cookies {
		if u, err := url.Parse(c.URL); err == nil {
			s.client.Jar.SetCookies(u, []*http.Cookie{{Name: c.Name, Value: c.Value, Path: "/"}})
		}
	}
	if p := st.Pace; p != nil {
		y.p = hlsPacer{ok: true, pid: p.PID, base: p.Base, wall: time.Unix(0, p.Wall), last: p.Last}
	}
	y.decided = true // the process before moved it
	s.resume = s.spec.URL + "\n" + st.Media
	s.begin = make(chan struct{})
	f := &hlsFront{played: make(chan struct{})}
	in := make(chan hlsChunk, depth)
	stop := make(chan struct{})
	go func() { // the session's end ends a Read
		select {
		case <-s.ctx.Done():
		case <-stop:
		}
		pipe.Close()
	}()
	go func() {
		defer close(in)
		defer close(s.begin)
		defer close(stop)
		f.cut = !s.takeTail(pipe, in)
	}()
	go func() {
		defer close(f.played)
		s.deliver(in, sink, y)
	}()
	return f, nil
}

// takeTail reads the frames; false: the process before did not finish.
func (s *hlsSession) takeTail(pipe io.Reader, in chan<- hlsChunk) bool {
	for {
		var head [5]byte
		if _, err := io.ReadFull(pipe, head[:]); err != nil {
			return false
		}
		n := int(binary.BigEndian.Uint32(head[1:]))
		if n > maxFrame {
			return false
		}
		data := make([]byte, 0)
		if head[0] == frameData {
			data = GetBatch(max(s.batchN, n/ts.PacketSize))
		}
		if cap(data) < n {
			data = make([]byte, 0, n)
		}
		data = data[:n]
		if _, err := io.ReadFull(pipe, data); err != nil {
			return false
		}
		var c hlsChunk
		switch {
		case head[0] == frameEnd:
			return true
		case head[0] == frameJoint:
			c.joint = true
		case head[0] == frameStart && n == 8:
			c.start, c.seq = true, int64(binary.BigEndian.Uint64(data))
		case head[0] == frameData && n > 0 && n%ts.PacketSize == 0:
			c.b = data
		default: // a newer process before: not for this one
			continue
		}
		if !s.send(in, c) {
			return false
		}
	}
}

// openFrom opens the playlists for a handed session; exact: it is the same
// media playlist, and the session goes on by its numbers.
func (s *hlsSession) openFrom(st *handedHLS) (video, audio *hlsOpened, exact bool, err error) {
	if u, perr := url.Parse(st.Media); perr == nil && !st.Joint {
		vs, m, err := s.load(u, 0)
		if err == nil && vs == nil && m.refuse == "" {
			if v, err := url.Parse(st.Variant); err == nil && st.Variant != "" {
				s.variant = hlsVariant{uri: v, bandwidth: st.Bandwidth}
			}
			return &hlsOpened{media: m, url: u}, nil, true, nil
		}
		if errors.Is(err, ErrNeedsWorker) || s.ctx.Err() != nil {
			return nil, nil, false, err
		}
	}
	video, audio, err = s.open(nil)
	return video, audio, false, err
}

// startAfter queues the segments after the last one begun in the process
// before; false: the playlist does not go on there.
func (t *hlsTrack) startAfter(m *hlsMedia, begun int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	from, n := begun+1-m.seq, int64(len(m.segs))
	if from < 0 || from > n+hlsLiveSegments {
		return false
	}
	t.target, t.ended, t.last = m.target, m.ended, m
	if from < n {
		t.queue = append(t.queue, m.segs[from:]...)
	}
	t.begun, t.lastSeq = begun, max(begun, m.seq+n-1) // (a second server of the source may lag behind)
	return true
}
