package xtream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// playerPanel is a panel as a player app sees it, on a throwaway database
// (IPTVOS_TEST_DATABASE_URL): the player routes, a guide the test fills and
// an engine that names the channel and the catch-up start it was asked for.
type playerPanel struct {
	*testing.T
	h     *Handler
	mux   *http.ServeMux
	st    *store.Store
	pool  *pgxpool.Pool
	set   *settings.Service
	guide *fixedGuide
	tag   string
}

type fixedGuide struct{ progs []store.EPGProgramme }

func (g *fixedGuide) Programmes(_ context.Context, ids []string, from, to time.Time, per int) ([]store.EPGProgramme, error) {
	n := map[string]int{}
	var out []store.EPGProgramme
	for _, p := range g.progs {
		for _, id := range ids {
			if p.ChannelID == id && p.Stop.After(from) && p.Start.Before(to) && (per == 0 || n[id] < per) {
				n[id]++
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func (g *fixedGuide) Listings(ctx context.Context, want []playout.Listing, channel func(int) error, programme func(int, *store.EPGProgramme) error) error {
	list := make([][]store.EPGProgramme, len(want))
	for i, w := range want {
		list[i], _ = g.Programmes(ctx, []string{w.Key}, w.From, w.To, 0)
		if len(list[i]) > 0 {
			if err := channel(i); err != nil {
				return err
			}
		}
	}
	for i := range list {
		for j := range list[i] {
			if err := programme(i, &list[i][j]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *fixedGuide) Revision(context.Context, []string) (string, error) {
	return fmt.Sprint(g.progs), nil
}

type catchupEngine struct{ formatEngine }

func (catchupEngine) TimeshiftURL(_ context.Context, _ int64, _ int, _ string, ch int64, start time.Time, minutes int, hls bool) (string, bool, error) {
	return fmt.Sprintf("https://play.example/timeshift/%d/%d/%d?hls=%v", minutes, start.Unix(), ch, hls), false, nil
}

func newPlayerPanel(t *testing.T) *playerPanel {
	t.Helper()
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
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	p := &playerPanel{T: t, st: st, pool: pool, set: set, guide: &fixedGuide{}, mux: http.NewServeMux(), tag: words.Digits(8)}
	p.h = New(&config.Config{SecretKey: "0123456789abcdef0123456789abcdef"}, b, log, auth.NewService(st, c), st, c, set, catalog.New(st), p.guide)
	p.h.SetStreamEngine(catchupEngine{})
	p.h.SetStatusClips(statusclip.New(t.TempDir(), st))
	p.h.Register(p.mux)
	return p
}

func (p *playerPanel) insert(sql string, args ...any) int64 {
	p.Helper()
	var id int64
	if err := p.pool.QueryRow(context.Background(), sql+" RETURNING id", args...).Scan(&id); err != nil {
		p.Fatal(err)
	}
	return id
}

// channel makes a live channel with the guide key "<name>-<tag>".
func (p *playerPanel) channel(name string, days int, record bool) int64 {
	p.Helper()
	id := p.insert(`INSERT INTO streams (name, stream_slug, source_url, stream_type, archive_days, engine_options, epg_channel_id)
		VALUES ($1, $1, 'https://src.example.com/x.ts', 'live', $2, $3, $1)`, name+"-"+p.tag, days, fmt.Sprintf(`{"allow_recording": %v}`, record))
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
	return id
}

// line makes a line of these channels; kind "mag" gets a box.
func (p *playerPanel) line(kind, password string, channels ...int64) *store.User {
	p.Helper()
	ctx := context.Background()
	bq := p.insert(`INSERT INTO bouquets (name) VALUES ($1)`, "Players "+p.tag+words.Digits(6))
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM bouquets WHERE id = $1`, bq) })
	for _, id := range channels {
		if _, err := p.pool.Exec(ctx, `INSERT INTO bouquet_streams (bouquet_id, stream_id) VALUES ($1, $2)`, bq, id); err != nil {
			p.Fatal(err)
		}
	}
	nu := store.NewUser{Username: "pl" + words.Digits(9), Status: "active", MaxConnections: 1, BouquetIDs: []int{int(bq)}, Kind: kind}
	if kind == "mag" {
		d := words.Digits(6)
		nu.MACs = []string{"00:1A:79:" + d[:2] + ":" + d[2:4] + ":" + d[4:]}
	} else {
		hash, err := auth.HashPassword(password)
		if err != nil {
			p.Fatal(err)
		}
		nu.PasswordHash = hash
	}
	u, err := p.st.CreateUser(ctx, nu, nil)
	if err != nil {
		p.Fatal(err)
	}
	p.Cleanup(func() { _, _ = p.st.DeleteUser(context.Background(), u.ID) })
	return u
}

// doUA is a GET or HEAD with this User-Agent ("": none).
func (p *playerPanel) doUA(method, target, ua string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, method, target, nil)
	if ua != "" {
		r.Header.Set("User-Agent", ua)
	}
	w := httptest.NewRecorder()
	p.mux.ServeHTTP(w, r)
	return w
}

func (p *playerPanel) do(method, target string, body url.Values) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(body.Encode())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // a clip as MPEG-TS plays until the player leaves
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, method, target, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	p.mux.ServeHTTP(w, r)
	return w
}

// api calls player_api.php and decodes the answer into out.
func (p *playerPanel) api(u *store.User, password, query string, out any) {
	p.Helper()
	w := p.do("GET", "/player_api.php?username="+u.Username+"&password="+url.QueryEscape(password)+query, nil)
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		p.Fatalf("%s: %d %q: %v", query, w.Code, w.Body, err)
	}
}

// portal signs a protocol app in and returns its calls ({"js": …} unwrapped).
func (p *playerPanel) portal(u *store.User) func(query string, js any) {
	p.Helper()
	ctx := context.Background()
	tok, err := p.st.EnsurePortalToken(ctx, u)
	if err != nil {
		p.Fatal(err)
	}
	devs, err := p.st.LineDevices(ctx, u.ID)
	if err != nil || len(devs) != 1 {
		p.Fatalf("devices: %v %v", devs, err)
	}
	bearer := ""
	call := func(query string, js any) {
		p.Helper()
		r := httptest.NewRequest("GET", "http://panel.example.com/s/"+tok+"/portal.php?"+query, nil)
		r.Header.Set("Cookie", "mac="+url.QueryEscape(devs[0].MAC))
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		p.mux.ServeHTTP(w, r)
		if err := json.Unmarshal(w.Body.Bytes(), &struct {
			JS any `json:"js"`
		}{js}); err != nil {
			p.Fatalf("%s: %d %q: %v", query, w.Code, w.Body, err)
		}
	}
	var hs struct {
		Token string `json:"token"`
	}
	call("type=stb&action=handshake", &hs)
	bearer = hs.Token
	var prof struct {
		Status int    `json:"status"`
		Msg    string `json:"block_msg"`
	}
	call("type=stb&action=get_profile", &prof)
	if prof.Status != 0 {
		p.Fatalf("sign-in: %+v", prof)
	}
	return call
}

// hours fills a channel's guide with one programme an hour, from hour a to
// hour b around now.
func (p *playerPanel) hours(key string, now time.Time, a, b int) {
	for i := a; i < b; i++ {
		at := now.Truncate(time.Hour).Add(time.Duration(i) * time.Hour)
		p.guide.progs = append(p.guide.progs, store.EPGProgramme{ChannelID: key, Start: at, Stop: at.Add(time.Hour), Title: "Show " + strconv.Itoa(i)})
	}
}

// A channel that may not be recorded has no catch-up: none of its programmes
// is offered as watchable, as its archive flags in the channel list say.
func TestNoArchiveMarksWithoutRecording(t *testing.T) {
	p := newPlayerPanel(t)
	now := time.Now()
	for _, record := range []bool{true, false} {
		name := fmt.Sprintf("rec%v", record)
		id := p.channel(name, 3, record)
		p.hours(name+"-"+p.tag, now, -3, 3)
		u, box := p.line("line", "pw", id), p.line("mag", "", id)
		want := 0
		if record {
			want = 4 // three past ones and the running one
		}
		var table struct {
			L []struct {
				Has int `json:"has_archive"`
			} `json:"epg_listings"`
		}
		p.api(u, "pw", fmt.Sprintf("&action=get_simple_data_table&stream_id=%d", id), &table)
		n := 0
		for _, e := range table.L {
			n += e.Has
		}
		if len(table.L) == 0 || n != want {
			t.Errorf("recorded %v: the app's guide marks %d programmes, want %d", record, n, want)
		}
		var grid map[string][]guideProg
		w := p.do("GET", fmt.Sprintf("/api/line/guide?username=%s&password=pw&ids=%d&from=%d&to=%d", u.Username, id, now.Add(-4*time.Hour).Unix(), now.Add(4*time.Hour).Unix()), nil)
		if err := json.Unmarshal(w.Body.Bytes(), &grid); err != nil {
			t.Fatal(err)
		}
		n = 0
		for _, e := range grid[strconv.FormatInt(id, 10)] {
			if e.Archive {
				n++
			}
		}
		if n != want {
			t.Errorf("recorded %v: the web player's guide marks %d programmes, want %d", record, n, want)
		}
		call := p.portal(box)
		var progs []struct {
			ID   string `json:"id"`
			Mark int    `json:"mark_archive"`
		}
		call(fmt.Sprintf("type=epg&action=get_short_epg&ch_id=%d", id), &progs)
		if len(progs) == 0 || progs[0].Mark != boolInt(record) {
			t.Fatalf("recorded %v: the portal's guide: %+v", record, progs)
		}
		var link struct {
			Cmd string `json:"cmd"`
		}
		call("type=tv_archive&action=create_link&cmd="+url.QueryEscape("auto /media/"+progs[0].ID+".mpg"), &link)
		if strings.Contains(link.Cmd, "/timeshift/") != record {
			t.Errorf("recorded %v: the portal's catch-up link %q", record, link.Cmd)
		}
	}
}

// The oldest programme the guide marks as watchable began before the archive
// window: it plays, from where the archive begins.
func TestCatchupProgrammeAcrossTheWindow(t *testing.T) {
	p := newPlayerPanel(t)
	id := p.channel("edge", 1, true)
	u := p.line("line", "pw", id)
	now := time.Now()
	ask := func(start time.Time, min int) *httptest.ResponseRecorder {
		return p.do("GET", fmt.Sprintf("/streaming/timeshift.php?username=%s&password=pw&stream=%d&start=%d&duration=%d", u.Username, id, start.Unix(), min), nil)
	}
	if w := ask(now.Add(-24*time.Hour-30*time.Minute), 60); w.Code != http.StatusFound {
		t.Errorf("half of it lies in the window: %d %s", w.Code, w.Body)
	}
	if w := ask(now.Add(-26*time.Hour), 60); w.Code != http.StatusNotFound {
		t.Errorf("all of it lies before the window: %d", w.Code)
	}
}

// A channel an XUI import had to give another id answers under its old id
// for the guide and catch-up as it does for playing.
func TestImportedChannelIDInGuideAndCatchup(t *testing.T) {
	p := newPlayerPanel(t)
	id := p.channel("moved", 2, true)
	p.hours("moved-"+p.tag, time.Now(), -2, 3)
	u := p.line("line", "pw", id)
	old := int64(900_000_000) + id
	src := "xui.one:test-id-" + p.tag
	if _, err := p.pool.Exec(context.Background(), `INSERT INTO xui_import_map (source, kind, xui_id, local_id) VALUES ($1, $2, $3, $4)`, src, store.XUIKindStream, old, id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM xui_import_map WHERE source = $1`, src) })
	if w := p.do("GET", fmt.Sprintf("/live/%s/pw/%d.ts", u.Username, old), nil); w.Code != http.StatusFound {
		t.Fatalf("live: %d", w.Code)
	}
	if w := p.do("GET", fmt.Sprintf("/timeshift/%s/pw/60/%d/%d.ts", u.Username, time.Now().Add(-time.Hour).Unix(), old), nil); w.Code != http.StatusFound {
		t.Errorf("catch-up: %d %s", w.Code, w.Body)
	}
	var short struct {
		L []any `json:"epg_listings"`
	}
	p.api(u, "pw", fmt.Sprintf("&action=get_short_epg&stream_id=%d", old), &short)
	if len(short.L) == 0 {
		t.Error("no guide under the old id")
	}
}

// get_short_epg answers as many programmes as asked, at most 100.
func TestShortEPGLimit(t *testing.T) {
	p := newPlayerPanel(t)
	id := p.channel("limit", 0, false)
	p.hours("limit-"+p.tag, time.Now(), 0, 120)
	u := p.line("line", "pw", id)
	for ask, want := range map[string]int{"": 4, "&limit=0": 4, "&limit=12": 12, "&limit=100": 100, "&limit=500": 100} {
		var got struct {
			L []any `json:"epg_listings"`
		}
		p.api(u, "pw", fmt.Sprintf("&action=get_short_epg&stream_id=%d%s", id, ask), &got)
		if len(got.L) != want {
			t.Errorf("%q: %d programmes, want %d", ask, len(got.L), want)
		}
	}
}

// A portal app that asks for a day of guide gets that day, not the two next
// programmes a box shows while zapping.
func TestPortalGuidePeriod(t *testing.T) {
	p := newPlayerPanel(t)
	id := p.channel("period", 0, false)
	p.hours("period-"+p.tag, time.Now(), 0, 60)
	call := p.portal(p.line("mag", "", id))
	for ask, want := range map[string]int{"": 4, "&period=3": 4, "&period=12": 13, "&period=24": 25, "&period=48": 25} {
		var js struct {
			Data map[string][]any `json:"data"`
		}
		call("type=itv&action=get_epg_info"+ask, &js)
		if n := len(js.Data[strconv.FormatInt(id, 10)]); n != want && !(n == want-1) { // on the hour the running one and the last share it
			t.Errorf("%q: %d programmes, want %d", ask, n, want)
		}
	}
}

// A day of the portal's guide is the calendar day, also when the clocks change.
func TestPortalDayAcrossClockChange(t *testing.T) {
	p := newPlayerPanel(t)
	old := p.set.Get().Timezone
	if _, err := p.set.Update(context.Background(), map[string]any{"timezone": "Europe/Berlin"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = p.set.Update(context.Background(), map[string]any{"timezone": old}) })
	id := p.channel("day", 0, false)
	for at := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC); at.Before(time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)); at = at.Add(time.Hour) {
		p.guide.progs = append(p.guide.progs, store.EPGProgramme{ChannelID: "day-" + p.tag, Start: at, Stop: at.Add(time.Hour), Title: "x"})
	}
	call := p.portal(p.line("mag", "", id))
	var js struct {
		Data []struct {
			Time string `json:"time"`
		} `json:"data"`
	}
	call(fmt.Sprintf("type=epg&action=get_simple_data_table&ch_id=%d&date=2026-10-25", id), &js)
	if len(js.Data) != 25 || js.Data[24].Time != "2026-10-25 23:00:00" {
		t.Errorf("%d programmes on a day of 25 hours: %+v", len(js.Data), js.Data)
	}
}

// A line that may not watch gets the same clip for catch-up as for live.
func TestCatchupRefusedWithClip(t *testing.T) {
	p := newPlayerPanel(t)
	id := p.channel("clip", 2, true)
	u := p.line("line", "pw", id)
	if _, err := p.pool.Exec(context.Background(), `UPDATE users SET exp_date = now() - interval '1 hour' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		fmt.Sprintf("/live/%s/pw/%d.m3u8", u.Username, id),
		fmt.Sprintf("/timeshift/%s/pw/60/%d/%d.m3u8", u.Username, time.Now().Add(-time.Hour).Unix(), id),
		fmt.Sprintf("/streaming/timeshift.php?username=%s&password=pw&stream=%d&start=%d&duration=60&output=m3u8", u.Username, id, time.Now().Add(-time.Hour).Unix()),
	} {
		w := p.do("GET", path, nil)
		if w.Code != http.StatusOK || w.Header().Get("X-Status-Clip") != "expired" || !strings.HasPrefix(w.Body.String(), "#EXTM3U") {
			t.Errorf("%s: %d clip %q", path, w.Code, w.Header().Get("X-Status-Clip"))
		}
	}
}

// An app that signs in over HTTPS on a port of its own builds its stream
// addresses from https_port: it names that port.
func TestServerInfoPorts(t *testing.T) {
	p := newPlayerPanel(t)
	u := p.line("line", "pw")
	for base, want := range map[string][3]string{
		"http://tv.example.com":       {"tv.example.com", "80", "443"},
		"http://tv.example.com:8080":  {"tv.example.com", "8080", "443"},
		"https://tv.example.com":      {"tv.example.com", "443", "443"},
		"https://tv.example.com:8443": {"tv.example.com", "8443", "8443"},
	} {
		w := p.do("GET", base+"/player_api.php?username="+u.Username+"&password=pw", nil)
		var got struct {
			S struct {
				URL       string `json:"url"`
				Port      string `json:"port"`
				HTTPSPort string `json:"https_port"`
			} `json:"server_info"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if g := [3]string{got.S.URL, got.S.Port, got.S.HTTPSPort}; g != want {
			t.Errorf("%s: %v, want %v", base, g, want)
		}
	}
}

// A position that is no number is refused: one stored would end every later
// answer of the line's progress.
func TestProgressRefusesNoNumber(t *testing.T) {
	p := newPlayerPanel(t)
	u := p.line("line", "pw")
	save := func(key, pos, dur string) int {
		return p.do("POST", "/api/line/progress", url.Values{"username": {u.Username}, "password": {"pw"}, "key": {key}, "pos": {pos}, "dur": {dur}}).Code
	}
	if c := save("movie:1", "120", "3600"); c != http.StatusNoContent {
		t.Fatalf("a position: %d", c)
	}
	if c := save("movie:2", "NaN", "3600"); c != http.StatusBadRequest {
		t.Errorf("no position: %d", c)
	}
	if c := save("movie:3", "90", "NaN"); c != http.StatusNoContent { // the player does not know the length
		t.Errorf("no length: %d", c)
	}
	var got map[string]store.Progress
	w := p.do("GET", "/api/line/progress?username="+u.Username+"&password=pw", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["movie:1"].Pos != 120 || got["movie:3"].Pos != 90 || got["movie:3"].Dur != 0 {
		t.Errorf("progress: %v %v (%q)", got, err, w.Body)
	}
}

// A portal app that plays an episode by its season's command and the
// episode's number (series=<n>) gets that episode.
func TestPortalSeasonCommand(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	lib := int(p.insert(`INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'series', 'remote')`, "Shows "+p.tag))
	t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	rt := store.RemoteTitle{Title: "Example Show " + p.tag}
	for _, e := range [][2]int{{1, 1}, {2, 1}, {2, 3}} {
		key := fmt.Sprintf("s%de%d", e[0], e[1])
		rt.Episodes = append(rt.Episodes, store.RemoteEpisode{Season: e[0], Episode: e[1], URL: "https://files.example.com/" + key + ".mkv", Container: "mkv", Key: key})
	}
	rt.Key = store.RemoteKey(rt.Title, 0)
	res, err := p.st.UpsertRemoteTitles(ctx, lib, []store.RemoteTitle{rt})
	if err != nil {
		t.Fatal(err)
	}
	box := p.line("mag", "")
	if _, err := p.pool.Exec(ctx, `INSERT INTO bouquet_libraries (bouquet_id, library_id) SELECT bouquet_id, $2 FROM user_bouquets WHERE user_id = $1`, box.ID, lib); err != nil {
		t.Fatal(err)
	}
	call := p.portal(box)
	var page struct {
		Data []struct {
			Cmd    string `json:"cmd"`
			Season int    `json:"season_number"`
			Series []int  `json:"series"`
		} `json:"data"`
	}
	call(fmt.Sprintf("type=series&action=get_ordered_list&movie_id=%d", stalkerSeriesOffset+res.ItemIDs[rt.Key]), &page)
	if len(page.Data) != 2 || page.Data[1].Season != 2 {
		t.Fatalf("seasons: %+v", page.Data)
	}
	for ask, want := range map[string]string{"&series=3": "s2e3", "&series=1": "s2e1", "": "s2e1"} {
		var link struct {
			Cmd string `json:"cmd"`
		}
		call("type=vod&action=create_link&cmd="+url.QueryEscape(page.Data[1].Cmd)+ask, &link)
		if !strings.HasSuffix(link.Cmd, fmt.Sprintf("/%d.mkv", episodeOffset+res.EpisodeIDs[want])) {
			t.Errorf("%q: %q, want episode %s", ask, link.Cmd, want)
		}
	}
	var link struct {
		Cmd string `json:"cmd"`
	}
	call("type=vod&action=create_link&series=9&cmd="+url.QueryEscape(page.Data[1].Cmd), &link)
	if strings.Contains(link.Cmd, "/series/") {
		t.Errorf("an episode the season does not have: %q", link.Cmd)
	}
}

type oneNetwork struct {
	asn int64
	vpn bool
}

func (n oneNetwork) Network(context.Context, string) (int64, string) { return n.asn, "Example ISP" }
func (n oneNetwork) BlockedVPN(context.Context, string) bool         { return n.vpn }

type seenLines struct{ n int }

func (s *seenLines) Seen(context.Context, *store.User, string, string) { s.n++ }

// setLine changes the line's row and drops its cached copy.
func (p *playerPanel) setLine(u *store.User, set string) {
	p.Helper()
	if _, err := p.pool.Exec(context.Background(), `UPDATE users SET `+set+` WHERE id = $1`, u.ID); err != nil {
		p.Fatal(err)
	}
	if err := p.h.c.DropUser(context.Background(), u); err != nil {
		p.Fatal(err)
	}
}

func (p *playerPanel) lockedTo(u *store.User) (asn int64) {
	p.Helper()
	if err := p.pool.QueryRow(context.Background(), `SELECT COALESCE(isp_asn, 0) FROM users WHERE id = $1`, u.ID).Scan(&asn); err != nil {
		p.Fatal(err)
	}
	return asn
}

// Both guide addresses (sealed and xmltv.php) follow the line's allowed addresses, and
// no rule that would refuse a service that fetches the guide for the viewer.
func TestGuideLinkFollowsTheAccessRules(t *testing.T) {
	p := newPlayerPanel(t)
	u := p.line("line", "pw-guide", p.channel("guide", 0, false))
	full, err := p.st.UserByID(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	link := p.h.guideLink(httptest.NewRequest("GET", "http://tv.example/get.php", nil), full, u.Username, "pw-guide")
	if !strings.Contains(link, "/xmltv/") {
		t.Fatal(link)
	}
	p.h.auth.SetNetworkGuard(oneNetwork{asn: 64500, vpn: true})
	seen := &seenLines{}
	p.h.auth.SetObserver(seen)
	classic := "/xmltv.php?username=" + u.Username + "&password=pw-guide"
	for _, c := range []struct {
		set  string
		want int
	}{
		{`allowed_ips = '{}'`, http.StatusOK},
		{`allowed_ips = '{203.0.113.9}'`, http.StatusForbidden}, // the test asks from 192.0.2.1
		{`allowed_ips = '{203.0.113.9, 2001:db8::/32}'`, http.StatusForbidden},
		{`allowed_ips = '{2001:db8::/32}'`, http.StatusOK}, // says nothing about IPv4
		{`allowed_ips = '{}', allowed_uas = '{SomeApp}', isp_lock = true, allow_vpn = false`, http.StatusOK},
	} {
		p.setLine(u, c.set)
		for _, addr := range []string{link, classic} {
			if w := p.do("GET", addr, nil); w.Code != c.want {
				t.Errorf("%s: %s: %d, want %d", c.set, strings.SplitN(addr, "?", 2)[0], w.Code, c.want)
			}
		}
	}
	if asn := p.lockedTo(u); asn != 0 || seen.n != 0 {
		t.Errorf("the guide fetch was stored on the line: provider %d, seen %d times", asn, seen.n)
	}
}

// A playlist or guide fetch does not decide a line's internet provider and
// is no use of the line; playing and the player API do and are.
func TestPlaylistFetchStoresNothingOnTheLine(t *testing.T) {
	p := newPlayerPanel(t)
	u := p.line("line", "pw", p.channel("one", 0, false))
	p.setLine(u, `isp_lock = true, allow_vpn = true`)
	p.h.auth.SetNetworkGuard(oneNetwork{asn: 64500})
	seen := &seenLines{}
	p.h.auth.SetObserver(seen)
	q := "?username=" + u.Username + "&password=pw"
	for _, path := range []string{"/get.php" + q + "&type=m3u_plus", "/playlist/" + u.Username + "/pw/m3u_plus", "/xmltv.php" + q} {
		if w := p.do("GET", path, nil); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if asn := p.lockedTo(u); asn != 0 || seen.n != 0 {
			t.Fatalf("%s: provider %d, seen %d times", path, asn, seen.n)
		}
	}
	p.do("GET", "/player_api.php"+q, nil)
	if asn := p.lockedTo(u); asn != 64500 || seen.n != 1 {
		t.Errorf("player API: provider %d, seen %d times", asn, seen.n)
	}
	p.h.auth.SetNetworkGuard(oneNetwork{asn: 64501}) // the locked line from another provider
	if w := p.do("GET", "/get.php"+q, nil); w.Code != http.StatusForbidden {
		t.Errorf("playlist from another provider: %d", w.Code)
	}
}

// countingEngine counts the viewer tokens it was asked for.
type countingEngine struct {
	catchupEngine
	n int
}

func (e *countingEngine) PlayURL(ctx context.Context, line int64, maxConn int, ip string, ch int64, hls bool) (string, bool, error) {
	e.n++
	return e.catchupEngine.PlayURL(ctx, line, maxConn, ip, ch, hls)
}

func (e *countingEngine) TimeshiftURL(ctx context.Context, line int64, maxConn int, ip string, ch int64, start time.Time, minutes int, hls bool) (string, bool, error) {
	e.n++
	return e.catchupEngine.TimeshiftURL(ctx, line, maxConn, ip, ch, start, minutes, hls)
}

// A HEAD request asks what an address is: it takes no connection of the
// line (a viewer token on its way counts as one).
func TestHeadTakesNoConnection(t *testing.T) {
	p := newPlayerPanel(t)
	ch := p.channel("head", 3, true)
	u, eng := p.line("line", "pw", ch), &countingEngine{}
	p.h.SetStreamEngine(eng)
	start := time.Now().Add(-2 * time.Hour).Unix()
	for path, typ := range map[string]string{
		fmt.Sprintf("/live/%s/pw/%d.ts", u.Username, ch):                   "video/mp2t",
		fmt.Sprintf("/live/%s/pw/%d.m3u8", u.Username, ch):                 "application/vnd.apple.mpegurl",
		fmt.Sprintf("/timeshift/%s/pw/30/%d/%d.ts", u.Username, start, ch): "video/mp2t",
	} {
		eng.n = 0
		if w := p.do("HEAD", path, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != typ || eng.n != 0 {
			t.Errorf("HEAD %s: %d %q, %d tokens", path, w.Code, w.Header().Get("Content-Type"), eng.n)
		}
		if w := p.do("GET", path, nil); w.Code != http.StatusFound || eng.n != 1 {
			t.Errorf("GET %s: %d, %d tokens", path, w.Code, eng.n)
		}
	}
	if w := p.do("HEAD", fmt.Sprintf("/live/%s/pw/999999.ts", u.Username), nil); w.Code != http.StatusNotFound {
		t.Errorf("HEAD of a channel the line does not have: %d", w.Code)
	}
}

// In the hour an autumn night has twice, a start in the panel's time is
// that of the programme which begins then.
func TestCatchupInTheRepeatedHour(t *testing.T) {
	p := newPlayerPanel(t)
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	summer := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC) // 02:30 +02:00
	winter := summer.Add(time.Hour)                          // 02:30 +01:00
	at := func(start time.Time, minutes int) store.EPGProgramme {
		return store.EPGProgramme{ChannelID: "x", Start: start, Stop: start.Add(time.Duration(minutes) * time.Minute)}
	}
	noon := time.Date(2026, 10, 25, 11, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		now   time.Time
		progs []store.EPGProgramme
		want  time.Time
	}{
		{"only in summer time", noon, []store.EPGProgramme{at(summer, 90)}, summer},
		{"only in winter time", noon, []store.EPGProgramme{at(winter.Add(-90*time.Minute), 90), at(winter, 30)}, winter},
		{"both, told apart by the length", noon, []store.EPGProgramme{at(summer, 60), at(winter, 30)}, winter},
		{"the later one is still to come", summer.Add(10 * time.Minute), nil, summer},
	} {
		p.guide.progs = nil
		for _, g := range c.progs {
			g.ChannelID = "key"
			p.guide.progs = append(p.guide.progs, g)
		}
		if got := p.h.repeatedHour(context.Background(), "key", winter.In(loc), 30, c.now); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got.UTC(), c.want)
		}
		if got := p.h.repeatedHour(context.Background(), "key", summer.In(loc), 30, c.now); !got.Equal(c.want) {
			t.Errorf("%s (from the other reading): %v, want %v", c.name, got.UTC(), c.want)
		}
	}
	plain := time.Date(2026, 10, 25, 9, 0, 0, 0, loc)
	if got := p.h.repeatedHour(context.Background(), "key", plain, 30, noon); !got.Equal(plain) {
		t.Errorf("an hour there is once: %v", got)
	}
}

// A series entry of a portal names the seasons there are, also when one is
// missing in between.
func TestPortalSeasonGaps(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	lib := int(p.insert(`INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'series', 'remote')`, "Shows "+p.tag))
	t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	rt := store.RemoteTitle{Title: "Gap Show " + p.tag}
	for _, n := range []int{2, 5} {
		key := fmt.Sprintf("s%de1", n)
		rt.Episodes = append(rt.Episodes, store.RemoteEpisode{Season: n, Episode: 1, URL: "https://files.example.com/" + key + ".mkv", Container: "mkv", Key: key})
	}
	rt.Key = store.RemoteKey(rt.Title, 0)
	if _, err := p.st.UpsertRemoteTitles(ctx, lib, []store.RemoteTitle{rt}); err != nil {
		t.Fatal(err)
	}
	box := p.line("mag", "")
	if _, err := p.pool.Exec(ctx, `INSERT INTO bouquet_libraries (bouquet_id, library_id) SELECT bouquet_id, $2 FROM user_bouquets WHERE user_id = $1`, box.ID, lib); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Data []struct {
			Series []int `json:"series"`
		} `json:"data"`
	}
	p.portal(box)("type=series&action=get_ordered_list", &page)
	if len(page.Data) != 1 || fmt.Sprint(page.Data[0].Series) != "[2 5]" {
		t.Errorf("seasons: %+v, want 2 and 5", page.Data)
	}
}

// The film info of a VOD stream says that it is adult, as the list does: a
// box hides it from "Continue watching" while locked.
func TestStreamInfoSaysAdult(t *testing.T) {
	p := newPlayerPanel(t)
	cat := p.insert(`INSERT INTO categories (name, category_type, is_adult) VALUES ($1, 'vod', true)`, "Late "+p.tag)
	t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = $1`, cat) })
	plain, late := p.channel("plain", 0, false), p.channel("late", 0, false)
	for sql, args := range map[string][]any{
		`UPDATE streams SET stream_type = 'vod' WHERE id = ANY($1)`:              {[]int64{plain, late}},
		`INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`: {late, cat},
	} {
		if _, err := p.pool.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	u := p.line("line", "pw", plain, late)
	for id, want := range map[int64]string{plain: "0", late: "1"} {
		var got struct {
			Movie struct {
				Adult string `json:"is_adult"`
			} `json:"movie_data"`
		}
		p.api(u, "pw", fmt.Sprintf("&action=get_vod_info&vod_id=%d", id), &got)
		if got.Movie.Adult != want {
			t.Errorf("stream %d: is_adult %q, want %q", id, got.Movie.Adult, want)
		}
	}
}

// A HEAD request for a title the panel passes on is no play: it takes no
// connection of the line and ends no session, neither at the title's address
// nor at the one it is sent on to.
func TestHeadOfARelayedTitleIsNoPlay(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(w, "film")
	}))
	t.Cleanup(src.Close)
	p.h.SetTitleSources(fixedSource(vodremote.Source{Private: true}))
	lib := int(p.insert(`INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote')`, "Films "+p.tag))
	t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	item := p.insert(`INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', $2, 'Film')`, lib, "film "+p.tag)
	p.insert(`INSERT INTO vod_files (rel_path, size, mtime, item_id, container, source_url) VALUES ($1, 1, 1, $2, 'mp4', $3)`, "film"+p.tag, item, src.URL+"/f.mp4")
	stream := p.channel("film", 0, false)
	if _, err := p.pool.Exec(ctx, `UPDATE streams SET stream_type = 'vod', source_url = $2 WHERE id = $1`, stream, src.URL+"/s.mp4"); err != nil {
		t.Fatal(err)
	}
	u := p.line("line", "pw", stream)
	if _, err := p.pool.Exec(ctx, `INSERT INTO bouquet_libraries (bouquet_id, library_id) SELECT bouquet_id, $2 FROM user_bouquets WHERE user_id = $1`, u.ID, lib); err != nil {
		t.Fatal(err)
	}
	plays := func() (n int) {
		_ = p.pool.QueryRow(ctx, `SELECT COALESCE(sum(plays), 0) FROM stat_vod WHERE item_id = $1`, item).Scan(&n)
		return n
	}
	conns := func() int {
		n, err := p.h.c.ActiveConnections(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	film := fmt.Sprintf("/movie/%s/pw/%d.mp4", u.Username, movieOffset+item)
	w := p.do("HEAD", film, nil)
	relay := w.Header().Get("Location")
	if w.Code != http.StatusFound || !strings.Contains(relay, "/vodrelay/") {
		t.Fatalf("HEAD: %d %q", w.Code, relay)
	}
	legacy := fmt.Sprintf("/movie/%s/pw/%d.mp4", u.Username, stream)
	for _, addr := range []string{relay, legacy} {
		if w := p.do("HEAD", addr, nil); w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Errorf("HEAD %s: %d, %d bytes", addr, w.Code, w.Body.Len())
		}
	}
	time.Sleep(200 * time.Millisecond) // a play is counted beside the answer
	if conns() != 0 || plays() != 0 {
		t.Errorf("after HEAD: %d connections, %d plays", conns(), plays())
	}
	if w := p.do("GET", relay, nil); w.Body.String() != "film" || conns() != 1 {
		t.Fatalf("GET: %d %q, %d connections", w.Code, w.Body, conns())
	}
	for i := 0; plays() != 1; i++ {
		if i == 50 {
			t.Fatal("the play was not counted")
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.do("HEAD", legacy, nil) // another title, the line has one connection
	if w := p.do("GET", relay, nil); w.Body.String() != "film" || conns() != 1 || plays() != 1 {
		t.Errorf("after a HEAD of another title: %d, %d connections, %d plays", w.Code, conns(), plays())
	}
}

// library adds a library of URLs with these titles and gives it to the lines.
func (p *playerPanel) library(kind string, adult bool, titles []store.RemoteTitle, lines ...*store.User) (int, map[string]int64) {
	p.Helper()
	ctx := context.Background()
	lib := int(p.insert(`INSERT INTO vod_libraries (name, kind, source, adult) VALUES ($1, $2, 'remote', $3)`, "Library "+kind+" "+p.tag, kind, adult))
	p.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	res, err := p.st.UpsertRemoteTitles(ctx, lib, titles)
	if err != nil {
		p.Fatal(err)
	}
	for _, u := range lines {
		if _, err := p.pool.Exec(ctx, `INSERT INTO bouquet_libraries (bouquet_id, library_id) SELECT bouquet_id, $2 FROM user_bouquets WHERE user_id = $1`, u.ID, lib); err != nil {
			p.Fatal(err)
		}
	}
	return lib, res.ItemIDs
}

// Movies by rating: 10.0 is better than 9.5.
func TestPortalSortsByRating(t *testing.T) {
	p := newPlayerPanel(t)
	box := p.line("mag", "")
	p.library("movie", false, []store.RemoteTitle{
		{Key: "a", Title: "Second", Rating: 9.5, URL: "https://files.example.com/1.mkv"},
		{Key: "b", Title: "First", Rating: 10, URL: "https://files.example.com/2.mkv"},
		{Key: "c", Title: "Third", Rating: 3, URL: "https://files.example.com/3.mkv"},
	}, box)
	var page struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	p.portal(box)("type=vod&action=get_ordered_list&sortby=rating", &page)
	if got := fmt.Sprint(page.Data); got != "[{First} {Second} {Third}]" {
		t.Errorf("by rating: %s", got)
	}
}

// A box keeps its favourite films, and lists only them when asked.
func TestPortalFavouriteFilms(t *testing.T) {
	p := newPlayerPanel(t)
	box := p.line("mag", "")
	p.library("movie", false, []store.RemoteTitle{
		{Key: "a", Title: "One", Rating: 9, URL: "https://files.example.com/1.mkv"},
		{Key: "b", Title: "Two", Rating: 8, URL: "https://files.example.com/2.mkv"},
		{Key: "c", Title: "Three", Rating: 7, URL: "https://files.example.com/3.mkv"},
	}, box)
	var page struct {
		Total int `json:"total_items"`
		Data  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Fav  int    `json:"fav"`
		} `json:"data"`
	}
	call, ok := p.portal(box), false
	list := func(ask string) string {
		call("type=vod&action=get_ordered_list&sortby=rating"+ask, &page)
		out := ""
		for _, d := range page.Data {
			out += fmt.Sprintf("%s%d ", d.Name, d.Fav)
		}
		return out
	}
	if got := list(""); got != "One0 Two0 Three0 " {
		t.Fatal(got)
	}
	one, three := page.Data[0].ID, page.Data[2].ID
	call("type=vod&action=set_fav&video_id="+one, &ok)
	call("type=vod&action=set_fav&video_id="+three, &ok)
	if got := list(""); got != "One1 Two0 Three1 " {
		t.Errorf("after two favourites: %s", got)
	}
	if got := list("&fav=1"); got != "One1 Three1 " || page.Total != 2 {
		t.Errorf("only favourites: %s of %d", got, page.Total)
	}
	call("type=vod&action=del_fav&video_id="+one, &ok)
	if got := list("&fav=1"); got != "Three1 " {
		t.Errorf("one taken out: %s", got)
	}
}

// A title of several categories is in each of them on a box, as it is in the
// Xtream API, and once in "All".
func TestPortalTitleInEveryCategory(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	line, box := p.line("line", "pw"), p.line("mag", "")
	want := map[string]int{"Drama": 2, "Comedy": 1, "Recently added": 2}
	for _, kind := range []string{"movie", "series"} {
		film := func(key, title string) store.RemoteTitle {
			url := "https://files.example.com/" + kind + key + ".mkv"
			if kind == "series" {
				return store.RemoteTitle{Key: key, Title: title, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: url}}}
			}
			return store.RemoteTitle{Key: key, Title: title, URL: url}
		}
		typ := catTypeOf(kind)
		lib, ids := p.library(kind, false, []store.RemoteTitle{film("a", "Quiet Valley"), film("b", "Harbour Lights")}, line, box)
		for key, genres := range map[string]string{"a": "{18,35}", "b": "{18}"} {
			if _, err := p.pool.Exec(ctx, `UPDATE vod_items SET genre_ids = $2, content_at = now() WHERE id = $1`, ids[key], genres); err != nil {
				t.Fatal(err)
			}
		}
		for name, rule := range map[string]store.AutoRule{"Drama": {Type: "genre", Genre: 18}, "Comedy": {Type: "genre", Genre: 35}, "Recently added": {Type: "smart", Smart: "recent"}} {
			rule.Library = lib
			id, err := p.st.CreateAutoCategory(ctx, name+" "+kind+p.tag, typ, "k"+name+kind+p.tag, rule, "lib")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = $1`, id) })
		}
	}
	p.h.vod.Invalidate()
	call := p.portal(box)
	for _, typ := range []string{"vod", "series"} {
		var cats []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		call("type="+typ+"&action=get_categories", &cats)
		seen := 0
		for _, c := range cats {
			for name, n := range want {
				if !strings.HasPrefix(c.Title, name) {
					continue
				}
				seen++
				var page struct {
					Total int `json:"total_items"`
				}
				call("type="+typ+"&action=get_ordered_list&category="+c.ID, &page)
				if page.Total != n {
					t.Errorf("%s %s: %d titles, want %d", typ, c.Title, page.Total, n)
				}
			}
		}
		if seen < len(want) {
			t.Errorf("%s: %d of the categories listed: %+v", typ, seen, cats)
		}
	}
	var all struct {
		Total int `json:"total_items"`
	}
	if call("type=series&action=get_ordered_list&category=*", &all); all.Total != 2 {
		t.Errorf("all series: %d", all.Total)
	}
}

// A box asks for the PIN before it opens a category with "censored": adult
// categories of series have it, too, and those of an adult library.
func TestPortalAdultCategoriesAskForThePIN(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	box := p.line("mag", "")
	show := func(key, title, url string) store.RemoteTitle {
		return store.RemoteTitle{Key: key, Title: title, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "https://files.example.com/" + url}}}
	}
	_, ids := p.library("series", false, []store.RemoteTitle{show("late", "Late Show", "1.mkv"), show("day", "Day Show", "2.mkv")}, box)
	cat := map[string]int64{}
	for name, adult := range map[string]bool{"late": true, "day": false} {
		cat[name] = p.insert(`INSERT INTO categories (name, category_type, is_adult) VALUES ($1, 'series', $2)`, name+" "+p.tag, adult)
		t.Cleanup(func() { _, _ = p.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = $1`, cat[name]) })
		if _, err := p.pool.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id) VALUES ($1, $2)`, ids[name], cat[name]); err != nil {
			t.Fatal(err)
		}
	}
	lib, _ := p.library("movie", true, []store.RemoteTitle{{Key: "a", Title: "Late Film", URL: "https://files.example.com/3.mkv"}}, box)
	p.h.vod.Invalidate()
	want := map[string]int{strconv.FormatInt(cat["late"], 10): 1, strconv.FormatInt(cat["day"], 10): 0, strconv.Itoa(libCatID(lib, 0)): 1}
	call := p.portal(box)
	seen := map[string]bool{}
	for _, typ := range []string{"vod", "series"} {
		var cats []struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Censored int    `json:"censored"`
		}
		call("type="+typ+"&action=get_categories", &cats)
		for _, c := range cats {
			if n, ok := want[c.ID]; ok {
				seen[typ+c.ID] = true
				if c.Censored != n {
					t.Errorf("type=%s %q: censored %d, want %d", typ, c.Title, c.Censored, n)
				}
			}
		}
	}
	if len(seen) != 5 { // the movies' list has the series' categories, too
		t.Errorf("categories seen: %v", seen)
	}
}

// Seasons numbered by year: a box lists them, their episodes, and plays them.
func TestPortalSeasonByYear(t *testing.T) {
	p := newPlayerPanel(t)
	box := p.line("mag", "")
	rt := store.RemoteTitle{Key: "daily", Title: "Harbour Daily"}
	for _, e := range [][2]int{{1, 1}, {2024, 1}, {2024, 2}, {2025, 7}} {
		rt.Episodes = append(rt.Episodes, store.RemoteEpisode{Season: e[0], Episode: e[1], URL: fmt.Sprintf("https://files.example.com/s%de%d.mkv", e[0], e[1]), Container: "mkv"})
	}
	_, ids := p.library("series", false, []store.RemoteTitle{rt}, box)
	series := stalkerSeriesOffset + ids["daily"]
	call := p.portal(box)
	type entry struct {
		ID      string `json:"id"`
		Cmd     string `json:"cmd"`
		Season  int    `json:"season_number"`
		Episode int    `json:"episode_number"`
		Parent  string `json:"season_id"`
		Series  []int  `json:"series"`
	}
	var page struct {
		Data []entry `json:"data"`
	}
	call("type=series&action=get_ordered_list", &page)
	if len(page.Data) != 1 || fmt.Sprint(page.Data[0].Series) != "[1 2024 2025]" {
		t.Fatalf("the series: %+v", page.Data)
	}
	call(fmt.Sprintf("type=series&action=get_ordered_list&movie_id=%d", series), &page)
	seasons := append([]entry(nil), page.Data...)
	if len(seasons) != 3 || seasons[1].Season != 2024 || fmt.Sprint(seasons[1].Series) != "[1 2]" {
		t.Fatalf("seasons: %+v", seasons)
	}
	if want := strconv.FormatInt(stalkerSeasonBase+ids["daily"]*100+1, 10); seasons[0].ID != want {
		t.Errorf("season 1 has the id %s, boxes know %s", seasons[0].ID, want)
	}
	for i, n := range []int{1, 2, 1} {
		call(fmt.Sprintf("type=series&action=get_ordered_list&movie_id=%d&season_id=%s", series, seasons[i].ID), &page)
		if len(page.Data) != n || page.Data[0].Season != seasons[i].Season || page.Data[0].Parent != seasons[i].ID {
			t.Errorf("season %d: %+v", seasons[i].Season, page.Data)
		}
	}
	eps, err := p.st.ItemEpisodes(context.Background(), ids["daily"])
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range eps {
		if e.Season != 2024 || e.Episode != 2 {
			continue
		}
		var link struct {
			Cmd string `json:"cmd"`
		}
		call("type=vod&action=create_link&series=2&cmd="+url.QueryEscape(seasons[1].Cmd), &link)
		if !strings.HasSuffix(link.Cmd, fmt.Sprintf("/%d.mkv", episodeOffset+e.ID)) {
			t.Errorf("episode 2 of 2024: %q", link.Cmd)
		}
	}
}
