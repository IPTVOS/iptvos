package record

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultDir(t *testing.T) {
	for in, want := range map[string]string{
		"/var/lib/iptvos/agent/vod":   "/var/lib/iptvos/agent/record",
		"/mnt/HC_Volume_1/iptvos-vod": "/mnt/HC_Volume_1/iptvos-record",
		"/srv/media/":                 "/srv/media/record",
		"/srv/vod":                    "/srv/vod/record", // set by hand: maybe a disk mounted there
		"/mnt/x/iptvos-vodka":         "/mnt/x/iptvos-vodka/record",
	} {
		if got := DefaultDir(in, "/var/lib/iptvos/agent"); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestSetDefaults(t *testing.T) {
	// a fresh config: the directory comes in first, the rest byte for byte
	conf := `{"listen": "127.0.0.1:8090", "main": {"state_dir": "/s", "play_listen": "127.0.0.1:8445", "http_listen": "127.0.0.1:8446"}}`
	out, changed, dir, err := SetDefaults([]byte(conf), "/d/iptvos-record")
	if err != nil || !changed || dir != "/d/iptvos-record" || string(out) != `{"record": {"dir":"/d/iptvos-record"}, `+conf[1:] {
		t.Fatalf("fresh: %s %v %q %v", out, changed, dir, err)
	}
	// again: kept (an update never moves recordings)
	if out2, changed, dir, err := SetDefaults(out, "/elsewhere"); err != nil || changed || dir != "/d/iptvos-record" || string(out2) != string(out) {
		t.Fatalf("again: %v %q %v", changed, dir, err)
	}
	// a record block without a directory keeps its other keys
	part := `{"a": 1, "record": {"warn_pct": 80, "timezone": "Europe/Berlin"}}`
	out, changed, dir, err = SetDefaults([]byte(part), "/r")
	var got struct {
		A      int `json:"a"`
		Record struct {
			Dir      string  `json:"dir"`
			WarnPct  float64 `json:"warn_pct"`
			Timezone string  `json:"timezone"`
		} `json:"record"`
	}
	if err != nil || !changed || dir != "/r" || json.Unmarshal(out, &got) != nil || got.A != 1 || got.Record.Dir != "/r" ||
		got.Record.WarnPct != 80 || got.Record.Timezone != "Europe/Berlin" || !strings.HasPrefix(string(out), `{"a": 1, "record": {`) {
		t.Fatalf("partial: %s %v", out, err)
	}
	// null and "" are no directory
	for _, in := range []string{`{"record": null}`, `{"record": {"dir": ""}}`} {
		if _, changed, _, err := SetDefaults([]byte(in), "/r"); err != nil || !changed {
			t.Errorf("%s: %v %v", in, changed, err)
		}
	}
	for _, bad := range []string{``, `[]`, `{"record": 3}`, `{"record": {"dir": 3}}`} {
		if _, _, _, err := SetDefaults([]byte(bad), "/r"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, _, _, err := SetDefaults([]byte(`{}`), "rel"); err == nil {
		t.Error("a relative default accepted")
	}
}
