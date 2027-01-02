package ingest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// caller is the sender's side of SRT, as far as the tests need it: the
// handshake, encrypted data packets, and the answers to acknowledgements.
type caller struct {
	t         *testing.T
	c         *net.UDPConn
	sock      uint32
	peer      uint32
	seq       uint32
	salt      [16]byte
	key       []byte
	naks      chan [2]uint32 // loss reports: first and last
	induction []byte         // the answer to the first step
}

var errCallerRefused = errors.New("refused")

// aesWrap is RFC 3394's key wrap.
func aesWrap(kek, plain []byte) []byte {
	c, _ := aes.NewCipher(kek)
	n := len(plain) / 8
	a := []byte{0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6}
	r := append([]byte(nil), plain...)
	var b [16]byte
	for j := range 6 {
		for i := 1; i <= n; i++ {
			copy(b[:8], a)
			copy(b[8:], r[(i-1)*8:i*8])
			c.Encrypt(b[:], b[:])
			binary.BigEndian.PutUint64(a, binary.BigEndian.Uint64(b[:8])^uint64(n*j+i))
			copy(r[(i-1)*8:i*8], b[8:])
		}
	}
	return append(a, r...)
}

// kmMessage is a key material message for one even key.
func kmMessage(passphrase string, salt [16]byte, key []byte) []byte {
	m := make([]byte, 16, 64)
	m[0] = 0x12
	binary.BigEndian.PutUint16(m[1:], 0x2029)
	m[3], m[8], m[10], m[14], m[15] = 1, 2, 2, 4, byte(len(key)/4)
	m = append(m, salt[:]...)
	kek, _ := pbkdf2.Key(sha1.New, passphrase, salt[8:], 2048, len(key))
	return append(m, aesWrap(kek, key)...)
}

func reversed(s string) []byte {
	b := append([]byte(s), 0, 0, 0)
	b = b[:len(b)/4*4]
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	return b
}

type callOpts struct {
	streamID   string
	passphrase string
	latencyMS  uint16
	cookie     func(uint32) uint32 // changes the cookie that goes back
	flags      uint32
}

func dialSRT(t *testing.T, addr string, o callOpts) (*caller, error) {
	t.Helper()
	ua, _ := net.ResolveUDPAddr("udp", addr)
	c, err := net.DialUDP("udp", nil, ua)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	k := &caller{t: t, c: c, sock: 0x1234, seq: 1000, naks: make(chan [2]uint32, 64)}
	hs := func(version uint32, ext uint16, typ, cookie uint32) []byte {
		b := make([]byte, srtHeader+srtHandshake)
		b[0] = 0x80
		h := b[srtHeader:]
		binary.BigEndian.PutUint32(h, version)
		binary.BigEndian.PutUint16(h[6:], ext)
		binary.BigEndian.PutUint32(h[8:], k.seq)
		binary.BigEndian.PutUint32(h[12:], 1500)
		binary.BigEndian.PutUint32(h[16:], 8192)
		binary.BigEndian.PutUint32(h[20:], typ)
		binary.BigEndian.PutUint32(h[24:], k.sock)
		binary.BigEndian.PutUint32(h[28:], cookie)
		return b
	}
	answer := func() ([]byte, error) {
		b := make([]byte, 2048)
		_ = c.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
		n, err := c.Read(b)
		return b[:n], err
	}
	_, _ = c.Write(hs(4, 2, hsInduction, 0))
	ind, err := answer()
	if err != nil {
		return nil, err
	}
	k.induction = ind
	if len(ind) != srtHeader+srtHandshake || binary.BigEndian.Uint16(ind[srtHeader+6:]) != hsMagic {
		t.Fatalf("the induction's answer: %x", ind)
	}
	cookie := binary.BigEndian.Uint32(ind[srtHeader+28:])
	if o.cookie != nil {
		cookie = o.cookie(cookie)
	}
	ext := uint16(1 | 4)
	if o.flags == 0 {
		o.flags = 0xBF
	}
	req := hs(5, ext, hsConclusion, cookie)
	req = binary.BigEndian.AppendUint16(req, extHSReq)
	req = binary.BigEndian.AppendUint16(req, 3)
	req = binary.BigEndian.AppendUint32(req, 0x00010504)
	req = binary.BigEndian.AppendUint32(req, o.flags)
	req = binary.BigEndian.AppendUint16(req, o.latencyMS)
	req = binary.BigEndian.AppendUint16(req, o.latencyMS)
	if o.passphrase != "" {
		binary.BigEndian.PutUint16(req[srtHeader+6:], ext|2)
		k.key = bytes.Repeat([]byte{0x5A}, 16)
		copy(k.salt[:], "a salt of sixteen")
		km := kmMessage(o.passphrase, k.salt, k.key)
		req = binary.BigEndian.AppendUint16(req, extKMReq)
		req = binary.BigEndian.AppendUint16(req, uint16(len(km)/4))
		req = append(req, km...)
	}
	sid := reversed(o.streamID)
	req = binary.BigEndian.AppendUint16(req, extStreamID)
	req = binary.BigEndian.AppendUint16(req, uint16(len(sid)/4))
	req = append(req, sid...)
	_, _ = c.Write(req)
	res, err := answer()
	if err != nil {
		return nil, err
	}
	if len(res) > len(req) {
		t.Fatalf("an answer of %d bytes to %d", len(res), len(req))
	}
	if typ := binary.BigEndian.Uint32(res[srtHeader+20:]); typ != hsConclusion {
		if typ != hsReject || len(res) != srtHeader+srtHandshake {
			t.Fatalf("a refusal of type %d and %d bytes", typ, len(res))
		}
		return nil, errCallerRefused
	}
	k.peer = binary.BigEndian.Uint32(res[srtHeader+24:])
	go k.listen()
	return k, nil
}

// listen answers acknowledgements and collects the loss reports.
func (k *caller) listen() {
	b := make([]byte, 2048)
	for {
		_ = k.c.SetReadDeadline(time.Time{})
		n, err := k.c.Read(b)
		if err != nil {
			return
		}
		if n < srtHeader || b[0]&0x80 == 0 {
			continue
		}
		switch binary.BigEndian.Uint16(b) & 0x7FFF {
		case srtCtlACK:
			out := make([]byte, srtHeader+4)
			binary.BigEndian.PutUint16(out, 0x8000|srtCtlACKACK)
			copy(out[4:8], b[4:8])
			binary.BigEndian.PutUint32(out[12:], k.peer)
			_, _ = k.c.Write(out)
		case srtCtlNAK:
			for cif := b[srtHeader:n]; len(cif) >= 4; cif = cif[4:] {
				first := binary.BigEndian.Uint32(cif)
				last := first
				if first&0x80000000 != 0 && len(cif) >= 8 {
					first &= 0x7FFFFFFF
					last = binary.BigEndian.Uint32(cif[4:])
					cif = cif[4:]
				}
				select {
				case k.naks <- [2]uint32{first, last}:
				default:
				}
			}
		}
	}
}

// packet is data packet seq with payload, encrypted when the caller has a key.
func (k *caller) packet(seq uint32, payload []byte) []byte {
	b := make([]byte, srtHeader, srtHeader+len(payload))
	binary.BigEndian.PutUint32(b, seq)
	flags := uint32(3 << 30)
	b = append(b, payload...)
	if k.key != nil {
		flags |= 1 << 27
		var iv [16]byte
		binary.BigEndian.PutUint32(iv[10:], seq)
		for i := range 14 {
			iv[i] ^= k.salt[i]
		}
		blk, _ := aes.NewCipher(k.key)
		cipher.NewCTR(blk, iv[:]).XORKeyStream(b[srtHeader:], b[srtHeader:])
	}
	binary.BigEndian.PutUint32(b[4:], flags|1)
	binary.BigEndian.PutUint32(b[12:], k.peer)
	return b
}

func (k *caller) send(seq uint32, payload []byte) { _, _ = k.c.Write(k.packet(seq, payload)) }

// stream is n datagrams of seven MPEG-TS packets.
func stream(n int) [][]byte {
	g := &tstest.Gen{}
	var all []byte
	for len(all) < n*1316 {
		all = append(all, g.Next()...)
	}
	out := make([][]byte, n)
	for i := range out {
		out[i] = all[i*1316 : (i+1)*1316]
	}
	return out
}

// pubOf is the sender of a channel (nil: none).
func pubOf(s *Server, channel string) *publisher {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byChan[channel].pub
}

func srtEntry(g source.Ingest) Entry {
	if g.Key == "" {
		g.Key = testKey
	}
	return Entry{Channel: "c1", Proto: SRT, Ingest: g}
}

// reading starts a reader of channel c1 and returns what it got so far.
func reading(t *testing.T, s *Server) func() []byte {
	t.Helper()
	var got bytes.Buffer
	var mu = make(chan struct{}, 1)
	ctx := t.Context()
	go func() {
		_ = s.Run(ctx, "c1", func() time.Duration { return time.Minute }, func(b []byte) {
			mu <- struct{}{}
			got.Write(b)
			<-mu
			source.PutBatch(b)
		})
	}()
	waitFor(t, "the reader", func() bool { p := pubOf(s, "c1"); return p != nil && p.reader.Load() != nil })
	return func() []byte {
		mu <- struct{}{}
		defer func() { <-mu }()
		return bytes.Clone(got.Bytes())
	}
}

// The handshake never answers with more than it was sent, a sender is told
// apart by its stream id, and its encrypted packets come out as they were
// sent: in order, also when some come late, twice, or only after the loss
// report.
func TestSRTCaller(t *testing.T) {
	const pass = "a passphrase!"
	s := testServer(t, srtEntry(source.Ingest{Passphrase: pass, LatencyMS: 300}))
	k, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: "#!::r=" + testKey + ",m=publish", passphrase: pass, latencyMS: 120})
	if err != nil {
		t.Fatal(err)
	}
	read := reading(t, s)
	data := stream(60)
	var want []byte
	for i, d := range data {
		want = append(want, d...)
		seq := k.seq + uint32(i)
		switch i {
		case 10, 11, 30: // lost on the way
			continue
		case 20: // twice
			k.send(seq, d)
		}
		k.send(seq, d)
		if i == 13 { // the loss report names what is missing; it comes again
			for asked := 0; asked < 2; {
				select {
				case n := <-k.naks:
					for q := n[0]; q <= n[1]; q++ {
						k.send(q, data[q-k.seq])
						asked++
					}
				case <-time.After(5 * time.Second):
					t.Fatal("no loss report")
				}
			}
		}
	}
	k.send(k.seq+30, data[30]) // late, but within the latency
	waitFor(t, "every packet", func() bool { return len(read()) == len(want) })
	if !bytes.Equal(read(), want) {
		t.Fatal("what came out is not what was sent")
	}
	st := stateOf(s, "c1")
	if st.Lost != 3 || st.Dropped != 0 || st.Addr != "127.0.0.1" {
		t.Errorf("state: %+v", st)
	}
	waitFor(t, "the round trip", func() bool { st := stateOf(s, "c1"); return st.RTTMS < 50 })
}

// A packet that does not come again is given up after the latency; the
// packets behind it are not held back for longer.
func TestSRTGivesUpALostPacket(t *testing.T) {
	s := testServer(t, srtEntry(source.Ingest{LatencyMS: 200}))
	k, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey})
	if err != nil {
		t.Fatal(err)
	}
	read := reading(t, s)
	data := stream(20)
	var want []byte
	start := time.Now()
	for i, d := range data {
		if i == 5 {
			continue
		}
		want = append(want, d...)
		k.send(k.seq+uint32(i), d)
	}
	waitFor(t, "the packets behind the gap", func() bool { return len(read()) == len(want) })
	if d := time.Since(start); d < 150*time.Millisecond || d > 2*time.Second {
		t.Errorf("given up after %v, the latency is 200 ms", d)
	}
	if st := stateOf(s, "c1"); st.Dropped != 1 || !bytes.Equal(read(), want) {
		t.Errorf("dropped %d", st.Dropped)
	}
}

// Every refusal looks the same to the sender, and the operator is told what
// was wrong.
func TestSRTRefusals(t *testing.T) {
	const pass = "a passphrase!"
	s := testServer(t, srtEntry(source.Ingest{Passphrase: pass}),
		Entry{Channel: "c2", Proto: SRT, Ingest: source.Ingest{Key: "open-0123456789abcdef", Allow: []string{"192.0.2.0/24"}}})
	for _, c := range []struct {
		name string
		o    callOpts
		ch   string
		why  string
	}{
		{"another key", callOpts{streamID: testKey + "x", passphrase: pass}, "", WhyKey},
		{"no stream id", callOpts{passphrase: pass}, "", WhyKey},
		{"a player's stream id", callOpts{streamID: "#!::r=" + testKey + ",m=request", passphrase: pass}, "", WhyKey},
		{"another passphrase", callOpts{streamID: testKey, passphrase: pass + "x"}, "c1", WhyPassphrase},
		{"no passphrase", callOpts{streamID: testKey}, "c1", WhyPassphrase},
		{"a passphrase nobody asked for", callOpts{streamID: "open-0123456789abcdef", passphrase: pass}, "c2", WhyAddress},
		{"an address that is not allowed", callOpts{streamID: "open-0123456789abcdef"}, "c2", WhyAddress},
		{"file mode", callOpts{streamID: testKey, passphrase: pass, flags: 0xBF | srtFlagStream}, "c1", WhyStream},
	} {
		if _, err := dialSRT(t, s.Addr(SRT), c.o); !errors.Is(err, errCallerRefused) {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		r := s.Status().Refused
		if c.ch != "" {
			r = stateOf(s, c.ch).Refused
		}
		if r == nil || r.Why != c.why || r.Addr != "127.0.0.1" || r.Proto != SRT {
			t.Errorf("%s: the operator is told %+v, want %s", c.name, r, c.why)
		}
	}
	// a cookie that was not given to this address: no answer at all
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey, passphrase: pass, cookie: func(c uint32) uint32 { return c + 1 }}); err == nil || errors.Is(err, errCallerRefused) {
		t.Errorf("a wrong cookie: %v", err)
	}
	// the second encoder of a channel, while the first sends
	first, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey, passphrase: pass})
	if err != nil {
		t.Fatal(err)
	}
	first.send(first.seq, stream(1)[0])
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey, passphrase: pass}); !errors.Is(err, errCallerRefused) {
		t.Errorf("a second encoder: %v", err)
	}
	if r := stateOf(s, "c1").Refused; r == nil || r.Why != WhyBusy {
		t.Errorf("a second encoder: the operator is told %+v", r)
	}
	// once the first has been silent for a while, a new one takes over
	time.Sleep(quietTakeover + 100*time.Millisecond)
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey, passphrase: pass}); err != nil {
		t.Errorf("a new encoder after a silent one: %v", err)
	}
	// after too many refusals an address is not looked at for a while
	for range maxRefused {
		_, _ = dialSRT(t, s.Addr(SRT), callOpts{streamID: "nobody"})
	}
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: "open-0123456789abcdef"}); err == nil || errors.Is(err, errCallerRefused) {
		t.Errorf("an address that was refused %d times got an answer: %v", maxRefused, err)
	}
}

// A new key cuts the encoder off at once; the old key is refused, the new
// one is let in. A channel that is taken out of the list closes the port.
func TestNewKeyCutsTheEncoderOff(t *testing.T) {
	s := testServer(t, srtEntry(source.Ingest{}))
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
	s.Set([]Entry{srtEntry(source.Ingest{LatencyMS: 500})}) // another latency: it stays
	if !stateOf(s, "c1").Receiving {
		t.Fatal("a change of the latency cut the encoder off")
	}
	const newKey = "another-key-0123456789"
	s.Set([]Entry{srtEntry(source.Ingest{Key: newKey})})
	if stateOf(s, "c1").Receiving {
		t.Fatal("the encoder with the old key still sends")
	}
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey}); !errors.Is(err, errCallerRefused) {
		t.Errorf("the old key: %v", err)
	}
	if _, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: newKey}); err != nil {
		t.Errorf("the new key: %v", err)
	}
	s.Set(nil)
	waitFor(t, "the port to close", func() bool { return s.Addr(SRT) == "" })
}

// While nobody reads a channel, what its encoder sends is counted and
// acknowledged, and nothing of it is kept.
func TestSRTIdleKeepsNothing(t *testing.T) {
	s := testServer(t, srtEntry(source.Ingest{}))
	k, err := dialSRT(t, s.Addr(SRT), callOpts{streamID: testKey})
	if err != nil {
		t.Fatal(err)
	}
	data := stream(3600) // more than the probe ever keeps
	for i, d := range data {
		if i%7 == 3 {
			continue // gaps nobody asks for
		}
		k.send(k.seq+uint32(i), d)
		if i%200 == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	p := pubOf(s, "c1")
	waitFor(t, "the probe to end", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.probed && p.probe == nil })
	if p.batch != nil {
		t.Error("a batch is kept for nobody")
	}
	if st := stateOf(s, "c1"); st.Tracks.Video == nil {
		t.Errorf("the streams are not known: %+v", st.Tracks)
	}
}

func TestStreamKey(t *testing.T) {
	for id, want := range map[string]string{"abc": "abc", "": "", "#!::r=abc": "abc", "#!::u=x,r=abc,m=publish": "abc",
		"#!::r=abc,m=request": "", "#!::m=publish": "", "#!::": ""} {
		if got := StreamKey(id); got != want {
			t.Errorf("StreamKey(%q) = %q, want %q", id, got, want)
		}
	}
}

// RFC 3394, 4.1 and 4.6.
func TestAESUnwrap(t *testing.T) {
	for _, v := range [][3]string{
		{"000102030405060708090A0B0C0D0E0F", "1FA68B0A8112B447AEF34BD8FB5A7B829D3E862371D2CFE5", "00112233445566778899AABBCCDDEEFF"},
		{"000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F", "28C9F404C4B810F4CBCCB35CFB87F8263F5786E2D80ED326CBC7F0E71A99F43BFB988B9B7A02DD21",
			"00112233445566778899AABBCCDDEEFF000102030405060708090A0B0C0D0E0F"},
	} {
		kek, _ := hex.DecodeString(v[0])
		in, _ := hex.DecodeString(v[1])
		want, _ := hex.DecodeString(v[2])
		got, ok := aesUnwrap(kek, in)
		if !ok || !bytes.Equal(got, want) {
			t.Errorf("unwrap: %x, %v", got, ok)
		}
		in[3] ^= 1
		if _, ok := aesUnwrap(kek, in); ok {
			t.Error("a changed key was unwrapped")
		}
	}
}

func TestPeerIP(t *testing.T) {
	var b [16]byte
	putPeerIP(b[:], netip.MustParseAddr("192.0.2.7"))
	if !bytes.Equal(b[:4], []byte{7, 2, 0, 192}) {
		t.Errorf("%v", b)
	}
}
