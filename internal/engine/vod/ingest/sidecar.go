package ingest

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/unicode/norm"
)

// Subtitle files that lie next to a film (.srt, .vtt): read once, when the
// film's subtitles are made, and turned into WebVTT.

const (
	maxSidecars     = 32
	maxSidecarBytes = 2 << 20
	maxSidecarsVTT  = 32 << 20 // all of a film together
)

// Sidecar is a subtitle file found next to a source.
type Sidecar struct {
	Name     string // its file name
	Language string // ISO 639-2, "" = the name says none
	Forced   bool   // only what is foreign in the film
	Codec    string // subrip or webvtt: what the file was
	VTT      []byte // nil: Err says why
	Err      error
}

var sidecarExts = map[string]string{".srt": "subrip", ".vtt": "webvtt"}

// subDirs are the folders a release keeps its subtitles in.
var subDirs = map[string]bool{"subs": true, "sub": true, "subtitles": true, "untertitel": true}

// sidecars are the subtitle files of the source at path: those with its name
// ("Film.srt", "Film.de.srt", "Film.en.forced.srt"), and when it is the only
// video of its folder also those of a folder Subs in it. open reads a file as
// the source itself is read (Config.Pin).
func sidecars(path string, open func(string) (*os.File, error)) []Sidecar {
	dir := filepath.Dir(path)
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	stem := func(name string) string {
		return norm.NFC.String(strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name))))
	}
	film := stem(filepath.Base(path))
	videos := map[string]bool{}
	for _, e := range list {
		if name := stem(e.Name()); VideoExts[strings.ToLower(filepath.Ext(e.Name()))] && !partial(e.Name()) && (name == film || !strings.Contains(name, "sample")) {
			videos[name] = true
		}
	}
	var out []Sidecar
	size := 0
	add := func(file, lang string, forced bool) {
		s := Sidecar{Name: filepath.Base(file), Language: lang, Forced: forced, Codec: sidecarExts[strings.ToLower(filepath.Ext(file))]}
		if len(out) >= maxSidecars {
			s.Err = fmt.Errorf("more than %d files", maxSidecars)
		} else if s.VTT, s.Err = readSidecar(file, s, open); errors.Is(s.Err, os.ErrNotExist) {
			return
		}
		if size += len(s.VTT); size > maxSidecarsVTT {
			size -= len(s.VTT)
			s.VTT, s.Err = nil, errors.New("too much text with the other files")
		}
		if len(out) <= maxSidecars { // the first one too many says so
			out = append(out, s)
		}
	}
	is := func(e os.DirEntry) bool {
		return e.Type().IsRegular() && !partial(e.Name()) && sidecarExts[strings.ToLower(filepath.Ext(e.Name()))] != ""
	}
	for _, e := range list {
		name := stem(e.Name())
		rest, ok := strings.CutPrefix(name, film)
		if !is(e) || !ok {
			continue
		}
		other := false // another film's, whose name starts with this one's
		for v := range videos {
			other = other || len(v) > len(film) && strings.HasPrefix(name, v)
		}
		if lang, forced, known := subtitleName(rest, false); known && !other {
			add(filepath.Join(dir, e.Name()), lang, forced)
		}
	}
	if len(videos) == 1 {
		for _, e := range list {
			if !e.IsDir() || !subDirs[strings.ToLower(e.Name())] {
				continue
			}
			sub := filepath.Join(dir, e.Name())
			files, _ := os.ReadDir(sub)
			for _, f := range files {
				if is(f) {
					lang, forced, _ := subtitleName(strings.TrimPrefix(stem(f.Name()), film), true)
					add(filepath.Join(sub, f.Name()), lang, forced)
				}
			}
		}
	}
	return out
}

// subtitleName reads the language and "forced" from what a subtitle file's
// name has besides the film's. known: nothing else is in it, so the file
// belongs to this film and not to one whose name starts the same. last: words
// of a title may stand before the language, so the last one counts.
func subtitleName(rest string, last bool) (lang string, forced, known bool) {
	known = rest == "" || strings.ContainsAny(rest[:1], "._- ([")
	for _, w := range strings.FieldsFunc(strings.ToLower(rest), func(r rune) bool { return strings.ContainsRune("._- ()[]", r) }) {
		code := languages[w]
		switch {
		case code != "" && (lang == "" || last && w != "hi"):
			lang = code
		case w == "forced" || w == "foreign":
			forced = true
		case subtitleWords[w], code != "" && code == lang, lang != "" && len(w) == 2 && code == "": // de-AT
		default:
			known = false
		}
	}
	return lang, forced, known
}

// subtitleWords say nothing we keep: for the hard of hearing, a region.
var subtitleWords = map[string]bool{"sdh": true, "cc": true, "hi": true, "full": true, "default": true, "sub": true, "subs": true,
	"br": true, "us": true, "gb": true, "latam": true, "419": true, "hans": true, "hant": true, "latn": true, "cyrl": true,
	"simplified": true, "traditional": true, "brazilian": true}

// languages are the names a language goes by in file names, by its ISO 639-2
// code: the others of the same line mean it too.
var languages = func() map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(`ger de deu german deutsch
eng en english englisch
tur tr turkish türkçe turkce
fre fr fra french français francais
spa es spanish español espanol castellano
ita it italian italiano
por pt pob portuguese português portugues
dut nl nld dutch nederlands
pol pl polish polski
rus ru russian
ukr uk ukrainian
ara ar arabic
per fa fas persian farsi
kur ku kurdish
gre el ell greek
bul bg bulgarian
rum ro ron romanian
hun hu hungarian magyar
cze cs ces czech
slo sk slk slovak
slv sl slovenian slovene
hrv hr croatian
srp sr serbian
bos bs bosnian
mac mk mkd macedonian
alb sq sqi albanian shqip
swe sv swedish svenska
nor no nob norwegian norsk
dan da danish dansk
fin fi finnish suomi
ice is isl icelandic
est et estonian
lav lv latvian
lit lt lithuanian
heb he hebrew
hin hi hindi
urd ur urdu
ben bn bengali
tam ta tamil
tel te telugu
pan pa punjabi
chi zh zho chs cht chinese
jpn ja japanese
kor ko korean
vie vi vietnamese
tha th thai
ind id indonesian
may ms msa malay`, "\n") {
		w := strings.Fields(l)
		for _, n := range w {
			m[n] = w[0]
		}
	}
	return m
}()

func readSidecar(file string, s Sidecar, open func(string) (*os.File, error)) ([]byte, error) {
	f, err := open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, ErrNotFile
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSidecarBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSidecarBytes {
		return nil, fmt.Errorf("larger than %d MB", maxSidecarBytes>>20)
	}
	text, err := subtitleText(b, s.Language)
	if err != nil {
		return nil, err
	}
	if rest, ok := strings.CutPrefix(text, "WEBVTT"); ok && (rest == "" || strings.ContainsAny(rest[:1], " \t\n")) { // also one that is called .srt
		if !vttCue.MatchString(text) {
			return nil, errNoCues
		}
		return []byte(text), nil
	}
	return srtToVTT(text)
}

// codepages are the encodings older subtitle files of a language are in;
// others are Western European.
var codepages = map[string]*charmap.Charmap{"tur": charmap.Windows1254, "gre": charmap.Windows1253, "heb": charmap.Windows1255,
	"ara": charmap.Windows1256, "per": charmap.Windows1256, "urd": charmap.Windows1256, "vie": charmap.Windows1258,
	"rus": charmap.Windows1251, "ukr": charmap.Windows1251, "bul": charmap.Windows1251, "mac": charmap.Windows1251,
	"pol": charmap.Windows1250, "cze": charmap.Windows1250, "slo": charmap.Windows1250, "hun": charmap.Windows1250, "rum": charmap.Windows1250,
	"slv": charmap.Windows1250, "hrv": charmap.Windows1250, "bos": charmap.Windows1250, "srp": charmap.Windows1250, "alb": charmap.Windows1250,
	"est": charmap.Windows1257, "lav": charmap.Windows1257, "lit": charmap.Windows1257, "tha": charmap.Windows874}

// subtitleText is a file's text as UTF-8 with \n as its line ends.
func subtitleText(b []byte, lang string) (string, error) {
	var enc encoding.Encoding
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}), bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		enc = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM)
	case utf8.Valid(b):
	case mostlyUTF8(b): // a few broken bytes
		b = bytes.ToValidUTF8(b, nil)
	case codepages[lang] != nil:
		enc = codepages[lang]
	case lang == "chi" || lang == "jpn" || lang == "kor":
		return "", errors.New("not UTF-8")
	default:
		enc = charmap.Windows1252
	}
	if enc != nil {
		var err error
		if b, err = enc.NewDecoder().Bytes(b); err != nil {
			return "", err
		}
	}
	s := strings.TrimPrefix(string(b), "\ufeff")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("not a text file")
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), nil
}

// mostlyUTF8: more characters beyond ASCII are whole than broken.
func mostlyUTF8(b []byte) bool {
	whole, broken := 0, 0
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			broken++
		} else if n > 1 {
			whole++
		}
		b = b[n:]
	}
	return whole > broken
}

const srtTime = `(?:(\d{1,3}):)?(\d{1,2}):(\d{1,2})(?:[,.:](\d{1,3}))?`

var errNoCues = errors.New("no subtitles in it")

var (
	srtCue  = regexp.MustCompile(`^\s*` + srtTime + `\s*-->\s*` + srtTime)
	srtTag  = regexp.MustCompile(`(?i)</?(?:[ibu]|font|c|v|span|lang|ruby|rt)(?:[.\s][^<>]*)?>`)
	vttCue  = regexp.MustCompile(`(?m)^[ \t]*(?:\d+:)?\d{2}:\d{2}\.\d{3}[ \t]+-->[ \t]+(?:\d+:)?\d{2}:\d{2}\.\d{3}`)
	assTag  = regexp.MustCompile(`\{\\[^{}]*\}`)
	keepTag = regexp.MustCompile(`(?i)&lt;(/?[ibu])&gt;`)
)

func srtMillis(m []string) int {
	n := func(s string) int { v, _ := strconv.Atoi(s); return v }
	return ((n(m[0])*60+n(m[1]))*60+n(m[2]))*1000 + n((m[3] + "000")[:3])
}

// srtToVTT turns SubRip into WebVTT: the cues in the order of their times,
// with bold, italic and underlined text. Blank lines inside a cue, which
// SubRip files have and WebVTT does not allow, are left out.
func srtToVTT(text string) ([]byte, error) {
	type cue struct {
		from, to int
		text     []string
	}
	var cues []cue
	var before, number string // the line before and the last one with text: a cue's number
	for l := range strings.SplitSeq(text, "\n") {
		l = strings.TrimSpace(l)
		if m := srtCue.FindStringSubmatch(l); m != nil {
			if n := len(cues); n > 0 && len(cues[n-1].text) > 0 {
				if v, err := strconv.Atoi(number); err == nil && (before != "" || v == n+1) { // a blank line between: only when it fits
					c := &cues[n-1]
					c.text = c.text[:len(c.text)-1]
				}
			}
			cues = append(cues, cue{from: srtMillis(m[1:5]), to: srtMillis(m[5:9])})
			before, number = "", ""
			continue
		}
		if before = l; l == "" {
			continue
		}
		if number = l; len(cues) > 0 {
			cues[len(cues)-1].text = append(cues[len(cues)-1].text, l)
		}
	}
	cues = slices.DeleteFunc(cues, func(c cue) bool { return c.to <= c.from || len(c.text) == 0 })
	if len(cues) == 0 {
		return nil, errNoCues
	}
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].from < cues[j].from })
	var b bytes.Buffer
	b.WriteString("WEBVTT\n")
	for _, c := range cues {
		var lines []string
		for _, l := range c.text {
			l = srtTag.ReplaceAllStringFunc(assTag.ReplaceAllString(l, ""), func(t string) string {
				n := strings.ToLower(strings.Trim(t, "</>"))
				if n, _, _ = strings.Cut(strings.Fields(n)[0], "."); len(n) > 1 || !strings.Contains("ibu", n) {
					return ""
				}
				if strings.HasPrefix(t, "</") {
					return "</" + n + ">"
				}
				return "<" + n + ">"
			})
			l = vttEscape.Replace(html.UnescapeString(l))
			if l = strings.TrimSpace(keepTag.ReplaceAllString(l, "<$1>")); l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n%s --> %s\n%s\n", vttTime(float64(c.from)/1000), vttTime(float64(c.to)/1000), strings.Join(lines, "\n"))
		}
	}
	if b.Len() == len("WEBVTT\n") { // nothing but tags
		return nil, errNoCues
	}
	return b.Bytes(), nil
}

// vttEscape writes text as WebVTT has it; an entity may have been a line end.
var vttEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\n", " ", "\r", " ")
