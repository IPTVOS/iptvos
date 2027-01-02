package xtream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// command queues a command as the panel does.
func (p *playerPanel) command(u *store.User, kind string, stream *int64, after time.Duration) *store.BoxCommand {
	p.Helper()
	c, err := p.st.SendBoxCommand(context.Background(), u.ID, kind, stream, "", nil, after)
	if err != nil {
		p.Fatal(err)
	}
	if err := BoxCommandSent(context.Background(), p.h.c, u.ID); err != nil {
		p.Fatal(err)
	}
	return c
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

// A protocol client is handed each command once, as the event boxes know, a
// mass action's only when its turn has come; what it confirms is noted, and a
// box with nothing to do hears exactly what it always did.
func TestBoxCommandEvents(t *testing.T) {
	p := boxPanel(t)
	one, two := p.channel("cmd-one", 0, false), p.channel("cmd-two", 0, false)
	box, other := p.line("mag", "", one, two), p.line("mag", "", one)
	call, callOther := p.portal(box), p.portal(other)
	p.empty(call, pollEvents)

	reload := p.command(box, "reload", nil, 0)
	p.command(box, "channel", &two, 0)
	later := p.command(box, "restart", nil, time.Hour)
	p.empty(callOther, pollEvents)
	var ev, in boxEvent
	call(pollEvents, &ev)
	if ev.Msgs != 1 || ev.ID != boxCmdEventID|reload.ID || ev.Event != "reload_portal" || ev.NeedConfirm != 0 || ev.Msg != "" {
		t.Fatalf("reload: %+v", ev)
	}
	if err := json.Unmarshal(ev.Data, &in); err != nil || in.Event != "reload_portal" || in.ID != ev.ID {
		t.Errorf("in data: %+v %v", in, err)
	}
	if got := p.states(box); got != "reload:sent channel:waiting restart:waiting " {
		t.Errorf("after the first poll: %s", got)
	}
	p.empty(call, "type=watchdog&action=confirm_event&event_active_id="+strconv.FormatInt(ev.ID, 10))
	if call(pollEvents, &ev); ev.Event != "play_channel" || ev.Msg != "2" {
		t.Errorf("open a channel by its number: %+v", ev)
	}
	p.empty(call, pollEvents) // the restart's turn has not come
	call = p.portal(box)      // the box started again
	p.empty(call, pollEvents)
	if got := p.states(box); got != "reload:confirmed channel:sent restart:waiting " {
		t.Errorf("after confirming: %s", got)
	}
	p.empty(call, "type=watchdog&action=confirm_event&event_active_id="+strconv.FormatInt(boxCmdEventID|later.ID, 10)) // not taken: nothing to confirm
	p.empty(callOther, "type=watchdog&action=confirm_event&event_active_id="+strconv.FormatInt(ev.ID, 10))             // another line's

	p.insert(`UPDATE box_commands SET not_before = now() - interval '1 second' WHERE id = $1`, later.ID)
	if call(pollEvents, &ev); ev.Event != "reboot" || ev.ID != boxCmdEventID|later.ID {
		t.Errorf("restart: %+v", ev)
	}
	p.empty(call, pollEvents) // once, whatever the box does next
	p.empty(p.portal(box), pollEvents)
	if got := p.states(box); got != "reload:confirmed channel:sent restart:sent " {
		t.Errorf("at the end: %s", got)
	}
}

// A message comes before a command, a command that ran out is never handed
// out, and a channel the line lost meanwhile is not opened.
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
	if call("type=watchdog&action=get_events&event_active_id=0", &ev); ev.Event != "reload_portal" {
		t.Errorf("then: %+v", ev)
	}

	p.command(box, "channel", &one, 0)
	if err := p.st.DeleteStream(context.Background(), one); err != nil {
		t.Fatal(err)
	}
	p.empty(call, pollEvents)
	if got := p.states(box); got != "restart:offline reload:sent channel:too_old " {
		t.Errorf("a channel the line lost: %s", got)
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
	p.command(box, "channel", &one, 0)
	quiet(ping + "&messages=1") // a page loaded before the panel knew commands
	if got := p.states(box); got != "channel:too_old " {
		t.Errorf("an old page asked: %s", got)
	}
	var out struct {
		Command struct {
			ID       int64  `json:"id"`
			Kind     string `json:"kind"`
			StreamID int64  `json:"stream_id"`
		}
	}
	w := p.do("GET", ping+"&messages=1&commands=1", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Command.Kind != "channel" || out.Command.StreamID != one {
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
	if w := p.do("GET", ping+"&commands=1", nil); w.Code != http.StatusOK {
		t.Fatalf("restart: %d %s", w.Code, w.Body)
	}
	done(restart.ID, "unsupported") // an emulator without the box's restart
	if got := p.states(box); got != "channel:confirmed restart:too_old " {
		t.Errorf("a box that cannot restart: %s", got)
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
	if len(out.Channels) != 2 || out.Channels[0].StreamID != a || out.Channels[1].StreamID != b || out.Channels[0].Num == 0 {
		t.Errorf("channels (the name's start first, accents apart, none of another line): %+v", out.Channels)
	}
	if len(out.Movies) != 1 || out.Movies[0].StreamID != movieOffset+ids["a"] || len(out.Series) != 1 {
		t.Errorf("titles of a line that shows adult ones: %+v %+v", out.Movies, out.Series)
	}
	p.setLine(box, `adult_mode = 'pin'`)
	if search("arzt"); len(out.Movies) != 1 || out.Movies[0].Name != "Arzt im Dienst" || len(out.Series) != 0 {
		t.Errorf("titles of a line with a PIN: %+v %+v", out.Movies, out.Series)
	}
	if search("zzz"); len(out.Channels)+len(out.Movies)+len(out.Series) != 0 {
		t.Errorf("nothing: %+v", out)
	}
	w := p.do("GET", "/api/line/search?"+creds.Encode()+"&q=ar&limit=1", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Channels) != 1 {
		t.Errorf("limit: %s", w.Body)
	}
}
