package uplink

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMovedSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	otherPub, otherPriv, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	m := SignMoved(priv, 4, "https://203.0.113.9:8444", now)
	if u, err := VerifyMoved(pub, 4, &m, now); err != nil || u != "https://203.0.113.9:8444" {
		t.Fatalf("good message: %q %v", u, err)
	}
	cases := map[string]func() (ed25519.PublicKey, uint32, MainMoved, time.Time){
		"another key": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) { return otherPub, 4, m, now },
		"forged by another key": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			return pub, 4, SignMoved(otherPriv, 4, "https://198.51.100.1:8444", now), now
		},
		"another server": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) { return pub, 5, m, now },
		"changed address": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			c := m
			c.URL = "https://198.51.100.1:8444"
			return pub, 4, c, now
		},
		"longer life": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			c := m
			c.Expires += 3600
			return pub, 4, c, now
		},
		"expired": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			return pub, 4, m, now.Add(MovedTTL + time.Minute)
		},
		"Main's clock 11 minutes ahead": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			return pub, 4, SignMoved(priv, 4, "https://203.0.113.9:8444", now.Add(11*time.Minute)), now
		},
		"loopback": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			return pub, 4, SignMoved(priv, 4, "https://127.0.0.1:8444", now), now
		},
		"not https": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			return pub, 4, SignMoved(priv, 4, "http://203.0.113.9:8444", now), now
		},
		"a path": func() (ed25519.PublicKey, uint32, MainMoved, time.Time) {
			return pub, 4, SignMoved(priv, 4, "https://203.0.113.9:8444/x", now), now
		},
	}
	for name, f := range cases {
		k, lb, msg, at := f()
		if _, err := VerifyMoved(k, lb, &msg, at); !errors.Is(err, ErrMovedRefused) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	if _, err := VerifyMoved(pub, 4, nil, now); err == nil {
		t.Error("no message accepted")
	}
	// Main's clock a few minutes ahead (MovedSkew): taken
	ahead := SignMoved(priv, 4, "https://203.0.113.9:8444", now.Add(9*time.Minute))
	if u, err := VerifyMoved(pub, 4, &ahead, now); err != nil || u != "https://203.0.113.9:8444" {
		t.Errorf("Main's clock 9 minutes ahead: %q %v", u, err)
	}
}

func TestNormalizeMainURL(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.9":                   "https://203.0.113.9:8444",
		"Panel.Example.com:9444":        "https://panel.example.com:9444",
		"https://panel.example.com/":    "https://panel.example.com:8444",
		"2001:db8::1":                   "",
		"[2001:db8::1]":                 "https://[2001:db8::1]:8444",
		"http://panel.example.com":      "",
		"https://u@panel.example.com":   "",
		"https://panel.example.com?x=1": "",
		"":                              "",
		"127.0.0.1":                     "",
		"https://127.0.0.2:8444":        "",
		"[::1]":                         "",
		"0.0.0.0":                       "",
		"[::ffff:127.0.0.1]":            "",
		"localhost":                     "",
		"https://LOCALHOST.:8444":       "",
		"a.localhost":                   "",
	} {
		got, err := NormalizeMainURL(in)
		if want == "" {
			if err == nil {
				t.Errorf("%q: accepted as %q", in, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
}

// TestRepoint: an enrolled LB takes a new Main address only where a
// server answers with its own link CA; a Main of another CA is refused and
// the identity stays as it was.
func TestRepoint(t *testing.T) {
	// every Main of this test listens on 127.0.0.1
	was := AllowLoopbackMain(true)
	t.Cleanup(func() { AllowLoopbackMain(was) })
	r := newRig(t)
	dir := t.TempDir()
	if _, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(3), dir); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "bundle.json"))

	// another panel: its own CA
	other := newRig(t)
	if _, err := Repoint(context.Background(), dir, other.linkS.URL); err == nil || !strings.Contains(err.Error(), "link CA") {
		t.Fatalf("a Main of another CA was taken: %v", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "bundle.json")); string(after) != string(before) {
		t.Fatal("the identity changed after a refused address")
	}
	// nothing listening
	dead := httptest.NewServer(nil)
	addr := dead.Listener.Addr().String()
	dead.Close()
	if _, err := Repoint(context.Background(), dir, "https://"+addr); err == nil {
		t.Fatal("an address where nothing answers was taken")
	}

	// the same CA at another address (a restored Main): taken
	srvCert, _ := r.ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	moved := httptest.NewUnstartedServer(r.hub.Handler())
	moved.TLS = r.hub.TLSConfig(srvCert)
	moved.StartTLS()
	t.Cleanup(moved.Close)
	got, err := Repoint(context.Background(), dir, moved.URL)
	if err != nil || got != moved.URL {
		t.Fatalf("repoint: %q %v", got, err)
	}
	id, err := LoadIdentity(dir)
	if err != nil || id.MainURL != moved.URL || id.LB != 3 {
		t.Fatalf("identity after: %+v %v", id, err)
	}
	var b map[string]any
	raw, _ := os.ReadFile(filepath.Join(dir, "bundle.json"))
	if json.Unmarshal(raw, &b) != nil || b["hmac_key"] == nil || b["token_key"] == nil {
		t.Fatalf("bundle lost its keys: %s", raw)
	}
	if st, _ := os.Stat(filepath.Join(dir, "bundle.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("bundle mode %v", st.Mode())
	}
}

// TestClientMovesWithMain: SetMainURL ends the control stream and the next
// one goes to the new address; a main_moved message is no contact.
func TestClientMovesWithMain(t *testing.T) {
	r := newRig(t)
	dir := t.TempDir()
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(9), dir)
	if err != nil {
		t.Fatal(err)
	}
	srvCert, _ := r.ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	hubB := &Hub{CA: r.ca, Registry: r.reg, Ping: 100 * time.Millisecond}
	b := httptest.NewUnstartedServer(hubB.Handler())
	b.TLS = hubB.TLSConfig(srvCert)
	b.StartTLS()
	t.Cleanup(b.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &Client{ID: id, ReportEvery: 100 * time.Millisecond}
	go c.Run(ctx)
	waitFor(t, "connected to A", func() bool { return len(r.hub.Connected()) == 1 })
	c.SetMainURL(b.URL)
	waitFor(t, "connected to B", func() bool { return len(hubB.Connected()) == 1 })
	if c.MainURL() != b.URL {
		t.Fatalf("MainURL %q", c.MainURL())
	}
}
