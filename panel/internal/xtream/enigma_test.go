package xtream

import (
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestEnigmaBouquet(t *testing.T) {
	placed := []placement{
		{s: &store.Stream{ID: 12, Name: "Demo One: HD"}, catName: "DE | Main"},
		{s: &store.Stream{ID: 255, Name: "Demo Two"}, catName: "DE | Main"},
		{s: &store.Stream{ID: 7, Name: "Demo News"}, catName: "US | News"},
	}
	b := enigmaBouquet("My IPTV", func(s store.Stream) string {
		return "http://panel.example.com:8080/live/kunde1/p@ss/" + strconv.FormatInt(s.ID, 10) + ".m3u8"
	}, placed)
	want := []string{
		"#NAME My IPTV\n",
		"#SERVICE 1:64:1:0:0:0:0:0:0:0::DE | Main\n#DESCRIPTION DE | Main\n",
		"#SERVICE 4097:0:1:C:0:0:0:0:0:0:http%3a//panel.example.com%3a8080/live/kunde1/p@ss/12.m3u8:Demo One  HD\n",
		"#SERVICE 4097:0:1:FF:0:0:0:0:0:0:",
		"#SERVICE 1:64:2:0:0:0:0:0:0:0::US | News\n",
	}
	for _, w := range want {
		if !strings.Contains(b, w) {
			t.Errorf("missing %q in\n%s", w, b)
		}
	}
	if e2File("My IPTV!") != "userbouquet.my_iptv.tv" || e2File("") != "userbouquet.iptvos.tv" {
		t.Errorf("file names: %s %s", e2File("My IPTV!"), e2File(""))
	}
	sc := enigmaScript("userbouquet.x.tv", b)
	if !strings.Contains(sc, "<<'IPTVOS_BOUQUET_END'") || !strings.Contains(sc, `FROM BOUQUET "userbouquet.x.tv"`) {
		t.Errorf("script:\n%s", sc)
	}
}

// TestE2RefCustomSID: the Custom Channel SID (#102) becomes the service
// reference of the bouquet entry; without one the channel id is the SID.
func TestE2RefCustomSID(t *testing.T) {
	for sid, want := range map[string]string{
		"":                                "0:1:2A:0:0:0:0:0:0",
		"1:0:19:2b66:3F3:1:C00000:0:0:0":  "0:19:2B66:3F3:1:C00000:0:0:0",
		"1:0:19:2B66:3F3:1:C00000:0:0:0:": "0:19:2B66:3F3:1:C00000:0:0:0",
		"2b66":                            "0:1:2B66:0:0:0:0:0:0",
		"not a sid":                       "0:1:2A:0:0:0:0:0:0",
	} {
		s := store.Stream{ID: 42}
		s.EngineOptions.CustomSID = sid
		if got := e2Ref(s); got != want {
			t.Errorf("%q: %q, want %q", sid, got, want)
		}
	}
}
