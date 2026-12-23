package manage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"image"
	_ "image/jpeg" // the decoders of what can be uploaded
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Uploaded images of a storefront. A file is checked by decoding it, kept
// as it was sent and named after the hash of its content, so the same
// picture is stored once and its address never changes (the pages cache it
// for good). Vector logos are rewritten to the harmless part of SVG.

const (
	maxUpload     = 2 << 20   // one image
	maxSVG        = 200 << 10 // a vector logo
	maxMedia      = 40 << 20  // all images of a storefront
	maxSide       = 8000      // pixels
	maxPixels     = 40_000_000
	uploadFormMem = maxUpload + 64<<10
)

var assetKinds = []string{"logo", "hero", "section", "og", "favicon", "post"}

func (s *Service) mediaDir(slug string) string {
	return filepath.Join(s.dataDir, "storefronts", slug)
}

// writeMedia stores a file of a storefront (a file that is there already is
// the same one: its name is its hash).
func (s *Service) writeMedia(slug, name string, data []byte) error {
	dir := s.mediaDir(slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dir, name)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

var errImage = errors.New("the file must be a PNG, JPEG or WebP image of at most 2 MB (logos and favicons may be SVG)")

// readImage checks an upload and returns the bytes to store, the file
// extension and the size in pixels. Bitmaps are decoded completely (a file
// that only claims to be an image fails) and stored unchanged; an SVG – for
// logos and favicons only – is stored sanitised.
func readImage(data []byte, kind string) (out []byte, ext string, w, h int, err error) {
	if len(data) == 0 || len(data) > maxUpload {
		return nil, "", 0, 0, errImage
	}
	switch http.DetectContentType(data) {
	case "image/png":
		ext = "png"
	case "image/jpeg":
		ext = "jpg"
	case "image/webp":
		ext = "webp"
	default:
		if !looksSVG(data) {
			return nil, "", 0, 0, errImage
		}
		if kind != "logo" && kind != "favicon" {
			return nil, "", 0, 0, errors.New("SVG files are for logos and favicons only")
		}
		if len(data) > maxSVG {
			return nil, "", 0, 0, errors.New("an SVG logo has at most 200 KB")
		}
		out, w, h, err = sanitizeSVG(data)
		return out, "svg", w, h, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || formatExt(format) != ext {
		return nil, "", 0, 0, errImage
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, "", 0, 0, errors.New("the image is too large: at most 8000 pixels a side")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, 0, errImage
	}
	b := img.Bounds()
	return data, ext, b.Dx(), b.Dy(), nil
}

func formatExt(format string) string {
	if format == "jpeg" {
		return "jpg"
	}
	return format
}

// looksSVG: an XML text whose first element is <svg>.
func looksSVG(data []byte) bool {
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	t := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(head), "\xef\xbb\xbf")))
	return (strings.HasPrefix(t, "<?xml") || strings.HasPrefix(t, "<svg") || strings.HasPrefix(t, "<!--") || strings.HasPrefix(t, "<!doctype svg")) &&
		strings.Contains(t, "<svg")
}

// The elements of SVG a logo is drawn with. Everything else is dropped
// with its content: scripts, foreign content, embedded and linked images,
// animation, links.
var svgElements = map[string]bool{"svg": true, "g": true, "path": true, "rect": true, "circle": true, "ellipse": true, "line": true,
	"polyline": true, "polygon": true, "text": true, "tspan": true, "defs": true, "lineargradient": true, "radialgradient": true,
	"stop": true, "clippath": true, "mask": true, "title": true, "desc": true, "use": true, "symbol": true, "pattern": true, "style": true,
	"filter": true, "feblend": true, "fecolormatrix": true, "fecomponenttransfer": true, "fecomposite": true, "feflood": true,
	"fegaussianblur": true, "femerge": true, "femergenode": true, "feoffset": true, "fefunca": true, "fefuncr": true, "fefuncg": true, "fefuncb": true}

var (
	attrNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
	cssURLRe   = regexp.MustCompile(`url\(\s*['"]?\s*([^)]?)`)
	spaceRe    = regexp.MustCompile(`[\s\x00-\x1f]+`)
	numRe      = regexp.MustCompile(`^[0-9]*\.?[0-9]+`)
)

// safeValue reports whether an attribute value or a style sheet stays
// inside the file: no script, no address outside, references only to
// elements of the file itself (url(#id)).
func safeValue(v string) bool {
	t := strings.ToLower(spaceRe.ReplaceAllString(v, ""))
	for _, bad := range []string{"javascript:", "vbscript:", "data:", "expression(", "@import", "://", "\\"} {
		if strings.Contains(t, bad) {
			return false
		}
	}
	for _, m := range cssURLRe.FindAllStringSubmatch(t, -1) {
		if m[1] != "#" {
			return false
		}
	}
	return true
}

// sanitizeSVG rewrites an SVG file with the drawing elements only, without
// event handlers, scripts and anything that loads from elsewhere, and
// returns it with its size (0 when the file names none).
func sanitizeSVG(data []byte) (out []byte, w, h int, err error) {
	bad := errors.New("the SVG file cannot be read: export it as plain SVG")
	dec := xml.NewDecoder(bytes.NewReader(data))
	var b bytes.Buffer
	var stack []string // open elements that are kept
	skip, root := 0, false
	for {
		tok, terr := dec.Token()
		if terr == io.EOF {
			break
		}
		if terr != nil {
			return nil, 0, 0, bad
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skip > 0 {
				skip++
				continue
			}
			name := t.Name.Local
			if (!root && name != "svg") || (root && len(stack) == 0) { // one <svg>, and nothing after it
				return nil, 0, 0, bad
			}
			if !svgElements[strings.ToLower(name)] || !attrNameRe.MatchString(name) {
				skip = 1
				continue
			}
			b.WriteString("<" + name)
			if !root {
				root = true
				b.WriteString(` xmlns="http://www.w3.org/2000/svg"`)
				w, h = svgSize(t.Attr)
			}
			for _, a := range t.Attr {
				an, space, lower := a.Name.Local, a.Name.Space, strings.ToLower(a.Name.Local)
				switch {
				case an == "xmlns" || space == "xmlns" || strings.HasPrefix(lower, "on") || !attrNameRe.MatchString(an):
					continue
				case lower == "href": // also xlink:href – only to an element of this file
					if !strings.HasPrefix(strings.TrimSpace(a.Value), "#") {
						continue
					}
					an = "href"
				case space != "": // attributes of editors and other namespaces
					continue
				}
				if !safeValue(a.Value) {
					continue
				}
				b.WriteString(" " + an + `="`)
				_ = xml.EscapeText(&b, []byte(a.Value))
				b.WriteString(`"`)
			}
			b.WriteString(">")
			stack = append(stack, name)
		case xml.EndElement:
			if skip > 0 {
				skip--
				continue
			}
			if len(stack) == 0 {
				return nil, 0, 0, bad
			}
			b.WriteString("</" + stack[len(stack)-1] + ">")
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if skip > 0 || len(stack) == 0 {
				continue
			}
			if strings.EqualFold(stack[len(stack)-1], "style") && !safeValue(string(t)) {
				continue // a style sheet that reaches outside: the logo is drawn without it
			}
			_ = xml.EscapeText(&b, t)
		}
	}
	if !root || len(stack) != 0 {
		return nil, 0, 0, bad
	}
	return b.Bytes(), w, h, nil
}

// svgSize reads width and height of the root element, else its viewBox.
func svgSize(attrs []xml.Attr) (w, h int) {
	num := func(s string) int {
		s = strings.TrimSpace(s)
		if strings.HasSuffix(s, "%") {
			return 0
		}
		f, _ := strconv.ParseFloat(numRe.FindString(s), 64)
		if f < 0 || f > 100000 {
			return 0
		}
		return int(f + 0.5)
	}
	var box []string
	for _, a := range attrs {
		switch a.Name.Local {
		case "width":
			w = num(a.Value)
		case "height":
			h = num(a.Value)
		case "viewBox":
			box = strings.FieldsFunc(a.Value, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
		}
	}
	if (w == 0 || h == 0) && len(box) == 4 {
		w, h = num(box[2]), num(box[3])
	}
	return w, h
}

func (s *Service) listAssets(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	list, err := s.st.StorefrontAssets(r.Context(), f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (s *Service) uploadAsset(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, uploadFormMem)
	if err := r.ParseMultipartForm(uploadFormMem); err != nil {
		s.bad(w, r, errImage.Error())
		return
	}
	defer r.MultipartForm.RemoveAll()
	kind := r.FormValue("kind")
	if !in(assetKinds, kind) {
		s.bad(w, r, "kind must be logo, hero, section, og, favicon or post")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		s.bad(w, r, "file is missing")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxUpload+1))
	if err != nil {
		s.bad(w, r, errImage.Error())
		return
	}
	out, ext, width, height, err := readImage(data, kind)
	if err != nil {
		s.bad(w, r, err.Error())
		return
	}
	rec, created, err := s.storeAsset(ctx, f, kind, out, ext, width, height)
	switch {
	case errors.Is(err, errMediaFull):
		s.bad(w, r, err.Error())
	case err != nil:
		s.fail(w, r, err)
	case created:
		httpx.JSON(w, http.StatusCreated, rec)
	default:
		httpx.JSON(w, http.StatusOK, rec)
	}
}

var errMediaFull = errors.New("the 40 MB of images of this storefront are used up: delete some first")

// storeAsset stores an image of a storefront (as readImage returned it) and
// records it among its images. The same picture again is the record there
// is (created false); one that would take the storefront's images over
// maxMedia is errMediaFull.
func (s *Service) storeAsset(ctx context.Context, f *store.Storefront, kind string, out []byte, ext string, width, height int) (*store.StorefrontAsset, bool, error) {
	sum := sha256.Sum256(out)
	name := hex.EncodeToString(sum[:])[:32] + "." + ext
	path := "/sf/media/" + f.Slug + "/" + name
	have, err := s.st.StorefrontAssets(ctx, f.ID)
	if err != nil {
		return nil, false, err
	}
	total := 0
	for i := range have {
		if have[i].Path == path { // the same picture again
			return &have[i], false, s.writeMedia(f.Slug, name, out)
		}
		total += have[i].Bytes
	}
	if total+len(out) > maxMedia {
		return nil, false, errMediaFull
	}
	if err := s.writeMedia(f.Slug, name, out); err != nil {
		return nil, false, err
	}
	rec, err := s.st.AddStorefrontAsset(ctx, store.StorefrontAsset{StorefrontID: f.ID, Path: path, Kind: kind, Width: width, Height: height, Bytes: len(out)})
	return rec, err == nil, err
}

// deleteAsset removes an upload from the storefront's images; its file
// goes too unless a page, a post or the storefront still shows it.
func (s *Service) deleteAsset(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	id, ok := pathInt(r, "assetID")
	if !ok {
		s.bad(w, r, "invalid id")
		return
	}
	ctx := r.Context()
	rec, err := s.st.DeleteStorefrontAsset(ctx, f.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if used, err := s.st.StorefrontUsesAsset(ctx, f.ID, rec.Path); err == nil && !used {
		_ = os.Remove(filepath.Join(s.mediaDir(f.Slug), filepath.Base(rec.Path)))
	}
	w.WriteHeader(http.StatusNoContent)
}
