package hqlink

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// storeHQ answers the store's routes like the vendor app's modules.go and
// leaves the rest (link, report, entitlement) to fakeHQ.
type storeHQ struct {
	*fakeHQ
	mu       sync.Mutex
	paths    []string
	catalog  string // the catalogue's body; "%PANEL%" becomes the panel's ID
	panelID  string
	down     bool
	unlinked bool
	refuse   string        // a code the trial and the move answer with (409)
	gate     chan struct{} // set: the catalogue waits for it (closed by the test)
	inside   chan struct{} // set: told when the catalogue request arrived
}

func (f *storeHQ) handler(t *testing.T) http.Handler {
	link := f.fakeHQ.handler(t)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/panel/v1/catalogue") && !strings.HasPrefix(r.URL.Path, "/api/panel/v1/modules/") && !strings.HasPrefix(r.URL.Path, "/api/panel/v1/module-subscriptions/") {
			link.ServeHTTP(w, r)
			return
		}
		f.mu.Lock()
		gate, inside := f.gate, f.inside
		f.mu.Unlock()
		if gate != nil && r.URL.Path == "/api/panel/v1/catalogue" {
			inside <- struct{}{}
			<-gate
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		switch {
		case f.down:
			w.WriteHeader(http.StatusBadGateway)
			return
		case f.unlinked || r.Header.Get("Authorization") != "Bearer ipl_secret_token_value":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unlinked","message":"x"}}`))
			return
		case r.URL.Path == "/api/panel/v1/catalogue":
			_, _ = w.Write([]byte(strings.ReplaceAll(f.catalog, "%PANEL%", f.panelID)))
		case f.refuse != "":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"` + f.refuse + `","message":"x"}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"subscription_id":5}`))
		}
	})
}

func (f *storeHQ) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

// catalogueBody: EPG with a trial, a module with a price term the panel does not know,
// a subscription on this panel, one on no panel and one on another panel, and a store
// address off IPTV OS.
const catalogueBody = `{"modules":[
 {"id":3,"kind":"module","module_key":"epg","texts":{"en":{"name":"IPTV OS EPG","tagline":"Guide data","features":["Signed address"]},"de":{"name":"IPTV OS EPG"},"fr":{"name":""}},
  "prices":{"1":500,"12":5000},"currency":"EUR","trial_days":14,"trial_open":true,"module_quota":{},"requests":7,"supply_url":"x"},
 {"id":4,"kind":"module","module_key":"apps","texts":{"en":{"name":"Apps 5"}},"prices":{"1":1900,"3":5000},"currency":"EUR","trial_days":0,"trial_open":true,"module_quota":{"apps":5}},
 {"id":0,"module_key":"broken"}],
 "subscriptions":[
 {"id":10,"service_id":3,"name":"IPTV OS EPG","module":"epg","quota":{},"panel_id":"%PANEL%","state":"active","paid_until":"2027-01-14T00:00:00Z","trial":false,"auto_renew":true,"open_order":false},
 {"id":11,"service_id":4,"name":"Apps 5","module":"apps","quota":{"apps":5},"panel_id":null,"state":"active","paid_until":"2027-02-01T00:00:00Z","trial":false},
 {"id":12,"service_id":4,"name":"Apps 5","module":"apps","panel_id":"ffffffffffffffffffffffffffffffff","state":"active"}],
 "store_url":"https://evil.example/marketplace"}`

func linkedStore(t *testing.T) (*Service, *storeHQ, *httptest.Server) {
	t.Helper()
	f := &storeHQ{fakeHQ: &fakeHQ{approve: 1}, catalog: catalogueBody}
	hq := httptest.NewServer(f.handler(t))
	t.Cleanup(hq.Close)
	f.fakeHQ.origin = hq.URL
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", s.Linked)
	f.mu.Lock()
	f.panelID = s.Status().PanelID
	f.mu.Unlock()
	return s, f, hq
}

// TestStoreUnlinkedSendsNothing (K-03, K-117): a panel that is not linked asks
// IPTV OS nothing for its store, not even after the owner tried.
func TestStoreUnlinkedSendsNothing(t *testing.T) {
	f := &storeHQ{fakeHQ: &fakeHQ{}, catalog: catalogueBody}
	hq := httptest.NewServer(f.handler(t))
	defer hq.Close()
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	ctx := context.Background()
	if _, err := s.Catalogue(ctx); !errors.Is(err, ErrNotLinked) {
		t.Errorf("catalogue: %v", err)
	}
	if err := s.StartTrial(ctx, 3); !errors.Is(err, ErrNotLinked) {
		t.Errorf("trial: %v", err)
	}
	if err := s.MoveHere(ctx, 11); !errors.Is(err, ErrNotLinked) {
		t.Errorf("move: %v", err)
	}
	if s.LastCatalogue() != nil {
		t.Error("a catalogue without a link")
	}
	if got := append(f.requests(), f.fakeHQ.requests()...); len(got) != 0 {
		t.Errorf("an unlinked panel sent %v", got)
	}
}

func TestStoreSuspendedSubscription(t *testing.T) {
	s, f, _ := linkedStore(t)
	f.catalog = strings.Replace(catalogueBody, `"state":"active"`, `"state":"suspended"`, 1)
	c, err := s.Catalogue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	x := c.Subscriptions[0]
	if !x.Here || x.Module != "epg" || x.ServiceID != 3 || x.ID != 10 || x.Trial || x.State != "suspended" {
		t.Fatalf("paused subscription lost in catalogue: %+v", x)
	}
}

func TestStoreCatalogue(t *testing.T) {
	s, f, hq := linkedStore(t)
	ctx := context.Background()
	c, err := s.Catalogue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Modules) != 2 || c.Modules[0].Key != "epg" || c.Modules[1].Key != "apps" {
		t.Fatalf("modules: %+v", c.Modules)
	}
	epg, apps := c.Modules[0], c.Modules[1]
	if epg.Prices["1"] != 500 || epg.Prices["12"] != 5000 || epg.Currency != "EUR" || !epg.TrialOpen || epg.TrialDays != 14 {
		t.Errorf("epg: %+v", epg)
	}
	if _, ok := epg.Texts["fr"]; ok || epg.Texts["en"].Features[0] != "Signed address" || epg.Texts["de"].Name != "IPTV OS EPG" {
		t.Errorf("texts as given, empty ones dropped: %+v", epg.Texts)
	}
	if _, ok := apps.Prices["3"]; ok || apps.Prices["1"] != 1900 || apps.TrialOpen || apps.Quota["apps"] != 5 {
		t.Errorf("apps: a term the panel does not know is dropped, no trial without trial days: %+v", apps)
	}
	if len(c.Subscriptions) != 2 || !c.Subscriptions[0].Here || c.Subscriptions[1].Here || c.Subscriptions[0].PaidUntil == nil {
		t.Errorf("subscriptions: this panel's and the one on no panel only: %+v", c.Subscriptions)
	}
	if c.StoreURL != hq.URL+"/marketplace" {
		t.Errorf("store address off IPTV OS kept: %s", c.StoreURL)
	}
	if s.LastCatalogue() != c {
		t.Error("the last catalogue is kept")
	}
	// IPTV OS down: unreachable, the last catalogue stays
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if _, err := s.Catalogue(ctx); !errors.Is(err, ErrUnreachable) {
		t.Errorf("down: %v", err)
	}
	if s.LastCatalogue() != c || !s.Linked() {
		t.Error("down: the link and the last catalogue stay")
	}
	// unlinked on the site: the panel forgets the link and the catalogue
	f.mu.Lock()
	f.down, f.unlinked = false, true
	f.mu.Unlock()
	if _, err := s.Catalogue(ctx); !errors.Is(err, ErrNotLinked) {
		t.Errorf("revoked: %v", err)
	}
	if s.Linked() || s.LastCatalogue() != nil || s.Status().LastError != "unlinked_remote" {
		t.Errorf("revoked: the link is forgotten: %+v", s.Status())
	}
	n := len(f.requests())
	_, _ = s.Catalogue(ctx)
	if len(f.requests()) != n {
		t.Error("asked again after the link was revoked")
	}
}

func TestStoreTrialAndMove(t *testing.T) {
	s, f, _ := linkedStore(t)
	ctx := context.Background()
	if err := s.StartTrial(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveHere(ctx, 11); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.requests(), ",")
	if got != "POST /api/panel/v1/modules/3/trial,POST /api/panel/v1/module-subscriptions/11/move" {
		t.Errorf("requests: %s", got)
	}
	f.mu.Lock()
	f.refuse = "trial_used"
	f.mu.Unlock()
	var se *StoreError
	if err := s.StartTrial(ctx, 3); !errors.As(err, &se) || se.Code != "trial_used" || se.Status != http.StatusConflict {
		t.Errorf("refused: %v", err)
	}
	if err := s.MoveHere(ctx, 0); !errors.As(err, &se) || se.Code != "not_found" {
		t.Errorf("no id: %v", err)
	}
	if len(f.requests()) != 3 {
		t.Error("a request for no id")
	}
}

// TestStoreCatalogueAfterUnlink: an answer that arrives after the owner
// unlinked is not kept (a relinked panel never shows the old account's store).
func TestStoreCatalogueAfterUnlink(t *testing.T) {
	s, f, _ := linkedStore(t)
	f.mu.Lock()
	f.gate, f.inside = make(chan struct{}), make(chan struct{}, 1)
	gate := f.gate
	f.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := s.Catalogue(context.Background()); done <- err }()
	<-f.inside
	if err := s.Unlink(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatalf("the answer itself: %v", err)
	}
	if s.LastCatalogue() != nil {
		t.Error("kept a catalogue fetched before the unlink")
	}
	s.mu.Lock()
	kept := s.lastCat
	s.mu.Unlock()
	if kept != nil {
		t.Error("stored a catalogue of the old link")
	}
}

// Exercise the private beta store without any network listener.
type marketplaceTransport struct{ http.Handler }

func (h marketplaceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result(), nil
}

func TestMarketplacePreview(t *testing.T) {
	const origin = "https://hq.example.test"
	f := &storeHQ{fakeHQ: &fakeHQ{origin: origin, approve: 1}, catalog: `{"modules":[],"subscriptions":[],"store_url":"https://hq.example.test/marketplace"}`}
	s := New(origin, false, t.TempDir(), newBox(t), "2.0.0-beta.6", usage)
	s.http.Transport = marketplaceTransport{f.handler(t)}
	ctx := context.Background()
	pending, err := s.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pending.VerificationURI != origin+"/marketplace/link" || pending.VerificationURIComplete != pending.VerificationURI+"?code="+pending.UserCode {
		t.Fatal("wrong device link")
	}
	waitFor(t, "the link", s.Linked)
	for _, store := range []string{origin + "/marketplace", "https://other.example.test/marketplace"} {
		f.mu.Lock()
		f.catalog = `{"modules":[],"subscriptions":[],"store_url":"` + store + `"}`
		f.mu.Unlock()
		c, err := s.Catalogue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if c.StoreURL != origin+"/marketplace" || len(c.Modules)+len(c.Subscriptions) != 0 {
			t.Fatal("expected a local preview with no offers")
		}
	}
	if err := s.Unlink(ctx); err != nil {
		t.Fatal(err)
	}
}
