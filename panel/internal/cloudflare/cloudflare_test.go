package cloudflare

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fake is a tiny Cloudflare API with one zone.
type fake struct {
	mu      sync.Mutex
	records map[string]record
	next    int
	token   string
	writes  int // PUT and DELETE
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(ok bool, result any, msg string, code int) {
		env := map[string]any{"success": ok, "result": result, "errors": []any{}}
		if !ok {
			env["errors"] = []any{map[string]any{"code": code, "message": msg}}
		}
		_ = json.NewEncoder(w).Encode(env)
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		reply(false, nil, "Invalid API Token", 1000)
		return
	}
	p := r.URL.Path
	switch {
	case p == "/user/tokens/verify":
		reply(true, map[string]string{"status": "active"}, "", 0)
	case p == "/zones":
		reply(true, []Zone{{ID: "z1", Name: "example.net"}, {ID: "z2", Name: "tv.example.net"}}, "", 0)
	case strings.HasSuffix(p, "/dns_records") && r.Method == http.MethodGet:
		out := []record{}
		for _, x := range f.records {
			if x.Name == r.URL.Query().Get("name") && x.Type == r.URL.Query().Get("type") {
				out = append(out, x)
			}
		}
		reply(true, out, "", 0)
	case strings.HasSuffix(p, "/dns_records") && r.Method == http.MethodPost:
		var rec record
		_ = json.NewDecoder(r.Body).Decode(&rec)
		f.next++
		rec.ID = "r" + strconv.Itoa(f.next)
		f.records[rec.ID] = rec
		reply(true, rec, "", 0)
	case strings.Contains(p, "/dns_records/"):
		id := p[strings.LastIndex(p, "/")+1:]
		if _, ok := f.records[id]; !ok {
			reply(false, nil, "Record does not exist.", 81044)
			return
		}
		if r.Method == http.MethodGet {
			reply(true, f.records[id], "", 0)
			return
		}
		f.writes++
		if r.Method == http.MethodDelete {
			delete(f.records, id)
			reply(true, map[string]string{"id": id}, "", 0)
			return
		}
		var rec record
		_ = json.NewDecoder(r.Body).Decode(&rec)
		rec.ID = id
		f.records[id] = rec
		reply(true, rec, "", 0)
	default:
		reply(false, nil, "not found", 7000)
	}
}

func TestClient(t *testing.T) {
	f := &fake{records: map[string]record{}, token: "good"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx := context.Background()

	if err := New("bad", srv.URL).Verify(ctx); err == nil || !strings.Contains(err.Error(), "Invalid API Token") {
		t.Fatalf("bad token: %v", err)
	}
	c := New("good", srv.URL)
	if err := c.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	zones, err := c.Zones(ctx)
	if err != nil || len(zones) != 2 {
		t.Fatalf("zones: %v %v", zones, err)
	}
	if z, ok := ZoneFor(zones, "live.tv.example.net"); !ok || z.ID != "z2" {
		t.Fatalf("longest zone: %v", z)
	}
	if _, ok := ZoneFor(zones, "other.org"); ok {
		t.Fatal("no zone for other.org")
	}
	made, err := c.UpsertA(ctx, "z1", "cdn1.example.net", "203.0.113.5", Known{})
	id := made.ID
	if err != nil || !made.Created || f.records[id].Content != "203.0.113.5" || f.records[id].Proxied || f.records[id].Type != "A" {
		t.Fatalf("create: %v %+v", err, f.records[id])
	}
	// an existing record of the name is reused, not duplicated
	id2, err := c.UpsertA(ctx, "z1", "cdn1.example.net", "203.0.113.6", Known{})
	if err != nil || id2.ID != id || id2.Created || len(f.records) != 1 || f.records[id].Content != "203.0.113.6" {
		t.Fatalf("reuse: %v %v %+v", err, id2, f.records)
	}
	// deleted in Cloudflare: created again
	delete(f.records, id)
	made, err = c.UpsertA(ctx, "z1", "cdn1.example.net", "2001:db8::1", made)
	id3 := made.ID
	if err != nil || !made.Created || f.records[id3].Type != "AAAA" {
		t.Fatalf("recreate: %v %+v", err, f.records)
	}
	if err := c.Delete(ctx, "z1", id3); err != nil || len(f.records) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if err := c.Delete(ctx, "z1", id3); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
}

// What a refusal lacks, in the panel's words: the token, the zones, the DNS
// permission – or nothing of these.
func TestProblem(t *testing.T) {
	ctx := context.Background()
	api := &fake{records: map[string]record{}, token: "good"}
	readonly := func(refuse func(*http.Request) bool) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if refuse(r) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
				return
			}
			api.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	dns := func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/dns_records") }
	if err := New("good", readonly(dns)).Verify(ctx); Problem(err) != ProblemDNS {
		t.Errorf("no DNS permission at all: %v", err)
	}
	c := New("good", readonly(func(r *http.Request) bool { return dns(r) && r.Method != http.MethodGet }))
	var last error
	c.Done = func(_ string, err error) { last = err }
	if err := c.Verify(ctx); err != nil || last != nil {
		t.Errorf("read only: %v", err)
	}
	if _, err := c.UpsertA(ctx, "z1", "a.example.net", "203.0.113.5", Known{}); Problem(err) != ProblemDNS || last == nil {
		t.Errorf("a change with a token that only reads: %v", err)
	}
	if err := New("good", readonly(func(r *http.Request) bool { return r.URL.Path == "/zones" })).Verify(ctx); Problem(err) != "" && Problem(err) != ProblemZones {
		t.Errorf("no zones: %v", err)
	}
	if err := New("bad", readonly(func(*http.Request) bool { return false })).Verify(ctx); Problem(err) != ProblemToken {
		t.Errorf("an unknown token: %v", err)
	}
	if Problem(nil) != "" || Problem(context.DeadlineExceeded) != "" {
		t.Error("no refusal")
	}
}

// TestUpsertKeepsProxy: what the operator set at Cloudflare stays – the
// proxy (orange cloud), its comment – and a right record is not written.
func TestUpsertKeepsProxy(t *testing.T) {
	f := &fake{records: map[string]record{}, token: "good"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx, c := context.Background(), New("good", srv.URL)
	for _, given := range []bool{true, false} { // by its id, and found by its name
		f.records, f.writes = map[string]record{"r9": {ID: "r9", Type: "A", Name: "panel.example.net", Content: "203.0.113.5", TTL: 1, Proxied: true, Comment: "mine"}}, 0
		rec := Known{}
		if given {
			rec = Known{ID: "r9", Created: true}
		}
		if got, err := c.UpsertA(ctx, "z1", "panel.example.net", "203.0.113.5", rec); err != nil || got != (Known{"r9", given}) || f.writes != 0 {
			t.Fatalf("nothing to change: %v %+v, %d writes", err, got, f.writes)
		}
		after, err := c.UpsertA(ctx, "z1", "panel.example.net", "203.0.113.6", rec)
		got := f.records["r9"]
		if err != nil || after != (Known{"r9", given}) || got.Content != "203.0.113.6" || !got.Proxied || got.TTL != 1 || got.Comment != "mine" {
			t.Fatalf("moved: %v %+v", err, got)
		}
	}
}

// TestUpsertTwoRecords: of two records of one name the one that is right
// already is used, also when the panel knows the other one.
func TestUpsertTwoRecords(t *testing.T) {
	f := &fake{token: "good"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx, c := context.Background(), New("good", srv.URL)
	for i := 0; i < 20; i++ { // they are listed in any order
		f.records, f.writes = map[string]record{"known": {ID: "known", Type: "A", Name: "panel.example.net", Content: "198.51.100.9"},
			"right": {ID: "right", Type: "A", Name: "panel.example.net", Content: "203.0.113.5"}}, 0
		if got, err := c.UpsertA(ctx, "z1", "panel.example.net", "203.0.113.5", Known{ID: "known"}); err != nil || got.ID != "right" || f.writes != 0 {
			t.Fatalf("the right one: %v %+v, %d writes", err, got, f.writes)
		}
		if got, err := c.UpsertA(ctx, "z1", "panel.example.net", "203.0.113.6", Known{ID: "known"}); err != nil || got.ID != "known" || f.records["right"].Content != "203.0.113.5" {
			t.Fatalf("none is right: %v %+v", err, got)
		}
	}
}

// filtered answers like Cloudflare for a token with a client IP filter: the
// verify endpoint works from everywhere, all else only from allowed.
func filtered(allowed string, zones http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if r.URL.Path != "/user/tokens/verify" && ip != allowed {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{
				map[string]any{"code": 9109, "message": "Cannot use the access token from location: " + ip}}})
			return
		}
		zones.ServeHTTP(w, r)
	}
}

func TestTokenIPFilter(t *testing.T) {
	ctx := context.Background()
	api := &fake{records: map[string]record{}, token: "good"}
	four := httptest.NewServer(filtered("192.0.2.1", api))
	defer four.Close()
	if err := New("good", four.URL).Verify(ctx); BlockedIP(err) != "127.0.0.1" {
		t.Fatalf("a token that Cloudflare refuses from here: %v", err)
	}
	if BlockedIP(nil) != "" || BlockedIP(New("bad", four.URL).Verify(ctx)) == "" {
		t.Fatal("BlockedIP")
	}

	// A server with IPv6 and a token that allows only its IPv4 address: the
	// same port on both, as with api.cloudflare.com.
	l4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l4.Addr().String())
	l6, err := net.Listen("tcp6", "[::1]:"+port)
	if err != nil {
		l4.Close()
		t.Skip("no IPv6 here: ", err)
	}
	srv := &http.Server{Handler: filtered("127.0.0.1", api)}
	defer srv.Close()
	go func() { _ = srv.Serve(l4) }()
	go func() { _ = srv.Serve(l6) }()
	c := New("good", "http://localhost:"+port)
	c.HTTP.Transport = &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp6", "[::1]:"+port)
	}}
	if err := c.Verify(ctx); err != nil {
		t.Fatalf("not tried over IPv4: %v", err)
	}
	if got, err := c.UpsertA(ctx, "z1", "a.example.net", "203.0.113.5", Known{}); err != nil || api.records[got.ID].Content != "203.0.113.5" {
		t.Fatalf("a call with a body: %v %+v", err, api.records)
	}
}
