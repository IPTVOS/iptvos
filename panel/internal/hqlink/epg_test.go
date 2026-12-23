package hqlink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// epgHQ: the fake HQ of hqlink_test.go plus IPTV OS EPG's address
// (vendor/epglink.go): answer is what POST /api/panel/v1/epg/source returns.
type epgHQ struct {
	*fakeHQ
	mu     sync.Mutex
	asked  int
	status int
	body   string
}

func (e *epgHQ) handler(t *testing.T) http.Handler {
	base := e.fakeHQ.handler(t)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/panel/v1/epg/source" {
			base.ServeHTTP(w, r)
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		e.asked++
		if r.Header.Get("Authorization") != "Bearer ipl_secret_token_value" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"code":"unlinked"}}`))
			return
		}
		w.WriteHeader(e.status)
		_, _ = w.Write([]byte(e.body))
	})
}

func (e *epgHQ) answer(status int, body string) {
	e.mu.Lock()
	e.status, e.body = status, body
	e.mu.Unlock()
}

func (e *epgHQ) count() int { e.mu.Lock(); defer e.mu.Unlock(); return e.asked }

// TestEPGSource (K-229 WP5): the panel asks IPTV OS for EPG's address only
// while its document lists the module; IPTV OS's refusals come through as
// ErrNoEPG and ErrEPGOff, a revoked link unlinks the panel, and an address
// that is not https (on an https HQ) or carries credentials is not used.
func TestEPGSource(t *testing.T) {
	e := &epgHQ{fakeHQ: &fakeHQ{approve: 1}, status: 200}
	hq := httptest.NewServer(e.handler(t))
	t.Cleanup(hq.Close)
	e.origin = hq.URL
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	clk := &testClock{t: time.Now().UTC().Truncate(time.Second)}
	s.now = clk.now
	if err := s.SetEntitlementKey(base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.EPGSource(ctx); !errors.Is(err, ErrNoEPG) {
		t.Fatalf("unlinked, no document: %v", err)
	}
	if _, err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", s.Linked)
	modules := []EntitledModule{{Key: "apps", Until: clk.now().Add(30 * day), Sub: 1}}
	e.fakeHQ.mu.Lock()
	e.entDoc = func() string { return signDoc(key, docFor(s, hq.URL, clk.now(), modules...)) }
	e.fakeHQ.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	// linked, a document without EPG: nothing is asked
	if _, err := s.EPGSource(ctx); !errors.Is(err, ErrNoEPG) || e.count() != 0 {
		t.Fatalf("no EPG in the document: %v, %d asks", err, e.count())
	}
	// the trial: asked with the link's token
	modules = append(modules, EntitledModule{Key: ModuleEPG, Until: clk.now().Add(14 * day), Trial: true, Sub: 2})
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	e.answer(200, `{"base":"https://epg.example.com/p/l-abc","exp":1900000000,"sig":"`+strings.Repeat("a", 64)+`","expires_at":"2030-03-17T17:46:40Z","until":"2030-03-17T17:46:40Z","trial":true}`)
	a, err := s.EPGSource(ctx)
	if err != nil || a.Base != "https://epg.example.com/p/l-abc" || !a.Trial || a.Exp != 1900000000 || e.count() != 1 {
		t.Fatalf("trial: %+v %v", a, err)
	}
	// IPTV OS says no (moved to another panel), or has no EPG set up
	e.answer(403, `{"error":{"code":"epg_not_entitled"}}`)
	if _, err := s.EPGSource(ctx); !errors.Is(err, ErrNoEPG) {
		t.Fatalf("refused: %v", err)
	}
	e.answer(503, `{"error":{"code":"epg_off"}}`)
	if _, err := s.EPGSource(ctx); !errors.Is(err, ErrEPGOff) {
		t.Fatalf("off: %v", err)
	}
	// addresses the panel does not use: credentials, a query, another scheme; http on this (http) HQ is a development HQ's
	for _, base := range []string{"https://u:p@epg.example.com/p/x", "https://epg.example.com/p/x?a=1", "ftp://epg.example.com/p/x", "", "https://"} {
		e.answer(200, `{"base":"`+base+`","exp":1,"sig":"s"}`)
		if _, err := s.EPGSource(ctx); err == nil {
			t.Errorf("base %q used", base)
		}
	}
	e.answer(200, `{"base":"https://epg.example.com/p/x","exp":1,"sig":""}`)
	if _, err := s.EPGSource(ctx); err == nil {
		t.Error("an address without a signature used")
	}
	// the module ends (the document's module runs out): nothing is asked any more
	n := e.count()
	clk.set(clk.now().Add(15 * day))
	if _, err := s.EPGSource(ctx); !errors.Is(err, ErrNoEPG) || e.count() != n {
		t.Fatalf("after the end: %v, %d asks", err, e.count()-n)
	}
	// unlinked on the site: 401 forgets the link
	clk.set(time.Now().UTC().Truncate(time.Second))
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	e.fakeHQ.mu.Lock()
	e.revoked = true
	e.fakeHQ.mu.Unlock()
	s.mu.Lock()
	s.link.Token = s.box.Seal("ipl_other") // the site no longer knows the token
	s.mu.Unlock()
	if _, err := s.EPGSource(ctx); !errors.Is(err, ErrNotLinked) || s.Linked() {
		t.Fatalf("revoked: %v, linked %v", err, s.Linked())
	}
}

// An https HQ never accepts a plain http address for the guide files.
func TestEPGBaseOverTLS(t *testing.T) {
	s := &Service{hq: DefaultHQ}
	if s.goodEPGBase("http://epg.iptv-os.com/p/x") || !s.goodEPGBase("https://epg.iptv-os.com/p/l-abc") {
		t.Fatal("https HQ: http accepted or https refused")
	}
	d := &Service{hq: "http://hq.localhost:8191"}
	if !d.goodEPGBase("http://host.docker.internal:8197/p/l-abc") {
		t.Fatal("a development HQ's http address refused")
	}
}
