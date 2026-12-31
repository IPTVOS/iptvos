package names

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitAndTitle(t *testing.T) {
	cases := map[string][2]string{
		"DE: ZDF HD | RAW":     {"de", "zdf"},
		"DE | SKY SPORT 1 FHD": {"de", "skysport1"},
		"Das Erste ᴴᴰ":         {"", "daserste"},
		"TR: ATV HD":           {"tr", "atv"},
	}
	for in, want := range cases {
		if p, k := Split(in); p != want[0] || k != want[1] {
			t.Errorf("Split(%q) = %q, %q", in, p, k)
		}
	}
	if got := Title("zdf-info"); got != "ZDF Info" {
		t.Error(got)
	}
	if got := Title("über-tv"); !utf8.ValidString(got) || got != "Über TV" {
		t.Error(got)
	}
}

func TestVariants(t *testing.T) {
	cases := map[string][]string{
		"Fox News Channel HD":    {"foxnewschannel", "foxnews"},
		"FOX NEWS":               {"foxnews"},
		"The Weather Channel HD": {"theweatherchannel", "weather"},
		"Newsmax TV HD":          {"newsmaxtv", "newsmax"},
		"CNN":                    {"cnn"},
	}
	for in, want := range cases {
		got := Variants(in)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("Variants(%q) = %v, want %v", in, got, want)
		}
	}
}

// Names of other scripts keep their letters; Latin names have the keys they had.
func TestKeyOfEveryScript(t *testing.T) {
	for in, want := range map[string]string{
		"Straße ᴴᴰ 𝐇𝐃 Ünal ½²": "straeunal", // as before
		"Łódź TV":              "odztv",
		"Кино 1 HD":            "кино1",
		"Ёлка":                 "елка",
		"Σπορ 2":               "σπορ2",
		"قَناة":                "قناة",
		"テレビ":                  "テレビ",
		"Sample TV +1":         "sampletvplus1",
		"Sample TV+1 FHD":      "sampletvplus1",
		"Sample+ Sport 1":      "samplesport1",
		"★ | ★":                "",
	} {
		if got := Key(in); got != want {
			t.Errorf("Key(%q) = %q, want %q", in, got, want)
		}
	}
	for _, p := range [][2]string{{"RU: Кино Мир", "RU: Город"}, {"Спорт 1", "Кино 1"}, {"कि", "कु"}, {"パ", "ハ"}, {"Sample TV +1", "Sample TV 1"}} {
		if Match(p[0]) == Match(p[1]) {
			t.Errorf("%q and %q are the same channel (%q)", p[0], p[1], Match(p[0]))
		}
	}
	if got := Match("DE: HD"); got != "" {
		t.Errorf("a name without a name: %q", got)
	}
}
