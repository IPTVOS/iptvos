package admin

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// TestEPGIPTVOSStates (K-229 WP5): the EPG page's IPTV OS EPG state of a panel
// without the module comes from the panel itself – an unlinked panel, or one
// without EPG, makes no request to IPTV OS for it (K-03).
func TestEPGIPTVOSStates(t *testing.T) {
	var asked atomic.Int32
	hq := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Error(w, "no", http.StatusTeapot)
	}))
	defer hq.Close()
	box, err := secure.NewBox(strings.Repeat("s", 64))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	log := i18n.NewLogger(b, "en", slog.Default())
	get := func(h *Handler) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		h.epgIPTVOS(w, httptest.NewRequest("GET", "/api/admin/epg/iptvos", nil))
		out := map[string]any{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return out
	}
	if st := get(&Handler{log: log, epg: epg.New(nil, log)})["state"]; st != "off" {
		t.Fatalf("no link service: %v", st)
	}
	link := hqlink.New(hq.URL, true, t.TempDir(), box, "2.0.0", nil)
	h := &Handler{log: log, epg: epg.New(nil, log), hqLink: link}
	out := get(h)
	if out["state"] != "not_linked" || out["hq"] != hq.URL {
		t.Fatalf("unlinked: %v", out)
	}
	if asked.Load() != 0 {
		t.Fatalf("an unlinked panel asked IPTV OS %d times", asked.Load())
	}
	bad := hqlink.New("http://hq.example.com", false, t.TempDir(), box, "2.0.0", nil) // http without HQ_ALLOW_HTTP
	if st := get(&Handler{log: log, epg: epg.New(nil, log), hqLink: bad})["state"]; st != "off" {
		t.Fatalf("an unusable HQ_URL: %v", st)
	}
}
