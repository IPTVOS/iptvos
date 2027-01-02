package source

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The look at an answer's first bytes never waits for more than the peer
// sent, unless they may still become "ICY ": the two bytes a SOCKS5 proxy
// answers its greeting with come through at once (the proxy waits for the
// next question, it sends no more).
func TestICYConnPassesShortAnswers(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		writes []string
		want   string
	}{
		{"a SOCKS5 greeting's answer", []string{"\x05\x00"}, "\x05\x00"},
		{"one byte", []string{"H"}, "H"},
		{"an ICY answer at once", []string{"ICY 200 OK\r\n"}, "HTTP/1.0 200 OK\r\n"},
		{"an ICY answer byte by byte", []string{"I", "C", "Y", " ", "200 OK\r\n"}, "HTTP/1.0 200 OK\r\n"},
		{"an I that is none", []string{"I", "Cx"}, "ICx"},
		{"an I and the end", []string{"I"}, "I"},
	} {
		here, there := net.Pipe()
		go func() {
			for _, w := range c.writes {
				_, _ = there.Write([]byte(w))
			}
			if c.name == "an I and the end" || c.name == "an I that is none" || len(c.writes) > 1 {
				_ = there.Close() // the others stay open: the read must not wait for more
			}
		}()
		conn := &icyConn{Conn: here}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var got []byte
		buf := make([]byte, 64)
		for len(got) < len(c.want) {
			n, err := conn.Read(buf)
			got = append(got, buf[:n]...)
			if err != nil {
				break
			}
		}
		if string(got) != c.want {
			t.Errorf("%s: read %q, want %q", c.name, got, c.want)
		}
		_ = here.Close()
		_ = there.Close()
	}
}

// Under TLS the wrapped connection carries records: the handshake and the
// answer pass as they are.
func TestICYDialUnderTLS(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ICY is a word here") }))
	defer srv.Close()
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = icyDial((&net.Dialer{}).DialContext)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "ICY is a word here" {
		t.Errorf("body %q", b)
	}
}
