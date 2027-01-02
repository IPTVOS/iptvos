package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func epgTestStore(t *testing.T) (context.Context, *store.Store) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return ctx, store.New(pool)
}

// TestPlayoutCheckBeforeSaving: the editor hears which titles would not play,
// and why, before anything is saved, with one answer per item in their
// order; a saved channel is checked on its own servers. The encoding fields
// of clients before 2.0.4 are accepted in any form and change nothing.
func TestPlayoutCheckBeforeSaving(t *testing.T) {
	ctx, st := epgTestStore(t)
	pool := st.Pool()
	tag := fmt.Sprint(time.Now().UnixNano() % 1e9)
	one := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	var lib int
	one(&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "pc-"+tag)
	servers := make([]int, 2)
	for i := range servers {
		one(&servers[i], `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, status) VALUES ($1, 'https://play.example', '', 0, 'active') RETURNING id`, fmt.Sprintf("pc-%s-%d", tag, i))
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM engine_vod_files WHERE source_ref LIKE $1`, "pc-"+tag+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib)
		_, _ = pool.Exec(ctx, `DELETE FROM engine_servers WHERE id = ANY($1)`, servers)
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE $1`, "247-pc-"+tag+"%")
	}()
	title := func(name string, home int) (id int64) { // home < 0: no copy anywhere
		one(&id, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', $2, $2) RETURNING id`, lib, name)
		if home >= 0 {
			if _, err := pool.Exec(ctx, `INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb)
				VALUES ('movie', 'path', $1, $1, 'ready', 61.5, $2, now(), $3)`, "pc-"+tag+name, id, servers[home]); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	here, there, none := title("Here", 0), title("There", 1), title("None", -1)
	h := testHandler(t)
	h.st, h.set, h.play = st, settings.New(st), playout.New(st, nil, nil)
	call := func(do http.HandlerFunc, id int64, body string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/admin/playout", strings.NewReader(body))
		r.SetPathValue("id", fmt.Sprint(id))
		w := httptest.NewRecorder()
		do(w, r)
		out := map[string]any{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code/100 != 2 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		return out
	}
	list := fmt.Sprintf(`"items":[{"item_id":%d},{"item_id":%d},{"item_id":%d}]`, none, here, there)
	says := func(body string) string {
		var got []string
		for _, it := range call(h.checkPlayout, 0, body)["items"].([]any) {
			c := it.(map[string]any)["check"].(map[string]any)
			got = append(got, fmt.Sprint(c["status"], c["reasons"], it.(map[string]any)["duration_ms"]))
		}
		return strings.Join(got, " ")
	}
	want := "skip[no_file] 0 ok[] 61500 skip[other_server] 61500"
	if got := says(fmt.Sprintf(`{%s,"server_ids":[%d]}`, list, servers[0])); got != want {
		t.Fatalf("new channel: %s, want %s", got, want)
	}
	if got := says(fmt.Sprintf(`{%s,"server_ids":[%d]}`, list, servers[1])); got != "skip[no_file] 0 skip[other_server] 61500 ok[] 61500" {
		t.Fatalf("on the other server: %s", got)
	}
	var n int
	one(&n, `SELECT count(*) FROM streams WHERE stream_slug LIKE $1`, "247-pc-"+tag+"%")
	if n != 0 {
		t.Fatal("the check saved a channel")
	}

	id := int64(call(h.createPlayout, 0, fmt.Sprintf(`{"name":"pc %s","server_ids":[%d],"mode":"transcode","height":"720","audio_lang":7,%s}`, tag, servers[0], list))["stream_id"].(float64))
	if got := says(fmt.Sprintf(`{%s,"stream_id":%d}`, list, id)); got != want {
		t.Fatalf("saved channel: %s, want %s", got, want)
	}
	// a fixed time is kept, a bad one and one for an old agent are refused
	refused := func(id int64, body string) int {
		r := httptest.NewRequest("PUT", "/api/admin/playout", strings.NewReader(body))
		r.SetPathValue("id", fmt.Sprint(id))
		w := httptest.NewRecorder()
		h.updatePlayout(w, r)
		return w.Code
	}
	timed := func(at string, days int) string {
		return fmt.Sprintf(`{"items":[{"item_id":%d},{"item_id":%d,"at":%q,"days":%d}]}`, here, here, at, days)
	}
	for _, body := range []string{timed("24:00", 0), timed("8:15", 0), timed("20:15", 128), timed("20:15", -1), timed("", 3)} {
		if c := refused(id, body); c != http.StatusBadRequest {
			t.Errorf("%s: %d", body, c)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE engine_servers SET protocol = $2 WHERE id = $1`, servers[0], timetable.Protocol-1); err != nil {
		t.Fatal(err)
	}
	if c := refused(id, timed("20:15", 3)); c != http.StatusConflict {
		t.Errorf("an old agent: %d", c)
	}
	if _, err := pool.Exec(ctx, `UPDATE engine_servers SET protocol = $2 WHERE id = $1`, servers[0], timetable.Protocol); err != nil {
		t.Fatal(err)
	}
	call(h.updatePlayout, id, timed("20:15", 3))
	saved := call(h.getPlayout, id, "")["items"].([]any)
	if first, second := saved[0].(map[string]any), saved[1].(map[string]any); first["at"] != "" || second["at"] != "20:15" || second["days"] != 3.0 {
		t.Errorf("saved %v", saved)
	}
	call(h.updatePlayout, id, fmt.Sprintf(`{%s}`, list))
	call(h.updatePlayout, id, `{"mode":null,"height":1080,"audio_lang":"eng"}`)
	view := call(h.getPlayout, id, "")
	ch := view["channel"].(map[string]any)
	if ch["encoding"] != "copy" || ch["duration_ms"] != float64(61500) || len(view["items"].([]any)) != 3 {
		t.Fatalf("the saved channel: %v", ch)
	}
	if it := view["items"].([]any)[2].(map[string]any)["check"]; fmt.Sprint(it.(map[string]any)["reasons"]) != "[other_server]" {
		t.Fatalf("an existing channel does not say why a title is left out: %v", it)
	}
}

// TestPlayoutSetsAreChecked: a category with nothing in it is no title that
// plays; an adult one is refused for a channel that is in none, when it is made
// and when it is saved; and a page loaded before somebody else saved saves
// nothing.
func TestPlayoutSetsAreChecked(t *testing.T) {
	ctx, st := epgTestStore(t)
	h := testHandler(t)
	h.st, h.set, h.play = st, settings.New(st), playout.New(st, nil, nil)
	tag := fmt.Sprint("ps-", time.Now().UnixNano()%1e9)
	category := func(name string, adult bool, kind string) (id int) {
		t.Helper()
		if err := st.Pool().QueryRow(ctx, `INSERT INTO categories (name, category_type, is_adult) VALUES ($1, $2, $3) RETURNING id`, tag+name, kind, adult).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	empty, adult, late, live := category("e", false, "vod"), category("a", true, "vod"), category("l", false, "vod"), category("c", true, "live")
	t.Cleanup(func() {
		_, _ = st.Pool().Exec(ctx, `DELETE FROM streams WHERE name LIKE $1`, tag+"%")
		_, _ = st.Pool().Exec(ctx, `DELETE FROM categories WHERE name LIKE $1`, tag+"%")
	})
	call := func(do http.HandlerFunc, id int64, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/admin/playout", strings.NewReader(body))
		r.SetPathValue("id", fmt.Sprint(id))
		w := httptest.NewRecorder()
		do(w, r)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	set := func(id int) string {
		return fmt.Sprintf(`"items":[{"set":{"kind":"category","category_id":%d}}]`, id)
	}
	_, out := call(h.checkPlayout, 0, fmt.Sprintf(`{%s}`, set(empty)))
	it := out["items"].([]any)[0].(map[string]any)
	if c := it["check"].(map[string]any); c["status"] != "skip" || fmt.Sprint(c["reasons"]) != "[no_titles]" || it["titles"] != 0.0 {
		t.Errorf("an empty category: %v", it)
	}
	if code, _ := call(h.createPlayout, 0, fmt.Sprintf(`{"name":"%s no",%s}`, tag, set(adult))); code != http.StatusConflict {
		t.Errorf("an adult category in a new channel: %d", code)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM streams WHERE name = $1`, tag+" no").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d channels left, %v", n, err)
	}
	if code, out := call(h.createPlayout, 0, fmt.Sprintf(`{"name":"%s adult","category_ids":[%d],%s}`, tag, live, set(adult))); code != http.StatusCreated {
		t.Errorf("in an adult channel: %d %v", code, out)
	}
	code, out := call(h.createPlayout, 0, fmt.Sprintf(`{"name":"%s",%s}`, tag, set(late)))
	if code != http.StatusCreated {
		t.Fatalf("%d %v", code, out)
	}
	id := int64(out["stream_id"].(float64))
	if code, _ := call(h.updatePlayout, id, fmt.Sprintf(`{%s}`, set(adult))); code != http.StatusConflict {
		t.Errorf("an adult category in a saved channel: %d", code)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE categories SET is_adult = true WHERE id = $1`, late); err != nil {
		t.Fatal(err)
	}
	if code, out := call(h.updatePlayout, id, fmt.Sprintf(`{%s}`, set(late))); code/100 != 2 { // one the channel has already
		t.Errorf("one that became adult later: %d %v", code, out)
	}
	_, view := call(h.getPlayout, id, "")
	edits := view["channel"].(map[string]any)["edits"].(float64)
	body := fmt.Sprintf(`{"edits":%v,%s}`, edits, set(late))
	if code, out := call(h.updatePlayout, id, body); code/100 != 2 {
		t.Errorf("the first editor: %d %v", code, out)
	}
	if code, _ := call(h.updatePlayout, id, body); code != http.StatusConflict {
		t.Errorf("the second editor: %d", code)
	}
}

// TestPlayoutChannelNames: a custom channel has only a name to give, so any
// name makes a channel: one used before, and one without Latin letters.
func TestPlayoutChannelNames(t *testing.T) {
	ctx, st := epgTestStore(t)
	h := testHandler(t)
	h.st, h.set, h.play = st, settings.New(st), playout.New(st, nil, nil)
	var ids []int64
	t.Cleanup(func() { _, _ = st.Pool().Exec(ctx, `DELETE FROM streams WHERE id = ANY($1)`, ids) })
	for _, c := range [][2]string{{"Names Test", "247-names-test"}, {"Names Test", "247-names-test-2"}, {"Кино", "247-channel"}, {"Новости", "247-channel-2"}} {
		w := httptest.NewRecorder()
		h.createPlayout(w, httptest.NewRequest("POST", "/api/admin/playout", strings.NewReader(fmt.Sprintf(`{"name":%q,"items":[]}`, c[0]))))
		var out struct {
			ID   int64  `json:"stream_id"`
			Slug string `json:"stream_slug"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 201 {
			t.Fatalf("%s: %d %s", c[0], w.Code, w.Body)
		}
		ids = append(ids, out.ID)
		if out.Slug != c[1] {
			t.Errorf("%s: %s, want %s", c[0], out.Slug, c[1])
		}
	}
}

// TestPlayoutTooManyItems: a list that is too long is refused, not cut.
func TestPlayoutTooManyItems(t *testing.T) {
	h := testHandler(t)
	items := make([]playoutItemIn, maxPlayoutItems+1)
	for i := range items {
		id := int64(i + 1)
		items[i].FileID = &id
	}
	if out, err := h.expandItems(httptest.NewRequest("POST", "/", nil), items); err != errPlayoutItems {
		t.Errorf("%d entries kept, %v", len(out), err)
	}
}

// TestPlayoutChannelBouquetGone: a bouquet deleted while the page was open
// refuses the channel, and none is left behind.
func TestPlayoutChannelBouquetGone(t *testing.T) {
	ctx, st := epgTestStore(t)
	h := testHandler(t)
	h.st, h.set, h.play = st, settings.New(st), playout.New(st, nil, nil)
	w := httptest.NewRecorder()
	h.createPlayout(w, httptest.NewRequest("POST", "/api/admin/playout", strings.NewReader(`{"name":"Bouquet Gone","bouquet_ids":[2000000000],"items":[]}`)))
	tag, err := st.Pool().Exec(ctx, `DELETE FROM streams WHERE name = 'Bouquet Gone'`)
	if err != nil {
		t.Fatal(err)
	}
	if w.Code/100 != 4 || tag.RowsAffected() != 0 {
		t.Fatalf("%d %s, %d channels left", w.Code, w.Body, tag.RowsAffected())
	}
}

// TestEPGSourcePriority: IPTV OS EPG comes after the operator's own sources
// unless a priority is given.
func TestEPGSourcePriority(t *testing.T) {
	ctx, st := epgTestStore(t)
	h := testHandler(t)
	h.st, h.epg = st, epg.New(st, h.log)
	clean := func() { _, _ = st.Pool().Exec(ctx, `DELETE FROM epg_sources WHERE name LIKE 'prio test%'`) }
	clean()
	defer clean()
	for body, want := range map[string]int{
		`{"name":"prio test own","url":"http://127.0.0.1:1/g.xml","enabled":false}`:            100,
		`{"name":"prio test os","url":"iptvos-epg:de","enabled":false}`:                        200,
		`{"name":"prio test os first","url":"iptvos-epg:fr","enabled":false,"priority":10}`:    10,
		`{"name":"prio test own 0","url":"http://127.0.0.1:1/g","enabled":false,"priority":0}`: 0,
	} {
		w := httptest.NewRecorder()
		h.createEPGSource(w, httptest.NewRequest("POST", "/api/admin/epg/sources", strings.NewReader(body)))
		var s store.EPGSource
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || s.Priority != want {
			t.Errorf("%s: priority %d (%d %s), want %d", body, s.Priority, w.Code, w.Body, want)
		}
	}
}
