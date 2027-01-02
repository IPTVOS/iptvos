package ingest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/maphash"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
)

// The SRT side: a listener for senders in live mode (the caller sends
// MPEG-TS), written here because the shared port with one key per channel,
// the refusals the operator sees and the limits below need the handshake
// itself. It does what a receiver must: the handshake of version 5 with the
// stream id and the key material, acknowledgements with the round trip,
// loss reports until a packet is too late, the sender's key changes,
// keep-alive and shutdown. It never sends data.
//
// Nothing is kept for a sender before it proved its address (the cookie of
// the first handshake step, which is answered with a packet of the same
// size) and its key; an answer is never larger than what it answers, and
// acknowledgements and loss reports go to admitted senders only. A
// connection keeps at most srtRing packets that wait for an earlier one.

const (
	srtHeader     = 16
	srtHandshake  = 48
	srtMaxPacket  = 1500
	srtRing       = 8192 // packets a connection may hold behind a gap (a power of two)
	srtQueue      = 1024 // datagrams waiting for a connection's goroutine
	srtTick       = 10 * time.Millisecond
	srtIdle       = 5 * time.Second // nothing from the sender: it is gone
	srtKeepAlive  = time.Second
	srtMinLatency = 20 * time.Millisecond
	srtMaxConns   = 4096
	srtStreamID   = 512 // bytes, the protocol's limit

	// DefaultLatency is the receive latency when the channel sets none.
	DefaultLatency = 120 * time.Millisecond
)

// Control packet types.
const (
	srtCtlHandshake = 0
	srtCtlKeepAlive = 1
	srtCtlACK       = 2
	srtCtlNAK       = 3
	srtCtlShutdown  = 5
	srtCtlACKACK    = 6
	srtCtlDropReq   = 7
	srtCtlUser      = 0x7FFF
)

// Handshake types and extensions.
const (
	hsInduction  = 1
	hsConclusion = 0xFFFFFFFF
	hsReject     = 1002 // "refused by the peer": the one answer to every refusal
	hsMagic      = 0x4A17

	extHSReq      = 1
	extHSRsp      = 2
	extKMReq      = 3
	extKMRsp      = 4
	extStreamID   = 5
	extCongestion = 6

	srtVersion    = 0x00010404
	srtFlagStream = 0x40 // the sender's stream (file) mode
	// what this receiver does: timestamp-based delivery both ways, encryption,
	// too-late packet drop, periodic loss reports, the retransmission flag
	srtFlags = 0x3F
)

var errSRT = errors.New("srt: bad packet")

type srtPeer struct {
	addr netip.AddrPort
	sock uint32
}

type srtListener struct {
	s      *Server
	pc     *net.UDPConn
	secret []byte

	mu     sync.Mutex
	conns  map[uint32]*srtConn
	peers  map[srtPeer]*srtConn
	closed bool

	// Handshakes are answered beside the reading of the port, a bounded
	// number of them waiting and a bounded number a second (in all, and per
	// address): the packets of the encoders that send are never behind them.
	// The reading goroutine's own:
	hs     chan srtHello0
	hsSeed maphash.Seed
	hsAll  srtBucket
	hsAddr [1024]srtBucket
}

// srtHello0 is a handshake datagram on its way to be answered.
type srtHello0 struct {
	b    *[]byte
	n    int
	from netip.AddrPort
}

// The handshakes a second that are looked at: first questions (inductions,
// which anybody can send with any sender's address) in all, and everything
// per address (an IPv6 /64). An encoder needs two.
const (
	srtHSQueue   = 256
	srtHSAll     = 5000
	srtHSPerAddr = 20
)

// srtBucket lets rate events a second through, and as many at once.
type srtBucket struct {
	tokens float64
	at     int64
}

func (b *srtBucket) take(now int64, rate float64) bool {
	if b.at == 0 {
		b.tokens = rate
	} else {
		b.tokens = min(rate, b.tokens+float64(now-b.at)*rate/1e9)
	}
	if b.at = now; b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

var srtBufs = sync.Pool{New: func() any { b := make([]byte, srtMaxPacket); return &b }}

func listenSRT(s *Server, addr string) (listener, error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	pc, err := net.ListenUDP("udp", ua)
	if err != nil {
		return nil, err
	}
	_ = pc.SetReadBuffer(4 << 20)
	return serveSRT(s, pc), nil
}

func serveSRT(s *Server, pc *net.UDPConn) listener {
	l := &srtListener{s: s, pc: pc, secret: make([]byte, 32), conns: map[uint32]*srtConn{}, peers: map[srtPeer]*srtConn{},
		hs: make(chan srtHello0, srtHSQueue), hsSeed: maphash.MakeSeed()}
	_, _ = rand.Read(l.secret)
	go l.read()
	go l.shake()
	return l
}

func (l *srtListener) file() (*os.File, error) { return upgrade.File(l.pc) }

func (l *srtListener) addr() string { return l.pc.LocalAddr().String() }

func (l *srtListener) close() {
	l.mu.Lock()
	l.closed = true
	conns := make([]*srtConn, 0, len(l.conns))
	for _, c := range l.conns {
		conns = append(conns, c)
	}
	l.mu.Unlock()
	for _, c := range conns { // told at once, not left to time out
		out := make([]byte, srtHeader+4)
		c.head(out, srtCtlShutdown, 0)
		_, _ = l.pc.WriteToUDPAddrPort(out, c.addr)
		c.end()
	}
	l.pc.Close()
}

// shake answers the handshakes.
func (l *srtListener) shake() {
	one := func(h srtHello0) {
		defer srtBufs.Put(h.b)
		defer l.s.guard("srt handshake")
		l.handshake((*h.b)[:h.n], h.from)
	}
	for h := range l.hs {
		one(h)
	}
}

// mayShake tells whether a handshake datagram is looked at now.
func (l *srtListener) mayShake(b []byte, from netip.Addr) bool {
	now := time.Now().UnixNano()
	if !l.hsAddr[maphash.Comparable(l.hsSeed, limKey(from))%uint64(len(l.hsAddr))].take(now, srtHSPerAddr) {
		return false
	}
	induction := len(b) >= srtHeader+24 && binary.BigEndian.Uint32(b[srtHeader+20:]) == hsInduction
	return !induction || l.hsAll.take(now, srtHSAll)
}

func (l *srtListener) read() {
	defer close(l.hs)
	for {
		bp := srtBufs.Get().(*[]byte)
		n, from, err := l.pc.ReadFromUDPAddrPort(*bp)
		if err != nil {
			srtBufs.Put(bp)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		b := (*bp)[:n]
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		if n < srtHeader {
			srtBufs.Put(bp)
			continue
		}
		dst := binary.BigEndian.Uint32(b[12:])
		if dst == 0 {
			if b[0] == 0x80 && b[1] == 0 && l.mayShake(b, from.Addr()) { // a handshake
				select {
				case l.hs <- srtHello0{bp, n, from}:
					continue
				default: // too many wait already
				}
			}
			srtBufs.Put(bp)
			continue
		}
		l.mu.Lock()
		c := l.conns[dst]
		l.mu.Unlock()
		if c == nil || c.addr != from {
			srtBufs.Put(bp)
			continue
		}
		select {
		case c.in <- srtDatagram{bp, n}:
		default: // its goroutine is behind: as lost on the way
			srtBufs.Put(bp)
		}
	}
}

// cookie proves a sender's address: it must send back what it got there.
func (l *srtListener) cookie(a netip.AddrPort, minute int64) uint32 {
	m := hmac.New(sha256.New, l.secret)
	ip := a.Addr().As16()
	m.Write(ip[:])
	var b [10]byte
	binary.BigEndian.PutUint16(b[:], a.Port())
	binary.BigEndian.PutUint64(b[2:], uint64(minute))
	m.Write(b[:])
	return binary.BigEndian.Uint32(m.Sum(nil))
}

// srtHello is what a conclusion handshake says.
type srtHello struct {
	isn       uint32
	mtu       uint32
	sock      uint32
	flags     uint32
	rcvMS     uint16 // the latency the sender wants for what it receives
	sndMS     uint16 // and for what it sends
	hasReq    bool
	km        []byte
	streamID  string
	otherMode bool // a congestion control other than live
}

// parseExtensions reads the extensions of a conclusion handshake.
func (h *srtHello) parseExtensions(b []byte) error {
	for len(b) > 0 {
		if len(b) < 4 {
			return errSRT
		}
		typ, n := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))*4
		b = b[4:]
		if n > len(b) {
			return errSRT
		}
		v := b[:n]
		b = b[n:]
		switch typ {
		case extHSReq:
			if n < 12 {
				return errSRT
			}
			h.hasReq, h.flags = true, binary.BigEndian.Uint32(v[4:])
			h.rcvMS, h.sndMS = binary.BigEndian.Uint16(v[8:]), binary.BigEndian.Uint16(v[10:])
		case extKMReq:
			h.km = v
		case extStreamID:
			if n > srtStreamID {
				return errSRT
			}
			h.streamID = srtString(v)
		case extCongestion:
			h.otherMode = srtString(v) != "live"
		}
	}
	return nil
}

// srtString reads a string of a handshake extension: its bytes lie reversed
// in every word of four, padded with zeros.
func srtString(v []byte) string {
	out := make([]byte, 0, len(v))
	for i := 0; i+4 <= len(v); i += 4 {
		out = append(out, v[i+3], v[i+2], v[i+1], v[i])
	}
	return strings.TrimRight(string(out), "\x00")
}

// StreamKey is the key in a stream id: the whole of it, or the resource
// name ("r") of the access control form "#!::r=…,m=publish" (only a
// publisher's). "": none.
func StreamKey(id string) string {
	rest, ok := strings.CutPrefix(id, "#!::")
	if !ok {
		return id
	}
	key := ""
	for kv := range strings.SplitSeq(rest, ",") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "r":
			key = v
		case "m":
			if v != "publish" {
				return ""
			}
		}
	}
	return key
}

func (l *srtListener) handshake(b []byte, from netip.AddrPort) {
	if len(b) < srtHeader+srtHandshake {
		return
	}
	cif := b[srtHeader:]
	version, typ := binary.BigEndian.Uint32(cif), binary.BigEndian.Uint32(cif[20:])
	peer := binary.BigEndian.Uint32(cif[24:])
	now := time.Now()
	minute := now.Unix() / 60
	switch typ {
	case hsInduction:
		// the answer has the size of the question and only then says who is asked
		out := make([]byte, srtHeader+srtHandshake)
		copy(out, b[:srtHeader+srtHandshake])
		binary.BigEndian.PutUint32(out[12:], peer)
		o := out[srtHeader:]
		binary.BigEndian.PutUint32(o, 5)
		binary.BigEndian.PutUint16(o[4:], 0)
		binary.BigEndian.PutUint16(o[6:], hsMagic)
		binary.BigEndian.PutUint32(o[28:], l.cookie(from, minute))
		_, _ = l.pc.WriteToUDPAddrPort(out, from)
	case hsConclusion:
		if ck := binary.BigEndian.Uint32(cif[28:]); ck != l.cookie(from, minute) && ck != l.cookie(from, minute-1) {
			return
		}
		l.mu.Lock()
		c := l.peers[srtPeer{from, peer}]
		full := len(l.conns) >= srtMaxConns
		l.mu.Unlock()
		if c != nil { // its answer was lost: once more
			_, _ = l.pc.WriteToUDPAddrPort(c.answer, from)
			return
		}
		if full || l.s.lim.blocked(from.Addr()) {
			return
		}
		c, ok := l.conclude(version, cif, from, now)
		if !ok {
			out := make([]byte, srtHeader+srtHandshake)
			copy(out, b[:srtHeader+srtHandshake])
			binary.BigEndian.PutUint32(out[12:], peer)
			binary.BigEndian.PutUint32(out[srtHeader+20:], hsReject)
			_, _ = l.pc.WriteToUDPAddrPort(out, from)
			return
		}
		_, _ = l.pc.WriteToUDPAddrPort(c.answer, from)
		go c.run()
	}
}

// conclude checks a sender's conclusion and makes its connection.
func (l *srtListener) conclude(version uint32, cif []byte, from netip.AddrPort, now time.Time) (*srtConn, bool) {
	h := srtHello{isn: binary.BigEndian.Uint32(cif[8:]) & 0x7FFFFFFF, mtu: binary.BigEndian.Uint32(cif[12:]), sock: binary.BigEndian.Uint32(cif[24:])}
	why := ""
	if version != 5 || h.parseExtensions(cif[srtHandshake:]) != nil || !h.hasReq || h.flags&srtFlagStream != 0 || h.otherMode || h.sock == 0 {
		why = WhyStream
	}
	key := StreamKey(h.streamID)
	var keys *srtKeys
	used := ""
	if e, ok := l.s.entry(SRT, key); ok && why == "" {
		used = e.Passphrase
		switch {
		case e.Passphrase == "" && h.km == nil:
		case e.Passphrase == "" || h.km == nil:
			used = "\x00" // encrypted for a channel without a passphrase, or the other way round
		default:
			k, err := readKM(h.km, e.Passphrase, nil)
			if err != nil {
				used = "\x00"
			}
			keys = k
		}
	}
	if why != "" { // not a stream this server reads, whatever its key
		l.s.refuse(SRT, key, from.Addr(), why)
		return nil, false
	}
	c := &srtConn{l: l, addr: from, peer: h.sock, keys: keys, start: now, next: h.isn, high: h.isn,
		in: make(chan srtDatagram, srtQueue), stop: make(chan struct{})}
	p, err := l.s.admit(claim{proto: SRT, key: key, addr: from.Addr(), end: c.end,
		check: func(e Entry) bool { return e.Passphrase == used }})
	if err != nil {
		return nil, false
	}
	c.pub = p
	e, _ := l.s.entry(SRT, key)
	c.passphrase = e.Passphrase
	c.latency = max(DefaultLatency, time.Duration(h.sndMS)*time.Millisecond)
	if e.LatencyMS > 0 {
		c.latency = max(time.Duration(e.LatencyMS)*time.Millisecond, time.Duration(h.sndMS)*time.Millisecond, srtMinLatency)
	}
	c.latency = min(c.latency, source.IngestLatencyMax)

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		p.end()
		return nil, false
	}
	for c.sock == 0 || l.conns[c.sock] != nil {
		var r [4]byte
		_, _ = rand.Read(r[:])
		c.sock = binary.BigEndian.Uint32(r[:]) & 0x3FFFFFFF
	}
	l.conns[c.sock], l.peers[srtPeer{from, h.sock}] = c, c
	l.mu.Unlock()

	// the answer: this side's socket, what it does and the latency it took;
	// the key material goes back as it came
	out := make([]byte, srtHeader+srtHandshake, srtHeader+srtHandshake+16+4+len(h.km))
	out[0] = 0x80
	binary.BigEndian.PutUint32(out[12:], h.sock)
	o := out[srtHeader:]
	binary.BigEndian.PutUint32(o, 5)
	ext := uint16(1)
	if keys != nil {
		ext |= 2
	}
	binary.BigEndian.PutUint16(o[6:], ext)
	binary.BigEndian.PutUint32(o[8:], h.isn)
	binary.BigEndian.PutUint32(o[12:], min(max(h.mtu, 76), srtMaxPacket))
	binary.BigEndian.PutUint32(o[16:], srtRing)
	binary.BigEndian.PutUint32(o[20:], hsConclusion)
	binary.BigEndian.PutUint32(o[24:], c.sock)
	copy(o[28:32], cif[28:32])
	putPeerIP(o[32:48], from.Addr())
	out = binary.BigEndian.AppendUint16(out, extHSRsp)
	out = binary.BigEndian.AppendUint16(out, 3)
	out = binary.BigEndian.AppendUint32(out, srtVersion)
	out = binary.BigEndian.AppendUint32(out, srtFlags)
	out = binary.BigEndian.AppendUint16(out, uint16(c.latency/time.Millisecond))
	out = binary.BigEndian.AppendUint16(out, h.rcvMS)
	if keys != nil {
		out = binary.BigEndian.AppendUint16(out, extKMRsp)
		out = binary.BigEndian.AppendUint16(out, uint16(len(h.km)/4))
		out = append(out, h.km...)
	}
	c.answer = out
	return c, true
}

// putPeerIP writes an address as the handshake has it: every word of four
// bytes reversed, an IPv4 address in the first.
func putPeerIP(b []byte, a netip.Addr) {
	if a.Is4() {
		v := a.As4()
		b[0], b[1], b[2], b[3] = v[3], v[2], v[1], v[0]
		return
	}
	v := a.As16()
	for i := 0; i < 16; i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = v[i+3], v[i+2], v[i+1], v[i]
	}
}

// refuse notes a sender that is refused before its key was looked at.
func (s *Server) refuse(proto, key string, addr netip.Addr, why string) {
	_, _ = s.admit(claim{proto: proto, key: key, addr: addr, why: why})
}

// seqDiff is a - b of two sequence numbers (31 bits).
func seqDiff(a, b uint32) int32 { return int32((a-b)<<1) >> 1 }

type srtDatagram struct {
	b *[]byte
	n int
}

type srtSlot struct {
	b  *[]byte
	n  int
	at time.Time
}

// srtConn is one admitted sender. Its goroutine owns everything below in.
type srtConn struct {
	l          *srtListener
	addr       netip.AddrPort
	peer, sock uint32
	pub        *publisher
	answer     []byte
	passphrase string
	latency    time.Duration
	start      time.Time
	in         chan srtDatagram
	stop       chan struct{}
	stopOnce   sync.Once

	keys *srtKeys
	next uint32 // the next packet to hand on
	high uint32 // one past the highest packet seen
	ring [srtRing]srtSlot
	held int

	ackNo    uint32
	ackSent  [64]time.Time // when the acknowledgements were sent, by their number
	acked    uint32
	rtt, dev time.Duration
	nakAt    time.Time
	heard    time.Time
	sent     time.Time
	pkts     int // since the last acknowledgement with rates
	bytes    int
	rateAt   time.Time
	pktRate  uint32
	byteRate uint32
}

// end stops the connection (from anywhere).
func (c *srtConn) end() { c.stopOnce.Do(func() { close(c.stop) }) }

func (c *srtConn) run() {
	now := time.Now()
	c.heard, c.sent, c.rateAt, c.rtt, c.dev = now, now, now, 100*time.Millisecond, 50*time.Millisecond
	tick := time.NewTicker(srtTick)
	defer tick.Stop()
	defer func() {
		c.control(srtCtlShutdown, 0, []byte{0, 0, 0, 0}) // a closed port: it times out instead
		c.l.mu.Lock()
		delete(c.l.conns, c.sock)
		delete(c.l.peers, srtPeer{c.addr, c.peer})
		c.l.mu.Unlock()
		for i := range c.ring {
			if c.ring[i].b != nil {
				srtBufs.Put(c.ring[i].b)
			}
		}
		c.pub.end()
	}()
	defer c.l.s.guard("srt")
	for {
		select {
		case <-c.stop:
			return
		case d := <-c.in:
			if !c.packet(d.b, d.n) {
				return
			}
		case now := <-tick.C:
			if now.Sub(c.heard) > srtIdle {
				return
			}
			c.tick(now)
		}
	}
}

// packet handles one datagram; false: the sender said goodbye.
func (c *srtConn) packet(bp *[]byte, n int) bool {
	b := (*bp)[:n]
	c.heard = time.Now()
	if b[0]&0x80 == 0 {
		c.pub.heard.Store(c.heard.UnixNano())
		if c.data(bp, n) {
			return true // kept behind a gap
		}
		srtBufs.Put(bp)
		return true
	}
	defer srtBufs.Put(bp)
	typ := binary.BigEndian.Uint16(b) & 0x7FFF
	cif := b[srtHeader:]
	switch typ {
	case srtCtlShutdown:
		return false
	case srtCtlACKACK:
		no := binary.BigEndian.Uint32(b[4:])
		if at := c.ackSent[no%uint32(len(c.ackSent))]; !at.IsZero() && c.ackNo-no < uint32(len(c.ackSent)) {
			d := c.heard.Sub(at)
			c.dev = (3*c.dev + (c.rtt - d).Abs()) / 4
			c.rtt = (7*c.rtt + d) / 8
			c.pub.rttUS.Store(c.rtt.Microseconds())
		}
	case srtCtlDropReq: // the sender gave these packets up: nobody waits for them
		if len(cif) >= 8 {
			first, last := binary.BigEndian.Uint32(cif)&0x7FFFFFFF, binary.BigEndian.Uint32(cif[4:])&0x7FFFFFFF
			if seqDiff(first, c.next) <= 0 && seqDiff(last, c.next) >= 0 && seqDiff(last, c.next) < srtRing {
				c.skipTo(last + 1)
			}
		}
	case srtCtlUser:
		if binary.BigEndian.Uint16(b[2:]) == extKMReq && c.keys != nil { // the sender changes its key
			if k, err := readKM(cif, c.passphrase, c.keys); err == nil {
				c.keys = k
				out := make([]byte, srtHeader, srtHeader+len(cif))
				c.head(out, srtCtlUser, 0)
				binary.BigEndian.PutUint16(out[2:], extKMRsp)
				c.write(append(out, cif...))
			}
		}
	}
	return true
}

// data takes a data packet; true: its buffer is kept.
func (c *srtConn) data(bp *[]byte, n int) bool {
	b := (*bp)[:n]
	seq := binary.BigEndian.Uint32(b)
	c.pkts++
	c.bytes += n - srtHeader
	d := seqDiff(seq, c.next)
	if !c.pub.wanted() {
		// nobody needs the stream: it is acknowledged, not put in order, not
		// asked for again and not opened
		if d >= 0 {
			c.release()
			c.next = (seq + 1) & 0x7FFFFFFF
			c.high = c.next
		}
		c.pub.count(n - srtHeader)
		return false
	}
	switch {
	case d < 0: // it came already, or too late
		return false
	case d >= srtRing: // far ahead: what lies between is given up
		c.skipTo(seq)
		d = 0
	}
	if ahead := seqDiff(seq, c.high); ahead >= 0 {
		if ahead > 0 {
			c.pub.lost.Add(uint64(ahead))
			c.nak(c.high, (seq-1)&0x7FFFFFFF)
		}
		c.high = (seq + 1) & 0x7FFFFFFF
	}
	if d == 0 {
		c.open(b)
		c.next = (c.next + 1) & 0x7FFFFFFF
		c.drain()
		return false
	}
	s := &c.ring[seq%srtRing]
	if s.b != nil {
		return false // twice
	}
	s.b, s.n, s.at = bp, n, c.heard
	c.held++
	return true
}

// open decrypts a packet's payload and hands it on.
func (c *srtConn) open(b []byte) {
	payload := b[srtHeader:]
	which := b[4] >> 3 & 3
	switch {
	case c.keys == nil && which == 0:
	case c.keys == nil || which == 0 || !c.keys.decrypt(which, binary.BigEndian.Uint32(b), payload):
		c.pub.dropped.Add(1) // encrypted for nobody here, or not encrypted where it must be
		return
	}
	c.pub.writeRaw(payload)
}

// drain hands on the kept packets that are next in order.
func (c *srtConn) drain() {
	for c.held > 0 {
		s := &c.ring[c.next%srtRing]
		if s.b == nil {
			return
		}
		c.open((*s.b)[:s.n])
		srtBufs.Put(s.b)
		*s = srtSlot{}
		c.held--
		c.next = (c.next + 1) & 0x7FFFFFFF
	}
}

// skipTo gives up the packets before seq that did not come and hands on
// those that did.
func (c *srtConn) skipTo(seq uint32) {
	for seqDiff(seq, c.next) > 0 {
		if c.held == 0 {
			c.pub.dropped.Add(uint64(seqDiff(seq, c.next)))
			c.next = seq
			break
		}
		s := &c.ring[c.next%srtRing]
		if s.b != nil {
			c.open((*s.b)[:s.n])
			srtBufs.Put(s.b)
			*s = srtSlot{}
			c.held--
		} else {
			c.pub.dropped.Add(1)
		}
		c.next = (c.next + 1) & 0x7FFFFFFF
	}
	if seqDiff(c.high, c.next) < 0 {
		c.high = c.next
	}
	c.drain()
}

// release frees every kept packet.
func (c *srtConn) release() {
	if c.held == 0 {
		return
	}
	for i := range c.ring {
		if c.ring[i].b != nil {
			srtBufs.Put(c.ring[i].b)
			c.ring[i] = srtSlot{}
		}
	}
	c.held = 0
}

// firstHeld is the first kept packet after the gap at next.
func (c *srtConn) firstHeld() (uint32, *srtSlot) {
	for seq := c.next; seqDiff(c.high, seq) > 0; seq = (seq + 1) & 0x7FFFFFFF {
		if s := &c.ring[seq%srtRing]; s.b != nil {
			return seq, s
		}
	}
	return 0, nil
}

func (c *srtConn) tick(now time.Time) {
	// a packet that has waited for the latency is not held back any longer
	// by one that did not come
	for c.held > 0 {
		seq, s := c.firstHeld()
		if s == nil || now.Sub(s.at) < c.latency {
			break
		}
		c.skipTo(seq)
	}
	c.pub.flush()
	if d := now.Sub(c.rateAt); d >= time.Second {
		c.pktRate, c.byteRate = uint32(float64(c.pkts)/d.Seconds()), uint32(float64(c.bytes)/d.Seconds())
		c.pkts, c.bytes, c.rateAt = 0, 0, now
	}
	if c.next != c.acked {
		c.acked = c.next
		c.ackNo++
		c.ackSent[c.ackNo%uint32(len(c.ackSent))] = now
		out := make([]byte, srtHeader+28)
		c.head(out, srtCtlACK, c.ackNo)
		o := out[srtHeader:]
		binary.BigEndian.PutUint32(o, c.next)
		binary.BigEndian.PutUint32(o[4:], uint32(c.rtt.Microseconds()))
		binary.BigEndian.PutUint32(o[8:], uint32(c.dev.Microseconds()))
		binary.BigEndian.PutUint32(o[12:], uint32(srtRing-c.held))
		binary.BigEndian.PutUint32(o[16:], max(c.pktRate, 1))
		binary.BigEndian.PutUint32(o[20:], max(2*c.pktRate, 1000))
		binary.BigEndian.PutUint32(o[24:], c.byteRate)
		c.write(out)
	}
	if c.held > 0 && now.Sub(c.nakAt) >= max(c.rtt+4*c.dev, 2*srtTick) {
		c.nakMissing()
	}
	if now.Sub(c.sent) >= srtKeepAlive {
		c.control(srtCtlKeepAlive, 0, nil)
	}
}

// head writes a control packet's header.
func (c *srtConn) head(b []byte, typ uint16, info uint32) {
	binary.BigEndian.PutUint16(b, 0x8000|typ)
	binary.BigEndian.PutUint32(b[4:], info)
	binary.BigEndian.PutUint32(b[8:], uint32(time.Since(c.start).Microseconds()))
	binary.BigEndian.PutUint32(b[12:], c.peer)
}

func (c *srtConn) control(typ uint16, info uint32, cif []byte) {
	out := make([]byte, srtHeader, srtHeader+len(cif))
	c.head(out, typ, info)
	c.write(append(out, cif...))
}

func (c *srtConn) write(b []byte) {
	c.sent = time.Now()
	_, _ = c.l.pc.WriteToUDPAddrPort(b, c.addr)
}

// nak asks for the packets first to last again.
func (c *srtConn) nak(first, last uint32) {
	c.nakAt = time.Now()
	c.control(srtCtlNAK, 0, nakRange(nil, first, last))
}

func nakRange(b []byte, first, last uint32) []byte {
	if first == last {
		return binary.BigEndian.AppendUint32(b, first)
	}
	b = binary.BigEndian.AppendUint32(b, first|0x80000000)
	return binary.BigEndian.AppendUint32(b, last)
}

// nakMissing asks again for what is still missing between next and high,
// as far as one packet names it.
func (c *srtConn) nakMissing() {
	var cif []byte
	gap, from := false, uint32(0)
	for seq := c.next; seqDiff(c.high, seq) > 0 && len(cif) < 1200; seq = (seq + 1) & 0x7FFFFFFF {
		missing := c.ring[seq%srtRing].b == nil
		if missing && !gap {
			gap, from = true, seq
		} else if !missing && gap {
			gap = false
			cif = nakRange(cif, from, (seq-1)&0x7FFFFFFF)
		}
	}
	c.nakAt = time.Now()
	if len(cif) > 0 {
		c.control(srtCtlNAK, 0, cif)
	}
}
