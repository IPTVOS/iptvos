package playscheme

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestChoose(t *testing.T) {
	for _, c := range []struct {
		line    string
		client  Client
		httpsOK bool
		want    string
	}{
		{Auto, TLS, true, "https"},
		{"", TLS, true, "https"}, // no setting: auto
		{Auto, Legacy, true, "http"},
		{Auto, Unknown, true, "http"},
		{Auto, TLS, false, "http"}, // no certificate for the address: HTTP, which always works
		{HTTPS, Legacy, true, "https"},
		{HTTPS, Unknown, true, "https"},
		{HTTPS, TLS, false, "http"}, // forced, but the server has no certificate
		{HTTP, TLS, true, "http"},
		{HTTP, Unknown, false, "http"},
	} {
		if got := Choose(c.line, c.client, c.httpsOK); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		name    string
		target  string
		ua      string
		headers map[string]string
		secure  bool
		box     bool
		want    Client
	}{
		{"MAG box", "/live/a/b/1.ts", "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3", nil, false, true, Legacy},
		{"MAG box on an HTTPS portal", "/live/a/b/1.ts", "Mozilla/5.0 MAG250 stbapp", nil, true, true, Legacy},
		{"a portal session over HTTP", "/live/a/b/1.ts", "Lavf/58.76.100", nil, false, true, Legacy},
		{"the HTML portal's player on a box", "/live/a/b/1.m3u8?player=html", "Mozilla/5.0 MAG250 stbapp", nil, false, true, TLS},
		{"browser", "/live/a/b/1.m3u8", "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0", map[string]string{"Sec-Fetch-Mode": "cors"}, false, false, TLS},
		{"web player script", "/movie/a/b/1.mp4", "Mozilla/5.0", map[string]string{"Sec-Fetch-Dest": "empty"}, false, false, TLS},
		{"our app", "/live/a/b/1.ts", "IPTVOS-App/1.4.0 (Android 14; Pixel 8)", nil, false, false, TLS},
		{"anything over HTTPS", "/live/a/b/1.ts", "VLC/3.0.21 LibVLC/3.0.21", nil, true, false, TLS},
		{"unknown player over HTTP", "/live/a/b/1.ts", "VLC/3.0.21 LibVLC/3.0.21", nil, false, false, Unknown},
		{"no user agent", "/get.php", "", nil, false, false, Unknown},
		// L7: MAG by token, not by any "mag"
		{"MAG with a space", "/live/a/b/1.ts", "Mozilla/5.0 (Linux) MAG 424 Safari", nil, false, false, Legacy},
		{"Infomir firmware", "/get.php", "InfomirBrowser/3.0", nil, false, false, Legacy},
		{"Infomir by name", "/get.php", "Mozilla/5.0 Infomir player", nil, false, false, Legacy},
		{"Magenta TV app over HTTPS", "/live/a/b/1.ts", "MagentaTV/2.1 (Android 13)", nil, true, false, TLS},
		{"ImageMagick-ish client", "/get.php", "ImageMagick/7.1", nil, false, false, Unknown},
		{"an app's portal session over HTTPS", "/live/a/b/1.ts", "SmartSTB/2.0", nil, true, true, Legacy},
		{"the HTML player on an HTTPS portal", "/live/a/b/1.m3u8?player=html", "Mozilla/5.0", nil, true, true, TLS},
	} {
		r := httptest.NewRequest("GET", c.target, nil)
		r.Header.Set("User-Agent", c.ua)
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := Classify(r, c.secure, c.box); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestWithFrom(t *testing.T) {
	if _, ok := From(context.Background()); ok {
		t.Fatal("a preference without With")
	}
	p, ok := From(With(context.Background(), HTTP, TLS))
	if !ok || p.Line != HTTP || p.Client != TLS {
		t.Fatalf("%+v %v", p, ok)
	}
	if !Valid(Auto) || !Valid(HTTPS) || !Valid(HTTP) || Valid("") || Valid("ftp") {
		t.Fatal("Valid")
	}
}
