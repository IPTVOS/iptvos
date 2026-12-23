package streamlink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod"
	vodcache "github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/variant"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
	"github.com/alicebob/miniredis/v2"
)

// portal signs a MAG box in on its line's own portal URL and returns a
// function that calls an action with the box's token, and the player
// routes of that panel (with a library catalog; requests from 127.0.0.1,
// the address the stream servers then see).
func (r *rig) portal(u *store.User, mac string) (func(query string) map[string]any, http.Handler) {
	t := r.t
	t.Helper()
	tok, err := r.st.EnsurePortalToken(r.ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	// the rig's player routes have no library catalog: a handler with one
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	c, err := cache.New(r.ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(r.st)
	if err := set.Load(r.ctx); err != nil {
		t.Fatal(err)
	}
	h := xtream.New(&config.Config{}, b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), auth.NewService(r.st, c),
		r.st, c, set, catalog.New(r.st), nil)
	h.SetStreamEngine(r.e)
	mux := http.NewServeMux()
	h.Register(mux)
	base := "/s/" + tok + "/portal.php?"
	do := func(query, bearer string) map[string]any {
		req := httptest.NewRequest("GET", base+query+"&JsHttpRequest=1-xml", nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("Cookie", "mac="+url.QueryEscape(mac)+"; stb_lang=en; timezone=Europe%2FBerlin")
		req.Header.Set("User-Agent", "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		var out struct {
			JS map[string]any `json:"js"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("portal %s: %d %s", query, w.Code, w.Body)
		}
		return out.JS
	}
	js := do("type=stb&action=handshake", "")
	token, _ := js["token"].(string)
	if token == "" {
		t.Fatalf("handshake: %v", js)
	}
	if js = do("type=stb&action=get_profile&sn=TEST0001&stb_type=MAG250&device_id=test-dev-1", token); js["status"] != float64(0) {
		t.Fatalf("get_profile: %v", js)
	}
	return func(query string) map[string]any { return do(query, token) }, mux
}

// TestVODMovesAndPortal: VOD on the stream servers (#34, the rest): a MAG
// portal's create_link of a movie and of an episode names the stream
// server with a VOD token; the line's VOD mode reaches the servers (auto:
// variant for a MAG line; direct when set); an admin's move makes another
// server the file's home (copied from a server that has it) and deletes
// the old copy; a home server deleted for good moves the file again by
// itself, copied from the mirror's cache, and viewers keep getting it.
func TestVODMovesAndPortal(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano() % 1e9
	var films, shows int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`,
		fmt.Sprintf("Move films %d", stamp)).Scan(&films); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'series', 'remote') RETURNING id`,
		fmt.Sprintf("Move shows %d", stamp)).Scan(&shows); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id IN ($1, $2)`, films, shows)
	})
	film, episode := filmBytes(23), filmBytes(29)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/Moving.Film.2022.mkv":
			http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(film))
		case "/Example.Show.S01E02.mkv":
			http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(episode))
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(src.Close)
	gate := make(chan struct{})
	close(gate)
	library := func(name string) vod.Config {
		dir := t.TempDir()
		return vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: gate}, VariantPrebuild: -1}
	}
	home := r.addVODServer("home", library("home"))
	mirror := r.addVODServer("mirror", vod.Config{Cache: &vodcache.Config{Hot: vodcache.TierConfig{Dir: t.TempDir(), MaxMB: 256}}})
	spare := r.addVODServer("spare", library("spare"))
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]string{"distribution": "strict_rr"}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}
	imp := func(lib int, path string) vodFileView {
		var made VODFile
		if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "server_id": home.id, "url": src.URL + path}, &made); c != http.StatusCreated {
			t.Fatalf("import %s: %d", path, c)
		}
		var f vodFileView
		waitUntil(t, path+" ready, a title", 10*time.Second, func() bool {
			f = r.vodFile(made.ID)
			return f.State == vodReady && f.ItemID != nil && (lib == films || f.EpisodeID != nil) && len(f.Mirrors) == 1
		})
		return f
	}
	mf, ef := imp(films, "/Moving.Film.2022.mkv"), imp(shows, "/Example.Show.S01E02.mkv")
	if *mf.Home != home.id || mf.Mirrors[0] != mirror.id {
		t.Fatalf("placed: %+v", mf)
	}
	sid, eid := int64(vodMovieOffset)+*mf.ItemID, int64(vodEpisodeOffset)+*ef.EpisodeID
	waitUntil(t, "the mirror holds both files", 10*time.Second, func() bool {
		v := mirror.a.VOD().View()
		return v.Cache != nil && v.Cache.Tiers[0].Used >= int64(len(film)+len(episode))
	})

	// a MAG portal's create_link: a Stalker protocol session is an app's
	// (its requests may come from the app vendor's servers), so the link is
	// the panel's, which sends the TV on to a stream server with a VOD token
	// for the TV's address (a box session gets the stream server's address
	// at once: TestEngine2VODLink)
	type portalBox struct {
		u      *store.User
		call   func(string) map[string]any
		player http.Handler
	}
	newBox := func(name, mac string) portalBox {
		if old, err := r.st.DeviceByMAC(r.ctx, mac); err == nil {
			_, _ = r.st.DeleteUser(r.ctx, old.UserID)
		}
		u, err := r.st.CreateUser(r.ctx, store.NewUser{Username: name, Status: "active", MaxConnections: 1, Kind: "mag", MACs: []string{mac}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.DeleteUser(context.Background(), u.ID) })
		call, player := r.portal(u, mac)
		return portalBox{u, call, player}
	}
	link := func(b portalBox, typ string, id int64, kind string) string {
		t.Helper()
		js := b.call(fmt.Sprintf("type=%s&action=create_link&cmd=%s", typ, url.QueryEscape(fmt.Sprintf("ffmpeg http://panel.example/%s/x/x/%d.mp4", kind, id))))
		cmd, _ := js["cmd"].(string)
		u, ok := strings.CutPrefix(cmd, "ffmpeg ")
		pu, err := url.Parse(u)
		if !ok || err != nil || !strings.HasPrefix(pu.Path, "/"+kind+"/"+b.u.Username+"/stb.") || !strings.HasSuffix(pu.Path, fmt.Sprintf("/%d.mp4", id)) {
			t.Fatalf("create_link %s %d: %v", typ, id, js)
		}
		req := httptest.NewRequest("GET", pu.RequestURI(), nil)
		req.RemoteAddr = "127.0.0.1:40001"
		w := httptest.NewRecorder()
		b.player.ServeHTTP(w, req)
		loc := w.Header().Get("Location")
		if w.Code != http.StatusFound || !strings.Contains(loc, fmt.Sprintf("/vod/%d.mp4?t=", id)) {
			t.Fatalf("the portal's link %s: %d %q %s", u, w.Code, loc, w.Body)
		}
		return loc
	}
	box := newBox("movebox", "00:1A:79:00:34:01")
	r.rangeGet(link(box, "vod", sid, "movie"), film)
	r.rangeGet(link(newBox("movebox2", "00:1A:79:00:34:02"), "series", eid, "series"), episode)

	// the line's VOD mode: auto is variant for a MAG line, direct when set
	waitUntil(t, "the MAG line on variant", 10*time.Second, func() bool { return mirror.a.VOD().Mode(uint64(box.u.ID)) == variant.Variant })
	mode := "direct"
	if _, err := r.st.UpdateUser(r.ctx, box.u.ID, store.UserPatch{VODMode: &mode}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the MAG line on direct", 10*time.Second, func() bool { return mirror.a.VOD().Mode(uint64(box.u.ID)) == variant.Direct })
	plain := r.line("moveplain", "secret-move", 0)
	mode = "variant"
	if _, err := r.st.UpdateUser(r.ctx, plain.ID, store.UserPatch{VODMode: &mode}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a plain line on variant", 10*time.Second, func() bool { return mirror.a.VOD().Mode(uint64(plain.ID)) == variant.Variant })
	mode = "auto"
	if _, err := r.st.UpdateUser(r.ctx, plain.ID, store.UserPatch{VODMode: &mode}); err != nil {
		t.Fatal(err)
	}

	// the admin moves the movie to the spare server: copied from the home
	// (or the mirror), the spare becomes its home, the old copy is deleted
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/move", mf.ID), map[string]any{"server_id": home.id}, nil); c != http.StatusBadRequest {
		t.Fatalf("a move to its own home: %d", c)
	}
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/move", mf.ID), map[string]any{"server_id": mirror.id}, nil); c != http.StatusBadRequest {
		t.Fatalf("a move to a server without a library: %d", c)
	}
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/move", mf.ID), map[string]any{"server_id": spare.id}, nil); c != http.StatusAccepted {
		t.Fatalf("move: %d", c)
	}
	oldFID := *mf.FileID
	var moved vodFileView
	waitUntil(t, "the spare the movie's home", 15*time.Second, func() bool {
		moved = r.vodFile(mf.ID)
		return moved.Home != nil && *moved.Home == spare.id && moved.MoveTo == nil && moved.FileID != nil
	})
	if j, ok := spare.a.VOD().Pipeline().Job(*moved.FileID); !ok || j.Stage != ingest.StageReady {
		t.Fatalf("the spare's copy: %+v %v", j, ok)
	}
	waitUntil(t, "the old copy deleted on the former home", 10*time.Second, func() bool {
		j, ok := home.a.VOD().Pipeline().Job(oldFID)
		var left []string
		_ = pool.QueryRow(r.ctx, `SELECT left_copies FROM engine_vod_files WHERE id = $1`, mf.ID).Scan(&left)
		return ok && j.Stage == ingest.StageRemoved && len(left) == 0
	})
	if items, err := r.st.CatalogItems(r.ctx, films); err != nil || len(items) != 1 {
		t.Fatalf("the title after the move: %+v %v", items, err)
	}
	for _, f := range r.vodFiles() {
		if f.ID != mf.ID && f.ID != ef.ID {
			t.Fatalf("a copy taken in as another file: %+v", f)
		}
	}
	viewer := r.line("moveviewer", "secret-move", 0)
	for i := 0; i < 3; i++ {
		code, loc := r.panelVOD(viewer.Username, "secret-move", sid, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel after the move: %d", code)
		}
		r.rangeGet(loc, film)
	}

	// the spare deleted for good: the movie moves by itself, copied from
	// the mirror's cache, to the one server with a library left (home)
	waitUntil(t, "the mirror holds the new copy", 10*time.Second, func() bool {
		f, ok := mirror.a.VOD().Lookup(fmt.Sprint(sid))
		v := mirror.a.VOD().View()
		return ok && f.ID == *moved.FileID && f.Pinned && v.Cache != nil && v.Cache.Tiers[0].Used >= int64(2*len(film)+len(episode))
	})
	spare.kill()
	delete(r.lbs, spare.id)
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/servers/%d", spare.id), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete the spare: %d", c)
	}
	var back vodFileView
	waitUntil(t, "the home the movie's home again", 15*time.Second, func() bool {
		back = r.vodFile(mf.ID)
		return back.Home != nil && *back.Home == home.id && back.MoveTo == nil && back.FileID != nil && *back.FileID != oldFID
	})
	if j, ok := home.a.VOD().Pipeline().Job(*back.FileID); !ok || j.Stage != ingest.StageReady {
		t.Fatalf("the home's new copy: %+v %v", j, ok)
	}
	for i := 0; i < 2; i++ {
		code, loc := r.panelVOD(viewer.Username, "secret-move", sid, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel after the second move: %d", code)
		}
		r.rangeGet(loc, film)
	}

	// a move stopped by the admin: the file stays where it is
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/move", ef.ID), map[string]any{"server_id": 0}, nil); c != http.StatusConflict {
		t.Fatalf("a move with no server to take it: %d", c)
	}
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d/move", ef.ID), nil, nil); c != http.StatusAccepted {
		t.Fatalf("stop: %d", c)
	}
	time.Sleep(300 * time.Millisecond)
	if f := r.vodFile(ef.ID); f.MoveTo != nil || *f.Home != home.id {
		t.Fatalf("the episode after a stop: %+v", f)
	}
}
