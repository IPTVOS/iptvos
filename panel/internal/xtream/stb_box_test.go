package xtream

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestRealBox(t *testing.T) {
	mag := "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3"
	chrome := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0 Safari/537.36"
	for _, c := range []struct {
		name, ua, serial, dev, model string
		fetch, want                  bool
	}{
		{"old MAG", mag, "123456789", "ABCDEF", "MAG254", false, true},
		{"new MAG with fetch headers", mag, "123456789", "ABCDEF", "MAG524", true, true},
		{"browser test mode", chrome, "", "", "Browser", true, false},
		{"browser with made-up serial", chrome, "1", "2", "MAG254", true, false},
		{"no serial", mag, "", "ABCDEF", "MAG254", false, false},
		{"no device id, box agent (firmware without GetUID)", mag, "123", "", "MAG254", false, true},
		{"no device id, unknown agent", "curl/8.0", "123", "", "MAG254", false, false},
	} {
		r := httptest.NewRequest("POST", "/stb/api/login", nil)
		r.Header.Set("User-Agent", c.ua)
		if c.fetch {
			r.Header.Set("Sec-Fetch-Mode", "cors")
			r.Header.Set("Sec-CH-UA", "\"Chromium\";v=\"129\"")
		}
		if got := realBox(r, c.serial, c.dev, c.model); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSTBBinding(t *testing.T) {
	now := time.Now()
	free := &store.Device{}
	bound := &store.Device{Serial: "123456789", DeviceID: "ABCDEF", BoundAt: &now}
	browserBound := &store.Device{DeviceID: "0123456789abcdef0123456789abcdef", BoundAt: &now} // by an older page
	unbound := &store.Device{BoundAt: &now}                                                    // bound with nothing to compare
	box := stbSignIn{serial: "123456789", devID: "ABCDEF", model: "MAG254", box: true}
	other := stbSignIn{serial: "987654321", devID: "FEDCBA", model: "MAG254", box: true}
	browser := stbSignIn{model: "Browser", box: true}
	oldBrowser := stbSignIn{devID: "0123456789abcdef0123456789abcdef", model: "Browser", box: true} // a cached older page
	app := stbSignIn{}                                                                              // a protocol app without serial and ID
	for _, c := range []struct {
		name         string
		lock         bool
		dev          *store.Device
		in           stbSignIn
		bind, refuse bool
	}{
		{"box binds a free device", true, free, box, true, false},
		{"browser does not bind", true, free, browser, false, false},
		{"older page with its made-up ID does not bind", true, free, oldBrowser, false, false},
		{"app without serial and ID does not bind", true, free, app, false, false},
		{"bound box signs in", true, bound, box, false, false},
		{"bound box refuses another box", true, bound, other, false, true},
		{"bound box refuses a browser", true, bound, browser, false, true},
		{"bound box refuses an older page", true, bound, oldBrowser, false, true},
		{"bound box lets an app without serial and ID in", true, bound, app, false, false},
		{"lock off: another box comes in", false, bound, other, false, false},
		{"lock off: a browser comes in", false, bound, browser, false, false},
		{"device bound by a browser refuses the box", true, browserBound, box, false, true},
		{"nothing to compare: nobody is refused", true, unbound, browser, false, false},
	} {
		if bind, refuse := stbBinding(c.lock, c.dev, c.in); bind != c.bind || refuse != c.refuse {
			t.Errorf("%s: bind %v refuse %v, want %v %v", c.name, bind, refuse, c.bind, c.refuse)
		}
	}
	// two browsers in a row with the same MAC: neither binds, so neither
	// locks the other out (the one-session rule still applies)
	dev := &store.Device{}
	for i := 0; i < 2; i++ {
		if bind, refuse := stbBinding(true, dev, browser); bind || refuse {
			t.Errorf("browser %d: bind %v refuse %v", i+1, bind, refuse)
		}
	}
}
