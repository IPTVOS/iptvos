package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPrivateFiles(t *testing.T) {
	r, b := commerceRig(t)
	c := r.s.console
	guest := consoleBrowser{t: t, h: b.h}
	body := []byte("%PDF-1.4\nDemo document\n%%EOF")
	in := map[string]any{"name": "Example.pdf", "body": body}
	b.call("upload", in, 404)
	c.DigitalFiles = true
	for _, name := range []string{"../demo.pdf", "a.png", "image.html", "test.html.pdf", "demo.pdf\n"} {
		b.call("upload", map[string]any{"name": name, "body": body}, 422)
	}
	b.call("upload", in, 204)
	b.call("upload", in, 204)
	var st payStore
	read := func() {
		t.Helper()
		if !r.s.j.get("store/"+c.Users[0].Store, &st) {
			t.Fatal("store")
		}
	}
	read()
	a := st.Assets[0]
	raw, err := os.ReadFile(assetPath(r.dir, st.ID, a.ID))
	if err != nil || bytes.Contains(raw, body) {
		t.Fatal("expected encrypted file")
	}
	b.call("remove-file", map[string]string{"id": st.Assets[1].ID}, 204)
	b.call("product", catalogItem{Name: "Sample", Amount: "5.00", File: "unknown"}, 422)
	b.call("product", catalogItem{Name: "Sample", Amount: "5.00", File: a.ID}, 204)
	read()
	item := st.Products[0]
	c.DigitalFiles = false
	item.Name = "Renamed"
	b.call("product", item, 204)
	read()
	item = st.Products[0]
	c.DigitalFiles = true
	filename := assetPath(r.dir, st.ID, a.ID)
	if os.WriteFile(filename, raw[:12], 0600) != nil {
		t.Fatal("corrupt fixture")
	}
	b.call("create", map[string]string{"product": item.ID, "order": "fileorder", "amount": "5.00"}, 422)
	if len(r.f.invoices) != 0 {
		t.Fatal("created invoice for unreadable asset")
	}
	if os.WriteFile(filename, raw, 0600) != nil {
		t.Fatal("restore fixture")
	}
	id := b.call("create", map[string]string{"product": item.ID, "order": "fileorder", "amount": "5.00"}, 200)["id"].(string)
	item.File = ""
	b.call("product", item, 204)
	b.call("remove-file", map[string]string{"id": a.ID}, 422)
	req := map[string]string{"invoice": id}
	b.call("file-link", req, 422)
	r.f.set(id, "complete", "4.99")
	b.call("file-link", req, 422)
	r.f.set(id, "complete", "5.00")
	if err := r.s.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	issue := func() map[string]string {
		t.Helper()
		link := b.call("file-link", req, 200)["link"].(string)
		_, token, ok := strings.Cut(link, "#")
		if !ok || token == "" {
			t.Fatal("link")
		}
		return map[string]string{"link": token}
	}
	expired := issue()
	r.s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	guest.call("download", expired, 404)
	r.s.now = time.Now
	old := issue()
	ticket := issue()
	guest.call("download", old, 404)
	b.call("revoke-download", req, 204)
	guest.call("download", ticket, 404)
	ticket = issue()
	r.f.set(id, "refunded", "5.00")
	guest.call("download", ticket, 422)
	r.f.set(id, "complete", "5.00")
	got := guest.call("download", ticket, 200)
	if got["body"] != base64.StdEncoding.EncodeToString(body) || got["name"] != a.Name {
		t.Fatal("file mismatch")
	}
	guest.call("download", ticket, 404)
	ticket = issue()
	data, _ := json.Marshal(ticket)
	const origin = "https://console.example.test"
	var wg sync.WaitGroup
	statuses := make(chan int, 8)
	for range cap(statuses) {
		wg.Go(func() {
			req := httptest.NewRequest("POST", origin+"/console/api/download", bytes.NewReader(data))
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-11Pay", "console")
			w := httptest.NewRecorder()
			b.h.ServeHTTP(w, req)
			statuses <- w.Code
		})
	}
	wg.Wait()
	close(statuses)
	n := 0
	for status := range statuses {
		if status == 200 {
			n++
		} else if status != 404 {
			t.Fatal("unexpected status")
		}
	}
	if n != 1 {
		t.Fatalf("released %d copies", n)
	}
	ticket = issue()
	b.call("refund", map[string]string{"invoice": id, "coin": "BTC", "amount": "1.00"}, 204)
	guest.call("download", ticket, 404)

}

func TestAssetQuotas(t *testing.T) {
	r, b := commerceRig(t)
	r.s.console.DigitalFiles = true
	data := bytes.Repeat([]byte("a"), assetLimit+1)
	copy(data, []byte("%PDF-1.4"))
	b.call("upload", map[string]any{"name": "Large.pdf", "body": data}, 422)
	b.call("upload", map[string]any{"name": "Large.pdf", "body": data[:assetLimit]}, 204)
	if err := r.s.change(r.s.console.Users[0].Store, func(st *payStore) error {
		st.Assets[0].Bytes = storeLimit
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.call("upload", map[string]any{"name": "Large.pdf", "body": data[:100]}, 422)
}
