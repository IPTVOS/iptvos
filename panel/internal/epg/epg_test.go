package epg

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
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
	err := ParseEach(r, from, to, func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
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
	err = ParseEach(fh, time.Now().Add(-24*time.Hour), time.Now().Add(8*24*time.Hour), func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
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
	err := ParseEach(strings.NewReader(x.String()), from, from.Add(30*24*time.Hour), func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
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
	if err := ParseEach(strings.NewReader(x.String()), from, from.Add(30*24*time.Hour), func([]store.EPGChannel, []store.EPGProgramme) error {
		calls++
		return stop
	}); !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("emit failed: %v after %d calls, want its error after one", err, calls)
	}
}

// TestParseEachLimits: a document that breaks off keeps what was read; one
// past a size limit fails with ErrTooLarge, whatever was read – never a guide
// cut off at the limit as if it were whole.
func TestParseEachLimits(t *testing.T) {
	from := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	ch, pr, _, err := parseAll(strings.NewReader(sample[:strings.Index(sample, "<title>Kurz")]), from, from.Add(48*time.Hour))
	if err != nil || len(ch) != 1 || len(pr) != 1 {
		t.Fatalf("truncated: %d channels, %d programmes, %v, want what was read", len(ch), len(pr), err)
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
