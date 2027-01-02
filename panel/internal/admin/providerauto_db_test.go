package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func (r *vodRig) post(t *testing.T, handler http.HandlerFunc, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req = req.WithContext(adminauth.WithPrincipal(r.ctx, &adminauth.Principal{Role: "owner", APIKey: true}))
	req.SetPathValue("id", strconv.FormatInt(r.provider.ID, 10))
	rr := httptest.NewRecorder()
	handler(rr, req)
	return rr
}

// run reloads the playlist and runs the additions.
func (r *vodRig) run(approve bool) *store.ProviderAutoResult {
	r.t.Helper()
	r.reload()
	p, err := r.st.ProviderByID(r.ctx, r.provider.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	res, err := r.autoAdd(r.ctx, p, approve)
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

// TestProviderAutoAdd: a new channel, film and episode go where the group's
// imported ones are now; what was left out, deleted or is in a group nobody
// imported does not come; more than the limit waits for an answer.
func TestProviderAutoAdd(t *testing.T) {
	r := newVODRig(t)
	live := func(n int) string {
		return fmt.Sprintf("DE | News $T ; Demo News %d ; http://one.example/live/u/p/$T%d.ts", n, n)
	}
	films, series := "DE | Films $T", "DE | Series $T"
	list := []string{live(1), live(2), live(3),
		films + " ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T11.mkv",
		series + " ; North Pier S01 E01 ; http://one.example/series/u/p/$T21.mkv",
		"DE | Other $T ; Demo Other 1 ; http://one.example/live/u/p/$T31.ts"}
	r.list(list...)
	r.reload()
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)
	// two of the three channels were imported, into a category renamed since, with catch-up
	var cat int
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO categories (name, category_type) VALUES ('My news ' || $1, 'live') RETURNING id`, r.tag).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, category_id, provider_id, archive_days, name_sync)
		SELECT 'Demo News ' || n, 'auto-' || $1 || n, 'http://one.example/live/u/p/' || $1 || n || '.ts', 'live', $2, $3, 3, true FROM generate_series(1, 2) n`, r.tag, cat, r.provider.ID); err != nil {
		t.Fatal(err)
	}

	if rr := r.post(t, r.updateProvider, `{"auto_add": true, "auto_add_limit": 3, "auto_add_mode": "live"}`); rr.Code != http.StatusOK {
		t.Fatalf("turning it on: %d %s", rr.Code, rr.Body)
	}
	channels := `SELECT s.name || ' | ' || c.name || ' ' || s.archive_days || ' ' || s.name_sync FROM streams s JOIN categories c ON c.id = s.category_id
		WHERE s.source_url LIKE '%' || $1 || '%' ORDER BY s.name`
	before := "Demo News 1 | My news $T 3 true\nDemo News 2 | My news $T 3 true"
	if res := r.run(false); res.Channels+res.Movies+res.Episodes+res.Waiting != 0 {
		t.Fatalf("nothing is new: %+v", res)
	}
	r.want("left out in the import", r.q(channels), before)

	list = append(list, live(4),
		films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T12.mkv",
		series+" ; North Pier S01 E02 ; http://one.example/series/u/p/$T22.mkv",
		"DE | Other $T ; Demo Other 2 ; http://one.example/live/u/p/$T32.ts",
		"DE | Brand New $T ; Demo New 1 ; http://one.example/live/u/p/$T41.ts")
	r.list(list...)
	res := r.run(false)
	if res.Channels != 1 || res.Movies != 1 || res.Episodes != 1 || res.Waiting != 0 || len(res.Names) != 3 {
		t.Fatalf("one of each: %+v", res)
	}
	if len(res.NewGroups) != 1 || res.NewGroups[0].Count != 1 || !strings.HasPrefix(res.NewGroups[0].Name, "DE | Brand New") {
		t.Fatalf("new groups: %+v", res.NewGroups)
	}
	after := before + "\nDemo News 4 | My news $T 3 true"
	r.want("the new channel", r.q(channels), after)
	r.want("its mode", r.q(`SELECT name || ' ' || COALESCE(engine_options->>'keep_running', 'false') FROM streams WHERE source_url LIKE '%' || $1 || '%' ORDER BY name`),
		"Demo News 1 false\nDemo News 2 false\nDemo News 4 true")
	r.want("the library", r.q(rigFiles), `Harbour Lights http://one.example/movie/u/p/$T12.mkv
		North Pier 1x1 http://one.example/series/u/p/$T21.mkv
		North Pier 1x2 http://one.example/series/u/p/$T22.mkv
		Quiet Valley http://one.example/movie/u/p/$T11.mkv`)
	r.want("one category each", r.q(`SELECT name || ' ' || category_type FROM categories WHERE name LIKE '%' || $1 ORDER BY name`),
		"DE | Films $T vod\nDE | Series $T series\nMy news $T live")

	// deleted: it stays away, also under new credentials
	if _, err := r.pool.Exec(r.ctx, `DELETE FROM streams WHERE name = 'Demo News 4' AND source_url LIKE '%' || $1 || '%'`, r.tag); err != nil {
		t.Fatal(err)
	}
	for i := range list {
		list[i] = strings.Replace(list[i], "/u/p/", "/u2/p2/", 1)
	}
	r.list(list...)
	if res := r.run(false); res.Channels+res.Movies+res.Episodes+res.Waiting != 0 || len(res.NewGroups) != 1 {
		t.Fatalf("new credentials: %+v", res)
	}
	if got := r.q(channels); strings.Contains(got, "News 4") {
		t.Fatalf("the deleted channel is back:\n%s", got)
	}

	// more than the limit: asked, twice the same; "leave out" keeps them out
	many := append([]string(nil), list...)
	for n := 5; n <= 8; n++ {
		many = append(many, live(n))
	}
	r.list(many...)
	for range 2 {
		if res := r.run(false); res.Waiting != 4 || res.Channels != 0 || len(res.Names) != 4 {
			t.Fatalf("over the limit: %+v", res)
		}
	}
	if rr := r.post(t, r.skipAutoAdd, ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"waiting":0`) {
		t.Fatalf("leave out: %d %s", rr.Code, rr.Body)
	}
	if res := r.run(false); res.Waiting != 0 || res.Channels != 0 {
		t.Fatalf("left out: %+v", res)
	}
	for n := 15; n <= 18; n++ {
		many = append(many, live(n))
	}
	r.list(many...)
	if res := r.run(true); res.Waiting != 4 || res.Channels != 0 {
		t.Fatalf("a yes to nothing that was shown: %+v", res)
	}
	if res := r.run(true); res.Channels != 4 || res.Waiting != 0 {
		t.Fatalf("approved: %+v", res)
	}

	// the category is gone: the group has no place, nothing is made up
	if _, err := r.pool.Exec(r.ctx, `UPDATE streams SET category_id = NULL WHERE provider_id = $1`, r.provider.ID); err != nil {
		t.Fatal(err)
	}
	r.list(append(many, live(20))...)
	if res := r.run(false); res.Channels != 0 {
		t.Fatalf("no category: %+v", res)
	}
	// a failed download is told, and a cancelled run changes nothing
	p, _ := r.st.ProviderByID(r.ctx, r.provider.ID)
	r.playlist.Store("#EXTM3U\n")
	r.prov.Forget(p.ID)
	if _, err := r.autoAdd(r.ctx, p, false); err == nil {
		t.Fatal("an empty playlist is an error")
	}
	if p, _ = r.st.ProviderByID(r.ctx, r.provider.ID); p.AutoAddResult.Error == "" || len(p.AutoAddResult.NewGroups) == 0 {
		t.Fatalf("result: %+v", p.AutoAddResult)
	}
	gone, cancel := context.WithCancel(r.ctx)
	cancel()
	if _, err := r.autoAdd(gone, p, false); err == nil {
		t.Fatal("cancelled")
	}
}

func TestAutoAddDue(t *testing.T) {
	now := time.Now()
	at := func(d time.Duration, e string) *store.ProviderAutoResult {
		return &store.ProviderAutoResult{At: now.Add(-d), Error: e}
	}
	for i, c := range []struct {
		p    store.Provider
		want bool
	}{
		{store.Provider{Enabled: true}, false},
		{store.Provider{AutoAdd: true}, false},
		{store.Provider{Enabled: true, AutoAdd: true}, true},
		{store.Provider{Enabled: true, AutoAdd: true, AutoAddResult: at(23*time.Hour, "")}, false},
		{store.Provider{Enabled: true, AutoAdd: true, AutoAddResult: at(25*time.Hour, "")}, true},
		{store.Provider{Enabled: true, AutoAdd: true, AutoAddResult: at(30*time.Minute, "x")}, false},
		{store.Provider{Enabled: true, AutoAdd: true, AutoAddResult: at(2*time.Hour, "x")}, true},
	} {
		if got := autoAddDue(&c.p, now); got != c.want {
			t.Errorf("%d: %v", i, got)
		}
	}
}

// autoRig: a playlist group with the channels "Demo One HD" and "Demo Two" imported, the additions on.
func autoRig(t *testing.T, limit int, more ...string) (r *vodRig, live func(name string) string, list []string) {
	r = newVODRig(t)
	live = func(n string) string {
		return "DE | News $T ; Demo " + n + " ; http://one.example/live/u/p/$T" + strings.ReplaceAll(n, " ", "") + ".ts"
	}
	list = append([]string{live("One HD"), live("Two")}, more...)
	r.list(list...)
	r.reload()
	var cat int
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO categories (name, category_type) VALUES ('My ' || $1, 'live') RETURNING id`, r.tag).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, category_id, provider_id)
		SELECT 'Demo ' || n, 'autorig-' || lower($1 || replace(n, ' ', '')), 'http://one.example/live/u/p/' || $1 || replace(n, ' ', '') || '.ts', 'live', $2, $3
		FROM unnest(ARRAY['One HD', 'Two']) n`, r.tag, cat, r.provider.ID); err != nil {
		t.Fatal(err)
	}
	if rr := r.post(t, r.updateProvider, fmt.Sprintf(`{"auto_add": true, "auto_add_limit": %d}`, limit)); rr.Code != http.StatusOK {
		t.Fatal(rr.Body)
	}
	r.run(false)
	return r, live, list
}

// A provider that sends a short list for a day does not bring back what was left out.
func TestProviderAutoAddShortList(t *testing.T) {
	more := []string{"DE | News $T ; Demo Left Out ; http://one.example/live/u/p/$Tleft.ts"}
	for n := range 12000 {
		more = append(more, fmt.Sprintf("DE | Other $T ; Demo Other %d ; http://one.example/live/u/p/$T9%d.ts", n, n))
	}
	r, _, full := autoRig(t, 200, more...)
	r.list(full[:2]...)
	r.run(false)
	r.list(full...)
	if res := r.run(false); res.Channels != 0 || res.Waiting != 0 {
		t.Errorf("left out on purpose: %+v", res)
	}
}

// Another quality of a channel that is there is told, not added; an answer is about the entries shown.
func TestProviderAutoAddAnswer(t *testing.T) {
	r, live, list := autoRig(t, 2)
	list = append(list, live("One FHD"), live("One 4K"))
	r.list(list...)
	if res := r.run(false); res.Similar != 2 || res.Channels != 0 {
		t.Errorf("other qualities: %+v", res)
	}
	for i, names := range [][]string{{"Red", "Green", "Blue", "Black"}, {"Pink", "Cyan", "Grey", "White"}} {
		for _, n := range names[:3] {
			list = append(list, live(n))
		}
		r.list(list...)
		if res := r.run(false); res.Waiting != 3 {
			t.Fatalf("%v wait: %+v", names[:3], res)
		}
		list = append(list, live(names[3]))
		r.list(list...)
		if i == 0 {
			r.prov.Forget(r.provider.ID)
			r.post(t, r.skipAutoAdd, "")
		} else if res := r.run(true); res.Channels != 3 {
			t.Errorf("add all 3: %+v", res)
		}
		if res := r.run(false); res.Channels != 1 || res.Names[0] != "Demo "+names[3] {
			t.Errorf("%s came after the question: %+v", names[3], res)
		}
	}
}

// A run that starts in the middle of a manual import does not add what the import leaves out.
func TestProviderAutoAddDuringImport(t *testing.T) {
	r, live, list := autoRig(t, 200)
	r.list(append(list, live("Red"), live("Blue"))...)
	r.reload()
	tx, err := r.pool.Begin(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(r.ctx, `LOCK TABLE streams IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	g := "DE | News " + r.tag
	body := fmt.Sprintf(`{"provider_id":%d,"mapping":[{"name":%q,"type":"live","target_name":%q}],"exclude":["http://one.example/live/u/p/%sBlue.ts"]}`, r.provider.ID, g, g, r.tag)
	manual, auto := make(chan *httptest.ResponseRecorder, 1), make(chan *store.ProviderAutoResult, 1)
	go func() { manual <- r.post(t, r.importRun, body) }()
	time.Sleep(400 * time.Millisecond)
	go func() {
		p, _ := r.st.ProviderByID(r.ctx, r.provider.ID)
		res, _ := r.autoAdd(r.ctx, p, false)
		auto <- res
	}()
	time.Sleep(400 * time.Millisecond)
	_ = tx.Rollback(r.ctx)
	if rr := <-manual; rr.Code != http.StatusOK {
		t.Errorf("import: %d %s", rr.Code, rr.Body)
	}
	if res := <-auto; res == nil || res.Channels != 0 {
		t.Errorf("run: %+v", res)
	}
	r.want("channels", r.q(`SELECT name FROM streams WHERE source_url LIKE '%' || $1 || '%' ORDER BY name`), "Demo One HD\nDemo Red\nDemo Two")
}
