package xtream

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// playerHarness runs portal/app.js in Node as a box (or a browser) that is
// signed in: a stub page, a clock the script moves and a panel that answers
// from the scenario. The script drives it with keys and prints what it saw.
const playerHarness = `
const fs = require('fs'), vm = require('vm');
const sc = JSON.parse(process.argv[2]);
const doc = {}, els = {}, log = { played: [], sent: [] };
const el = (id) => els[id] || (els[id] = { style: {}, innerHTML: '', className: '', on: {}, attr: {},
  addEventListener(n, f) { this.on[n] = f; }, removeEventListener() {}, getAttribute(n) { return this.attr[n]; }, removeAttribute(n) { delete this.attr[n]; },
  load() {}, pause() { this.paused = true; }, play() { this.paused = false; } });
Object.defineProperty(el('vid'), 'src', { set(u) { this.attr.src = u; log.played.push(u); } });
let session = 'tok', clock = 0, timers = [], seq = 0, key;
const every = [];
const setTimeout = (f, ms) => { timers.push({ id: ++seq, at: clock + (ms || 0), f }); return seq; };
const clearTimeout = (id) => { timers = timers.filter((t) => t.id !== id); };
const pass = (ms) => { // moves the clock, timers in their order; then what runs every minute, for a scenario with messages
  if ((sc.messages || sc.commands) && ms === 60000) for (const e of every) if (e.ms === ms) e.f();
  const end = clock + ms;
  for (;;) {
    timers.sort((a, b) => a.at - b.at);
    if (!timers.length || timers[0].at > end) break;
    const t = timers.shift(); clock = t.at; t.f();
  }
  clock = end;
};
// sc.age: what is adult here is held by the line's age lock instead
const answer = (url, body) => {
  const a = reply(url, body);
  return sc.age ? [a[0], JSON.parse(JSON.stringify(a[1]).replace(/"is_adult":"1"/g, '"age_lock":"1"'))] : a;
};
const reply = (url, body) => {
  const q = new URL(url, 'http://tv.example').searchParams;
  if (url.includes('/stb/api/login')) return [200, { username: 'u', password: 'p', token: session }];
  if (url.includes('/stb/api/ping')) {
    if (q.get('password') !== session) return [401, { error: { code: 'error.stb_session', message: 'signed out' } }];
    if (q.get('messages') === '1' && (sc.messages || []).length) return [200, { message: { id: 1, text: sc.messages.shift() } }];
    if (q.get('commands') === 'wait' && (sc.commands || []).length && clock >= (sc.commandsAt || 0)) log.sent.push('waits');
    return [200, q.get('commands') === '1' && (sc.commands || []).length && clock >= (sc.commandsAt || 0) ? { command: sc.commands.shift() } : {}];
  }
  const form = new URLSearchParams(body || '');
  if (url.includes('/stb/api/command')) { log.sent.push('command ' + form.get('id') + ' ' + form.get('result')); return [204, null]; }
  if (url.includes('/stb/api/settings')) {
    if (!body) return [200, { settings: sc.settings || {}, tz_offset: sc.tz || 0 }];
    form.delete('username'); form.delete('password'); log.sent.push('settings ' + form.toString());
    return [200, {}];
  }
  if (url.includes('/api/line/cards')) { if (sc.cards) log.sent.push('card ' + q.get('channel')); return [200, { card: (sc.cards || []).shift() || null }]; }
  if (url.includes('/api/line/search')) { log.sent.push('search ' + q.get('q')); return [200, sc.found || {}]; }
  if (url.includes('adult/pin')) { log.sent.push('pin ' + form.get('pin') + '>' + form.get('new_pin')); return [200, { ok: true }]; }
  if (url.includes('/api/line/progress')) return [200, sc.progress || {}];
  if (url.includes('adult/unlock')) {
    const pin = new URLSearchParams(body).get('pin'); log.sent.push(pin);
    return pin === sc.pin ? [200, { ok: true }] : [403, { error: { code: 'error.adult_pin_wrong', message: 'wrong' } }];
  }
  if (!url.includes('player_api.php')) return [200, {}];
  switch (q.get('action')) {
    case null: return [200, { user_info: { auth: 1, max_connections: '1', active_cons: '0', adult_mode: sc.pin && !sc.age ? 'pin' : 'allow', age_pin: sc.age || 0, adult_pin_set: !!sc.pin && !sc.nopin, lang: sc.lang || 'en' } }];
    case 'get_live_categories': case 'get_vod_categories': return [200, [{ category_id: '1', category_name: 'One' }]];
    case 'get_live_streams': if (clock >= sc.changedAt) return [200, [{ stream_id: 9, num: 1, name: 'Nine', category_id: '1' }]]; return [200, [{ stream_id: 7, num: 1, name: 'Seven', category_id: '1', tv_archive: 1 }, { stream_id: 8, num: 2, name: 'Eight', category_id: '1', is_adult: '1' }]];
    case 'get_vod_streams': return [200, [{ stream_id: 70, name: 'Plain film', category_id: '1' }, { stream_id: 80, name: 'Late film', category_id: '1', is_adult: '1' }]];
    case 'get_series_categories': return [200, [{ category_id: '2', category_name: 'Two' }]];
    case 'get_series': return [200, [{ series_id: 71, name: 'Plain show', category_id: '2', is_adult: '0' }, { series_id: 81, name: 'Late show', category_id: '2', is_adult: '1' }]];
    case 'get_series_info': return [200, { info: { name: q.get('series_id') === '81' ? 'Late show' : 'Plain show', is_adult: q.get('series_id') === '81' ? '1' : '0' }, episodes: {} }];
    case 'get_vod_info': if (sc.versions && q.get('vod_id') === '70') return [200, { info: { name: 'Plain film' }, movie_data: { stream_id: 70 }, versions: sc.versions }];
      return [200, { info: { name: q.get('vod_id') === '80' ? 'Late film' : 'Plain film' }, movie_data: { stream_id: q.get('vod_id'), is_adult: q.get('vod_id') === '80' ? '1' : '0' } }];
    case 'get_simple_data_table': return [200, { epg_listings: [{ start_timestamp: '1000', stop_timestamp: '2800', title: '', has_archive: 1 }] }];
  }
  return [200, {}];
};
function XHR() {}
XHR.prototype.open = function (m, u) { this.url = u; };
XHR.prototype.setRequestHeader = function () {};
XHR.prototype.send = function (b) { const [st, d] = answer(this.url, b); this.readyState = 4; this.status = st; this.responseText = d === null ? '' : JSON.stringify(d); this.onreadystatechange(); };
const kept = {};
const win = { PORTAL: {}, innerWidth: 1280, innerHeight: 720, addEventListener() {}, localStorage: { getItem: (k) => (k in kept ? kept[k] : null), setItem(k, v) { kept[k] = v; } }, atob: (s) => Buffer.from(s, 'base64').toString('binary') };
if (sc.box) win.gSTB = { Play(u) { log.played.push(u); }, Stop() {}, Pause() {}, Continue() {}, InitPlayer() {}, SetPosTime(p) { if (sc.pos) log.sent.push('seek ' + p); }, GetPosTime: () => sc.pos || 0, GetMediaLen: () => (sc.pos ? 6000 : 0), SetPIG() {}, SetViewport() {}, GetDeviceMacAddress: () => '00:1A:79:00:00:01',
  // as the box API's documentation writes them: the tracks as a list that is no JSON
  GetAudioPIDs: () => '[{pid:114, lang:["rus", "ru"]}, {pid:115, lang:["eng", ""]}]', GetAudioPID: () => 114, SetAudioPID(p) { log.sent.push('audio ' + p); },
  GetSubtitlePIDs: () => '[{pid:201, lang:["deu", "de"]}]', GetSubtitlePID: () => 201, SetSubtitlePID(p) { log.sent.push('subs ' + p); }, SetSubtitles(on) { log.sent.push('subtitles ' + on); },
  SetAudioLangs(a, b) { log.sent.push('audio langs ' + a + ' ' + b); }, SetSubtitleLangs(a, b) { log.sent.push('subs langs ' + a + ' ' + b); }, SetAspect(a) { log.sent.push('aspect ' + a); },
  ExecAction(a) { log.sent.push('exec ' + a); } };
if (sc.norestart) delete win.gSTB.ExecAction;
Object.assign(doc, { getElementById: el, addEventListener(n, f) { if (n === 'keydown') key = f; }, cookie: '', documentElement: el('html'), body: el('body') });
const RealDate = Date, start = Date.now(); // the page's clock goes with the script's
const PageDate = function (...a) { return a.length ? new RealDate(...a) : new RealDate(start + clock); };
PageDate.now = () => start + clock;
const ctx = { window: win, document: doc, navigator: { language: 'en' }, location: { search: '?mac=00:1A:79:00:00:01', pathname: '/c/', protocol: 'http:', host: 'tv.example', reload() { log.sent.push('reload'); } },
  XMLHttpRequest: XHR, setInterval(f, ms) { every.push({ ms, f }); }, clearInterval() {}, setTimeout, clearTimeout, escape, Date: PageDate, JSON, Math, String, Number, Array, Object, RegExp, isFinite, parseInt, encodeURIComponent, decodeURIComponent };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[1], 'utf8'), ctx);
const K = { left: 37, up: 38, right: 39, down: 40, ok: 13, back: 8, red: 112, green: 113, yellow: 114, blue: 115, play: 82 };
const out = [];
for (const s of sc.steps) {
  if (typeof s === 'number') pass(s);
  else if (s.startsWith('event ')) win.stbEvent.onEvent(s.slice(6));
  else if (s === 'expire') session = 'new'; // the panel ended the session
  else if (s === 'look') out.push(el('app').innerHTML + ' ' + ['grid', 'chans', 'arch', 'query', 'found', 'set'].map((i) => el(i).innerHTML).join(' '));
  else if (s === 'message') out.push(el('message').innerHTML);
  else if (s === 'card') out.push(el('card').innerHTML);
  else for (const c of s.split(' ')) key({ keyCode: K[c] || c.charCodeAt(0), preventDefault() {} });
}
console.log(JSON.stringify({ played: log.played, sent: log.sent, looks: out }));
`

type playerRun struct {
	Played, Sent, Looks []string
}

func runPlayer(t *testing.T, sc map[string]any) playerRun {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	raw, _ := json.Marshal(sc)
	out, err := exec.Command(node, "-e", playerHarness, "portal/app.js", string(raw)).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var r playerRun
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return r
}

// A card lies over the live picture for its seconds: asked for a moment after
// a channel starts (not while zapping through) and then once a minute, as
// text, without touching what plays; leaving the channel takes it away.
func TestPortalCard(t *testing.T) {
	card := func(text string) map[string]any {
		return map[string]any{"id": 1, "text": text, "address": "example.com/renew", "seconds": 10, "position": "top"}
	}
	r := runPlayer(t, map[string]any{"box": true, "cards": []any{card("<b>Soon</b>"), nil, card("Again")},
		"steps": []any{"ok", "ok", "ok", 3000, "up", 7000, "card", 2000, "card", 11000, "card", 60000, "card", 50000, "card", "back", "card", 200000}})
	if want := []string{"card 8", "card 8", "card 8"}; !slices.Equal(r.Sent, want) {
		t.Errorf("asked %q, want %q", r.Sent, want)
	}
	if len(r.Played) != 4 { // the list, full screen, the next channel, the list again
		t.Errorf("played %q: a card starts nothing", r.Played)
	}
	if len(r.Looks) != 6 {
		t.Fatalf("looks %q", r.Looks)
	}
	for i, has := range []bool{false, true, false, false, true, false} {
		if got := r.Looks[i] != ""; got != has {
			t.Errorf("look %d: %q", i, r.Looks[i])
		}
	}
	if l := r.Looks[1]; !strings.Contains(l, "at-top") || !strings.Contains(l, "&lt;b&gt;Soon") || !strings.Contains(l, "example.com/renew") {
		t.Errorf("the card: %q", l)
	}
}

// A channel whose stream ends or does not open is asked for again as long as
// it is on; not once the viewer left it.
func TestPortalLiveComesBack(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "ok", "event 4", "event 1", 3500, "event 5", 6500, "event 4", "event 1", 9500}})
	if len(r.Played) != 4 {
		t.Errorf("played %q, want the channel four times", r.Played)
	}
	r = runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "ok", "event 1", "back", 60000}})
	if len(r.Played) != 1 {
		t.Errorf("after leaving: played %q", r.Played)
	}
}

// A box that is never switched off shows the channels as they are now: the
// list is asked for anew when Live TV is opened a while later.
func TestPortalChannelsAreCurrent(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "changedAt": 1000, "steps": []any{"ok", "look", "back", 60000, "ok", "look", "back", 600000, "ok", "look"}})
	if len(r.Looks) != 3 || !strings.Contains(r.Looks[0], "Seven") || !strings.Contains(r.Looks[1], "Seven") {
		t.Fatalf("the first minutes: %q", r.Looks)
	}
	if !strings.Contains(r.Looks[2], "Nine") || strings.Contains(r.Looks[2], "Seven") {
		t.Errorf("eleven minutes later: %q", r.Looks[2])
	}
}

// The wait grows while a channel breaks at once, starts anew after steady
// playback and with the channel the viewer picks.
func TestPortalLiveRetryPace(t *testing.T) {
	broken := []any{"ok", "ok"}
	for _, wait := range []int{3000, 6000, 9000} {
		broken = append(broken, "event 4", "event 1", wait-100, "look", 200, "look")
	}
	r := runPlayer(t, map[string]any{"box": true, "steps": broken})
	if len(r.Played) != 4 {
		t.Errorf("a channel that breaks at once: played %q", r.Played)
	}
	r = runPlayer(t, map[string]any{"box": true, "steps": append(broken, "event 4", 31000, "event 1", 3100)})
	if len(r.Played) != 5 {
		t.Errorf("after 30 steady seconds: played %d times, want 5", len(r.Played))
	}
	r = runPlayer(t, map[string]any{"box": true, "steps": append(broken, "down", "ok", "event 1", 3100)})
	if len(r.Played) != 6 || !strings.HasSuffix(r.Played[5], "/8.ts") {
		t.Errorf("the next channel: played %q", r.Played)
	}
}

// A retry asks with the session that is valid then, and signs in again when
// the old one has ended.
func TestPortalLiveRetrySignsInAgain(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "ok", "expire", "event 5", 3100, "event 5", 6100, "event 5", 9100}})
	if n := len(r.Played); n != 4 || !strings.Contains(r.Played[n-1], "/u/new/7.ts") || !strings.Contains(r.Played[n-2], "/u/new/7.ts") {
		t.Errorf("played %q, want the new session from the second retry on", r.Played)
	}
}

// "Lock with PIN" covers series and "Continue watching".
func TestPortalAdultSeriesAndContinue(t *testing.T) {
	progress := map[string]any{}
	for _, k := range []string{"movie:70", "movie:80", "series:71", "series:81"} {
		progress[k] = map[string]any{"pos": 90, "dur": 3600, "at": 1}
	}
	for _, c := range []struct{ open, kind string }{{"right right ok", "show"}, {"right ok up", "film"}, {"right right ok up", "show"}} {
		r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "progress": progress, "steps": []any{c.open, "look", "yellow", "1 2 3 4 ok", "look"}})
		if len(r.Looks) != 2 || strings.Contains(r.Looks[0], "Late "+c.kind) || !strings.Contains(r.Looks[0], "Plain "+c.kind) || !strings.Contains(r.Looks[1], "Late "+c.kind) {
			t.Errorf("%s: before and after the PIN: %q", c.open, r.Looks)
		}
	}
}

// A channel number typed right before leaving the list starts nothing.
func TestPortalNumberAfterLeaving(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "1", "back", 5000}})
	if len(r.Played) != 0 {
		t.Errorf("played %q on the home screen", r.Played)
	}
}

// Catch-up on a box is MPEG-TS; in a browser HLS, which its video element
// (with hls.js) can play. The second OK/Play key goes on with it.
func TestPortalCatchup(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "green", "ok", "event 4", "ok", "look", "ok", "look"}})
	if len(r.Played) != 1 || !strings.Contains(r.Played[0], "/streaming/timeshift.php?") {
		t.Errorf("box: played %q", r.Played)
	}
	if len(r.Looks) != 2 || !strings.Contains(r.Looks[0], "Paused") || strings.Contains(r.Looks[1], "Paused") {
		t.Errorf("box: pause and go on show %q", r.Looks)
	}
	r = runPlayer(t, map[string]any{"box": false, "steps": []any{"ok", "green", "ok"}})
	if len(r.Played) != 1 || r.Played[0] != "http://tv.example/timeshift/u/tok/30/1000/7.m3u8?player=html" {
		t.Errorf("browser: played %q", r.Played)
	}
}

// A PIN has four to eight digits; the dialog waits for all of them.
func TestPortalPIN(t *testing.T) {
	for _, tc := range []struct {
		pin   string
		steps []any
		sent  string
	}{
		{"1234", []any{"ok", "yellow", "1 2 3 4", 2000, "look"}, "1234"},
		{"1234", []any{"ok", "yellow", "1 2 3 4 ok", "look"}, "1234"},
		{"123456", []any{"ok", "yellow", "1 2 3 4", 500, "5 6", 2000, "look"}, "123456"},
		{"12345678", []any{"ok", "yellow", "1 2 3 4 5 6 7 8", "look"}, "12345678"},
	} {
		r := runPlayer(t, map[string]any{"box": true, "pin": tc.pin, "steps": tc.steps})
		if strings.Join(r.Sent, ",") != tc.sent || !strings.Contains(r.Looks[0], "Eight") {
			t.Errorf("PIN %s: sent %q, shows %q", tc.pin, r.Sent, r.Looks)
		}
	}
}

// "Lock with PIN" covers the films as it does the channels.
func TestPortalAdultFilms(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "steps": []any{"right ok", "look", "yellow", "1 2 3 4 ok", "look"}})
	if len(r.Looks) != 2 || strings.Contains(r.Looks[0], "Late film") || !strings.Contains(r.Looks[0], "Plain film") || !strings.Contains(r.Looks[1], "Late film") {
		t.Errorf("films before and after the PIN: %q", r.Looks)
	}
}

// The line's age lock holds titles in every list, among the started ones and
// in the search until the same PIN is entered.
func TestPortalAgeLock(t *testing.T) {
	progress := map[string]any{}
	for _, k := range []string{"movie:70", "movie:80", "series:71", "series:81"} {
		progress[k] = map[string]any{"pos": 90, "dur": 3600, "at": 1}
	}
	for _, c := range []struct{ open, kind string }{{"right ok", "film"}, {"right right ok", "show"}, {"right ok up", "film"}, {"right right ok up", "show"}} {
		r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "age": 16, "progress": progress, "steps": []any{c.open, "look", "yellow", "look", "1 2 3 4 ok", "look"}})
		if len(r.Looks) != 3 || strings.Contains(r.Looks[0], "Late "+c.kind) || !strings.Contains(r.Looks[0], "Plain "+c.kind) || !strings.Contains(r.Looks[0], "Unlock titles") ||
			!strings.Contains(r.Looks[1], "age lock") || !strings.Contains(r.Looks[2], "Late "+c.kind) {
			t.Errorf("%s: before, at and after the PIN: %q", c.open, r.Looks)
		}
	}
	// other languages of a title: one behind the lock is no choice until then
	versions := []any{map[string]any{"stream_id": 70, "name": "Plain film", "languages": []string{"de"}, "default": true, "current": true, "is_adult": "0"},
		map[string]any{"stream_id": 80, "name": "Late film", "languages": []string{"fr"}, "is_adult": "1"}}
	r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "age": 16, "versions": versions, "steps": []any{"right ok", "ok", "look"}})
	if len(r.Looks) != 1 || strings.Contains(r.Looks[0], "Fran") || strings.Contains(r.Looks[0], "Late") {
		t.Errorf("a held version among the languages: %q", r.Looks)
	}
}

// The portal speaks the panel's five languages, each with every text.
func TestPortalLanguages(t *testing.T) {
	want := map[string]string{"en": "Movies", "de": "Filme", "tr": "Filmler", "fr": "Films", "es": "Películas"}
	for lang, movies := range want {
		r := runPlayer(t, map[string]any{"box": true, "lang": lang, "steps": []any{"look"}})
		if !strings.Contains(r.Looks[0], ">"+movies+"<") {
			t.Errorf("%s: the home screen has no %q", lang, movies)
		}
	}
}
