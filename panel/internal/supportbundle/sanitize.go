package supportbundle

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
)

// Sanitizer takes out of a text what a support bundle must not carry. It
// knows the panel's own access data (the lines' user names and passwords,
// the customers' names and e-mail addresses, the providers' logins) and
// replaces each by a placeholder that is the same wherever the value stands
// ("line-3fa2b1c9"), so whoever reads the bundle can still follow one line
// through it. After that the general rules apply (logsafe.Scrub: URLs keep
// scheme and host, name=value pairs of access data, keys, e-mail addresses),
// and every network address becomes a placeholder too.
type Sanitizer struct {
	key     []byte
	words   map[string]string // a known value without blanks → its placeholder
	phrases []string          // old, new, … for values with blanks or signs
	rep     *strings.Replacer
	Known   int // how many values it knows
}

// NewSanitizer returns a sanitizer whose placeholders are made with key:
// the same panel gives the same placeholder in every bundle, and nobody
// without the key can try values against them.
func NewSanitizer(key []byte) *Sanitizer {
	return &Sanitizer{key: key, words: map[string]string{}}
}

func (s *Sanitizer) placeholder(kind, value string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(kind + "\x00" + value))
	return kind + "-" + hex.EncodeToString(m.Sum(nil)[:4])
}

var wordRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var tokenRe = regexp.MustCompile(`[A-Za-z0-9_-]+`)

// Add makes value known as access data of a kind (line, customer, provider,
// account). Values of one or two characters are left: they would replace
// half the text, and Scrub takes them out where they stand as access data.
func (s *Sanitizer) Add(kind, value string) {
	value = strings.TrimSpace(value)
	if len(value) < 3 {
		return
	}
	ph := s.placeholder(kind, value)
	if wordRe.MatchString(value) {
		if _, ok := s.words[value]; !ok {
			s.words[value] = ph
			s.Known++
		}
		return
	}
	s.phrases = append(s.phrases, value, ph)
	s.rep = nil
	s.Known++
}

// AddURL makes the access data inside a source address known: the login
// before the host, the values of its query, and the user name and password
// of the paths players use (/live/<user>/<password>/…, /<user>/<password>/<n>).
func (s *Sanitizer) AddURL(kind, raw string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return
	}
	if u.User != nil {
		s.Add(kind, u.User.Username())
		if p, ok := u.User.Password(); ok {
			s.Add(kind, p)
		}
	}
	for name, vals := range u.Query() {
		switch strings.ToLower(name) {
		case "type", "output", "format", "action":
			continue
		}
		for _, v := range vals {
			s.Add(kind, v)
		}
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case len(segs) >= 4 && pathKinds[strings.ToLower(segs[0])]:
		s.Add(kind, segs[1])
		s.Add(kind, segs[2])
	case len(segs) == 3:
		s.Add(kind, segs[0])
		s.Add(kind, segs[1])
	}
}

var pathKinds = map[string]bool{"live": true, "movie": true, "series": true, "timeshift": true, "hls": true}

// Text cleans one text.
func (s *Sanitizer) Text(in string) string {
	if in == "" {
		return in
	}
	// what a log marked as somebody's name: the known ones get their
	// placeholder below, every other one its own
	in = logsafe.Names(in, func(name string) string {
		name = strings.TrimSpace(name)
		if _, ok := s.words[name]; ok || name == "" {
			return name
		}
		return s.placeholder("name", name)
	})
	if len(s.phrases) > 0 {
		if s.rep == nil {
			s.rep = strings.NewReplacer(s.phrases...)
		}
		in = s.rep.Replace(in)
	}
	if len(s.words) > 0 {
		in = tokenRe.ReplaceAllStringFunc(in, func(t string) string {
			if ph, ok := s.words[t]; ok {
				return ph
			}
			return t
		})
	}
	in = logsafe.Scrub(in)
	return logsafe.Addresses(in, func(a netip.Addr) string { return s.placeholder("ip", a.Unmap().String()) })
}

// Value cleans every text inside a decoded JSON value (maps, lists, texts).
func (s *Sanitizer) Value(v any) any {
	switch t := v.(type) {
	case string:
		return s.Text(t)
	case []any:
		for i := range t {
			t[i] = s.Value(t[i])
		}
	case map[string]any:
		for k, x := range t {
			t[k] = s.Value(x)
		}
	}
	return v
}
