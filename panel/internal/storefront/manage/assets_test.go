package manage

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{200, 30, 30, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReadImage(t *testing.T) {
	good := pngBytes(t, 40, 20)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 30, 10)), nil); err != nil {
		t.Fatal(err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="40"><rect width="120" height="40"/></svg>`)
	cases := []struct {
		name string
		data []byte
		kind string
		ext  string // "" = refused
		w, h int
	}{
		{"png", good, "hero", "png", 40, 20},
		{"jpeg", jpg.Bytes(), "section", "jpg", 30, 10},
		{"svg logo", svg, "logo", "svg", 120, 40},
		{"svg favicon", svg, "favicon", "svg", 120, 40},
		{"svg as a hero image", svg, "hero", "", 0, 0},
		{"empty", nil, "logo", "", 0, 0},
		{"text", []byte("hello"), "logo", "", 0, 0},
		{"html that claims nothing", []byte("<html><body>x</body></html>"), "logo", "", 0, 0},
		{"a png header and nothing else", good[:20], "logo", "", 0, 0},
		{"a cut png", good[:len(good)-12], "logo", "", 0, 0},
		{"gif", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "logo", "", 0, 0},
		{"too large", append(append([]byte{}, good...), make([]byte, maxUpload)...), "hero", "", 0, 0},
	}
	for _, c := range cases {
		out, ext, w, h, err := readImage(c.data, c.kind)
		if (err == nil) != (c.ext != "") || ext != c.ext || w != c.w || h != c.h {
			t.Errorf("%s: ext %q %dx%d, %v", c.name, ext, w, h, err)
		}
		if err == nil && c.ext != "svg" && !bytes.Equal(out, c.data) {
			t.Errorf("%s: a bitmap is stored as it was sent", c.name)
		}
	}
}

func TestSanitizeSVG(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		ok      bool
		has     []string
		without []string
	}{
		{"plain", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 32"><path d="M0 0h64v32z" fill="#e5484d"/></svg>`, true,
			[]string{`<path d="M0 0h64v32z" fill="#e5484d">`, `viewBox="0 0 64 32"`, `xmlns="http://www.w3.org/2000/svg"`}, nil},
		{"script element", `<svg><script>alert(1)</script><rect width="1" height="1"/></svg>`, true, []string{"<rect"}, []string{"script", "alert"}},
		{"event handler", `<svg onload="alert(1)"><rect onclick="x()" width="1" height="1"/></svg>`, true, []string{"<rect"}, []string{"onload", "onclick", "alert"}},
		{"foreign content", `<svg><foreignObject><body xmlns="http://www.w3.org/1999/xhtml"><iframe src="https://evil.example"/></body></foreignObject><circle r="2"/></svg>`,
			true, []string{"<circle"}, []string{"foreignObject", "iframe", "evil"}},
		{"embedded image", `<svg xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="https://evil.example/x.png"/><circle r="2"/></svg>`, true,
			[]string{"<circle"}, []string{"image", "evil"}},
		{"link to outside", `<svg xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="https://evil.example/x.svg#a"/><use href="#a"/><use xlink:href="#b"/></svg>`, true,
			[]string{`<use href="#a">`, `<use href="#b">`}, []string{"evil", "xlink"}},
		{"javascript link", `<svg><a href="javascript:alert(1)"><text>x</text></a><use href=" javascript:alert(2)"/></svg>`, true, nil, []string{"javascript", "<a"}},
		{"style that loads from outside", `<svg><style>@import url(https://evil.example/x.css); .a{fill:red}</style><rect class="a" width="1" height="1"/></svg>`, true,
			[]string{"<style></style>", `class="a"`}, []string{"evil", "import"}},
		{"harmless style", `<svg><style>.a{fill:#ff0000}</style><rect class="a" width="1" height="1"/></svg>`, true, []string{".a{fill:#ff0000}"}, nil},
		{"fill from outside", `<svg><rect fill="url(https://evil.example/p.svg#g)" width="1" height="1"/><rect fill="url(#g)" width="2" height="2"/></svg>`, true,
			[]string{`fill="url(#g)"`}, []string{"evil"}},
		{"style attribute with expression", `<svg><rect style="width:expression(alert(1))" width="1" height="1"/></svg>`, true, []string{"<rect"}, []string{"expression"}},
		{"animation", `<svg><rect width="1" height="1"><animate attributeName="x" to="5"/><set attributeName="href" to="javascript:x"/></rect></svg>`, true,
			[]string{"<rect"}, []string{"animate", "<set"}},
		{"gradient keeps its case", `<svg><defs><linearGradient id="g"><stop offset="0" stop-color="#fff"/></linearGradient></defs></svg>`, true,
			[]string{"<linearGradient id=\"g\">", "</linearGradient>"}, nil},
		{"comment and doctype go", `<?xml version="1.0"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><!-- made by hand --><svg><rect width="1" height="1"/></svg>`,
			true, []string{"<rect"}, []string{"DOCTYPE", "made by", "w3.org/Graphics"}},
		{"entity", `<!DOCTYPE svg [<!ENTITY x "boom">]><svg><text>&x;</text></svg>`, false, nil, nil},
		{"text is escaped", `<svg><text>a &lt;b&gt; &amp; c</text></svg>`, true, []string{"a &lt;b&gt; &amp; c"}, nil},
		{"not svg", `<html><body/></html>`, false, nil, nil},
		{"broken", `<svg><rect></svg>`, false, nil, nil},
		{"two roots", `<svg></svg><svg></svg>`, false, nil, nil},
		{"nothing", ``, false, nil, nil},
	}
	for _, c := range cases {
		out, _, _, err := sanitizeSVG([]byte(c.in))
		if (err == nil) != c.ok {
			t.Errorf("%s: %v (%s)", c.name, err, out)
			continue
		}
		for _, s := range c.has {
			if !strings.Contains(string(out), s) {
				t.Errorf("%s: %q missing in %s", c.name, s, out)
			}
		}
		for _, s := range c.without {
			if strings.Contains(string(out), s) {
				t.Errorf("%s: %q still in %s", c.name, s, out)
			}
		}
		if err == nil { // what comes out is clean SVG again
			again, _, _, err := sanitizeSVG(out)
			if err != nil || !bytes.Equal(again, out) {
				t.Errorf("%s: not stable: %v\n%s\n%s", c.name, err, out, again)
			}
		}
	}
}

func TestSVGSize(t *testing.T) {
	cases := []struct {
		in   string
		w, h int
	}{
		{`<svg width="120" height="40"/>`, 120, 40},
		{`<svg width="12.6px" height="4em"/>`, 13, 4},
		{`<svg viewBox="0 0 64 32"/>`, 64, 32},
		{`<svg width="100%" height="100%" viewBox="0,0,300,150"/>`, 300, 150},
		{`<svg/>`, 0, 0},
	}
	for _, c := range cases {
		_, w, h, err := sanitizeSVG([]byte(c.in))
		if err != nil || w != c.w || h != c.h {
			t.Errorf("%s: %dx%d, %v", c.in, w, h, err)
		}
	}
}

func TestSafeValue(t *testing.T) {
	for v, want := range map[string]bool{
		"#e5484d":                       true,
		"url(#grad)":                    true,
		"url( '#grad' )":                true,
		"translate(10 20)":              true,
		"fill:red;stroke:url(#a)":       true,
		"url(https://evil.example/a)":   false,
		"url(//evil.example/a)":         false,
		"url(data:image/png;base64,AA)": false,
		"java\nscript:alert(1)":         false,
		"JAVASCRIPT:alert(1)":           false,
		"@import 'x.css'":               false,
		"\\75 rl(x)":                    false,
		"url()":                         false,
	} {
		if got := safeValue(v); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}

func TestWriteMedia(t *testing.T) {
	s := &Service{dataDir: t.TempDir()}
	if err := s.writeMedia("north", "0123456789abcdef.png", []byte("one")); err != nil {
		t.Fatal(err)
	}
	// the same name again is the same file: it is not written twice
	if err := s.writeMedia("north", "0123456789abcdef.png", []byte("two")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(s.mediaDir("north"), "0123456789abcdef.png"))
	if err != nil || string(got) != "one" {
		t.Fatalf("%q, %v", got, err)
	}
	left, _ := filepath.Glob(filepath.Join(s.mediaDir("north"), ".upload-*"))
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	if want := filepath.Join(s.dataDir, "storefronts", "north"); s.mediaDir("north") != want {
		t.Errorf("media dir %s", s.mediaDir("north"))
	}
}
