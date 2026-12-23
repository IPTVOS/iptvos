package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// storeFakeHQ: the panel routes of IPTV OS the store page uses (vendor
// panellink.go, modules.go), with a log of every request.
type storeFakeHQ struct {
	mu      sync.Mutex
	log     []string
	down    bool
	revoked bool
	refuse  string
	status  int // the refusal's status (0: 409)
}

func (f *storeFakeHQ) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func (f *storeFakeHQ) set(fn func(*storeFakeHQ)) { f.mu.Lock(); fn(f); f.mu.Unlock() }

func (f *storeFakeHQ) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, r.URL.Path)
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"x"}}`))
	}
	switch {
	case r.URL.Path == "/api/panel/v1/link/start":
		_, _ = w.Write([]byte(`{"device_code":"d","user_code":"BCDF-GHJK","verification_uri":"","verification_uri_complete":"","expires_in":600,"interval":2}`))
		return
	case r.URL.Path == "/api/panel/v1/link/poll":
		_, _ = w.Write([]byte(`{"token":"tok","link_id":1,"account":"owner@example.com"}`))
		return
	case f.down:
		fail(http.StatusBadGateway, "")
	case f.revoked || r.Header.Get("Authorization") != "Bearer tok":
		fail(http.StatusUnauthorized, "unlinked")
	case r.URL.Path == "/api/panel/v1/report":
		_, _ = w.Write([]byte(`{"ok":true}`))
	case r.URL.Path == "/api/panel/v1/entitlement":
		fail(http.StatusServiceUnavailable, "no_key")
	case r.URL.Path == "/api/panel/v1/catalogue":
		_, _ = w.Write([]byte(`{"modules":[{"id":3,"module_key":"epg","texts":{"en":{"name":"IPTV OS EPG"}},"prices":{"1":500,"12":5000},"currency":"EUR","trial_days":14,"trial_open":true}],"subscriptions":[],"store_url":"/marketplace"}`))
	case f.refuse != "":
		st := f.status
		if st == 0 {
			st = http.StatusConflict
		}
		fail(st, f.refuse)
	default:
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

func storeHandler(t *testing.T, f *storeFakeHQ, link bool) (*Handler, *hqlink.Service) {
	t.Helper()
	hq := httptest.NewServer(f)
	t.Cleanup(hq.Close)
	box, err := secure.NewBox("a-test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	l := hqlink.New(hq.URL, true, t.TempDir(), box, "2.0.0", nil)
	if link {
		if _, err := l.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 200 && !l.Linked(); i++ {
			time.Sleep(25 * time.Millisecond)
		}
		if !l.Linked() {
			t.Fatal("not linked")
		}
	}
	h := testHandler(t)
	h.hqLink = l
	return h, l
}

func storeDo(t *testing.T, h *Handler, fn http.HandlerFunc, method, path, id string) (int, storePage, string) {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	if id != "" {
		req.SetPathValue("id", id)
	}
	fn(rr, req)
	var p storePage
	var e struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &p)
	_ = json.Unmarshal(rr.Body.Bytes(), &e)
	return rr.Code, p, e.Error.Code
}

// TestStoreUnlinked (K-03, K-117): the store page of a panel that is not
// linked answers from the panel alone – no request reaches IPTV OS, also when
// the owner tries a trial or a move.
func TestStoreUnlinked(t *testing.T) {
	f := &storeFakeHQ{}
	h, _ := storeHandler(t, f, false)
	code, p, _ := storeDo(t, h, h.storeView, http.MethodGet, "/api/admin/store", "")
	if code != http.StatusOK || p.Link.Linked || p.Catalogue != nil || p.Error != "" {
		t.Errorf("unlinked page: %d %+v", code, p)
	}
	if code, _, ec := storeDo(t, h, h.storeTrial, http.MethodPost, "/api/admin/store/modules/3/trial", "3"); code != http.StatusConflict || ec != "not_linked" {
		t.Errorf("trial unlinked: %d %s", code, ec)
	}
	if code, _, ec := storeDo(t, h, h.storeMove, http.MethodPost, "/api/admin/store/subscriptions/9/move", "9"); code != http.StatusConflict || ec != "not_linked" {
		t.Errorf("move unlinked: %d %s", code, ec)
	}
	if got := f.requests(); len(got) != 0 {
		t.Errorf("an unlinked panel's store sent %v", got)
	}
}

// TestStoreLinked: the catalogue through the panel, a trial and its refusal
// (never a 401 to the browser), IPTV OS down (the last catalogue, marked
// stale) and the link revoked on the site.
func TestStoreLinked(t *testing.T) {
	f := &storeFakeHQ{}
	h, l := storeHandler(t, f, true)
	code, p, _ := storeDo(t, h, h.storeView, http.MethodGet, "/api/admin/store", "")
	if code != http.StatusOK || !p.Link.Linked || p.Catalogue == nil || len(p.Catalogue.Modules) != 1 || p.Catalogue.Modules[0].Prices["1"] != 500 || p.Stale {
		t.Fatalf("linked page: %d %+v", code, p)
	}
	if !strings.HasSuffix(p.Catalogue.StoreURL, "/marketplace") || !strings.HasPrefix(p.Catalogue.StoreURL, "http://127.0.0.1:") {
		t.Errorf("store address: %s", p.Catalogue.StoreURL)
	}
	// the trial: started on IPTV OS, then the entitlement fetched (no key here: nothing kept)
	before := len(f.requests())
	if code, p, _ := storeDo(t, h, h.storeTrial, http.MethodPost, "/api/admin/store/modules/3/trial", "3"); code != http.StatusOK || p.Catalogue == nil {
		t.Errorf("trial: %d %+v", code, p)
	}
	if got := strings.Join(f.requests()[before:], ","); got != "/api/panel/v1/modules/3/trial,/api/panel/v1/catalogue" {
		t.Errorf("trial requests: %s", got)
	}
	f.set(func(f *storeFakeHQ) { f.refuse = "trial_used" })
	if code, _, ec := storeDo(t, h, h.storeTrial, http.MethodPost, "/api/admin/store/modules/3/trial", "3"); code != http.StatusConflict || ec != "trial_used" {
		t.Errorf("refused trial: %d %s", code, ec)
	}
	for st, c := range map[int]string{http.StatusForbidden: "other_panel", http.StatusTooManyRequests: "moved_recently", http.StatusBadRequest: "bad_panel"} {
		f.set(func(f *storeFakeHQ) { f.refuse, f.status = c, st })
		if code, _, ec := storeDo(t, h, h.storeMove, http.MethodPost, "/api/admin/store/subscriptions/9/move", "9"); code != st || ec != c {
			t.Errorf("refused move %s: %d %s, want %d", c, code, ec, st)
		}
	}
	f.set(func(f *storeFakeHQ) { f.refuse, f.status = "", 0 })
	if code, _, _ := storeDo(t, h, h.storeMove, http.MethodPost, "/api/admin/store/subscriptions/x/move", "x"); code != http.StatusBadRequest {
		t.Errorf("bad id: %d", code)
	}
	// IPTV OS down: the page keeps the last catalogue and says so
	f.set(func(f *storeFakeHQ) { f.down = true })
	if code, p, _ := storeDo(t, h, h.storeView, http.MethodGet, "/api/admin/store", ""); code != http.StatusOK || p.Error != "hq_unreachable" || !p.Stale || p.Catalogue == nil || !p.Link.Linked {
		t.Errorf("down: %d %+v", code, p)
	}
	if code, _, ec := storeDo(t, h, h.storeMove, http.MethodPost, "/api/admin/store/subscriptions/9/move", "9"); code != http.StatusBadGateway || ec != "hq_unreachable" {
		t.Errorf("move while down: %d %s", code, ec)
	}
	// unlinked on the site: the panel forgets the link; the browser gets no 401
	f.set(func(f *storeFakeHQ) { f.down, f.revoked = false, true })
	if code, p, _ := storeDo(t, h, h.storeView, http.MethodGet, "/api/admin/store", ""); code != http.StatusOK || p.Error != "unlinked_remote" || p.Link.Linked || p.Catalogue != nil {
		t.Errorf("revoked: %d %+v", code, p)
	}
	if l.Linked() {
		t.Error("still linked")
	}
	n := len(f.requests())
	storeDo(t, h, h.storeView, http.MethodGet, "/api/admin/store", "")
	if len(f.requests()) != n {
		t.Error("the store asked IPTV OS after the link was revoked")
	}
}
