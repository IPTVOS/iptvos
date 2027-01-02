package xtream

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The box runs a command once, tells the panel before it does, and says so
// when it cannot: the same command handed out again is answered and not run,
// so nothing makes a box restart in a circle. A panel set up anew counts its
// commands from 1 again: a lower number sent at another time is a new one.
func TestPortalRunsCommands(t *testing.T) {
	cmd := func(id, created int, kind string, stream int) map[string]any {
		return map[string]any{"id": id, "created": created, "kind": kind, "stream_id": stream}
	}
	r := runPlayer(t, map[string]any{"box": true, "commands": []any{
		cmd(5, 100, "restart", 0), cmd(5, 100, "restart", 0), cmd(6, 110, "reload", 0), cmd(7, 120, "channel", 7), cmd(8, 130, "channel", 99), cmd(3, 900, "restart", 0),
	}, "steps": []any{60000, 60000, 60000, 60000, 60000}})
	want := "[command 5 done exec reboot command 5 done command 6 done reload command 7 done command 8 gone command 3 done exec reboot]"
	if got := fmt.Sprint(r.Sent); got != want {
		t.Errorf("a box did\n%s, want\n%s", got, want)
	}
	if len(r.Played) != 1 || !strings.HasSuffix(r.Played[0], "/live/u/tok/7.ts") {
		t.Errorf("the channel it was sent to: %q", r.Played)
	}
	r = runPlayer(t, map[string]any{"box": true, "norestart": true, "commands": []any{cmd(5, 100, "restart", 0)}, "steps": []any{}})
	if got := fmt.Sprint(r.Sent); got != "[command 5 unsupported]" {
		t.Errorf("a box that cannot restart: %s", got)
	}
	r = runPlayer(t, map[string]any{"commands": []any{cmd(5, 100, "restart", 0)}, "steps": []any{}})
	if got := fmt.Sprint(r.Sent); got != "[command 5 unsupported]" {
		t.Errorf("a browser: %s", got)
	}
}

// A channel the provider opens lies over what the viewer watches, and Back
// leads there again: a film goes on where it was. A second one takes the
// place of the first instead of piling up.
func TestPortalCommandedChannel(t *testing.T) {
	cmd := func(id, stream int) map[string]any {
		return map[string]any{"id": id, "created": id, "kind": "channel", "stream_id": stream}
	}
	r := runPlayer(t, map[string]any{"box": true, "pos": 120, "commands": []any{cmd(1, 7), cmd(2, 8)}, "commandsAt": 1, "steps": []any{
		10, "right ok", "ok", "ok", "ok", "event 4", // Movies, the first film, its page, Play
		60000, 60000, "event 4", "back", "event 4", "look", "back", "look",
	}})
	if len(r.Played) != 4 || !strings.Contains(r.Played[0], "/movie/") || !strings.HasSuffix(r.Played[1], "/7.ts") || !strings.HasSuffix(r.Played[2], "/8.ts") || r.Played[3] != r.Played[0] {
		t.Fatalf("played %q (did %q), want the film, the two channels, the film again", r.Played, r.Sent)
	}
	if got := fmt.Sprint(r.Sent); got != "[command 1 done command 2 done seek 120]" {
		t.Errorf("the box did %s, want the film to go on at the position it had", got)
	}
	if !strings.Contains(r.Looks[0], "Plain film") || !strings.Contains(r.Looks[1], "Plain film") || strings.Contains(r.Looks[1], "osd") {
		t.Errorf("after Back: the film %q, then its page %q", r.Looks[0], r.Looks[1])
	}
}

// While a message is open or a PIN is typed the page takes no command.
func TestPortalCommandWaits(t *testing.T) {
	cmd := []any{map[string]any{"id": 1, "created": 1, "kind": "restart"}}
	r := runPlayer(t, map[string]any{"box": true, "messages": []any{"Read me"}, "commands": cmd, "steps": []any{60000, "ok", 60000}})
	if got := fmt.Sprint(r.Sent); got != "[waits command 1 done exec reboot]" {
		t.Errorf("with a message open: %s", got)
	}
	r = runPlayer(t, map[string]any{"box": true, "pin": "1234", "commands": cmd, "commandsAt": 1, "steps": []any{10, "right right right right right ok", "up ok", "1 2", 60000, "back", 60000}})
	if got := fmt.Sprint(r.Sent); got != "[waits command 1 done exec reboot]" {
		t.Errorf("while the PIN is changed: %s", got)
	}
}

// The search asks the panel once the viewer stops typing, lists what it
// answers and opens it; the box keeps no list for it.
func TestPortalSearch(t *testing.T) {
	found := map[string]any{
		"channels": []any{map[string]any{"stream_id": 7, "num": 1, "name": "Seven"}},
		"movies":   []any{map[string]any{"stream_id": 70, "name": "Plain film"}},
		"series":   []any{},
	}
	r := runPlayer(t, map[string]any{"found": found, "steps": []any{
		"right right right right ok", "look", // the search tile
		"ok", 100, "7", "look", 500, "look", // "A" on the keyboard, "7" on the remote
		"right right right right right right ok", 100,
	}})
	if !strings.Contains(r.Looks[0], "Type two letters or more") {
		t.Errorf("before typing: %s", r.Looks[0])
	}
	if got := fmt.Sprint(r.Sent); got != "[search A7]" {
		t.Errorf("asked %s, want once for what was typed", got)
	}
	if !strings.Contains(r.Looks[1], "A7") || !strings.Contains(r.Looks[1], "Loading") || !strings.Contains(r.Looks[2], "Seven") || !strings.Contains(r.Looks[2], "Plain film") {
		t.Errorf("while typing: %s\nafter the answer: %s", r.Looks[1], r.Looks[2])
	}
	if len(r.Played) != 1 || !strings.Contains(r.Played[0], "/live/u/tok/7.m3u8") {
		t.Errorf("the channel found: %q", r.Played)
	}
	r = runPlayer(t, map[string]any{"found": map[string]any{}, "steps": []any{"right right right right ok", "ok ok", 500, "red", 500, "look"}})
	if got := fmt.Sprint(r.Sent); got != "[search AA]" || !strings.Contains(r.Looks[0], "Type two letters or more") {
		t.Errorf("one letter left: asked %s, shows %s", got, r.Looks[0])
	}
}

// The settings of a box come from the panel, show in the page at once and go
// back to the panel with every change; each change touches only its own.
func TestPortalSettings(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "settings": map[string]any{"lang": "de", "audio": "de", "subs": "off", "aspect": "zoom", "clock": "12"}, "steps": []any{
		"look", "right right right right right ok", "look", "right", "look",
		"up ok", "1 2 3 4 ok 1 2 3 5 ok 1 2 3 5 ok",
	}})
	if !strings.Contains(r.Looks[0], "Einstellungen") || !regexp.MustCompile(`id="clock">\d{1,2}:\d\d [AP]M<`).MatchString(r.Looks[0]) {
		t.Errorf("home in the box's language, with its clock: %s", r.Looks[0])
	}
	if !strings.Contains(r.Looks[1], "Sprache") || !strings.Contains(r.Looks[1], "◀ Deutsch ▶") || !strings.Contains(r.Looks[1], "PIN für gesperrte Inhalte") {
		t.Errorf("settings: %s", r.Looks[1])
	}
	if !strings.Contains(r.Looks[2], "Langue") || !strings.Contains(r.Looks[2], "◀ Français ▶") {
		t.Errorf("after the change: %s", r.Looks[2])
	}
	want := "[audio langs deu ger subs langs   subtitles false aspect 64 settings lang=fr&audio=de&subs=off&view=&clock=12&zone=&aspect=zoom pin 1234>1235]"
	if got := fmt.Sprint(r.Sent); got != want {
		t.Errorf("the box did\n%s, want\n%s", got, want)
	}

	// back to the default: the box forgets the languages; the picture does not touch them
	r = runPlayer(t, map[string]any{"box": true, "settings": map[string]any{"audio": "en", "subs": "en"}, "steps": []any{
		"right right right right right ok", "down left", "down left left", "down down down down right",
	}})
	want = "[audio langs eng  subs langs eng  subtitles true" +
		" audio langs   settings lang=&audio=&subs=en&view=&clock=&zone=&aspect=" + // audio: en → default
		" subs langs   subtitles false settings lang=&audio=&subs=off&view=&clock=&zone=&aspect=" + // subtitles: en → off
		" subs langs   settings lang=&audio=&subs=&view=&clock=&zone=&aspect=" + // off → default
		" aspect 16 settings lang=&audio=&subs=&view=&clock=&zone=&aspect=fit]"
	if got := fmt.Sprint(r.Sent); got != want {
		t.Errorf("the box did\n%s, want\n%s", got, want)
	}

	// a line in PIN mode without a PIN: the first one is not set at the box
	r = runPlayer(t, map[string]any{"box": true, "pin": "1234", "nopin": true, "steps": []any{"right right right right right ok", "up ok", "look", "1 2 3 4 ok", "ok", "look"}})
	if !strings.Contains(r.Looks[0], "Ask your provider") || len(r.Sent) != 0 || !strings.Contains(r.Looks[1], "PIN for locked content") {
		t.Errorf("no PIN yet: %s\nsent %q\nthen %s", r.Looks[0], r.Sent, r.Looks[1])
	}
}

// While it plays, the viewer picks the audio track and the subtitles among
// those the box's player lists; a new picture leaves them as chosen.
func TestPortalTracks(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "ok ok", "blue", "look", "right", "down right", "down right", "look"}})
	if !strings.Contains(r.Looks[0], "◀ rus ▶") || !strings.Contains(r.Looks[0], "◀ Off ▶") {
		t.Errorf("the tracks: %s", r.Looks[0])
	}
	if got := fmt.Sprint(r.Sent); got != "[audio 115 subs 201 subtitles true aspect 16 settings lang=&audio=&subs=&view=&clock=&zone=&aspect=fit]" {
		t.Errorf("chosen: %s", got)
	}
	if !strings.Contains(r.Looks[1], "◀ eng ▶") || !strings.Contains(r.Looks[1], "◀ deu ▶") || !strings.Contains(r.Looks[1], "◀ Fit ▶") {
		t.Errorf("after choosing: %s", r.Looks[1])
	}
}

// While adult content is locked, a version of a film that is adult content
// is no language to choose.
func TestPortalFilmLanguagesPIN(t *testing.T) {
	v := func(id int, lang, adult string, def bool) map[string]any {
		return map[string]any{"stream_id": id, "name": "Plain film " + lang, "languages": []any{lang}, "subtitles": []any{}, "quality": map[string]any{"resolution": 1080, "hdr": false},
			"container_extension": "mkv", "default": def, "current": id == 70, "is_adult": adult}
	}
	versions := []any{v(71, "de", "0", true), v(70, "en", "0", false), v(73, "fr", "1", false)}
	steps := []any{"right ok", "ok", "ok", "look", "up right", "look", "right", "look", "right", "look"}
	r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "versions": versions, "steps": steps})
	if len(r.Looks) != 4 || !strings.Contains(r.Looks[0], "◀ Deutsch · 1080p ▶") || !strings.Contains(r.Looks[1], "◀ English · 1080p ▶") {
		t.Fatalf("the page of the film: %q", r.Looks)
	}
	for i, look := range r.Looks {
		if strings.Contains(look, "Français") {
			t.Errorf("look %d offers the version behind the PIN: %s", i, look)
		}
	}
	// a line without a PIN is offered all three
	r = runPlayer(t, map[string]any{"box": true, "versions": versions, "steps": steps})
	if len(r.Looks) != 4 || !strings.Contains(r.Looks[2], "◀ Français · 1080p ▶") {
		t.Errorf("without a PIN: %q", r.Looks)
	}
}

// A film that is there in several languages has a row "Language" on its
// page and as the first row of the options while it plays; changing it there
// plays the other version from the position reached.
func TestPortalFilmLanguages(t *testing.T) {
	v := func(id int, lang string, res int, def bool) map[string]any {
		return map[string]any{"stream_id": id, "name": "Plain film " + lang, "languages": []any{lang}, "subtitles": []any{}, "quality": map[string]any{"resolution": res, "hdr": false}, "container_extension": "mkv", "default": def, "current": id == 70}
	}
	versions := []any{v(71, "de", 1080, true), v(70, "en", 1080, false), v(72, "en", 1080, false)}
	r := runPlayer(t, map[string]any{"box": true, "pos": 300, "versions": versions, "steps": []any{
		"right ok", "ok", "ok", "look", "up right", "look", "down ok", "event 4", // the film's page, English, Play
		"blue", "look", "right", 500, "right", 1000, "event 4", "look", "back", "look",
	}})
	if !strings.Contains(r.Looks[0], "Language") || !strings.Contains(r.Looks[0], "◀ Deutsch · 1080p ▶") {
		t.Errorf("the page opens with the line's default version: %s", r.Looks[0])
	}
	if !strings.Contains(r.Looks[1], "◀ English · Plain film en ▶") {
		t.Errorf("two versions of one language go by their own title: %s", r.Looks[1])
	}
	if len(r.Played) != 2 || !strings.HasSuffix(r.Played[0], "/movie/u/tok/70.mkv") || !strings.HasSuffix(r.Played[1], "/movie/u/tok/71.mkv") {
		t.Fatalf("played %q, want the chosen version, then after two steps the one two further, without the one between", r.Played)
	}
	if i, j := strings.Index(r.Looks[2], ">Language<"), strings.Index(r.Looks[2], ">Audio<"); i < 0 || j < i {
		t.Errorf("the options start with the language: %s", r.Looks[2])
	}
	if got := fmt.Sprint(r.Sent); got != "[seek 300]" {
		t.Errorf("the box did %s, want the new version at the position of the old one", got)
	}
	if !strings.Contains(r.Looks[4], "◀ Deutsch · 1080p ▶") || !strings.Contains(r.Looks[4], "Resume") {
		t.Errorf("back on the page: the version played last, to go on with: %s", r.Looks[4])
	}
	// a film alone has no such row
	r = runPlayer(t, map[string]any{"box": true, "versions": []any{v(70, "en", 1080, true)}, "steps": []any{"right ok", "ok", "ok", "look", "ok", "blue", "look"}})
	if strings.Contains(r.Looks[0], "Language") || strings.Contains(r.Looks[1], "Language") {
		t.Errorf("one version: %q", r.Looks)
	}
}

// No picture of the portal is a character old boxes may have no font for.
func TestPortalNoEmoji(t *testing.T) {
	src, err := os.ReadFile("portal/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(src), "\n") {
		for _, c := range line {
			if c >= 0x1F000 || c >= 0x2300 && c < 0x2400 || c >= 0x2600 && c < 0x2605 || c > 0x2606 && c < 0x27C0 {
				t.Errorf("line %d: %q", i+1, c)
			}
		}
	}
}
