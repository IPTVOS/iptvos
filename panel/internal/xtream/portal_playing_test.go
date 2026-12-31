package xtream

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// playingHarness runs portal/app.js in Node with a stub page, calls
// STB.play() and STB.stop() and prints the class of <html> and <body> after
// each.
const playingHarness = `
const fs = require('fs'), vm = require('vm');
const sc = JSON.parse(process.argv[2]);
const el = (c) => ({ style: {}, innerHTML: '', className: c || '', addEventListener() {}, removeEventListener() {}, removeAttribute() {}, load() {}, pause() {}, play() {} });
const els = { stage: el(), app: el(), vid: el(), toast: el() };
function XHR() {}
XHR.prototype.open = function () {};
XHR.prototype.setRequestHeader = function () {};
XHR.prototype.send = function () {};
const win = {
  PORTAL: {}, innerWidth: 1280, innerHeight: 720, addEventListener() {},
  localStorage: { getItem: () => null, setItem() {} },
  atob: (s) => Buffer.from(s, 'base64').toString('binary'),
};
if (sc.box) win.gSTB = { Play() {}, Stop() {}, InitPlayer() {}, GetDeviceMacAddress: () => '00:1A:79:00:00:01' };
const doc = { getElementById: (id) => els[id] || el(), addEventListener() {}, cookie: '', documentElement: el(sc.html), body: el(sc.body) };
const ctx = {
  window: win, document: doc,
  navigator: { language: 'en' }, location: { search: '', pathname: '/c/', protocol: 'http:', host: 'tv.example' },
  XMLHttpRequest: XHR, setInterval() {}, setTimeout() {}, clearTimeout() {}, escape, Date, JSON, Math, String, Number, Array, Object, RegExp, isFinite, parseInt, encodeURIComponent, decodeURIComponent,
};
vm.createContext(ctx);
const src = fs.readFileSync(process.argv[1], 'utf8').replace(/\}\)\(\);\s*$/, 'window.__STB = STB;\n})();');
vm.runInContext(src, ctx);
const cls = () => ({ html: doc.documentElement.className, body: doc.body.className });
const out = {};
win.__STB.play('http://tv.example/live/1.m3u8'); out.play = cls();
win.__STB.play('http://tv.example/live/2.m3u8'); out.again = cls();
win.__STB.stop(); out.stop = cls();
console.log(JSON.stringify(out));
`

type classes struct{ HTML, Body string }

// While a channel plays on a box, "playing" is on <html> and <body> (once,
// however often play() runs), and stop() takes it off both again without
// touching the page's other classes. In a browser it is only on <body>: with
// no video plane behind the page, a transparent <html> shows white.
func TestPortalPlayingClass(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	for _, sc := range []map[string]any{
		{"box": true},
		{"box": false},
		{"box": true, "html": "theme-x", "body": "replaying"},
		{"box": false, "html": "theme-x", "body": "replaying"},
	} {
		raw, _ := json.Marshal(sc)
		out, err := exec.Command(node, "-e", playingHarness, "portal/app.js", string(raw)).CombinedOutput()
		if err != nil {
			t.Fatalf("node: %v\n%s", err, out)
		}
		var r struct{ Play, Again, Stop classes }
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		html, _ := sc["html"].(string)
		body, _ := sc["body"].(string)
		with := func(c string) string { return strings.TrimSpace(c + " playing") }
		want := classes{html, with(body)}
		if sc["box"] == true {
			want.HTML = with(html)
		}
		if r.Play != want || r.Again != want {
			t.Errorf("%s: playing = %+v, again = %+v, want %+v", raw, r.Play, r.Again, want)
		}
		if r.Stop != (classes{html, body}) {
			t.Errorf("%s: after stop = %+v, want %q / %q", raw, r.Stop, html, body)
		}
	}
}

// The background of <html> and <body> from portal/style.css, for an element
// with and without the "playing" class: transparent while playing (the root
// background paints the whole canvas, above the box's video plane), the
// theme's --bg otherwise.
func TestPortalPlayingTransparent(t *testing.T) {
	raw, err := os.ReadFile("portal/style.css")
	if err != nil {
		t.Fatal(err)
	}
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(raw), "")
	bg := regexp.MustCompile(`--bg:\s*([^;]+);`).FindStringSubmatch(css)
	if bg == nil {
		t.Fatal("no --bg in :root")
	}
	type rule struct{ sel, decl string }
	var rules []rule
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^}]*)\}`).FindAllStringSubmatch(css, -1) {
		for _, s := range strings.Split(m[1], ",") {
			rules = append(rules, rule{strings.TrimSpace(s), m[2]})
		}
	}
	// background returns the cascaded background of a lone tag.class element:
	// highest specificity wins, then the later rule. Only selectors for the
	// element itself count (no descendant or :has() selectors).
	background := func(tag string, playing bool) string {
		val, best := "", -1
		for _, r := range rules {
			parts := strings.Split(r.sel, ".")
			if parts[0] != tag || len(parts) > 2 || strings.ContainsAny(r.sel, " :>+~[") {
				continue
			}
			spec := 1
			if len(parts) == 2 {
				if parts[1] != "playing" || !playing {
					continue
				}
				spec = 11
			}
			if m := regexp.MustCompile(`(?:^|;)\s*background:\s*([^;]+)`).FindStringSubmatch(r.decl); m != nil && spec >= best {
				val, best = strings.TrimSpace(m[1]), spec
			}
		}
		return strings.ReplaceAll(val, "var(--bg)", strings.TrimSpace(bg[1]))
	}
	for _, tag := range []string{"html", "body"} {
		if got := background(tag, true); got != "transparent" {
			t.Errorf("%s.playing background = %q, want transparent", tag, got)
		}
		if got := background(tag, false); got != strings.TrimSpace(bg[1]) {
			t.Errorf("%s background = %q, want --bg %s", tag, got, bg[1])
		}
	}
}
