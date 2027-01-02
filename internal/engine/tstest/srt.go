package tstest

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

// ErrSRTRefused: the listener refused the caller.
var ErrSRTRefused = errors.New("tstest: the SRT listener refused the caller")

// SRTSend is an encoder that sends g over SRT to the listener at addr: a
// caller in live mode with the stream id, without encryption. It returns
// when the listener has accepted it (ErrSRTRefused: it did not) and sends a
// frame every interval until ctx ends; done is closed when it has stopped.
func SRTSend(ctx context.Context, addr, streamID string, g *Gen, every time.Duration) (done <-chan struct{}, err error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp", nil, ua)
	if err != nil {
		return nil, err
	}
	const header, seq0, sock = 16, 1000, 0x7E57
	handshake := func(version uint32, ext uint16, typ, cookie uint32) []byte {
		b := make([]byte, header+48)
		b[0] = 0x80
		h := b[header:]
		binary.BigEndian.PutUint32(h, version)
		binary.BigEndian.PutUint16(h[6:], ext)
		binary.BigEndian.PutUint32(h[8:], seq0)
		binary.BigEndian.PutUint32(h[12:], 1500)
		binary.BigEndian.PutUint32(h[16:], 8192)
		binary.BigEndian.PutUint32(h[20:], typ)
		binary.BigEndian.PutUint32(h[24:], sock)
		binary.BigEndian.PutUint32(h[28:], cookie)
		return b
	}
	ask := func(b []byte) ([]byte, error) {
		if _, err := c.Write(b); err != nil {
			return nil, err
		}
		in := make([]byte, 1500)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := c.Read(in)
		if err == nil && n < header+48 {
			err = errors.New("tstest: a short SRT handshake")
		}
		return in[:n], err
	}
	fail := func(err error) (<-chan struct{}, error) {
		c.Close()
		return nil, err
	}
	ind, err := ask(handshake(4, 2, 1, 0)) // induction
	if err != nil {
		return fail(err)
	}
	req := handshake(5, 1|4, 0xFFFFFFFF, binary.BigEndian.Uint32(ind[header+28:])) // conclusion: HSREQ and the stream id
	req = append(req, 0, 1, 0, 3, 0, 1, 5, 4, 0, 0, 0, 0xBF, 0, 120, 0, 120)
	id := append([]byte(streamID), 0, 0, 0)
	id = id[:len(id)/4*4]
	for i := 0; i < len(id); i += 4 { // the stream id's words are little-endian
		id[i], id[i+1], id[i+2], id[i+3] = id[i+3], id[i+2], id[i+1], id[i]
	}
	req = append(req, 0, 5, 0, byte(len(id)/4))
	res, err := ask(append(req, id...))
	if err != nil {
		return fail(err)
	}
	if binary.BigEndian.Uint32(res[header+20:]) != 0xFFFFFFFF {
		return fail(ErrSRTRefused)
	}
	peer := binary.BigEndian.Uint32(res[header+24:])
	end := make(chan struct{})
	go func() {
		defer close(end)
		defer c.Close()
		start, seq := time.Now(), uint32(seq0)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			frame := g.Next()
			for len(frame) > 0 {
				n := min(len(frame), 7*188)
				b := make([]byte, header, header+n)
				binary.BigEndian.PutUint32(b, seq)
				binary.BigEndian.PutUint32(b[4:], 3<<30|1<<29|seq-seq0+1) // a whole message, in order
				binary.BigEndian.PutUint32(b[8:], uint32(time.Since(start).Microseconds()))
				binary.BigEndian.PutUint32(b[12:], peer)
				if _, err := c.Write(append(b, frame[:n]...)); err != nil {
					return
				}
				frame, seq = frame[n:], seq+1
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return end, nil
}
