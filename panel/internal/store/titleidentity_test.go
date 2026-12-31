package store

import "testing"

func TestIdentity(t *testing.T) {
	for _, c := range []struct {
		a, b    string
		episode bool
		want    likeness
	}{
		// the same film under a name with another tag
		{"Quiet Valley", "Quiet Valley 4K", false, sameTitle},
		{"Quiet Valley (2018)", "Quiet Valley 4K (2018)", false, sameTitle},
		{"Quiet Valley (2018)", "Quiet Valley (2018) [4K HDR]", false, sameTitle},
		{"Quiet Valley", "Quiet Valley (DE)", false, sameTitle},
		{"Quiet Valley", "4K-DE - Quiet Valley", false, sameTitle},
		{"Quiet Valley", "TR ▎ Quiet Valley", false, sameTitle},
		{"DE | Quiet Valley", "|EN| QUIET VALLEY FHD", false, sameTitle},
		{"Quiet Valley (2018)", "[DE] Quiet Valley - 2018 | HEVC", false, sameTitle},
		{"Quiet Valley", "Quiet Valley (2018) (Extended)", false, sameTitle},
		{"Quiet.Valley.2018.1080p.WEB-DL.x264", "Quiet Valley (2018)", false, sameTitle},
		{"North Pier S01 E02", "4K-DE - North Pier (2019) S01E02", true, sameTitle},
		{"North Pier S01 E02", "TR ▎ North Pier FHD 1x02", true, sameTitle},
		// a rating at the end
		{"Quiet Valley (2018) 7.4", "Quiet Valley (2018) 7.5", false, sameTitle},
		{"Quiet Valley (2018) ⭐ 7.4", "Quiet Valley (2018)", false, sameTitle},
		{"Quiet Valley [IMDb 7.4]", "Quiet Valley [7,5/10]", false, sameTitle},
		{"Quiet Valley 2.0", "Quiet Valley 3.0", false, otherTitle},
		// numbers as titles, years one apart
		{"1917", "1917 (2019)", false, sameTitle},
		{"DE - 1917", "1917 2019", false, sameTitle},
		{"Blade Runner 2049", "Blade Runner 2049 (2017)", false, sameTitle},
		{"1923 S01E01", "1923 (2022) S01E01", true, sameTitle},
		{"Quiet Valley (2018)", "Quiet Valley (2019)", false, sameTitle},
		// accents are not told apart, letters are
		{"Café Señor", "Cafe Senor", false, sameTitle},
		{"Ёлки", "Елки", false, sameTitle},
		{"مُحَمَّد", "محمد", false, sameTitle},
		{"バス", "ハス", false, otherTitle},
		{"กินที่", "กันที่", false, otherTitle},
		// another one
		{"Quiet Valley", "Harbour Lights", false, otherTitle},
		{"Quiet Valley (2018)", "Quiet Valley (1974)", false, otherTitle},
		{"Quiet Valley", "Quiet Valley 2", false, otherTitle},
		{"Quiet Valley", "Quiet Valley II", false, otherTitle},
		{"Quiet Valley [Part 1]", "Quiet Valley [Part 2]", false, otherTitle},
		{"Quiet Valley (2018) [Part 1]", "Quiet Valley (2018) [Part 2]", false, otherTitle},
		{"North Pier S01 E02", "North Pier S01 E03", true, otherTitle},
		{"1917 (2019)", "2012 (2009)", false, otherTitle},
		// a longer name: only the other titles can tell
		{"Quiet Valley", "Quiet Valley: Rise of the River", false, unsureTitle},
		{"The Quiet Valley", "Quiet Valley", false, unsureTitle},
		{"Quiet Valley (2018)", "Quiet Valley: Rise of the River (2022)", false, otherTitle},
	} {
		if got := compareTitles(identityOf(c.a, c.episode), identityOf(c.b, c.episode)); got != c.want {
			t.Errorf("%q and %q: %d, want %d (%+v, %+v)", c.a, c.b, got, c.want, identityOf(c.a, c.episode), identityOf(c.b, c.episode))
		}
		if got := compareTitles(identityOf(c.b, c.episode), identityOf(c.a, c.episode)); got != c.want {
			t.Errorf("%q and %q: %d, want %d", c.b, c.a, got, c.want)
		}
	}
	// a name that is only tags is the title itself
	for _, n := range []string{"4K", "HD", "DE", "[4K]"} {
		if id := identityOf(n, false); id[0].title == "" {
			t.Errorf("%q has no title", n)
		}
	}
	// a title of the library, its year read from a bare number
	if compareTitles(libraryIdentity("1917", 1917, 0, 0), identityOf("1917 (2019)", false)) != sameTitle {
		t.Error("the library's 1917")
	}
}
