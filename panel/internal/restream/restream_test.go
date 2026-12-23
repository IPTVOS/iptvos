package restream

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func hosting(ip string) (bool, string) {
	if ip == "5.6.7.8" {
		return true, "Hetzner Online"
	}
	return false, ""
}

func TestScore(t *testing.T) {
	home := store.LineIPRow{IP: "84.1.1.1", Country: "DE", UserAgent: "TiviMate/5.1"}
	cases := []struct {
		name string
		sig  Signals
		want int
		keys []string
	}{
		{"normal viewer", Signals{IPs: []store.LineIPRow{home}, Minutes: []int{180, 240, 90}}, 0, nil},
		{"server address", Signals{IPs: []store.LineIPRow{{IP: "5.6.7.8", Country: "DE", UserAgent: "TiviMate"}}}, 40, []string{"datacenter"}},
		{"restream box: one stream + server + ffmpeg", Signals{
			IPs:     []store.LineIPRow{{IP: "5.6.7.8", Country: "DE", UserAgent: "Lavf/60.3.100"}, {IP: "5.6.7.8", UserAgent: "ffmpeg/6.1"}},
			Minutes: []int{1440, 1430, 1300}, Top: []TopStream{{"s:sport-1", "Sport 1", 1440}, {"s:sport-1", "Sport 1", 1430}, {"s:sport-1", "Sport 1", 1300}}}, 100, []string{"one_stream", "datacenter", "tool"}},
		{"one stream around the clock at home is enough to report", Signals{IPs: []store.LineIPRow{home},
			Minutes: []int{1380, 1300, 200}, Top: []TopStream{{"s:news-24", "News 24", 1380}, {"s:news-24", "News 24", 1300}, {"s:news-24", "News 24", 200}}}, 60, []string{"one_stream"}},
		{"a TV that runs all day and switches is not listed", Signals{IPs: []store.LineIPRow{home},
			Minutes: []int{1300, 1250, 1400}, Top: []TopStream{{"s:news-24", "News 24", 300}, {"v:7", "Movie", 120}, {"s:kids", "Kids", 400}}}, 20, []string{"nonstop"}},
		{"one day on one stream is not enough", Signals{IPs: []store.LineIPRow{home},
			Minutes: []int{1300, 100, 0}, Top: []TopStream{{"s:news-24", "News 24", 1300}, {"s:news-24", "News 24", 100}}}, 0, nil},
		{"a different stream each day is not one stream", Signals{IPs: []store.LineIPRow{home},
			Minutes: []int{1300, 1300, 0}, Top: []TopStream{{"s:news-24", "News 24", 1300}, {"s:sport-1", "Sport 1", 1300}}}, 20, []string{"nonstop"}},
		{"ffmpeg library alone counts little", Signals{IPs: []store.LineIPRow{{IP: "84.1.1.1", UserAgent: "Lavf/58.29.100"}}}, 10, []string{"player_lib"}},
		{"one long day is not nonstop", Signals{IPs: []store.LineIPRow{home}, Minutes: []int{1300, 100, 0}}, 0, nil},
		{"shared line: many IPs in two countries", Signals{IPs: []store.LineIPRow{
			{IP: "1.1.1.1", Country: "DE"}, {IP: "1.1.1.2", Country: "DE"}, {IP: "1.1.1.3", Country: "AT"}, {IP: "1.1.1.4", Country: "DE"}, {IP: "1.1.1.5", Country: "DE"}}},
			25, []string{"many_ips", "countries"}},
	}
	for _, c := range cases {
		got, reasons := Score(c.sig, hosting)
		if c.name == "one stream around the clock at home is enough to report" && (len(reasons) != 1 || reasons[0].Detail != "News 24 · 23 h") {
			t.Errorf("%s: detail %+v, want the stream and its longest day", c.name, reasons)
		}
		if got != c.want {
			t.Errorf("%s: score %d, want %d (%+v)", c.name, got, c.want, reasons)
		}
		if len(reasons) != len(c.keys) {
			t.Errorf("%s: reasons %+v, want %v", c.name, reasons, c.keys)
			continue
		}
		for i, k := range c.keys {
			if reasons[i].Key != k {
				t.Errorf("%s: reason %d = %s, want %s", c.name, i, reasons[i].Key, k)
			}
		}
	}
}
