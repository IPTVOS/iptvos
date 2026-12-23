package tickets

import (
	"regexp"
	"strings"
)

// Credentials do not belong in tickets: passwords after a label, in playlist
// and API links, and the line's own password are replaced before storing.

const masked = "••••••"

var (
	labelled = regexp.MustCompile(`(?i)\b(password|passwort|kennwort|pass|pwd|parola|şifre|sifre|mot de passe)(\s*[:=]\s*)([^\s&]+)`)
	inLink   = regexp.MustCompile(`(?i)([?&](?:password|pass|pwd)=)[^&\s]+`)
	// http://host/live/user/pass/123.ts and /movie/…, /series/…, the XUI
	// playlist link /playlist/user/pass/m3u_plus
	pathCreds = regexp.MustCompile(`(?i)(https?://[^\s/]+/(?:live|movie|series|timeshift|playlist)/[^\s/]+/)[^\s/]+(/)`)
)

// Mask removes credentials; secrets are exact values to remove (e.g. the
// line's password). Reports whether something was removed.
func Mask(body string, secrets ...string) (string, bool) {
	out := labelled.ReplaceAllString(body, "${1}${2}"+masked)
	out = inLink.ReplaceAllString(out, "${1}"+masked)
	out = pathCreds.ReplaceAllString(out, "${1}"+masked+"${2}")
	for _, sec := range secrets {
		if len(sec) >= 4 {
			out = strings.ReplaceAll(out, sec, masked)
		}
	}
	return out, out != body
}
