// Package mailquote keeps the new text of an e-mail reply: what the writer
// added above the quoted mail (the panel's support tickets).
package mailquote

import (
	"regexp"
	"strings"
)

var (
	// Marker: the "##- reply above this line -##" line of a ticket mail.
	Marker = regexp.MustCompile(`##-.*-##`)
	wrote  = regexp.MustCompile(`(?i)^(on .+ wrote:|am .+ schrieb .+:|le .+ a écrit ?:|el .+ escribió:|.+ tarihinde .+ yazdı:|-----\s*original message\s*-----|_{10,}|from:\s.+)$`)
)

// Strip keeps the new text of a reply: everything above the marker (or above
// the usual "On … wrote:" line), without quoted lines at the end.
func Strip(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	cut := len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(strings.TrimLeft(l, "> "))
		if Marker.MatchString(t) || wrote.MatchString(t) {
			cut = i
			break
		}
	}
	lines = lines[:cut]
	for len(lines) > 0 {
		last := strings.TrimSpace(lines[len(lines)-1])
		if last == "" || strings.HasPrefix(last, ">") || wrote.MatchString(last) {
			lines = lines[:len(lines)-1]
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
