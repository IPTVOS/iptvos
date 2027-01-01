package xtream

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// testCountries knows the country of httptest's client.
type testCountries map[string]string

func (c testCountries) Country(ip string) string { return c[ip] }
func (c testCountries) Ready() bool              { return true }

type countedRefusals struct {
	mu   sync.Mutex
	list []string
}

func (c *countedRefusals) Add(reason string, line int64, ip string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, fmt.Sprintf("%s %d %s", reason, line, ip))
}

func (c *countedRefusals) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.list
	c.list = nil
	return out
}

// The panel's country rule holds wherever a viewer is admitted: the API, the
// playlist, the guide, live, catch-up and the encrypted links. A stream
// request plays the "blocked" video; the refusal's reason is country.
func TestPanelCountryRule(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	const ip = "192.0.2.1" // httptest's client
	p.h.auth.SetCountries(testCountries{ip: "US"})
	p.h.auth.SetPanelRule(p.set)
	log := &countedRefusals{}
	p.h.auth.SetRefusalLog(log)
	reset := func() {
		_, _ = p.pool.Exec(context.Background(), `DELETE FROM settings WHERE key IN ('country_mode', 'country_list', 'ua_refuse_empty')`)
		_, _ = p.pool.Exec(context.Background(), `DELETE FROM net_rules WHERE value = $1`, ip)
	}
	reset()
	t.Cleanup(reset)
	rule := func(mode, list string) {
		t.Helper()
		if _, err := p.set.Update(ctx, map[string]any{"country_mode": mode, "country_list": list}); err != nil {
			t.Fatal(err)
		}
	}
	id := p.channel("country", 3, true)
	u := p.line("line", "pw", id)
	own := p.line("line", "pw", id)
	if _, err := p.pool.Exec(ctx, `UPDATE users SET allowed_countries = '{US}' WHERE id = $1`, own.ID); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-2 * time.Hour).UTC().Format("2006-01-02:15-04")
	paths := map[string]string{
		"player API": "/player_api.php?username=%s&password=pw",
		"playlist":   "/get.php?username=%s&password=pw&type=m3u_plus",
		"guide":      "/xmltv.php?username=%s&password=pw",
		"live":       fmt.Sprintf("/live/%%s/pw/%d.m3u8", id),
		"live, ts":   fmt.Sprintf("/live/%%s/pw/%d.ts", id),
		"catch-up":   fmt.Sprintf("/timeshift/%%s/pw/60/%s/%d.m3u8", start, id),
	}
	streams := []string{"live", "live, ts", "catch-up"}
	refused := func(name string, code int, clip, body string) bool {
		switch {
		case slices.Contains(streams, name):
			return code == http.StatusOK && clip == "blocked"
		case name == "player API": // 200 with auth 0, so that the app shows the message
			return strings.Contains(body, `"auth":0`)
		}
		return code == http.StatusForbidden
	}
	check := func(when, username string, want bool) {
		t.Helper()
		for name, path := range paths {
			w := p.do("GET", fmt.Sprintf(path, username), nil)
			if got := refused(name, w.Code, w.Header().Get("X-Status-Clip"), w.Body.String()); got != want {
				t.Errorf("%s, %s: refused %v, want %v (%d %q)", when, name, got, want, w.Code, w.Header().Get("X-Status-Clip"))
			}
		}
	}

	check("rule off", u.Username, false)
	log.take()
	rule("allow", "DE,AT")
	check("allow only DE and AT", u.Username, true)
	got := log.take()
	if len(got) != len(paths) { // every entrance once, the guide too
		t.Errorf("counted %d refusals: %v", len(got), got)
	}
	for _, x := range got {
		if x != fmt.Sprintf("country %d %s", u.ID, ip) {
			t.Errorf("counted %q", x)
		}
	}
	if d := p.h.c.Denials(ctx, u.ID); len(d) == 0 || d[0].Reason != "country" {
		t.Errorf("the line's refusals: %+v", d)
	}
	check("the line's own countries win", own.Username, false)
	rule("allow", "US")
	check("allow only US", u.Username, false)
	rule("block", "US")
	check("block US", u.Username, true)
	rule("block", "DE")
	check("block DE", u.Username, false)

	// an encrypted link of a playlist is refused like the address with the user name
	pl := p.do("GET", "/get.php?username="+u.Username+"&password=pw&type=m3u_plus", nil).Body.String()
	link := ""
	for _, l := range strings.Split(pl, "\n") {
		if i := strings.Index(l, "/play/"); i >= 0 {
			link = strings.TrimSpace(l[i:])
			break
		}
	}
	if link == "" {
		t.Fatalf("no encrypted link in the playlist: %q", pl)
	}
	rule("block", "US")
	log.take()
	if w := p.do("GET", link, nil); w.Header().Get("X-Status-Clip") != "blocked" {
		t.Errorf("encrypted link: %d %q", w.Code, w.Header().Get("X-Status-Clip"))
	}
	if got := log.take(); len(got) != 1 { // once, not once by the check and once by the handler
		t.Errorf("an encrypted link counted %v", got)
	}

	// the never-block list wins
	if _, err := p.st.AddNetRules(ctx, "allow_ip", []string{ip}, "", "test", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	check("never block", u.Username, false)
}

// Requests refused before a line is known are counted by their reason and
// address; a user name that matches no line is never kept.
func TestRefusalsWithoutLine(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	const ip = "192.0.2.1"
	log := &countedRefusals{}
	p.h.auth.SetRefusalLog(log)
	reset := func() {
		_, _ = p.pool.Exec(context.Background(), `DELETE FROM settings WHERE key = 'ua_refuse_empty'`)
		_, _ = p.pool.Exec(context.Background(), `DELETE FROM net_rules WHERE value IN ($1, 'ExactPlayer/1.0')`, ip)
	}
	reset()
	t.Cleanup(reset)
	want := func(name string, list ...string) {
		t.Helper()
		if got := log.take(); !slices.Equal(got, list) {
			t.Errorf("%s: counted %v, want %v", name, got, list)
		}
	}
	get := func(path, ua string) int {
		w := p.doUA("GET", path, ua)
		return w.Code
	}

	get("/player_api.php?username=MySecretPassword1&password=x", "App/1")
	want("unknown user name", "unknown_line 0 "+ip)

	if get("/player_api.php?username=a&password=x", "") == http.StatusForbidden {
		t.Error("a client without a user agent is refused by default")
	}
	log.take()
	if _, err := p.set.Update(ctx, map[string]any{"ua_refuse_empty": true}); err != nil {
		t.Fatal(err)
	}
	if get("/player_api.php?username=a&password=x", "") != http.StatusForbidden {
		t.Error("a client without a user agent passes")
	}
	want("no user agent", "user_agent 0 "+ip)

	if _, err := p.st.AddNetRules(ctx, "block_ua_exact", []string{"ExactPlayer/1.0"}, "", "test", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if get("/player_api.php?username=a&password=x", "exactplayer/1.0") != http.StatusForbidden {
		t.Error("an exact user agent rule does not refuse")
	}
	if get("/player_api.php?username=a&password=x", "ExactPlayer/1.0 (tv)") == http.StatusForbidden {
		t.Error("an exact user agent rule refuses a longer user agent")
	}
	log.take()

	if _, err := p.st.AddNetRules(ctx, "block_ip", []string{ip}, "", "test", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if get("/player_api.php?username=a&password=x", "App/1") != http.StatusForbidden {
		t.Error("a blocked address passes")
	}
	want("blocked address", "ip_blocked 0 "+ip)
	reset()
	if err := p.set.Load(ctx); err != nil {
		t.Fatal(err)
	}

	// Encrypted links that do not open: counted without a line, the link is not kept.
	if p.h.links != nil {
		get("/play/not-a-link", "App/1")
		get("/xmltv/not-a-link", "App/1")
		get("/vodrelay/not-a-link", "App/1")
		want("links that do not open", "bad_link 0 "+ip, "bad_link 0 "+ip, "bad_link 0 "+ip)
	} else {
		t.Log("the test panel has no encrypted links: bad links not tried")
	}
}
