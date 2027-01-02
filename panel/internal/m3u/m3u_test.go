package m3u

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

func TestParseM3U(t *testing.T) {
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1 tvg-id="demo1.de" tvg-name="DE: Demo One" tvg-logo="http://x/l.png" group-title="DE | ALLGEMEIN",DE: Demo One HD`,
		"https://example.com/u/p/1",
		`#EXTINF:-1 tvg-name="Name, with comma" group-title="US | NEWS, MORE",Name, with comma`,
		"#EXTGRP:ignored",
		"https://example.com/u/p/2",
		`#EXTINF:-1 group-title="DE | Filme",Ein Film`,
		"https://example.com/movie/u/p/3.mkv",
		`#EXTINF:-1,No Group`,
		"https://example.com/u/p/4",
	}, "\r\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Entries
	want := []store.ImportEntry{
		{Name: "DE: Demo One HD", Group: "DE | ALLGEMEIN", Type: "live", Logo: "http://x/l.png", TvgID: "demo1.de", URL: "https://example.com/u/p/1"},
		{Name: "Name, with comma", Group: "US | NEWS, MORE", Type: "live", URL: "https://example.com/u/p/2"},
		{Name: "Ein Film", Group: "DE | Filme", Type: "vod", URL: "https://example.com/movie/u/p/3.mkv"},
		{Name: "No Group", Group: "Uncategorized", Type: "live", URL: "https://example.com/u/p/4"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d:\n got  %+v\n want %+v", i, got[i], want[i])
		}
	}
	if p := PrefixOf("DE | SKY SPORTS"); p != "DE" {
		t.Errorf("prefixOf = %q", p)
	}
}

func TestParseTvgType(t *testing.T) {
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1 tvg-type="series" group-title="Diziler",Bir Dizi S01 E01`,
		"https://example.com/u/p/10.mp4",
		`#EXTINF:-1 tvg-type="movie" group-title="Filmler",Ein Film (2020)`,
		"https://example.com/u/p/11.mkv",
		`#EXTINF:-1 tvg-type="live" group-title="News",News HD`,
		"https://example.com/u/p/12",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range res.Entries {
		got = append(got, e.Type+"/"+e.Kind)
	}
	if want := []string{"vod/series", "vod/movie", "live/"}; !slices.Equal(got, want) {
		t.Errorf("types %v, want %v", got, want)
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"DE: Demo One HD":       "de-demo-one-hd",
		"TR: Demo Dizi Türkçe":  "tr-demo-dizi-turkce",
		"Straße & Söhne +1":     "strasse-and-sohne-plus-1",
		"!!!":                   "channel",
		"  US | News (Backup) ": "us-news-backup",
	}
	for in, want := range cases {
		if got := store.Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseRejectsSchemes(t *testing.T) {
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1,Local file`,
		"file:///etc/passwd",
		`#EXTINF:-1,Pipe`,
		"pipe:0",
		`#EXTINF:-1,No host`,
		"http:///x",
		`#EXTINF:-1,RTMP`,
		"rtmp://example.com/live/1",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Entries; len(got) != 1 || got[0].URL != "rtmp://example.com/live/1" {
		t.Fatalf("got %+v", got)
	}
	if res.Rejected != 3 {
		t.Errorf("rejected %d, want 3", res.Rejected)
	}
}

// A name with control characters cannot add lines to a playlist.
func TestParseStripsControlCharacters(t *testing.T) {
	in := "#EXTM3U\n#EXTINF:-1 tvg-id=\"x\" group-title=\"News\",Ch\rA #EXTINF:-1,Evil\nhttp://a.example/1.ts\n"
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Entries
	if len(got) != 1 {
		t.Fatalf("entries %d, want 1: %+v", len(got), got)
	}
	if strings.ContainsAny(got[0].Name, "\r\n ") || !strings.HasPrefix(got[0].Name, "ChA") {
		t.Fatalf("name %q", got[0].Name)
	}
}

// endless is a playlist that never ends: an entry, then a long comment line, again and again.
type endless struct{ off int }

var endlessEntry = "#EXTINF:-1 group-title=\"G\",Channel\nhttp://a.example/1.ts\n#" + strings.Repeat("x", 64<<10) + "\n"

func (e *endless) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		k := copy(p[n:], endlessEntry[e.off:])
		n += k
		e.off = (e.off + k) % len(endlessEntry)
	}
	return n, nil
}

// A playlist over the limit fails as a whole – nothing is imported cut short.
func TestParseTooLarge(t *testing.T) {
	r := io.MultiReader(strings.NewReader("#EXTM3U\n"), io.LimitReader(&endless{}, MaxPlaylistBytes+1))
	res, err := Parse(r)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err %v, want ErrTooLarge", err)
	}
	if len(res.Entries) != 0 {
		t.Fatalf("%d entries returned with the error", len(res.Entries))
	}
	// exactly at the limit is fine
	body := "#EXTM3U\n#EXTINF:-1,A\nhttp://a.example/1.ts\n"
	pad := strings.Repeat("#", MaxPlaylistBytes-len(body)-1) + "\n"
	res, err = Parse(strings.NewReader(body + pad))
	if err != nil || len(res.Entries) != 1 {
		t.Fatalf("at the limit: %d entries, %v", len(res.Entries), err)
	}
}

// Fetch refuses a download over the limit (Content-Length) with a clear error
// and gives a big list the client's full time.
func TestFetch(t *testing.T) {
	webhooks.AllowPrivateSources = true // the test server is on loopback
	defer func() { webhooks.AllowPrivateSources = false }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			w.Header().Set("Content-Length", fmt.Sprint(MaxPlaylistBytes+1))
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:-1,A\nhttp://a.example/1.ts\n")
	}))
	defer srv.Close()
	if fetchTimeout < 10*time.Minute {
		t.Errorf("fetch timeout %v: big provider lists need minutes", fetchTimeout)
	}
	ctx := context.Background()
	if _, err := Fetch(ctx, srv.URL+"/big", FetchOptions{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big: err %v, want ErrTooLarge", err)
	}
	res, err := Fetch(ctx, srv.URL+"/list.m3u", FetchOptions{})
	if err != nil || len(res.Entries) != 1 {
		t.Errorf("list: %+v %v", res, err)
	}
}

// A line over 1 MB is skipped and counted; the rest of the playlist stays.
func TestParseLongLine(t *testing.T) {
	long := strings.Repeat("x", maxLineBytes+10)
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1,Before`,
		"http://a.example/1.ts",
		`#EXTINF:-1 tvg-logo="` + long + `",Huge`,
		"http://a.example/2.ts",
		`#EXTINF:-1,Long URL`,
		"http://a.example/" + long,
		`#EXTINF:-1,After`,
		"http://a.example/4.ts",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if res.LongLines != 2 {
		t.Errorf("long lines %d, want 2", res.LongLines)
	}
	var names []string
	for _, e := range res.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "Before,After" {
		t.Errorf("entries %v", names)
	}
	// a long last line without a line end
	res, err = Parse(strings.NewReader("#EXTINF:-1,A\nhttp://a.example/1.ts\n" + long))
	if err != nil || len(res.Entries) != 1 || res.LongLines != 1 {
		t.Errorf("trailing long line: %+v %v", res, err)
	}
	// a line just under the limit is kept
	ok := strings.Repeat("y", maxLineBytes-40)
	res, err = Parse(strings.NewReader("#EXTINF:-1,A\nhttp://a.example/" + ok + "\n"))
	if err != nil || len(res.Entries) != 1 || res.LongLines != 0 {
		t.Errorf("line under the limit: %d entries, %d long, %v", len(res.Entries), res.LongLines, err)
	}
}

// A long name is cut on a character boundary.
func TestParseNameRuneBoundary(t *testing.T) {
	name := strings.Repeat("a", 199) + "ü" + strings.Repeat("ş", 20) // "ü" spans bytes 199-200
	res, err := Parse(strings.NewReader("#EXTINF:-1," + name + "\nhttp://a.example/1.ts\n"))
	if err != nil || len(res.Entries) != 1 {
		t.Fatal(res, err)
	}
	got := res.Entries[0].Name
	if !utf8.ValidString(got) || len(got) > maxNameBytes {
		t.Fatalf("name %q (%d bytes)", got, len(got))
	}
	if got != strings.Repeat("a", 199) {
		t.Errorf("name %q", got)
	}
}

// Per-channel request headers are kept on the entry, the URL suffix removed.
func TestParseHeaders(t *testing.T) {
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1 group-title="A",VLC options`,
		"#EXTVLCOPT:http-user-agent=Mozilla/5.0 (X11; Linux)",
		"#EXTVLCOPT:http-referrer=https://ref.example/",
		"http://a.example/1.ts",
		`#EXTINF:-1 group-title="A",Pipe suffix`,
		"http://a.example/2.m3u8|User-Agent=Agent%2F2&Referer=https%3A%2F%2Fr2.example%2F",
		"#KODIPROP:inputstream.adaptive.stream_headers=User-Agent=Kodi%2F3",
		`#EXTINF:-1 group-title="A",Kodi before EXTINF`,
		"http://a.example/3.ts",
		`#EXTINF:-1 group-title="A",EXTHTTP`,
		`#EXTHTTP:{"User-Agent":"Http/4","Referer":"https://r4.example/"}`,
		"http://a.example/4.ts",
		`#EXTINF:-1 group-title="A",Plain`,
		"http://a.example/5.ts",
		`#EXTINF:-1 group-title="A",EXTHTTP CRLF`,
		`#EXTHTTP:{"User-Agent":"a\r\nX-Evil: 1","Referer":"https://r6.example/"}`,
		"http://a.example/6.ts",
		`#EXTINF:-1 group-title="A",Pipe CRLF`,
		"http://a.example/7.ts|User-Agent=Agent%2F7&Referer=http%3A%2F%2Fr%0D%0AX-Evil%3A1",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ url, ua, ref string }{
		{"http://a.example/1.ts", "Mozilla/5.0 (X11; Linux)", "https://ref.example/"},
		{"http://a.example/2.m3u8", "Agent/2", "https://r2.example/"},
		{"http://a.example/3.ts", "Kodi/3", ""},
		{"http://a.example/4.ts", "Http/4", "https://r4.example/"},
		{"http://a.example/5.ts", "", ""},                    // headers never carry over to the next entry
		{"http://a.example/6.ts", "", "https://r6.example/"}, // control characters: value dropped
		{"http://a.example/7.ts", "Agent/7", ""},
	}
	if len(res.Entries) != len(want) {
		t.Fatalf("%d entries: %+v", len(res.Entries), res.Entries)
	}
	for i, w := range want {
		e := res.Entries[i]
		if e.URL != w.url || e.UserAgent != w.ua || e.Referer != w.ref {
			t.Errorf("entry %d: url %q ua %q referer %q, want %+v", i, e.URL, e.UserAgent, e.Referer, w)
		}
	}
}

// A full customer playlist: 20,000 entries, ~80 MB, live / movie / series,
// #EXTVLCOPT headers and a few lines over 1 MB. Every entry of the file is
// either imported or counted.
func TestParseLargePlaylist(t *testing.T) {
	if testing.Short() {
		t.Skip("80 MB playlist")
	}
	const total, longEvery = 20000, 5000
	pad := strings.Repeat("p", 3900) // ~4 KB per entry
	long := strings.Repeat("l", maxLineBytes+1)
	var b strings.Builder
	b.WriteString("#EXTM3U x-tvg-url=\"http://epg.example/x.xml\"\n")
	wantLive, wantVOD, wantUA, wantLong := 0, 0, 0, 0
	for i := range total {
		path := "live/u/p"
		switch i % 3 {
		case 1:
			path = "movie/u/p"
		case 2:
			path = "series/u/p"
		}
		logo := "http://logo.example/" + pad
		if i%longEvery == longEvery-1 {
			logo = long // this entry is left out and counted
			wantLong++
		}
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-id=\"c%d\" tvg-name=\"Channel %d\" tvg-logo=\"%s\" group-title=\"Group %d\",Channel %d\n", i, i, logo, i%50, i)
		if i%10 == 0 {
			fmt.Fprintf(&b, "#EXTVLCOPT:http-user-agent=Agent/%d\n", i)
		}
		fmt.Fprintf(&b, "http://src.example/%s/%d.ts\n", path, i)
		if logo == long {
			continue
		}
		if i%3 == 0 {
			wantLive++
		} else {
			wantVOD++
		}
		if i%10 == 0 {
			wantUA++
		}
	}
	if b.Len() < 80<<20 {
		t.Fatalf("playlist only %d MB", b.Len()>>20)
	}
	res, err := Parse(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	live, vod, ua := 0, 0, 0
	for _, e := range res.Entries {
		if e.Type == "live" {
			live++
		} else {
			vod++
		}
		if e.UserAgent != "" {
			ua++
		}
	}
	if len(res.Entries)+res.LongLines+res.Rejected != total {
		t.Errorf("entries %d + long lines %d + rejected %d != %d", len(res.Entries), res.LongLines, res.Rejected, total)
	}
	if res.LongLines != wantLong || live != wantLive || vod != wantVOD || ua != wantUA {
		t.Errorf("long %d/%d live %d/%d vod %d/%d user agents %d/%d", res.LongLines, wantLong, live, wantLive, vod, wantVOD, ua, wantUA)
	}
}

// TestParseCatchupAndGuides: catch-up days, guide offset, channel number and
// the header's guide URLs are kept; nonsense values are dropped.
func TestParseCatchupAndGuides(t *testing.T) {
	pl := `#EXTM3U x-tvg-url="http://epg.example/a.xml, https://epg.example/b.xml.gz,file:///etc/passwd" url-tvg="http://epg.example/a.xml"
#EXTINF:-1 tvg-id="one" catchup="default" catchup-days="7" tvg-shift="-1.5" tvg-chno="12" group-title="G",One
http://s.example/1.ts
#EXTINF:-1 timeshift="3" tvg-rec="5" tvg-shift="+2" group-title="G",Two
http://s.example/2.ts
#EXTINF:-1 catchup-days="9999" tvg-shift="48" tvg-chno="-4" group-title="G",Three
http://s.example/3.ts
#EXTINF:-1 catchup-days="x" tvg-shift="NaN" tvg-chno="7a" group-title="G",Four
http://s.example/4.ts
`
	res, err := Parse(strings.NewReader(pl))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(res.EPGURLs, " "); got != "http://epg.example/a.xml https://epg.example/b.xml.gz" {
		t.Errorf("guides %q", got)
	}
	want := []struct{ days, shift, chno int }{{7, -90, 12}, {5, 120, 0}, {maxCatchupDays, 0, 0}, {0, 0, 0}}
	if len(res.Entries) != len(want) {
		t.Fatalf("%d entries", len(res.Entries))
	}
	for i, w := range want {
		e := res.Entries[i]
		if e.CatchupDays != w.days || e.EPGShift != w.shift || e.ChNo != w.chno {
			t.Errorf("%s: days %d shift %d chno %d, want %+v", e.Name, e.CatchupDays, e.EPGShift, e.ChNo, w)
		}
	}
}

// A playlist in Windows-1252 (or ISO-8859-1) keeps its accents; what is UTF-8
// in it stays, and a URL keeps the byte its server knows.
func TestParseWindows1252(t *testing.T) {
	res, err := Parse(strings.NewReader("#EXTM3U\r\n#EXTINF:-1 tvg-logo=\"http://a.example/\xe9.png\" group-title=\"Fran\xe7ais\",Caf\xe9 T\xe9l\xe9 \x80\r\nhttp://a.example/caf\xe9/1.ts\r\n" +
		"#EXTINF:-1 group-title=\"Русские\",Кино \xe9\nhttp://a.example/2.ts\n"))
	if err != nil || len(res.Entries) != 2 {
		t.Fatal(res, err)
	}
	if e := res.Entries[0]; e.Name != "Café Télé €" || e.Group != "Français" || e.URL != "http://a.example/caf%E9/1.ts" {
		t.Errorf("%+v", e)
	}
	if e := res.Entries[1]; e.Name != "Кино é" || e.Group != "Русские" {
		t.Errorf("%+v", e)
	}
}

// Lists of other tools: the group in a line of its own, values in single
// quotes, films known by their file's ending only.
func TestParseOtherLists(t *testing.T) {
	in := strings.Join([]string{
		`#EXTM3U x-tvg-url='http://guide.example.com/a.xml'`,
		`#EXTINF:-1,One`, `#EXTGRP:News`, "https://example.com/u/p/1",
		`#EXTGRP:Sports`, `#EXTINF:-1,Two`, "https://example.com/u/p/2",
		`#EXTINF:-1,Three`, "https://example.com/u/p/3", // the group was the entry's before
		`#EXTINF:-1 group-title="Own",Four`, `#EXTGRP:Other`, "https://example.com/u/p/4",
		`#EXTINF:-1 tvg-id='five.de' group-title='Children's, all',Five's, the name`, "https://example.com/u/p/5.ts",
		`#EXTINF:-1 tvg-logo=',Six`, "https://example.com/u/p/6.m3u8",
		`#EXTINF:-1 group-title="Films",Seven (2020)`, "https://example.com/files/seven.MKV?token=a",
		`#EXTINF:-1 tvg-type="live" group-title="Films",Eight`, "https://example.com/files/eight.mp4",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range res.Entries {
		got = append(got, e.Name+"/"+e.Group+"/"+e.Type+"/"+e.TvgID)
	}
	want := []string{"One/News/live/", "Two/Sports/live/", "Three/Uncategorized/live/", "Four/Own/live/",
		"Five's, the name/Children's, all/live/five.de", "Six/Uncategorized/live/", "Seven (2020)/Films/vod/", "Eight/Films/live/"}
	if !slices.Equal(got, want) {
		t.Errorf("\n got  %q\n want %q", got, want)
	}
	if !slices.Equal(res.EPGURLs, []string{"http://guide.example.com/a.xml"}) {
		t.Errorf("guides %q", res.EPGURLs)
	}
}

// A playlist marks radio stations with radio="true" or tvg-type="radio".
func TestParseRadio(t *testing.T) {
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1 radio="true" group-title="Radio",Station One`,
		"https://example.com/one.mp3",
		`#EXTINF:-1 tvg-type="radio" group-title="Radio",Station Two`,
		"https://example.com/two",
		`#EXTINF:-1 radio="false" group-title="News",News HD`,
		"https://example.com/u/p/12",
		`#EXTINF:-1 group-title="Clips",A clip`,
		"https://example.com/clip.mp4",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range res.Entries {
		got = append(got, e.Type+"/"+strconv.FormatBool(e.Radio))
	}
	if want := []string{"live/true", "live/true", "live/false", "vod/false"}; !slices.Equal(got, want) {
		t.Errorf("entries %v, want %v", got, want)
	}
}

// A DASH address stays as it is, and is a channel (the stream servers read
// the manifest; what comes with it for a player's key handling is left out).
func TestParseKeepsDASH(t *testing.T) {
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1 tvg-id="one" group-title="News",Channel One`,
		"#KODIPROP:inputstream.adaptive.manifest_type=mpd",
		"https://source.example/live/one/manifest.mpd?token=abc",
		`#EXTINF:-1,Channel Two`,
		"http://source.example/two/Manifest.MPD",
	}, "\n")
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Entries
	if len(got) != 2 || res.Rejected != 0 || got[0].URL != "https://source.example/live/one/manifest.mpd?token=abc" || got[0].Type != "live" ||
		got[1].URL != "http://source.example/two/Manifest.MPD" || got[1].Type != "live" {
		t.Fatalf("got %+v", got)
	}
}
