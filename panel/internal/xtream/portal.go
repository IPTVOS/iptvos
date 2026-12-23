package xtream

import (
	"crypto/sha1"
	"embed"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
)

// The panel's own set-top box portal. MAG boxes and emulators (Smart STB …)
// load it from the line's portal URL http://<panel>/s/<token>/c/ (the token
// is the line's secret, see stb.go) – or, while the per-line portal is off,
// from the shared http://<panel>/c/ (also /stalker_portal/c/, the path many
// boxes are preset to). It is plain ES5 JavaScript so it runs on old box
// browsers, and it is branded from Settings › Set-top boxes: name, logo,
// accent colour and an own stylesheet. The page itself holds nothing
// secret: its API calls go to the same /s/<token>/… base it was loaded from.
//
// index.html loads xpcom.common.js and version.js, the files a Ministra
// loader page carries, for apps that probe a portal for them (Smart STB,
// StbEmu). The page holds no HTML comment and names those files only in
// their <script> tags: an emulator that inserts its bridge script next to a
// mention of them (Stb Emulator for Windows showed its bridge as text over
// a page that named them in a comment) must land in front of a real tag, or
// the bridge ends up in the comment, breaks out at its first "-->", shows
// as text and never sets up the box API (gSTB, the MAC).

//go:embed portal
var portalFS embed.FS

func (h *Handler) registerPortal(mux *http.ServeMux) {
	for _, base := range []string{"/c", "/stalker_portal/c", portalTokenPrefix + "/c", portalTokenPrefix + "/stalker_portal/c"} {
		b := base
		mux.HandleFunc("GET "+b, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path+"/", http.StatusFound) })
		mux.HandleFunc("GET "+b+"/{$}", h.portalIndex) // exact: /<user>/<pass>/<file> stays the XC stream URL
		mux.HandleFunc("GET "+b+"/{file}", h.portalFile)
	}
}

// portalIndex serves index.html with the branding of the panel.
func (h *Handler) portalIndex(w http.ResponseWriter, r *http.Request) {
	page, err := portalFS.ReadFile("portal/index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	v := h.set.Get()
	name, logo, color := h.portalBrand(r)
	cfg, _ := json.Marshal(map[string]any{"name": name, "logo": logo, "color": color, "lang": h.b.Default(),
		// The shared /c/ while every line has its own portal URL: the page
		// loads and tells the box that this address is not its portal.
		"shared_closed": portalTokenOf(r) == "" && v.StbPortalPerLine,
		// The "mac" cookie MAG firmware and emulators send: the MAC when the
		// page cannot ask the box API (an emulator without GetDeviceMacAddress,
		// an HttpOnly cookie). NormalizeMAC keeps it to hex digits and colons.
		"mac": cookieMAC(r)})
	// </script> cannot appear in JSON from json.Marshal ("<" is escaped).
	// The title names the portal type (apps that probe a Stalker portal look for it); the brand is in window.PORTAL.
	head := "<title>stalker_portal</title>\n<script>window.PORTAL=" + string(cfg) + ";</script>\n"
	if c := color; c != "" {
		head += "<style>:root{--accent:" + c + "}</style>\n"
	}
	if css := strings.TrimSpace(v.PortalCSS); css != "" {
		head += "<style>\n" + strings.ReplaceAll(css, "</", "<\\/") + "\n</style>\n"
	}
	out := strings.Replace(string(page), "<!--PORTAL-HEAD-->", head, 1)
	// Cache busting: boxes keep files for an hour, updates must arrive at once.
	for _, f := range []string{"app.js", "style.css", "hls.min.js"} {
		out = strings.Replace(out, `"`+f+`"`, `"`+f+"?v="+portalVersion(f)+`"`, 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(out))
}

func (h *Handler) portalFile(w http.ResponseWriter, r *http.Request) {
	name := path.Base(r.PathValue("file"))
	if name == "index.html" {
		h.portalIndex(w, r)
		return
	}
	data, err := portalFS.ReadFile("portal/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if name == "style.css" {
		// Old box browsers know no CSS variables: resolve them (with the
		// accent colour of the brand shown on this host) into plain values.
		_, _, color := h.portalBrand(r)
		data = []byte(resolveCSSVars(string(data), map[string]string{"--accent": color}))
		w.Header().Set("Cache-Control", "no-cache")
	}
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	_, _ = w.Write(data)
}

// portalBrand is what the boxes show: the portal settings, or under a
// reseller's domain the reseller's brand.
func (h *Handler) portalBrand(r *http.Request) (name, logo, color string) {
	v := h.set.Get()
	name, logo, color = v.PortalName, v.PortalLogo, v.PortalColor
	if name == "" {
		name = h.serverName()
	}
	if b := h.brands.ForHost(r.Context(), r.Host); b != nil {
		name = b.Name
		if b.Logo != "" {
			logo = b.Logo
		}
		if b.Color != "" {
			color = b.Color
		}
	}
	return name, logo, color
}

var portalHashes sync.Map

// portalVersion is a short content hash of an embedded portal file.
func portalVersion(name string) string {
	if v, ok := portalHashes.Load(name); ok {
		return v.(string)
	}
	data, _ := portalFS.ReadFile("portal/" + name)
	sum := sha1.Sum(data)
	v := hex.EncodeToString(sum[:4])
	portalHashes.Store(name, v)
	return v
}

var cssVarDecl = regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*([^;]+);`)
var cssVarUse = regexp.MustCompile(`var\((--[a-z0-9-]+)\)`)

// resolveCSSVars replaces var(--x) with the values declared in the first
// :root block; overrides (non-empty) win.
func resolveCSSVars(css string, overrides map[string]string) string {
	vals := map[string]string{}
	if i := strings.Index(css, ":root"); i >= 0 {
		if end := strings.Index(css[i:], "}"); end > 0 {
			for _, m := range cssVarDecl.FindAllStringSubmatch(css[i:i+end], -1) {
				vals[m[1]] = strings.TrimSpace(m[2])
			}
		}
	}
	for k, v := range overrides {
		if v != "" {
			vals[k] = v
		}
	}
	return cssVarUse.ReplaceAllStringFunc(css, func(m string) string {
		if v, ok := vals[cssVarUse.FindStringSubmatch(m)[1]]; ok {
			return v
		}
		return m
	})
}
