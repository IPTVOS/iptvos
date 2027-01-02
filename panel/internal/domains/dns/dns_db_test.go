package dns

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cloudflare"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	zone    string
}

// api is a tiny Cloudflare: its zones, records and what it refuses.
type api struct {
	zones   []cloudflare.Zone
	records map[string]record
	refuse  func(r *http.Request) bool
	next    int
	// the zones' settings, when a test has some: "ssl" → "flexible"
	settings map[string]string
	changes  []string
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
	if a.refuse != nil && a.refuse(r) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
		return
	}
	if r.URL.Path == "/zones" {
		reply(a.zones)
		return
	}
	if _, id, ok := strings.Cut(r.URL.Path, "/settings/"); ok && a.settings != nil {
		if r.Method == http.MethodPatch {
			var in struct {
				Value string `json:"value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			a.settings[id] = in.Value
			a.changes = append(a.changes, id+"="+in.Value)
		}
		v, ok := a.settings[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1006,"message":"Unknown setting"}]}`))
			return
		}
		if n, err := strconv.Atoi(v); err == nil {
			reply(map[string]any{"id": id, "value": n, "editable": true})
		} else {
			reply(map[string]any{"id": id, "value": v, "editable": true})
		}
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // zones, zone, dns_records[, id]
	var in record
	_ = json.NewDecoder(r.Body).Decode(&in)
	in.zone = parts[1]
	if len(parts) == 4 {
		in.ID = parts[3]
		cur, ok := a.records[in.ID]
		if !ok {
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":81044,"message":"Record does not exist."}]}`))
			return
		}
		switch r.Method {
		case http.MethodPut:
			a.records[in.ID] = in
		case http.MethodDelete:
			delete(a.records, in.ID)
		default:
			in = cur
		}
		reply(in)
		return
	}
	if r.Method == http.MethodPost {
		a.next++
		in.ID = "new" + strconv.Itoa(a.next)
		a.records[in.ID] = in
		reply(in)
		return
	}
	out := []record{}
	for _, x := range a.records {
		if q := r.URL.Query(); x.zone == parts[1] && x.Name == q.Get("name") && x.Type == q.Get("type") {
			out = append(out, x)
		}
	}
	reply(out)
}

type fixture struct {
	*Service
	t   *testing.T
	ctx context.Context
	api *api
}

// setup connects a service to a fake Cloudflare (IPTVOS_TEST_DATABASE_URL).
func setup(t *testing.T, a *api) *fixture {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	clean := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM domains WHERE host LIKE '%example.%'`) }
	clean()
	t.Cleanup(clean)
	box, err := secure.NewBox("a key of this test only")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	if a.records == nil {
		a.records = map[string]record{}
	}
	st := store.New(pool)
	s := New(st, domains.New(st, ""), box, srv.URL, "")
	s.SetUses(lastuse.New(st))
	f := &fixture{Service: s, t: t, ctx: ctx, api: a}
	f.must(s.SetMainIP(ctx, "203.0.113.5"))
	return f
}

func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// domain saves a domain (id 0: a new one) and returns it as stored.
func (f *fixture) domain(id int64, host string, managed bool) *store.Domain {
	f.t.Helper()
	id, err := f.st.SaveDomain(f.ctx, id, store.Domain{Host: host, Roles: []string{"customer"}, Enabled: true, DNSManaged: managed})
	f.must(err)
	list, err := f.st.ListDomains(f.ctx)
	f.must(err)
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	f.t.Fatal("no domain")
	return nil
}

// TestPermissionProblemEnds: a refused change is a problem until a record is
// in order again, also when nothing had to be written for it.
func TestPermissionProblemEnds(t *testing.T) {
	a := &api{zones: []cloudflare.Zone{{ID: "z1", Name: "example.net"}}}
	f := setup(t, a)
	f.must(f.SetDNSToken(f.ctx, "token"))
	a.refuse = func(r *http.Request) bool { return r.Method != http.MethodGet }
	d := f.domain(0, "tv.example.net", true)
	if f.SyncDNS(f.ctx, d) == nil {
		t.Fatal("the token may not write")
	}
	if st := f.DNSStatus(f.ctx); st.Problem != cloudflare.ProblemDNS || st.Error == "" {
		t.Fatalf("refused: %+v", st)
	}
	// the operator enters the record at Cloudflare
	a.records["own"] = record{ID: "own", Type: "A", Name: "tv.example.net", Content: "203.0.113.5", zone: "z1"}
	f.must(f.SyncDNS(f.ctx, d))
	if st := f.DNSStatus(f.ctx); st.Problem != "" || st.Error != "" {
		t.Fatalf("the record is in order: %+v", st)
	}
}

// TestTokenForSomeZones: a token that may read the records of one zone is
// connected; the zones it may not are named.
func TestTokenForSomeZones(t *testing.T) {
	a := &api{zones: []cloudflare.Zone{{ID: "z1", Name: "example.net"}, {ID: "z2", Name: "example.org"}, {ID: "z3", Name: "example.com"}}}
	f := setup(t, a)
	a.refuse = func(r *http.Request) bool {
		return strings.HasPrefix(r.URL.Path, "/zones/z1/") || strings.HasPrefix(r.URL.Path, "/zones/z3/")
	}
	if err := f.SetDNSToken(f.ctx, "token"); err != nil {
		t.Fatalf("one zone is enough: %v", err)
	}
	st := f.DNSStatus(f.ctx)
	if !st.Connected || st.Problem != "" || st.Error != "" || strings.Join(st.Refused, " ") != "example.net example.com" {
		t.Fatalf("%+v", st)
	}
	if u := f.uses.Last(f.ctx, lastuse.Cloudflare); u.Error != "" {
		t.Fatalf("looking at the zones is no failed use: %+v", u)
	}
	// the zones are asked again after a minute, not each time the page asks
	var asked atomic.Int32
	refuse := a.refuse
	a.refuse = func(r *http.Request) bool {
		if r.URL.Path != "/zones" {
			asked.Add(1)
		}
		return refuse(r)
	}
	if st := f.DNSStatus(f.ctx); asked.Load() != 0 || len(st.Refused) != 2 {
		t.Fatalf("asked again at once: %d, %+v", asked.Load(), st)
	}
	a.refuse = nil
	f.readAt = f.readAt.Add(-time.Minute)
	if st := f.DNSStatus(f.ctx); len(st.Refused) != 0 {
		t.Fatalf("permission added at Cloudflare: %+v", st)
	}
	a.refuse = func(r *http.Request) bool { return r.URL.Path != "/zones" }
	if err := f.SetDNSToken(f.ctx, "another"); cloudflare.Problem(err) != cloudflare.ProblemDNS {
		t.Fatalf("no zone at all: %v", err)
	}
}

// TestForeignRecordsStay: the panel deletes only records it created. One it
// found is pointed to the main server and left alone when the domain goes.
func TestForeignRecordsStay(t *testing.T) {
	a := &api{zones: []cloudflare.Zone{{ID: "z1", Name: "example.net"}}, records: map[string]record{
		"theirs": {ID: "theirs", Type: "A", Name: "www.example.net", Content: "198.51.100.9", zone: "z1"},
		"spare":  {ID: "spare", Type: "A", Name: "two.example.net", Content: "198.51.100.9", zone: "z1"},
		"same":   {ID: "same", Type: "A", Name: "two.example.net", Content: "203.0.113.5", zone: "z1"}}}
	f := setup(t, a)
	f.must(f.SetDNSToken(f.ctx, "token"))
	sync := func(id int64, host string, managed bool) *store.Domain {
		t.Helper()
		f.must(f.SyncDNS(f.ctx, f.domain(id, host, managed)))
		return f.domain(id, host, managed)
	}
	add := func(host string) *store.Domain {
		t.Helper()
		d := f.domain(0, host, true)
		return sync(d.ID, host, true)
	}
	// its own record goes with the domain, also after it was updated
	own := add("tv.example.net")
	own = sync(own.ID, "tv.example.net", true)
	if len(a.records) != 4 || own.CFRecordID != "new1" {
		t.Fatalf("created: %+v %+v", own, a.records)
	}
	f.must(f.RemoveDNS(f.ctx, own))
	if _, ok := a.records["new1"]; ok {
		t.Fatal("the panel's own record is left over")
	}
	// one that was there is used and stays
	www := add("www.example.net")
	if www.CFRecordID != "theirs" || a.records["theirs"].Content != "203.0.113.5" {
		t.Fatalf("an existing record is used: %+v %+v", www, a.records)
	}
	// the domain gets another name: a record of its own, theirs keeps its name
	www = sync(www.ID, "web.example.net", true)
	if a.records["theirs"].Name != "www.example.net" || www.CFRecordID == "theirs" || a.records[www.CFRecordID].Name != "web.example.net" {
		t.Fatalf("renamed: %+v %+v", www, a.records)
	}
	web := www.CFRecordID
	www = sync(www.ID, "web.example.net", false)
	if _, ok := a.records[web]; ok {
		t.Fatal("no longer managed: the panel's own record is left over")
	}
	if _, ok := a.records["theirs"]; !ok || www.CFRecordID != "" || len(a.records) != 3 {
		t.Fatalf("no longer managed: %+v %+v", www, a.records)
	}
	two := add("two.example.net")
	if two.CFRecordID != "same" || a.records["spare"].Content != "198.51.100.9" {
		t.Fatalf("the record that is right already is the one: %+v %+v", two, a.records)
	}
	f.must(f.RemoveDNS(f.ctx, two))
	if len(a.records) != 3 {
		t.Fatalf("a found record was deleted: %+v", a.records)
	}
}

// TestZoneReaderTokenScopes: the Cloudflare check with no token, with a token
// for other zones, and with a token that may only change DNS records – which
// stays enough for the records and is no failed token.
func TestZoneReaderTokenScopes(t *testing.T) {
	a := &api{zones: []cloudflare.Zone{{ID: "z1", Name: "example.net"}}}
	f := setup(t, a)
	f.must(f.SetDNSToken(f.ctx, ""))
	if _, err := f.ZoneReader(f.ctx).Findings(f.ctx, "tv.example.net"); !errors.Is(err, ErrNoDNS) {
		t.Fatalf("without a token: %v", err)
	}
	f.must(f.SetDNSToken(f.ctx, "dns-only"))
	a.refuse = func(r *http.Request) bool {
		return r.URL.Path != "/zones" && !strings.Contains(r.URL.Path, "/dns_records")
	}
	z := f.ZoneReader(f.ctx)
	if _, err := z.Findings(f.ctx, "tv.example.org"); !errors.Is(err, ErrNoZone) {
		t.Fatalf("a name in a zone the token does not see: %v", err)
	}
	got, err := z.Findings(f.ctx, "tv.example.net")
	if err != nil || len(got) != 1 || got[0].Key != "perm_missing" || got[0].Args["zone"] != "example.net" ||
		got[0].Args["permissions"] != "Zone Settings Read, Bot Management Read, Cache Rules Read, Zone WAF Read" {
		t.Fatalf("DNS-only token: %+v, %v", got, err)
	}
	if _, err := f.ApplyFix(f.ctx, "tv.example.net", "https_off"); !cloudflare.Denied(err) {
		t.Fatalf("a fix with a DNS-only token: %v", err)
	}
	if _, err := f.ApplyFix(f.ctx, "tv.example.org", "https_off"); !errors.Is(err, ErrNoZone) {
		t.Fatalf("a fix in a zone the token does not see: %v", err)
	}
	// reading the settings was refused; the records still work, and the token is not marked as broken
	d := f.domain(0, "tv.example.net", true)
	f.must(f.SyncDNS(f.ctx, d))
	if st := f.DNSStatus(f.ctx); st.Error != "" || st.Problem != "" {
		t.Fatalf("the token counts as broken: %+v", st)
	}
}

// TestEncryptionFixNeedsCertificate: the encryption mode of a zone is
// changed only as far as this server's certificate for the name carries it:
// "Full (strict)" with a valid one, "Full" with another, nothing when this
// server has no HTTPS for the name – and the finding offers the same.
func TestEncryptionFixNeedsCertificate(t *testing.T) {
	a := &api{zones: []cloudflare.Zone{{ID: "z1", Name: "example.net"}}, settings: map[string]string{"ssl": "flexible", "ssl_automatic_mode": "custom"}}
	f := setup(t, a)
	f.must(f.SetDNSToken(f.ctx, "all"))
	cert := CertNone
	f.cert = func(_ context.Context, host string) string {
		if host != "tv.example.net" {
			t.Errorf("handshake for %q", host)
		}
		return cert
	}
	offered := func() string {
		got, err := f.ZoneReader(f.ctx).Findings(f.ctx, "tv.example.net")
		f.must(err)
		for _, x := range got {
			if x.Key == "ssl_flexible" {
				if x.Args["cert"] != cert {
					t.Errorf("the finding says certificate %q, it is %q", x.Args["cert"], cert)
				}
				if x.Fix == nil {
					return ""
				}
				return x.Fix.ID
			}
		}
		t.Fatalf("no finding about the encryption mode: %+v", got)
		return ""
	}
	// no HTTPS here: nothing is offered and nothing is changed
	if id := offered(); id != "" {
		t.Fatalf("without a certificate %q is offered", id)
	}
	for _, id := range []string{"ssl_full", "ssl_strict"} {
		if _, err := f.ApplyFix(f.ctx, "tv.example.net", id); !errors.Is(err, ErrNoCert) {
			t.Fatalf("%s without a certificate: %v", id, err)
		}
	}
	// a certificate the strict mode would refuse: "Full", and not the strict one
	cert = CertInvalid
	if id := offered(); id != "ssl_full" {
		t.Fatalf("with a self-signed certificate %q is offered", id)
	}
	if _, err := f.ApplyFix(f.ctx, "tv.example.net", "ssl_strict"); !errors.Is(err, ErrNoCert) {
		t.Fatalf("strict with a self-signed certificate: %v", err)
	}
	if len(a.changes) != 0 {
		t.Fatalf("changed: %v", a.changes)
	}
	// a valid certificate: the strict mode
	cert = CertValid
	if id := offered(); id != "ssl_strict" {
		t.Fatalf("with a valid certificate %q is offered", id)
	}
	fix, err := f.ApplyFix(f.ctx, "tv.example.net", "ssl_strict")
	if err != nil || fix.Zone != "example.net" || fix.From != "flexible" || fix.To != "strict" || len(a.changes) != 1 || a.changes[0] != "ssl=strict" {
		t.Fatalf("%+v, %v, %v", fix, err, a.changes)
	}
}

// TestUploadLimit: the zone's own upload limit is read with the token, kept
// for a while, and unknown without a token or for a name of another zone.
func TestUploadLimit(t *testing.T) {
	a := &api{zones: []cloudflare.Zone{{ID: "z1", Name: "example.net"}}, settings: map[string]string{"max_upload": "200"}}
	f := setup(t, a)
	f.must(f.SetDNSToken(f.ctx, ""))
	if mb, ok := f.UploadLimit(f.ctx, "tv.example.net"); ok || mb != 0 {
		t.Fatalf("without a token: %d %v", mb, ok)
	}
	f.uploads = nil
	f.must(f.SetDNSToken(f.ctx, "all"))
	if mb, ok := f.UploadLimit(f.ctx, "tv.example.net"); !ok || mb != 200 {
		t.Fatalf("the zone's limit: %d %v", mb, ok)
	}
	a.settings["max_upload"] = "500"
	if mb, _ := f.UploadLimit(f.ctx, "tv.example.net"); mb != 200 {
		t.Fatalf("asked again at once: %d", mb)
	}
	if mb, ok := f.UploadLimit(f.ctx, "tv.example.org"); ok || mb != 0 {
		t.Fatalf("a name of another zone: %d %v", mb, ok)
	}
	a.refuse = func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/settings/") }
	f.uploads = nil
	if mb, ok := f.UploadLimit(f.ctx, "tv.example.net"); ok || mb != 0 {
		t.Fatalf("a token that may not read settings: %d %v", mb, ok)
	}
	if st := f.DNSStatus(f.ctx); st.Error != "" || st.Problem != "" {
		t.Fatalf("the token counts as broken: %+v", st)
	}
}
