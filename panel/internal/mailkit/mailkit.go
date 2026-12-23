// Package mailkit: the panel's e-mail templates (internal/mailtpl) – subject, text and button with
// placeholders ({{name}}), sections that show only when a value is there
// ({{#name}}…{{/name}}, {{^name}}…{{/name}}), and one layout: a logo or the
// name in the brand colour, the paragraphs (links clickable), the link as a
// button, a footer.
package mailkit

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
)

// Var is a placeholder of a template, with an example for the preview.
type Var struct {
	Name    string `json:"name"`
	Example string `json:"example"`
}

// Content: subject, text and button of a template in one language.
type Content struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
	Button  string `json:"button"`
}

// Rendered: an e-mail ready to send.
type Rendered struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
	HTML    string `json:"html"`
}

var placeholderRe = regexp.MustCompile(`\{\{\s*([#^/]?)\s*([a-z][a-z0-9_.]*)\s*\}\}`)

// Check: the placeholders the content uses that are not in vars, and
// sections that are not closed.
func Check(vars []Var, c Content) []string {
	known := map[string]bool{}
	for _, v := range vars {
		known[v.Name] = true
	}
	var bad []string
	open := []string{}
	for _, text := range []string{c.Subject, c.Body, c.Button} {
		for _, m := range placeholderRe.FindAllStringSubmatch(text, -1) {
			if !known[m[2]] && !contains(bad, m[2]) {
				bad = append(bad, m[2])
			}
			switch m[1] {
			case "#", "^":
				open = append(open, m[2])
			case "/":
				if len(open) == 0 || open[len(open)-1] != m[2] {
					bad = append(bad, "/"+m[2])
				} else {
					open = open[:len(open)-1]
				}
			}
		}
	}
	for _, o := range open {
		bad = append(bad, "#"+o)
	}
	sort.Strings(bad)
	return bad
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

var blankLines = regexp.MustCompile(`\n{3,}`)

// Fill puts the values in: {{name}}, {{#name}}…{{/name}} (shown when the
// value is there), {{^name}}…{{/name}} (shown when it is not). Unknown
// placeholders become empty.
func Fill(text string, v map[string]string) string {
	var out strings.Builder
	var stack []bool // per open section: shown?
	shown := func() bool {
		for _, s := range stack {
			if !s {
				return false
			}
		}
		return true
	}
	var kinds []string
	last := 0
	for _, m := range placeholderRe.FindAllStringSubmatchIndex(text, -1) {
		if shown() {
			out.WriteString(text[last:m[0]])
		}
		last = m[1]
		kind, name := text[m[2]:m[3]], text[m[4]:m[5]]
		switch kind {
		case "#":
			stack, kinds = append(stack, v[name] != ""), append(kinds, name)
		case "^":
			stack, kinds = append(stack, v[name] == ""), append(kinds, name)
		case "/":
			if len(kinds) > 0 && kinds[len(kinds)-1] == name {
				stack, kinds = stack[:len(stack)-1], kinds[:len(kinds)-1]
			}
		default:
			if shown() {
				out.WriteString(v[name])
			}
		}
	}
	if shown() {
		out.WriteString(text[last:])
	}
	// empty sections leave blank lines: at most one empty line in a row
	return strings.TrimSpace(blankLines.ReplaceAllString(out.String(), "\n\n"))
}

// Examples: the example values of vars (the preview), without the names in skip.
func Examples(vars []Var, skip ...string) map[string]string {
	v := map[string]string{}
	for _, x := range vars {
		if !contains(skip, x.Name) {
			v[x.Name] = x.Example
		}
	}
	return v
}

// Brand: who the e-mail comes from.
type Brand struct {
	Name  string
	Logo  string // https URL ("" the name instead)
	Color string // #rrggbb ("" blue)
	// Footer: the line under the e-mail ("" the name)
	Footer string
}

// Page: what one e-mail shows.
type Page struct {
	Body   string // paragraphs by a blank line
	Button string // the label ("" no button)
	Link   string // the button's target; where it stands on a line of its own, the button stands there
	// Unsubscribe: the link in the footer (marketing; "" none) and its label
	Unsubscribe, UnsubscribeLabel string
}

// Render fills content with values; vals["link"] is the button's target.
func Render(b Brand, c Content, vals map[string]string, unsubscribe, unsubscribeLabel string) Rendered {
	subject := strings.ReplaceAll(Fill(c.Subject, vals), "\n", " ")
	body := Fill(c.Body, vals)
	button := Fill(c.Button, vals)
	return Rendered{Subject: subject, Text: body, HTML: Layout(b, Page{Body: body, Button: button, Link: vals["link"], Unsubscribe: unsubscribe, UnsubscribeLabel: unsubscribeLabel})}
}

var urlRe = regexp.MustCompile(`https?://[^\s<]+`)

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Layout: the e-mail's HTML.
func Layout(br Brand, p Page) string {
	color := br.Color
	if !hexColor.MatchString(color) {
		color = "#3b82f6"
	}
	esc := html.EscapeString
	link, button := p.Link, p.Button
	var b strings.Builder
	b.WriteString(`<!doctype html><html><body style="margin:0;background:#f4f5f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1b1d21">`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 12px">`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border:1px solid #e2e5e9;border-radius:14px"><tr><td style="padding:28px">`)
	if strings.HasPrefix(br.Logo, "https://") {
		fmt.Fprintf(&b, `<img src="%s" alt="%s" style="max-height:40px;max-width:200px;margin:0 0 22px;display:block">`, esc(br.Logo), esc(br.Name))
	} else {
		fmt.Fprintf(&b, `<p style="margin:0 0 22px;font-size:16px;font-weight:700;color:%s">%s</p>`, color, esc(br.Name))
	}
	btn := func() {
		fmt.Fprintf(&b, `<p style="margin:20px 0"><a href="%s" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-weight:600;font-size:15px;padding:12px 22px;border-radius:10px">%s</a></p>`,
			esc(link), color, esc(button))
	}
	para := func(lines []string) {
		if len(lines) == 0 {
			return
		}
		e := urlRe.ReplaceAllStringFunc(esc(strings.Join(lines, "\n")), func(u string) string {
			return `<a href="` + u + `" style="color:` + color + `;word-break:break-all">` + u + `</a>`
		})
		fmt.Fprintf(&b, `<p style="margin:0 0 14px;font-size:15px;line-height:1.6">%s</p>`, strings.ReplaceAll(e, "\n", "<br>"))
	}
	buttonDone := false
	for _, par := range strings.Split(p.Body, "\n\n") {
		par = strings.TrimSpace(par)
		if par == "" {
			continue
		}
		var lines []string
		for _, line := range strings.Split(par, "\n") {
			if link != "" && button != "" && !buttonDone && strings.TrimSpace(line) == link { // the link on a line of its own: the button there
				para(lines)
				lines = nil
				btn()
				buttonDone = true
				continue
			}
			lines = append(lines, line)
		}
		para(lines)
	}
	if link != "" && button != "" && !buttonDone { // the link inside a sentence: the button after the text as well
		btn()
	}
	footer := br.Footer
	if footer == "" {
		footer = br.Name
	}
	fmt.Fprintf(&b, `</td></tr></table><p style="font-size:12px;color:#9aa1ad;margin:16px 0 0">%s`, esc(footer))
	if p.Unsubscribe != "" {
		label := p.UnsubscribeLabel
		if label == "" {
			label = "Unsubscribe"
		}
		fmt.Fprintf(&b, ` · <a href="%s" style="color:#9aa1ad">%s</a>`, esc(p.Unsubscribe), esc(label))
	}
	b.WriteString(`</p></td></tr></table></body></html>`)
	return b.String()
}
