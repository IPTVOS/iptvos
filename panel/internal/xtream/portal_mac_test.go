package xtream

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
)

// portalHarness runs portal/app.js in Node with a stub page, box API and
// XMLHttpRequest, and prints what the page did on start: the sign-in it sent
// (form fields) or the dialog it drew.
const portalHarness = `
const fs = require('fs'), vm = require('vm');
const sc = JSON.parse(process.argv[2]);
const el = () => ({ style: {}, innerHTML: '', className: '', addEventListener() {}, removeAttribute() {}, load() {}, pause() {} });
const els = { stage: el(), app: el(), vid: el(), toast: el() };
const ls = Object.assign({}, sc.storage || {});
let sent = null;
function XHR() {}
XHR.prototype.open = function (m, u) { this.url = u; };
XHR.prototype.setRequestHeader = function () {};
XHR.prototype.send = function (b) { if (/stb\/api\/login/.test(this.url)) sent = Object.fromEntries(new URLSearchParams(b || '')); };
const win = {
  PORTAL: sc.cfg || {}, innerWidth: 1280, innerHeight: 720, addEventListener() {},
  localStorage: { getItem: (k) => (k in ls ? ls[k] : null), setItem: (k, v) => { ls[k] = String(v); } },
  atob: (s) => Buffer.from(s, 'base64').toString('binary'),
};
if (sc.gstb) {
  const g = {};
  for (const [k, v] of Object.entries(sc.gstb)) g[k] = () => v;
  win.gSTB = g;
}
const ctx = {
  window: win, document: { getElementById: (id) => els[id] || el(), addEventListener() {}, cookie: sc.cookie || '', documentElement: { className: '' }, body: { className: '' } },
  navigator: { language: 'en' }, location: { search: sc.search || '', pathname: '/c/', protocol: 'http:', host: 'tv.example' },
  XMLHttpRequest: XHR, setInterval() {}, setTimeout() {}, clearTimeout() {}, escape, Date, JSON, Math, String, Number, Array, Object, RegExp, isFinite, parseInt, encodeURIComponent, decodeURIComponent,
};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[1], 'utf8'), ctx);
console.log(JSON.stringify({ sent, page: els.app.innerHTML, storage: ls }));
`

type portalRun struct {
	Sent    map[string]string `json:"sent"`
	Page    string            `json:"page"`
	Storage map[string]string `json:"storage"`
}

func runPortal(t *testing.T, scenario map[string]any) portalRun {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	sc, _ := json.Marshal(scenario)
	out, err := exec.Command(node, "-e", portalHarness, "portal/app.js", string(sc)).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var r portalRun
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return r
}

// The portal finds the device's MAC in this order: the box API (gSTB), the
// "mac" cookie (passed in by the panel as PORTAL.mac, else document.cookie),
// ?mac=, the MAC the browser used before. A box API without Play (an
// emulator that plays in the page's video element) still names the device.
func TestPortalMACOrder(t *testing.T) {
	const (
		api, cfg, cookie, query, stored = "00:1A:79:00:00:01", "00:1A:79:00:00:02", "00:1A:79:00:00:03", "00:1A:79:00:00:04", "00:1A:79:00:00:05"
	)
	gstb := map[string]any{"Play": "", "GetDeviceMacAddress": api, "GetDeviceSerialNumber": "SN1", "GetDeviceModel": "MAG250", "GetUID": "uid1"}
	noMAC := map[string]any{"GetDeviceMacAddress": "", "GetDeviceSerialNumber": "SN2", "GetDeviceModel": "MAG322"} // no Play either
	all := map[string]any{
		"cfg": map[string]any{"mac": cfg}, "cookie": "stb_lang=en; mac=" + url.QueryEscape(cookie) + "; timezone=Europe%2FBerlin",
		"search": "?mac=" + query, "storage": map[string]string{"iptvos.mac": `"` + stored + `"`},
	}
	with := func(extra map[string]any, drop ...string) map[string]any {
		m := map[string]any{}
		for k, v := range all {
			m[k] = v
		}
		for _, k := range drop {
			delete(m, k)
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name, mac, model, serial string
		sc                       map[string]any
	}{
		{"box API first", api, "MAG250", "SN1", with(map[string]any{"gstb": gstb})},
		{"box API without MAC or Play: the panel's cookie", cfg, "MAG322", "SN2", with(map[string]any{"gstb": noMAC})},
		{"document.cookie", cookie, "Browser", "", with(nil, "cfg")},
		{"?mac=", query, "Browser", "", with(nil, "cfg", "cookie")},
		{"stored", stored, "Browser", "", with(nil, "cfg", "cookie", "search")},
		{"a cookie that is no MAC is skipped", query, "Browser", "", with(map[string]any{"cookie": "mac=<script>"}, "cfg")},
	}
	for _, c := range cases {
		r := runPortal(t, c.sc)
		if r.Sent == nil {
			t.Errorf("%s: no sign-in; page %s", c.name, r.Page)
			continue
		}
		if !strings.EqualFold(r.Sent["mac"], c.mac) || r.Sent["model"] != c.model || r.Sent["sn"] != c.serial {
			t.Errorf("%s: signed in with %v, want mac %s model %s sn %q", c.name, r.Sent, c.mac, c.model, c.serial)
		}
		// A browser sends no hardware ID, so it never binds the MAC (and
		// never locks out the box that has it).
		if c.model == "Browser" && r.Sent["device_id"] != "" {
			t.Errorf("%s: browser sent device_id %q", c.name, r.Sent["device_id"])
		}
	}
	// ?mac= is remembered for the next start
	if r := runPortal(t, map[string]any{"search": "?mac=" + query}); r.Storage["iptvos.mac"] != `"`+query+`"` {
		t.Errorf("?mac= not stored: %v", r.Storage)
	}
	// nothing at all: the dialog with "?"
	if r := runPortal(t, map[string]any{}); r.Sent != nil || !strings.Contains(r.Page, `<div class="mac">?</div>`) {
		t.Errorf("no MAC: sent %v, page %s", r.Sent, r.Page)
	}
}

func TestCookieMAC(t *testing.T) {
	for cookie, want := range map[string]string{
		"mac=" + url.QueryEscape("00:1a:79:51:b0:83") + "; stb_lang=en": "00:1A:79:51:B0:83",
		"stb_lang=en; mac=00:1A:79:51:B0:83":                            "00:1A:79:51:B0:83",
		"mac=001A7951B083":                                              "00:1A:79:51:B0:83",
		"mac=%3Cscript%3E":                                              "",
		"stb_lang=en":                                                   "",
	} {
		r := httptest.NewRequest("GET", "/c/", nil)
		r.Header.Set("Cookie", cookie)
		if got := cookieMAC(r); got != want {
			t.Errorf("cookieMAC(%q) = %q, want %q", cookie, got, want)
		}
	}
}

// The portal page names xpcom.common.js and version.js only in their script
// tags and holds no HTML comment: an emulator that inserts its bridge script
// next to the first mention must not land inside a comment (where the
// bridge's own "-->" ends the comment and the rest shows as text).
func TestPortalPageMentionsLoaderFilesOnlyInTags(t *testing.T) {
	page, err := portalFS.ReadFile("portal/index.html")
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	if strings.Contains(strings.ReplaceAll(s, "<!--PORTAL-HEAD-->", ""), "<!--") {
		t.Error("index.html holds an HTML comment")
	}
	for _, f := range []string{"xpcom.common.js", "version.js"} {
		tag := `<script type="text/javascript" src="` + f + `"></script>`
		if strings.Count(s, f) != 1 || !strings.Contains(s, tag) {
			t.Errorf("%s must appear once, in %s", f, tag)
		}
	}
}
