package vodparse

import (
	"strconv"
	"testing"
)

func TestMovies(t *testing.T) {
	cases := []struct {
		in    string
		title string
		year  int
		tmdb  int
		imdb  string
		res   int
		qual  string
		codec string
		hdr   bool
		group string
	}{
		{"Inception (2010) {tmdb-27205}/Inception (2010) {tmdb-27205} [Bluray-1080p][DTS 5.1][x264]-GROUP.mkv", "Inception", 2010, 27205, "", 1080, "Bluray-1080p", "H.264", false, "GROUP"},
		{"Dune Part Two (2024) [imdbid-tt15239678]/Dune Part Two (2024) [WEBDL-2160p][DV HDR10][EAC3 Atmos 5.1][h265]-FLUX.mkv", "Dune Part Two", 2024, 0, "tt15239678", 2160, "WEBDL-2160p", "HEVC", true, "FLUX"},
		{"Spider-Man (2002)/Spider-Man (2002) [Bluray-720p].mp4", "Spider-Man", 2002, 0, "", 720, "Bluray-720p", "", false, ""},
		{"Der Schuh des Manitu (2001) [tmdbid-11198]/Der.Schuh.des.Manitu.2001.German.DL.1080p.BluRay.x264-DETAiLS.mkv", "Der Schuh des Manitu", 2001, 11198, "", 1080, "1080p", "H.264", false, "DETAiLS"},
		{"Inception.2010.1080p.BluRay.x264-SPARKS.mkv", "Inception", 2010, 0, "", 1080, "1080p", "H.264", false, "SPARKS"},
	}
	for _, c := range cases {
		in := Parse(c.in, false)
		if in.Title != c.title || in.Year != c.year || in.TMDB != c.tmdb || in.IMDB != c.imdb || in.Resolution != c.res ||
			in.Quality != c.qual || in.Codec != c.codec || in.HDR != c.hdr || in.Group != c.group || in.Sample {
			t.Errorf("%s\n got %+v", c.in, in)
		}
	}
}

func TestSeries(t *testing.T) {
	cases := []struct {
		in      string
		title   string
		year    int
		tvdb    int
		season  int
		episode int
	}{
		{"The Office (US) (2005) {tvdb-73244}/Season 02/The Office (US) (2005) - S02E01 - The Dundies [WEBDL-1080p].mkv", "The Office (US)", 2005, 73244, 2, 1},
		{"Dark (2017) [tvdbid-334824]/Staffel 1/Dark (2017) - S01E10 - Alpha und Omega [WEBDL-2160p][HDR].mkv", "Dark", 2017, 334824, 1, 10},
		{"Friends (1994)/Specials/Friends - 0x03 - The One That Could Have Been.mkv", "Friends", 1994, 0, 0, 3},
		{"Friends (1994)/Season 03/Friends - S03E24-E25 - The One at the Beach.mkv", "Friends", 1994, 0, 3, 24},
	}
	for _, c := range cases {
		in := Parse(c.in, true)
		if in.Title != c.title || in.Year != c.year || in.TVDB != c.tvdb || in.Season != c.season || in.Episode != c.episode {
			t.Errorf("%s\n got %+v", c.in, in)
		}
	}
	// a number that is no id counts as none
	if in := Parse("Made Up (2020) {tvdb-99999999999} {tmdb-2147483648}.mkv", true); in.TVDB != 0 || in.TMDB != 0 || in.Title != "Made Up" {
		t.Errorf("ids beyond 32 bits: %+v", in)
	}
	if in := Parse("Made Up (2020) {tmdb-2147483647}.mkv", false); in.TMDB != 2147483647 {
		t.Errorf("the highest id: %+v", in)
	}
	if !Parse("Movie (2020)/Extras/Making of.mkv", false).Sample || !Parse("Movie (2020)/movie-sample.mkv", false).Sample {
		t.Error("extras not detected")
	}
}

func TestEpisodeName(t *testing.T) {
	for name, want := range map[string]Episode{
		"EN - Some Show (2019) S01 E02":   {Show: "Some Show", Year: 2019, Season: 1, Episode: 2},
		"Some Show S2E10 - The Title":     {Show: "Some Show", Season: 2, Episode: 10, Title: "The Title"},
		"|DE| Eine Serie 1x05":            {Show: "Eine Serie", Season: 1, Episode: 5, Loose: true},
		"Show.Name.S03E04.1080p":          {Show: "Show Name", Season: 3, Episode: 4, Title: "1080p"},
		"DE: Andere Serie - S01E01 Pilot": {Show: "Andere Serie", Season: 1, Episode: 1, Title: "Pilot"},
		"TR: Bir Dizi 1. Sezon 3. Bölüm":  {Show: "Bir Dizi", Season: 1, Episode: 3},
		"Bir Dizi Sezon 2 Bölüm 14":       {Show: "Bir Dizi", Season: 2, Episode: 14},
		"Eine Serie Staffel 1 Folge 7":    {Show: "Eine Serie", Season: 1, Episode: 7},
		"A Show Season 3 Episode 1 - Go":  {Show: "A Show", Season: 3, Episode: 1, Title: "Go"},
		"Une Série Saison 1 Épisode 2":    {Show: "Une Série", Season: 1, Episode: 2},
		"Quiet Valley S01 EP02":           {Show: "Quiet Valley", Season: 1, Episode: 2},
		"Quiet Valley S01EP02 - Arrival":  {Show: "Quiet Valley", Season: 1, Episode: 2, Title: "Arrival"},
		"Quiet Valley S01.Ep.2":           {Show: "Quiet Valley", Season: 1, Episode: 2},
		"Quiet Valley - S01 - E02":        {Show: "Quiet Valley", Season: 1, Episode: 2},
		// several episodes in one file
		"Quiet Valley S01E01E02":                 {Show: "Quiet Valley", Season: 1, Episode: 1, Last: 2},
		"Quiet Valley S01E01-E03 - Arrival":      {Show: "Quiet Valley", Season: 1, Episode: 1, Last: 3, Title: "Arrival"},
		"Quiet.Valley.S01E01E02E03.1080p":        {Show: "Quiet Valley", Season: 1, Episode: 1, Last: 3, Title: "1080p"},
		"Quiet Valley S01E09-10":                 {Show: "Quiet Valley", Season: 1, Episode: 9, Last: 10},
		"Quiet Valley S01E01 - E02":              {Show: "Quiet Valley", Season: 1, Episode: 1, Last: 2},
		"Quiet Valley S01E01-720p":               {Show: "Quiet Valley", Season: 1, Episode: 1, Title: "720p"},
		"Quiet Valley S01E05 - E2 and the Storm": {Show: "Quiet Valley", Season: 1, Episode: 5, Title: "E2 and the Storm"},
		"Quiet Valley S01E01 - 02 Hours":         {Show: "Quiet Valley", Season: 1, Episode: 1, Title: "02 Hours"},
		// other ways to write them
		"Quiet Valley T01E05":                       {Show: "Quiet Valley", Season: 1, Episode: 5},
		"ES - Quiet Valley (2019) T2 E11":           {Show: "Quiet Valley", Year: 2019, Season: 2, Episode: 11},
		"Quiet Valley 2. Staffel 5. Folge":          {Show: "Quiet Valley", Season: 2, Episode: 5},
		"Quiet Valley - 2. Staffel, 5. Folge 1080p": {Show: "Quiet Valley", Season: 2, Episode: 5, Title: "1080p"},
		"Valley.5.Staffel.1.Folge.7":                {Show: "Valley 5", Season: 1, Episode: 7},
		"Quiet Valley E05":                          {Show: "Quiet Valley", Season: 1, Episode: 5, Loose: true},
		"Quiet.Valley.EP05.1080p":                   {Show: "Quiet Valley", Season: 1, Episode: 5, Title: "1080p", Loose: true},
	} {
		got, ok := EpisodeName(name)
		if !ok || got != want {
			t.Errorf("%q: %+v %v, want %+v", name, got, ok, want)
		}
	}
	for _, name := range []string{"A Film (2020)", "S01 E02", "Show Season 1", "Sezon 1 Bölüm 2", "Apollo S5 Epilogue 2", "Type S3 - Edition 2",
		"Show Season 2 E05", "Show S2 - Part E05", "Agent E5", "E05", "Type E05x"} {
		if got, ok := EpisodeName(name); ok {
			t.Errorf("%q: %+v, want no episode", name, got)
		}
	}
}

// Tags after the year, and a year in square brackets.
func TestYearBeforeTags(t *testing.T) {
	for _, tail := range []string{"(2010)", "(2010) 4K", "(2010) (DE)", "(2010) - HD", "(2010) 7.4", "[2010]", "[2010] 4K", "[2010] (DE)", "2010 1080p"} {
		if got, y := MovieName("Paper Lantern " + tail); got != "Paper Lantern" || y != 2010 {
			t.Errorf("film %q: %q, %d", tail, got, y)
		}
		if e, ok := EpisodeName("EN - Paper Lantern " + tail + " S01 E02"); !ok || e.Show != "Paper Lantern" || e.Year != 2010 || e.Episode != 2 {
			t.Errorf("series %q: %+v", tail, e)
		}
	}
	if got, y := MovieName("Paper Lantern [DE]"); got != "Paper Lantern" || y != 0 {
		t.Errorf("a tag is no year: %q, %d", got, y)
	}
}

// A number of the future is part of the title, not its year.
func TestFutureYearIsTitle(t *testing.T) {
	for name, want := range map[string]string{"Harbour 2049": "Harbour 2049", "Harbour 2049 (2017) 4K": "Harbour 2049 2017", "Harbour 2049 2017 1080p": "Harbour 2049 2017", "Harbour 2017": "Harbour 2017"} {
		got, y := MovieName(name)
		if y > 0 {
			got += " " + strconv.Itoa(y)
		}
		if got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
