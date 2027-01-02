package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A note on the status page for the customers of a network: written by hand,
// checked, changed, taken off.
func TestStatusNotes(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	clean := func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM status_notes`) }
	clean()
	t.Cleanup(clean)
	call := func(f http.HandlerFunc, method, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/x", strings.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		f(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: "admin", Admin: &store.Admin{Username: "ann", Role: "admin"}})))
		return w
	}
	end := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	note := func(texts, more string) string {
		return fmt.Sprintf(`{"texts":%s,"asn":64500,"country":"ES","network":"Example Net","ends_at":%q%s}`, texts, end, more)
	}
	for name, body := range map[string]string{
		"no text":          note(`{"en":"  "}`, `,"audience":"all"`),
		"another tongue":   note(`{"xx":"Hello"}`, `,"audience":"all"`),
		"too long":         note(`{"en":"`+strings.Repeat("a", noteMaxText+1)+`"}`, `,"audience":"all"`),
		"no audience":      note(`{"en":"Hello"}`, ``),
		"no network":       `{"texts":{"en":"Hello"},"audience":"network","ends_at":"` + end + `"}`,
		"over already":     `{"texts":{"en":"Hello"},"audience":"all","ends_at":"2020-01-01T00:00:00Z"}`,
		"half a year":      `{"texts":{"en":"Hello"},"audience":"all","ends_at":"` + time.Now().AddDate(0, 6, 0).UTC().Format(time.RFC3339) + `"}`,
		"a country's name": `{"texts":{"en":"Hello"},"audience":"all","country":"Spain","ends_at":"` + end + `"}`,
	} {
		if w := call(h.statusNoteSave, "POST", "", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// a finding that is not there is left out
	w := call(h.statusNoteSave, "POST", "", note(`{"en":" Hello ","de":"Hallo","fr":""}`, `,"audience":"network","finding_id":4711`))
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	list := func() []store.StatusNote {
		t.Helper()
		var out struct {
			Notes []store.StatusNote `json:"notes"`
		}
		if err := json.Unmarshal(call(h.statusNotes, "GET", "", "").Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Notes
	}
	l := list()
	if len(l) != 1 || l[0].Texts["en"] != "Hello" || len(l[0].Texts) != 2 || l[0].CreatedBy != "ann" || l[0].FindingID != nil {
		t.Fatalf("stored: %+v", l)
	}
	n := l[0]
	for _, c := range []struct {
		asn  int64
		cc   string
		sees bool
	}{{64500, "ES", true}, {64500, "DE", false}, {64501, "ES", false}, {0, "", false}} {
		if n.For(c.asn, c.cc) != c.sees {
			t.Errorf("a visitor of %d %s: %v", c.asn, c.cc, !c.sees)
		}
	}
	id := fmt.Sprint(n.ID)
	// changing keeps the network it is for
	if w := call(h.statusNoteSave, "PUT", id, `{"texts":{"en":"Again"},"audience":"all","ends_at":"`+end+`"}`); w.Code != http.StatusOK {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	if l := list(); len(l) != 1 || l[0].Texts["en"] != "Again" || l[0].ASN != 64500 || !l[0].For(0, "") {
		t.Fatalf("changed: %+v", l)
	}
	if w := call(h.statusNoteSave, "PUT", "999999", `{"texts":{"en":"Again"},"audience":"all","ends_at":"`+end+`"}`); w.Code != http.StatusNotFound {
		t.Errorf("change one that is gone: %d", w.Code)
	}
	// one about no network cannot become one for the visitors of a network
	free, err := h.st.SaveStatusNote(ctx, store.StatusNote{Texts: map[string]string{"en": "Hello"}, Audience: "all", EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if w := call(h.statusNoteSave, "PUT", fmt.Sprint(free), `{"texts":{"en":"Hello"},"audience":"network","ends_at":"`+end+`"}`); w.Code != http.StatusNotFound {
		t.Errorf("no network: %d", w.Code)
	}
	if err := h.st.DeleteStatusNote(ctx, free); err != nil {
		t.Fatal(err)
	}
	if w := call(h.statusNoteDelete, "DELETE", id, ""); w.Code != http.StatusNoContent || len(list()) != 0 {
		t.Fatalf("take off: %d", w.Code)
	}
	if w := call(h.statusNoteDelete, "DELETE", id, ""); w.Code != http.StatusNotFound {
		t.Errorf("take off twice: %d", w.Code)
	}
	var d struct {
		Texts map[string]string `json:"texts"`
	}
	r := httptest.NewRequest("GET", "/x?network=Example+Net", nil)
	rec := httptest.NewRecorder()
	h.statusNoteDraft(rec, r)
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || len(d.Texts) != len(h.b.Supported()) || !strings.Contains(d.Texts["en"], "Example Net") {
		t.Fatalf("draft: %v %v", d, err)
	}
}

type reachEngine struct {
	StreamEngine
	lines map[int64][]int64
}

func (e reachEngine) ReachFindingLines(_ context.Context, id int64) ([]int64, bool, bool, error) {
	l, ok := e.lines[id]
	return l, false, ok, nil
}

// ?reach=<id> keeps the lines list to the lines of a finding, for the team only.
func TestLinesOfFinding(t *testing.T) {
	h := &Handler{engine2: reachEngine{lines: map[int64][]int64{7: {3, 4}}}}
	for _, c := range []struct {
		role, q string
		ok      bool
		ids     []int64
	}{
		{"admin", "", true, nil},
		{"admin", "?reach=7", true, []int64{3, 4}},
		{"viewer", "?reach=7", true, []int64{3, 4}},
		{"admin", "?reach=8", true, []int64{}}, // gone: no lines, not all of them
		{"admin", "?reach=x", false, nil},
		{"reseller", "?reach=7", false, nil},
	} {
		r := httptest.NewRequest("GET", "/api/admin/lines"+c.q, nil)
		r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Role: c.role, Admin: &store.Admin{Role: c.role}}))
		var lq store.LineQuery
		if ok := h.reachLines(r, &lq); ok != c.ok || fmt.Sprint(lq.IDs) != fmt.Sprint(c.ids) || (lq.IDs == nil) != (c.ids == nil) {
			t.Errorf("%s %s: %v %v", c.role, c.q, ok, lq.IDs)
		}
	}
	h.engine2 = nil
	lq := store.LineQuery{}
	r := httptest.NewRequest("GET", "/api/admin/lines?reach=7", nil)
	r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Role: "admin", Admin: &store.Admin{Role: "admin"}}))
	if !h.reachLines(r, &lq) || lq.IDs == nil || len(lq.IDs) != 0 {
		t.Errorf("without an engine: %v", lq.IDs)
	}
}
