package main

import (
	"fmt"
	"math"
	"strings"
)

// timeline draws one scenario: received bitrate per second of both clients,
// lanes for the active source, the HLS slate and the stretches without data,
// and the scripted events as vertical lines. Plain SVG 1.1, white background,
// so it reads the same on GitHub in light and dark mode.
type timeline struct {
	Title    string
	Start    int64
	Stop     int64
	Events   []event
	TS, HLS  clientStats
	Samples  []Sample
	EventTag map[string]string // event name -> short label
}

const (
	svgW     = 960
	plotL    = 130
	plotR    = 940
	rateTop  = 60
	rateH    = 150
	laneTop  = 250
	laneH    = 18
	laneGap  = 8
	colTS    = "#1f77b4"
	colHLS   = "#2ca02c"
	colEvent = "#555555"
)

var sourceColours = map[string]string{
	"A":          "#4c78a8",
	"B":          "#f58518",
	"no source":  "#bbbbbb",
	"agent down": "#d62728",
}

func (tl timeline) x(t int64) float64 {
	span := float64(tl.Stop - tl.Start)
	if span <= 0 {
		span = 1
	}
	return plotL + float64(t-tl.Start)/span*float64(plotR-plotL)
}

func esc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func (tl timeline) SVG() string {
	lanes := []string{"Source", "HLS slate", "TS no data > 3 s", "HLS no data > 9 s"}
	h := laneTop + len(lanes)*(laneH+laneGap) + 50
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="Helvetica, Arial, sans-serif" font-size="12">`+"\n", svgW, h, svgW, h)
	fmt.Fprintf(&b, `<rect x="0" y="0" width="%d" height="%d" fill="#ffffff"/>`+"\n", svgW, h)
	fmt.Fprintf(&b, `<text x="%d" y="22" font-size="15" font-weight="bold" fill="#222">%s</text>`+"\n", plotL, esc(tl.Title))

	// bitrate
	seconds := int((tl.Stop - tl.Start) / 1000)
	maxKbit := 500.0
	for _, c := range []clientStats{tl.TS, tl.HLS} {
		for _, v := range c.Bytes {
			maxKbit = math.Max(maxKbit, float64(v)*8/1000)
		}
	}
	maxKbit = math.Ceil(maxKbit/1000) * 1000
	y := func(kbit float64) float64 { return rateTop + rateH - kbit/maxKbit*rateH }
	fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" fill="none" stroke="#cccccc"/>`+"\n", plotL, rateTop, plotR-plotL, rateH)
	for _, v := range []float64{0, maxKbit / 2, maxKbit} {
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#eeeeee"/>`+"\n", plotL, y(v), plotR, y(v))
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" text-anchor="end" fill="#444">%.0f</text>`+"\n", plotL-6, y(v)+4, v)
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" fill="#444">kbit/s</text>`+"\n", plotL-6, rateTop-6)
	for _, c := range []struct {
		cs     clientStats
		colour string
	}{{tl.TS, colTS}, {tl.HLS, colHLS}} {
		var pts []string
		for s := 0; s < seconds; s++ {
			v := float64(c.cs.Bytes[int64(s)]) * 8 / 1000
			pts = append(pts, fmt.Sprintf("%.1f,%.1f %.1f,%.1f", tl.x(tl.Start+int64(s)*1000), y(v), tl.x(tl.Start+int64(s+1)*1000), y(v)))
		}
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="1.5" points="%s"/>`+"\n", c.colour, strings.Join(pts, " "))
	}
	// legend
	fmt.Fprintf(&b, `<rect x="%d" y="34" width="14" height="4" fill="%s"/><text x="%d" y="40" fill="#222">MPEG-TS client</text>`+"\n", plotL, colTS, plotL+20)
	fmt.Fprintf(&b, `<rect x="%d" y="34" width="14" height="4" fill="%s"/><text x="%d" y="40" fill="#222">HLS client (bursty: whole segments)</text>`+"\n", plotL+130, colHLS, plotL+150)

	// lanes
	laneY := func(i int) int { return laneTop + i*(laneH+laneGap) }
	for i, name := range lanes {
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" fill="#222">%s</text>`+"\n", plotL-6, laneY(i)+13, name)
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" fill="#f4f4f4"/>`+"\n", plotL, laneY(i), plotR-plotL, laneH)
	}
	rect := func(lane int, s span, colour, label string) {
		x0, x1 := tl.x(s.From), tl.x(s.To)
		if x1-x0 < 1 {
			x1 = x0 + 1
		}
		fmt.Fprintf(&b, `<rect x="%.1f" y="%d" width="%.1f" height="%d" fill="%s"><title>%s</title></rect>`+"\n", x0, laneY(lane), x1-x0, laneH, colour, esc(label))
		if label != "" && x1-x0 > 40 {
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" fill="#ffffff" font-size="11">%s</text>`+"\n", x0+4, laneY(lane)+13, esc(label))
		}
	}
	for _, s := range stateSpans(tl.Samples, tl.Stop, sourceLabel) {
		c, ok := sourceColours[s.Label]
		if !ok {
			c = "#9467bd"
		}
		rect(0, s, c, sourceText(s.Label))
	}
	for _, s := range stateSpans(tl.Samples, tl.Stop, func(s Sample) string {
		if s.Slate {
			return "slate"
		}
		return ""
	}) {
		if s.Label == "slate" {
			rect(1, s, "#ff7f0e", "slate")
		}
	}
	for _, s := range tl.TS.Silences {
		rect(2, s, "#d62728", fmt.Sprintf("%.1f s", float64(s.To-s.From)/1000))
	}
	for _, s := range tl.HLS.Silences {
		rect(3, s, "#d62728", fmt.Sprintf("%.1f s", float64(s.To-s.From)/1000))
	}
	// client reconnects
	for i, c := range []clientStats{tl.TS, tl.HLS} {
		for _, t := range c.Exits {
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%d" r="4" fill="#000000"><title>connection ended</title></circle>`+"\n", tl.x(t), laneY(2+i)+laneH/2)
		}
	}

	// events
	bottom := laneY(len(lanes)) - laneGap
	n := 0
	for _, e := range tl.Events {
		tag, ok := tl.EventTag[e.Name]
		if !ok {
			continue
		}
		x := tl.x(e.T)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%d" x2="%.1f" y2="%d" stroke="%s" stroke-dasharray="4 3"/>`+"\n", x, rateTop, x, bottom, colEvent)
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" fill="#222" font-size="11">%s</text>`+"\n", x+3, rateTop+12+(n%3)*13, esc(tag))
		n++
	}

	// time axis
	ax := bottom + 14
	step := 5
	if seconds > 90 {
		step = 30
	} else if seconds > 45 {
		step = 10
	}
	for s := 0; s <= seconds; s += step {
		x := tl.x(tl.Start + int64(s)*1000)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%d" x2="%.1f" y2="%d" stroke="#888"/>`+"\n", x, bottom, x, bottom+4)
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="#444">%d</text>`+"\n", x, ax+4, s)
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle" fill="#444">seconds since the clients started</text>`+"\n", (plotL+plotR)/2, ax+22)
	b.WriteString("</svg>\n")
	return b.String()
}

func sourceText(l string) string {
	switch l {
	case "A":
		return "A (primary)"
	case "B":
		return "B (backup)"
	}
	return l
}
