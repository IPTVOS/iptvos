package epg

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// fakeIPTVOS: the panel's link as the epg package sees it – the module on or
// off (the entitlement document), and IPTV OS's answer, counted.
type fakeIPTVOS struct {
	active atomic.Bool
	asked  atomic.Int32
	answer func() (*Access, error)
}

func (f *fakeIPTVOS) conf() IPTVOS {
	return IPTVOS{
		Active:  f.active.Load,
		Resolve: func(context.Context) (*Access, error) { f.asked.Add(1); return f.answer() },
	}
}

func TestIPTVOSCountry(t *testing.T) {
	for u, want := range map[string]string{"iptvos-epg:de": "de", "iptvos-epg:uk": "uk", "iptvos-epg:DE": "", "iptvos-epg:../x": "", "iptvos-epg:all": "all", "iptvos-epg:alll": "", "iptvos-epg:europe": "europe", "iptvos-epg:north-america": "north-america", "iptvos-epg:Europe": "", "https://x/de.xml": ""} {
		got, ok := IPTVOSCountry(u)
		if got != want && ok || ok != (want != "") {
			t.Errorf("%s: %q %v", u, got, ok)
		}
	}
}

// The gate (K-232): without the module nothing is asked and nothing kept is
// used; with it the address is asked once and kept, IPTV OS's refusal is kept
// an hour, and an address that is not https is refused (http only for a
// development HQ).
func TestIPTVOSEntitlementGate(t *testing.T) {
	ctx := context.Background()
	s := &Service{}
	if _, err := s.iptvosAccess(ctx); !errors.Is(err, ErrIPTVOSOff) {
		t.Fatalf("no link: %v", err)
	}
	f := &fakeIPTVOS{answer: func() (*Access, error) {
		return &Access{Base: "https://epg.example.com/p/l-abc", Exp: 123, Sig: "abc", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}}
	s.SetIPTVOS(f.conf())
	// no module (no trial, nothing bought): ErrNotEntitled, IPTV OS never asked
	for range 3 {
		if _, err := s.iptvosURL(ctx, "de.xml.gz"); !errors.Is(err, ErrNotEntitled) {
			t.Fatalf("no module: %v", err)
		}
	}
	if f.asked.Load() != 0 {
		t.Fatalf("asked IPTV OS %d times without the module", f.asked.Load())
	}
	// the trial starts: the address, asked once for several files
	f.active.Store(true)
	u, err := s.iptvosURL(ctx, "de.xml.gz")
	if err != nil || u != "https://epg.example.com/p/l-abc/de.xml.gz?exp=123&sig=abc" {
		t.Fatalf("%q %v", u, err)
	}
	_, _ = s.iptvosURL(ctx, "uk.xml.gz")
	if f.asked.Load() != 1 {
		t.Fatalf("asked %d times", f.asked.Load())
	}
	// the trial ends: the kept address is dropped at once, nothing is asked
	f.active.Store(false)
	if _, err := s.iptvosURL(ctx, "de.xml.gz"); !errors.Is(err, ErrNotEntitled) {
		t.Fatalf("ended: %v", err)
	}
	if s.iptvos.access != nil || f.asked.Load() != 1 {
		t.Fatalf("an ended module kept its address (%d asks)", f.asked.Load())
	}
	// on again: asked again (the address was dropped)
	f.active.Store(true)
	if _, err := s.iptvosURL(ctx, "de.xml.gz"); err != nil || f.asked.Load() != 2 {
		t.Fatalf("on again: %v, %d asks", err, f.asked.Load())
	}
	// an address about to expire is asked for again
	s.iptvos.access.ExpiresAt = time.Now().Add(30 * time.Second)
	if _, err := s.iptvosURL(ctx, "de.xml.gz"); err != nil || f.asked.Load() != 3 {
		t.Fatalf("near its end: %v, %d asks", err, f.asked.Load())
	}
	// IPTV OS refuses (the module moved to another panel since the last document): kept an hour
	f.answer = func() (*Access, error) { return nil, ErrNotEntitled }
	s.forgetIPTVOSAccess()
	for range 3 {
		if _, err := s.iptvosURL(ctx, "de.xml.gz"); !errors.Is(err, ErrNotEntitled) {
			t.Fatalf("refused: %v", err)
		}
	}
	if f.asked.Load() != 4 {
		t.Fatalf("a refusal asked %d times", f.asked.Load()-3)
	}
	// an address over http, or none, is not used; a development HQ may give http
	for _, base := range []string{"http://epg.example.com/p/x", "ftp://epg.example.com/p/x", ""} {
		f.answer = func() (*Access, error) {
			return &Access{Base: base, Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(time.Hour)}, nil
		}
		s.SetIPTVOS(f.conf())
		if _, err := s.iptvosAccess(ctx); !errors.Is(err, ErrIPTVOSOff) {
			t.Errorf("base %q: %v", base, err)
		}
	}
	c := f.conf()
	c.AllowHTTP = true
	f.answer = func() (*Access, error) {
		return &Access{Base: "http://127.0.0.1:1/p/x", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}
	s.SetIPTVOS(c)
	if _, err := s.iptvosAccess(ctx); err != nil {
		t.Errorf("a development HQ's http address: %v", err)
	}
	for msg, key := range map[string]string{ErrNotEntitled.Error(): "error.epg_not_entitled", ErrNotLinked.Error(): "error.epg_not_linked", ErrIPTVOSOff.Error(): "error.epg_iptvos_off"} {
		if k, _ := Reason(msg); k != key {
			t.Errorf("reason of %q: %s", msg, k)
		}
	}
}

// A failure of IPTV OS (unreachable, its limit) is not asked again for
// failBackoff: reloading the EPG page cannot use up IPTV OS's limit.
func TestIPTVOSFailureBackoff(t *testing.T) {
	ctx := context.Background()
	f := &fakeIPTVOS{answer: func() (*Access, error) { return nil, errors.New("hq: 429 rate_limited") }}
	f.active.Store(true)
	s := &Service{}
	s.SetIPTVOS(f.conf())
	for range 5 {
		if _, err := s.iptvosAccess(ctx); err == nil {
			t.Fatal("a failure passed")
		}
	}
	if f.asked.Load() != 1 {
		t.Fatalf("asked %d times within the back-off", f.asked.Load())
	}
	s.iptvos.failedAt = time.Now().Add(-failBackoff - time.Second)
	f.answer = func() (*Access, error) {
		return &Access{Base: "https://epg.example.com/p/x", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}
	if _, err := s.iptvosAccess(ctx); err != nil || f.asked.Load() != 2 {
		t.Fatalf("after the back-off: %v, %d asks", err, f.asked.Load())
	}
}

// The signed address is never followed to another place: a redirect is not taken.
func TestIPTVOSNoRedirect(t *testing.T) {
	other := 0
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other++ }))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer srv.Close()
	f := &fakeIPTVOS{answer: func() (*Access, error) {
		return &Access{Base: srv.URL + "/p/x", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}}
	f.active.Store(true)
	s := &Service{client: srv.Client()}
	c := f.conf()
	c.AllowHTTP = true
	s.SetIPTVOS(c)
	if _, err := s.fetch(context.Background(), Scheme+"de", func([]store.EPGChannel, []store.EPGProgramme) error { return nil }); err == nil {
		t.Fatal("a redirected guide was taken")
	}
	if _, err := s.IPTVOSCountries(context.Background()); err == nil {
		t.Fatal("a redirected index was taken")
	}
	if other != 0 {
		t.Fatalf("the signed address went to another host %d times", other)
	}
}

// The index is read with the signed address; a 403 of the Worker drops the
// kept address; an error of the download never names the address.
func TestIPTVOSCountries(t *testing.T) {
	var gotQuery string
	forbid := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if forbid {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/p/l-abc/index.json" {
			http.NotFound(w, r)
			return
		}
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"countries":{"uk":{"channels":3,"programmes":9},"de":{"channels":2},"x1":{"channels":1}}}`))
	}))
	defer srv.Close()
	f := &fakeIPTVOS{answer: func() (*Access, error) {
		return &Access{Base: srv.URL + "/p/l-abc", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}}
	f.active.Store(true)
	s := &Service{client: srv.Client()}
	c := f.conf()
	c.AllowHTTP = true // the test server
	s.SetIPTVOS(c)
	got, err := s.IPTVOSCountries(context.Background())
	if err != nil || len(got) != 2 || got[0].Code != "de" || got[1].Code != "uk" || got[1].Channels != 3 || gotQuery != "exp=1&sig=s" {
		t.Fatalf("%+v %v %q", got, err, gotQuery)
	}
	f.active.Store(false)
	if _, err := s.IPTVOSCountries(context.Background()); !errors.Is(err, ErrNotEntitled) {
		t.Fatalf("the list after the module ended: %v", err)
	}
	f.active.Store(true)
	forbid = true
	s.iptvos.countries = nil
	if _, err := s.IPTVOSCountries(context.Background()); err == nil || s.iptvos.access != nil {
		t.Fatalf("a 403 keeps the address: %v", err)
	}
	// unreachable: the error is stored with the source and shown – without the signature
	f.answer = func() (*Access, error) {
		return &Access{Base: "http://127.0.0.1:1/p/l-abc", Exp: 1, Sig: "secretsig", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}
	_, err = s.fetch(context.Background(), Scheme+"de", func([]store.EPGChannel, []store.EPGProgramme) error { return nil })
	if err == nil || strings.Contains(err.Error(), "secretsig") || strings.Contains(err.Error(), "exp=") {
		t.Fatalf("the error names the address: %v", err)
	}
}

// TestIPTVOSAllCountries: the combined source reads every country file; a
// channel id in two countries comes from the first, its programmes too; a
// country that fails is left out.
func TestIPTVOSAllCountries(t *testing.T) {
	packRetryAfter = time.Millisecond
	now := time.Now().UTC()
	at := func(h int) string { return now.Add(time.Duration(h) * time.Hour).Format("20060102150405 +0000") }
	guide := func(ch, title string, also string) string {
		x := `<?xml version="1.0"?><tv><channel id="` + ch + `"><display-name>` + ch + `</display-name></channel>`
		if also != "" {
			x += `<channel id="` + also + `"><display-name>` + also + `</display-name></channel>`
			x += `<programme channel="` + also + `" start="` + at(1) + `" stop="` + at(2) + `"><title>` + title + ` shared</title></programme>`
		}
		return x + `<programme channel="` + ch + `" start="` + at(1) + `" stop="` + at(2) + `"><title>` + title + `</title></programme></tv>`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/acme/index.json":
			_, _ = w.Write([]byte(`{"countries":{"de":{"channels":2},"tr":{"channels":2},"uk":{"channels":1}}}`))
		case "/p/acme/de.xml.gz":
			_, _ = w.Write([]byte(guide("de.one", "DE show", "shared.one")))
		case "/p/acme/tr.xml.gz":
			_, _ = w.Write([]byte(guide("tr.one", "TR show", "shared.one")))
		default:
			http.Error(w, "gone", http.StatusInternalServerError) // uk fails
		}
	}))
	defer srv.Close()
	s := &Service{client: srv.Client()}
	f := &fakeIPTVOS{answer: func() (*Access, error) {
		return &Access{Base: srv.URL + "/p/acme", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}}
	f.active.Store(true)
	c := f.conf()
	c.AllowHTTP = true
	s.SetIPTVOS(c)
	var chans []store.EPGChannel
	var progs []store.EPGProgramme
	parts := 0
	collect := func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
		parts++
		chans, progs = append(chans, cs...), append(progs, ps...)
		return nil
	}
	pack, err := s.eachPackCountry(context.Background(), AllCountries, collect, noGroup, anyWorth)
	if err != nil {
		t.Fatal(err)
	}
	if len(pack.skipped) != 1 || pack.skipped[0] != "uk" {
		t.Fatalf("skipped %v, want uk", pack.skipped)
	}
	if parts != 2 {
		t.Fatalf("%d parts, want one per country that answered", parts)
	}
	ids := map[string]bool{}
	for _, c := range chans {
		ids[c.ChannelID] = true
	}
	if len(chans) != 3 || !ids["de.one"] || !ids["tr.one"] || !ids["shared.one"] {
		t.Fatalf("channels: %+v", chans)
	}
	titles := map[string]bool{}
	for _, p := range progs {
		titles[p.Title] = true
	}
	if len(progs) != 3 || !titles["DE show shared"] || titles["TR show shared"] {
		t.Fatalf("programmes: %+v", progs)
	}
	// the module ends half way: the pack fails, nothing more is fetched
	f.active.Store(false)
	if _, err := s.eachPackCountry(context.Background(), AllCountries, collect, noGroup, anyWorth); !errors.Is(err, ErrNotEntitled) {
		t.Fatalf("pack without the module: %v", err)
	}
}

// TestPackDamagedCountry: a country whose file is damaged is tried once more;
// if it still is, what could be read is taken, not left out of the pack.
func TestPackDamagedCountry(t *testing.T) {
	packRetryAfter = time.Millisecond
	asked := 0
	at := time.Now().UTC().Add(time.Hour).Format("20060102150405 +0000")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/p/acme/index.json" {
			_, _ = w.Write([]byte(`{"countries":{"de":{"channels":2}}}`))
			return
		}
		asked++
		_, _ = w.Write([]byte(`<tv><channel id="one.de"><display-name>One</display-name></channel><programme channel="one.de" start="` + at + `"><title>A</title></programme><prog`))
	}))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{client: srv.Client(), log: i18n.NewLogger(b, "en", slog.Default())}
	f := &fakeIPTVOS{answer: func() (*Access, error) {
		return &Access{Base: srv.URL + "/p/acme", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}}
	f.active.Store(true)
	c := f.conf()
	c.AllowHTTP = true
	s.SetIPTVOS(c)
	kept := 0
	group := func(f func() error) error { // as the store's: nothing of a failed one stays
		before := kept
		err := f()
		if err != nil {
			kept = before
		}
		return err
	}
	pack, err := s.eachPackCountry(context.Background(), AllCountries, func(_ []store.EPGChannel, ps []store.EPGProgramme) error { kept += len(ps); return nil }, group, anyWorth)
	if err != nil || len(pack.skipped) != 0 || kept != 1 || asked != 2 {
		t.Fatalf("%d programmes after %d tries, skipped %v, %v", kept, asked, pack.skipped, err)
	}
}

// TestPacks: a region pack holds the countries of its region that IPTV OS EPG
// has now; every country is in one pack at most; a pack reads only its own.
func TestPacks(t *testing.T) {
	seen := map[string]string{}
	for pack, ccs := range packMembers {
		for _, cc := range ccs {
			if other, dup := seen[cc]; dup {
				t.Errorf("%s is in %s and %s", cc, other, pack)
			}
			seen[cc] = pack
			if !countryRe.MatchString(cc) {
				t.Errorf("%s in %s is not a country code", cc, pack)
			}
		}
	}
	for _, code := range packOrder {
		if !IsPack(code) || len(packMembers[code]) == 0 {
			t.Errorf("pack %s has no countries", code)
		}
	}
	if len(packOrder) != len(packMembers) {
		t.Errorf("packOrder has %d packs, packMembers %d", len(packOrder), len(packMembers))
	}
	have := []Country{{Code: "de", Channels: 5, Programmes: 50}, {Code: "tr", Channels: 3, Programmes: 30}, {Code: "us", Channels: 7, Programmes: 70}, {Code: "zz", Channels: 1}}
	packs := Packs(have)
	if len(packs) != 2 || packs[0].Code != "europe" || packs[0].Channels != 8 || packs[0].Programmes != 80 || len(packs[0].Countries) != 2 ||
		packs[1].Code != "north-america" || packs[1].Channels != 7 {
		t.Fatalf("packs: %+v", packs)
	}
	if all := PackCountries(AllCountries, have); len(all) != 4 { // a country in no region is still in "all"
		t.Fatalf("all: %+v", all)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/acme/index.json":
			_, _ = w.Write([]byte(`{"countries":{"de":{"channels":1},"us":{"channels":9}}}`))
		case "/p/acme/de.xml.gz":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><tv><channel id="one.de"><display-name>One</display-name></channel></tv>`))
		default:
			t.Errorf("the Europe pack asked for %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := &Service{client: srv.Client()}
	f := &fakeIPTVOS{answer: func() (*Access, error) {
		return &Access{Base: srv.URL + "/p/acme", Exp: 1, Sig: "s", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}}
	f.active.Store(true)
	c := f.conf()
	c.AllowHTTP = true
	s.SetIPTVOS(c)
	n := 0
	if pack, err := s.eachPackCountry(context.Background(), "europe", func(cs []store.EPGChannel, _ []store.EPGProgramme) error { n += len(cs); return nil }, noGroup, anyWorth); err != nil || n != 1 || len(pack.skipped) != 0 {
		t.Fatalf("europe: %d channels, %v", n, err)
	}
	if _, err := s.eachPackCountry(context.Background(), "asia-pacific", func([]store.EPGChannel, []store.EPGProgramme) error { return nil }, noGroup, anyWorth); err == nil {
		t.Fatal("a pack with no country now must fail, not empty the guide")
	}
}

// noGroup: a group without a database behind it (nothing is taken back).
func noGroup(f func() error) error { return f() }

// anyWorth takes whatever was read.
func anyWorth(map[string]bool, error, time.Time) error { return nil }

// TestIPTVOSLinkedAgain: a panel unlinked while its last document still runs
// the module has its guides back as soon as it is linked again.
func TestIPTVOSLinkedAgain(t *testing.T) {
	s, linked := New(nil, nil), false
	s.SetIPTVOS(IPTVOS{Active: func() bool { return true }, Resolve: func(context.Context) (*Access, error) {
		if !linked {
			return nil, ErrNotLinked
		}
		return &Access{Base: "https://epg.example/p/x", Sig: "00", ExpiresAt: time.Now().Add(6 * time.Hour)}, nil
	}})
	if _, err := s.iptvosAccess(context.Background()); !errors.Is(err, ErrNotLinked) {
		t.Fatal(err)
	}
	linked = true
	if _, err := s.iptvosAccess(context.Background()); err != nil {
		t.Fatalf("linked again: %v", err)
	}
}
