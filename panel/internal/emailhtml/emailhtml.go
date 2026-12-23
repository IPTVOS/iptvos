// Package emailhtml makes the newsletter editor's HTML fit for e-mail.
package emailhtml

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The newsletter editor's HTML made fit for e-mail: only an allowlist of
// tags and attributes stays, every element gets inline styles (mail clients
// ignore style sheets), links must be https, mailto or a placeholder. The
// same walk gives the plain-text part.

var (
	alignRe = regexp.MustCompile(`text-align:\s*(left|center|right|justify)`)
	varRe   = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*(?:\|([^}]*))?\}\}`)
	spaceRe = regexp.MustCompile(`\s+`)
	widthRe = regexp.MustCompile(`^\d{1,4}$`)
	blankRe = regexp.MustCompile(`[ \t]*\n[ \t]*`)
)

var mailStyle = map[atom.Atom]string{
	atom.P:          "margin:0 0 14px;font-size:15px;line-height:1.6",
	atom.H1:         "margin:0 0 16px;font-size:24px;line-height:1.3;font-weight:700",
	atom.H2:         "margin:22px 0 12px;font-size:20px;line-height:1.3;font-weight:700",
	atom.H3:         "margin:18px 0 10px;font-size:17px;line-height:1.4;font-weight:600",
	atom.Ul:         "margin:0 0 14px;padding-left:22px",
	atom.Ol:         "margin:0 0 14px;padding-left:22px",
	atom.Li:         "margin:0 0 6px;font-size:15px;line-height:1.6",
	atom.Blockquote: "margin:0 0 14px;padding:4px 0 4px 14px;border-left:3px solid #e5e7eb;color:#4b5563",
	atom.Hr:         "border:none;border-top:1px solid #e5e7eb;margin:22px 0",
	atom.A:          "color:#2563eb",
	atom.Img:        "max-width:100%;height:auto;border-radius:10px;display:block;margin:0 0 14px",
	atom.Code:       "font-family:ui-monospace,Menlo,monospace;background:#f3f4f6;padding:1px 4px;border-radius:4px",
}

const buttonStyle = "display:inline-block;background:#2563eb;color:#ffffff;text-decoration:none;font-weight:600;padding:12px 22px;border-radius:10px"

var plainTags = map[atom.Atom]bool{atom.Strong: true, atom.B: true, atom.Em: true, atom.I: true, atom.U: true, atom.S: true, atom.Br: true, atom.Code: true}
var blockTags = map[atom.Atom]bool{atom.P: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.Ul: true, atom.Ol: true, atom.Li: true, atom.Blockquote: true, atom.Hr: true, atom.Img: true}
var dropTags = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Iframe: true, atom.Object: true, atom.Embed: true, atom.Form: true, atom.Input: true, atom.Button: true, atom.Svg: true, atom.Math: true, atom.Template: true, atom.Noscript: true, atom.Head: true, atom.Title: true}

func safeLink(u string, img bool) bool {
	u = strings.TrimSpace(u)
	if varRe.MatchString(u) && strings.HasPrefix(u, "{{") {
		return true
	}
	if strings.HasPrefix(u, "https://") {
		return true
	}
	return !img && strings.HasPrefix(u, "mailto:")
}

func attr(n *xhtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// Clean returns the e-mail HTML and the plain text of the editor's HTML.
func Clean(src string) (string, string) {
	nodes, err := xhtml.ParseFragment(strings.NewReader(src), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return "", ""
	}
	var h, t strings.Builder
	var walk func(n *xhtml.Node, list atom.Atom, index *int)
	walkKids := func(n *xhtml.Node, list atom.Atom) {
		i := 0
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, list, &i)
		}
	}
	walk = func(n *xhtml.Node, list atom.Atom, index *int) {
		switch n.Type {
		case xhtml.TextNode:
			h.WriteString(html.EscapeString(n.Data))
			t.WriteString(spaceRe.ReplaceAllString(n.Data, " "))
			return
		case xhtml.ElementNode:
		default:
			return
		}
		a := n.DataAtom
		if dropTags[a] {
			return
		}
		style := mailStyle[a]
		if st, ok := attr(n, "style"); ok && (a == atom.P || a == atom.H1 || a == atom.H2 || a == atom.H3) {
			if m := alignRe.FindStringSubmatch(st); m != nil {
				style += ";text-align:" + m[1]
			}
		}
		switch {
		case a == atom.A:
			href, _ := attr(n, "href")
			if !safeLink(href, false) {
				walkKids(n, list)
				return
			}
			_, btn := attr(n, "data-button")
			st := style
			if btn {
				st = buttonStyle
				h.WriteString(`<p style="margin:22px 0">`)
			}
			fmt.Fprintf(&h, `<a href="%s" style="%s" target="_blank">`, html.EscapeString(strings.TrimSpace(href)), st)
			before := t.Len()
			walkKids(n, list)
			h.WriteString(`</a>`)
			if btn {
				h.WriteString(`</p>`)
			}
			label := strings.TrimSpace(t.String()[before:])
			if label != strings.TrimSpace(href) {
				t.WriteString(" (" + strings.TrimSpace(href) + ")")
			}
			if btn {
				t.WriteString("\n\n")
			}
		case a == atom.Img:
			srcv, _ := attr(n, "src")
			if !safeLink(srcv, true) {
				return
			}
			alt, _ := attr(n, "alt")
			w := ""
			if v, ok := attr(n, "width"); ok && widthRe.MatchString(v) {
				w = ` width="` + v + `"`
			}
			fmt.Fprintf(&h, `<img src="%s" alt="%s"%s style="%s">`, html.EscapeString(srcv), html.EscapeString(alt), w, style)
		case a == atom.Hr:
			fmt.Fprintf(&h, `<hr style="%s">`, style)
			t.WriteString("\n---\n\n")
		case a == atom.Br:
			h.WriteString("<br>")
			t.WriteString("\n")
		case blockTags[a] || plainTags[a]:
			if style != "" {
				fmt.Fprintf(&h, `<%s style="%s">`, n.Data, style)
			} else {
				fmt.Fprintf(&h, `<%s>`, n.Data)
			}
			if a == atom.Li {
				*index++
				if list == atom.Ol {
					fmt.Fprintf(&t, "%d. ", *index)
				} else {
					t.WriteString("- ")
				}
			}
			kidList := list
			if a == atom.Ul || a == atom.Ol {
				kidList = a
			}
			walkKids(n, kidList)
			fmt.Fprintf(&h, `</%s>`, n.Data)
			switch a {
			case atom.Li:
				t.WriteString("\n")
			case atom.Ul, atom.Ol:
				t.WriteString("\n")
			case atom.P, atom.H1, atom.H2, atom.H3, atom.Blockquote:
				t.WriteString("\n\n")
			}
		default: // div, span (placeholders) and the rest: their content only
			walkKids(n, list)
		}
	}
	i := 0
	for _, n := range nodes {
		walk(n, 0, &i)
	}
	text := blankRe.ReplaceAllString(strings.TrimSpace(t.String()), "\n")
	text = regexp.MustCompile(`\n{3,}`).ReplaceAllString(text, "\n\n")
	return h.String(), text
}

// Merge fills the placeholders ({{name}} or {{name|fallback}}); in HTML
// the values are escaped.
func Merge(s string, vars map[string]string, escape bool) string {
	return varRe.ReplaceAllStringFunc(s, func(m string) string {
		p := varRe.FindStringSubmatch(m)
		v, ok := vars[p[1]]
		if !ok {
			return m // not ours: left as it is (the preview shows it)
		}
		if v == "" {
			v = strings.TrimSpace(p[2])
		}
		if escape {
			return html.EscapeString(v)
		}
		return v
	})
}
