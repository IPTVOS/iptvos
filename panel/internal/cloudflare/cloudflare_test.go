package cloudflare

import (
	"context"
	"encoding/json"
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
	id, err := c.UpsertA(ctx, "z1", "cdn1.example.net", "203.0.113.5", "")
	if err != nil || f.records[id].Content != "203.0.113.5" || f.records[id].Proxied || f.records[id].Type != "A" {
		t.Fatalf("create: %v %+v", err, f.records[id])
	}
	// an existing record of the name is reused, not duplicated
	id2, err := c.UpsertA(ctx, "z1", "cdn1.example.net", "203.0.113.6", "")
	if err != nil || id2 != id || len(f.records) != 1 || f.records[id].Content != "203.0.113.6" {
		t.Fatalf("reuse: %v %v %+v", err, id2, f.records)
	}
	// deleted in Cloudflare: created again
	delete(f.records, id)
	id3, err := c.UpsertA(ctx, "z1", "cdn1.example.net", "2001:db8::1", id)
	if err != nil || f.records[id3].Type != "AAAA" {
		t.Fatalf("recreate: %v %+v", err, f.records)
	}
	if err := c.Delete(ctx, "z1", id3); err != nil || len(f.records) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if err := c.Delete(ctx, "z1", id3); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
}
