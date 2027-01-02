package streamlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMoveMain moves Main to another server end to end (#147,
// IPTVOS_TEST_DATABASE_URL; pg_dump and pg_restore): Main A with a load
// balancer and a viewer prepares a move and makes a backup; Main B is
// restored from it (database, SECRET_KEY, the link keys) on another
// database and data folder and claims the move with the code. A checks the
// code and that B holds its link CA, tells the load balancer and stops
// taking viewers; the load balancer keeps its identity (no new enrollment),
// takes B's address and connects there, its viewer plays on (the bridge)
// and B sends new viewers to it. A wrong code, a second claim, a forged
// main_moved and a Main of another CA are refused; the operator's
// re-point checks the CA. While the move is prepared A's servers are
// locked, and a claim is refused when they changed all the same or when it
// names another server than the owner entered. A claim whose answer was
// lost is taken as done when repeated; after the move an agent before
// protocol 24 gets no answer from A (its bridge ends, K-251).
func TestMoveMain(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("pg_dump is not installed (the backup of the move needs it)")
	}
	withMove := func(dir *string) func(*Options) {
		return func(o *Options) {
			if *dir == "" {
				*dir = o.DataDir
			}
			o.DataDir = *dir
			o.Move = mainmove.New(store.New(o.Pool), *dir)
		}
	}
	// every Main of this test listens on 127.0.0.1 (a real move refuses it)
	wasLoop := uplink.AllowLoopbackMain(true)
	t.Cleanup(func() { uplink.AllowLoopbackMain(wasLoop) })
	var dirA string
	a := newRig(t, withMove(&dirA))

	// a channel, a line, a load balancer and a viewer on it
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("move-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := a.st.Pool().QueryRow(a.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = a.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	a.line("mover", "pw-mover", 0)
	lb := a.addServer("lb-move")
	waitUntil(t, "the load balancer on A", 10*time.Second, func() bool { return a.servers()[lb.id].Connected })
	waitUntil(t, "the channel on the load balancer", 10*time.Second, func() bool {
		for _, c := range lb.a.Status().Channels {
			if c.ID == fmt.Sprintf("c%d", ch) {
				return true
			}
		}
		return false
	})
	code, u := a.panelPlay("mover", "pw-mover", ch, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("play on A: %d", code)
	}
	v := a.play(u, false)
	certBefore, _ := os.ReadFile(filepath.Join(lb.state, "cert.pem"))

	// A prepares the move (the code is shown once) and makes the backup
	fp, err := a.e.ServersFingerprint(a.ctx)
	if err != nil {
		t.Fatal(err)
	}
	moveCode, rec, err := a.e.o.Move.Prepare(a.ctx, "203.0.113.5", a.e.LinkURL(), fp)
	if err != nil {
		t.Fatal(err)
	}
	// the servers are locked until the move is claimed or cancelled
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/admin/engine/servers", `{"name":"lb-late","play_url":"http://198.51.100.20:8090"}`},
		{"POST", fmt.Sprintf("/api/admin/engine/servers/%d/cancel", lb.id), ""},
		{"DELETE", fmt.Sprintf("/api/admin/engine/servers/%d", lb.id), ""},
		{"POST", fmt.Sprintf("/api/admin/engine/servers/%d/code", lb.id), ""},
		{"POST", "/api/admin/engine/install", `{"name":"lb-ssh","host":"198.51.100.21","password":"x"}`},
	} {
		w := httptest.NewRecorder()
		a.api.ServeHTTP(w, httptest.NewRequest(c.method, c.path, strings.NewReader(c.body)))
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.move_servers_locked") {
			t.Fatalf("%s %s while a move is prepared: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	if err := a.e.storeEnrollment(lb.id, mustCert(t, lb.state), make([]byte, 32)); !errors.Is(err, mainmove.ErrPending) {
		t.Fatalf("an enrollment while a move is prepared: %v", err)
	}
	if !a.servers()[lb.id].Connected {
		t.Fatal("the load balancer was dropped by a refused change")
	}
	var file bytes.Buffer
	pass := []byte("a long move passphrase")
	if err := backup.Write(a.ctx, &file, pass, backup.Source{DatabaseURL: dbURL, PgBinDir: os.Getenv("PG_BIN_DIR"),
		Settings: map[string]string{"SECRET_KEY": "streamlink e2e test secret key"}, DataDir: dirA, Version: "test"}); err != nil {
		t.Skipf("pg_dump: %v", err) // a client older than the server (a warning in CI, as the backup's own round trip)
	}

	// B: a fresh database and data folder, restored from the backup
	dst := fmt.Sprintf("iptvos_move_%d", os.Getpid())
	if _, err := a.st.Pool().Exec(a.ctx, "DROP DATABASE IF EXISTS "+dst+" WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.st.Pool().Exec(a.ctx, "CREATE DATABASE "+dst); err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(dbURL)
	pu.Path = "/" + dst
	dirB := t.TempDir()
	if _, err := backup.Restore(a.ctx, bytes.NewReader(file.Bytes()), pass, backup.RestoreOptions{DatabaseURL: pu.String(),
		PgBinDir: os.Getenv("PG_BIN_DIR"), DataDir: dirB}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dirB, keyFile)); err != nil {
		t.Fatalf("the link keys did not come with the backup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "move")); !os.IsNotExist(err) {
		t.Fatal("the move marker came with the backup")
	}
	b := newRigOn(t, pu.String(), false, withMove(&dirB))
	t.Cleanup(func() { _, _ = a.st.Pool().Exec(context.Background(), "DROP DATABASE IF EXISTS "+dst+" WITH (FORCE)") })
	if b.e.keys.CA.Fingerprint() != a.e.keys.CA.Fingerprint() {
		t.Fatal("B has another link CA")
	}
	if b.e.LinkURL() == a.e.LinkURL() {
		t.Fatal("A and B listen on one address")
	}

	// the restored copy takes no claim; A's own panel claims nothing
	if _, err := a.e.ClaimMove(a.ctx, moveCode); !errors.Is(err, mainmove.ErrIsSource) {
		t.Fatalf("A claimed its own move: %v", err)
	}
	// a wrong code: refused, A goes on
	if _, err := b.e.ClaimMove(b.ctx, "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("a wrong code: %v", err)
	}
	if a.e.moved() {
		t.Fatal("A moved on a wrong code")
	}
	// a claim without the link CA's certificate is refused at the door
	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsInsecure()}}
	resp, err := plain.Post(a.e.LinkURL()+moveClaimPath, "application/json",
		strings.NewReader(fmt.Sprintf(`{"id":%q,"code":%q,"new_url":"https://127.0.0.1:1","new_panel":"https://x.example.com"}`, rec.ID, moveCode)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || a.e.moved() {
		t.Fatalf("a claim without a certificate: %d", resp.StatusCode)
	}

	// B listens on 127.0.0.1, not on the address the owner entered: refused
	if _, err := b.e.ClaimMove(b.ctx, moveCode); err == nil || !strings.Contains(err.Error(), "not the one entered") || a.e.moved() {
		t.Fatalf("a claim for another server than entered: %v", err)
	}
	wasTarget := checkMoveTarget
	checkMoveTarget = func(ctx context.Context, prepared, u string) error {
		if prepared == "203.0.113.5" && u == b.e.LinkURL() { // this test's stand-in for the new server
			return nil
		}
		return moveTarget(ctx, prepared, u)
	}
	t.Cleanup(func() { checkMoveTarget = wasTarget })

	// the servers changed after the backup (a change that slipped past the lock): refused
	late, err := a.e.d.create(a.ctx, serverIn{Name: "lb-slipped", PlayURL: "http://198.51.100.22:8090"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.e.ClaimMove(b.ctx, moveCode); err == nil || !strings.Contains(err.Error(), "changed after the move's backup") || a.e.moved() {
		t.Fatalf("a claim after the servers changed: %v", err)
	}
	if err := a.e.d.remove(a.ctx, late.ID); err != nil {
		t.Fatal(err)
	}

	// the claim (B's record kept: its answer will be "lost" below)
	beforeClaim, err := b.st.Setting(b.ctx, "main_move", "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.e.ClaimMove(b.ctx, moveCode)
	if err != nil {
		t.Fatal(err)
	}
	if res.Told != 1 || res.Servers != 1 {
		t.Fatalf("told %d of %d", res.Told, res.Servers)
	}
	if !a.e.moved() {
		t.Fatal("A is not in moved mode")
	}
	waitUntil(t, "the load balancer on B", 15*time.Second, func() bool { return b.servers()[lb.id].Connected })
	id, err := uplink.LoadIdentity(lb.state)
	if err != nil || id.MainURL != b.e.LinkURL() {
		t.Fatalf("the identity names %q (%v), B is %s", id.MainURL, err, b.e.LinkURL())
	}
	if certAfter, _ := os.ReadFile(filepath.Join(lb.state, "cert.pem")); !bytes.Equal(certAfter, certBefore) {
		t.Fatal("the load balancer enrolled again")
	}
	v.playing(t) // the viewer did not notice
	if r, _, _ := b.e.o.Move.Get(b.ctx); r == nil || r.State != mainmove.StateArrived {
		t.Fatalf("B's record: %+v", r)
	}
	if list, err := b.e.MoveServers(b.ctx, *mustRecord(t, b).ArrivedAt); err != nil || len(list) != 1 || !list[0].Reached {
		t.Fatalf("B's check page: %+v %v", list, err)
	}

	// A takes no viewers, B does
	if code, _ := a.panelPlay("mover", "pw-mover", ch, "127.0.0.1"); code == http.StatusFound {
		t.Fatal("A issued a token after the move")
	}
	code, u = b.panelPlay("mover", "pw-mover", ch, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("play on B: %d", code)
	}
	v2 := a.play(u, false) // the same load balancer (a.byHost knows its address)
	v2.playing(t)

	// the code is spent; a second claim and A's link refuse
	if _, err := b.e.ClaimMove(b.ctx, moveCode); err == nil {
		t.Fatal("claimed twice")
	}
	// the claim's answer lost: B still waits for it and claims again; A
	// says it moved here, and B notes it arrived
	arrivedAt := *mustRecord(t, b).ArrivedAt
	if err := b.st.SetSetting(b.ctx, "main_move", beforeClaim); err != nil {
		t.Fatal(err)
	}
	if again, err := b.e.ClaimMove(b.ctx, moveCode); err != nil || again.Told != 1 {
		t.Fatalf("the repeated claim after a lost answer: %+v %v", again, err)
	}
	if r := mustRecord(t, b); r.State != mainmove.StateArrived || r.ArrivedAt.Before(arrivedAt) {
		t.Fatalf("B after the repeated claim: %+v", r)
	}
	if _, err := a.e.o.Move.CheckClaim(a.ctx, rec.ID, moveCode); !errors.Is(err, mainmove.ErrMoved) {
		t.Fatalf("A took the code again: %v", err)
	}

	// a forged main_moved (another key) and a signed one to a Main of
	// another CA: the load balancer stays on B
	_, otherKey, _ := ed25519.GenerateKey(nil)
	forged := uplink.SignMoved(otherKey, lb.id, "https://127.0.0.1:1", time.Now())
	b.e.hub.Send(lb.id, uplink.Message{Type: uplink.MsgMainMoved, Moved: &forged})
	stranger := otherCAServer(t)
	lure := uplink.SignMoved(b.e.keys.Token, lb.id, stranger, time.Now())
	b.e.hub.Send(lb.id, uplink.Message{Type: uplink.MsgMainMoved, Moved: &lure})
	time.Sleep(time.Second)
	if id, _ := uplink.LoadIdentity(lb.state); id.MainURL != b.e.LinkURL() || !b.servers()[lb.id].Connected {
		t.Fatalf("the load balancer left B for %q", id.MainURL)
	}
	v2.playing(t)

	// the operator's re-point (iptvos main-address): another CA refused, B's taken
	if _, err := uplink.Repoint(b.ctx, lb.state, stranger); err == nil || !strings.Contains(err.Error(), "link CA") {
		t.Fatalf("re-point to another CA: %v", err)
	}
	if got, err := uplink.Repoint(b.ctx, lb.state, b.e.LinkURL()); err != nil || got != b.e.LinkURL() {
		t.Fatalf("re-point to B: %q %v", got, err)
	}

	// A's link port: a reconnect gets only the new address
	waitUntil(t, "A has no stream", 10*time.Second, func() bool { return len(a.e.hub.Connected()) == 0 })
	id, err = uplink.LoadIdentity(lb.state)
	if err != nil {
		t.Fatal(err)
	}
	control := func() (int, string) {
		hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
			RootCAs: id.CAs, Certificates: []tls.Certificate{id.TLS}, MinVersion: tls.VersionTLS13}}}
		resp, err := hc.Get(a.e.LinkURL() + "/lb/v1/control")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.String()
	}
	if code, body := control(); code != http.StatusOK || !strings.Contains(body, uplink.MsgMainMoved) || !strings.Contains(body, b.e.LinkURL()) {
		t.Fatalf("a protocol 24 agent at A: %d %s", code, body)
	}
	// an agent before 24 would take that answer as contact with Main and
	// keep admitting nobody past the bridge: it gets 410, its contact goes stale
	// (on record too: a refresh of A's servers reads it back)
	if _, err := a.st.Pool().Exec(a.ctx, `UPDATE engine_servers SET protocol = $2 WHERE id = $1`, lb.id, MovedProtocol-1); err != nil {
		t.Fatal(err)
	}
	// A refresh that read the row before may still put the old number back:
	// it is set until it holds.
	code, body := 0, ""
	for i := 0; i < 20 && code != http.StatusGone; i++ {
		if i > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		a.e.mu.Lock()
		s := a.e.servers[lb.id]
		s.Protocol = MovedProtocol - 1
		a.e.servers[lb.id] = s
		if l, ok := a.e.live[lb.id]; ok {
			l.rep.Protocol = MovedProtocol - 1
		}
		a.e.mu.Unlock()
		code, body = control()
	}
	if code != http.StatusGone || strings.Contains(body, uplink.MsgMainMoved) {
		t.Fatalf("a protocol 23 agent at A: %d %s", code, body)
	}
}

// mustCert: a load balancer's certificate (its identity in dir).
func mustCert(t *testing.T, dir string) *x509.Certificate {
	t.Helper()
	id, err := uplink.LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(id.TLS.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustRecord(t *testing.T, r *rig) *mainmove.Record {
	t.Helper()
	rec, _, err := r.e.o.Move.Get(r.ctx)
	if err != nil || rec == nil || rec.ArrivedAt == nil {
		t.Fatalf("record: %+v %v", rec, err)
	}
	return rec
}

// otherCAServer: a link port of another panel (its own CA) on 127.0.0.1.
func otherCAServer(t *testing.T) string {
	t.Helper()
	ca, err := uplink.NewCA("another panel")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	h := &uplink.Hub{CA: ca}
	s := httptest.NewUnstartedServer(h.Handler())
	s.TLS = h.TLSConfig(cert)
	s.StartTLS()
	t.Cleanup(s.Close)
	return s.URL
}

func tlsInsecure() *tls.Config { return &tls.Config{InsecureSkipVerify: true} } //nolint:gosec // the test's client without a certificate
