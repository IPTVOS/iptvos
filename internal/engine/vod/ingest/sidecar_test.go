package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSrtToVTT: what SubRip files in the wild look like.
func TestSrtToVTT(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"plain": {"1\n00:00:01,500 --> 00:00:02,000\nHello\n\n2\n00:00:03,000 --> 00:00:04,000\nTwo\nlines\n",
			"WEBVTT\n\n00:00:01.500 --> 00:00:02.000\nHello\n\n00:00:03.000 --> 00:00:04.000\nTwo\nlines\n"},
		"blank line in a cue, no blank line between cues": {"1\n00:00:01,000 --> 00:00:02,000\nA\n\nB\n2\n00:00:03,000 --> 00:00:04,000\nC",
			"WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nA\nB\n\n00:00:03.000 --> 00:00:04.000\nC\n"},
		"tags": {"1\n00:00:01,000 --> 00:00:02,000\n{\\an8}<font color=\"#fff\"><I>Tom & Jerry</I></font> <3 -->\n",
			"WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<i>Tom &amp; Jerry</i> &lt;3 --&gt;\n"},
		"out of order, an empty and a backward cue": {"1\n00:00:05,000 --> 00:00:06,000\nLate\n\n2\n00:00:01,000 --> 00:00:02,000\nEarly\n\n3\n00:00:07,000 --> 00:00:08,000\n\n4\n00:00:09,000 --> 00:00:08,000\nBack\n",
			"WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nEarly\n\n00:00:05.000 --> 00:00:06.000\nLate\n"},
		"dots, short fractions, a position": {"1\n0:00:01.5 --> 0:00:02.25 X1:1 X2:2\nHi\n", "WEBVTT\n\n00:00:01.500 --> 00:00:02.250\nHi\n"},
	} {
		got, err := srtToVTT(c.in)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%q\nwant\n%q", name, err, got, c.want)
		}
	}
	for _, in := range []string{"", "root:x:0:0\n", "1\n00:00:01,000 --> 00:00:02,000\n"} {
		if got, err := srtToVTT(in); err == nil {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestSubtitleText(t *testing.T) {
	for _, c := range []struct{ in, lang, want string }{
		{"\xef\xbb\xbfGrüße\r\nzwei\rdrei", "ger", "Grüße\nzwei\ndrei"},
		{"Gr\xfc\xdfe", "ger", "Grüße"},
		{"\xddstanbul'da \xfe\xf0", "tur", "İstanbul'da şğ"},
		{"\xcf\xf0\xe8\xe2\xe5\xf2", "rus", "Привет"},
		{"\xff\xfeH\x00i\x00", "", "Hi"},
		{"\xfe\xff\x00H\x00i", "", "Hi"},
	} {
		if got, err := subtitleText([]byte(c.in), c.lang); err != nil || got != c.want {
			t.Errorf("%q (%s): %q, %v", c.in, c.lang, got, err)
		}
	}
	for _, in := range []string{"a\x00b", "\xb0\xa1"} {
		if got, err := subtitleText([]byte(in), "kor"); err == nil {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestSubtitleName(t *testing.T) {
	for _, c := range []struct {
		in     string
		lang   string
		forced bool
		known  bool
	}{{"", "", false, true}, {".de", "ger", false, true}, {".en.forced", "eng", true, true}, {"-turkish", "tur", false, true}, {".pt-br", "por", false, true},
		{".eng.sdh", "eng", false, true}, {".hi", "hin", false, true}, {" 2", "", false, false}, {"s", "", false, false}, {".de.part2", "ger", false, false}} {
		if l, f, k := subtitleName(c.in); l != c.lang || f != c.forced || k != c.known {
			t.Errorf("%q: %q %v %v", c.in, l, f, k)
		}
	}
}

// TestSidecars: a film's subtitle files and no others, links not followed.
func TestSidecars(t *testing.T) {
	cue := "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	names := func(film string) string {
		t.Helper()
		var out []string
		for _, s := range sidecars(film, os.Open) {
			n := s.Name + "=" + s.Language
			if s.Forced {
				n += "!"
			}
			if s.Err != nil {
				n += "?"
			}
			out = append(out, n)
		}
		return strings.Join(out, " ")
	}
	dir := t.TempDir()
	for _, n := range []string{"Film.mkv", "Film 2.mkv", "Film.srt", "film.de.SRT", "Film.en.forced.srt", "Film 2.srt", "Film 2.tr.srt", "Other.srt",
		".Film.fr.srt", "Film.nfo", "Subs/English.srt"} {
		p := filepath.Join(dir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		write(t, p, []byte(cue))
	}
	write(t, filepath.Join(dir, "Film.it.srt"), []byte("no cues"))
	if err := os.Symlink(filepath.Join(dir, "Other.srt"), filepath.Join(dir, "Film.es.srt")); err != nil {
		t.Fatal(err)
	}
	if got := names(filepath.Join(dir, "Film.mkv")); got != "Film.en.forced.srt=eng! Film.it.srt=ita? Film.srt= film.de.SRT=ger" {
		t.Errorf("Film: %s", got)
	}
	if got := names(filepath.Join(dir, "Film 2.mkv")); got != "Film 2.srt= Film 2.tr.srt=tur" {
		t.Errorf("Film 2: %s", got)
	}
	alone := filepath.Join(dir, "Alone")
	if err := os.MkdirAll(filepath.Join(alone, "Subs"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(alone, "a.mkv"), nil)
	write(t, filepath.Join(alone, "Subs", "2_English.srt"), []byte(cue))
	if got := names(filepath.Join(alone, "a.mkv")); got != "2_English.srt=eng" {
		t.Errorf("a folder of its own: %s", got)
	}
	if got := sidecars(filepath.Join(alone, "a.mkv"), func(string) (*os.File, error) { return nil, ErrRefused }); len(got) != 1 || got[0].Err == nil || got[0].VTT != nil {
		t.Errorf("refused: %+v", got)
	}
}
