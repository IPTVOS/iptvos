package vodparse

import "testing"

func TestGroupLanguage(t *testing.T) {
	for name, want := range map[string]string{
		"DE | Movies": "de-DE", "DE: Filme": "de-DE", "DE - Serien": "de-DE", "DE Movies": "de-DE",
		"|TR| Filmler": "tr-TR", "TR Filmler": "tr-TR", "[EN] Movies": "en-US", "EN Movies": "en-US",
		"UK | Drama": "en-US", "FR| Films": "fr-FR", "(IT) Film": "it-IT", "ARA | أفلام": "ar-SA",
		"Movies": "", "Action": "", "De Niro": "", "It Follows": "", "TV Shows": "", "VOD": "",
		"BR | Filmes": "pt-BR", "MX: Cine": "es-MX", "CA | Movies": "", "XX | Movies": "", "DE": "", "4K Movies": "", "": "",
	} {
		if got := GroupLanguage(name); got != want {
			t.Errorf("GroupLanguage(%q) = %q, want %q", name, got, want)
		}
	}
	if !ValidLanguage("") || !ValidLanguage("tr-TR") || !ValidLanguage("pt-BR") || !ValidLanguage("es-MX") || !ValidLanguage("fr-CA") || ValidLanguage("xx-XX") || ValidLanguage("de") {
		t.Fatal("ValidLanguage")
	}
}

func TestMovieName(t *testing.T) {
	for in, want := range map[string]struct {
		title string
		year  int
	}{
		"DE | Inception (2010)": {"Inception", 2010}, "EN - The Sample Case (2024)": {"The Sample Case", 2024},
		"|TR| Harbour Lights": {"Harbour Lights", 0}, "Quiet Valley (2018)": {"Quiet Valley", 2018}, "(2020)": {"(2020)", 2020},
		"1917": {"1917", 0}, "DE - 1917": {"1917", 0}, "1917 (2019)": {"1917", 2019}, "1917.2019.1080p": {"1917", 2019},
	} {
		if title, year := MovieName(in); title != want.title || year != want.year {
			t.Errorf("MovieName(%q) = %q, %d", in, title, year)
		}
	}
}

func TestShortLanguage(t *testing.T) {
	for in, want := range map[string]string{"de-DE": "de", "ger": "de", "deu": "de", "EN": "en", "en_GB": "en", " tur ": "tr", "fre": "fr",
		"und": "", "mul": "", "": "", "x": "", "12": "", "german": ""} {
		if got := ShortLanguage(in); got != want {
			t.Errorf("ShortLanguage(%q) = %q, want %q", in, got, want)
		}
	}
	if got := ShortLanguages([]string{"ger", "eng", "deu", "und", "en"}); len(got) != 2 || got[0] != "de" || got[1] != "en" {
		t.Errorf("ShortLanguages: %v", got)
	}
}
