package hqlink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// signDoc makes a document as IPTV OS does (PASETO v4.public, vendor/modules.go).
func signDoc(key ed25519.PrivateKey, e Entitlement) string {
	msg, _ := json.Marshal(e)
	pae := func(pieces ...[]byte) []byte {
		out := binary.LittleEndian.AppendUint64(nil, uint64(len(pieces)))
		for _, p := range pieces {
			out = binary.LittleEndian.AppendUint64(out, uint64(len(p)))
			out = append(out, p...)
		}
		return out
	}
	sig := ed25519.Sign(key, pae([]byte("v4.public."), msg, nil, nil))
	return "v4.public." + base64.RawURLEncoding.EncodeToString(append(msg, sig...))
}

// testClock: a clock the test moves.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

// linked: a panel linked to a fake HQ with a key and a clock.
func linked(t *testing.T, f *fakeHQ, dir string) (*Service, *httptest.Server, ed25519.PrivateKey, *testClock) {
	t.Helper()
	hq := httptest.NewServer(f.handler(t))
	t.Cleanup(hq.Close)
	f.origin = hq.URL
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	s := New(hq.URL, true, dir, newBox(t), "2.0.0", usage)
	clk := &testClock{t: time.Now().UTC().Truncate(time.Second)}
	s.now = clk.now
	if err := s.SetEntitlementKey(base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", s.Linked)
	return s, hq, key, clk
}

func docFor(s *Service, hq string, iat time.Time, mods ...EntitledModule) Entitlement {
	return Entitlement{Type: EntitlementType, Issuer: hq, PanelID: s.Status().PanelID, Account: 1, Link: 7, IssuedAt: iat,
		WarnAt: iat.Add(7 * 24 * time.Hour), ExpiresAt: iat.Add(14 * 24 * time.Hour), ID: "j", Modules: mods}
}

const day = 24 * time.Hour

// TestEntitlementOfflineGrace (K-112): the document runs a module until the
// earlier of its end and the document's; from day 7 without a new one the
// panel warns, on day 14 every module stops; a new document brings them back.
// The report names the modules running.
func TestEntitlementOfflineGrace(t *testing.T) {
	f := &fakeHQ{approve: 1}
	s, hq, key, clk := linked(t, f, t.TempDir())
	ctx := context.Background()
	t0 := clk.now()
	f.mu.Lock()
	f.entDoc = func() string {
		return signDoc(key, docFor(s, hq.URL, clk.now(), EntitledModule{Key: "epg", Until: clk.now().Add(30 * day), Sub: 3},
			EntitledModule{Key: "apps", Until: clk.now().Add(2 * day), Quota: map[string]int{"apps": 5}, Sub: 4}))
	}
	f.mu.Unlock()
	if _, ok := s.Module("epg"); ok {
		t.Fatal("a module runs before any document")
	}
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	m, ok := s.Module("epg")
	if !ok || m.Sub != 3 || !m.Until.Equal(t0.Add(14*day)) || !m.Ends.Equal(t0.Add(30*day)) {
		t.Fatalf("epg: %v %+v (it runs as long as the document, and says its own end)", ok, m)
	}
	if a, ok := s.Module("apps"); !ok || a.Quota["apps"] != 5 || !a.Until.Equal(t0.Add(2*day)) {
		t.Fatalf("apps: %v %+v", ok, a)
	}
	if err := s.ReportNow(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	mods := f.reports[len(f.reports)-1]["modules"]
	f.mu.Unlock()
	if b, _ := json.Marshal(mods); string(b) != `["epg","apps"]` && string(b) != `["apps","epg"]` {
		t.Errorf("the report's modules: %s", b)
	}
	// HQ cannot be reached from here on
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	clk.set(t0.Add(3 * day))
	if err := s.RefreshEntitlement(ctx); err == nil {
		t.Fatal("a refresh with HQ down passed")
	}
	if _, ok := s.Module("apps"); ok {
		t.Error("apps after its own end")
	}
	if st := s.Entitlements(); st.Warning || len(st.Modules) != 1 || st.LastError == "" {
		t.Errorf("day 3: %+v", st)
	}
	clk.set(t0.Add(7 * day))
	if st := s.Entitlements(); !st.Warning || st.Expired || len(st.Modules) != 1 {
		t.Errorf("day 7: the warning, the module still on: %+v", st)
	}
	clk.set(t0.Add(14*day - time.Second))
	if _, ok := s.Module("epg"); !ok {
		t.Error("epg off before day 14")
	}
	clk.set(t0.Add(14 * day))
	if st := s.Entitlements(); !st.Expired || len(st.Modules) != 0 {
		t.Errorf("day 14: every module off: %+v", st)
	}
	// turning the clock back does not bring them back
	clk.set(t0.Add(1 * day))
	if _, ok := s.Module("epg"); ok {
		t.Error("the clock turned back revived the module")
	}
	// HQ back: a new document, the module on again
	f.mu.Lock()
	f.down = false
	f.mu.Unlock()
	clk.set(t0.Add(15 * day))
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Module("epg"); !ok {
		t.Error("epg after HQ came back")
	}
	// a restart keeps the document
	again := New(hq.URL, true, s.dir[:len(s.dir)-len("/"+Dir)], s.box, "2.0.0", usage)
	again.now = clk.now
	_ = again.SetEntitlementKey(base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	if _, ok := again.Module("epg"); !ok {
		t.Error("the document did not survive a restart")
	}
}

// TestEntitlementForgery: a document of another key, for another panel, of
// another HQ, too long, malformed, or older than the one kept is refused; the
// kept one stays in force.
func TestEntitlementForgery(t *testing.T) {
	f := &fakeHQ{approve: 1}
	s, hq, key, clk := linked(t, f, t.TempDir())
	ctx := context.Background()
	t0 := clk.now()
	good := docFor(s, hq.URL, t0, EntitledModule{Key: "epg", Until: t0.Add(30 * day)})
	serve := func(doc string) error {
		f.mu.Lock()
		f.entDoc = func() string { return doc }
		f.mu.Unlock()
		return s.RefreshEntitlement(ctx)
	}
	if err := serve(signDoc(key, good)); err != nil {
		t.Fatal(err)
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherPanel, otherHQ, long, wrongType := good, good, good, good
	otherPanel.PanelID = strings.Repeat("0", 32)
	otherHQ.Issuer = "https://iptv-os.com"
	long.ExpiresAt = t0.Add(60 * day)
	wrongType.Type = "iptvos-licence"
	for name, doc := range map[string]string{
		"another key": signDoc(other, good), "another panel": signDoc(key, otherPanel), "another HQ": signDoc(key, otherHQ),
		"60 days": signDoc(key, long), "another type": signDoc(key, wrongType), "garbage": "v4.public.AAAA", "a footer": signDoc(key, good) + ".Zm9v",
	} {
		clk.set(t0.Add(time.Hour))
		if err := serve(doc); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if st := s.Entitlements(); st.LastError != "bad_document" || len(st.Modules) != 1 || !st.IssuedAt.Equal(t0) {
			t.Errorf("%s: the kept document changed: %+v", name, st)
		}
	}
	// a newer one replaces it; an older one (a replay) does not come back
	newer := docFor(s, hq.URL, t0.Add(2*time.Hour))
	if err := serve(signDoc(key, newer)); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Module("epg"); ok {
		t.Error("the newer document dropped epg (moved away), it still runs")
	}
	if err := serve(signDoc(key, good)); err == nil {
		t.Error("an older document was taken back")
	}
	if _, ok := s.Module("epg"); ok {
		t.Error("a replayed older document revived epg")
	}
}

// TestEntitlementAfterUnlink: unlinked (here, or on the site), the panel asks
// nothing more and keeps its last document until it runs out (K-112).
func TestEntitlementAfterUnlink(t *testing.T) {
	f := &fakeHQ{approve: 1}
	s, hq, key, clk := linked(t, f, t.TempDir())
	ctx := context.Background()
	t0 := clk.now()
	f.mu.Lock()
	f.entDoc = func() string {
		return signDoc(key, docFor(s, hq.URL, clk.now(), EntitledModule{Key: "epg", Until: clk.now().Add(90 * day)}))
	}
	f.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Unlink(ctx); err != nil {
		t.Fatal(err)
	}
	n := len(f.requests())
	if err := s.RefreshEntitlement(ctx); !errors.Is(err, ErrNotLinked) {
		t.Errorf("refresh after unlinking: %v", err)
	}
	if got := f.requests(); len(got) != n {
		t.Errorf("requests after unlinking: %v", got[n:])
	}
	clk.set(t0.Add(10 * day))
	if _, ok := s.Module("epg"); !ok {
		t.Error("epg stopped before its 14 days")
	}
	clk.set(t0.Add(14 * day))
	if _, ok := s.Module("epg"); ok {
		t.Error("epg after 14 days unlinked")
	}
}

// TestEntitlementRevokedOnSite: a 401 at the entitlement unlinks the panel and keeps the document.
func TestEntitlementRevokedOnSite(t *testing.T) {
	f := &fakeHQ{approve: 1}
	s, hq, key, clk := linked(t, f, t.TempDir())
	f.mu.Lock()
	f.entDoc = func() string {
		return signDoc(key, docFor(s, hq.URL, clk.now(), EntitledModule{Key: "epg", Until: clk.now().Add(90 * day)}))
	}
	f.mu.Unlock()
	if err := s.RefreshEntitlement(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
	if err := s.RefreshEntitlement(context.Background()); err == nil {
		t.Fatal("a revoked refresh passed")
	}
	if st := s.Status(); st.Linked || st.LastError != "unlinked_remote" || len(st.Entitlement.Modules) != 1 {
		t.Errorf("after the site unlinked: %+v", st)
	}
}

// TestEntitlementKey: without a key nothing is fetched; iptv-os.com takes only the built-in key.
func TestEntitlementKey(t *testing.T) {
	f := &fakeHQ{approve: 1}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", s.Linked)
	n := len(f.requests())
	if err := s.RefreshEntitlement(context.Background()); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
	if got := f.requests(); len(got) != n {
		t.Errorf("a request without a key: %v", got[n:])
	}
	if st := s.Entitlements(); !st.KeyMissing || st.LastError != "no_key" {
		t.Errorf("status without a key: %+v", st)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	live := New("", false, t.TempDir(), newBox(t), "2.0.0", usage)
	_ = live.SetEntitlementKey(base64.StdEncoding.EncodeToString(pub)) // ignored for iptv-os.com
	builtin, _ := ParseEntitlementKey(builtinEntitlementKey)
	if !live.entKey.Equal(builtin) && !(builtin == nil && live.entKey == nil) {
		t.Error("iptv-os.com took a key from the environment")
	}
	if _, err := ParseEntitlementKey("not a key"); err == nil {
		t.Error("a bad key parsed")
	}
	if k, err := ParseEntitlementKey("-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA+IeKGXhGwG6yYBZf4kBLrF10csqHoZ0iw4mc7n95O+Y=\n-----END PUBLIC KEY-----\n"); err != nil || len(k) != 32 {
		t.Errorf("a PEM key: %v", err)
	}
}

// TestEntitlementClockGlitch: a clock that once ran far ahead (and was seen)
// does not lock the modules out once it is right again and a new document comes.
func TestEntitlementClockGlitch(t *testing.T) {
	f := &fakeHQ{approve: 1}
	s, hq, key, clk := linked(t, f, t.TempDir())
	ctx := context.Background()
	t0 := clk.now()
	f.mu.Lock()
	f.entDoc = func() string {
		return signDoc(key, docFor(s, hq.URL, t0, EntitledModule{Key: "epg", Until: t0.Add(90 * day)}))
	}
	f.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	clk.set(t0.Add(365 * day)) // the glitch, seen by a status call
	if _, ok := s.Module("epg"); ok {
		t.Fatal("a year later the document still runs")
	}
	s.saveClock()
	clk.set(t0.Add(time.Minute)) // fixed; IPTV OS signs a new document now
	f.mu.Lock()
	f.entDoc = func() string {
		return signDoc(key, docFor(s, hq.URL, clk.now(), EntitledModule{Key: "epg", Until: t0.Add(90 * day)}))
	}
	f.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Module("epg"); !ok {
		t.Error("after the clock was fixed and a new document came, epg stays off")
	}
	// a document whose warning time lies outside its life is not ours
	bad := docFor(s, hq.URL, clk.now().Add(time.Minute))
	bad.WarnAt = bad.ExpiresAt.Add(time.Hour)
	f.mu.Lock()
	f.entDoc = func() string { return signDoc(key, bad) }
	f.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err == nil {
		t.Error("a warning time after the end was accepted")
	}
}

// TestDefaultHQVariants: iptv-os.com written with its port or in capitals is iptv-os.com.
func TestDefaultHQVariants(t *testing.T) {
	for _, hq := range []string{"https://IPTV-OS.com", "https://iptv-os.com:443"} {
		if s := New(hq, false, t.TempDir(), newBox(t), "2.0.0", nil); s.hq != DefaultHQ {
			t.Errorf("%s: %s", hq, s.hq)
		}
	}
}

// TestPanelIDOfKey: a panel's ID is its key's; an older random ID becomes the key's at the next start.
func TestPanelIDOfKey(t *testing.T) {
	f := &fakeHQ{}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	dir, box := t.TempDir(), newBox(t)
	seed := make([]byte, ed25519.SeedSize)
	_, _ = rand.Read(seed)
	if err := writeJSON(dir+"/"+Dir+"/identity.json", identity{PanelID: strings.Repeat("ab", 16), Key: box.Seal(base64.StdEncoding.EncodeToString(seed))}); err != nil {
		t.Fatal(err)
	}
	s := New(hq.URL, true, dir, box, "2.0.0", usage)
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatalf("start with an old random ID: %v", err)
	}
	want := PanelIDOf(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	if got := s.Status().PanelID; got != want {
		t.Errorf("panel ID %s, want the key's %s", got, want)
	}
	s.Cancel()
}
