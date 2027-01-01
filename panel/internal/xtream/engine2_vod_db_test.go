package xtream

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// fakeEngine2 is the 2.0 engine for these tests: every title has a file on
// a stream server; limited says the line has no connection left.
type fakeEngine2 struct {
	limited bool
	calls   []string
}

func (f *fakeEngine2) PlayURL(context.Context, int64, int, string, int64, bool) (string, bool, error) {
	return "", false, nil
}

func (f *fakeEngine2) VODPlayURL(_ context.Context, line int64, maxConn int, ip string, itemID, episodeID int64, hls bool) (string, bool, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("%d %d %s %d %d %v", line, maxConn, ip, itemID, episodeID, hls))
	if f.limited {
		return "", true, true, nil
	}
	num := 100_000_000 + itemID
	if episodeID > 0 {
		num = 200_000_000 + episodeID
	}
	return fmt.Sprintf("http://lb.example.com/vod/%d.mp4?t=tok", num), false, true, nil
}

// TestEngine2VODLink (IPTVOS_TEST_DATABASE_URL): a portal's create_link of
// a movie or an episode with a file on the stream servers names the stream
// server for a box session (the line may play the title, a connection is
// left); an app session (its requests may come from its vendor's servers,
// the token would name their address), a title the line may not play or a
// line without a connection left keep the panel's address.
func TestEngine2VODLink(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano() % 1e9
	var open, adult int
	for _, l := range []struct {
		dst   *int
		adult bool
	}{{&open, false}, {&adult, true}} {
		if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source, adult) VALUES ($1, 'series', 'remote', $2) RETURNING id`,
			fmt.Sprintf("Link test %d %v", stamp, l.adult), l.adult).Scan(l.dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id IN ($1, $2)`, open, adult)
	})
	title := func(lib int) (int64, int64) {
		t.Helper()
		rt := store.RemoteTitle{Title: "Example Show", Year: 2020, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 2, URL: "https://files.example.com/e.mp4", Container: "mp4", Key: "ep"}}}
		rt.Key = store.RemoteKey(rt.Title, rt.Year)
		res, err := st.UpsertRemoteTitles(ctx, lib, []store.RemoteTitle{rt})
		if err != nil {
			t.Fatal(err)
		}
		return res.ItemIDs[rt.Key], res.EpisodeIDs["ep"]
	}
	item, ep := title(open)
	_, adultEp := title(adult)
	u, err := st.CreateUser(ctx, store.NewUser{Username: fmt.Sprintf("linkbox%d", stamp), Status: "active", MaxConnections: 1, Kind: "mag",
		MACs: []string{fmt.Sprintf("00:1A:79:%02X:%02X:%02X", stamp%256, stamp/256%256, stamp/65536%256)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })

	h := New(&config.Config{}, b, log, auth.NewService(st, c), st, c, set, nil, nil)
	eng := &fakeEngine2{}
	h.SetStreamEngine(eng)
	req := func(app bool) *http.Request {
		r := httptest.NewRequest("GET", "/portal.php", nil)
		r.RemoteAddr = "198.51.100.7:4000"
		return withSTB(r, app)
	}
	if got := h.engine2VODLink(req(false), u, 0, ep); got != fmt.Sprintf("http://lb.example.com/vod/%d.mp4?t=tok", 200_000_000+ep) {
		t.Fatalf("a box's episode link: %q", got)
	}
	if len(eng.calls) != 1 || eng.calls[0] != fmt.Sprintf("%d 1 198.51.100.7 0 %d false", u.ID, ep) {
		t.Fatalf("the engine was asked %v", eng.calls)
	}
	// an activation code: its time starts with the first link, not with a HEAD request
	if _, err := pool.Exec(ctx, `UPDATE users SET start_hours = 48, exp_date = now() + interval '300 days' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	code, err := st.UserByID(ctx, u.ID)
	if err != nil || code.PlayableUntil().After(time.Now().Add(49*time.Hour)) {
		t.Fatalf("code: %+v, %v", code, err)
	}
	h.played(httptest.NewRequest("HEAD", "/movie/a/b/1.mp4", nil), code)
	if now, err := st.UserByID(ctx, u.ID); err != nil || now.StartHours == nil {
		t.Fatalf("a HEAD request started it: %+v, %v", now, err)
	}
	if h.engine2VODLink(req(false), code, 0, ep) == "" {
		t.Fatal("no link for a code")
	}
	if now, err := st.UserByID(ctx, u.ID); err != nil || now.StartHours != nil || time.Until(*now.ExpDate) > 49*time.Hour {
		t.Fatalf("not started: %+v, %v", now, err)
	}
	eng.calls = eng.calls[:1]
	if got := h.engine2VODLink(req(true), u, 0, ep); got != "" {
		t.Fatalf("an app session got the stream server: %q", got)
	}
	if got := h.engine2VODLink(req(false), u, 0, adultEp); got != "" { // a line without bouquets: no adult library
		t.Fatalf("an adult library's episode: %q", got)
	}
	if len(eng.calls) != 1 {
		t.Fatalf("the engine was asked for a link the line may not have: %v", eng.calls)
	}
	eng.limited = true
	if got := h.engine2VODLink(req(false), u, item, 0); got != "" {
		t.Fatalf("no connection left: %q", got)
	}

	// create_link of the episode: the stream server for a box, the panel for an app
	eng.limited = false
	s := &stalkerSession{tok: "stb.test", u: u}
	id := episodeOffset + ep
	cmd := func(app bool) string {
		c, _ := h.stalkerEpisodeLinkFor(req(app), s, id, "mkv")["cmd"].(string)
		return c
	}
	if got := cmd(false); got != fmt.Sprintf("ffmpeg http://lb.example.com/vod/%d.mp4?t=tok", id) {
		t.Fatalf("a box's create_link: %q", got)
	}
	if got := cmd(true); !strings.HasSuffix(got, fmt.Sprintf("/series/%s/stb.test/%d.mkv", u.Username, id)) {
		t.Fatalf("an app's create_link: %q", got)
	}
}
