// Package proxytest has local stand-ins for the proxies a source can go out
// through: HTTP, HTTPS and SOCKS5, working or failing in the ways a proxy
// fails. For tests only.
package proxytest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// How a stand-in behaves.
const (
	Works   = iota
	Silent  // accepts and never answers
	NoLogin // refuses every login (407, a SOCKS5 refusal)
	Refuses // refuses to connect anywhere (403, SOCKS5 "not allowed")
	Gateway // says it cannot reach the source (502, SOCKS5 "host unreachable")
	Stuck   // works, and never gets an answer from the source
)

// Proxy is a running stand-in.
type Proxy struct {
	Kind string // http, https, socks5
	Addr string // 127.0.0.1:port
	// User and Pass: the login it asks for ("": none).
	User, Pass string
	// Roots trusts an HTTPS stand-in's certificate (Cert).
	Roots *x509.CertPool
	Cert  *x509.Certificate

	mode atomic.Int32
	only atomic.Value // the one source (host:port) it goes to; refuses the others
	// breakAfter: the bytes of the source it passes on before it cuts the
	// connection (0: all).
	breakAfter atomic.Int64

	most    atomic.Int32 // connections at once (0: any number)
	Conns   atomic.Int32 // connections accepted
	Turns   atomic.Int32 // messages of the client it answered before the source's bytes flowed
	Through atomic.Int32 // connections that reached a source

	ln    net.Listener
	mu    sync.Mutex
	conns map[net.Conn]bool
	from  map[string]bool // the addresses it reached sources from
}

// Start runs a stand-in of kind until the test ends.
func Start(t testing.TB, kind string) *Proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{Kind: kind, Addr: ln.Addr().String(), ln: ln, conns: map[net.Conn]bool{}, from: map[string]bool{}}
	if kind == "https" {
		cert, roots := selfSigned(t)
		p.Roots, p.Cert = roots, cert.Leaf
		p.ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}})
	}
	go p.serve()
	t.Cleanup(p.Stop)
	return p
}

// Set changes how it behaves from the next connection on.
func (p *Proxy) Set(mode int) { p.mode.Store(int32(mode)) }

// Only makes it refuse every source but target (host:port; "": none).
func (p *Proxy) Only(target string) { p.only.Store(target) }

// refuses tells whether it does not want to go to target.
func (p *Proxy) refuses(target string) bool {
	only, _ := p.only.Load().(string)
	return only != "" && only != target
}

// BreakAfter makes it cut every connection after n bytes of the source.
func (p *Proxy) BreakAfter(n int64) { p.breakAfter.Store(n) }

// Most makes it close every connection beyond n at once, as a proxy does
// whose login allows no more.
func (p *Proxy) Most(n int) { p.most.Store(int32(n)) }

// Open is how many connections it has now.
func (p *Proxy) Open() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns)
}

// Stop closes the listener and every connection: the proxy is gone.
func (p *Proxy) Stop() {
	p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		c.Close()
	}
}

// Carried tells whether a connection a source sees from addr (its
// RemoteAddr) is one of this proxy's.
func (p *Proxy) Carried(addr string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.from[addr]
}

// dial opens the connection to a source.
func (p *Proxy) dial(addr string) (net.Conn, error) {
	up, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err == nil {
		p.mu.Lock()
		p.from[up.LocalAddr().String()] = true
		p.mu.Unlock()
	}
	return up, err
}

func selfSigned(t testing.TB) (tls.Certificate, *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "proxy stand-in"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, roots
}

func (p *Proxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.Conns.Add(1)
		p.mu.Lock()
		p.conns[c] = true
		most := int(p.most.Load())
		many := most > 0 && len(p.conns) > most
		p.mu.Unlock()
		go func() {
			defer func() {
				c.Close()
				p.mu.Lock()
				delete(p.conns, c)
				p.mu.Unlock()
			}()
			if many {
				return
			}
			mode := int(p.mode.Load())
			if mode == Silent {
				_, _ = io.Copy(io.Discard, c)
				return
			}
			if p.Kind == "socks5" {
				p.socks(c, mode)
			} else {
				p.http(c, mode)
			}
		}()
	}
}

// pipe passes bytes between the client and the source until one side ends,
// or the stand-in cuts it.
func (p *Proxy) pipe(c, up net.Conn, fromClient io.Reader) {
	defer up.Close()
	p.Through.Add(1)
	go func() {
		_, _ = io.Copy(up, fromClient)
		if tc, ok := up.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	if n := p.breakAfter.Load(); n > 0 {
		_, _ = io.CopyN(c, up, n)
		return
	}
	_, _ = io.Copy(c, up)
}

func (p *Proxy) loginOK(r *http.Request) bool {
	if p.User == "" && p.Pass == "" {
		return true
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(p.User+":"+p.Pass))
	return r.Header.Get("Proxy-Authorization") == want
}

func (p *Proxy) http(c net.Conn, mode int) {
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	p.Turns.Add(1)
	answer := func(status int) {
		_, _ = io.WriteString(c, "HTTP/1.1 "+strconv.Itoa(status)+" "+http.StatusText(status)+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
	}
	switch {
	case mode == NoLogin || !p.loginOK(req):
		_, _ = io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"stand-in\"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	case req.Method != http.MethodConnect && !req.URL.IsAbs(): // not a request for a proxy
		answer(http.StatusBadRequest)
		return
	case mode == Refuses || p.refuses(req.Host): // (an absolute address is its Host too)
		answer(http.StatusForbidden)
		return
	case mode == Stuck:
		_, _ = io.Copy(io.Discard, c)
		return
	case mode == Gateway:
		answer(http.StatusBadGateway)
		return
	}
	if req.Method == http.MethodConnect {
		up, err := p.dial(req.Host)
		if err != nil {
			answer(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
		p.pipe(c, up, br)
		return
	}
	up, err := p.dial(req.URL.Host)
	if err != nil {
		answer(http.StatusBadGateway)
		return
	}
	req.Header.Del("Proxy-Authorization")
	req.Header.Del("Proxy-Connection")
	req.RequestURI = ""
	if err := req.Write(up); err != nil {
		up.Close()
		return
	}
	p.pipe(c, up, br)
}

func (p *Proxy) socks(c net.Conn, mode int) {
	var b [262]byte
	if _, err := io.ReadFull(c, b[:2]); err != nil || b[0] != 5 {
		return
	}
	n := int(b[1])
	if _, err := io.ReadFull(c, b[:n]); err != nil {
		return
	}
	p.Turns.Add(1)
	login := p.User != "" || p.Pass != "" || mode == NoLogin
	offered := func(m byte) bool {
		for _, x := range b[:n] {
			if x == m {
				return true
			}
		}
		return false
	}
	switch {
	case login && offered(2):
		_, _ = c.Write([]byte{5, 2})
		if _, err := io.ReadFull(c, b[:2]); err != nil {
			return
		}
		ul := int(b[1])
		if _, err := io.ReadFull(c, b[:ul+1]); err != nil {
			return
		}
		user := string(b[:ul])
		pl := int(b[ul])
		if _, err := io.ReadFull(c, b[:pl]); err != nil {
			return
		}
		p.Turns.Add(1)
		if mode == NoLogin || user != p.User || string(b[:pl]) != p.Pass {
			_, _ = c.Write([]byte{1, 1})
			return
		}
		_, _ = c.Write([]byte{1, 0})
	case login:
		_, _ = c.Write([]byte{5, 0xFF})
		return
	default:
		_, _ = c.Write([]byte{5, 0})
	}
	if _, err := io.ReadFull(c, b[:4]); err != nil || b[1] != 1 {
		return
	}
	var host string
	switch b[3] {
	case 1:
		if _, err := io.ReadFull(c, b[:4]); err != nil {
			return
		}
		host = net.IP(b[:4]).String()
	case 4:
		if _, err := io.ReadFull(c, b[:16]); err != nil {
			return
		}
		host = net.IP(b[:16]).String()
	case 3:
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return
		}
		l := int(b[0])
		if _, err := io.ReadFull(c, b[:l]); err != nil {
			return
		}
		host = string(b[:l])
	default:
		return
	}
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return
	}
	p.Turns.Add(1)
	port := int(b[0])<<8 | int(b[1])
	reply := func(code byte) { _, _ = c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}) }
	switch {
	case mode == Refuses || p.refuses(net.JoinHostPort(host, strconv.Itoa(port))):
		reply(2)
		return
	case mode == Stuck:
		_, _ = io.Copy(io.Discard, c)
		return
	case mode == Gateway:
		reply(4)
		return
	}
	up, err := p.dial(net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			reply(5)
		} else {
			reply(4)
		}
		return
	}
	reply(0)
	p.pipe(c, up, c)
}
