package logsafe

import (
	"strings"
	"testing"
)

// The forms access data takes on its way into a log: escaped, encoded, cut,
// without a scheme, in a path of the product. hunter2pw stands for what must
// not stay, bobuser for the user name beside it.
func TestScrubForms(t *testing.T) {
	for _, l := range []string{
		`open http://bobuser:hunter2pw@prov.example:8080/x failed`,
		`open http://bobuser:a'hunter2pw@prov.example/live/x failed`,
		`open http://prov.example/live/bobuser/my hunter2pw/12.ts failed`,
		`Get 'http://prov.example/live/bobuser/hunter2pw/12.ts': EOF`,
		`HTTP://bobuser:hunter2pw@prov.example/`,
		`//bobuser:hunter2pw@prov.example/x`,
		`bobuser:hunter2pw@10.0.0.1:80`,
		`proxy prov.example:3128:bobuser:hunter2pw refused`,
		`GET /api/admin/streams/42/preview-file/hunter2pw/0.ts`,
		`GET /api/shop/ref/hunter2pw`,
		`srt://in.example:9000?streamid=hunter2pw&passphrase=hunter2pw&latency=200000&pkt_size=1316`,
		`ingest: sender refused streamid=hunter2pw`,
		`{"stream_id_key":1,"streamid":"hunter2pw","passphrase":"hunter2pw"}`,
		`rtmp://in.example:1935/live/hunter2pw`,
		`rtmp://in.example/live playpath=hunter2pw`,
		`GET /bobuser/hunter2pw/12.ts 404`,
		`bobuser/hunter2pw/12.ts: not found`,
		`dial prov.example:8080/bobuser/hunter2pw/12.ts`,
		`prov.example/live/bobuser/hunter2pw/12.ts`,
		`{"url":"http:\/\/prov.example\/live\/bobuser\/hunter2pw\/12.ts"}`,
		`{"url":"http:\/\/bobuser:hunter2pw@prov.example\/x"}`,
		`{"a":"{\"username\":\"bobuser\",\"password\":\"hunter2pw\"}"}`,
		`body "{\\\"password\\\":\\\"hunter2pw\\\"}"`,
		`{"p\u0061ssword":"hunter2pw"}`,
		`{"password":"ab\"hunter2pw"}`,
		`http%3A%2F%2Fprov.example%2Flive%2Fbobuser%2Fhunter2pw%2F12.ts`,
		`http%253A%252F%252Fbobuser%253Ahunter2pw%2540prov.example`,
		`password%3Dhunter2pw`,
		`password=a%26hunter2pw`,
		`username=bobuser&password=a&pw=hunter2pw`,
		`password=a&hunter2pw`, `password=a,hunter2pw`, `password=a;hunter2pw`,
		"password:\nhunter2pw",
		`pin=hunter2pw`, `PIN: hunter2pw`, `passphrase=hunter2pw`, `X-Api-Key: hunter2pw`, `sid=hunter2pw`,
		`the password is hunter2pw`, `invalid token hunter2pw`,
		`ffmpeg -i x -password hunter2pw -y`, `tool --api-key hunter2pw`,
		`Cookie: a=1; b=hunter2pw`, `Set-Cookie: a=1; b=hunter2pw`,
		`Authorization: Digest username="bobuser", response="hunter2pw"`,
		`AUTH PLAIN hunter2pw`,
		"pass\u200bword=hunter2pw",
		`GET /playlist/bobuser/hunter2pw/m3u_plus 500`, `GET /epg/bobuser/hunter2pw/gz 500`,
		`GET /timeshift/bobuser/hunter2pw/60/2026-01-01:10-00/12.ts`,
		`GET /s/hunter2pw/portal.php`, `GET /s/hunter2pw/c/`, `GET /xmltv/hunter2pw`, `GET /vodrelay/hunter2pw/x.mp4`, `GET /play/hunter2pw/ts`,
		"user: " + Mark + "bobuser hunter2pw" + Mark + " below",
		strings.Repeat("x ", MaxLine/2-4) + "password=hunter2pw",                               // the cut falls into it
		strings.Repeat("x ", 2*MaxLine-4) + "hunter2pw/" + strings.Repeat("y", 300) + "/12.ts", // and the first one
		"http://a.example/" + strings.Repeat("y", 4*MaxLine-25) + " hunter2pwhunter2pwhunter2pwhunter2pw",
	} {
		if out := NoNames(Scrub(l)); strings.Contains(out, "hunter") || strings.Contains(out, "bobuser") {
			t.Errorf("Scrub(%.200q)\n  = %q", l, out)
		}
	}
	for _, l := range []string{`box 001a79aabbcc`, `box 001a.79aa.bbcc`, `box 00%3A1A%3A79%3AAA%3ABB%3ACC`, `mail to jürgen@münchen.example`} {
		if out := Scrub(l); strings.Contains(strings.ToLower(out), "bb") || strings.Contains(out, "jürgen") {
			t.Errorf("Scrub(%q) = %q", l, out)
		}
	}
}

// What tells nobody anything about a login stays readable.
// A login may be a word of the product's own paths.
func TestScrubLoginIsAWord(t *testing.T) {
	for _, in := range []string{"GET /live/users/channels/12.ts", "GET http://prov.example/movie/users/channels/7.mp4", "live/users/channels/12.ts", "GET /play/users/ts",
		"GET /timeshift/users/channels/60/2030-01-02:10-00/7.ts", "GET /playlist/users/channels/m3u_plus"} {
		if got := Scrub(in); strings.Contains(got, "users") || strings.Contains(got, "channels") {
			t.Errorf("%s -> %s", in, got)
		}
	}
	for _, in := range []string{"GET /api/admin/series/42/episodes", "GET /api/admin/epg/sources", "GET /api/admin/live/channels"} {
		if got := Scrub(in); got != in {
			t.Errorf("%s -> %s", in, got)
		}
	}
}

func TestScrubKeepsTheRest(t *testing.T) {
	for _, l := range []string{
		"listen tcp 0.0.0.0:8080: bind: address already in use",
		"GET /api/admin/lines/42 took 1.2s", "GET /healthz 200", "Request failed: GET /api/admin/ops-incidents: context canceled", "GET /api/admin/tickets/counts", "GET /api/admin/inbox", "POST /lb/v1/report: connection refused",
		"write /var/lib/iptvos/hls/c12/3.ts: no space left on device",
		"video/mp2t, audio/mp4; TCP/IP 12/50 MB/s n/a 12/30/2026",
		"100% of 250 frames at 25 fps", "VLC/3.0.20 LibVLC/3.0.20",
		"dial tcp prov.example:8080: connect: connection refused",
		"open http://[2001:db8::1]:8080: refused", "open http://[2001:db8::1]",
		"channel c12: source 2 (http://prov.example:8080) took over",
	} {
		if out := Scrub(l); out != l {
			t.Errorf("%q\n became %q", l, out)
		}
	}
	// what was replaced before stays, in a path and after a name
	keep := func(w string) bool { return strings.HasPrefix(w, "line-") }
	if out := ScrubKeep("user=line-1 GET /live/line-1/line-2/12.ts from /live/x/y/3.ts", keep); out != "user=line-1 GET /live/line-1/line-2/12.ts from /live/[removed]/3.ts" {
		t.Errorf("%q", out)
	}
}

func TestEveryAddressForm(t *testing.T) {
	for in, want := range map[string]string{
		"from ::ffff:198.51.100.23 to":       "from [address] to",
		"from=::ffff:198.51.100.23:8080":     "from=[address]:8080",
		"peer:198.51.100.23:80 010.1.2.003":  "peer:[address]:80 [address]",
		"fe80::1%eth0 and [2001:db8::1]:443": "[address] and [[address]]:443",
		"198-51-100-23.isp.example":          "[address].isp.example",
		"12:30:05 2.1.0 2026-01-02 c0:ff":    "12:30:05 2.1.0 2026-01-02 c0:ff",
	} {
		if got := Hidden(in); got != want {
			t.Errorf("Hidden(%q) = %q, want %q", in, got, want)
		}
	}
}

// One pass, the longest first: a name inside another one breaks no mark.
func TestMarkNamesOverlap(t *testing.T) {
	text := MarkNames("annabel and anna, xannax; ann-e", "anna", "annabel", "ann-e", "", "anna")
	if got := NoNames(text); got != "[name] and [name], xannax; [name]" {
		t.Errorf("%q", got)
	}
	if got := NoNames(MarkNames("mail:xannax", "anna")); got != "mail:x[name]x" {
		t.Errorf("only inside a word: %q", got)
	}
	// 40 names in a row, and one the text was cut in
	long := MarkNames(strings.Repeat("bob ", 40), "bob")
	if got := Names(Scrub(long), nil); got != strings.Repeat("bob ", 40) {
		t.Errorf("%q", got)
	}
}
