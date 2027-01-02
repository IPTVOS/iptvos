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
	keyRe   = regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`)
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	macRe   = regexp.MustCompile(`\b[0-9A-Fa-f]{2}(?:[:-][0-9A-Fa-f]{2}){5}\b`)
	ipRe    = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b|\[?[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}\]?`)
)

// plainNames are words the rule for name=value pairs would take for the
// name of access data, and that are not.
var plainNames = map[string]bool{"msg_key": true, "passed": true, "passes": true, "keyframe": true, "keyframes": true, "keyint": true,
	"users": true, "author": true, "tokens": true, "keys": true}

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
	text = pairRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := pairRe.FindStringSubmatch(m)
		if plainNames[strings.ToLower(strings.Trim(strings.TrimRight(strings.TrimSpace(sub[1]), "=: \t"), `"`))] {
			return m
		}
		return sub[1] + Removed
	})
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

// Mark encloses a name in a log text that not everybody who reads the log
// may see (a line's user name, an account's): an invisible character before
// and after it. Names turns the marked names into what the reader gets.
const Mark = "\u2063"

// MarkNames encloses every occurrence of the values in text with Mark.
// Values of one or two characters are left: they would mark half the text.
func MarkNames(text string, values ...string) string {
	for _, v := range values {
		if len(v) >= 3 && !strings.Contains(v, Mark) {
			text = strings.ReplaceAll(text, v, Mark+v+Mark)
		}
	}
	return text
}

// Names replaces each marked name by what f returns for it, and takes the
// marks out. f nil: the names stay as they are. A mark without its partner
// (the text was cut) hides the rest of the text.
func Names(text string, f func(name string) string) string {
	if !strings.Contains(text, Mark) {
		return text
	}
	parts := strings.Split(text, Mark)
	var sb strings.Builder
	for i, p := range parts {
		switch {
		case i%2 == 0:
			sb.WriteString(p)
		case f == nil:
			sb.WriteString(p)
		case i == len(parts)-1: // no closing mark
			sb.WriteString(f(""))
		default:
			sb.WriteString(f(p))
		}
	}
	return sb.String()
}

// NoNames is Names with every marked name taken out.
func NoNames(text string) string {
	return Names(text, func(string) string { return "[name]" })
}
