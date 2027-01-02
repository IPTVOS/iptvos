package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// fakeEngine2 is a 2.0 engine with made-up reports.
type fakeEngine2 struct {
	mu        sync.Mutex
	away      bool // no stream server is connected
	sessions  []streamlink.LiveSession
	live      map[int64]streamlink.ChannelLive
	states    map[int64]streamlink.RunState
	stateAsks int  // how often it was asked for states
	running   bool // RestartChannel finds the channel running
	calls     []string
	starts    []store.StartAttempt
	stopCount int
	pics      map[int64][]byte // live pictures
	picsOff   bool
	noCatchup map[int64]bool // SetDelay refuses a delay for them
	kept      map[int64]bool // kept running now
}

func (f *fakeEngine2) ServersUp() bool { return !f.away }

func (f *fakeEngine2) note(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeEngine2) Sessions() []streamlink.LiveSession { return f.sessions }
func (f *fakeEngine2) Kick(server uint32, session string) error {
	f.note("kick " + strconv.Itoa(int(server)) + " " + session)
	return nil
}
func (f *fakeEngine2) LiveChannels() map[int64]streamlink.ChannelLive { return f.live }
func (f *fakeEngine2) StartChannel(_ context.Context, id int64, wait bool) store.StartAttempt {
	f.note("start " + strconv.FormatInt(id, 10) + " " + strconv.FormatBool(wait))
	return store.StartAttempt{StreamID: id, Server: 7, ServerName: "lb-one", OK: true, At: time.Now()}
}
func (f *fakeEngine2) RestartChannel(_ context.Context, id int64) (bool, []streamlink.ControlFailure) {
	f.note("restart " + strconv.FormatInt(id, 10))
	return f.running, nil
}
func (f *fakeEngine2) Refresh(context.Context) { f.note("refresh") }
func (f *fakeEngine2) StopChannels(_ context.Context, ids []int64) int {
	f.note("stop " + strconv.FormatInt(ids[0], 10))
	return f.stopCount
}
func (f *fakeEngine2) StartsOf(context.Context, int64) ([]store.StartAttempt, error) {
	return f.starts, nil
}
func (e *fakeEngine2) VODServers() []streamlink.VODServerView { return nil }

// SetDelay stores nothing: it notes what was asked and refuses a delay
// without catch-up as the engine does.
func (f *fakeEngine2) SetDelay(_ context.Context, id int64, minutes int, fallback string) error {
	if f.noCatchup[id] && minutes > 0 {
		return streamlink.ErrBadDelay
	}
	f.note("delay " + strconv.FormatInt(id, 10) + " " + strconv.Itoa(minutes) + " " + fallback)
	return nil
}
func (f *fakeEngine2) Replan(context.Context)                   { f.note("replan") }
func (f *fakeEngine2) KeptRunning() map[int64]bool              { return f.kept }
func (f *fakeEngine2) RunStates() map[int64]streamlink.RunState { f.stateAsks++; return f.states }
func (f *fakeEngine2) RunStateOf(id int64) streamlink.RunState  { f.stateAsks++; return f.states[id] }

func (f *fakeEngine2) SourceProxyStates() map[int64][]streamlink.SourceProxyOn { return nil }

func (e *fakeEngine2) VODPlayURL(context.Context, int64, int, string, int64, int64, bool) (string, bool, bool, error) {
	return "", false, false, nil
}

func (f *fakeEngine2) PreviewURL(_ context.Context, _ string, ch int64) (string, error) {
	return "https://play.example.com/live/" + strconv.FormatInt(ch, 10) + ".m3u8?t=preview", nil
}
func (f *fakeEngine2) FailedStarts(context.Context, time.Time) ([]store.StartAttempt, error) {
	return f.starts, nil
}

// TestEngineViews (#82): with the 2.0 engine active the admin views read
// its reports: the connection list (a channel by its slug and name with the
// line's name, a movie by its title), kick by the server's session, the channel
// states with tracks as the views name them, the channel editor's live
// data and streams with the server's name, start (with wait), restart
// (a channel that runs nowhere is started), stop (marked stopped, then the
// engine) and the start history. Runs against a throwaway database.
func TestEngineViews(t *testing.T) {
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
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c, h.auth = st, c, auth.NewService(st, c)
	tag := words.Digits(8)
	slug := "engviews-" + tag
	var ch, item int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $2, 'http://example.test/a') RETURNING id`, "Engine News "+tag, slug).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, store.NewUser{Username: "engviews" + tag, PasswordHash: "x", Status: "active", MaxConnections: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch)
		_, _ = st.DeleteUser(context.Background(), u.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_items WHERE id = $1`, item)
	})
	var lib int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "Engine Films "+tag).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', 'f', $2) RETURNING id`, lib, "Engine Film "+tag).Scan(&item); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Minute).Truncate(time.Second)
	since := started
	eng := &fakeEngine2{sessions: []streamlink.LiveSession{
		{Server: 7, ServerName: "lb-one", Session: "sessA", Line: u.ID, Channel: ch, IP: "192.0.2.10", Started: started, Bytes: 4096, UserAgent: "VLC/3.0"},
		{Server: 8, ServerName: "lb-two", Session: "sessB", Line: u.ID, ItemID: item, IP: "192.0.2.11", Started: started.Add(time.Second)},
	}, live: map[int64]streamlink.ChannelLive{ch: {Online: true, Since: &since, Viewers: 1, Source: 1, Sources: 2, InKbps: 4200, OutKbps: 4100,
		TracksServer: 7, TracksName: "lb-one", TracksAt: time.Now(),
		Tracks: &uplink.Tracks{Video: &uplink.VideoTrack{Codec: "h264", Width: 1280, Height: 720, FPS: 25, Profile: "High"},
			Audio: []uplink.AudioTrack{{Codec: "aac", Language: "deu", Channels: 2, SampleRate: 48000}}}}},
		starts: []store.StartAttempt{{StreamID: ch, Server: 7, ServerName: "lb-one", OK: true}}}
	h.SetStreamEngine(eng)

	// the connection list
	conns, err := h.allConnections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(conns) != 2 {
		t.Fatalf("connections %+v", conns)
	}
	film, live := conns[0], conns[1] // newest first
	if live.ID != "e7:sessA" || live.Stream != slug || live.StreamName != "Engine News "+tag || live.Kind != "live" || live.Username != u.Username || live.Server != "lb-one" ||
		live.Bytes != 4096 || live.UserAgent != "VLC/3.0" || live.IP != "192.0.2.10" || live.Created != started.UTC().Format(time.RFC3339) {
		t.Fatalf("live connection %+v", live)
	}
	if film.Kind != "movie" || film.ItemID != item || film.Stream != "Engine Film "+tag || film.StreamName != "" || film.Server != "lb-two" {
		t.Fatalf("film connection %+v", film)
	}
	if err := h.kickConn(ctx, film); err != nil {
		t.Fatal(err)
	}
	if eng.calls[0] != "kick 8 sessB" {
		t.Fatalf("kick: %v", eng.calls)
	}

	call := func(method, path string, id int64, body string, f http.HandlerFunc) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.SetPathValue("id", strconv.FormatInt(id, 10))
		f(rr, req)
		return rr
	}
	// the channel states
	rr := call("GET", "/api/admin/stats", 0, "", h.stats)
	var stats struct {
		Connections    int            `json:"connections"`
		ChannelsOnline int            `json:"channels_online"`
		StreamServerUp bool           `json:"stream_server_up"`
		Channels       []channelState `json:"channels"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &stats); err != nil || rr.Code != 200 {
		t.Fatalf("stats: %d %s", rr.Code, rr.Body)
	}
	var cs *channelState
	for i := range stats.Channels {
		if stats.Channels[i].ID == ch {
			cs = &stats.Channels[i]
		}
	}
	if !stats.StreamServerUp || stats.Connections != 2 || cs == nil || !cs.Online || cs.Viewers != 1 || cs.Source != 1 || cs.Backups != 1 ||
		cs.InKbps != 4200 || cs.Video != "H264" || cs.Width != 1280 || strings.Join(cs.Tracks, ",") != "H264,MPEG-4 Audio" || cs.Since == nil {
		t.Fatalf("stats %+v channel %+v", stats, cs)
	}

	eng.away = true
	if rr := call("GET", "/api/admin/stats", 0, "", h.stats); !strings.Contains(rr.Body.String(), `"stream_server_up":false`) {
		t.Fatalf("no server connected: %s", rr.Body)
	}
	eng.away = false

	// the channel editor's live data and streams
	rr = call("GET", "/live", ch, "", h.streamLive)
	var lv struct {
		Online  bool     `json:"online"`
		Video   string   `json:"video"`
		Width   int      `json:"width"`
		FPS     float64  `json:"fps"`
		Profile string   `json:"profile"`
		Audio   []string `json:"audio"`
		OutKbps int      `json:"out_kbps"`
		Streams []struct {
			Server     int    `json:"server"`
			ServerName string `json:"server_name"`
			Video      struct {
				Codec string `json:"codec"`
				FPS   string `json:"fps"`
			} `json:"video"`
			Audio []struct {
				Codec, Language, Channels string
				Copied                    bool
			} `json:"audio"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &lv); err != nil || rr.Code != 200 {
		t.Fatalf("live: %d %s", rr.Code, rr.Body)
	}
	if !lv.Online || lv.Video != "H264" || lv.Width != 1280 || lv.FPS != 25 || lv.Profile != "High" || lv.OutKbps != 4100 ||
		len(lv.Audio) != 1 || lv.Audio[0] != "MPEG-4 Audio 48 kHz stereo" || len(lv.Streams) != 1 || lv.Streams[0].ServerName != "lb-one" ||
		lv.Streams[0].Server != 7 || lv.Streams[0].Video.Codec != "h264" || lv.Streams[0].Video.FPS != "25" ||
		lv.Streams[0].Audio[0].Language != "deu" || lv.Streams[0].Audio[0].Channels != "stereo" || !lv.Streams[0].Audio[0].Copied {
		t.Fatalf("live %s", rr.Body)
	}

	// start, restart (running nowhere: started), stop
	eng.calls = nil
	if rr := call("POST", "/control", ch, `{"action":"start","wait":true}`, h.controlStream); rr.Code != http.StatusAccepted ||
		!strings.Contains(rr.Body.String(), `"server_name":"lb-one"`) {
		t.Fatalf("start: %d %s", rr.Code, rr.Body)
	}
	if rr := call("POST", "/control", ch, `{"action":"restart","wait":true}`, h.controlStream); rr.Code != http.StatusAccepted ||
		!strings.Contains(rr.Body.String(), `"restarted":false`) {
		t.Fatalf("restart: %d %s", rr.Code, rr.Body)
	}
	eng.running = true
	if rr := call("POST", "/control", ch, `{"action":"restart"}`, h.controlStream); rr.Code != http.StatusAccepted ||
		!strings.Contains(rr.Body.String(), `"restarted":true`) {
		t.Fatalf("restart running: %d %s", rr.Code, rr.Body)
	}
	eng.stopCount = 3
	if rr := call("POST", "/control", ch, `{"action":"stop"}`, h.controlStream); rr.Code != http.StatusAccepted ||
		!strings.Contains(rr.Body.String(), `"disconnected":3`) {
		t.Fatalf("stop: %d %s", rr.Code, rr.Body)
	}
	want := []string{"start " + strconv.FormatInt(ch, 10) + " true", "restart " + strconv.FormatInt(ch, 10), "start " + strconv.FormatInt(ch, 10) + " true",
		"restart " + strconv.FormatInt(ch, 10), "stop " + strconv.FormatInt(ch, 10)}
	if strings.Join(eng.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("engine calls %v, want %v", eng.calls, want)
	}
	var stopped *time.Time
	if err := pool.QueryRow(ctx, `SELECT stopped_at FROM streams WHERE id = $1`, ch).Scan(&stopped); err != nil || stopped == nil {
		t.Fatalf("not marked stopped: %v", err)
	}

	// the start history
	rr = call("GET", "/starts", ch, "", h.streamStarts)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"server_name":"lb-one"`) {
		t.Fatalf("starts: %d %s", rr.Code, rr.Body)
	}
}

func TestEngineConnID(t *testing.T) {
	id := engineConnID(12, "a-b_C")
	if srv, sess, ok := parseEngineConnID(id); !ok || srv != 12 || sess != "a-b_C" {
		t.Fatalf("%s: %d %s %v", id, srv, sess, ok)
	}
	for _, bad := range []string{"", "e", "e12", "e12:", "ex:abc", "3f2a-uuid", "e-1:x"} {
		if _, _, ok := parseEngineConnID(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	if channelLayout(6) != "5.1" || channelLayout(3) != "3 channels" || codecName("vp9") != "VP9" {
		t.Fatal("names")
	}
}

func (f *fakeEngine2) LivePictures() (bool, map[int64]time.Time) {
	at := map[int64]time.Time{}
	for id := range f.pics {
		at[id] = time.Now().Add(-12 * time.Second)
	}
	return !f.picsOff, at
}
func (f *fakeEngine2) LivePicture(id int64) ([]byte, time.Time, bool) {
	b, ok := f.pics[id]
	return b, time.Now().Add(-12 * time.Second), ok
}
