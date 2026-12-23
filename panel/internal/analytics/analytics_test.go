package analytics

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		"/shop?plan=1#x":              "/shop",
		"/shop/order/AB12CD34EF56":    "/shop/order/:id",
		"/admin/panels/42":            "/admin/panels/42",
		"/tr/compare":                 "/tr/compare",
		"/set-password?token=abcdef1": "/set-password",
	} {
		if got := cleanPath(in); got != want {
			t.Errorf("cleanPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// The referrer is the host without www.; none when there is no referrer or
// it is one of the site's own hosts (the request's, a listed one, any name
// below a ".domain" entry).
func TestRefHost(t *testing.T) {
	own := []string{"shop.example.com:443", "example.org", ".example.net"}
	for _, c := range []struct{ ref, want string }{
		{"https://www.search.example/find?q=iptv", "search.example"},
		{"https://news.example.com/post", "news.example.com"}, // another host of the same domain is not listed: it counts
		{"https://shop.example.com/tech", ""},                 // the request's own host
		{"https://www.shop.example.com/", ""},
		{"https://example.org/", ""},              // a listed host
		{"https://WWW.Example.org/a", ""},         // case and www. do not matter
		{"https://panel-7.example.net/admin", ""}, // any name below .example.net
		{"https://example.net/", ""},              // and the domain itself
		{"https://notexample.net/", "notexample.net"},
		{"", ""},
		{"android-app://com.example.app", ""}, // no web page
		{"::not a url", ""},
	} {
		if got := refHost(c.ref, own); got != c.want {
			t.Errorf("refHost(%q) = %q, want %q", c.ref, got, c.want)
		}
	}
}

func TestDeviceLang(t *testing.T) {
	for w, want := range map[int]string{390: "mobile", 767: "mobile", 768: "tablet", 1099: "tablet", 1100: "desktop", 1440: "desktop", 0: "", -5: ""} {
		if got := device(w); got != want {
			t.Errorf("device(%d) = %q, want %q", w, got, want)
		}
	}
	if lang("de-DE,de;q=0.9,en;q=0.8") != "de" || lang("") != "" {
		t.Error("lang")
	}
}

func TestParseUA(t *testing.T) {
	for _, c := range []struct{ ua, browser, os string }{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "Windows"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge", "Windows"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Safari", "macOS"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox", "macOS"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox", "Linux"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari", "iOS"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.6778.73 Mobile/15E148 Safari/604.1", "Chrome", "iOS"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/133.0 Mobile/15E148 Safari/605.1.15", "Firefox", "iOS"},
		{"Mozilla/5.0 (iPad; CPU OS 17_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Mobile/15E148 Safari/604.1", "Safari", "iOS"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome", "Android"},
		{"Mozilla/5.0 (Linux; Android 14; SM-S921B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/27.0 Chrome/125.0.0.0 Mobile Safari/537.36", "Samsung Internet", "Android"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36 EdgA/131.0.0.0", "Edge", "Android"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 OPR/115.0.0.0", "Opera", "Windows"},
		{"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "ChromeOS"},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "Linux"},
		{"SomethingElse/1.0", "Other", "Other"},
		{"", "Other", "Other"},
	} {
		if b, o := ParseUA(c.ua); b != c.browser || o != c.os {
			t.Errorf("ParseUA(%q) = %s / %s, want %s / %s", c.ua, b, o, c.browser, c.os)
		}
	}
}

func TestIsBot(t *testing.T) {
	for ua, want := range map[string]bool{
		"": true,
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)":                                                                     true,
		"Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)":                                                                      true,
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/131.0.0.0 Safari/537.36":                                true,
		"Mozilla/5.0 (Linux; Android 11; moto g power) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36 Chrome-Lighthouse": true,
		"curl/8.5.0":              true,
		"Wget/1.21.4":             true,
		"python-requests/2.32.3":  true,
		"Go-http-client/2.0":      true,
		"facebookexternalhit/1.1": true,
		"Mozilla/5.0 (compatible; UptimeRobot/2.0; http://www.uptimerobot.com/)":                                                                  true,
		"Mozilla/5.0 (compatible; Prerender)":                                                                                                     true,
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36":                         false,
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": false,
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                  false,
	} {
		if got := IsBot(ua); got != want {
			t.Errorf("IsBot(%q) = %v, want %v", ua, got, want)
		}
	}
}

func TestMaskIP(t *testing.T) {
	for ip, want := range map[string]string{
		"203.0.113.57":         "203.0.113.x",
		"198.51.100.1":         "198.51.100.x",
		"2001:db8:12:3456::9":  "2001:db8:12::x",
		"2001:db8::1":          "2001:db8::x",
		"not an address":       "",
		"":                     "",
		"::ffff:203.0.113.200": "203.0.113.x",
	} {
		if got := MaskIP(ip); got != want {
			t.Errorf("MaskIP(%q) = %q, want %q", ip, got, want)
		}
	}
}

func TestSiteOf(t *testing.T) {
	s := &Service{site: "shop", now: time.Now}
	r := httptest.NewRequest("POST", "/api/a", nil)
	if got := s.siteOf(r); got != "shop" {
		t.Errorf("no hook: %q", got)
	}
	s.SiteOf = func(*http.Request) string { return "sf:north" }
	if got := s.siteOf(r); got != "sf:north" {
		t.Errorf("hook: %q", got)
	}
	s.SiteOf = func(*http.Request) string { return "" }
	if got := s.siteOf(r); got != "shop" {
		t.Errorf("empty hook: %q", got)
	}
	// the site is part of the visitor hash: the same person on two shops is two visitors
	s.day, s.salt = time.Now().UTC().Format("2006-01-02"), []byte("salt")
	if s.visitor("198.51.100.4", "ua", "shop") == s.visitor("198.51.100.4", "ua", "sf:north") {
		t.Error("visitor hash ignores the site")
	}
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// The ranges are cut in the report's days, not in UTC's: at 23:30 UTC it is
// already tomorrow in Berlin.
func TestResolveRanges(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	now := time.Date(2026, 12, 3, 23, 30, 0, 0, time.UTC) // 4 Dec 00:30 in Berlin
	d := func(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, berlin) }
	none := func() (*time.Time, error) { return nil, nil }
	for _, c := range []struct {
		q           Query
		from, to    time.Time
		prev        time.Time
		granularity string
	}{
		{Query{Range: "today"}, d(2026, 12, 4), d(2026, 12, 5), d(2026, 12, 3), "hour"},
		{Query{Range: "yesterday"}, d(2026, 12, 3), d(2026, 12, 4), d(2026, 12, 2), "hour"},
		{Query{Range: "7d"}, d(2026, 11, 28), d(2026, 12, 5), d(2026, 11, 21), "day"},
		{Query{}, d(2026, 11, 5), d(2026, 12, 5), d(2026, 10, 6), "day"}, // the default: 30 days
		{Query{Range: "90d"}, d(2026, 9, 6), d(2026, 12, 5), d(2026, 6, 8), "day"},
		{Query{Range: "12m"}, d(2025, 12, 5), d(2026, 12, 5), d(2024, 12, 5), "week"},
		{Query{Range: "month"}, d(2026, 12, 1), d(2026, 12, 5), d(2026, 11, 1), "day"},
		{Query{Range: "lastmonth"}, d(2026, 11, 1), d(2026, 12, 1), d(2026, 10, 1), "day"},
		{Query{Range: "year"}, d(2026, 1, 1), d(2026, 12, 5), d(2025, 1, 1), "week"},
		{Query{From: "2026-11-30", To: "2026-12-01"}, d(2026, 11, 30), d(2026, 12, 2), d(2026, 11, 28), "hour"},
		{Query{From: "2026-12-01", To: "2026-12-31"}, d(2026, 12, 1), d(2026, 12, 5), d(2026, 11, 27), "day"}, // never past today
		{Query{From: "2024-01-01", To: "2026-12-01"}, d(2024, 1, 1), d(2026, 12, 2), d(2021, 1, 30), "month"},
	} {
		c.q.Loc, c.q.Now = berlin, now
		p, err := resolve(c.q, none)
		if err != nil {
			t.Errorf("%+v: %v", c.q, err)
			continue
		}
		if !p.from.Equal(c.from) || !p.to.Equal(c.to) || !p.prev.Equal(c.prev) || p.granularity != c.granularity {
			t.Errorf("%s %s–%s: from %s to %s prev %s %s, want from %s to %s prev %s %s", c.q.Range, c.q.From, c.q.To,
				p.from.Format("2006-01-02"), p.to.Format("2006-01-02"), p.prev.Format("2006-01-02"), p.granularity,
				c.from.Format("2006-01-02"), c.to.Format("2006-01-02"), c.prev.Format("2006-01-02"), c.granularity)
		}
	}
	// all time: from the first hit's day, with no period before
	first := time.Date(2026, 3, 1, 23, 30, 0, 0, time.UTC) // 2 March in Berlin
	p, err := resolve(Query{Range: "all", Loc: berlin, Now: now}, func() (*time.Time, error) { return &first, nil })
	if err != nil || !p.from.Equal(d(2026, 3, 2)) || !p.prev.IsZero() || p.granularity != "week" {
		t.Errorf("all: %+v %v", p, err)
	}
	if p, err := resolve(Query{Range: "all", Loc: berlin, Now: now}, none); err != nil || !p.from.Equal(d(2026, 12, 4)) {
		t.Errorf("all without a hit: %+v %v", p, err)
	}
	for _, q := range []Query{{Range: "fortnight"}, {From: "2026-12-02", To: "2026-12-01"}, {From: "yesterday", To: "2026-12-01"}, {From: "2026-12-01"}, {From: "2027-01-01", To: "2027-01-02"}} {
		q.Loc, q.Now = berlin, now
		if _, err := resolve(q, none); !errors.Is(err, ErrBadQuery) {
			t.Errorf("%+v: want ErrBadQuery, got %v", q, err)
		}
	}
}

// What a period is compared with: a calendar range that is still running
// with the same span of the period before, up to the same time of day (not
// the whole of it: three days of December against all of November was the
// "-98 %"); a finished one with the whole period before; a rolling one and
// dates with the stretch right before.
func TestResolvePrevious(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	at := func(y int, m time.Month, d, h, mi int) time.Time { return time.Date(y, m, d, h, mi, 0, 0, berlin) }
	none := func() (*time.Time, error) { return nil, nil }
	for _, c := range []struct {
		name         string
		now          time.Time
		q            Query
		prev, prevTo time.Time
	}{
		{"this month on the 3rd: 1–3 of the month before, to the same time", at(2026, 12, 3, 15, 30), Query{Range: "month"}, at(2026, 11, 1, 0, 0), at(2026, 11, 3, 15, 30)},
		{"this month on the 31st after a month of 30 days: all of it", at(2026, 12, 31, 9, 0), Query{Range: "month"}, at(2026, 11, 1, 0, 0), at(2026, 12, 1, 0, 0)},
		{"this month on 30 March: February ends before", at(2026, 3, 30, 9, 0), Query{Range: "month"}, at(2026, 2, 1, 0, 0), at(2026, 3, 1, 0, 0)},
		{"this month in January: December of the year before", at(2027, 1, 2, 8, 0), Query{Range: "month"}, at(2026, 12, 1, 0, 0), at(2026, 12, 2, 8, 0)},
		{"this year: the same span of last year", at(2026, 12, 3, 15, 30), Query{Range: "year"}, at(2025, 1, 1, 0, 0), at(2025, 12, 3, 15, 30)},
		{"this year on 29 February: last year up to 1 March, which stands in its place", at(2028, 2, 29, 10, 0), Query{Range: "year"}, at(2027, 1, 1, 0, 0), at(2027, 3, 1, 10, 0)},
		{"today: yesterday up to the same time", at(2026, 12, 3, 15, 30), Query{Range: "today"}, at(2026, 12, 2, 0, 0), at(2026, 12, 2, 15, 30)},
		{"yesterday: the whole day before", at(2026, 12, 3, 15, 30), Query{Range: "yesterday"}, at(2026, 12, 1, 0, 0), at(2026, 12, 2, 0, 0)},
		{"last month: the whole month before it", at(2026, 12, 3, 15, 30), Query{Range: "lastmonth"}, at(2026, 10, 1, 0, 0), at(2026, 11, 1, 0, 0)},
		{"last month in March: all of January", at(2026, 3, 10, 12, 0), Query{Range: "lastmonth"}, at(2026, 1, 1, 0, 0), at(2026, 2, 1, 0, 0)},
		{"7 days: the 7 days right before", at(2026, 12, 3, 15, 30), Query{Range: "7d"}, at(2026, 11, 20, 0, 0), at(2026, 11, 27, 0, 0)},
		{"dates: the equally long stretch right before", at(2026, 12, 3, 15, 30), Query{From: "2026-11-10", To: "2026-11-19"}, at(2026, 10, 31, 0, 0), at(2026, 11, 10, 0, 0)},
	} {
		c.q.Loc, c.q.Now = berlin, c.now
		p, err := resolve(c.q, none)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !p.prev.Equal(c.prev) || !p.prevTo.Equal(c.prevTo) {
			t.Errorf("%s: compared with %s – %s, want %s – %s", c.name, p.prev.Format("2006-01-02 15:04"), p.prevTo.Format("2006-01-02 15:04"),
				c.prev.Format("2006-01-02 15:04"), c.prevTo.Format("2006-01-02 15:04"))
		}
	}
	if p, err := resolve(Query{Range: "all", Loc: berlin, Now: at(2026, 12, 3, 15, 30)}, none); err != nil || !p.prev.IsZero() || !p.prevTo.IsZero() {
		t.Errorf("all time is compared with nothing: %+v %v", p, err)
	}
}

// Every slot of the period is in the series, with or without data: hours by
// the clock (a day of 23 or 25 hours), days, weeks from Monday, months.
func TestSlots(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	d := func(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, berlin) }
	for _, c := range []struct {
		name        string
		from, to    time.Time
		granularity string
		n           int
		first, last string
	}{
		{"a day by hours", d(2026, 12, 3), d(2026, 12, 4), "hour", 24, "2026-12-03T00:00", "2026-12-03T23:00"},
		{"two days by hours", d(2026, 12, 2), d(2026, 12, 4), "hour", 48, "2026-12-02T00:00", "2026-12-03T23:00"},
		{"the day the clocks go forward has no 02:00", d(2026, 3, 29), d(2026, 3, 30), "hour", 23, "2026-03-29T00:00", "2026-03-29T23:00"},
		{"the day the clocks go back has one 02:00", d(2026, 10, 25), d(2026, 10, 26), "hour", 24, "2026-10-25T00:00", "2026-10-25T23:00"},
		{"30 days", d(2026, 11, 4), d(2026, 12, 4), "day", 30, "2026-11-04T00:00", "2026-12-03T00:00"},
		{"days over the clock change", d(2026, 3, 27), d(2026, 4, 1), "day", 5, "2026-03-27T00:00", "2026-03-31T00:00"},
		{"weeks start on Monday", d(2026, 12, 3), d(2026, 12, 17), "week", 3, "2026-11-30T00:00", "2026-12-14T00:00"},
		{"months", d(2026, 1, 15), d(2026, 12, 4), "month", 12, "2026-01-01T00:00", "2026-12-01T00:00"},
	} {
		got := period{from: c.from, to: c.to, granularity: c.granularity, loc: berlin}.slots()
		if len(got) != c.n || got[0] != c.first || got[len(got)-1] != c.last {
			t.Errorf("%s: %d slots %s…%s, want %d %s…%s", c.name, len(got), got[0], got[len(got)-1], c.n, c.first, c.last)
		}
		for i := 1; i < len(got); i++ {
			if got[i] <= got[i-1] {
				t.Errorf("%s: slots out of order at %d: %s after %s", c.name, i, got[i], got[i-1])
			}
		}
	}
	if got := (period{from: d(2026, 3, 29), to: d(2026, 3, 30), granularity: "hour", loc: berlin}).slots(); strings.Join(got, " ") == "" || strings.Contains(strings.Join(got, " "), "T02:00") {
		t.Errorf("the skipped hour is a slot: %v", got)
	}
}

func TestScopeSQL(t *testing.T) {
	sc := scope{sites: []string{"shop"}, filters: map[string]string{"page": "/shop", "country": "", "entry": "/"}}
	args := []any{}
	w := sc.hits(&args)
	for _, want := range []string{"h.site = ANY($1)", "NOT h.dc", "h.path = $4", "e.entry_path = $5", "h.country = $6"} {
		if !strings.Contains(w, want) {
			t.Errorf("hits: %q is missing in %s", want, w)
		}
	}
	if len(args) != 6 || args[5] != "" {
		t.Errorf("hits args: %v", args)
	}
	args = []any{}
	sc.dc = true
	w = sc.sessions(&args)
	for _, want := range []string{"s.site = ANY($1)", "x.path = $4", "s.entry_path = $5", "s.country = $6"} {
		if !strings.Contains(w, want) {
			t.Errorf("sessions: %q is missing in %s", want, w)
		}
	}
	if strings.Contains(w, "s.dc") {
		t.Errorf("sessions with data-centre hits still filter them: %s", w)
	}
}

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{"google.com": "google.com", "=HYPERLINK(1)": "'=HYPERLINK(1)", "+1": "'+1", "-x": "'-x", "@a": "'@a", "": "", "/page": "/page"} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestQueryOf(t *testing.T) {
	r := httptest.NewRequest("GET", "/x?range=7d&country=DE&referrer=(none)&dc=1&page=&bogus=1", nil)
	q := QueryOf(r)
	if q.Range != "7d" || !q.IncludeDC || len(q.Filters) != 2 || q.Filters["country"] != "DE" || q.Filters["referrer"] != NoValue {
		t.Errorf("%+v", q)
	}
}

func TestHTTPStatus(t *testing.T) {
	if HTTPStatus(ErrBadQuery) != 400 || HTTPStatus(errors.New("x")) != 500 {
		t.Error("status of an error")
	}
}
