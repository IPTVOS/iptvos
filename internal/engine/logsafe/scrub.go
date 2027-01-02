package logsafe

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Removed stands where Scrub took something out.
const Removed = "[removed]"

// MaxLine is the longest text Scrub returns; what is longer is cut.
const MaxLine = 600

// secretName is a name that says its value is access data: a word that holds
// one of the long ones, or one of the short ones as a word of its own.
const secretName = `[a-z0-9_.-]*(?:pass(?:word|wd|phrase)?|pwd|secret|token|key|auth(?:orization)?|cookie|signature|credential|private|user(?:_?name)?|login|session|nonce|mac|streamid|playpath)[a-z0-9_.-]*` +
	`|(?:[a-z0-9_.-]*[_.-])?(?:pw|pin|otp|sid|sig|sn|csrf|jwt)(?:[_.-][a-z0-9_.-]*)?`

var (
	// PEM blocks, also one cut off before its end.
	pemRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?(-----END [A-Z0-9 ]+-----|$)`)
	// Characters nobody sees: they would hide a value from the rules below.
	unseenRe  = regexp.MustCompile("[\u00ad\u200b-\u200f\u2060\ufeff]")
	privateRe = regexp.MustCompile("[\ue000-\uf8ff]")
	// A cookie or authorization header is access data to the end of its line.
	headerRe = regexp.MustCompile(`(?i)\b((?:set-)?cookie2?|(?:proxy-)?authorization)("?\s*[:=]\s*)[^\n]+`)
	digestRe = regexp.MustCompile(`(?i)\b(digest|auth\s+(?:login|plain))\s+[a-z0-9+/]+=*[^\n]*`)
	// "Bearer x", "Basic x": a header's value.
	bearerRe = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[^\s"']{8,}`)
	// name=value, name: value, "name":"value" where the name says it is
	// access data. A quoted value ends at its quote, any other at a blank.
	pairRe = regexp.MustCompile(`(?i)\b((?:` + secretName + `)["']?\s*[=:]\s*)("(?:[^"\\]|\\.)*(?:"|$)|'[^']*(?:'|$)|[^\s]+)`)
	// -password value, --api-key value: how a program is called.
	flagRe = regexp.MustCompile(`(?i)(^|\s)(--?(?:` + secretName + `)\s+)("[^"]*"|'[^']*'|[^\s-][^\s]*)`)
	// "the password is x1", "invalid token x1": a word with a digit in it
	// after one that means access data.
	proseRe = regexp.MustCompile(`(?i)\b((?:password|passphrase|token|secret|pin|api key)\s+(?:is\s+|was\s+)?)["']?[^\s\d]*\d[^\s]*`)
	// user:password@host and host:port:user:password, without a scheme.
	loginRe = regexp.MustCompile(`[^\s"'=/]*:[^\s"'/]*@|[^\s"'=/:]+@([^\s"'/]+/)`)
	proxyRe = regexp.MustCompile(`\b([a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)+:\d{2,5}):[^\s:"'/]+:[^\s"']+`)
	// What follows a ? in a path.
	queryRe = regexp.MustCompile(`\?[^\s"']+`)
	// A word with a slash in it.
	slashRe = regexp.MustCompile(`[^\s"'<>]*/[^\s"'<>]*`)
	// Long runs of key-like characters: tokens, hashes, keys.
	keyRe   = regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`)
	emailRe = regexp.MustCompile(`[^\s@"'<>()\[\]:=,;/]+@[\pL\pN.-]+\.[\pL]{2,}`)
	macRe   = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}(?:[:-][0-9a-f]{2}){5}|[0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4}|001a79[0-9a-f]{6})\b`)
)

// plainNames are words the rule for name=value pairs would take for the
// name of access data, and that are not.
var plainNames = map[string]bool{"msg_key": true, "passed": true, "passes": true, "keyframe": true, "keyframes": true, "keyint": true,
	"users": true, "author": true, "tokens": true, "keys": true, "sessions": true, "logins": true}

// Scrub takes out of a log text what must not leave the server: the login of
// a source's address (URLs keep scheme and host), passwords, tokens, keys and
// cookies in name=value form, what stands in a path (only the words of the
// product's own paths and a number at the end stay), query strings, key
// files, e-mail addresses and box addresses, also where the text holds them
// escaped or percent-encoded. Addresses of the network stay (Addresses hides
// them for who may not see them). It is made to take out too much rather than
// too little, and what it cuts for its length it cuts between two words.
func Scrub(text string) string { return ScrubKeep(text, nil) }

// ScrubKeep is Scrub for a text in which known values were replaced before:
// what keep knows as such a replacement stays. keep nil: nothing does.
func ScrubKeep(text string, keep func(word string) bool) string {
	text = cut(text, 4*MaxLine, "")
	text = privateRe.ReplaceAllString(unseenRe.ReplaceAllString(strings.ToValidUTF8(text, ""), ""), "_")
	// a marked name is one character while the rules run: none of them takes
	// a part of it, or one of its marks
	var names []string
	text = Names(text, func(name string) string {
		if len(names) == 0xF8FF-0xE000 {
			return Removed
		}
		names = append(names, rules(name, keep))
		return string(rune(0xE000 + len(names) - 1))
	})
	text = pemRe.ReplaceAllString(text, Removed)
	for range 4 { // as it stands, and what up to three encodings hide
		text = rules(text, keep)
		plain := decode(text)
		if plain == text {
			break
		}
		text = plain
	}
	if len(names) > 0 {
		text = privateRe.ReplaceAllStringFunc(text, func(c string) string {
			r, _ := utf8.DecodeRuneInString(c)
			return Mark + names[r-0xE000] + Mark
		})
	}
	return cut(text, MaxLine, "…")
}

// cut shortens a text to max bytes at a blank: half a password is no more
// known as one than the whole would be by the rule that looks for it.
func cut(text string, max int, end string) string {
	if len(text) <= max {
		return text
	}
	i := strings.LastIndexAny(text[:max], " \t\n")
	if i < 0 {
		return Removed + end
	}
	return text[:i] + end
}

// rules takes out what the rules above know, once. Each log line passes here,
// so a rule that needs a sign the text has not is not asked.
func rules(text string, keep func(string) bool) string {
	stays := func(v string) bool { return keep != nil && keep(v) }
	if strings.Contains(text, "://") {
		text = URLs(text)
	}
	if strings.ContainsAny(text, "=:") {
		text = headerRe.ReplaceAllString(text, "${1}${2}"+Removed)
	}
	text = digestRe.ReplaceAllString(text, "${1} "+Removed)
	text = bearerRe.ReplaceAllString(text, "${1} "+Removed)
	if strings.Contains(text, "@") {
		text = emailRe.ReplaceAllString(text, "[e-mail]")
		text = loginRe.ReplaceAllString(text, Removed+"@${1}")
	}
	if strings.ContainsAny(text, "=:") {
		text = proxyRe.ReplaceAllString(text, "${1}:"+Removed)
		text = pairRe.ReplaceAllStringFunc(text, func(m string) string {
			sub := pairRe.FindStringSubmatch(m)
			name := strings.ToLower(strings.Trim(strings.TrimRight(strings.TrimSpace(sub[1]), "=: \t"), `"'`))
			if v := strings.Trim(sub[2], `"'`); plainNames[name] || v == "" || strings.HasPrefix(v, Removed) || stays(v) {
				return m
			}
			return sub[1] + Removed
		})
	}
	if strings.Contains(text, "-") {
		text = flagRe.ReplaceAllString(text, "${1}${2}"+Removed)
	}
	text = proseRe.ReplaceAllStringFunc(text, func(m string) string {
		i := strings.LastIndexAny(m, " \t\n") + 1
		if stays(m[i:]) {
			return m
		}
		return m[:i] + Removed
	})
	if strings.Contains(text, "?") {
		text = queryRe.ReplaceAllString(text, "?"+Removed)
	}
	if strings.Contains(text, "/") {
		text = slashRe.ReplaceAllStringFunc(text, func(s string) string { return path(s, stays) })
	}
	text = macRe.ReplaceAllString(text, "[box]")
	return keyRe.ReplaceAllStringFunc(text, func(s string) string {
		if strings.Trim(s, "-=_/") == "" { // a ruler line
			return s
		}
		return Removed
	})
}

var (
	escapeRe = regexp.MustCompile(`%[0-9A-Fa-f]{2}|\\u[0-9A-Fa-f]{4}|\\[\\/"']`)
	hostRe   = regexp.MustCompile(`^(?:[\pL\pN_-]+(?:\.[\pL\pN_-]+)+|localhost|\[[0-9A-Fa-f:.%]+\]|[\pL\pN_.-]+:\d{2,5})(?::\d{1,5})?$`)
	lastRe   = regexp.MustCompile(`^\d{1,12}(?:\.[a-z0-9]{1,5}){0,2}$`)
	filmRe   = regexp.MustCompile(`^\d+\.(?:ts|m3u8|mp4|mkv|avi|mov|mpg)$`)
	dateRe   = regexp.MustCompile(`^\d{1,4}/\d{1,2}/\d{1,4}$`)
)

// decode undoes one layer of \uXXXX, \/ and percent-encoding. A blank or a
// quote that comes out of it stays one word with the rest.
func decode(text string) string {
	if !strings.ContainsAny(text, `%\`) {
		return text
	}
	out := escapeRe.ReplaceAllStringFunc(text, func(s string) string {
		var r rune
		switch {
		case s[0] == '%':
			n, _ := strconv.ParseUint(s[1:], 16, 8)
			r = rune(n)
			if r >= 0x80 {
				return "_" // a part of a letter outside ASCII
			}
		case s[1] == 'u':
			n, _ := strconv.ParseUint(s[2:], 16, 32)
			r = rune(n)
		default:
			return s[1:]
		}
		if r <= ' ' || (r >= 0xE000 && r <= 0xF8FF) || r == '"' || r == '\'' {
			return "_"
		}
		return string(r)
	})
	return strings.ToValidUTF8(unseenRe.ReplaceAllString(out, ""), "")
}

// pathWords are the words of the product's own paths; any other word in a
// path may be a user name, a password or a token.
var pathWords = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`api v1 admin reseller account shop storefront auth public live movie series vod play playlist player_api
		timeshift hls epg xmltv vodrelay remote relay lb s c gz static assets brand fonts thumbs sf media n o order ref review status status-clip healthz metrics
		get.php player_api.php xmltv.php portal.php load.php panel_api.php stalker_portal server master.m3u8 index.m3u8 init.mp4
		control enroll report release slot login-check vod-source vod-subs vod-upload download-reply pong install.sh lbinstall.sh SHA256SUMS
		channels lines servers engine events connections connection quality server-logs sources support-bundle alert-rules providers bouquets categories titles
		settings tickets counts messages files customers orders invoices resellers packages users accounts incidents backups updates notifications movies episodes
		login logout sign-in me stats health version m3u m3u_plus ts json png jpg`) {
		out[w] = true
	}
	return out
}()

// accessAfter are the words a login or a token follows at once.
var accessAfter = map[string]bool{"live": true, "movie": true, "series": true, "timeshift": true, "play": true, "playlist": true, "player_api": true,
	"epg": true, "xmltv": true, "vodrelay": true}

// resourceRe is the word of an API path that names what was asked for.
var resourceRe = regexp.MustCompile(`^[a-z]+(?:-[a-z]+)*$`)

// fileRoots are where the files of a server are: such a path names no viewer.
var fileRoots = map[string]bool{"var": true, "etc": true, "usr": true, "opt": true, "home": true, "tmp": true, "root": true, "srv": true, "run": true,
	"proc": true, "dev": true, "mnt": true, "data": true, "lib": true, "bin": true, "sbin": true, "sys": true}

// path takes out of a word with slashes what is not the product's own: the
// user name, password or token of a player's or a source's path. Words that
// only have a slash in them (TCP/IP, video/mp2t) stay.
func path(s string, stays func(string) bool) string {
	if strings.Contains(s, "://") {
		return s
	}
	i := strings.IndexByte(s, '/')
	head, rest := s[:i], s[i+1:]
	tail := ""
	if j := strings.IndexAny(rest, ",;)}?"); j >= 0 {
		rest, tail = rest[:j], rest[j:]
	}
	trimmed := rest
	if !strings.HasSuffix(rest, Removed) {
		trimmed = strings.TrimRight(rest, ":.]")
	}
	rest, tail = trimmed, rest[len(trimmed):]+tail
	segs := strings.Split(rest, "/")
	if len(segs) == 1 && segs[0] == "" {
		return s
	}
	last := segs[len(segs)-1]
	name := head[strings.LastIndexAny(head, "=(,;:{[")+1:] // path=/x, (/x
	lead := name == ""                                     // the path begins with its slash
	if !lead {
		host := head[strings.LastIndexAny(head, "=(,;{@")+1:]
		if !hostRe.MatchString(host) && !strings.HasSuffix(host, "]") {
			// user/password/12.ts, live/user/password/12.ts; not a date, not a/b
			if !pathWords[name] && ((len(segs) < 2 && !filmRe.MatchString(last)) || !lastRe.MatchString(last) || dateRe.MatchString(name+"/"+rest)) || (pathWords[name] && len(segs) < 2 && !accessAfter[name]) {
				return s
			}
			if !pathWords[name] && !stays(name) {
				head = head[:len(head)-len(name)] + Removed
			}
		}
	} else if fileRoots[segs[0]] && !(len(segs) == 3 && lastRe.MatchString(last)) { // /user/password/12.ts
		return s
	}
	out := make([]string, 0, len(segs))
	login := 0 // segments that are a login, whatever word they are: /live/user/password/
	if accessAfter[name] {
		login = 2
	}
	for k, g := range segs {
		own := pathWords[g] && (login == 0 || k == len(segs)-1)
		if login > 0 {
			login--
		} else if segs[0] != "api" && accessAfter[g] {
			login = 2
		}
		switch {
		case g == "" || g == Removed || own || stays(g):
		case k == len(segs)-1 && lastRe.MatchString(g) && (len(segs) > 1 || !lead || strings.Contains(g, ".")):
		case segs[0] == "api" && k == 2 && resourceRe.MatchString(g): // /api/admin/inbox: what it asked for, never a value
		case segs[0] == "api" && k > 1 && len(g) < 10 && strings.Trim(g, "0123456789") == "": // an id
		default:
			g = Removed
		}
		if g == Removed && len(out) > 0 && out[len(out)-1] == Removed {
			continue
		}
		out = append(out, g)
	}
	return head + "/" + strings.Join(out, "/") + tail
}

// addrRe finds what may hold an address; findAddr looks for it in there.
var addrRe = regexp.MustCompile(`[0-9A-Fa-f.:]*[0-9A-Fa-f:][.:][0-9A-Fa-f.:]*(?:%[A-Za-z0-9]+)?`)

// findAddr returns the longest part of s that is a network address and
// begins at its start or after a colon.
func findAddr(s string) (from, to int, addr netip.Addr, ok bool) {
	for i := 0; i < len(s); i++ {
		if i > 0 && s[i-1] != ':' {
			continue
		}
		for j := len(s); j > i && j-i > to-from; j-- {
			if j < len(s) && s[j] != ':' && s[j] != '.' {
				continue
			}
			if a, err := netip.ParseAddr(plainZeros(s[i:j])); err == nil {
				from, to, addr, ok = i, j, a, true
				break
			}
		}
	}
	return from, to, addr, ok
}

// plainZeros writes 010.000.0.7 as 10.0.0.7.
func plainZeros(s string) string {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return s
	}
	for i, p := range parts {
		if len(p) > 1 && len(p) <= 3 && p[0] == '0' {
			if parts[i] = strings.TrimLeft(p, "0"); parts[i] == "" {
				parts[i] = "0"
			}
		}
	}
	return strings.Join(parts, ".")
}

// dashRe is an address as the name of a connection spells it.
var dashRe = regexp.MustCompile(`\b(\d{1,3})-(\d{1,3})-(\d{1,3})-(\d{1,3})(\.[A-Za-z])`)

// Addresses replaces every network address in a text by what hide returns
// for it (the same address gives the same text as often as hide does).
func Addresses(text string, hide func(addr netip.Addr) string) string {
	text = dashRe.ReplaceAllStringFunc(text, func(s string) string {
		if a, err := netip.ParseAddr(strings.ReplaceAll(s[:len(s)-2], "-", ".")); err == nil {
			return hide(a) + s[len(s)-2:]
		}
		return s
	})
	return addrRe.ReplaceAllStringFunc(text, func(s string) string {
		var sb strings.Builder
		for {
			from, to, a, ok := findAddr(s) // none: a time (12:30:05), a version, a MAC's rest
			if !ok {
				sb.WriteString(s)
				return sb.String()
			}
			sb.WriteString(s[:from] + hide(a.Unmap()))
			s = s[to:]
		}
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

// MarkNames encloses the values in text with Mark, in one pass, the longest
// first: a name that is a part of another one breaks no mark. A value counts
// where it stands as a word; where it does only inside others, there too.
func MarkNames(text string, values ...string) string {
	var list []string
	for _, v := range values {
		if v != "" && !strings.Contains(v, Mark) && !slices.Contains(list, v) && strings.Contains(text, v) {
			list = append(list, v)
		}
	}
	slices.SortFunc(list, func(a, b string) int { return len(b) - len(a) })
	whole := map[string]bool{}
	for _, v := range list {
		for i := 0; i < len(text) && !whole[v]; i++ {
			whole[v] = strings.HasPrefix(text[i:], v) && wordAt(text, i, len(v))
		}
	}
	var sb strings.Builder
next:
	for i := 0; i < len(text); {
		for _, v := range list {
			if strings.HasPrefix(text[i:], v) && (wordAt(text, i, len(v)) || (!whole[v] && len(v) >= 3)) {
				sb.WriteString(Mark + v + Mark)
				i += len(v)
				continue next
			}
		}
		sb.WriteByte(text[i])
		i++
	}
	return sb.String()
}

// wordAt tells whether the n bytes at i are not a part of a longer word.
func wordAt(text string, i, n int) bool {
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRuneInString(text[:i])
	after, _ := utf8.DecodeRuneInString(text[i+n:])
	first, _ := utf8.DecodeRuneInString(text[i:])
	last, _ := utf8.DecodeLastRuneInString(text[:i+n])
	return !(letter(before) && letter(first)) && !(letter(after) && letter(last))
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
