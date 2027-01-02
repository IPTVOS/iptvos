package supportbundle

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
)

// Sanitizer takes out of a text what a support bundle must not carry. It
// knows the panel's own access data (the lines' user names, passwords and
// tokens, the customers' names and e-mail addresses, the logins of the
// providers and sources) and hosts, and replaces each by a placeholder that is
// the same wherever the value stands, in any case ("line-3fa2b1c9"), so whoever
// reads the bundle can still follow one line through it. The general rules
// (logsafe.Scrub) take out what it does not know, and every network address
// and host name becomes a placeholder too.
type Sanitizer struct {
	key   []byte
	known map[string][]knownValue // by the first word of the value, in small letters; the longest first
	names map[string]string       // every value, also one too common to look for → its placeholder
	Known int                     // how many values it knows
}

type knownValue struct {
	text string // in small letters
	skip int    // the signs before its first word
	ph   string
}

// NewSanitizer returns a sanitizer whose placeholders are made with key:
// the same panel gives the same placeholder in every bundle, and nobody
// without the key can try values against them.
func NewSanitizer(key []byte) *Sanitizer {
	return &Sanitizer{key: key, known: map[string][]knownValue{}, names: map[string]string{}}
}

func (s *Sanitizer) placeholder(kind, value string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(kind + "\x00" + strings.ToLower(value)))
	return kind + "-" + hex.EncodeToString(m.Sum(nil)[:4])
}

// placeRe is a placeholder: the rules for paths and name=value leave it.
var placeRe = regexp.MustCompile(`^(?:[a-z]+-[0-9a-f]{8})+$`)

// common are words a log is full of. A line may be called "users" and a
// password may be "admin": replaced wherever the word stands, the log would
// tell nobody anything, and that the word is a name would be told by it.
var common = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`the and for not with from new old one two was has are all any its out off use yes
		access account accounts active address admin admins agent archive backup block blocked body box cache cancel channel channels check client closed
		code config connect connected connection connections context control count cpu critical customer customers data database day days debug default delete
		demo disk down end error errors event events expired fail failed file files film first for frame found get global guest health high host hour hours http
		https info input install internal invalid key keys last level library license limit line lines list live load local lock log login logs low mac main
		master memory message messages minute minutes missing mode module modules month movie movies name names network none null offline online open order
		orders other output owner package packages panel pass password path pause peer pin ping play player playing playlist poll port portal post premium
		process profile provider providers proxy public put queue rate read ready reason record refused reject remote report request reseller resellers reset
		response restart result root route running second seconds secret segment segments send series server servers service session sessions set settings
		shop show signed size slow source sources speed staff start started state status stop stopped stream streams support system table task tcp team temp
		test tester testing time timeout title titles token total track traffic trial true false tunnel type udp unknown update updates url user username users
		value version video view viewer viewers warn warning watch web week worker write wrong year ok`) {
		out[w] = true
	}
	return out
}()

// tooCommon: a value that is replaced only where it stands as access data
// (Scrub) or as a name (the log marked it), not wherever it is a word.
func tooCommon(v string) bool {
	return len([]rune(v)) < 3 || common[v] || (len(v) < 6 && strings.Trim(v, "0123456789") == "")
}

var wordRe = regexp.MustCompile(`[\pL\pN]+`)

// blanks makes the ways a blank inside a value is written one.
var blanks = strings.NewReplacer("_", " ", "+", " ", "\t", " ")

// Add makes value known as access data of a kind (line, customer, provider,
// account).
func (s *Sanitizer) Add(kind, value string) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || len(value) > 500 || s.names[value] != "" {
		return
	}
	ph := s.placeholder(kind, value)
	s.names[value] = ph
	s.Known++
	value = blanks.Replace(value)
	first := wordRe.FindStringIndex(value)
	if first == nil || tooCommon(value) {
		return
	}
	word := value[first[0]:first[1]]
	list := append(s.known[word], knownValue{text: value, skip: first[0], ph: ph})
	sort.SliceStable(list, func(i, j int) bool { return len(list[i].text) > len(list[j].text) })
	s.known[word] = list
}

// AddHost makes a host known, given alone, with a port or as an address.
func (s *Sanitizer) AddHost(raw string) {
	raw = strings.TrimSpace(raw)
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		raw = u.Hostname()
	} else if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	if _, err := netip.ParseAddr(raw); err == nil || publicHost(raw) {
		return // every address is replaced; a public service is no secret
	}
	s.Add("host", strings.TrimSuffix(raw, "."))
}

// AddURL makes the access data inside a source address known: its host, the
// login before it, the values of its query, and the user name and password
// of the paths players use (/live/<user>/<password>/…, /<user>/<password>/<n>).
func (s *Sanitizer) AddURL(kind, raw string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return
	}
	s.AddHost(u.Hostname())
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
	case len(segs) == 2 && strings.HasPrefix(u.Scheme, "rtmp"): // /<app>/<stream key>
		s.Add(kind, segs[1])
	}
}

var pathKinds = map[string]bool{"live": true, "movie": true, "series": true, "timeshift": true, "hls": true}

// replaceKnown puts the placeholders in, in one pass over the words of a text.
func (s *Sanitizer) replaceKnown(in string) string {
	if len(s.known) == 0 {
		return in
	}
	low := strings.ToLower(in)
	if len(low) != len(in) { // a letter whose small form is longer
		in = low
	}
	low = blanks.Replace(low)
	var sb strings.Builder
	done := 0
	for _, at := range wordRe.FindAllStringIndex(low, -1) {
		if at[0] < done {
			continue
		}
		for _, k := range s.known[low[at[0]:at[1]]] {
			from := at[0] - k.skip
			if from < done || !strings.HasPrefix(low[from:], k.text) {
				continue
			}
			to := from + len(k.text)
			next, _ := utf8.DecodeRuneInString(low[to:])
			last, _ := utf8.DecodeLastRuneInString(k.text)
			if (unicode.IsLetter(next) || unicode.IsDigit(next)) && (unicode.IsLetter(last) || unicode.IsDigit(last)) {
				continue // the beginning of a longer word
			}
			sb.WriteString(in[done:from] + k.ph)
			done = to
			break
		}
	}
	if done == 0 {
		return in
	}
	return sb.String() + in[done:]
}

// Text cleans one text.
func (s *Sanitizer) Text(in string) string {
	if in == "" {
		return in
	}
	if short, ok := strings.CutSuffix(in, "…"); ok && len(in) >= logsafe.MaxLine-100 {
		// cut for its length, maybe inside a name: its last words go
		short = strings.ToValidUTF8(short[:max(0, len(short)-80)], "")
		in = short[:strings.LastIndexAny(short, " \t\n")+1] + "…"
	}
	// what a log marked as somebody's name
	in = logsafe.Names(in, func(name string) string {
		name = strings.TrimSpace(name)
		if ph, ok := s.names[strings.ToLower(name)]; ok {
			return ph
		}
		if name == "" || strings.HasPrefix(name, "[") { // taken out before
			return name
		}
		return s.placeholder("name", name)
	})
	in = s.replaceKnown(in)
	in = logsafe.ScrubKeep(in, placeRe.MatchString)
	return s.network(s.replaceKnown(in)) // once more: what stood there encoded is plain now
}

// Plain cleans a text that is the panel's own (the name of a table, a
// number): what the panel knows is not looked for in it.
func (s *Sanitizer) Plain(in string) string { return s.network(logsafe.Scrub(in)) }

func (s *Sanitizer) network(in string) string {
	in = logsafe.Addresses(in, func(a netip.Addr) string { return s.placeholder("ip", a.String()) })
	return hosts(in, func(h string) string { return s.placeholder("host", strings.TrimSuffix(h, ".")) })
}

// Value cleans every text inside a decoded JSON value (maps, lists, texts).
func (s *Sanitizer) Value(v any) any { return each(v, s.Text) }

// PlainValue is Value with Plain.
func (s *Sanitizer) PlainValue(v any) any { return each(v, s.Plain) }

func each(v any, f func(string) string) any {
	switch t := v.(type) {
	case string:
		return f(t)
	case []any:
		for i := range t {
			t[i] = each(t[i], f)
		}
	case map[string]any:
		for k, x := range t {
			t[k] = each(x, f)
		}
	}
	return v
}
