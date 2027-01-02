package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles/ostest"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestTitleSubtitles: the connection to the subtitle service (a stand-in), who
// may do what, searching, taking, uploading and deleting a title's
// subtitles, a whole season, and what the panel takes by itself within its
// budget. No secret comes back, and a file that is no subtitle is refused
// with the reason.
func TestTitleSubtitles(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	pool := h.st.Pool()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	h.cfg.SessionTTL = time.Hour
	if h.guard, err = adminauth.New(h.cfg, h.st, c, h.b, h.log, nil); err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	fake, _ := ostest.New(t)
	svc := subtitles.New(h.st, box, h.log, lastuse.New(h.st), "2.1.0")
	svc.SetClient(fake.Client)
	logins := func() int { fake.Lock(); defer fake.Unlock(); return fake.Logins }
	downloads := func() int { fake.Lock(); defer fake.Unlock(); return len(fake.Downloads) }
	changes := 0
	svc.OnChange(func() { changes++ })
	h.SetSubtitles(svc, func(int64, int64) string { return "" })
	mux := http.NewServeMux()
	h.registerSubtitles(mux)
	for _, k := range []string{"opensubtitles", "opensubtitles_state", "opensubtitles_seen", "last_use_opensubtitles"} {
		_ = h.st.SetSetting(ctx, k, "")
	}
	for _, tbl := range []string{"subtitle_wants", "subtitle_downloads", "subtitle_links"} {
		if _, err := pool.Exec(ctx, `DELETE FROM `+tbl); err != nil {
			t.Fatal(err)
		}
	}

	sfx := words.Digits(8)
	tmdb, _ := strconv.Atoi("7" + sfx[:6])
	lib := func(kind string) int {
		name, remote := "Subtitles "+kind+" "+sfx, "remote"
		l, err := h.st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &remote})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.st.DeleteLibrary(ctx, l.ID) })
		return l.ID
	}
	films, shows := lib("movie"), lib("series")
	film := store.RemoteTitle{Key: "sub:film:" + sfx, Title: "A Film " + sfx, TMDB: tmdb, URL: "http://files.test/" + sfx + ".mkv"}
	plain := store.RemoteTitle{Key: "sub:plain:" + sfx, Title: "No Ids " + sfx, URL: "http://files.test/" + sfx + "-b.mkv"}
	res, err := h.st.UpsertRemoteTitles(ctx, films, []store.RemoteTitle{film, plain})
	if err != nil {
		t.Fatal(err)
	}
	filmID, plainID := res.ItemIDs[film.Ref()], res.ItemIDs[plain.Ref()]
	show := store.RemoteTitle{Key: "sub:show:" + sfx, Title: "A Show " + sfx, TMDB: tmdb + 1, Episodes: []store.RemoteEpisode{
		{Season: 1, Episode: 1, URL: "http://files.test/" + sfx + "-1.mkv"}, {Season: 1, Episode: 2, URL: "http://files.test/" + sfx + "-2.mkv"}}}
	if res, err = h.st.UpsertRemoteTitles(ctx, shows, []store.RemoteTitle{show}); err != nil {
		t.Fatal(err)
	}
	showID := res.ItemIDs[show.Ref()]
	eps, _ := h.st.ItemEpisodes(ctx, showID)
	if len(eps) != 2 {
		t.Fatalf("%+v", eps)
	}
	const srt = "1\n00:00:01,000 --> 00:00:02,000\n<i>Hello</i> <script>x</script>\n"
	fake.Lock()
	fake.Subs = []ostest.Sub{
		{FileID: 101, TMDB: tmdb, Language: "en", Release: "A.Film.1080p", Name: "a.srt", Downloads: 50, Body: srt},
		{FileID: 102, TMDB: tmdb, Language: "de", Downloads: 5, Hearing: true, Body: srt},
		{FileID: 103, TMDB: tmdb, Language: "tr", Downloads: 900, Machine: true, Body: srt},
		{FileID: 104, TMDB: tmdb, Language: "fr", Downloads: 3, Body: "PK\x03\x04 not a subtitle"},
		{FileID: 201, ParentTMDB: tmdb + 1, Season: 1, Episode: 1, Language: "en", Body: srt},
	}
	fake.Unlock()

	session := func(name, role string, perms map[string]string) string {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		tok := name + sfx
		if err := c.KVSet(ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	who := map[string]string{
		"admin": session("sadmin", "admin", nil), "viewer": session("sviewer", "viewer", nil),
		"vod":      session("svod", "staff", map[string]string{"vod": "write"}),
		"vodread":  session("svodr", "staff", map[string]string{"vod": "read"}),
		"support":  session("ssup", "staff", map[string]string{"support": "write", "settings": "read"}),
		"reseller": session("sres", "reseller", nil), // never
	}
	call := func(as, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: who[as]})
		r.Header.Set("X-Requested-With", "iptvos")
		if strings.HasPrefix(body, "{") {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	id := strconv.FormatInt(filmID, 10)
	base := "/api/admin/titles/" + id + "/subtitles"

	// rights: the connection is the settings', a title's subtitles the library's; the read-only role changes nothing
	for _, x := range []struct {
		method, path, body string
		may                []string
	}{
		{"PUT", "/api/admin/integrations/opensubtitles", `{"languages":["en"]}`, []string{"admin"}},
		{"POST", "/api/admin/integrations/opensubtitles/test", ``, []string{"admin"}},
		{"GET", "/api/admin/integrations/opensubtitles", ``, []string{"admin", "viewer", "support"}},
		{"GET", base, ``, []string{"admin", "viewer", "vod", "vodread"}},
		{"POST", base + "/search", `{"lang":"en"}`, []string{"admin", "vod"}},
		{"POST", base + "/take", `{"file_id":1}`, []string{"admin", "vod"}},
		{"POST", base + "/upload?language=en", srt, []string{"admin", "vod"}},
		{"POST", "/api/admin/titles/" + strconv.FormatInt(showID, 10) + "/subtitles/season", `{"season":9}`, []string{"admin", "vod"}},
		{"DELETE", base + "/999999999", ``, []string{"admin", "vod"}},
	} {
		for as := range who {
			w := call(as, x.method, x.path, x.body)
			may := false
			for _, m := range x.may {
				may = may || m == as
			}
			if got := w.Code != http.StatusForbidden; got != may {
				t.Errorf("%s %s as %s: %d %s", x.method, x.path, as, w.Code, w.Body)
			}
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM title_subtitles WHERE item_id = $1`, filmID); err != nil { // the uploads above
		t.Fatal(err)
	}

	// not set up: searching says so; nothing was asked of the service
	if w := call("vod", "POST", base+"/search", `{"lang":"en"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "OpenSubtitles") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// a wrong password is refused and nothing is stored
	put := func(body string) *httptest.ResponseRecorder {
		return call("admin", "PUT", "/api/admin/integrations/opensubtitles", body)
	}
	if w := put(`{"api_key":"` + fake.Key + `","username":"operator","password":"wrong","languages":["en"]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := put(`{"api_key":"` + strings.Repeat("z", 32) + `","username":"operator","password":"` + fake.Pass + `","languages":["en"]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("a key the service does not know: %d %s", w.Code, w.Body)
	}
	if svc.Configured(ctx) {
		t.Fatal("stored although refused")
	}
	if w := put(`{"languages":["xx"]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w := put(`{"api_key":"` + fake.Key + `","username":"operator","password":"` + fake.Pass + `","languages":["en","de","en"]}`)
	var view subtitles.View
	if json.Unmarshal(w.Body.Bytes(), &view); w.Code != http.StatusOK || !view.Configured || view.Limit != 20 || len(view.Languages) != 2 || view.AutoBudget != 10 || view.KeptByHand != 5 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	raw, _ := h.st.Setting(ctx, "opensubtitles", "")
	state, _ := h.st.Setting(ctx, "opensubtitles_state", "")
	for _, secret := range []string{fake.Key, fake.Pass, "tok-"} {
		if strings.Contains(w.Body.String(), secret) || strings.Contains(raw+state, secret) {
			t.Fatalf("%q is readable", secret)
		}
	}
	// the settings alone keep key and password
	if w := put(`{"username":"operator","languages":["en","de"],"budget":1,"reserve":2}`); w.Code != http.StatusOK || logins() != 2 {
		t.Fatalf("%d %s, %d sign-ins", w.Code, w.Body, logins())
	}
	if w := call("admin", "POST", "/api/admin/integrations/opensubtitles/test", ``); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"remaining":20`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	// search, take, and the same file is not asked for twice
	var found struct{ Items []opensubtitles.Hit }
	if w = call("vod", "POST", base+"/search", `{"lang":"en"}`); json.Unmarshal(w.Body.Bytes(), &found) != nil || len(found.Items) != 1 || found.Items[0].FileID != 101 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = call("vod", "POST", base+"/take", `{"file_id":102}`); w.Code != http.StatusConflict { // not of this search
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for range 2 {
		if w = call("vod", "POST", base+"/take", `{"file_id":101}`); w.Code != http.StatusCreated {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if downloads() != 1 || changes != 3 { // the two uploads of the rights above, and this one
		t.Fatalf("%d downloads, %d changes", downloads(), changes)
	}
	_, _, lang, _, vtt, err := svc.VTT(ctx, mustSub(t, svc, filmID, "en").ID)
	if err != nil || lang != "en" || string(vtt) != "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<i>Hello</i> &lt;script&gt;x&lt;/script&gt;\n" {
		t.Fatalf("%q %v", vtt, err)
	}
	var got struct {
		Items     []subtitles.Subtitle
		Info      subtitles.Info
		Remaining int
	}
	if w = call("viewer", "GET", base, ``); json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Items) != 1 || got.Items[0].Release != "A.Film.1080p" ||
		got.Items[0].By != "svod"+sfx || got.Info.Delivery != "external" || got.Remaining != 19 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// a broken file is refused with the reason, a title without ids cannot be searched
	call("vod", "POST", base+"/search", `{"lang":"fr"}`)
	if w = call("vod", "POST", base+"/take", `{"file_id":104}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "an archive") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = call("vod", "POST", "/api/admin/titles/"+strconv.FormatInt(plainID, 10)+"/subtitles/search", `{"lang":"en"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// machine translations only when asked
	if w = call("vod", "POST", base+"/search", `{"lang":"tr"}`); !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("%s", w.Body)
	}
	if w = call("vod", "POST", base+"/search", `{"lang":"tr","machine":true}`); !strings.Contains(w.Body.String(), `"machine":true`) {
		t.Fatalf("%s", w.Body)
	}

	// uploads: what is no subtitle is refused; a good one replaces the language's
	for body, want := range map[string]string{"<!DOCTYPE html><html>": "not a subtitle file", "Rar!\x1a\x07\x00": "an archive", "just words": "No subtitles can be read",
		"1\n00:00:01,000 --> 00:00:02,000\nx\x00\n": "No subtitles can be read"} {
		if w = call("vod", "POST", base+"/upload?language=en&name=x.srt", body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%q: %d %s", body, w.Code, w.Body)
		}
	}
	if w = call("vod", "POST", base+"/upload?language=en", strings.Repeat("a", 1<<20+1)); w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "1 MB") {
		t.Fatalf("%d", w.Code)
	}
	if w = call("vod", "POST", base+"/upload?language=zz", srt); w.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = call("vod", "POST", "/api/admin/titles/"+strconv.FormatInt(showID, 10)+"/subtitles/upload?language=en", srt); w.Code != http.StatusBadRequest { // a series has none itself
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = call("vod", "POST", base+"/upload?language=en&forced=1&name=Mine.en.srt", "WEBVTT\n\n00:01.000 --> 00:02.000\nMine\n"); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// a forced one (only what is foreign in the film) stands beside the language's whole text
	list, _ := svc.List(ctx, filmID)
	if len(list) != 2 || list[0].Forced || list[0].Source != "opensubtitles" || !list[1].Forced {
		t.Fatalf("%+v", list)
	}
	mine := list[1]
	if mine.Source != "upload" || mine.Name != "Mine.en.srt" {
		t.Fatalf("%+v", mine)
	}
	// a whole one replaces the whole one
	if w = call("vod", "POST", base+"/upload?language=en&name=Whole.srt", srt); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if list, _ = svc.List(ctx, filmID); len(list) != 2 || list[0].Source != "upload" || list[0].Name != "Whole.srt" || list[0].Size == 0 {
		t.Fatalf("%+v", list)
	}
	if w = call("vod", "DELETE", base+"/"+strconv.FormatInt(list[0].ID, 10), ``); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = call("vod", "DELETE", "/api/admin/titles/"+strconv.FormatInt(plainID, 10)+"/subtitles/"+strconv.FormatInt(mine.ID, 10), ``); w.Code != http.StatusNotFound { // another title's
		t.Fatalf("%d", w.Code)
	}
	if w = call("vod", "DELETE", base+"/"+strconv.FormatInt(mine.ID, 10), ``); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	// a season: what lacks the wanted languages is queued and taken; an episode without a hit waits a day
	if w = call("vod", "POST", "/api/admin/titles/"+strconv.FormatInt(showID, 10)+"/subtitles/season", `{"season":1,"languages":["en"]}`); !strings.Contains(w.Body.String(), `"queued":2`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	before := downloads()
	if err := svc.Round(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := svc.List(ctx, showID); len(list) != 1 || list[0].EpisodeID != eps[0].ID || list[0].Auto || downloads() != before+1 {
		t.Fatalf("%+v", list)
	}
	wants, _ := svc.Wants(ctx, showID)
	if len(wants) != 1 || wants[0].EpisodeID != eps[1].ID || wants[0].Tries != 1 || time.Until(wants[0].NextAt) < 23*time.Hour {
		t.Fatalf("%+v", wants)
	}
	if err := svc.Round(ctx); err != nil || false {
		t.Fatal(err)
	}
	if again, _ := svc.Wants(ctx, showID); again[0].Tries != 1 { // not asked again before its time
		t.Fatalf("%+v", again)
	}
	var audits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'titles.subtitles_take' AND target_id = $1`, strconv.FormatInt(showID, 10)).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("%d audit entries %v", audits, err)
	}

	// by itself: only for files on the stream servers, only the languages they lack, within the budget of a day
	own := func(item int64, media string) {
		var ev int64
		if err := pool.QueryRow(ctx, `INSERT INTO engine_vod_files (kind, library_id, name, state, item_id, ready_at, media, file_id)
			VALUES ('movie', $1, 'x.mkv', 'ready', $2, now() + interval '1 second', $3, $4) RETURNING id`, films, item, media, "f"+strconv.FormatInt(item, 10)+sfx).Scan(&ev); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url) VALUES ($1, 'x.mkv', 1, 0, $2)`, item, "engine://"+strconv.FormatInt(ev, 10)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM engine_vod_files WHERE id = $1`, ev) })
	}
	if w := put(`{"username":"operator","languages":["de","en"],"auto":true,"libraries":[` + strconv.Itoa(films) + `],"budget":1,"reserve":2}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	own(filmID, `{"subs":[{"codec":"srt","lang":"deu"}]}`)
	// ready only a moment ago: its tracks may not be known yet
	if err := svc.Round(ctx); err != nil {
		t.Fatal(err)
	}
	if wants, _ = svc.Wants(ctx, filmID); len(wants) != 0 {
		t.Fatalf("%+v", wants)
	}
	if _, err := pool.Exec(ctx, `UPDATE engine_vod_files SET ready_at = now() - interval '3 minutes' WHERE item_id = $1`, filmID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE subtitle_wants SET next_at = now() + interval '1 day'`); err != nil { // the episode's turn is tomorrow
		t.Fatal(err)
	}
	if err := h.st.SetSetting(ctx, "opensubtitles_seen", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)); err != nil { // as if turned on an hour ago
		t.Fatal(err)
	}
	raw, _ = h.st.Setting(ctx, "opensubtitles", "")
	var cfg map[string]any
	json.Unmarshal([]byte(raw), &cfg)
	cfg["auto_since"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	b, _ := json.Marshal(cfg)
	_ = h.st.SetSetting(ctx, "opensubtitles", string(b))
	before = downloads()
	if err := svc.Round(ctx); err != nil {
		t.Fatal(err)
	}
	en := mustSub(t, svc, filmID, "en") // German is in the file; English came
	if !en.Auto || en.By != "" || downloads() != before+1 {
		t.Fatalf("%+v, %d downloads", en, downloads()-before)
	}
	// the day's budget of 1 is used: the next title waits, also with hits
	if _, err := pool.Exec(ctx, `INSERT INTO subtitle_wants (item_id, episode_id, lang) VALUES ($1, 0, 'de')`, filmID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE engine_vod_files SET media = '{}' WHERE item_id = $1`, filmID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Round(ctx); err != nil || downloads() != before+1 {
		t.Fatalf("%v, %d downloads", err, downloads()-before)
	}
	// by hand it still goes, and the limit of the account ends both
	call("vod", "POST", base+"/search", `{"lang":"de"}`)
	if w = call("vod", "POST", base+"/take", `{"file_id":102}`); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	fake.Lock()
	fake.Used = fake.Allowed
	fake.Unlock()
	if _, err := pool.Exec(ctx, `DELETE FROM title_subtitles WHERE item_id = $1 AND lang = 'en'`, filmID); err != nil {
		t.Fatal(err)
	}
	call("vod", "POST", base+"/search", `{"lang":"en"}`)
	if w = call("vod", "POST", base+"/take", `{"file_id":101}`); w.Code != http.StatusTooManyRequests {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if v, _ := svc.View(ctx); v.Remaining != 0 || v.ResetAt == nil {
		t.Fatalf("%+v", v)
	}
	// the account's password changed at the service: asked once, then not again until it is saved anew
	fake.Lock()
	fake.Pass, fake.Expire = "another", true
	fake.Unlock()
	signIns := logins()
	for range 3 {
		if w = call("vod", "POST", base+"/search", `{"lang":"en"}`); w.Code != http.StatusBadRequest {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if logins() != signIns+1 {
		t.Fatalf("%d sign-ins with a refused password", logins()-signIns)
	}
	// removing the connection forgets it; the subtitles stay
	if w := put(`{"remove":true}`); w.Code != http.StatusOK || svc.Configured(ctx) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if list, _ := svc.List(ctx, filmID); len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	var details string
	if err := pool.QueryRow(ctx, `SELECT details::text FROM audit_log WHERE action = 'integrations.opensubtitles' AND details::text LIKE '%api_key%' ORDER BY id DESC LIMIT 1`).Scan(&details); err != nil ||
		strings.Contains(details, fake.Key) || strings.Contains(details, "secret-pass") {
		t.Fatalf("audit: %s %v", details, err)
	}
}

func mustSub(t *testing.T, svc *subtitles.Service, item int64, lang string) subtitles.Subtitle {
	t.Helper()
	list, err := svc.List(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.Lang == lang {
			return x
		}
	}
	t.Fatalf("no %s subtitle in %+v", lang, list)
	return subtitles.Subtitle{}
}
