package cards

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// The card's picture. The panel draws the text itself, with a font it
// carries, into a PNG; the stream servers only lay that picture over the
// channel (internal/engine/card), so no text of an operator or a reseller
// ever reaches FFmpeg as a filter or a file name. The picture keeps the
// limits the servers check: at most card.MaxPNG bytes and card.MaxSide pixels.

const (
	TextMax    = 160 // characters of a card's text
	AddressMax = 80  // characters of the renewal address
	linesMax   = 4   // lines the text may take on the card

	picWidth  = 960 // the servers scale it to the channel's picture
	picPad    = 30
	textSize  = 36
	addrSize  = 30
	lineGap   = 12
	picRadius = 20
)

// ErrTooLong: the text does not fit on the card (linesMax lines).
var ErrTooLong = errors.New("the text does not fit on the card")

var fonts struct {
	once          sync.Once
	bold, regular *sfnt.Font
}

func loadFonts() {
	fonts.once.Do(func() {
		fonts.bold, _ = opentype.Parse(gobold.TTF)
		fonts.regular, _ = opentype.Parse(goregular.TTF)
	})
}

// spell writes two characters the font does not have with letters, as one does
// without them: ₺ as TL beside the number, ẞ as SS. Players that draw the card
// themselves show the text as it was written.
func spell(s string) string {
	if !strings.ContainsAny(s, "₺ẞ") {
		return s
	}
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		switch r {
		case 'ẞ':
			b.WriteString("SS")
		case '₺':
			if i > 0 && unicode.IsDigit(rs[i-1]) {
				b.WriteByte(' ')
			}
			b.WriteString("TL")
			if i+1 < len(rs) && unicode.IsDigit(rs[i+1]) {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Missing returns the characters of s the card cannot show, each once (its
// font has Latin, Greek and Cyrillic letters; spell writes two others).
func Missing(s string) string {
	loadFonts()
	s = spell(s)
	var buf sfnt.Buffer
	var out []rune
	for _, r := range s {
		if r == '\n' || r == ' ' {
			continue
		}
		if i, err := fonts.bold.GlyphIndex(&buf, r); err != nil || i == 0 {
			if !strings.ContainsRune(string(out), r) {
				out = append(out, r)
			}
		}
	}
	return string(out)
}

// wrap breaks text into lines of at most width pixels.
func wrap(face font.Face, text string, width int) []string {
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		line := ""
		for len(words) > 0 {
			w := words[0]
			try := w
			if line != "" {
				try = line + " " + w
			}
			if font.MeasureString(face, try).Ceil() <= width {
				line, words = try, words[1:]
				continue
			}
			if line != "" {
				lines, line = append(lines, line), ""
				continue
			}
			// one word wider than the card: cut it
			n := len(w)
			for n > 1 && font.MeasureString(face, w[:n]).Ceil() > width {
				_, size := utf8.DecodeLastRuneInString(w[:n])
				n -= size
			}
			lines = append(lines, w[:n])
			words[0] = w[n:]
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// Draw makes the card's picture: the text, and below it the address when
// there is one. ErrTooLong when the text needs more than linesMax lines.
func Draw(text, address string) ([]byte, error) {
	loadFonts()
	text, address = spell(text), spell(address)
	// a face may not be used by two at once; the page's preview draws too
	bold, err := opentype.NewFace(fonts.bold, &opentype.FaceOptions{Size: textSize, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	regular, err := opentype.NewFace(fonts.regular, &opentype.FaceOptions{Size: addrSize, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	inner := picWidth - 2*picPad
	lines := wrap(bold, text, inner)
	if len(lines) == 0 && address == "" {
		return nil, ErrTooLong
	}
	if len(lines) > linesMax {
		return nil, ErrTooLong
	}
	var addr []string
	if address != "" {
		if addr = wrap(regular, address, inner); len(addr) > 1 {
			return nil, ErrTooLong
		}
	}
	textH := bold.Metrics().Height.Ceil()
	addrH := regular.Metrics().Height.Ceil()
	h := 2*picPad + len(lines)*textH + max(len(lines)-1, 0)*lineGap
	if len(addr) > 0 {
		if len(lines) > 0 {
			h += lineGap + 4
		}
		h += addrH
	}
	img := image.NewNRGBA(image.Rect(0, 0, picWidth, h))
	box := color.NRGBA{12, 14, 20, 224}
	for y := range h {
		for x := range picWidth {
			if inRound(x, y, picWidth, h, picRadius) {
				img.SetNRGBA(x, y, box)
			}
		}
	}
	y := picPad
	put := func(face font.Face, s string, c color.Color, height int) {
		w := font.MeasureString(face, s).Ceil()
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face,
			Dot: fixed.P((picWidth-w)/2, y+face.Metrics().Ascent.Ceil())}
		d.DrawString(s)
		y += height
	}
	for i, l := range lines {
		if i > 0 {
			y += lineGap
		}
		put(bold, l, color.White, textH)
	}
	if len(addr) > 0 {
		if len(lines) > 0 {
			y += lineGap + 4
		}
		put(regular, addr[0], color.NRGBA{214, 222, 235, 255}, addrH)
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// inRound tells whether (x, y) lies inside a w×h box with rounded corners.
func inRound(x, y, w, h, r int) bool {
	cx, cy := x, y
	switch {
	case x < r:
		cx = r
	case x >= w-r:
		cx = w - r - 1
	}
	switch {
	case y < r:
		cy = r
	case y >= h-r:
		cy = h - r - 1
	}
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

// Preview lays a card's picture over a sample picture of a channel (16:9),
// placed as the stream servers place it.
func Preview(cardPNG []byte, position string) ([]byte, error) {
	const w, h = 960, 540
	src, err := png.Decode(bytes.NewReader(cardPNG))
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h { // a quiet picture: sky over a field
		for x := range w {
			c := color.NRGBA{uint8(40 + 60*y/h), uint8(90 + 70*y/h), uint8(150 + 40*y/h), 255}
			if y > h*2/3 {
				c = color.NRGBA{uint8(50 + 30*x/w), uint8(110 - 40*(y-h*2/3)/(h/3)), 60, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	cw, ch, x0, y0 := card.Place(w, h, src.Bounds().Dx(), src.Bounds().Dy(), position)
	scaled := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	sb := src.Bounds()
	for y := range ch { // nearest neighbour is enough for a preview at this size
		for x := range cw {
			scaled.Set(x, y, src.At(sb.Min.X+x*sb.Dx()/cw, sb.Min.Y+y*sb.Dy()/ch))
		}
	}
	draw.Draw(img, image.Rect(x0, y0, x0+cw, y0+ch), scaled, image.Point{}, draw.Over)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
