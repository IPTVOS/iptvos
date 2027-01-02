package xtream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// command queues a command as the panel does.
func (p *playerPanel) command(u *store.User, kind string, stream *int64, after time.Duration) *store.BoxCommand {
	p.Helper()
	c, err := p.st.SendBoxCommand(context.Background(), u.ID, kind, stream, "", nil, after, "")
	if err != nil {
		p.Fatal(err)
	}
	if err := BoxCommandSent(context.Background(), p.h.c, u.ID, c.NotBefore); err != nil {
		p.Fatal(err)
	}
	return c
}

// age moves the line's commands into the past, as if d had gone by.
func (p *playerPanel) age(u *store.User, d time.Duration) {
	p.Helper()
	if _, err := p.pool.Exec(context.Background(), `UPDATE box_commands SET created_at = created_at - $2::interval, not_before = not_before - $2::interval,
		expires_at = expires_at - $2::interval, taken_at = taken_at - $2::interval WHERE user_id = $1`, u.ID, d.String()); err != nil {
		p.Fatal(err)
	}
	if err := BoxCommandsChanged(context.Background(), p.h.c, u.ID); err != nil {
		p.Fatal(err)
	}
}

// states are the states of the line's commands, oldest first.
func (p *playerPanel) states(u *store.User) string {
	p.Helper()
	list, err := p.st.BoxCommands(context.Background(), u.ID)
	if err != nil {
		p.Fatal(err)
	}
	out := ""
	for i := len(list) - 1; i >= 0; i-- {
		out += list[i].Kind + ":" + list[i].State + " "
	}
	return out
}

// boxSignIn signs the panel's own portal in as a box; the answer is its ping
// address and its credentials.
func (p *playerPanel) boxSignIn(box *store.User) (ping string, creds url.Values) {
	p.Helper()
	ctx := context.Background()
	devs, err := p.st.LineDevices(ctx, box.ID)
	if err != nil {
		p.Fatal(err)
	}
	tok, err := p.st.EnsurePortalToken(ctx, box)
	if err != nil {
		p.Fatal(err)
	}
	w := p.do("POST", "/s/"+tok+"/stb/api/login", url.Values{"mac": {devs[0].MAC}, "sn": {"B1"}, "model": {"MAG250"}, "device_id": {"d1"}})
	var in struct{ Username, Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &in); err != nil || in.Token == "" {
		p.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	creds = url.Values{"username": {in.Username}, "password": {in.Token}}
	return "/stb/api/ping?" + creds.Encode(), creds
}

// A protocol client is handed each command once, as the event boxes know;
// what it confirms is noted, and a box with nothing to do hears exactly what
// it always did.
func TestBoxCommandEvents(t *testing.T) {
	p := boxPanel(t)
	one, two := p.channel("cmd-one", 0, false), p.channel("cmd-two", 0, false)
	box, other := p.line("mag", "", one, two), p.line("mag", "", one)
	call, callOther := p.portal(box), p.portal(other)
	p.empty(call, pollEvents)

	reload := p.command(box, "reload", nil, 0)
	p.empty(callOther, pollEvents)
	var ev, in boxEvent
	call(pollEvents, &ev)
	if ev.Msgs != 1 || ev.ID != boxCmdEventID|reload.ID || ev.Event != "reload_portal" || ev.NeedConfirm != 0 || ev.Msg != "" {
		t.Fatalf("reload: %+v", ev)
	}
	if err := json.Unmarshal(ev.Data, &in); err != nil || in.Event != "reload_portal" || in.ID != ev.ID {
		t.Errorf("in data: %+v %v", in, err)
	}
	p.empty(call, pollEvents) // once, whatever the box does next
	if got := p.states(box); got != "reload:sent " {
		t.Errorf("after the first poll: %s", got)
	}
	p.empty(callOther, "type=watchdog&action=confirm_event&event_active_id="+strconv.FormatInt(ev.ID, 10)) // another line's
	if got := p.states(box); got != "reload:sent " {
		t.Errorf("confirmed by another line: %s", got)
	}
	p.empty(call, "type=watchdog&action=confirm_event&event_active_id="+strconv.FormatInt(ev.ID, 10))
	p.command(box, "channel", &two, 0)
	if call(pollEvents, &ev); ev.Event != "play_channel" || ev.Msg != "2" {
		t.Errorf("open a channel by its number: %+v", ev)
	}
	restart := p.command(box, "restart", nil, 0)
	call = p.portal(box) // the box started again
	if call(pollEvents, &ev); ev.Event != "reboot" || ev.ID != boxCmdEventID|restart.ID {
		t.Errorf("restart: %+v", ev)
	}
	p.empty(p.portal(box), pollEvents)
	if got := p.states(box); got != "reload:confirmed channel:sent restart:sent " {
		t.Errorf("at the end: %s", got)
	}

	// an id with no room beside the messages' is not sent as an event
	p.age(box, time.Hour)
	p.insert(`INSERT INTO box_commands (id, user_id, kind, expires_at) VALUES ($1, $2, 'reload', now() + interval '10 minutes')`, int64(boxCmdEventID)+5, box.ID)
	p.empty(p.portal(box), pollEvents)
	if got := p.states(box); got != "reload:confirmed channel:sent restart:sent reload:too_old " {
		t.Errorf("an id beyond the events' room: %s", got)
	}
}

// One command waits per line; the same kind comes again only after its gap,
// counted from when the last one was due or taken; a command can be
// withdrawn until a box took it.
func TestBoxCommandGaps(t *testing.T) {
	p := boxPanel(t)
	ctx := context.Background()
	one, two := p.channel("gap-one", 0, false), p.channel("gap-two", 0, false)
	box := p.line("mag", "", one, two)
	call := p.portal(box)
	send := func(kind string, stream *int64) error {
		c, err := p.st.SendBoxCommand(ctx, box.ID, kind, stream, "", nil, 0, "")
		if err == nil {
			err = BoxCommandSent(ctx, p.h.c, box.ID, c.NotBefore)
		}
		return err
	}
	take := func(want string) {
		t.Helper()
		var ev boxEvent
		if call(pollEvents, &ev); ev.Event != want {
			t.Fatalf("event %q, want %q", ev.Event, want)
		}
	}
	if err := send("channel", &one); err != nil {
		t.Fatal(err)
	}
	for _, kind := range store.BoxCommandKinds { // not a second one of any kind, whatever the channel
		if err := send(kind, &two); err != store.ErrBoxCommandWaiting {
			t.Errorf("%s while one waits: %v", kind, err)
		}
	}
	take("play_channel")
	if err := send("channel", &two); err != store.ErrBoxCommandRecent {
		t.Errorf("zapping the box: %v", err)
	}
	if err := send("reload", nil); err != nil {
		t.Errorf("another kind: %v", err)
	}
	take("reload_portal")
	p.age(box, time.Minute)
	if err := send("reload", nil); err != store.ErrBoxCommandRecent {
		t.Errorf("a reload a minute after the last: %v", err)
	}
	if err := send("channel", &two); err != nil {
		t.Errorf("a channel a minute after the last: %v", err)
	}
	take("play_channel")

	// the restart of a mass action whose turn came 20 minutes after it was sent: the gap counts from the turn
	first := p.command(box, "restart", nil, 20*time.Minute)
	p.age(box, 20*time.Minute+time.Second)
	take("reboot")
	if err := send("restart", nil); err != store.ErrBoxCommandRecent {
		t.Errorf("a restart right after the box took one sent 20 minutes ago: %v", err)
	}
	p.age(box, 9*time.Minute)
	if err := send("restart", nil); err != store.ErrBoxCommandRecent {
		t.Errorf("9 minutes later: %v", err)
	}
	p.age(box, 2*time.Minute)
	if err := send("restart", nil); err != nil {
		t.Errorf("11 minutes later: %v", err)
	}

	// withdrawn: the box never gets it, and it does not count for the gap
	list, _ := p.st.BoxCommands(ctx, box.ID)
	if done, err := p.st.CancelBoxCommand(ctx, box.ID, list[0].ID); err != nil || !done {
		t.Fatalf("withdraw: %v %v", done, err)
	}
	if done, _ := p.st.CancelBoxCommand(ctx, box.ID, first.ID); done {
		t.Error("a command the box took was withdrawn")
	}
	_ = BoxCommandsChanged(ctx, p.h.c, box.ID)
	p.empty(call, pollEvents)
	if err := send("restart", nil); err != nil {
		t.Errorf("after withdrawing: %v", err)
	}
	if got := p.states(box); got != "channel:sent reload:sent channel:sent restart:sent restart:cancelled restart:waiting " {
		t.Errorf("states: %s", got)
	}
}

// While a mass action spreads, a box that asks before its turn costs no
// query: the panel knows from Redis when the turn comes.
func TestBoxCommandTurn(t *testing.T) {
	p := boxPanel(t)
	box := p.line("mag", "")
	call := p.portal(box)
	c := p.command(box, "reload", nil, time.Hour)
	p.empty(call, pollEvents)
	// due in the database, but the key still names the turn: the box is told nothing, so the database was not asked
	p.insert(`UPDATE box_commands SET not_before = now() - interval '1 second' WHERE id = $1`, c.ID)
	p.empty(call, pollEvents)
	if err := BoxCommandSent(context.Background(), p.h.c, box.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	var ev boxEvent
	if call(pollEvents, &ev); ev.Event != "reload_portal" {
		t.Errorf("at its turn: %+v", ev)
	}
	// a key that ran out is read from the database again
	next := p.command(box, "restart", nil, 0)
	_ = BoxCommandsChanged(context.Background(), p.h.c, box.ID)
	if call(pollEvents, &ev); ev.ID != boxCmdEventID|next.ID {
		t.Errorf("without the key: %+v", ev)
	}
}

// A message comes before a command and no command comes while it is on the
// screen; a command that ran out is never handed out, and a channel the line
// lost meanwhile is not opened and says so.
func TestBoxCommandOrderAndExpiry(t *testing.T) {
	p := boxPanel(t)
	one := p.channel("cmd-gone", 0, false)
	box := p.line("mag", "", one)
	call := p.portal(box)
	old := p.command(box, "restart", nil, 0)
	p.insert(`UPDATE box_commands SET created_at = now() - interval '1 hour', not_before = now() - interval '1 hour', expires_at = now() - interval '1 minute' WHERE id = $1`, old.ID)
	p.empty(call, pollEvents) // a box switched on too late does not restart
	if got := p.states(box); got != "restart:offline " {
		t.Errorf("a command nobody took: %s", got)
	}

	p.command(box, "reload", nil, 0)
	p.send(box, "Read this first", time.Hour)
	var ev boxEvent
	if call(pollEvents, &ev); ev.Event != "send_msg" {
		t.Errorf("first: %+v", ev)
	}
	p.empty(call, "type=watchdog&action=get_events&event_active_id="+strconv.FormatInt(ev.ID, 10)) // the viewer still reads
	p.empty(call, "type=watchdog&action=get_events")                                               // a client that does not say what it shows
	if got := p.states(box); got != "restart:offline reload:waiting " {
		t.Errorf("while the message is on the screen: %s", got)
	}
	if call("type=watchdog&action=get_events&event_active_id=0", &ev); ev.Event != "reload_portal" {
		t.Errorf("then: %+v", ev)
	}

	p.command(box, "channel", &one, 0)
	if err := p.st.DeleteStream(context.Background(), one); err != nil {
		t.Fatal(err)
	}
	p.empty(call, pollEvents)
	if got := p.states(box); got != "restart:offline reload:sent channel:gone " {
		t.Errorf("a channel the line lost: %s", got)
	}
}

// A box is on when it gave a sign of life a moment ago, whichever way it asks.
func TestBoxOnline(t *testing.T) {
	p := boxPanel(t)
	ctx := context.Background()
	app, box, off := p.line("mag", ""), p.line("mag", ""), p.line("mag", "")
	p.portal(off) // signed in, never asked
	p.empty(p.portal(app), pollEvents)
	ping, _ := p.boxSignIn(box)
	p.do("GET", ping+"&messages=1&commands=1", nil)
	for u, want := range map[*store.User]string{app: "events", box: "portal", off: ""} {
		if on, mode := BoxOnline(ctx, p.h.c, u.ID); on != (want != "") || mode != want {
			t.Errorf("%s: on %v as %q, want %q", u.Username, on, mode, want)
		}
	}
	if left := p.h.c.KVTTL(ctx, boxSeenKey(box.ID)); left <= 0 || left > BoxSeenFor {
		t.Errorf("the sign of life lasts %s", left)
	}
}

// The panel's own portal takes commands with its ping and says what it did
// with them; a page older than the commands is told nothing, and the sender
// sees that it asked.
func TestBoxCommandByPing(t *testing.T) {
	p := boxPanel(t)
	one := p.channel("cmd-ping", 0, false)
	box := p.line("mag", "", one)
	ping, creds := p.boxSignIn(box)
	quiet := func(target string) {
		t.Helper()
		if w := p.do("GET", target, nil); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
			t.Errorf("ping: %d %s", w.Code, w.Body)
		}
	}
	quiet(ping + "&messages=1&commands=1")
	sent := p.command(box, "channel", &one, 0)
	quiet(ping + "&messages=1&commands=wait") // a message or a PIN entry is open
	if got := p.states(box); got != "channel:waiting " {
		t.Errorf("a page that waits: %s", got)
	}
	quiet(ping + "&messages=1") // a page loaded before the panel knew commands
	if got := p.states(box); got != "channel:too_old " {
		t.Errorf("an old page asked: %s", got)
	}
	var out struct {
		Command struct {
			ID       int64  `json:"id"`
			Kind     string `json:"kind"`
			StreamID int64  `json:"stream_id"`
			Created  int64  `json:"created"`
		}
	}
	w := p.do("GET", ping+"&messages=1&commands=1", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Command.Kind != "channel" || out.Command.StreamID != one || out.Command.Created != sent.CreatedAt.Unix() {
		t.Fatalf("command: %d %s", w.Code, w.Body)
	}
	quiet(ping + "&messages=1&commands=1")
	if got := p.states(box); got != "channel:sent " {
		t.Errorf("taken: %s", got)
	}
	done := func(id int64, result string) int {
		body := url.Values{"id": {strconv.FormatInt(id, 10)}, "result": {result}}
		for k, v := range creds {
			body[k] = v
		}
		return p.do("POST", "/stb/api/command", body).Code
	}
	if c := done(out.Command.ID, "maybe"); c != http.StatusBadRequest {
		t.Errorf("an answer the panel does not know: %d", c)
	}
	if c := done(out.Command.ID, "done"); c != http.StatusNoContent {
		t.Errorf("done: %d", c)
	}
	done(out.Command.ID, "unsupported") // said once
	if got := p.states(box); got != "channel:confirmed " {
		t.Errorf("confirmed: %s", got)
	}
	if c := p.do("POST", "/stb/api/command", url.Values{"username": creds["username"], "password": {"stb.wrong"}, "id": {"1"}, "result": {"done"}}).Code; c != http.StatusUnauthorized {
		t.Errorf("without a session: %d", c)
	}

	restart := p.command(box, "restart", nil, 0)
	p.send(box, "The box restarts in a moment", time.Hour)
	if w := p.do("GET", ping+"&messages=1&commands=1", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"message"`) {
		t.Fatalf("the message first, alone: %d %s", w.Code, w.Body)
	}
	if w := p.do("GET", ping+"&messages=1&commands=1", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"restart"`) {
		t.Fatalf("restart: %d %s", w.Code, w.Body)
	}
	done(restart.ID, "unsupported") // an emulator without the box's restart
	p.age(box, time.Minute)
	gone := p.command(box, "channel", &one, 0)
	p.do("GET", ping+"&commands=1", nil)
	done(gone.ID, "gone") // not in the list the box has
	if got := p.states(box); got != "channel:confirmed restart:too_old channel:gone " {
		t.Errorf("what a box cannot do: %s", got)
	}
}

// What the viewer chose on a box is kept for that box; values the portal does
// not offer are refused.
func TestBoxSettings(t *testing.T) {
	p := boxPanel(t)
	box, other := p.line("mag", ""), p.line("mag", "")
	_, creds := p.boxSignIn(box)
	_, otherCreds := p.boxSignIn(other)
	read := func(c url.Values) map[string]string {
		t.Helper()
		var out struct {
			Settings map[string]string `json:"settings"`
			Offset   *int              `json:"tz_offset"`
		}
		w := p.do("GET", "/stb/api/settings?"+c.Encode(), nil)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Settings == nil || out.Offset == nil {
			t.Fatalf("settings: %d %s", w.Code, w.Body)
		}
		return out.Settings
	}
	save := func(v url.Values) int {
		for k, val := range creds {
			v[k] = val
		}
		return p.do("POST", "/stb/api/settings", v).Code
	}
	if got := read(creds); len(got) != 0 {
		t.Errorf("a new box: %v", got)
	}
	if c := save(url.Values{"lang": {"xx"}}); c != http.StatusBadRequest {
		t.Errorf("an unknown language: %d", c)
	}
	if c := save(url.Values{"lang": {"de"}, "audio": {"tr"}, "subs": {"off"}, "view": {"large"}, "clock": {"12"}, "zone": {"panel"}, "aspect": {"zoom"}, "more": {"x"}}); c != http.StatusOK {
		t.Fatalf("save: %d", c)
	}
	want := "map[aspect:zoom audio:tr clock:12 lang:de subs:off view:large zone:panel]"
	if got := fmt.Sprint(read(creds)); got != want {
		t.Errorf("kept: %s", got)
	}
	if c := save(url.Values{"lang": {"fr"}}); c != http.StatusOK {
		t.Fatalf("save again: %d", c)
	}
	if got := fmt.Sprint(read(creds)); got != "map[lang:fr]" {
		t.Errorf("what is left out is reset: %s", got)
	}
	if got := read(otherCreds); len(got) != 0 {
		t.Errorf("another box: %v", got)
	}
	if c := p.do("GET", "/stb/api/settings?username="+creds.Get("username")+"&password=stb.wrong", nil).Code; c != http.StatusUnauthorized {
		t.Errorf("without a session: %d", c)
	}
}

// The search finds what the line can watch by a part of its name, without
// regard to case and accents, a few of each kind; adult entries only for a
// line that shows them without a PIN.
func TestLineSearch(t *testing.T) {
	p := boxPanel(t)
	a, b, c, hidden := p.channel("search-a", 0, false), p.channel("search-b", 0, false), p.channel("search-c", 0, false), p.channel("search-d", 0, false)
	for id, name := range map[int64]string{a: "Ärzte Kanal", b: "Der Arztbesuch", c: "Sport", hidden: "Arztfilm fremd"} {
		if _, err := p.pool.Exec(context.Background(), `UPDATE streams SET name = $2 WHERE id = $1`, id, name); err != nil {
			t.Fatal(err)
		}
	}
	box := p.line("mag", "", a, b, c)
	_, ids := p.library("movie", false, []store.RemoteTitle{
		{Key: "a", Title: "Arzt im Dienst", URL: "https://files.example.com/1.mkv"},
		{Key: "b", Title: "Ein Sommer", URL: "https://files.example.com/2.mkv"},
	}, box)
	p.library("series", true, []store.RemoteTitle{{Key: "x", Title: "Arzt bei Nacht",
		Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "https://files.example.com/3.mkv"}}}}, box)
	_, creds := p.boxSignIn(box)
	type hit struct {
		Name     string `json:"name"`
		StreamID int64  `json:"stream_id"`
		Num      int    `json:"num"`
	}
	var out struct{ Channels, Movies, Series []hit }
	search := func(q string) {
		t.Helper()
		out.Channels, out.Movies, out.Series = nil, nil, nil
		w := p.do("GET", "/api/line/search?"+creds.Encode()+"&q="+url.QueryEscape(q), nil)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Channels == nil || out.Movies == nil || out.Series == nil {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	search("a")
	if len(out.Channels)+len(out.Movies) != 0 {
		t.Errorf("one letter: %+v", out)
	}
	search("ARZ")
	if len(out.Channels) != 2 || out.Channels[0].StreamID != a || out.Channels[1].StreamID != b {
		t.Errorf("channels (the name's start first, accents apart, none of another line): %+v", out.Channels)
	}
	if len(out.Movies) != 1 || out.Movies[0].StreamID != movieOffset+ids["a"] || len(out.Series) != 1 {
		t.Errorf("titles of a line that shows adult ones: %+v %+v", out.Movies, out.Series)
	}
	p.setLine(box, `adult_mode = 'pin'`)
	if search("arzt"); len(out.Movies) != 1 || out.Movies[0].Name != "Arzt im Dienst" || len(out.Series) != 0 {
		t.Errorf("titles of a line with a PIN: %+v %+v", out.Movies, out.Series)
	}
	// the line's age lock: a held title is found once the player says the PIN was entered
	p.insert(`UPDATE vod_items SET age = 16 WHERE id = $1`, ids["a"])
	p.h.vod.Invalidate()
	p.setLine(box, `adult_mode = 'pin', age_pin = 12`)
	if search("arzt"); len(out.Movies) != 0 {
		t.Errorf("a title the age lock holds: %+v", out.Movies)
	}
	if search("arzt&unlocked=1"); len(out.Movies) != 0 {
		t.Errorf("unlocked is a word of the search: %+v", out.Movies)
	}
	w := p.do("GET", "/api/line/search?"+creds.Encode()+"&q=arzt&unlocked=1", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Movies) != 1 {
		t.Errorf("after the PIN: %v %s", err, w.Body)
	}
	p.setLine(box, `adult_mode = 'pin', age_pin = 0`)
	if search("zzz"); len(out.Channels)+len(out.Movies)+len(out.Series) != 0 {
		t.Errorf("nothing: %+v", out)
	}
	w = p.do("GET", "/api/line/search?"+creds.Encode()+"&q=ar&limit=1", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Channels) != 1 {
		t.Errorf("limit: %s", w.Body)
	}
	// a line may ask so many times a minute, a script is told to slow down
	code := 0
	for i := 0; i < searchPerMinute && code != http.StatusTooManyRequests; i++ {
		code = p.do("GET", "/api/line/search?"+creds.Encode()+"&q=zz", nil).Code
	}
	if code != http.StatusTooManyRequests {
		t.Errorf("a line that asks more than %d times a minute: %d", searchPerMinute, code)
	}
	if c := p.do("GET", "/api/line/search?"+creds.Encode()+"&q=z", nil).Code; c != http.StatusOK {
		t.Errorf("one letter is not counted: %d", c)
	}
}
