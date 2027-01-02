package ingest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
	"golang.org/x/text/encoding/charmap"
)

func TestSubtitleVTT(t *testing.T) {
	srt := "1\r\n00:00:01,000 --> 00:00:02,500\r\n<i>Hello</i> <font color=\"red\">you</font> <script>alert(1)</script>\r\n\r\n2\r\n00:00:03,000 --> 00:00:04,000\r\n{\\an8}a < b & c\r\n"
	b, err := SubtitleVTT([]byte(srt), "eng")
	if err != nil {
		t.Fatal(err)
	}
	want := "WEBVTT\n\n00:00:01.000 --> 00:00:02.500\n<i>Hello</i> you &lt;script&gt;alert(1)&lt;/script&gt;\n\n00:00:03.000 --> 00:00:04.000\na &lt; b &amp; c\n"
	if string(b) != want {
		t.Fatalf("%q", b)
	}
	// cleaning what is clean changes nothing
	if again, err := SubtitleVTT(b, "eng"); err != nil || string(again) != want {
		t.Fatalf("%q %v", again, err)
	}

	vtt := "WEBVTT - a title\nX-TIMESTAMP-MAP=MPEGTS:900000,LOCAL:00:00:00.000\n\nSTYLE\n::cue { background-image: url(https://example.invalid/x) }\n\nNOTE\n00:00:09.000 is not a cue\n\n" +
		"intro\n00:01.000 --> 00:02.000 line:0 position:10%\n<v Ann>Hi <00:01.500><c.big>there</c></v>\n<img src=x onerror=alert(1)>\n\nREGION\nid:r\n\n00:00:05.000 --> 00:00:06.000\n<b>Two</b>\n"
	b, err = SubtitleVTT([]byte(vtt), "")
	if err != nil {
		t.Fatal(err)
	}
	want = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHi there\n&lt;img src=x onerror=alert(1)&gt;\n\n00:00:05.000 --> 00:00:06.000\n<b>Two</b>\n"
	if string(b) != want {
		t.Fatalf("%q", b)
	}

	// an older Turkish file
	tr, _ := charmap.Windows1254.NewEncoder().Bytes([]byte("1\n00:00:01,000 --> 00:00:02,000\nŞimdi değil\n"))
	if b, err = SubtitleVTT(tr, "tur"); err != nil || !strings.Contains(string(b), "Şimdi değil") {
		t.Fatalf("%q %v", b, err)
	}

	for name, in := range map[string]string{
		"a ZIP archive":   "PK\x03\x04\x14\x00",
		"a RAR archive":   "Rar!\x1a\x07",
		"a gzip archive":  "\x1f\x8b\x08",
		"an HTML page":    "<!doctype html><html><body>sign in</body></html>",
		"an ASS/SSA file": "\ufeff[Script Info]\nTitle: x\n",
		"not a text file": "1\n00:00:01,000 --> 00:00:02,000\nx\x00y\n",
		"no subtitles":    "just a text\nwithout times\n",
		"more than 1 MB":  strings.Repeat("x", MaxSubtitleBytes+1),
	} {
		if _, err := SubtitleVTT([]byte(in), "eng"); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRelistSubs(t *testing.T) {
	master := "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"ger\",LANGUAGE=\"ger\",DEFAULT=NO,AUTOSELECT=YES,URI=\"sub0.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1000,RESOLUTION=1920x1080,SUBTITLES=\"subs\"\nindex.m3u8\n#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=10,URI=\"trick/index.m3u8\"\n"
	got := string(relistSubs([]byte(master), []subRendition{{playlist: "sub0.m3u8", lang: "ger"}, {playlist: "sub-a-abcdef12-eng.m3u8", lang: "eng", n: 1}}))
	want := strings.Replace(master, "#EXT-X-STREAM-INF", "#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"eng\",LANGUAGE=\"eng\",DEFAULT=NO,AUTOSELECT=YES,URI=\"sub-a-abcdef12-eng.m3u8\"\n#EXT-X-STREAM-INF", 1)
	if got != want {
		t.Fatalf("%s", got)
	}
	none := string(relistSubs([]byte(got), nil))
	if strings.Contains(none, "SUBTITLES") || !strings.Contains(none, "RESOLUTION=1920x1080\nindex.m3u8\n#EXT-X-IMAGE-STREAM-INF") {
		t.Fatalf("%s", none)
	}
	if back := string(relistSubs([]byte(none), []subRendition{{playlist: "sub0.m3u8", lang: "ger"}})); back != master {
		t.Fatalf("%s", back)
	}
}

// TestSetAdded: a ready file takes subtitles later and loses them again;
// its own stay, and a restart knows them.
func TestSetAdded(t *testing.T) {
	dir := t.TempDir()
	state, lib := filepath.Join(dir, "state"), filepath.Join(dir, "lib")
	p := open(t, state, lib, &fakeMedia{})
	src := filepath.Join(dir, "film.mkv")
	write(t, src, []byte("film"))
	j, _, err := p.Add(src, KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	j = waitStage(t, p, j.ID, StageReady)
	ctx := context.Background()
	vtt := []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHi\n")
	if err := p.SetAdded(ctx, "nope", "abcdef12", nil); err != ErrNotReady {
		t.Fatal(err)
	}
	if err := p.SetAdded(ctx, j.ID, "abcdef12", []Added{{Key: "../x", VTT: vtt}}); err == nil {
		t.Fatal("a key that is no key")
	}
	if err := p.SetAdded(ctx, j.ID, "abcdef12", []Added{{Key: "0011223344556677", Language: "eng", VTT: vtt}, {Key: "8899aabbccddeeff", Language: "x/y", Forced: true, VTT: vtt}}); err != nil {
		t.Fatal(err)
	}
	j, _ = p.Job(j.ID)
	if n := len(j.Output.Subtitles); n != 2 || j.Output.SubsRev != "abcdef12" || j.Output.Subtitles[0].File != "subs/a-0011223344556677-eng.vtt" ||
		j.Output.Subtitles[1].File != "subs/a-8899aabbccddeeff-und.vtt" || !j.Output.Subtitles[1].Forced {
		t.Fatalf("%+v", j.Output)
	}
	first := filepath.Join(lib, j.ID, "subs", "a-0011223344556677-eng.vtt")
	if b, err := os.ReadFile(first); err != nil || string(b) != string(vtt) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(lib, j.ID, "meta.json")); !strings.Contains(string(b), "a-8899aabbccddeeff-und.vtt") {
		t.Fatalf("%s", b)
	}
	p.Close()
	p = open(t, state, lib, &fakeMedia{})
	defer p.Close()
	if j, _ = p.Job(j.ID); len(j.Output.Subtitles) != 2 || j.Output.SubsRev != "abcdef12" {
		t.Fatalf("after a restart: %+v", j.Output)
	}
	if err := p.SetAdded(ctx, j.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	if j, _ = p.Job(j.ID); len(j.Output.Subtitles) != 0 || j.Output.SubsRev != "" {
		t.Fatalf("%+v", j.Output)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("the file stayed")
	}
}

// TestFFmpegResub: a film with a subtitle of its own gets one later, in its
// HLS too, and gives it back; vod.mp4 and the segments are not touched.
func TestFFmpegResub(t *testing.T) {
	r := ffxtest.Runner(t)
	dir := t.TempDir()
	srt := filepath.Join(dir, "sub.srt")
	write(t, srt, []byte("1\n00:00:01,000 --> 00:00:02,000\nBonjour\n"))
	src := filepath.Join(dir, "in", "f.mkv")
	os.MkdirAll(filepath.Dir(src), 0o750)
	if err := r.FFmpegRun(context.Background(), "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3", "-i", ffx.FileArg(srt),
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-c:s", "srt", "-metadata:s:s:0", "language=fra", ffx.FileArg(src)); err != nil {
		t.Fatal(err)
	}
	m := &FFmedia{R: r, Make: Derivatives{HLS: true, Subtitles: true}}
	p, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib")}, m, ffx.NewSlots(1, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Close()
	j, _, err := p.Add(src, KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	j = waitStage(t, p, j.ID, StageReady)
	out := j.Output.Dir
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
		return string(b)
	}
	before, seg := read("hls/master.m3u8"), read("hls/seg00000.ts")
	mp4, _ := os.Stat(filepath.Join(out, "vod.mp4"))
	vtt, err := SubtitleVTT([]byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), "eng")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetAdded(context.Background(), j.ID, "00112233", []Added{{Key: "aabbccdd", Language: "eng", VTT: vtt}}); err != nil {
		t.Fatal(err)
	}
	master := read("hls/master.m3u8")
	if !strings.Contains(master, `LANGUAGE="fra",DEFAULT=NO,AUTOSELECT=YES,URI="sub0.m3u8"`) || !strings.Contains(master, `LANGUAGE="eng",DEFAULT=NO,AUTOSELECT=YES,URI="sub-a-aabbccdd-eng.m3u8"`) {
		t.Fatalf("%s", master)
	}
	if pl := read("hls/sub-a-aabbccdd-eng.m3u8"); !strings.Contains(pl, "sub-a-aabbccdd-eng.vtt") {
		t.Fatalf("%s", pl)
	}
	if seg0, added := read("hls/sub0.vtt"), read("hls/sub-a-aabbccdd-eng.vtt"); !strings.Contains(added, "Hello") ||
		strings.SplitN(seg0, "\n", 3)[1] != strings.SplitN(added, "\n", 3)[1] || !strings.HasPrefix(strings.SplitN(added, "\n", 3)[1], "X-TIMESTAMP-MAP=") {
		t.Fatalf("%q\n%q", seg0, added)
	}
	if now, _ := os.Stat(filepath.Join(out, "vod.mp4")); !now.ModTime().Equal(mp4.ModTime()) || read("hls/seg00000.ts") != seg {
		t.Fatal("the film was touched")
	}
	if err := p.SetAdded(context.Background(), j.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	if read("hls/master.m3u8") != before || read("hls/sub-a-aabbccdd-eng.m3u8") != "" || read("subs/a-aabbccdd-eng.vtt") != "" {
		t.Fatalf("%s", read("hls/master.m3u8"))
	}
}

// strictMaster checks a master playlist's subtitle renditions the way a
// strict player reads them (RFC 8216 4.3.4.1 and 4.3.4.1.1, and that a
// player which picks by language finds one answer): in a group every NAME
// once, every URI once, at most one DEFAULT, DEFAULT only with AUTOSELECT,
// FORCED only YES or absent, per language and kind one rendition to pick by
// itself, and the variant names a group that is there (and none when there is
// none).
func strictMaster(t *testing.T, pl string) {
	t.Helper()
	attr := regexp.MustCompile(`([A-Z-]+)=("[^"]*"|[^,]*)`)
	names, uris, picks, groups, defaults := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]int{}
	for l := range strings.SplitSeq(pl, "\n") {
		a := map[string]string{}
		_, rest, _ := strings.Cut(l, ":")
		for _, m := range attr.FindAllStringSubmatch(rest, -1) {
			a[m[1]] = strings.Trim(m[2], `"`)
		}
		switch {
		case strings.HasPrefix(l, "#EXT-X-MEDIA:"):
			g := a["GROUP-ID"]
			if a["TYPE"] != "SUBTITLES" || g == "" || a["NAME"] == "" || a["URI"] == "" {
				t.Errorf("a rendition lacks TYPE, GROUP-ID, NAME or URI: %s", l)
			}
			if names[g+"\x00"+a["NAME"]] {
				t.Errorf("NAME %q twice in group %q", a["NAME"], g)
			}
			if uris[a["URI"]] {
				t.Errorf("URI %q twice", a["URI"])
			}
			names[g+"\x00"+a["NAME"]], uris[a["URI"]], groups[g] = true, true, true
			if a["LANGUAGE"] == "und" || (a["LANGUAGE"] != "" && !regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]+)*$`).MatchString(a["LANGUAGE"])) {
				t.Errorf("LANGUAGE %q", a["LANGUAGE"])
			}
			for _, k := range []string{"DEFAULT", "AUTOSELECT"} {
				if a[k] != "YES" && a[k] != "NO" {
					t.Errorf("%s=%q: %s", k, a[k], l)
				}
			}
			if f, ok := a["FORCED"]; ok && f != "YES" {
				t.Errorf("FORCED=%q", f)
			}
			if a["DEFAULT"] == "YES" {
				if defaults[g]++; defaults[g] > 1 || a["AUTOSELECT"] != "YES" {
					t.Errorf("DEFAULT: %s", l)
				}
			}
			if k := g + "\x00" + a["LANGUAGE"] + "\x00" + a["FORCED"]; a["AUTOSELECT"] == "YES" && a["LANGUAGE"] != "" {
				if picks[k] {
					t.Errorf("two renditions of %q (forced %q) to pick by itself", a["LANGUAGE"], a["FORCED"])
				}
				picks[k] = true
			}
		case strings.HasPrefix(l, "#EXT-X-STREAM-INF:"):
			if g, ok := a["SUBTITLES"]; ok != (len(groups) > 0) || (ok && !groups[g]) {
				t.Errorf("the variant's SUBTITLES=%q, groups %v", g, groups)
			}
		}
	}
}

// TestMasterStrict: the file's own subtitles and added ones of the same
// languages, whole and forced, make a master playlist a strict player takes.
func TestMasterStrict(t *testing.T) {
	const master = "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-STREAM-INF:BANDWIDTH=1000,RESOLUTION=1920x1080\nindex.m3u8\n"
	subs := []subRendition{
		{playlist: "sub0.m3u8", lang: "eng"}, {playlist: "sub1.m3u8", lang: "eng", n: 1, forced: true}, // the file's own
		{playlist: "sub2.m3u8", lang: "und", n: 2}, {playlist: "sub3.m3u8", lang: "", n: 3},
		{playlist: "sub-a-0011223344556677-eng.m3u8", lang: "eng", n: 4}, // added: English again, whole and forced
		{playlist: "sub-a-8899aabbccddeeff-eng.m3u8", lang: "eng", n: 5, forced: true},
		{playlist: "sub-a-0011223344556678-ger.m3u8", lang: "ger", n: 6}, {playlist: "sub-a-0011223344556679-und.m3u8", lang: "und", n: 7},
	}
	pl := string(relistSubs([]byte(master), subs))
	strictMaster(t, pl)
	if n := strings.Count(pl, "#EXT-X-MEDIA:"); n != len(subs) {
		t.Fatalf("%d renditions:\n%s", n, pl)
	}
	for _, want := range []string{`NAME="eng",LANGUAGE="eng",DEFAULT=NO,AUTOSELECT=YES,URI="sub0.m3u8"`, `NAME="eng 2",LANGUAGE="eng",DEFAULT=NO,AUTOSELECT=NO,URI="sub-a-0011223344556677-eng.m3u8"`,
		`NAME="eng (forced)",LANGUAGE="eng",FORCED=YES,DEFAULT=NO,AUTOSELECT=YES,URI="sub1.m3u8"`, `NAME="eng (forced) 2",LANGUAGE="eng",FORCED=YES,DEFAULT=NO,AUTOSELECT=NO,`} {
		if !strings.Contains(pl, want) {
			t.Errorf("no %s in\n%s", want, pl)
		}
	}
	strictMaster(t, string(relistSubs([]byte(pl), subs[:1])))
	strictMaster(t, string(relistSubs([]byte(pl), nil)))
	strictMaster(t, master)
}

// TestAddedLimits: a subtitle is as large as one may be wherever it is
// taken, and a file takes as many as Main gives a title.
func TestAddedLimits(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() <= MaxSubtitleBytes; i++ {
		fmt.Fprintf(&b, "%d\n00:%02d:%02d,000 --> 00:%02d:%02d,900\n%s\n\n", i+1, i/60%60, i%60, i/60%60, i%60, strings.Repeat("word ", 400))
	}
	if _, err := SubtitleVTT([]byte(b.String()), "eng"); !errors.Is(err, ErrSubtitleLarge) {
		t.Fatalf("a file above the limit: %v", err)
	}
	// clean WebVTT holds no control characters: its JSON is at most twice as long
	vtt, err := SubtitleVTT([]byte("1\n00:00:01,000 --> 00:00:02,000\nHi \x1b[31mthere\x07\n"), "eng")
	if err != nil || strings.ContainsAny(string(vtt), "\x1b\x07") {
		t.Fatalf("%q %v", vtt, err)
	}
}
