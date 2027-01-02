package epg

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

const sample = `<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="ZDF.de"><display-name lang="de">ZDF</display-name><icon src="http://x/zdf.png"/></channel>
  <programme start="20261005180000 +0200" stop="20261005190000 +0200" channel="ZDF.de">
    <title lang="de">heute &amp; Wetter</title><desc>Nachrichten</desc><category>News</category>
  </programme>
  <programme start="20261005190000 +0200" stop="20261005191500 +0200" channel="ZDF.de"><title>Kurz</title></programme>
  <programme start="20200101000000 +0000" stop="20200101010000 +0000" channel="Old.de"><title>Too old</title></programme>
</tv>`

// parseAll collects what ParseEach hands over, the way the database keeps it:
// a channel that comes again replaces the one before, of a programme that
// comes twice the first stays. It returns the number of parts too.
func parseAll(r io.Reader, from, to time.Time) ([]store.EPGChannel, []store.EPGProgramme, int, error) {
	var chans []store.EPGChannel
	var progs []store.EPGProgramme
	at := map[string]int{}
	have := map[string]bool{}
	parts := 0
	read, err := ParseEach(r, from, to, func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
		parts++
		for _, c := range cs {
			if i, ok := at[c.ChannelID]; ok {
				chans[i] = c
				continue
			}
			at[c.ChannelID] = len(chans)
			chans = append(chans, c)
		}
		for _, p := range ps {
			if k := p.ChannelID + "\x00" + p.Start.String(); !have[k] {
				have[k] = true
				progs = append(progs, p)
			}
		}
		return nil
	})
	if err == nil {
		err = read.Damage
	}
	return chans, progs, parts, err
}

func TestParse(t *testing.T) {
	from := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	for _, gz := range []bool{false, true} {
		var in bytes.Buffer
		if gz {
			w := gzip.NewWriter(&in)
			w.Write([]byte(sample))
			w.Close()
		} else {
			in.WriteString(sample)
		}
		ch, pr, _, err := parseAll(&in, from, from.Add(48*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if len(ch) != 1 || ch[0].Name != "ZDF" || ch[0].Icon != "http://x/zdf.png" {
			t.Fatalf("channels %+v", ch)
		}
		if len(pr) != 2 || pr[0].Title != "heute & Wetter" || pr[0].Start.Hour() != 16 || pr[0].Category != "News" {
			t.Fatalf("programmes %+v", pr)
		}
	}
}

func TestChannelKey(t *testing.T) {
	if k := channelKey(store.EPGChannel{ChannelID: "Das.Erste.de", Name: "Das Erste"}); k != "de:daserste" {
		t.Error(k)
	}
	if k := channelKey(store.EPGChannel{ChannelID: "Sky.Sport.Bundesliga.UHD.de", Name: "Sky Sport Bundesliga UHD"}); k != "de:skysportbundesligauhd" {
		t.Error(k)
	}
	if k := channelKey(store.EPGChannel{ChannelID: "BBCOne.uk", Name: "BBC One HD"}); k != "uk:bbcone" {
		t.Error(k)
	}
}

// Real guide (epgshare01 DE1) if present: EPG_FILE=/path go test ./internal/epg -run Real -v
func TestReal(t *testing.T) {
	f := os.Getenv("EPG_FILE")
	if f == "" {
		t.Skip()
	}
	fh, err := os.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	start := time.Now()
	nc, np, parts := 0, 0, 0
	_, err = ParseEach(fh, time.Now().Add(-24*time.Hour), time.Now().Add(8*24*time.Hour), func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
		nc, np, parts = nc+len(cs), np+len(ps), parts+1
		return nil
	})
	t.Logf("%d channels, %d programmes in %d parts in %s", nc, np, parts, time.Since(start))
	if err != nil || nc == 0 {
		t.Fatal(err)
	}
}

// TestParseEachParts: a guide comes in parts of parseBatch programmes, each
// with the channels read up to there; a channel only programmes name comes
// with its id as its name and again when its element follows; nothing is
// handed over twice otherwise.
func TestParseEachParts(t *testing.T) {
	from := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	n := 2*parseBatch + 7
	var x strings.Builder
	x.WriteString(`<?xml version="1.0"?><tv><channel id="one.example"><display-name>One</display-name></channel>`)
	x.WriteString(`<channel id="one.example"><display-name>One again</display-name></channel>`)
	for i := 0; i < n; i++ {
		ch := "one.example"
		if i%2 == 1 {
			ch = "late.example" // its element comes after its programmes
		}
		at := from.Add(time.Duration(i) * time.Minute)
		fmt.Fprintf(&x, `<programme channel="%s" start="%s" stop="%s"><title>Show %d</title></programme>`, ch, at.Format("20060102150405 +0000"), at.Add(time.Minute).Format("20060102150405 +0000"), i)
	}
	x.WriteString(`<channel id="late.example"><display-name>Late</display-name><icon src="https://img.example/late.png"/></channel>`)
	x.WriteString(`<channel id="quiet.example"><display-name>Quiet</display-name></channel></tv>`)

	var sizes []int
	seenChan := map[string][]string{}
	total := 0
	_, err := ParseEach(strings.NewReader(x.String()), from, from.Add(30*24*time.Hour), func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
		sizes = append(sizes, len(ps))
		total += len(ps)
		for _, c := range cs {
			seenChan[c.ChannelID] = append(seenChan[c.ChannelID], c.Name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != n || len(sizes) != 3 || sizes[0] != parseBatch || sizes[1] != parseBatch || sizes[2] != 7 {
		t.Fatalf("parts %v (%d programmes), want %d, %d, 7", sizes, total, parseBatch, parseBatch)
	}
	if got := seenChan["one.example"]; len(got) != 1 || got[0] != "One" {
		t.Errorf("one.example came as %v, want once as One", got)
	}
	if got := seenChan["late.example"]; len(got) != 2 || got[0] != "late.example" || got[1] != "Late" {
		t.Errorf("late.example came as %v, want its id first and its name when the element follows", got)
	}
	if got := seenChan["quiet.example"]; len(got) != 1 {
		t.Errorf("quiet.example came as %v", got)
	}

	// the same within one part: the element replaces the row its programmes made, one row is handed over
	small := `<tv><programme channel="late.example" start="20261005180000 +0000" stop="20261005190000 +0000"><title>A</title></programme>` +
		`<channel id="late.example"><display-name>Late</display-name></channel></tv>`
	ch, pr, parts, err := parseAll(strings.NewReader(small), from, from.Add(48*time.Hour))
	if err != nil || parts != 1 || len(ch) != 1 || ch[0].Name != "Late" || len(pr) != 1 {
		t.Fatalf("one part: %d parts, channels %+v, %d programmes, %v", parts, ch, len(pr), err)
	}

	// emit's error ends the reading and comes back
	stop := errors.New("stop")
	calls := 0
	if _, err := ParseEach(strings.NewReader(x.String()), from, from.Add(30*24*time.Hour), func([]store.EPGChannel, []store.EPGProgramme) error {
		calls++
		return stop
	}); !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("emit failed: %v after %d calls, want its error after one", err, calls)
	}
}

// TestParseEachLimits: a document that breaks off is an error, whatever was
// read; one past a size limit fails with ErrTooLarge, whatever was read – never a guide
// cut off at the limit as if it were whole.
func TestParseEachLimits(t *testing.T) {
	from := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	_, _, _, err := parseAll(strings.NewReader(sample[:strings.Index(sample, "<title>Kurz")]), from, from.Add(48*time.Hour))
	if err == nil {
		t.Fatal("truncated: no error")
	}
	if _, pr, _, err := parseAll(strings.NewReader(sample+"\n\x00\x00<"), from, from.Add(48*time.Hour)); err != nil || len(pr) != 2 {
		t.Fatalf("padding after the end: %d programmes, %v", len(pr), err)
	}
	if _, _, _, err := parseAll(strings.NewReader("not a guide <"), from, from.Add(48*time.Hour)); err == nil {
		t.Fatal("no XMLTV at all: want an error")
	}
	// as downloaded: the limit of fetch
	_, _, _, err = parseAll(&capReader{r: strings.NewReader(sample), left: int64(len(sample)) - 1}, from, from.Add(48*time.Hour))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte past the download limit: %v, want ErrTooLarge", err)
	}
	if _, pr, _, err := parseAll(&capReader{r: strings.NewReader(sample), left: int64(len(sample))}, from, from.Add(48*time.Hour)); err != nil || len(pr) != 2 {
		t.Fatalf("exactly the limit: %d programmes, %v", len(pr), err)
	}
	// packed: the download limit counts the file as sent, the other one what it unpacks to
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	w.Write([]byte(sample + strings.Repeat(" ", 4096)))
	w.Close()
	size := int64(packed.Len())
	if _, _, _, err := parseAll(&capReader{r: bytes.NewReader(packed.Bytes()), left: size - 1}, from, from.Add(48*time.Hour)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("packed, one byte past the download limit: %v, want ErrTooLarge", err)
	}
	old := maxUnpacked
	maxUnpacked = int64(len(sample)) // the padding after it is past the limit
	_, _, _, err = parseAll(bytes.NewReader(packed.Bytes()), from, from.Add(48*time.Hour))
	maxUnpacked = old
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("packed small, unpacked past the limit: %v, want ErrTooLarge", err)
	}
	if _, pr, _, err := parseAll(bytes.NewReader(packed.Bytes()), from, from.Add(48*time.Hour)); err != nil || len(pr) != 2 {
		t.Fatalf("packed, within the limits: %d programmes, %v", len(pr), err)
	}
	if key, _ := Reason(fmt.Errorf("us: %w", ErrTooLarge).Error()); key != "error.epg_too_large" {
		t.Errorf("reason of ErrTooLarge: %s", key)
	}
	if key, _ := Reason(ErrInterrupted.Error()); key != "error.epg_interrupted" {
		t.Errorf("reason of ErrInterrupted: %s", key)
	}
}

func TestReason(t *testing.T) {
	for _, c := range []struct{ msg, key, status string }{
		{ErrNoChannels.Error(), "error.epg_no_channels", ""},
		{downloadFailed + "404 Not Found", "error.epg_http", "404"},
		{`Get "https://guide.example/epg.xml.gz": dial tcp: lookup guide.example: no such host`, "error.epg_unreachable", ""},
		{`Get "https://guide.example/epg.xml.gz": dial tcp 192.0.2.1:443: connect: connection refused`, "error.epg_unreachable", ""},
		{`Get "https://guide.example/epg.xml.gz": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`, "error.epg_timeout", ""},
		{`Get "https://guide.example/epg.xml.gz": tls: failed to verify certificate: x509: certificate has expired`, "error.epg_tls", ""},
		{"XML syntax error on line 3: unexpected EOF", "error.epg_not_xmltv", ""},
		{"gzip: invalid header", "error.epg_not_xmltv", ""},
		{ErrNoProgrammes.Error(), "error.epg_no_programmes", ""},
		{fmt.Errorf("%w: it is not UTF-8", ErrCharset).Error(), "error.epg_charset", ""},
		{"the download broke off: unexpected EOF", "error.epg_broke_off", ""},
		{"something else", "error.epg_failed", ""},
	} {
		key, args := Reason(c.msg)
		if key != c.key {
			t.Errorf("%q: key %s, want %s", c.msg, key, c.key)
		}
		if c.status != "" && (len(args) != 2 || args[0] != "status" || args[1] != c.status) {
			t.Errorf("%q: args %v, want status %s", c.msg, args, c.status)
		}
	}
}

// TestEncodings: a guide in one of the encodings before UTF-8 is read as its
// characters, one that names an encoding but is UTF-8 too; one whose bytes
// are not what it says fails.
func TestEncodings(t *testing.T) {
	const title = "Größe, Çağrı, Ёлка"
	from := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	doc := func(enc, title string) string {
		decl := ""
		if enc != "" {
			decl = ` encoding="` + enc + `"`
		}
		return `<?xml version="1.0"` + decl + `?><tv>` + strings.Repeat("<!-- plain text first -->", 50) +
			`<programme start="20261005180000" stop="20261005190000" channel="a.xx"><title>` + title + `</title></programme></tv>`
	}
	as := func(e encoding.Encoding, s string) string {
		out, err := e.NewEncoder().String(s)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for name, c := range map[string]struct{ in, want string }{
		"utf-8":                            {doc("UTF-8", title), title},
		"nothing named":                    {doc("", title), title},
		"utf-8 with its mark":              {"\uFEFF" + doc("utf-8", title), title},
		"iso-8859-1":                       {as(charmap.ISO8859_1, doc("ISO-8859-1", "Größe é")), "Größe é"},
		"iso-8859-9":                       {as(charmap.ISO8859_9, doc("iso-8859-9", "Çağrı")), "Çağrı"},
		"windows-1251":                     {as(charmap.Windows1251, doc("windows-1251", "Ёлка")), "Ёлка"},
		"utf-16":                           {as(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM), doc("UTF-16", title)), title},
		"names latin-1, is utf-8":          {doc("ISO-8859-1", title), title},
		"a stray byte":                     {doc("UTF-8", "Gr\xf6\xdfe"), "Gr\uFFFD\uFFFDe"},
		"a control character":              {doc("UTF-8", "One\x01Two"), "One Two"},
		"latin-1 that names utf-8":         {doc("UTF-8", strings.Repeat("Gr\xf6\xdfe ", 20)), ""},
		"an encoding nobody knows":         {doc("x-nothing", title), title},
		"utf8mb4":                          {doc("utf8mb4", title), title},
		"utf-8-sig":                        {doc("utf-8-sig", title), title},
		"ANSI":                             {doc("ANSI", title), title},
		"many stray bytes in a big file":   {strings.Replace(doc("UTF-8", "Gr\xf6\xdfe"), "?>", "?><!--"+strings.Repeat(strings.Repeat("x", 2000)+"\xe9", 30)+"-->", 1), "Gr\uFFFD\uFFFDe"},
		"references to control characters": {doc("UTF-8", "One&#x1F;Two&#0;&#31;Three&#xFFFF;&#252;&amp;&#x26;&#;&#x;"), "One Two  Three ü&&&#;&#x;"},
	} {
		// one byte at a time: characters are cut anywhere
		for _, r := range []io.Reader{strings.NewReader(c.in), iotest.OneByteReader(strings.NewReader(c.in))} {
			_, pr, _, err := parseAll(r, from, from.Add(48*time.Hour))
			if c.want == "" {
				if !errors.Is(err, ErrCharset) {
					t.Errorf("%s: %v, want ErrCharset", name, err)
				}
			} else if err != nil || len(pr) != 1 || pr[0].Title != c.want {
				t.Errorf("%s: %+v, %v, want %q", name, pr, err, c.want)
			}
		}
	}
}

// TestTimeZones: the ways guides write a time zone are read as that zone; one
// nobody knows is known=false and counts as UTC.
func TestTimeZones(t *testing.T) {
	utc := func(h, m int) string { return time.Date(2026, 12, 31, h, m, 0, 0, time.UTC).Format("15:04") }
	for text, want := range map[string]string{
		"20261231200000":                  utc(20, 0), // no zone is UTC, says the standard
		"202612312000":                    utc(20, 0),
		"20261231200000 +0200":            utc(18, 0),
		"20261231200000+0200":             utc(18, 0),
		"20261231200000 +02:00":           utc(18, 0),
		"20261231200000 +02":              utc(18, 0),
		"20261231200000 -0330":            utc(23, 30),
		"20261231200000.000 +0100":        utc(19, 0),
		"20261231200000.5":                utc(20, 0),
		"20261231200000 +0000 UTC":        utc(20, 0),
		"20261231200000 +0100 CET":        utc(19, 0),
		"20261231200000 CET":              utc(19, 0),
		"20261231200000 CEST":             utc(18, 0),
		"20261231200000 BST":              utc(19, 0),
		"20261231150000 EST":              utc(20, 0),
		"20261231200000Z":                 utc(20, 0),
		"20261231200000 UTC":              utc(20, 0),
		"20261231200000 UTC+3":            utc(17, 0),
		"20261231200000 UTC +0300":        utc(17, 0),
		"20261231200000 +2":               utc(18, 0),
		"20261231200000 Europe/Berlin":    utc(19, 0),
		"20260731200000 Europe/Berlin":    utc(18, 0),
		"20261231150000 America/New_York": utc(20, 0),
		"20261231200000 Mars/Base":        utc(20, 0) + "?",
		"20261231200000 Local":            utc(20, 0) + "?",
		"20261231200000 ../../etc/passwd": utc(20, 0) + "?",
		"20261231200000 +9900":            utc(20, 0) + "?",
		"20261231200000 +1400":            utc(6, 0),
		"20261231090000 -1200":            utc(21, 0),
		"20261231200000 +1500":            utc(20, 0) + "?", // no such offset
		"20261231200000 +1430":            utc(20, 0) + "?",
		"20261231200000 -1300":            utc(20, 0) + "?",
		"20261231200000 +02x0":            utc(20, 0) + "?",
		"2026-12-31":                      "",
		"":                                "",
	} {
		got := ""
		if clock, loc, err := newZones().time(text); err == nil {
			got = in(clock, loc).Format("15:04")
			if loc == nil {
				got += "?"
			}
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	from := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	prog := func(zone string) string {
		return `<programme start="20261231200000 ` + zone + `" stop="20261231210000 ` + zone + `" channel="a.xx"><title>A</title></programme>`
	}
	for name, c := range map[string]struct {
		guide         string
		n, h          int
		zone, unknown string
	}{
		"numbers":              {prog("+0100"), 1, 19, "", ""},
		"only an unknown zone": {prog("XYZT"), 1, 20, "", "XYZT"}, // UTC, as before zones were read, and the source says so
		"an unknown one last":  {prog("CET") + prog("XYZT"), 2, 19, "CET", "XYZT"},
		"an unknown one first": {prog("XYZT") + prog("+0100"), 2, 20, "", "XYZT"},
		"a name":               {prog("Europe/Berlin"), 1, 19, "Europe/Berlin", ""},
		"a name that is UTC":   {prog("GMT"), 1, 20, "", ""},
		"one bad time":         {prog("+0100") + strings.Replace(prog("+0100"), `start="2026`, `start="x026`, 1), 1, 19, "", ""},
		"an unknown stop":      {strings.Replace(prog("+0100"), "210000 +0100", "210000 XYZT", 1), 1, 19, "", "XYZT"},
		"an unknown start":     {strings.Replace(prog("+0100"), "200000 +0100", "200000 XYZT", 1), 1, 20, "", "XYZT"},
	} {
		var ps []store.EPGProgramme
		read, err := ParseEach(strings.NewReader("<tv>"+c.guide+"</tv>"), from, from.Add(48*time.Hour),
			func(_ []store.EPGChannel, p []store.EPGProgramme) error { ps = append(ps, p...); return nil })
		if err != nil || read.Damage != nil || len(ps) != c.n || read.Zone != c.zone || read.Unknown != c.unknown {
			t.Errorf("%s: %d programmes, %+v, %v", name, len(ps), read, err)
		} else if ps[0].Start.Hour() != c.h || ps[0].Stop.Sub(ps[0].Start) != time.Hour {
			t.Errorf("%s: %v to %v", name, ps[0].Start, ps[0].Stop)
		}
	}
	// a stop in an unknown zone that makes no sense with the start's
	for stop, want := range map[string]time.Duration{"20261231190000 XYZT": 30 * time.Minute, "20270104210000 XYZT": 30 * time.Minute, "20270101010000 XYZT": 5 * time.Hour} {
		if a, b, _, err := newZones().span("20261231200000 +0100", stop); err != nil || b.Sub(a) != want {
			t.Errorf("until %s: %v, want %v (%v)", stop, b.Sub(a), want, err)
		}
	}
}

// What a guide says about an episode: its number in both forms, and whether
// it is new or a repeat.
func TestProgrammeEpisode(t *testing.T) {
	for doc, want := range map[string][3]int{
		`<episode-num system="xmltv_ns">1.4.0/1</episode-num>`:                    {2, 5, 0},
		`<episode-num system="xmltv_ns"> 0 . 11/24 . </episode-num><new/>`:        {1, 12, store.EPGNew},
		`<episode-num system="xmltv_ns">.7.</episode-num>`:                        {0, 8, 0},
		`<episode-num system="onscreen">S03 E09</episode-num><previously-shown/>`: {3, 9, store.EPGRepeat},
		`<episode-num system="onscreen">Season 2, Episode 14</episode-num>`:       {2, 14, 0},
		`<episode-num system="dd_progid">EP012345.0007</episode-num><premiere/>`:  {0, 0, store.EPGNew},
		`<previously-shown start="20260101000000"/><new/>`:                        {0, 0, store.EPGRepeat},
		``: {0, 0, 0},
	} {
		var p xProgramme
		if err := xml.Unmarshal([]byte(`<programme>`+doc+`</programme>`), &p); err != nil {
			t.Fatal(err)
		}
		s, e := p.episode()
		if got := [3]int{s, e, p.shown()}; got != want {
			t.Errorf("%s: %v, want %v", doc, got, want)
		}
	}
}
