package logsafe

import (
	"net/netip"
	"regexp"
	"strings"
)

// Removed stands where Scrub took something out.
const Removed = "[removed]"

// MaxLine is the longest text Scrub returns; what is longer is cut.
const MaxLine = 600

var (
	// PEM blocks, also one cut off before its end.
	pemRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?(-----END [A-Z0-9 ]+-----|$)`)
	// "Bearer x", "Basic x": a header's value.
	bearerRe = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9+/_.~=-]{8,}`)
	// name=value, name: value, "name":"value" where the name says it is
	// access data. The value ends at a blank, a quote, & or a comma.
	pairRe = regexp.MustCompile(`(?i)("?[a-z0-9_.-]*(?:pass(?:word|wd)?|pwd|secret|token|key|auth(?:orization)?|cookie|signature|credential|private|user(?:_?name)?|login|stream_?key|mac)[a-z0-9_.-]*"?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s"'&,;]+)`)
	// The paths players use: /live/<user>/<password>/…, also without a host.
	linePathRe = regexp.MustCompile(`(?i)(/(?:live|movie|series|timeshift|hls|streaming|play)/)[^/\s"']+/[^/\s"'?]+`)
	// /<user>/<password>/<number>[.ext]: the short form of the same.
	shortPathRe = regexp.MustCompile(`(^|[\s"'=])/[^/\s"']+/[^/\s"']+/(\d+(?:\.[a-z0-9]{1,5})?)(\b)`)
	// What follows a ? in a path.
	queryRe = regexp.MustCompile(`\?[^\s"']+`)
	// Long runs of key-like characters: tokens, hashes, keys.
	keyRe   = regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,}`)
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	macRe   = regexp.MustCompile(`\b[0-9A-Fa-f]{2}(?:[:-][0-9A-Fa-f]{2}){5}\b`)
	ipRe    = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b|\[?[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}\]?`)
)

// Scrub takes out of a log text what must not leave the server: the login of
// a source's address (URLs keep scheme and host), passwords, tokens, keys and
// cookies in name=value form, the user name and password in a player's path,
// query strings, key files, e-mail addresses and box addresses. Addresses of
// the network stay (Addresses hides them for who may not see them). It is
// made to take out too much rather than too little.
func Scrub(text string) string {
	if len(text) > 4*MaxLine {
		text = text[:4*MaxLine]
	}
	text = strings.ToValidUTF8(text, "")
	text = pemRe.ReplaceAllString(text, Removed)
	text = URLs(text)
	text = bearerRe.ReplaceAllString(text, "$1 "+Removed)
	text = pairRe.ReplaceAllString(text, "${1}"+Removed)
	text = linePathRe.ReplaceAllString(text, "${1}"+Removed)
	text = shortPathRe.ReplaceAllString(text, "${1}/"+Removed+"/${2}${3}")
	text = queryRe.ReplaceAllString(text, "?"+Removed)
	text = emailRe.ReplaceAllString(text, "[e-mail]")
	text = macRe.ReplaceAllString(text, "[box]")
	text = keyRe.ReplaceAllStringFunc(text, func(s string) string {
		if strings.Trim(s, "-=_") == "" { // a ruler line
			return s
		}
		return Removed
	})
	if len(text) > MaxLine {
		text = strings.ToValidUTF8(text[:MaxLine], "") + "…"
	}
	return text
}

// Addresses replaces every network address in a text by what hide returns
// for it (the same address gives the same text as often as hide does).
func Addresses(text string, hide func(addr netip.Addr) string) string {
	return ipRe.ReplaceAllStringFunc(text, func(s string) string {
		a, err := netip.ParseAddr(strings.Trim(s, "[]"))
		if err != nil {
			return s // a time (12:30:05), a version, a MAC's rest
		}
		return hide(a)
	})
}

// Hidden is Addresses with every address taken out.
func Hidden(text string) string {
	return Addresses(text, func(netip.Addr) string { return "[address]" })
}
