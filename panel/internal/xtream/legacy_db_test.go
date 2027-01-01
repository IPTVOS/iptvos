package xtream

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/listformat"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// legacyPanel is a player panel with a channel, an adult channel and a film,
// the addresses of older panels switched on and no playlist limit.
type legacyPanel struct {
	*playerPanel
	live, adult, film    int64
	liveName, adultName  string
	filmName, guideTitle string
}

func (p *playerPanel) settings(values map[string]any) {
	p.Helper()
	ctx := context.Background()
	old, _ := json.Marshal(p.set.Get())
	var before map[string]any
	_ = json.Unmarshal(old, &before)
	back := map[string]any{}
	for k := range values {
		back[k] = before[k]
	}
	p.Cleanup(func() { _, _ = p.set.Update(context.Background(), back) })
	if _, err := p.set.Update(ctx, values); err != nil {
		p.Fatal(err)
	}
}

func newLegacyPanel(t *testing.T) *legacyPanel {
	p := &legacyPanel{playerPanel: newPlayerPanel(t)}
	ctx := context.Background()
	p.settings(map[string]any{"legacy_panel_api": true, "legacy_enigma2": true, "legacy_epg_path": true, "legacy_player_path": true,
		"playlist_enabled": true, "playlist_library": false, "playlist_links": "play", "playlist_per_hour": float64(0), "api_per_minute": float64(0),
		"bruteforce_max": float64(0)}) // many refusals from one address follow
	p.live = p.channel("legacy", 0, false)
	p.adult = p.channel("legacyxxx", 0, false)
	p.liveName, p.adultName, p.filmName, p.guideTitle = "legacy-"+p.tag, "legacyxxx-"+p.tag, "legacyfilm-"+p.tag, "Guide show "+p.tag
	p.film = p.insert(`INSERT INTO streams (name, stream_slug, source_url, stream_type) VALUES ($1, $1, 'https://src.example.com/f.mp4', 'vod')`, p.filmName)
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, p.film) })
	cat := p.insert(`INSERT INTO categories (name, category_type, is_adult) VALUES ($1, 'live', true)`, "Adult "+p.tag)
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = $1`, cat) })
	if _, err := p.pool.Exec(ctx, `INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, p.adult, cat); err != nil {
		t.Fatal(err)
	}
	if _, err := p.pool.Exec(ctx, `UPDATE streams SET category_id = $2 WHERE id = $1`, p.adult, cat); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-10 * time.Minute)
	for _, key := range []string{p.liveName, p.adultName} {
		p.guide.progs = append(p.guide.progs, store.EPGProgramme{ChannelID: key, Start: at, Stop: at.Add(time.Hour), Title: p.guideTitle})
	}
	return p
}

// made is a line with everything, changed by sql before it is first used.
func (p *legacyPanel) made(sql string, args ...any) *store.User {
	p.Helper()
	u := p.line("line", "pw", p.live, p.adult, p.film)
	if sql != "" {
		if _, err := p.pool.Exec(context.Background(), `UPDATE users SET `+sql+` WHERE id = $1`, append([]any{u.ID}, args...)...); err != nil {
			p.Fatal(err)
		}
	}
	return u
}

// newPaths: every address this feature adds, for a line.
func newPaths(u *store.User) []string {
	login := "username=" + u.Username + "&password=pw"
	paths := []string{
		"/panel_api.php?" + login,
		"/enigma2.php?" + login,
		"/enigma2.php?" + login + "&type=get_live_categories",
		"/enigma2.php?" + login + "&type=get_live_streams&cat_id=0",
		"/enigma2.php?" + login + "&type=get_vod_streams",
		"/epg/" + u.Username + "/pw",
		"/epg/" + u.Username + "/pw/gz",
		"/player_api/" + u.Username + "/pw",
		"/player_api/" + u.Username + "/pw/get_live_streams",
		"/player_api/" + u.Username + "/pw/get_vod_streams",
		"/get.php?" + login + "&type=m3u&key=live",
		"/get.php?" + login + "&type=m3u_plus&key=movie",
	}
	for _, f := range listformat.Offered() {
		paths = append(paths, "/get.php?"+login+"&type="+f.Key, "/playlist/"+u.Username+"/pw/"+f.Key+"?key=live,movie")
	}
	return paths
}

// somePaths: the new addresses with one list of a receiver, for logins that
// are checked anew on every request (a wrong password costs a hash each).
func somePaths(u *store.User) []string { return newPaths(u)[:14] }

// body is the answer's text, unpacked when it is the packed guide.
func body(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Header().Get("Content-Type") == "application/gzip" {
		gz, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(gz)
		return string(b)
	}
	return w.Body.String()
}

// A line that is banned, switched off, expired or asked from an address it
// does not allow, a MAG line and a wrong password get nothing of the
// catalogue over any of the new addresses; a line that hides adult channels
// never gets one.
func TestLegacyRefusedLinesGetNothingDB(t *testing.T) {
	p := newLegacyPanel(t)
	leaks := func(text string) string {
		for _, s := range []string{p.liveName, p.adultName, p.filmName, p.guideTitle, "/play/", "/live/", "/movie/"} {
			if strings.Contains(text, s) {
				return s
			}
		}
		// the player API and the plugin's lists say names in base64
		for _, s := range []string{p.liveName, p.adultName, p.filmName} {
			if strings.Contains(text, e2b64(s)) {
				return "base64 of " + s
			}
		}
		return ""
	}
	wrong := p.made("")
	wrong.Username = "nobody" + p.tag // no such line
	refused := map[string]*store.User{
		"banned":     p.made(`status = 'banned'`),
		"disabled":   p.made(`status = 'disabled'`),
		"expired":    p.made(`exp_date = now() - interval '1 hour'`),
		"restricted": p.made(`allowed_ips = '{203.0.113.9}'`),
		"networks":   p.made(`allowed_ips = '{2001:db8::/32,203.0.113.0/24}'`),
		"unknown":    wrong,
	}
	for name, u := range refused {
		paths := newPaths(u)
		if name == "unknown" {
			paths = somePaths(u)
		}
		for _, path := range paths {
			w := p.do("GET", path, nil)
			text := body(t, w)
			if s := leaks(text); s != "" {
				t.Errorf("%s line, %s: the answer holds %q (%d)", name, path, s, w.Code)
			}
			if w.Code == http.StatusOK && !strings.Contains(text, `"auth":0`) {
				t.Errorf("%s line, %s: 200 %q", name, path, text)
			}
		}
	}
	// a wrong password, and a MAG line's MAC as its login
	ok := p.made("")
	mag := p.line("mag", "", p.live)
	for _, path := range somePaths(ok) {
		w := p.do("GET", strings.ReplaceAll(strings.ReplaceAll(path, "=pw", "=other"), "/pw", "/other"), nil)
		if s := leaks(body(t, w)); s != "" || (w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"auth":0`)) {
			t.Errorf("wrong password, %s: %d %q", path, w.Code, s)
		}
	}
	for _, path := range newPaths(mag) {
		if w := p.do("GET", path, nil); leaks(body(t, w)) != "" || (w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"auth":0`)) {
			t.Errorf("MAG line, %s: %d", path, w.Code)
		}
	}

	// the line itself gets its channels and its film, and the adult channel unless it hides them
	hides := p.made(`adult_mode = 'hide'`)
	for _, c := range []struct {
		u     *store.User
		adult bool
	}{{ok, true}, {hides, false}} {
		for _, path := range newPaths(c.u) {
			w := p.do("GET", path, nil)
			text := body(t, w)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, w.Code, text)
			}
			has := func(name string) bool { return strings.Contains(text, name) || strings.Contains(text, e2b64(name)) }
			if !c.adult && has(p.adultName) {
				t.Errorf("%s: an adult channel for a line that hides them", path)
			}
			root := strings.HasSuffix(path, "&password=pw") && strings.HasPrefix(path, "/enigma2.php") || strings.HasSuffix(path, "/pw") && strings.HasPrefix(path, "/player_api/")
			films := strings.Contains(path, "vod") || strings.Contains(path, "key=movie")
			switch {
			case root, strings.Contains(path, "get_live_categories"):
			case films:
				if !has(p.filmName) || has(p.liveName) {
					t.Errorf("%s: film %v, channel %v", path, has(p.filmName), has(p.liveName))
				}
			default:
				if !has(p.liveName) || has(p.adultName) != c.adult {
					t.Errorf("%s: channel %v, adult channel %v:\n%s", path, has(p.liveName), has(p.adultName), text)
				}
			}
		}
	}

	// an address that is blocked gets nothing either
	p.set.SetBanCheck(p.h.c.IPBanned) // as the panel wires it
	if err := p.h.c.BanIP(context.Background(), "192.0.2.1", "test", time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, path := range newPaths(ok) {
		if w := p.do("GET", path, nil); w.Code != http.StatusForbidden || leaks(body(t, w)) != "" {
			t.Errorf("blocked address, %s: %d", path, w.Code)
		}
	}
}

// What the addresses of older panels answer for a line, and what the lists
// of receivers hold.
func TestLegacyAnswersDB(t *testing.T) {
	p := newLegacyPanel(t)
	u := p.made("")
	login := "username=" + u.Username + "&password=pw"

	var api struct {
		User       map[string]any        `json:"user_info"`
		Server     map[string]any        `json:"server_info"`
		Categories map[string][]category `json:"categories"`
		Channels   map[string]struct {
			Name     string `json:"name"`
			Type     string `json:"stream_type"`
			TypeName string `json:"type_name"`
			Live     string `json:"live"`
			Category string `json:"category_name"`
			Ext      string `json:"container_extension"`
		} `json:"available_channels"`
	}
	w := p.do("GET", "/panel_api.php?"+login, nil)
	if err := json.Unmarshal(w.Body.Bytes(), &api); err != nil {
		t.Fatalf("panel_api: %d %s: %v", w.Code, w.Body, err)
	}
	live, film := api.Channels[fmt.Sprint(p.live)], api.Channels[fmt.Sprint(p.film)]
	if api.User["auth"] != float64(1) || api.User["username"] != u.Username || api.Server["url"] == nil ||
		live.Name != p.liveName || live.Type != "live" || live.Live != "1" || live.TypeName != "Live Streams" ||
		film.Name != p.filmName || film.Type != "movie" || film.Live != "0" || film.Ext != "mp4" ||
		api.Channels[fmt.Sprint(p.adult)].Category != "Adult "+p.tag || len(api.Categories["live"]) == 0 {
		t.Errorf("panel_api: %s", w.Body)
	}

	// the plugin's lists lead from one to the next and end at addresses that play
	var list struct {
		Entries []struct {
			Title    string `xml:"title"`
			Playlist string `xml:"playlist_url"`
			Stream   string `xml:"stream_url"`
		} `xml:"channel"`
	}
	next := "/enigma2.php?" + login
	for _, title := range []string{"Live", "All", p.liveName} {
		w := p.do("GET", next, nil)
		list.Entries = nil
		if err := xml.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("%s: %d %s: %v", next, w.Code, w.Body, err)
		}
		found := false
		for _, e := range list.Entries {
			if e.Title == e2b64(title) {
				found, next = true, strings.TrimPrefix(e.Playlist+e.Stream, "http://example.com")
			}
		}
		if !found {
			t.Fatalf("no %q in %s", title, w.Body)
		}
	}
	if !strings.HasPrefix(next, "/play/") || strings.Contains(next, u.Username) {
		t.Fatalf("the channel's address: %s", next)
	}
	if w := p.do("GET", next, nil); w.Code != http.StatusFound {
		t.Errorf("%s does not play: %d %s", next, w.Code, w.Body)
	}

	// the guide, also as a packed file
	for _, path := range []string{"/epg/" + u.Username + "/pw", "/epg/" + u.Username + "/pw/gz"} {
		w := p.do("GET", path, nil)
		packed := w.Header().Get("Content-Type") == "application/gzip"
		if text := body(t, w); w.Code != http.StatusOK || !strings.Contains(text, p.guideTitle) || !strings.HasPrefix(text, "<?xml") || packed != strings.HasSuffix(path, "/gz") {
			t.Errorf("%s: %d %q", path, w.Code, text)
		}
	}

	// the player API by path is the player API
	var byQuery, byPath []map[string]any
	p.api(u, "pw", "&action=get_live_streams", &byQuery)
	if err := json.Unmarshal(p.do("GET", "/player_api/"+u.Username+"/pw/get_live_streams", nil).Body.Bytes(), &byPath); err != nil || len(byPath) != 2 || fmt.Sprint(byPath) != fmt.Sprint(byQuery) {
		t.Errorf("player_api by path: %v\n%v\n%v", err, byPath, byQuery)
	}

	// key= narrows a list, and a word nobody knows adds nothing
	get := func(query string) string {
		t.Helper()
		w := p.do("GET", "/get.php?"+login+query, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		return w.Body.String()
	}
	for query, want := range map[string][2]bool{ // the channel, the film
		"&type=m3u":                      {true, true},
		"&type=m3u&key=live":             {true, false},
		"&type=m3u&key=movie":            {false, true},
		"&type=m3u&key=series":           {false, false},
		"&type=m3u&key=everything":       {false, false},
		"&type=m3u&key=live,everything":  {true, false},
		"&type=gst":                      {true, true},
		"&type=gst&key=live":             {true, false},
		"&type=enigma2&key=movie":        {false, false},
		"&type=enigma16":                 {true, false},
		"&type=enigma22_script&key=live": {true, false},
	} {
		text := get(query)
		if got := [2]bool{strings.Contains(text, p.liveName), strings.Contains(text, p.filmName)}; got != want {
			t.Errorf("%s: channel, film = %v, want %v", query, got, want)
		}
	}
	// a receiver's list plays for as long as the line's password, a player's playlist as the operator set
	p.settings(map[string]any{"playlist_links": "token", "token_ttl_hours": float64(1)})
	link := func(text string) string {
		i := strings.Index(text, "http://example.com/play/")
		if i < 0 {
			t.Fatalf("no link in %q", text)
		}
		return strings.Fields(text[i+len("http://example.com"):])[0]
	}
	open := func(l string) secure.PlayToken {
		t.Helper()
		tok, err := p.h.links.Open(strings.Split(l, "/")[2])
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if tok := open(link(get("&type=m3u&key=live"))); tok.Issued == 0 {
		t.Error("a playlist's link does not expire with playlist_links token")
	}
	if tok := open(link(get("&type=simple&key=live"))); tok.Issued != 0 || tok.Addr != "" || tok.LineID != u.ID {
		t.Errorf("a receiver's link: %+v", tok)
	}
	// the file's name and type are the format's
	w = p.do("GET", "/get.php?"+login+"&type=zorro", nil)
	if cd, ct := w.Header().Get("Content-Disposition"), w.Header().Get("Content-Type"); cd != `attachment; filename="iptv.cfg"` || ct != "text/plain; charset=utf-8" {
		t.Errorf("zorro: %q %q", cd, ct)
	}
	// with playlists switched off no list of a receiver is answered, nor the plugin's
	p.settings(map[string]any{"playlist_enabled": false})
	for _, path := range []string{"/get.php?" + login + "&type=gst", "/playlist/" + u.Username + "/pw/spark", "/enigma2.php?" + login + "&type=get_live_streams"} {
		if w := p.do("GET", path, nil); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), p.liveName) {
			t.Errorf("playlists off, %s: %d", path, w.Code)
		}
	}
}

// An address of an older panel that is off answers nothing, to anybody, and
// the lines that ask are counted; the whole catalogue counts as a playlist.
func TestLegacySwitchesAndCountsDB(t *testing.T) {
	p := newLegacyPanel(t)
	ctx := context.Background()
	u := p.made("")
	login := "username=" + u.Username + "&password=pw"
	paths := map[string]string{
		"panel_api":   "/panel_api.php?" + login,
		"enigma2":     "/enigma2.php?" + login + "&type=get_live_streams",
		"epg_path":    "/epg/" + u.Username + "/pw",
		"player_path": "/player_api/" + u.Username + "/pw/get_live_streams",
	}
	uses := func(name string) int64 {
		n, err := p.h.c.Uses(ctx, settings.LegacyCounter(name), 30, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, name := range settings.LegacyAPIs {
		if paths[name] == "" {
			t.Fatalf("no address for %s", name)
		}
	}
	for name, path := range paths {
		if w := p.do("GET", path, nil); w.Code != http.StatusOK || uses(name) != 1 {
			t.Errorf("%s on: %d, %d uses", name, w.Code, uses(name))
		}
		p.do("GET", strings.ReplaceAll(strings.ReplaceAll(path, "=pw", "=other"), "/pw", "/other"), nil)
		if uses(name) != 1 {
			t.Errorf("%s: a wrong password was counted", name)
		}
		p.settings(map[string]any{"legacy_" + name: false})
		for i, target := range []string{path, strings.ReplaceAll(strings.ReplaceAll(path, "=pw", "=other"), "/pw", "/other")} {
			w := p.do("GET", target, nil)
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), p.liveName) || strings.Contains(w.Body.String(), u.Username) {
				t.Errorf("%s off (%d): %d %s", name, i, w.Code, w.Body)
			}
		}
		if p.settled(func() bool { return uses(name) == 2 }); uses(name) != 2 {
			t.Errorf("%s off: %d uses, want 2 (the line that asked, not the wrong password)", name, uses(name))
		}
	}
	if w := p.do("GET", "/epg/"+u.Username+"/pw/gz", nil); w.Code != http.StatusNotFound {
		t.Errorf("/epg/…/gz off: %d", w.Code)
	}
	if w := p.do("GET", "/player_api/"+u.Username+"/pw", nil); w.Code != http.StatusNotFound {
		t.Errorf("/player_api/<user>/<password> off: %d", w.Code)
	}

	// everything at once is a playlist download
	p.settings(map[string]any{"legacy_panel_api": true, "legacy_enigma2": true, "playlist_per_hour": float64(2)})
	for i, want := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests, http.StatusTooManyRequests} {
		path := paths["panel_api"]
		if i%2 == 1 {
			path = paths["enigma2"] + "&cat_id=0"
		}
		if w := p.do("GET", path, nil); w.Code != want {
			t.Errorf("download %d: %d, want %d", i+1, w.Code, want)
		}
	}
	if w := p.do("GET", "/get.php?"+login, nil); w.Code != http.StatusTooManyRequests {
		t.Errorf("the playlist after them: %d", w.Code)
	}
}

// A line that is named like one of the new addresses keeps its short stream
// address.
// settled waits for the counting beside the answers (countQuietly) and for
// what it leads to.
func (p *legacyPanel) settled(done func() bool) {
	for i := 0; i < 400 && !(len(p.h.quiet) == 0 && done()); i++ {
		time.Sleep(10 * time.Millisecond)
	}
}

// An address that is off is a dead end: a receiver that goes on asking with a
// password that is no longer right locks nothing and bans nobody, and its
// answer is the one of a right login.
func TestLegacyOffCountsNoFailedLoginDB(t *testing.T) {
	p := newLegacyPanel(t)
	u := p.made("")
	p.settings(map[string]any{"legacy_panel_api": false, "legacy_enigma2": false, "legacy_epg_path": false, "legacy_player_path": false,
		"bruteforce_max": float64(3), "bruteforce_ban_minutes": float64(5)})
	right := map[string]string{
		"panel_api":   "/panel_api.php?username=" + u.Username + "&password=pw",
		"enigma2":     "/enigma2.php?username=" + u.Username + "&password=pw",
		"epg_path":    "/epg/" + u.Username + "/pw",
		"player_path": "/player_api/" + u.Username + "/pw/get_live_streams",
	}
	for name, path := range right {
		want := p.do("GET", path, nil)
		wrong := strings.ReplaceAll(strings.ReplaceAll(path, "=pw", "=old"), "/pw", "/old")
		for i := 0; i < 5; i++ {
			w := p.do("GET", wrong, nil)
			if w.Code != http.StatusNotFound || w.Body.String() != want.Body.String() {
				t.Fatalf("%s off, wrong password: %d %q, a right one gets %d %q", name, w.Code, w.Body, want.Code, want.Body)
			}
			p.settled(func() bool { return true })
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	if p.h.lineLocked(r, u.Username) {
		t.Error("the line is locked")
	}
	if p.h.c.IPBanned(context.Background(), "192.0.2.1") {
		t.Error("the address is banned")
	}
	if w := p.do("GET", "/get.php?username="+u.Username+"&password=pw", nil); w.Code != http.StatusOK {
		t.Errorf("the line's playlist afterwards: %d %s", w.Code, w.Body)
	}
}

// An address that is off leaves no refusal behind either, whatever the login
// and wherever it comes from; one that is on counts like any other entrance.
func TestLegacyRefusalsDB(t *testing.T) {
	p := newLegacyPanel(t)
	log := &countedRefusals{}
	p.h.auth.SetRefusalLog(log)
	t.Cleanup(func() { p.h.auth.SetRefusalLog(nil) })
	elsewhere := p.made(`allowed_ips = '{"198.51.100.7"}'`)
	p.settings(map[string]any{"legacy_panel_api": false, "playlist_per_hour": float64(2)})
	for _, login := range []string{"&password=pw", "&password=other"} {
		p.do("GET", "/panel_api.php?username="+elsewhere.Username+login, nil)
		p.settled(func() bool { return true })
	}
	if got := log.take(); len(got) != 0 {
		t.Errorf("off: counted %v", got)
	}
	p.settings(map[string]any{"legacy_panel_api": true})
	path := "/panel_api.php?username=" + elsewhere.Username + "&password=pw"
	p.do("GET", path, nil)
	if got, want := log.take(), []string{fmt.Sprintf("ip %d 192.0.2.1", elsewhere.ID)}; !slices.Equal(got, want) {
		t.Errorf("on, from elsewhere: counted %v, want %v", got, want)
	}
	u := p.line("line", "pw", p.live)
	path = "/panel_api.php?username=" + u.Username + "&password=pw"
	for i := 0; i < 3; i++ {
		p.do("GET", path, nil)
	}
	if got, want := log.take(), []string{fmt.Sprintf("fetch_limit %d 192.0.2.1", u.ID)}; !slices.Equal(got, want) {
		t.Errorf("three downloads, two allowed: counted %v, want %v", got, want)
	}
}

// Only the channels of a receiver's list keep links without an end: films,
// VOD streams and episodes get the links the operator chose, in every list.
func TestReceiverListsKeepOnlyChannelsDB(t *testing.T) {
	p := newLegacyPanel(t)
	u := p.made("")
	p.library("movie", false, []store.RemoteTitle{{Key: "a", Title: "Libfilm " + p.tag, URL: "https://files.example.com/a.mkv"}}, u)
	p.settings(map[string]any{"playlist_links": "token", "bind_token_ip": true, "playlist_library": true})
	login := "username=" + u.Username + "&password=pw"
	tokens := regexp.MustCompile(`/play/([A-Za-z0-9_-]+)/`)
	for path, want := range map[string][3]int{ // how many links: channels, VOD streams, library titles
		"/get.php?" + login + "&type=simple":                   {2, 1, 1},
		"/get.php?" + login + "&type=simple&key=movie":         {0, 1, 1},
		"/get.php?" + login + "&type=starlivev5":               {2, 1, 1},
		"/get.php?" + login + "&type=enigma16":                 {2, 0, 0},
		"/get.php?" + login + "&type=octagon_script":           {2, 0, 0},
		"/get.php?" + login + "&type=m3u_plus":                 {2, 1, 1},
		"/enigma2.php?" + login + "&type=get_live_streams":     {2, 0, 0},
		"/enigma2.php?" + login + "&type=get_vod_streams":      {0, 1, 1},
		"/playlist/" + u.Username + "/pw/webtvlist?key=series": {0, 0, 0},
	} {
		w := p.do("GET", path, nil)
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
			continue
		}
		var got [3]int
		for _, m := range tokens.FindAllStringSubmatch(strings.ReplaceAll(w.Body.String(), "%3a", ":"), -1) {
			tok, err := p.h.links.Open(m[1])
			if err != nil {
				t.Fatalf("%s: a link that does not open: %v", path, err)
			}
			m3u := strings.Contains(path, "m3u")
			switch {
			case tok.Kind == secure.PlayLive:
				got[0]++
				if kept := tok.Issued == 0 && tok.Addr == ""; kept == m3u {
					t.Errorf("%s: channel %d, kept for good: %v", path, tok.ID, kept)
				}
			default:
				if tok.ID == p.film && tok.Kind == secure.PlayMovie {
					got[1]++
				} else {
					got[2]++
				}
				if tok.Issued == 0 || tok.Addr == "" {
					t.Errorf("%s: %v %d has a link without an end or an address (%d, %q)", path, tok.Kind, tok.ID, tok.Issued, tok.Addr)
				}
			}
		}
		if got != want && !strings.Contains(path, "enigma2.php") {
			t.Errorf("%s: %v links (channels, VOD streams, library), want %v", path, got, want)
		}
		if strings.Contains(path, "enigma2.php") && (got[0] != want[0] || got[1]+got[2] == 0 != (want[1] == 0)) {
			t.Errorf("%s: %v links", path, got)
		}
	}
}

func TestLegacyKeepsShortStreamDB(t *testing.T) {
	p := newLegacyPanel(t)
	ctx := context.Background()
	u := p.made("")
	// a line whose password is a number, as older panels made them
	num := p.line("line", "123456", p.live)
	failed := func(name string) int64 {
		v, _, _ := p.h.c.KVGet(ctx, "bf:u:"+name)
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	for _, name := range []string{"epg", "player_api"} {
		if _, err := p.st.UserByUsername(ctx, name); err == nil {
			t.Skipf("a line named %s exists", name)
		}
		sw := map[string]string{"epg": "legacy_epg_path", "player_api": "legacy_player_path"}[name]
		stream := fmt.Sprintf("/%s/pw/%d.ts", name, p.live)
		other := "/" + name + "/" + num.Username + "/123456"
		nobody := "/" + name + "/nobody" + p.tag + "/123456"
		if w := p.do("GET", stream, nil); w.Code == http.StatusFound {
			t.Fatalf("%s plays without such a line: %d", stream, w.Code)
		}
		if w := p.do("GET", other, nil); w.Code != http.StatusOK {
			t.Fatalf("%s without a line named %s: %d %s", other, name, w.Code, w.Body)
		}
		if _, err := p.pool.Exec(ctx, `UPDATE users SET username = $2 WHERE id = $1`, u.ID, name); err != nil {
			t.Fatal(err)
		}
		_ = p.h.c.DropUser(ctx, u)
		p.settings(map[string]any{"bruteforce_max": float64(50)}) // failed logins are counted

		// on: the line keeps its short address, and the other line its guide
		if w := p.do("GET", stream, nil); w.Code != http.StatusFound {
			t.Errorf("%s: %d %s", stream, w.Code, w.Body)
		}
		if w := p.do("GET", "/"+name+"/"+name+"/pw", nil); w.Code != http.StatusOK { // and the address itself still answers it
			t.Errorf("/%s/%s/pw: %d %s", name, name, w.Code, w.Body)
		}
		if w := p.do("GET", other, nil); w.Code != http.StatusOK {
			t.Errorf("%s beside a line named %s: %d %s", other, name, w.Code, w.Body)
		}
		a, b := p.do("GET", nobody, nil), p.do("GET", "/"+name+"/"+num.Username+"/654321", nil)
		if a.Code != b.Code || a.Body.String() != b.Body.String() || strings.Contains(a.Body.String(), p.liveName) || strings.Contains(a.Body.String(), `"auth":1`) {
			t.Errorf("nobody gets %d %q, a line with a wrong password %d %q", a.Code, a.Body, b.Code, b.Body)
		}
		if n := failed(name); n != 0 {
			t.Errorf("%d failed logins counted for the line %s, which nobody tried", n, name)
		}
		if n := failed(num.Username); n != 1 {
			t.Errorf("%d failed logins for the line with the wrong password, want 1", n)
		}

		// off: as before these addresses existed
		p.settings(map[string]any{sw: false})
		if w := p.do("GET", stream, nil); w.Code != http.StatusFound {
			t.Errorf("%s, address off: %d %s", stream, w.Code, w.Body)
		}
		a, b = p.do("GET", other, nil), p.do("GET", nobody, nil)
		if a.Code != b.Code || a.Body.String() != b.Body.String() || strings.Contains(a.Body.String(), p.liveName) || strings.Contains(a.Body.String(), `"auth":1`) {
			t.Errorf("off: a line gets %d %q, nobody %d %q", a.Code, a.Body, b.Code, b.Body)
		}
		p.settings(map[string]any{sw: true, "bruteforce_max": float64(0)})
		_ = p.h.c.KVDel(ctx, "bf:u:"+name, "bf:u:"+num.Username)
		if _, err := p.pool.Exec(ctx, `UPDATE users SET username = $2 WHERE id = $1`, u.ID, u.Username); err != nil {
			t.Fatal(err)
		}
		_ = p.h.c.DropUser(ctx, &store.User{ID: u.ID, Username: name})
	}
}

// The words /epg and /player_api are taken for new access codes only: a
// panel whose code was one of them before the update keeps it, also when the
// settings are saved again.
func TestSavedAccessCodeSurvivesDB(t *testing.T) {
	p := newLegacyPanel(t)
	ctx := context.Background()
	var before *string
	_ = p.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'admin_path'`).Scan(&before)
	t.Cleanup(func() {
		if before == nil {
			_, _ = p.pool.Exec(context.Background(), `DELETE FROM settings WHERE key = 'admin_path'`)
		} else {
			_, _ = p.pool.Exec(context.Background(), `UPDATE settings SET value = $1 WHERE key = 'admin_path'`, *before)
		}
		_ = p.set.Load(context.Background())
	})
	for _, code := range []string{"epg", "player_api"} {
		if settings.ValidAccessCode(code) {
			t.Errorf("%s can be chosen as a new access code", code)
		}
		if _, err := p.set.Update(ctx, map[string]any{"admin_path": code}); err == nil {
			t.Fatalf("%s was taken as a new access code", code)
		}
		// as an older version saved it
		if _, err := p.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('admin_path', $1) ON CONFLICT (key) DO UPDATE SET value = $1`, code); err != nil {
			t.Fatal(err)
		}
		if err := p.set.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if got := p.set.Get().AdminPath; got != code {
			t.Fatalf("the saved access code %s became %q", code, got)
		}
		v, err := p.set.Update(ctx, map[string]any{"admin_path": code, "legacy_epg_path": true})
		if err != nil || v.AdminPath != code {
			t.Fatalf("saving the settings with the code %s in use: %v", code, err)
		}
		other := map[string]string{"epg": "player_api", "player_api": "epg"}[code]
		if _, err := p.set.Update(ctx, map[string]any{"reseller_path": other}); err == nil {
			t.Errorf("%s was taken as a new reseller code", other)
		}
	}
}
