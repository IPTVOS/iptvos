package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.0.0-beta.2", "1.0.0-beta.1", true},
		{"1.0.0-beta.10", "1.0.0-beta.9", true},
		{"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.1", "1.0.0-beta.9", true},
		{"1.0.0-beta.1", "1.0.0", false},
		{"1.0.1", "1.0.0", true},
		{"1.10.0", "1.9.9", true},
		{"1.0.0-beta.1", "1.0.0-beta.1", false},
		{"1.0.0-beta.2", "dev", false},
		{"1.0.0-beta.1.1", "1.0.0-beta.1", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func beta() string { return "beta" }

func TestCheck(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	keyFile := filepath.Join(t.TempDir(), "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)

	channel := []byte("1.0.0-beta.2\n")
	sig := ed25519.Sign(priv, channel)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/channels/beta":
			_, _ = w.Write(channel)
		case "/download/channels/beta.sig":
			_, _ = w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := New(srv.URL, beta, keyFile, "1.0.0-beta.1").Check(context.Background())
	if st.Error != "" || st.Latest != "1.0.0-beta.2" || !st.Available {
		t.Fatalf("%+v", st)
	}
	if st := New(srv.URL, beta, keyFile, "1.0.0-beta.2").Check(context.Background()); st.Available {
		t.Fatalf("same version offered: %+v", st)
	}
	// a channel file signed with another key is not trusted
	sig = ed25519.Sign(ed25519.NewKeyFromSeed(make([]byte, 32)), channel)
	if st := New(srv.URL, beta, keyFile, "1.0.0-beta.1").Check(context.Background()); st.Error == "" || st.Available {
		t.Fatalf("bad signature accepted: %+v", st)
	}
	if st := New("", beta, keyFile, "1.0.0-beta.2-dev").Status(); st.Configured || !st.Dev {
		t.Fatalf("dev: %+v", st)
	}
}

func TestVerifyRelease(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
	name := "iptvos-1.2.3.tar.gz"
	pkg := []byte("release")
	_ = os.WriteFile(filepath.Join(dir, name), pkg, 0o644)
	if err := VerifyRelease(keyFile, dir, name); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("unsigned accepted: %v", err)
	}
	sum := sha256.Sum256(pkg)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	_ = os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), ed25519.Sign(priv, sums), 0o644)
	if err := VerifyRelease(keyFile, dir, name); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRelease(keyFile, dir, "iptvos-9.9.9.tar.gz"); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("unlisted file accepted: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, name), []byte("changed"), 0o644)
	if err := VerifyRelease(keyFile, dir, name); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("changed file accepted: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), ed25519.Sign(ed25519.NewKeyFromSeed(make([]byte, 32)), sums), 0o644)
	if err := VerifyRelease(keyFile, dir, name); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("foreign signature accepted: %v", err)
	}
}

// TestChannelSwitch: after the channel setting changes, the status says the
// new channel is not checked yet (nothing from the old one is offered), and
// the next check reads the new channel's file. Stable offering an older
// version than the beta that runs is no update (never a downgrade).
func TestChannelSwitch(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	keyFile := filepath.Join(t.TempDir(), "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
	files := map[string][]byte{"beta": []byte("2.1.0-beta.1\n"), "stable": []byte("2.0.0\n")}
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		for ch, body := range files {
			switch r.URL.Path {
			case ChannelPath(ch):
				_, _ = w.Write(body)
				return
			case ChannelPath(ch) + ".sig":
				_, _ = w.Write(ed25519.Sign(priv, body))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ch := "beta"
	c := New(srv.URL, func() string { return ch }, keyFile, "2.0.1-beta.2")
	if st := c.Check(context.Background()); st.Channel != "beta" || !st.Available || st.Latest != "2.1.0-beta.1" {
		t.Fatalf("beta: %+v", st)
	}
	ch = "stable"
	if st := c.Status(); st.Channel != "stable" || st.Available || st.Latest != "" || st.CheckedAt != nil {
		t.Fatalf("switched, not checked: %+v", st)
	}
	if st := c.Check(context.Background()); st.Channel != "stable" || st.Latest != "2.0.0" || st.Available {
		t.Fatalf("stable older than the running beta must not be offered: %+v", st)
	}
	for _, p := range asked {
		if !strings.HasPrefix(p, "/download/channels/") {
			t.Fatalf("asked for %s: only the channel files may be fetched", p)
		}
	}
}

// TestNextCheck: while Run runs the status says when the panel reads the
// channel by itself next (a minute after the start); not before, not after.
func TestNextCheck(t *testing.T) {
	c := New("http://127.0.0.1:1", func() string { return "stable" }, "", "1.0.0")
	if c.Status().NextCheckAt != nil {
		t.Fatal("a next check before Run")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx, 2*time.Hour); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for c.Status().NextCheckAt == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	next := c.Status().NextCheckAt
	if next == nil || next.Before(time.Now().Add(50*time.Second)) || next.After(time.Now().Add(61*time.Second)) {
		t.Fatalf("next check: %v", next)
	}
	cancel()
	<-done
	if c.Status().NextCheckAt != nil {
		t.Fatal("a next check after Run stopped")
	}
}

// TestCheckViaHost: with the release token the host reads the channel for
// the panel (iptvos release-channels): the panel asks with its request file,
// waits for the host's status and checks the signature itself.
func TestCheckViaHost(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	tmp := t.TempDir()
	keyFile := filepath.Join(tmp, "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
	dir, req := filepath.Join(tmp, "channels"), filepath.Join(tmp, "core", "release-check")
	_ = os.MkdirAll(filepath.Dir(req), 0o755)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the panel read %s itself", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := New(srv.URL, beta, keyFile, "1.0.0-beta.1")
	c.SetHost(dir, req)
	c.hostWait = 3 * time.Second

	// the host: answers each request as release_channels does
	answer := func(status string, files map[string][]byte) (stop func()) {
		done, exited := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(exited)
			for {
				select {
				case <-done:
					return
				case <-time.After(20 * time.Millisecond):
				}
				if _, err := os.Stat(req); err != nil {
					continue
				}
				_ = os.Remove(req)
				for n, b := range files {
					_ = os.WriteFile(filepath.Join(dir, n), b, 0o644)
				}
				_ = os.WriteFile(filepath.Join(dir, "status"), []byte(status+"\n"), 0o644)
			}
		}()
		// stop waits until the answering goroutine has ended: a round already past its select
		// could otherwise write a status after the test's next step (#201)
		return func() { close(done); <-exited }
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ch := []byte("1.0.0-beta.4\n")
	stop := answer("ok", map[string][]byte{"beta": ch, "beta.sig": ed25519.Sign(priv, ch)})
	if st := c.Check(context.Background()); st.Error != "" || st.Latest != "1.0.0-beta.4" || !st.Available || st.Stable != StableNone {
		t.Fatalf("via the host: %+v", st)
	}
	stop()
	// the host wrote the stable channel too (#195): it is published
	sc := []byte("1.0.0\n")
	stop = answer("ok", map[string][]byte{"stable": sc, "stable.sig": ed25519.Sign(priv, sc)})
	if st := c.Check(context.Background()); st.Error != "" || st.Stable != StablePublished {
		t.Fatalf("via the host, stable: %+v", st)
	}
	stop()
	_ = os.Remove(filepath.Join(dir, "stable"))
	_ = os.Remove(filepath.Join(dir, "stable.sig"))
	// a changed channel file is refused, as from a download
	stop = answer("ok", map[string][]byte{"beta": []byte("9.9.9\n")})
	if st := c.Check(context.Background()); !strings.Contains(st.Error, "not signed") {
		t.Fatalf("changed channel: %+v", st)
	}
	stop()
	// the host could not read it: its reason
	stop = answer("error GitHub refused the release token", nil)
	if st := c.Check(context.Background()); !strings.Contains(st.Error, "GitHub refused the release token") {
		t.Fatalf("host error: %+v", st)
	}
	stop()
	// no answer: an error after the wait, not an old answer
	c.hostWait = 500 * time.Millisecond
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "status"), old, old)
	_ = os.WriteFile(filepath.Join(dir, "status"), []byte("ok\n"), 0o644)
	_ = os.Chtimes(filepath.Join(dir, "status"), old, old)
	if st := c.Check(context.Background()); !strings.Contains(st.Error, "did not read the release channel in time") {
		t.Fatalf("no answer: %+v", st)
	}
	// a check cut short by its caller (#195): StableState cannot tell, and the
	// page's status keeps no "context deadline exceeded"
	c.hostWait = 10 * time.Second
	if c.CheckTimeout() < c.hostWait {
		t.Fatalf("CheckTimeout %v does not cover the host's wait", c.CheckTimeout())
	}
	before := c.Status()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	s, err := c.StableState(ctx)
	cancel()
	if s != "" || !errors.Is(err, ErrStableUnknown) {
		t.Fatalf("StableState cut short: %q %v", s, err)
	}
	if after := c.Status(); after.Error != before.Error || strings.Contains(after.Error, "context") || after.CheckedAt != before.CheckedAt {
		t.Fatalf("a check cut short was recorded: %+v (before %+v)", after, before)
	}
	// without the token the host removes its directory: the panel reads the channel itself again
	_ = os.RemoveAll(dir)
	if c.viaHost() {
		t.Fatal("via the host without its directory")
	}
}

// TestStableAndDev (#195): every check notes whether the stable channel is
// published (the panel offers it only then); the dev channel is read like the
// others, and a channel that is not published says so.
func TestStableAndDev(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	keyFile := filepath.Join(t.TempDir(), "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
	files := map[string][]byte{"beta": []byte("2.0.0-beta.1\n"), "dev": []byte("2.0.1-dev.3\n")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for ch, body := range files {
			switch r.URL.Path {
			case ChannelPath(ch):
				_, _ = w.Write(body)
				return
			case ChannelPath(ch) + ".sig":
				_, _ = w.Write(ed25519.Sign(priv, body))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ch := "beta"
	c := New(srv.URL, func() string { return ch }, keyFile, "2.0.0-beta.1")
	if s := c.Status().Stable; s != "" {
		t.Fatalf("stable known before a check: %q", s)
	}
	if st := c.Check(context.Background()); st.Error != "" || st.Stable != StableNone || st.Available {
		t.Fatalf("beta, no stable channel: %+v", st)
	}
	ch = "stable"
	if st := c.Check(context.Background()); st.Stable != StableNone || !strings.Contains(st.Error, "the release channel stable is not published") {
		t.Fatalf("stable not published: %+v", st)
	}
	ch = "dev"
	if st := c.Check(context.Background()); st.Error != "" || st.Latest != "2.0.1-dev.3" || !st.Available || st.Stable != StableNone {
		t.Fatalf("dev: %+v", st)
	}
	// stable is published: known with the next check, whatever the channel
	files["stable"] = []byte("2.0.0\n")
	if st := c.Check(context.Background()); st.Stable != StablePublished || st.Channel != "dev" {
		t.Fatalf("stable published: %+v", st)
	}
	// a stable channel file signed with another key does not count
	ch = "beta"
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case ChannelPath("beta"):
			_, _ = w.Write(files["beta"])
		case ChannelPath("beta") + ".sig":
			_, _ = w.Write(ed25519.Sign(priv, files["beta"]))
		case ChannelPath("stable"):
			_, _ = w.Write(files["stable"])
		case ChannelPath("stable") + ".sig":
			_, _ = w.Write(ed25519.Sign(ed25519.NewKeyFromSeed(make([]byte, 32)), files["stable"]))
		default:
			http.NotFound(w, r)
		}
	}))
	defer bad.Close()
	c2 := New(bad.URL, func() string { return ch }, keyFile, "2.0.0-beta.1")
	if st := c2.Check(context.Background()); st.Error != "" || st.Stable != "" {
		t.Fatalf("a stable channel with a bad signature: %+v", st)
	}
	// StableState reads the channels when no check told yet
	c3 := New(srv.URL, func() string { return "beta" }, keyFile, "2.0.0-beta.1")
	if s, err := c3.StableState(context.Background()); s != StablePublished || err != nil {
		t.Fatalf("StableState: %q %v", s, err)
	}
	// an update server that fails: not "no stable", but cannot tell
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", 502) }))
	defer down.Close()
	c4 := New(down.URL, func() string { return "beta" }, keyFile, "2.0.0-beta.1")
	if s, err := c4.StableState(context.Background()); s != "" || !errors.Is(err, ErrStableUnknown) {
		t.Fatalf("StableState, server down: %q %v", s, err)
	}
	if !ValidChannel("dev") || !ValidChannel("stable") || ValidChannel("nightly") || ValidChannel("") {
		t.Fatal("ValidChannel")
	}
}
