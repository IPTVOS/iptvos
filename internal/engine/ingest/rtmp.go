package ingest

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
)

// The RTMP side: a small server for publishers only. The simple handshake,
// the chunk stream, and of the commands connect, createStream and publish;
// the stream key is the name that is published. Nothing is ever played back.
//
// Before the key is accepted a connection has rtmpFirst for its first byte
// and handshakeTime in all, rtmpStreamsPre chunk streams, and rtmpCommandMax
// for all its unfinished messages together. After it a message (a picture)
// may have rtmpMessageMax and all unfinished messages rtmpAssembleMax, in
// rtmpStreams chunk streams. Memory is set aside as the bytes come, never
// for what a header announces, and a large buffer is given back after its
// message (rtmpKeep).

const (
	rtmpCommandMax  = 64 << 10
	rtmpMessageMax  = 4 << 20
	rtmpAssembleMax = 6 << 20
	rtmpStreamsPre  = 8
	rtmpStreams     = 16
	rtmpKeep        = 256 << 10
	rtmpReadStep    = 64 << 10
	rtmpWindow      = 2500000
	rtmpIdle        = 10 * time.Second // a publisher that sends nothing for so long is gone
)

// rtmpFirst is how long a new connection has for its first byte (a variable
// for tests): one that says nothing holds its place only so long.
var rtmpFirst = 2 * time.Second

var errRTMP = errors.New("rtmp: protocol error")

type rtmpListener struct {
	s      *Server
	ln     net.Listener
	mu     sync.Mutex
	conns  map[net.Conn]bool
	pend   map[*rtmpConn]struct{} // without an accepted key yet
	closed bool
}

func listenRTMP(s *Server, addr string) (listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return serveRTMP(s, ln), nil
}

func serveRTMP(s *Server, ln net.Listener) listener {
	l := &rtmpListener{s: s, ln: ln, conns: map[net.Conn]bool{}, pend: map[*rtmpConn]struct{}{}}
	go l.accept()
	return l
}

func (l *rtmpListener) file() (*os.File, error) { return upgrade.File(l.ln) }

func (l *rtmpListener) addr() string { return l.ln.Addr().String() }

func (l *rtmpListener) close() {
	l.ln.Close()
	l.mu.Lock()
	l.closed = true
	for c := range l.conns {
		c.Close()
	}
	l.mu.Unlock()
}

func (l *rtmpListener) accept() {
	for {
		c, err := l.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond) // out of file descriptors, say
			continue
		}
		ap, _ := netip.ParseAddrPort(c.RemoteAddr().String())
		ip := ap.Addr().Unmap()
		if l.s.lim.blocked(ip) {
			c.Close()
			continue
		}
		// The pending have a number of places, per address and in all. A new
		// connection takes the place of the oldest one: a place cannot be
		// held by saying nothing. Addresses whose key was accepted lately
		// have places of their own.
		rc := &rtmpConn{s: l.s, c: c, ip: ip, at: time.Now(), good: l.s.lim.isGood(ip), br: bufio.NewReaderSize(c, 16<<10),
			chunkIn: 128, maxMsg: rtmpCommandMax, streams: map[uint32]*chunkStream{}}
		rc.settled = sync.OnceFunc(func() {
			l.mu.Lock()
			delete(l.pend, rc)
			l.mu.Unlock()
			l.s.lim.shut(ip)
		})
		var mine, pool int
		var oldMine, oldPool *rtmpConn
		l.mu.Lock()
		for p := range l.pend {
			if limKey(p.ip) == limKey(ip) {
				if mine++; oldMine == nil || p.at.Before(oldMine.at) {
					oldMine = p
				}
			}
			if p.good == rc.good {
				if pool++; oldPool == nil || p.at.Before(oldPool.at) {
					oldPool = p
				}
			}
		}
		l.mu.Unlock()
		if mine >= maxPerAddr {
			oldMine.giveWay()
			if oldMine.good == rc.good {
				pool--
			}
		}
		if limit := map[bool]int{false: maxPending, true: goodPending}[rc.good]; pool >= limit {
			oldPool.giveWay()
		}
		if !l.s.lim.open(ip) {
			c.Close()
			continue
		}
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			l.s.lim.shut(ip)
			c.Close()
			return
		}
		l.conns[c], l.pend[rc] = true, struct{}{}
		l.mu.Unlock()
		go func() {
			defer func() {
				rc.settled()
				c.Close()
				if rc.pub != nil {
					rc.pub.end()
				}
				l.mu.Lock()
				delete(l.conns, c)
				l.mu.Unlock()
			}()
			defer l.s.guard("rtmp")
			rc.serve()
		}()
	}
}

type chunkStream struct {
	ts     uint32
	delta  uint32
	length uint32
	typ    uint8
	stream uint32
	ext    bool
	buf    []byte
}

type rtmpConn struct {
	s       *Server
	c       net.Conn
	ip      netip.Addr
	at      time.Time // accepted
	good    bool      // its address had an accepted key lately
	br      *bufio.Reader
	settled func()      // the key was accepted, or the connection ended: no longer pending
	keyed   atomic.Bool // its key is being looked at: it no longer gives way
	away    atomic.Bool

	chunkIn   int
	maxMsg    int
	streams   map[uint32]*chunkStream
	assembled int // bytes of unfinished messages
	read      uint64
	acked     uint64

	pub *publisher
	mux *flvMux
	app string
}

// giveWay ends a pending connection for a newer one, unless its key is
// being looked at just now.
func (c *rtmpConn) giveWay() {
	if c.away.CompareAndSwap(false, true) && !c.keyed.Load() {
		c.settled()
		c.c.Close()
	}
}

func (c *rtmpConn) full(b []byte) error {
	n, err := io.ReadFull(c.br, b)
	c.read += uint64(n)
	return err
}

func (c *rtmpConn) serve() {
	_ = c.c.SetDeadline(time.Now().Add(min(rtmpFirst, handshakeTime)))
	if _, err := c.br.Peek(1); err != nil {
		return
	}
	_ = c.c.SetDeadline(c.at.Add(handshakeTime))
	if c.handshake() != nil {
		return
	}
	for {
		if c.pub != nil {
			_ = c.c.SetReadDeadline(time.Now().Add(rtmpIdle))
		}
		if err := c.readChunk(); err != nil {
			return
		}
		if c.read-c.acked >= rtmpWindow/2 {
			c.acked = c.read
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], uint32(c.read))
			if c.send(2, 3, 0, b[:]) != nil {
				return
			}
		}
	}
}

// handshake is the plain one: the server's own block, and the client's sent
// back.
func (c *rtmpConn) handshake() error {
	var c01 [1537]byte
	if err := c.full(c01[:]); err != nil {
		return err
	}
	if c01[0] != 3 {
		return errRTMP
	}
	out := make([]byte, 1+1536+1536)
	out[0] = 3
	copy(out[1+1536:], c01[1:])
	if _, err := c.c.Write(out); err != nil {
		return err
	}
	var c2 [1536]byte
	return c.full(c2[:])
}

// readChunk reads one chunk; a message it completes is handled.
func (c *rtmpConn) readChunk() error {
	var h [11]byte
	if err := c.full(h[:1]); err != nil {
		return err
	}
	format, id := h[0]>>6, uint32(h[0]&0x3F)
	switch id {
	case 0:
		if err := c.full(h[:1]); err != nil {
			return err
		}
		id = 64 + uint32(h[0])
	case 1:
		if err := c.full(h[:2]); err != nil {
			return err
		}
		id = 64 + uint32(h[0]) + uint32(h[1])<<8
	}
	cs := c.streams[id]
	if cs == nil {
		most := rtmpStreams
		if c.pub == nil {
			most = rtmpStreamsPre
		}
		if format != 0 || len(c.streams) >= most {
			return errRTMP
		}
		cs = &chunkStream{}
		c.streams[id] = cs
	}
	first := len(cs.buf) == 0 // the chunk starts a message
	if format < 3 && !first {
		return errRTMP
	}
	var field uint32
	switch format {
	case 0:
		if err := c.full(h[:11]); err != nil {
			return err
		}
		field = uint32(h[0])<<16 | uint32(h[1])<<8 | uint32(h[2])
		cs.length, cs.typ = uint32(h[3])<<16|uint32(h[4])<<8|uint32(h[5]), h[6]
		cs.stream = binary.LittleEndian.Uint32(h[7:11])
	case 1:
		if err := c.full(h[:7]); err != nil {
			return err
		}
		field = uint32(h[0])<<16 | uint32(h[1])<<8 | uint32(h[2])
		cs.length, cs.typ = uint32(h[3])<<16|uint32(h[4])<<8|uint32(h[5]), h[6]
	case 2:
		if err := c.full(h[:3]); err != nil {
			return err
		}
		field = uint32(h[0])<<16 | uint32(h[1])<<8 | uint32(h[2])
	}
	if format < 3 {
		cs.ext = field == 0xFFFFFF
	}
	if cs.ext { // also before every further chunk of the message
		if err := c.full(h[:4]); err != nil {
			return err
		}
		field = binary.BigEndian.Uint32(h[:4])
	}
	if first {
		switch format {
		case 0:
			cs.ts, cs.delta = field, field
		case 1, 2:
			cs.delta = field
			cs.ts += field
		case 3:
			cs.ts += cs.delta
		}
		if int(cs.length) > c.maxMsg {
			return errRTMP
		}
	}
	n := min(int(cs.length)-len(cs.buf), c.chunkIn)
	most := rtmpAssembleMax
	if c.pub == nil {
		most = rtmpCommandMax
	}
	if c.assembled += n; c.assembled > most {
		return errRTMP
	}
	for n > 0 { // the buffer grows with what has come
		k, at := min(n, rtmpReadStep), len(cs.buf)
		cs.buf = slices.Grow(cs.buf, k)[:at+k]
		if err := c.full(cs.buf[at:]); err != nil {
			return err
		}
		n -= k
	}
	if len(cs.buf) < int(cs.length) {
		return nil
	}
	c.assembled -= len(cs.buf)
	msg := cs.buf
	if cs.buf = cs.buf[:0]; cap(msg) > rtmpKeep {
		cs.buf = nil
	}
	return c.message(cs.typ, cs.ts, msg)
}

// send writes a message in chunks of the default size.
func (c *rtmpConn) send(chunk uint8, typ uint8, stream uint32, payload []byte) error {
	b := make([]byte, 0, 12+len(payload)+len(payload)/128+1)
	b = append(b, chunk, 0, 0, 0, byte(len(payload)>>16), byte(len(payload)>>8), byte(len(payload)), typ)
	b = binary.LittleEndian.AppendUint32(b, stream)
	for len(payload) > 0 {
		n := min(len(payload), 128)
		b = append(b, payload[:n]...)
		if payload = payload[n:]; len(payload) > 0 {
			b = append(b, 0xC0|chunk)
		}
	}
	_ = c.c.SetWriteDeadline(time.Now().Add(handshakeTime))
	_, err := c.c.Write(b)
	return err
}

func (c *rtmpConn) message(typ uint8, ts uint32, b []byte) error {
	switch typ {
	case 1: // set chunk size
		if len(b) < 4 {
			return errRTMP
		}
		n := int(binary.BigEndian.Uint32(b) & 0x7FFFFFFF)
		if n < 1 {
			return errRTMP
		}
		c.chunkIn = n
	case 2: // abort: the unfinished message of a chunk stream is dropped
		if len(b) >= 4 {
			if cs := c.streams[binary.BigEndian.Uint32(b)]; cs != nil {
				c.assembled -= len(cs.buf)
				cs.buf = cs.buf[:0]
			}
		}
	case 20:
		return c.command(b)
	case 17: // a command in AMF3's envelope
		if len(b) > 0 {
			return c.command(b[1:])
		}
	case 8, 9:
		if c.pub == nil {
			return errRTMP
		}
		c.pub.heard.Store(time.Now().UnixNano())
		if typ == 8 {
			c.mux.audio(ts, b)
		} else {
			c.mux.video(ts, b)
		}
	}
	return nil // acknowledgements, user control, metadata: nothing to do
}

func (c *rtmpConn) command(b []byte) error {
	vals, _ := amfDecode(b) // what could be read is enough when the name and the number are there
	if len(vals) < 2 {
		return errRTMP
	}
	name, _ := vals[0].(string)
	txn, _ := vals[1].(float64)
	switch name {
	case "connect":
		if len(vals) > 2 {
			if o, ok := vals[2].(amfObject); ok {
				c.app, _ = o["app"].(string)
			}
		}
		var w [5]byte
		binary.BigEndian.PutUint32(w[:], rtmpWindow)
		w[4] = 2
		if err := c.send(2, 5, 0, w[:4]); err != nil {
			return err
		}
		if err := c.send(2, 6, 0, w[:]); err != nil {
			return err
		}
		return c.send(3, 20, 0, amfEncode("_result", txn,
			amfPairs{"fmsVer", "FMS/3,0,1,123", "capabilities", 31.0},
			amfPairs{"level", "status", "code", "NetConnection.Connect.Success", "description", "Connection succeeded.", "objectEncoding", 0.0}))
	case "releaseStream", "FCPublish":
		return c.send(3, 20, 0, amfEncode("_result", txn, nil))
	case "createStream":
		return c.send(3, 20, 0, amfEncode("_result", txn, nil, 1.0))
	case "publish":
		if c.pub != nil {
			return errRTMP
		}
		key := ""
		if len(vals) > 3 {
			key, _ = vals[3].(string)
		}
		return c.publish(key)
	case "FCUnpublish", "deleteStream", "closeStream", "play":
		return io.EOF
	}
	return nil
}

// publish checks the stream key. Every refusal gets the same answer.
func (c *rtmpConn) publish(key string) error {
	key, _, _ = strings.Cut(key, "?")
	if key == "" { // an address without an application: the key is its only part
		key = c.app[strings.LastIndexByte(c.app, '/')+1:]
	}
	if c.keyed.Store(true); c.away.Load() {
		return errRTMP
	}
	p, err := c.s.admit(claim{proto: RTMP, key: key, addr: c.ip, end: func() { c.c.Close() }})
	if err != nil {
		_ = c.send(5, 20, 1, amfEncode("onStatus", 0.0, nil,
			amfPairs{"level", "error", "code", "NetStream.Publish.Denied", "description", "Refused."}))
		return err
	}
	c.pub, c.mux = p, &flvMux{p: p}
	c.maxMsg = rtmpMessageMax
	c.settled()
	_ = c.c.SetDeadline(time.Time{})
	return c.send(5, 20, 1, amfEncode("onStatus", 0.0, nil,
		amfPairs{"level", "status", "code", "NetStream.Publish.Start", "description", "Publishing."}))
}
