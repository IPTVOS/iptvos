package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// The cards' page: what is refused, what is kept, the names beside the ids,
// and a reseller's own reminder with and without the right.
func TestCardsPage(t *testing.T) {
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	guard, err := adminauth.New(&config.Config{SecretKey: "cards-page-test-secret-key", SessionTTL: time.Hour}, st, c, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(set)
	h := New(&config.Config{}, b, log, auth.NewService(st, c), st, c, nil, guard, nil, set, nil, nil, nil, nil, nil, nil, nil)
	svc := cards.New(st, b, nil, func() string { return "en" }, nil)
	h.SetCards(svc, nil)
	sfx := words.Digits(8)
	t.Cleanup(func() {
		for _, q := range []string{`DELETE FROM cards`, `DELETE FROM card_reminder_off`, `DELETE FROM card_reminders`, `DELETE FROM settings WHERE key = 'cards'`, `DELETE FROM users WHERE username LIKE 'cardpage%'`, `DELETE FROM admins WHERE username LIKE 'cardpage%'`} {
			_, _ = pool.Exec(context.Background(), q)
		}
	})
	call := func(p *adminauth.Principal, fn http.HandlerFunc, method, id, query, body string) (int, string) {
		r := httptest.NewRequest(method, "/api/admin/cards"+query, strings.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		fn(w, r.WithContext(adminauth.WithPrincipal(r.Context(), p)))
		return w.Code, w.Body.String()
	}
	owner := &adminauth.Principal{Admin: &store.Admin{ID: 1, Role: "owner"}, Role: "owner"}
	announcement := func(change map[string]any) string {
		m := map[string]any{"name": "Maintenance", "texts": map[string]string{"en": "Maintenance on Sunday"}, "per_day": 1, "seconds": 10, "position": "bottom", "enabled": true, "audience": map[string]any{}}
		for k, v := range change {
			m[k] = v
		}
		j, _ := json.Marshal(m)
		return string(j)
	}
	for name, change := range map[string]map[string]any{
		"no name":             {"name": " "},
		"no text":             {"texts": map[string]string{"en": " \n "}},
		"unknown language":    {"texts": map[string]string{"xx": "Hello"}},
		"too long":            {"texts": map[string]string{"en": strings.Repeat("a b", 60)}},
		"cannot be drawn":     {"texts": map[string]string{"en": "Hello \U0001F600"}},
		"too often":           {"per_day": 25},
		"too short":           {"seconds": 4},
		"too long on screen":  {"seconds": 31},
		"position":            {"position": "overlay=0"},
		"ends before it does": {"starts_at": "2027-02-02T00:00:00Z", "ends_at": "2027-02-01T00:00:00Z"},
		"id":                  {"audience": map[string]any{"channels": []int{0}}},
		"country":             {"audience": map[string]any{"countries": []string{"D1"}}},
	} {
		if code, body := call(owner, h.saveCard, "POST", "", "", announcement(change)); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	code, body := call(owner, h.saveCard, "POST", "", "", announcement(nil))
	var made store.Card
	if err := json.Unmarshal([]byte(body), &made); code != http.StatusCreated || err != nil {
		t.Fatalf("made: %d %s", code, body)
	}
	id := strconv.FormatInt(made.ID, 10)
	if code, body := call(owner, h.saveCard, "PUT", id, "", announcement(map[string]any{"enabled": false, "audience": map[string]any{"countries": []string{"de"}}})); code != http.StatusOK || !strings.Contains(body, `"DE"`) {
		t.Errorf("changed: %d %s", code, body)
	}
	if code, _ := call(owner, h.saveCard, "PUT", "999999999", "", announcement(nil)); code != http.StatusNotFound {
		t.Errorf("one that is gone: %d", code)
	}

	// the reminder's settings
	line, err := st.CreateUser(ctx, store.NewUser{Username: "cardpage" + sfx, PasswordHash: "x", Status: "active", MaxConnections: 1, LangPreference: "en", Kind: "line", AdultMode: "allow"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	restream, err := st.CreateUser(ctx, store.NewUser{Username: "cardpager" + sfx, PasswordHash: "x", Status: "active", MaxConnections: 1, LangPreference: "en", Kind: "restream", AdultMode: "allow"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	save := func(change func(*cards.Settings), lines ...string) (int, string) {
		s := cards.DefaultSettings()
		change(&s)
		j, _ := json.Marshal(map[string]any{"settings": s, "off": map[string]any{"lines": lines, "packages": []int{}, "resellers": []int{}}})
		return call(owner, h.saveCardSettings, "PUT", "", "", string(j))
	}
	for name, change := range map[string]func(*cards.Settings){
		"no day":     func(s *cards.Settings) { s.Reminder.Enabled, s.Reminder.Days = true, nil },
		"day 0":      func(s *cards.Settings) { s.Reminder.Days = []int{0} },
		"address":    func(s *cards.Settings) { s.Reminder.URL = "two words" },
		"no copies":  func(s *cards.Settings) { s.MaxVariants = 0 },
		"100 copies": func(s *cards.Settings) { s.MaxVariants = 100 },
	} {
		if code, body := save(change); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code, body := save(func(*cards.Settings) {}, "nobody"+sfx); code != http.StatusBadRequest {
		t.Errorf("an unknown line: %d %s", code, body)
	}
	code, body = save(func(s *cards.Settings) {
		s.Reminder.Enabled, s.Reminder.Days, s.Reminder.URL = true, []int{1, 7, 7, 3}, "example.com/renew"
	}, line.Username)
	var v cardsView
	if err := json.Unmarshal([]byte(body), &v); code != http.StatusOK || err != nil {
		t.Fatalf("settings: %d %s", code, body)
	}
	if d := v.Settings.Reminder.Days; len(d) != 3 || d[0] != 7 || d[2] != 1 || len(v.Off.Lines) != 1 || v.Off.Lines[0] != (store.Named{ID: line.ID, Name: line.Username}) {
		t.Errorf("kept: %s", body)
	}

	// the preview is a picture, whatever stands in the position
	w := httptest.NewRecorder()
	h.previewCard(w, httptest.NewRequest("GET", "/api/admin/cards/preview?text=Hello&position=x", nil))
	if _, err := png.Decode(bytes.NewReader(w.Body.Bytes())); w.Code != http.StatusOK || err != nil {
		t.Errorf("preview: %d %v", w.Code, err)
	}

	// show on a line
	for _, c := range []struct {
		line string
		card int64
		want int
	}{{line.Username, made.ID, http.StatusOK}, {line.Username, 0, http.StatusOK}, {line.Username, 999999999, http.StatusNotFound}, {"nobody" + sfx, 0, http.StatusBadRequest}, {restream.Username, 0, http.StatusConflict}} {
		if code, body := call(owner, h.showCard, "POST", "", "", `{"card":`+strconv.FormatInt(c.card, 10)+`,"line":"`+c.line+`"}`); code != c.want {
			t.Errorf("show %d on %s: %d %s, want %d", c.card, c.line, code, body, c.want)
		}
	}

	if code, body := call(owner, h.shownCard, "GET", strconv.FormatInt(line.ID, 10), "/show/1", ""); code != http.StatusOK || !strings.Contains(body, `"state":"waiting"`) {
		t.Errorf("what became of it: %d %s", code, body)
	}
	if code, body := call(owner, h.shownCard, "GET", "999999999", "/show/1", ""); code != http.StatusOK || !strings.Contains(body, `"state":"none"`) {
		t.Errorf("nobody asked: %d %s", code, body)
	}

	// a reseller's own reminder
	var group int
	if err := pool.QueryRow(ctx, `INSERT INTO reseller_groups (name, rights) VALUES ($1, '{}') RETURNING id`, "cardpage"+sfx).Scan(&group); err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: "cardpage" + sfx, Email: "cardpage" + sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller, GroupID: &group})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM admins WHERE id = $1`, a.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM reseller_groups WHERE id = $1`, group)
	})
	reseller := &adminauth.Principal{Admin: a, Role: "reseller"}
	own := `{"texts":{"en":"Renew with us"},"url":"shop.example.com"}`
	if code, _ := call(reseller, h.saveOwnCardReminder, "PUT", "", "/own", own); code != http.StatusForbidden {
		t.Errorf("without the right: %d", code)
	}
	if code, _ := call(owner, h.saveOwnCardReminder, "PUT", "", "/own", own); code != http.StatusNotFound {
		t.Errorf("the team has no own one: %d", code)
	}
	if _, err := pool.Exec(ctx, `UPDATE reseller_groups SET rights = '{"cards":true}' WHERE id = $1`, group); err != nil {
		t.Fatal(err)
	}
	if code, body := call(reseller, h.saveOwnCardReminder, "PUT", "", "/own", own); code != http.StatusOK {
		t.Errorf("with the right: %d %s", code, body)
	}
	if code, body := call(reseller, h.ownCardReminder, "GET", "", "/own", ""); code != http.StatusOK || !strings.Contains(body, "shop.example.com") || !strings.Contains(body, `"allowed":true`) {
		t.Errorf("read: %d %s", code, body)
	}
	// its customers are not sent to the operator's address, and the page says so
	inherited := func() (string, string) {
		t.Helper()
		_, body := call(reseller, h.ownCardReminder, "GET", "", "/own", "")
		var o ownCardReminder
		if err := json.Unmarshal([]byte(body), &o); err != nil {
			t.Fatal(err)
		}
		return o.Inherited.URL, o.Inherited.Texts["en"]
	}
	for _, all := range []bool{false, true} {
		code, body := save(func(s *cards.Settings) {
			s.Reminder.URL, s.Reminder.URLForResellers, s.Reminder.Texts = "example.com/renew", all, map[string]string{"en": "Time to renew"}
		})
		if code != http.StatusOK || !strings.Contains(body, `"own":[{"id":`+strconv.FormatInt(a.ID, 10)) || !strings.Contains(body, "Renew with us") {
			t.Errorf("the operator sees what resellers wrote: %d %s", code, body)
		}
		if url, text := inherited(); (url != "") != all || text != "Time to renew" {
			t.Errorf("the operator's address for resellers %v: the page shows %q and %q", all, url, text)
		}
	}
	if code, _ := call(owner, h.deleteCard, "DELETE", id, "", ""); code != http.StatusNoContent {
		t.Errorf("deleted: %d", code)
	}
}
