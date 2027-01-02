package xtream

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// ruleEngine is full for every line, and says that the line's rule did it.
type ruleEngine struct {
	fullEngine
	why string
}

func (e ruleEngine) LimitReason(int64, string) string                   { return e.why }
func (e ruleEngine) PanelPlace(context.Context, int64, int, string) int { return 0 }
func (e ruleEngine) PanelPlaced(int64, string)                          {}
func (e ruleEngine) SeenAt(int64, string)                               {}

// A line limited to some output formats: the playlist and the player API
// offer only those, a request that names no format gets one the line may
// have, a request for another one is refused with its own text and shows up
// among the line's refusals. The web player needs its own permission, and a
// MAG line plays whatever the list says.
func TestLineOutputFormats(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	id := p.channel("formats", 3, true)
	start := time.Now().Add(-2 * time.Hour).UTC().Format("2006-01-02:15-04")
	type answer struct {
		code int
		to   string // .ts or .m3u8 of the redirect, hls=… of a catch-up
	}
	get := func(path string) answer {
		t.Helper()
		w := p.do("GET", path, nil)
		loc := w.Header().Get("Location")
		switch {
		case strings.Contains(loc, ".m3u8"), strings.Contains(loc, "hls=true"):
			loc = "hls"
		case strings.Contains(loc, ".ts"), strings.Contains(loc, "hls=false"):
			loc = "ts"
		}
		return answer{w.Code, loc}
	}
	refused := answer{http.StatusForbidden, ""}
	for _, c := range []struct {
		formats                      string
		ts, hls, short, web, shiftTS answer
		shiftHLS                     answer
		api                          []string
		webPlayer                    bool
		list                         string // the extension of the list's links ("": no list)
	}{
		{"{}", answer{302, "ts"}, answer{302, "hls"}, answer{302, "ts"}, answer{302, "hls"}, answer{302, "ts"}, answer{302, "hls"}, []string{"m3u8", "ts"}, true, "ts"},
		{"{hls}", refused, answer{302, "hls"}, answer{302, "hls"}, refused, refused, answer{302, "hls"}, []string{"m3u8"}, false, "m3u8"},
		{"{ts,player}", answer{302, "ts"}, refused, answer{302, "ts"}, answer{302, "hls"}, answer{302, "ts"}, refused, []string{"ts"}, true, "ts"},
		{"{player}", refused, refused, refused, answer{302, "hls"}, refused, refused, []string{}, true, ""},
	} {
		u := p.line("line", "pw", id)
		p.setLine(u, "out_formats = '"+c.formats+"'")
		live := fmt.Sprintf("/live/%s/pw/%d", u.Username, id)
		shift := fmt.Sprintf("/timeshift/%s/pw/60/%s/%d", u.Username, start, id)
		for what, got := range map[string][2]answer{
			".ts":             {get(live + ".ts"), c.ts},
			".m3u8":           {get(live + ".m3u8"), c.hls},
			"no format named": {get(fmt.Sprintf("/%s/pw/%d", u.Username, id)), c.short},
			"the web player":  {get(live + ".m3u8?player=web"), c.web},
			"catch-up .ts":    {get(shift + ".ts"), c.shiftTS},
			"catch-up .m3u8":  {get(shift + ".m3u8"), c.shiftHLS},
			// "I am the web player" opens nothing but HLS
			"MPEG-TS as the web player":          {get(live + ".ts?player=web"), c.ts},
			"catch-up MPEG-TS as the web player": {get(shift + ".ts?player=web"), c.shiftTS},
		} {
			if got[0] != got[1] {
				t.Errorf("%s, %s: %+v, want %+v", c.formats, what, got[0], got[1])
			}
		}
		// an app's own API: the link is in a format the line may have, whatever it asked for
		for ext, want := range map[string]string{"": c.list, "ts": c.list, "m3u8": map[bool]string{true: "m3u8", false: c.list}[c.hls != refused]} {
			now, err := p.h.st.UserByID(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			link, ok := p.h.LinePlayURL(httptest.NewRequest("GET", "/", nil), now, "live", id, ext)
			if ok != (c.list != "") || ok && !strings.HasSuffix(link, "/"+want) {
				t.Errorf("%s: an app that asks for %q gets %v %q, want …/%s", c.formats, ext, ok, link[max(0, len(link)-6):], want)
			}
		}
		var info struct {
			User struct {
				Formats   []string `json:"allowed_output_formats"`
				WebPlayer bool     `json:"web_player"`
			} `json:"user_info"`
		}
		p.api(u, "pw", "", &info)
		if !slices.Equal(info.User.Formats, c.api) || info.User.WebPlayer != c.webPlayer {
			t.Errorf("%s: the player API says %+v", c.formats, info.User)
		}
		w := p.do("GET", "/get.php?username="+u.Username+"&password=pw&type=m3u_plus&output=ts", nil)
		switch {
		case c.list == "" && w.Code != http.StatusForbidden:
			t.Errorf("%s: a list for a line that plays none of its links: %d", c.formats, w.Code)
		case c.list != "" && (w.Code != http.StatusOK || !strings.HasSuffix(strings.TrimSpace(w.Body.String()), c.list)):
			t.Errorf("%s: the list's links are not %s: %d", c.formats, c.list, w.Code)
		}
		if c.ts == refused {
			w := p.do("GET", live+".ts", nil)
			if !strings.Contains(w.Body.String(), "format") {
				t.Errorf("%s: the refusal does not say why: %q", c.formats, w.Body.String())
			}
			d := p.h.c.Denials(ctx, u.ID)
			if len(d) == 0 || d[0].Reason != "format" {
				t.Errorf("%s: the refusal is not kept: %+v", c.formats, d)
			}
		}
	}

	// a MAG line's box plays whatever its package's list says
	box := p.line("mag", "pw", id)
	p.setLine(box, "out_formats = '{hls}'")
	call := p.portal(box)
	var link struct {
		Cmd string `json:"cmd"`
	}
	call(fmt.Sprintf("type=itv&action=create_link&cmd=%s", "ffmpeg%20http://localhost/ch/"+fmt.Sprint(id)), &link)
	if link.Cmd == "" || strings.Contains(link.Cmd, "error") {
		t.Errorf("the box got no link: %+v", link)
	}
}

// A line whose own rule refuses a viewer says so, and the refusal is kept
// under its own reason.
func TestRuleRefusalsAreKept(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	id := p.channel("rule", 0, false)
	p.h.clips = nil // the words, not the clip
	for why, want := range map[string][2]string{
		"home":  {"other_home", "another home"},
		"taken": {"taken_over", "another device"},
		"":      {"max_connections", "Maximum"},
	} {
		p.h.SetStreamEngine(ruleEngine{why: why})
		u := p.line("line", "pw", id)
		w := p.do("GET", fmt.Sprintf("/live/%s/pw/%d.ts", u.Username, id), nil)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), want[1]) {
			t.Errorf("%q: %d %q", why, w.Code, w.Body.String())
		}
		if d := p.h.c.Denials(ctx, u.ID); len(d) != 1 || d[0].Reason != want[0] {
			t.Errorf("%q: kept as %+v", why, d)
		}
	}
}
