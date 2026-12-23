package report

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Charts are plain PNGs on a white surface, so they read the same on GitHub
// in light and dark mode. Colours: the categorical order of the reference
// palette (blue, orange, aqua, yellow, …), text in near-black and grey; a
// target is a dashed grey line with its label.
var (
	colText   = color.RGBA{0x19, 0x19, 0x19, 0xff}
	colMute   = color.RGBA{0x66, 0x66, 0x66, 0xff}
	colGrid   = color.RGBA{0xe6, 0xe6, 0xe6, 0xff}
	colAxis   = color.RGBA{0xb0, 0xb0, 0xb0, 0xff}
	colTarget = color.RGBA{0x55, 0x55, 0x55, 0xff}
	palette   = []color.RGBA{
		{0x25, 0x7d, 0xe0, 0xff}, // blue
		{0xf4, 0x72, 0x30, 0xff}, // orange
		{0x00, 0xb8, 0x94, 0xff}, // aqua
		{0xf2, 0xa6, 0x00, 0xff}, // yellow
		{0xee, 0x7f, 0xac, 0xff}, // magenta
		{0x00, 0x8a, 0x17, 0xff}, // green
		{0x6a, 0x4c, 0xe2, 0xff}, // violet
		{0xec, 0x46, 0x47, 0xff}, // red
	}
)

// Series is one line (or set of dots) of a chart. A NaN y breaks the line.
type Series struct {
	Name string
	X, Y []float64
	Dots bool
}

// HLine is a horizontal reference line, such as a criterion's target.
type HLine struct {
	Y     float64
	Label string
}

// Chart is a line or dot chart with one y axis.
type Chart struct {
	Title, XLabel, YLabel string
	Series                []Series
	HLines                []HLine
	W, H                  int
	YMin                  float64 // the axis starts here (default 0) unless data goes lower
}

const (
	padL, padR, padT, padB = 72, 24, 56, 46
)

// PNG renders the chart.
func (c Chart) PNG() ([]byte, error) {
	if c.W == 0 {
		c.W = 960
	}
	if c.H == 0 {
		c.H = 360
	}
	img := image.NewRGBA(image.Rect(0, 0, c.W, c.H))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)

	xmin, xmax := math.Inf(1), math.Inf(-1)
	ymin, ymax := c.YMin, math.Inf(-1)
	for _, s := range c.Series {
		for i := range s.X {
			if i >= len(s.Y) || math.IsNaN(s.Y[i]) || math.IsInf(s.Y[i], 0) {
				continue
			}
			xmin, xmax = math.Min(xmin, s.X[i]), math.Max(xmax, s.X[i])
			ymin, ymax = math.Min(ymin, s.Y[i]), math.Max(ymax, s.Y[i])
		}
	}
	for _, h := range c.HLines {
		ymax = math.Max(ymax, h.Y)
	}
	if math.IsInf(xmin, 1) {
		xmin, xmax = 0, 1
	}
	if xmax <= xmin {
		xmax = xmin + 1
	}
	if math.IsInf(ymax, -1) || ymax <= ymin {
		ymax = ymin + 1
	}
	ystep := niceStep((ymax - ymin) / 5)
	ymax = math.Ceil(ymax*1.05/ystep) * ystep
	ymin = math.Floor(ymin/ystep) * ystep
	x0, x1 := padL, c.W-padR
	y0, y1 := c.H-padB, padT
	px := func(x float64) float64 { return float64(x0) + (x-xmin)/(xmax-xmin)*float64(x1-x0) }
	py := func(y float64) float64 { return float64(y0) - (y-ymin)/(ymax-ymin)*float64(y0-y1) }

	// grid and axes
	for v := ymin; v <= ymax+ystep/2; v += ystep {
		y := int(math.Round(py(v)))
		hline(img, x0, x1, y, colGrid)
		label := fmtNum(v, ystep)
		text(img, x0-8-textWidth(label), y+4, label, colMute)
	}
	xstep := niceStep((xmax - xmin) / 8)
	for v := math.Ceil(xmin/xstep) * xstep; v <= xmax+xstep/1e6; v += xstep {
		x := int(math.Round(px(v)))
		vline(img, x, y0, y0+4, colAxis)
		label := fmtNum(v, xstep)
		text(img, x-textWidth(label)/2, y0+18, label, colMute)
	}
	hline(img, x0, x1, y0, colAxis)
	vline(img, x0, y1, y0, colAxis)

	text(img, 12, 20, c.Title, colText)
	if c.YLabel != "" {
		text(img, 12, 40, c.YLabel, colMute)
	}
	if c.XLabel != "" {
		text(img, x1-textWidth(c.XLabel), c.H-8, c.XLabel, colMute)
	}

	for _, h := range c.HLines {
		y := int(math.Round(py(h.Y)))
		for x := x0; x < x1; x += 10 {
			hline(img, x, min(x+5, x1), y, colTarget)
			hline(img, x, min(x+5, x1), y+1, colTarget)
		}
		text(img, x1-textWidth(h.Label)-4, y-5, h.Label, colTarget)
	}

	for i, s := range c.Series {
		col := palette[i%len(palette)]
		var prevX, prevY float64
		have := false
		for j := range s.X {
			if j >= len(s.Y) || math.IsNaN(s.Y[j]) || math.IsInf(s.Y[j], 0) {
				have = false
				continue
			}
			x, y := px(s.X[j]), py(s.Y[j])
			if s.Dots {
				square(img, int(x), int(y), 3, col)
			} else if have {
				line(img, prevX, prevY, x, y, col)
			} else {
				square(img, int(x), int(y), 1, col)
			}
			prevX, prevY, have = x, y, true
		}
	}

	// legend, top right, for two series or more (identity never by colour alone)
	if len(c.Series) > 1 {
		lx := x1
		for i := len(c.Series) - 1; i >= 0; i-- {
			w := textWidth(c.Series[i].Name)
			lx -= w + 30
			fill(img, lx, 32, lx+14, 36, palette[i%len(palette)])
			text(img, lx+20, 38, c.Series[i].Name, colText)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// niceStep rounds a raw step to 1, 2 or 5 times a power of ten.
func niceStep(raw float64) float64 {
	if raw <= 0 || math.IsNaN(raw) || math.IsInf(raw, 0) {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	switch f := raw / p; {
	case f <= 1:
		return p
	case f <= 2:
		return 2 * p
	case f <= 5:
		return 5 * p
	}
	return 10 * p
}

func fmtNum(v, step float64) string {
	if math.Abs(v) < step/1e6 {
		v = 0
	}
	dec := 0
	if step < 1 {
		dec = int(math.Ceil(-math.Log10(step)))
	}
	return strconv.FormatFloat(v, 'f', dec, 64)
}

var face = basicfont.Face7x13

func textWidth(s string) int { return font.MeasureString(face, s).Round() }

func text(img *image.RGBA, x, y int, s string, c color.Color) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

func hline(img *image.RGBA, x0, x1, y int, c color.RGBA) {
	for x := x0; x <= x1; x++ {
		img.SetRGBA(x, y, c)
	}
}

func vline(img *image.RGBA, x, y0, y1 int, c color.RGBA) {
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	for y := y0; y <= y1; y++ {
		img.SetRGBA(x, y, c)
	}
}

func fill(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y <= y1; y++ {
		hline(img, x0, x1, y, c)
	}
}

func square(img *image.RGBA, x, y, r int, c color.RGBA) { fill(img, x-r, y-r, x+r, y+r, c) }

// line draws a 2 px line.
func line(img *image.RGBA, ax, ay, bx, by float64, c color.RGBA) {
	n := int(math.Max(math.Abs(bx-ax), math.Abs(by-ay))) + 1
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		x, y := int(math.Round(ax+(bx-ax)*t)), int(math.Round(ay+(by-ay)*t))
		fill(img, x, y, x+1, y+1, c)
	}
}

// pct formats a ratio as a percentage.
func pct(r float64) string {
	if math.IsNaN(r) {
		return "–"
	}
	return fmt.Sprintf("%.3f %%", r*100)
}
