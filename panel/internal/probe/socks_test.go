package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// socks5 is a minimal SOCKS5 proxy (no login, CONNECT to an IPv4 address or a name).
func socks5(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				b := make([]byte, 262)
				if _, err := io.ReadFull(c, b[:2]); err != nil {
					return
				}
				io.ReadFull(c, b[:int(b[1])])
				c.Write([]byte{5, 0})
				if _, err := io.ReadFull(c, b[:4]); err != nil {
					return
				}
				var host string
				switch b[3] {
				case 1:
					io.ReadFull(c, b[:4])
					host = net.IP(b[:4]).String()
				case 3:
					io.ReadFull(c, b[:1])
					n := int(b[0])
					io.ReadFull(c, b[:n])
					host = string(b[:n])
				}
				io.ReadFull(c, b[:2])
				port := int(b[0])<<8 | int(b[1])
				up, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
				if err != nil {
					return
				}
				defer up.Close()
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(up, c)
				io.Copy(c, up)
			}(c)
		}
	}()
	return ln.Addr().String()
}

// TestProbeThroughSOCKS5: the look at an answer's first bytes (for stations
// that answer "ICY") does not hold up a proxy's handshake.
func TestProbeThroughSOCKS5(t *testing.T) {
	pkt := make([]byte, 188*200)
	for i := 0; i < len(pkt); i += 188 {
		pkt[i] = 0x47
		pkt[i+1], pkt[i+2] = 0x1f, 0xff
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(pkt)
	}))
	defer srv.Close()
	proxy, _ := url.Parse("socks5://" + socks5(t))
	res := Probe(context.Background(), srv.URL+"/a.ts", Options{Timeout: 6 * time.Second, Proxy: proxy})
	if res.Format != "mpegts" { // (null packets: it has no tracks, but it was reached and read)
		t.Errorf("through a SOCKS5 proxy: format %q, error %q", res.Format, res.Error)
	}
}
