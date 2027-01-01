package source

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// UDP sources: MPEG-TS in UDP datagrams (multicast or unicast), plain or in
// RTP (RFC 2250: the RTP header is removed).
//
//	udp://239.1.1.1:5000             multicast group, the system's interface
//	udp://@239.1.1.1:5000?iface=eth1 the same on interface eth1 ('@' is optional)
//	udp://:5000, udp://0.0.0.0:5000  unicast to any local address, port 5000
//	udp://10.0.0.5:5000              unicast to that local address
//	rtp://239.1.1.1:5000             the same as udp:// (either may carry RTP)
//
// The host is an IP address (no DNS name: a name has no place in a listen
// address); the only option is iface (a multicast group's interface).

// IsUDP tells whether a source URL is udp:// or rtp://.
func IsUDP(rawURL string) bool {
	i := strings.Index(rawURL, "://")
	return i > 0 && (strings.EqualFold(rawURL[:i], "udp") || strings.EqualFold(rawURL[:i], "rtp"))
}

type udpAddr struct {
	ip    netip.Addr // invalid: any address
	port  int
	iface string
	local netip.Addr // localaddr: the multicast interface by its address
}

// ffmpegUDPOptions are FFmpeg's udp:// options that playlists (XUI, M3U)
// often carry; the agent's reader needs none of them and ignores them.
var ffmpegUDPOptions = map[string]bool{"pkt_size": true, "fifo_size": true, "overrun_nonfatal": true,
	"buffer_size": true, "timeout": true, "reuse": true, "reuse_socket": true, "ttl": true}

func (a udpAddr) multicast() bool { return a.ip.IsValid() && a.ip.IsMulticast() }

func parseUDP(u *url.URL) (udpAddr, error) {
	var a udpAddr
	if u.Path != "" && u.Path != "/" || u.Fragment != "" || u.User != nil && u.User.String() != "" {
		return a, fmt.Errorf("udp source: only udp://[@]address:port[?iface=name]")
	}
	host, port := u.Hostname(), u.Port()
	p, err := parsePort(port)
	if err != nil {
		return a, fmt.Errorf("udp source: %w", err)
	}
	a.port = p
	if host != "" {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" {
			return a, fmt.Errorf("udp source: the address must be an IP address, not %q", host)
		}
		if !ip.IsUnspecified() {
			a.ip = ip.Unmap()
		}
	}
	for k, v := range u.Query() {
		if len(v) != 1 {
			return a, fmt.Errorf("udp source: option %q given twice", k)
		}
		switch {
		case k == "iface":
			a.iface = v[0]
			if a.iface == "" || len(a.iface) > 15 || strings.ContainsAny(a.iface, "/ \t") || !cleanValue(a.iface) {
				return a, fmt.Errorf("udp source: bad interface name %q", a.iface)
			}
		case k == "localaddr": // FFmpeg's name: the interface with that address
			ip, err := netip.ParseAddr(v[0])
			if err != nil {
				return a, fmt.Errorf("udp source: localaddr must be an IP address")
			}
			a.local = ip.Unmap()
		case ffmpegUDPOptions[k]:
			// FFmpeg's socket options, common in imported playlists: not needed here
		default:
			return a, fmt.Errorf("udp source: unknown option %q", k)
		}
	}
	if (a.iface != "" || a.local.IsValid()) && !a.multicast() {
		return a, fmt.Errorf("udp source: iface and localaddr are for a multicast group")
	}
	if a.iface != "" && a.local.IsValid() {
		return a, fmt.Errorf("udp source: give iface or localaddr, not both")
	}
	return a, nil
}

func parsePort(s string) (int, error) {
	n := 0
	if s == "" || len(s) > 5 {
		return 0, errors.New("needs a port")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("bad port")
		}
		n = n*10 + int(c-'0')
	}
	if n < 1 || n > 65535 {
		return 0, errors.New("bad port")
	}
	return n, nil
}

// listenUDP opens the socket of a UDP source.
func listenUDP(a udpAddr) (*net.UDPConn, error) {
	network := "udp4"
	if a.ip.Is6() {
		network = "udp6"
	}
	if a.multicast() {
		ifi, err := a.ifi()
		if err != nil {
			return nil, err
		}
		return listenGroup(network, a.ip, a.port, ifi)
	}
	if !a.ip.IsValid() {
		network = "udp"
	}
	la := &net.UDPAddr{Port: a.port}
	if a.ip.IsValid() {
		la.IP = a.ip.AsSlice()
	}
	return net.ListenUDP(network, la)
}

// ifi is the multicast interface asked for (nil: the system's choice).
func (a udpAddr) ifi() (*net.Interface, error) {
	if a.iface != "" {
		return net.InterfaceByName(a.iface)
	}
	if !a.local.IsValid() {
		return nil, nil
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for i := range ifs {
		addrs, _ := ifs[i].Addrs()
		for _, ad := range addrs {
			if n, ok := ad.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Unmap() == a.local {
					return &ifs[i], nil
				}
			}
		}
	}
	return nil, fmt.Errorf("no interface has the address %s", a.local)
}

// listenGroup opens a socket bound to the group's address (not the any
// address: a socket bound to 0.0.0.0:port would also get every other group
// joined on that port, and headends put many groups on one port) and joins
// the group on ifi.
func listenGroup(network string, group netip.Addr, port int, ifi *net.Interface) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) { serr = reuse(int(fd)) }); err != nil {
			return err
		}
		return serr
	}}
	pc, err := lc.ListenPacket(context.Background(), network, netip.AddrPortFrom(group, uint16(port)).String())
	if err != nil {
		return nil, err
	}
	conn := pc.(*net.UDPConn)
	rc, err := conn.SyscallConn()
	if err != nil {
		conn.Close()
		return nil, err
	}
	var jerr error
	if err := rc.Control(func(fd uintptr) { jerr = joinGroup(int(fd), group, ifi) }); err != nil {
		jerr = err
	}
	if jerr != nil {
		conn.Close()
		return nil, fmt.Errorf("join %s: %w", group, jerr)
	}
	return conn, nil
}

// rtpPayload strips an RTP header (version 2, payload type 33, MPEG-TS)
// from a datagram that does not start with a sync byte.
func rtpPayload(d []byte) []byte {
	if len(d) < 12 || d[0] == ts.SyncByte || d[0]>>6 != 2 || d[1]&0x7F != 33 {
		return d
	}
	n := 12 + 4*int(d[0]&0x0F)
	if d[0]&0x10 != 0 { // extension header
		if len(d) < n+4 {
			return nil
		}
		n += 4 + 4*(int(d[n+2])<<8|int(d[n+3]))
	}
	if len(d) < n {
		return nil
	}
	if d[0]&0x20 != 0 { // padding: its length is the last byte
		p := int(d[len(d)-1])
		if p == 0 || n+p > len(d) {
			return nil
		}
		d = d[:len(d)-p]
	}
	return d[n:]
}

// runUDP reads a UDP source until ctx ends or no packet came for the stall
// time. A socket that cannot be opened (port in use, no such interface) is
// transient: it may be free on the next try.
func (r *Reader) runUDP(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), batchN int) error {
	u, _ := url.Parse(spec.URL) // Validate parsed it
	a, err := parseUDP(u)
	if err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	conn, err := listenUDP(a)
	if err != nil {
		return &Error{Kind: KindTransient, Err: err}
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(4 << 20) // bursts of a multicast feed; the kernel may give less

	dgram := make([]byte, 65536)
	buf := make([]byte, 0, 64*1024)
	var out []byte // whole packets not handed over yet: datagrams carry 7, a batch more
	last, flushed := time.Now(), time.Now()
	flush := func() {
		if len(out) > 0 {
			sink(out)
			out = nil
		}
		flushed = time.Now()
	}
	defer func() {
		if out != nil {
			PutBatch(out)
		}
	}()
	for {
		if ctx.Err() != nil {
			return &Error{Kind: KindStopped, Err: ctx.Err()}
		}
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		n, _, rerr := conn.ReadFromUDP(dgram)
		if time.Since(flushed) >= 20*time.Millisecond {
			flush()
		}
		if rerr != nil {
			var ne net.Error
			if errors.As(rerr, &ne) && ne.Timeout() {
				if time.Since(last) > stall() {
					return &Error{Kind: KindStall}
				}
				continue
			}
			if ctx.Err() != nil {
				return &Error{Kind: KindStopped, Err: ctx.Err()}
			}
			return &Error{Kind: KindTransient, Err: rerr}
		}
		buf = append(buf, rtpPayload(dgram[:n])...)
		// align as the HTTP reader does: a sync byte with another one a packet later
		start := 0
		for start < len(buf) && !(buf[start] == ts.SyncByte && (start+ts.PacketSize >= len(buf) || buf[start+ts.PacketSize] == ts.SyncByte)) {
			start++
		}
		whole := (len(buf) - start) / ts.PacketSize
		if whole > 0 {
			last = time.Now()
			data := buf[start : start+whole*ts.PacketSize]
			for len(data) > 0 {
				if out == nil {
					out = GetBatch(batchN)
				}
				k := min(len(data)/ts.PacketSize, batchN-len(out)/ts.PacketSize)
				out = append(out, data[:k*ts.PacketSize]...)
				data = data[k*ts.PacketSize:]
				if len(out) >= batchN*ts.PacketSize {
					flush()
				}
			}
		} else if time.Since(last) > stall() {
			return &Error{Kind: KindStall} // datagrams, but no MPEG-TS in them
		}
		rest := copy(buf, buf[start+whole*ts.PacketSize:])
		buf = buf[:rest]
		if len(buf) > 32*1024 { // never grows without packets
			buf = buf[:0]
		}
	}
}
