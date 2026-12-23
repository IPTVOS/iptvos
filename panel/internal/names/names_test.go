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
