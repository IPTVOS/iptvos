package site

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/emailhtml"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed assets
var assetFS embed.FS

// ---- templates --------------------------------------------------------------------

type templates struct{ t *template.Template }

func mustTemplates() *templates {
	ts := &templates{}
	ts.t = template.Must(template.New("sf").Funcs(template.FuncMap{
		// render draws a template picked at run time (the theme's layout, hero
		// and plans; a section's template by its type)
		"render": func(name string, data any) (template.HTML, error) {
			var b bytes.Buffer
			if err := ts.t.ExecuteTemplate(&b, name, data); err != nil {
				return "", err
			}
			return template.HTML(b.String()), nil
		},
		"icon":  icon,
		"stars": stars,
	}).ParseFS(templateFS, "templates/*.html"))
	return ts
}

func (s *Service) exec(name string, v *view) ([]byte, error) {
	var b bytes.Buffer
	if err := s.tpl.t.ExecuteTemplate(&b, name, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Render draws a page of a storefront in a language.
func (s *Service) Render(ctx context.Context, f *store.Storefront, page *store.StorefrontPage, lang string, o Options) ([]byte, error) {
	if f == nil || page == nil {
		return nil, errors.New("site: no storefront or page")
	}
	v := s.newView(ctx, f, lang, o)
	s.buildPage(ctx, v, page)
	return s.exec("doc", v)
}

// ---- theme files ------------------------------------------------------------------

// asset is an embedded file as it is served.
type asset struct {
	data, gz []byte
	ctype    string
}

// assets are the theme files: one stylesheet per theme (the shared rules
// followed by the theme's own), the script and the fonts. Their addresses
// carry a version – a hash of all of them – so browsers keep them for good
// and still get a new release at once.
type assets struct {
	files map[string]asset
	ver   string
}

var ctypes = map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".woff2": "font/woff2", ".webp": "image/webp"}

func loadAssets() *assets {
	a := &assets{files: map[string]asset{}}
	raw := map[string][]byte{}
	_ = fs.WalkDir(assetFS, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if data, err := fs.ReadFile(assetFS, p); err == nil {
			raw[strings.TrimPrefix(p, "assets/")] = data
		}
		return nil
	})
	sum := sha256.New()
	add := func(name string, data []byte) {
		ct := ctypes[path.Ext(name)]
		if ct == "" {
			return
		}
		f := asset{data: data, ctype: ct}
		if strings.HasPrefix(ct, "text/") {
			var buf bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			_, _ = zw.Write(data)
			_ = zw.Close()
			f.gz = buf.Bytes()
		}
		a.files[name] = f
		sum.Write([]byte(name))
		sum.Write(data)
	}
	for _, t := range storefront.Themes() {
		css := append(append([]byte{}, raw["base.css"]...), raw["theme-"+t.ID+".css"]...)
		add(t.ID+".css", css)
	}
	add("sf.js", raw["sf.js"])
	// in a fixed order, so the version is the same on every start
	for _, name := range sortedKeys(raw) {
		if strings.HasPrefix(name, "fonts/") || strings.HasPrefix(name, "thumbs/") {
			add(name, raw[name])
		}
	}
	a.ver = hex.EncodeToString(sum.Sum(nil))[:10]
	return a
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j-1] > keys[j]; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
	return keys
}

// url is the address of a theme file.
func (a *assets) url(name string) string { return "/sf/assets/" + name + "?v=" + a.ver }

// artURL is the address of a storefront's brand art (storefront.HeroArtFor):
// what it is drawn from is all in the address – the colours, the storefront's
// id and the grid of its theme – so it needs no look-up and is kept for good.
func (a *assets) artURL(theme string, tok map[string]string, id int64) string {
	hex := func(k string) string { return strings.ToLower(strings.TrimPrefix(tok[k], "#")) }
	g := "0"
	if storefront.HeroKitOf(theme).Grid {
		g = "1"
	}
	return "/sf/art/hero.svg?c=" + hex("primary") + "-" + hex("accent") + "-" + hex("bg") + "-" + hex("fg") +
		"&s=" + strconv.FormatInt(id, 10) + "&g=" + g + "&v=" + a.ver
}

// ---- tokens as CSS ----------------------------------------------------------------

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// safeTokens are the tokens of a storefront with every value checked again:
// what ends up in the page's style is a colour or a word of a list, whatever
// the database holds.
func safeTokens(theme string, own map[string]string) map[string]string {
	preset := storefront.ThemeByID(theme).Tokens
	out := storefront.Tokens(theme, own)
	lists := map[string][]string{"font_heading": storefront.Fonts, "font_body": storefront.Fonts, "radius": storefront.Radii,
		"density": storefront.Densities, "mode": storefront.Modes, "hero_style": storefront.HeroStyles}
	for k, v := range out {
		ok := false
		if list, isList := lists[k]; isList {
			ok = has(list, v)
		} else if has(storefront.ColorTokens, k) {
			ok = hexColor.MatchString(v)
		}
		if !ok {
			if p, known := preset[k]; known {
				out[k] = p
			} else {
				delete(out, k)
			}
		}
	}
	return out
}

// font is a typeface the themes can use: its files, and a fallback face of
// a font every device has, stretched to the same widths and heights, so the
// text does not jump when the real font arrives.
type font struct {
	family   string
	stack    string // the rest of the font stack
	faces    []face
	fallback string // local font of the fallback face
	adjust   string // its size-adjust, ascent-, descent-override
	preload  string // the file the first screen needs
}

type face struct {
	file   string // with %s for the subset (latin, latin-ext)
	weight string
	style  string
}

const (
	rangeLatin    = "U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD"
	rangeLatinExt = "U+0100-02BA,U+02BD-02C5,U+02C7-02CC,U+02CE-02D7,U+02DD-02FF,U+0304,U+0308,U+0329,U+1D00-1DBF,U+1E00-1E9F,U+1EF2-1EFF,U+2020,U+20A0-20AB,U+20AD-20C0,U+2113,U+2C60-2C7F,U+A720-A7FF"
	sansStack     = `system-ui,-apple-system,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif`
	serifStack    = `Georgia,"Times New Roman",serif`
)

var fonts = map[string]font{
	"inter": {family: "Inter", stack: sansStack, fallback: "Arial", adjust: "size-adjust:107%;ascent-override:90%;descent-override:22.5%;line-gap-override:0%",
		faces: []face{{"inter-%s-wght-normal.woff2", "100 900", "normal"}}, preload: "inter-latin-wght-normal.woff2"},
	"archivo": {family: "Archivo", stack: sansStack, fallback: "Arial", adjust: "size-adjust:102%;ascent-override:86%;descent-override:20.5%;line-gap-override:0%",
		faces: []face{{"archivo-%s-wght-normal.woff2", "100 900", "normal"}}, preload: "archivo-latin-wght-normal.woff2"},
	"oswald": {family: "Oswald", stack: `"Arial Narrow",` + sansStack, fallback: "Arial", adjust: "size-adjust:81%;ascent-override:147%;descent-override:36%;line-gap-override:0%",
		faces: []face{{"oswald-%s-wght-normal.woff2", "200 700", "normal"}}, preload: "oswald-latin-wght-normal.woff2"},
	"barlow-condensed": {family: "Barlow Condensed", stack: `"Arial Narrow",` + sansStack, fallback: "Arial", adjust: "size-adjust:77%;ascent-override:130%;descent-override:26%;line-gap-override:0%",
		faces: []face{{"barlow-condensed-%s-600-normal.woff2", "600", "normal"}, {"barlow-condensed-%s-700-normal.woff2", "700", "normal"},
			{"barlow-condensed-%s-700-italic.woff2", "700", "italic"}}, preload: "barlow-condensed-latin-700-italic.woff2"},
	"source-serif": {family: "Source Serif 4", stack: serifStack, fallback: "Georgia", adjust: "size-adjust:96%;ascent-override:108%;descent-override:35%;line-gap-override:0%",
		faces:   []face{{"source-serif-4-%s-wght-normal.woff2", "200 900", "normal"}, {"source-serif-4-%s-wght-italic.woff2", "200 900", "italic"}},
		preload: "source-serif-4-latin-wght-normal.woff2"},
}

var (
	radii     = map[string]string{"none": "0px", "sm": "4px", "md": "10px", "lg": "16px", "xl": "24px"}
	densities = map[string]string{"compact": "3.25rem", "normal": "4.75rem", "airy": "6.5rem"}
)

// fontStack is the font-family value of a font token.
func fontStack(id string) string {
	f, ok := fonts[id]
	if !ok {
		return sansStack
	}
	return `"` + f.family + `","` + f.family + ` Fallback",` + f.stack
}

// themeStyle is the inline style of a page: the faces of its two fonts and
// the tokens as custom properties. Everything in it comes from fixed lists
// or is a checked colour.
func themeStyle(tok map[string]string, a *assets) template.CSS {
	var b strings.Builder
	done := map[string]bool{}
	for _, id := range []string{tok["font_heading"], tok["font_body"]} {
		f, ok := fonts[id]
		if !ok || done[id] {
			continue
		}
		done[id] = true
		for _, fc := range f.faces {
			for _, sub := range []struct{ name, uni string }{{"latin-ext", rangeLatinExt}, {"latin", rangeLatin}} {
				b.WriteString(`@font-face{font-family:"` + f.family + `";font-style:` + fc.style + `;font-weight:` + fc.weight + `;font-display:swap;src:url(` +
					a.url("fonts/"+strings.Replace(fc.file, "%s", sub.name, 1)) + `) format("woff2");unicode-range:` + sub.uni + `}`)
			}
		}
		b.WriteString(`@font-face{font-family:"` + f.family + ` Fallback";src:local("` + f.fallback + `");` + f.adjust + `}`)
	}
	b.WriteString(":root{")
	for _, k := range storefront.ColorTokens {
		b.WriteString("--sf-" + strings.ReplaceAll(k, "_", "-") + ":" + tok[k] + ";")
	}
	b.WriteString("--sf-font-h:" + fontStack(tok["font_heading"]) + ";--sf-font-b:" + fontStack(tok["font_body"]) + ";")
	b.WriteString("--sf-radius:" + radii[tok["radius"]] + ";--sf-space:" + densities[tok["density"]] + ";color-scheme:" + tok["mode"] + "}")
	return template.CSS(b.String())
}

// preloads are the font files the first screen of a page needs.
func preloads(tok map[string]string, a *assets) []string {
	var out []string
	for _, id := range []string{tok["font_heading"], tok["font_body"]} {
		if f, ok := fonts[id]; ok {
			if u := a.url("fonts/" + f.preload); !has(out, u) {
				out = append(out, u)
			}
		}
	}
	return out
}

// ThemeColor is the colour browsers tint their bars with.
func (v *view) ThemeColor() string { return v.tokens["bg"] }

// ---- rich text --------------------------------------------------------------------

var (
	styleAttr = regexp.MustCompile(` style="([^"]*)"`)
	alignCSS  = regexp.MustCompile(`text-align:\s*(left|center|right|justify)`)
	blankLink = strings.NewReplacer(` target="_blank">`, ` target="_blank" rel="noopener">`, "<h1", "<h2", "</h1>", "</h2>", "<img ", `<img loading="lazy" decoding="async" `)
)

// richHTML is a text block of the owner on its way to the page: cleaned
// once more with the allow-list it was saved with, then freed of the
// styles that cleaning writes for e-mails (the theme styles the text; only
// an alignment stays), with its headings below the page's own.
func richHTML(h string) template.HTML {
	if strings.TrimSpace(h) == "" {
		return ""
	}
	clean, _ := emailhtml.Clean(h)
	clean = styleAttr.ReplaceAllStringFunc(clean, func(m string) string {
		if a := alignCSS.FindStringSubmatch(m); a != nil {
			return ` style="text-align:` + a[1] + `"`
		}
		return ""
	})
	return template.HTML(blankLink.Replace(clean))
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

func stripTags(h string) string {
	return strings.Join(strings.Fields(tagRe.ReplaceAllString(h, " ")), " ")
}

// AnalyticsSite is the name the visitor statistics file a storefront's
// hits under: "shop" for the default storefront (the shop of before),
// "sf:<slug>" for every other one.
func AnalyticsSite(f *store.Storefront) string { return f.AnalyticsSite() }

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
