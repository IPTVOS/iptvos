package xtream

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// The box runs a command once, tells the panel before it does, and says so
// when it cannot: the same command handed out again does nothing, so nothing
// makes a box restart in a circle.
func TestPortalRunsCommands(t *testing.T) {
	commands := func() []any {
		return []any{
			map[string]any{"id": 5, "kind": "restart"}, map[string]any{"id": 5, "kind": "restart"}, map[string]any{"id": 6, "kind": "reload"},
			map[string]any{"id": 7, "kind": "channel", "stream_id": 7}, map[string]any{"id": 8, "kind": "channel", "stream_id": 99},
		}
	}
	r := runPlayer(t, map[string]any{"box": true, "commands": commands(), "steps": []any{60000, 60000, 60000, 60000}})
	if got, want := fmt.Sprint(r.Sent), "[command 5 done exec reboot command 6 done reload command 7 done command 8 unsupported]"; got != want {
		t.Errorf("a box did %s, want %s", got, want)
	}
	if len(r.Played) != 1 || !strings.HasSuffix(r.Played[0], "/live/u/tok/7.ts") {
		t.Errorf("the channel it was sent to: %q", r.Played)
	}
	r = runPlayer(t, map[string]any{"box": true, "norestart": true, "commands": commands()[:1], "steps": []any{}})
	if got := fmt.Sprint(r.Sent); got != "[command 5 unsupported]" {
		t.Errorf("a box that cannot restart: %s", got)
	}
	r = runPlayer(t, map[string]any{"commands": commands()[:1], "steps": []any{}})
	if got := fmt.Sprint(r.Sent); got != "[command 5 unsupported]" {
		t.Errorf("a browser: %s", got)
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
// back to the panel with every change.
func TestPortalSettings(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "pin": "1234", "settings": map[string]any{"lang": "de", "audio": "de", "subs": "off", "aspect": "zoom", "clock": "12"}, "steps": []any{
		"look", "right right right right right ok", "look", "right", "look",
		"up ok", "1 2 3 4 ok 1 2 3 5 ok", "1 2 3 4 ok 1 2 3 4 ok",
	}})
	if !strings.Contains(r.Looks[0], "Einstellungen") || !regexp.MustCompile(`id="clock">\d{1,2}:\d\d [AP]M<`).MatchString(r.Looks[0]) {
		t.Errorf("home in the box's language, with its clock: %s", r.Looks[0])
	}
	if !strings.Contains(r.Looks[1], "Sprache") || !strings.Contains(r.Looks[1], "‹ Deutsch ›") || !strings.Contains(r.Looks[1], "PIN für Inhalte ab 18") {
		t.Errorf("settings: %s", r.Looks[1])
	}
	if !strings.Contains(r.Looks[2], "Langue") || !strings.Contains(r.Looks[2], "‹ Français ›") {
		t.Errorf("after the change: %s", r.Looks[2])
	}
	want := "[audio langs deu ger subtitles false aspect 64 audio langs deu ger subtitles false aspect 64 settings lang=fr&audio=de&subs=off&view=&clock=12&zone=&aspect=zoom pin >1234]"
	if got := fmt.Sprint(r.Sent); got != want {
		t.Errorf("the box did\n%s, want\n%s", got, want)
	}
}

// While it plays, the viewer picks the audio track and the subtitles among
// those the box's player lists.
func TestPortalTracks(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "steps": []any{"ok", "ok ok", "blue", "look", "right", "down right", "right", "look"}})
	if !strings.Contains(r.Looks[0], "‹ rus ›") || !strings.Contains(r.Looks[0], "‹ Off ›") {
		t.Errorf("the tracks: %s", r.Looks[0])
	}
	if got := fmt.Sprint(r.Sent); got != "[audio 115 subs 201 subtitles true subtitles false]" {
		t.Errorf("chosen: %s", got)
	}
	if !strings.Contains(r.Looks[1], "‹ eng ›") || !strings.Contains(r.Looks[1], "‹ Off ›") {
		t.Errorf("after choosing: %s", r.Looks[1])
	}
}
