package chaos

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// fakeMain is as much of Main as an agent in LB mode needs: enrollment, the
// link, tokens, the last report.
type fakeMain struct {
	hub     *uplink.Hub
	key     ed25519.PrivateKey
	link    *httptest.Server
	enrollS *httptest.Server
	enroll  *uplink.Enroller

	mu   sync.Mutex
	last uplink.Report
	n    int // reports so far
}

type anyLB struct{}

func (anyLB) Allowed(uint32, *x509.Certificate) bool { return true }

func newFakeMain(t *testing.T) *fakeMain {
	t.Helper()
	ca, err := uplink.NewCA("test link ca")
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	srv, err := ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m := &fakeMain{key: key}
	m.hub = &uplink.Hub{CA: ca, Registry: anyLB{}, Ping: 200 * time.Millisecond, OnReport: func(r uplink.Report) {
		m.mu.Lock()
		m.last, m.n = r, m.n+1
		m.mu.Unlock()
	}}
	m.link = httptest.NewUnstartedServer(m.hub.Handler())
	m.link.TLS = m.hub.TLSConfig(srv)
	m.link.StartTLS()
	t.Cleanup(m.link.Close)
	m.enroll = &uplink.Enroller{CA: ca, TokenKey: pub, MainURL: m.link.URL, Store: func(uint32, *x509.Certificate, []byte) error { return nil }}
	m.enrollS = httptest.NewUnstartedServer(m.enroll)
	m.enrollS.TLS = &tls.Config{Certificates: []tls.Certificate{srv}}
	m.enrollS.StartTLS()
	t.Cleanup(m.enrollS.Close)
	return m
}

func (m *fakeMain) token(line, ch uint64) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return access.Sign(m.key, access.Claims{Line: line, Channel: ch, LB: testLB, IP: netip.MustParseAddr("127.0.0.1"),
		Expires: time.Now().Add(access.TokenTTL).Truncate(time.Millisecond), Nonce: binary.BigEndian.Uint64(b[:])})
}

func (m *fakeMain) report() (uplink.Report, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last, m.n
}

// sessions waits for a report that began after now and returns its sessions
// by line.
func (m *fakeMain) sessions(t *testing.T) map[uint64][]uplink.ReportSession {
	t.Helper()
	_, n := m.report()
	eventually(t, "two more reports", 20*time.Second, func() bool { _, now := m.report(); return now >= n+2 })
	rep, _ := m.report()
	out := map[uint64][]uplink.ReportSession{}
	for _, s := range rep.Sessions {
		out[s.Line] = append(out[s.Line], s)
	}
	return out
}

const testLB = 7

// plainSource is a channel over plain HTTP at a provider that allows one
// connection at a time: a second one beside it is refused and counted.
type plainSource struct {
	srv     *httptest.Server
	conns   atomic.Int32 // connections that were answered
	refused atomic.Int32 // … while another one was still open
	open    atomic.Int32
	raw     bool // the body ends with the connection (HTTP/1.0) instead of chunks
}

func newPlainSource(t *testing.T, raw bool) *plainSource {
	t.Helper()
	s := &plainSource{raw: raw}
	g := &tstest.Gen{FPS: 25, GOP: 50, KeySize: 60000, FrameSize: 9000, ADTS: true} // about 2.5 Mbit/s, a keyframe every 2 s
	var mu sync.Mutex
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.open.Add(1) > 1 {
			s.open.Add(-1)
			s.refused.Add(1)
			http.Error(w, "one connection only", http.StatusForbidden)
			return
		}
		defer s.open.Add(-1)
		s.conns.Add(1)
		write := func(b []byte) error { _, err := w.Write(b); _ = http.NewResponseController(w).Flush(); return err }
		if s.raw {
			c, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer c.Close()
			_, _ = io.WriteString(c, "HTTP/1.0 200 OK\r\nContent-Type: video/mp2t\r\n\r\n")
			write = func(b []byte) error { _, err := c.Write(b); return err }
		} else {
			w.Header().Set("Content-Type", "video/mp2t")
		}
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
			}
			mu.Lock()
			b := g.Next()
			mu.Unlock()
			if write(b) != nil {
				return
			}
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// newHLSSource is an HLS channel over plain HTTP: 2 s segments with 1 s
// keyframes.
func newHLSSource(t *testing.T) (*tstest.HLS, string) {
	t.Helper()
	h := &tstest.HLS{Segs: tstest.HLSSegments(&tstest.Gen{FPS: 25, GOP: 25, ADTS: true}, 120, 50), Window: 6, Initial: 6, Target: 2, Start: time.Now()}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return h, srv.URL + "/live/index.m3u8"
}

// fetchedTwice lists the segments of h that were read more than once.
func fetchedTwice(h *tstest.HLS) (out []string) {
	for i := range h.Segs {
		if p := fmt.Sprintf("/live/seg/%d.ts", i); h.Hits(p) > 1 {
			out = append(out, p)
		}
	}
	return out
}

// lbRig is a rig whose agent is a stream server of a fakeMain: viewers come
// over TLS (play) and plain HTTP (web).
type lbRig struct {
	*rig
	m         *fakeMain
	play, web string
}

// newLBRig makes one; sources are the channels' (num 101, 102 …), more is
// added to the config.
func newLBRig(t *testing.T, m *fakeMain, more map[string]any, sources ...string) *lbRig {
	t.Helper()
	dir := t.TempDir()
	rt, err := os.MkdirTemp("", "ic")
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, exe: filepath.Join(dir, "iptv-agent"), cfg: filepath.Join(dir, "agent.json"), addr: freePort(t),
		rt: rt, hlsDir: filepath.Join(dir, "hls")}
	lf, err := os.Create(filepath.Join(dir, "agent.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lf.Close() })
	r.log = &logFile{f: lf}
	copyFile(t, filepath.Join(binDir, "iptv-agent"), r.exe)
	worker := filepath.Join(dir, "iptv-worker") // beside it, as installed
	copyFile(t, filepath.Join(binDir, "iptv-worker"), worker)
	state := filepath.Join(dir, "state")
	if _, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(testLB), state); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state, "play"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "play", "play.pem"), playPEM(t), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &lbRig{rig: r, m: m, play: freePort(t), web: freePort(t)}
	var chans []any
	for i, u := range sources {
		chans = append(chans, map[string]any{"id": "c" + strconv.Itoa(101+i), "num": 101 + i, "sources": []any{map[string]any{"url": u}}})
	}
	cfg := map[string]any{"listen": r.addr, "buffer_budget_mb": 256, "hls": map[string]any{"dir": r.hlsDir}, "channels": chans,
		"workers": map[string]any{"binary": worker, "runtime_dir": rt},
		"main":    map[string]any{"state_dir": state, "play_listen": l.play, "http_listen": l.web}}
	for k, v := range more {
		if k == "ca_file" { // the sources' certificate
			cfg["workers"].(map[string]any)[k] = v
			continue
		}
		cfg[k] = v
	}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(r.cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.cleanup)
	r.start()
	eventually(t, "the link to Main", 20*time.Second, func() bool { _, n := m.report(); return n > 0 })
	return l
}

// playPEM is a self-signed play certificate with its key.
func playPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"play.test"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	_ = pem.Encode(&b, &pem.Block{Type: "PRIVATE KEY", Bytes: kb})
	return b.Bytes()
}

// player is an MPEG-TS viewer that connects again with its session when its
// connection ends, as a player does.
type player struct {
	line  uint64
	sid   string
	leave func()

	mu     sync.Mutex
	data   []byte // of the current connection
	conns  int
	bytes  int64
	last   time.Time
	maxGap time.Duration
	gone   string // why it gave up
}

func insecure() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
}

// watchTS opens channel num for line over TLS or plain HTTP.
func (l *lbRig) watchTS(t *testing.T, overTLS bool, line, num uint64) *player {
	t.Helper()
	base := "http://" + l.web
	if overTLS {
		base = "https://" + l.play
	}
	p := &player{line: line}
	c := insecure()
	ctx, cancel := context.WithCancel(context.Background())
	u := fmt.Sprintf("%s/live/%d.ts?t=%s", base, num, l.m.token(line, num))
	first := make(chan error, 1)
	started := func(err error) { // only the first answer counts
		select {
		case first <- err:
		default:
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tries := 0
		for ctx.Err() == nil {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			resp, err := c.Do(req)
			if err != nil || resp.StatusCode != 200 {
				why := fmt.Sprint(err)
				if err == nil {
					why = resp.Status
					resp.Body.Close()
				}
				if p.sid == "" {
					started(fmt.Errorf("viewer: %s", why))
					return
				}
				if tries++; tries > 40 || err == nil && resp.StatusCode == http.StatusForbidden {
					p.mu.Lock()
					p.gone = why
					p.mu.Unlock()
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			tries = 0
			p.mu.Lock()
			if p.sid == "" {
				p.sid = resp.Request.URL.Query().Get("s")
				p.last = time.Now()
				u = fmt.Sprintf("%s/live/%d.ts?s=%s", base, num, p.sid)
			}
			p.conns++
			p.data = nil
			p.mu.Unlock()
			buf := make([]byte, 64*1024)
			for {
				n, err := resp.Body.Read(buf)
				now := time.Now()
				p.mu.Lock()
				if n > 0 {
					p.maxGap = max(p.maxGap, now.Sub(p.last))
					p.last = now
					p.data = append(p.data, buf[:n]...)
					p.bytes += int64(n)
				}
				p.mu.Unlock()
				if err != nil {
					break
				}
				started(nil)
			}
			resp.Body.Close()
		}
	}()
	if err := <-first; err != nil {
		cancel()
		t.Fatal(err)
	}
	p.leave = func() { cancel(); <-done }
	t.Cleanup(p.leave)
	return p
}

func (p *player) session() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sid
}

func (p *player) state() (data []byte, conns int, gap time.Duration, gone string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return bytes.Clone(p.data), p.conns, p.maxGap, p.gone
}

func (p *player) resetGap() {
	p.mu.Lock()
	p.maxGap = 0
	p.mu.Unlock()
}

// plays waits until the player got more data than now.
func (p *player) plays(t *testing.T, what string) {
	t.Helper()
	p.mu.Lock()
	n := p.bytes
	p.mu.Unlock()
	eventually(t, what, 15*time.Second, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.bytes > n+100_000
	})
}

var pidRe = regexp.MustCompile(`pid (\d+)`)

// upgrade runs iptv-agent upgrade and returns the new agent's pid.
func (r *rig) upgrade(t *testing.T) (pid int, took time.Duration) {
	t.Helper()
	copyFile(t, binDirAgent(), r.exe)
	start := time.Now()
	out, err := r.run("upgrade", "-config", r.cfg)
	took = time.Since(start)
	m := pidRe.FindStringSubmatch(out)
	if err != nil || m == nil {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	pid, _ = strconv.Atoi(m[1])
	r.adopt(pid)
	return pid, took
}

// rssMB is a process's resident memory (ps, so it works on macOS too).
func rssMB(pid int) float64 {
	b, err := osExec("ps", "-o", "rss=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0
	}
	kb, _ := strconv.ParseFloat(strings.TrimSpace(b), 64)
	return kb / 1024
}
