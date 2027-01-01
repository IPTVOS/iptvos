package listformat

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the golden files")

// hostile: names that try to add a line, leave a field or a quoted value, end
// a script's list early and run a command.
var hostile = []Item{
	{Name: "Demo One: HD", Group: "DE | Main", URL: "http://tv.example.test:8080/play/tok1/ts", Logo: "http://tv.example.test:8080/logos/1.png", EPG: "demo.one", Ref: "0:1:C:0:0:0:0:0:0", Num: 1, Extra: ` catchup="shift" catchup-days="3"`},
	{Name: "Demo, Two {x} } { [URL]", Group: "DE | Main", URL: "http://tv.example.test:8080/play/tok2/ts", Ref: "0:1:FF:0:0:0:0:0:0", Num: 2},
	{Name: "Evil\r\n#EXTINF:-1,Injected\nhttp://bad.example.test/x\u2028y", Group: "DE | Main", URL: "http://tv.example.test:8080/play/tok3/ts", Ref: "0:1:3:0:0:0:0:0:0", Num: 3},
	{Name: `Say "hi" <b> & 'bye'`, Group: "US: \"News\"\n", URL: "http://tv.example.test:8080/play/tok4/ts", Logo: `http://tv.example.test/a"b<c>.png`, Ref: "0:1:4:0:0:0:0:0:0", Num: 4},
	{Name: "IPTVOS_LIST_END", Group: "US: \"News\"\n", URL: "http://tv.example.test:8080/play/tok5/ts", Ref: "0:1:5:0:0:0:0:0:0", Num: 5},
	{Name: "$(touch canary) `touch canary`; touch canary #", Group: "[TITLE]", URL: "http://tv.example.test:8080/play/tok6/ts", Ref: "0:1:6:0:0:0:0:0:0", Num: 6},
	{Name: "'; touch canary; '", Group: "[TITLE]", URL: "http://tv.example.test:8080/play/tok7/ts", Ref: "0:1:7:0:0:0:0:0:0", Num: 7},
}

var vars = Vars{Server: "My: IPTV\n\"x\"", User: "li/ne \"1\"\r\n", Guide: "http://tv.example.test:8080/xmltv/tokg"}

func render(f *Format, items []Item) string {
	var sb strings.Builder
	w := bufio.NewWriter(&sb)
	f.Render(w, vars, func(yield func(*Item)) {
		for i := range items {
			yield(&items[i])
		}
	})
	_ = w.Flush()
	return sb.String()
}

// Every format has a golden file: what a device gets for the hostile list.
// A change of one is a change of an interface: look at it before -update.
func TestGolden(t *testing.T) {
	for i := range formats {
		f := &formats[i]
		t.Run(f.Key, func(t *testing.T) {
			got := render(f, hostile)
			file := filepath.Join("testdata", f.Key+".golden")
			if *update {
				if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s differs from its golden file:\n%q", f.Key, got)
			}
			if strings.Contains(got, "\n#EXTINF:-1,Injected") || strings.Contains(got, "\nhttp://bad.example.test") {
				t.Error("a name added a line")
			}
			if name := f.FileName(vars); strings.ContainsAny(name, "\"\r\n/\\") || name == "" {
				t.Errorf("file name %q", name)
			}
		})
	}
}

// A name cannot add an entry: every format has as many entries as the list.
func TestEntryCount(t *testing.T) {
	lines := map[string]int{ // lines per entry, lines around the entries, lines per category
		"m3u": 2, "m3u_plus": 2, "simple": 1, "ariva": 1, "fps": 1, "gst": 1, "mediastar": 1, "octagon": 8, "revosun": 1,
		"spark": 1, "starlivev3": 1, "webtvlist": 2, "zorro": 1, "enigma2": 2, "dreambox": 2, "enigma16": 2, "gigablue": 2,
	}
	around := map[string]int{"m3u": 1, "m3u_plus": 1, "spark": 3, "webtvlist": 1, "zorro": 1, "enigma2": 1, "dreambox": 1, "enigma16": 1, "gigablue": 1}
	for key, per := range lines {
		f, _ := Lookup(key)
		got := strings.Count(render(f, hostile), "\n")
		want := per*len(hostile) + around[key]
		if len(f.group) > 0 {
			want += 2 * 3 // three categories
		}
		if got != want {
			t.Errorf("%s: %d lines, want %d", key, got, want)
		}
	}
}

func TestStructuredFormatsParse(t *testing.T) {
	f, _ := Lookup("starlivev5")
	var doc struct {
		List struct {
			Group struct {
				Channel []struct {
					Name string `json:"name"`
					URL  string `json:"stream_url"`
				} `json:"channel"`
			} `json:"group"`
		} `json:"iptvstreams_list"`
	}
	if err := json.Unmarshal([]byte(render(f, hostile)), &doc); err != nil {
		t.Fatal(err)
	}
	if ch := doc.List.Group.Channel; len(ch) != len(hostile) || ch[2].Name != hostile[2].Name || ch[6].URL != hostile[6].URL {
		t.Errorf("starlivev5: %+v", ch)
	}
	if err := json.Unmarshal([]byte(render(f, nil)), &doc); err != nil {
		t.Errorf("starlivev5, empty list: %v", err)
	}
	f, _ = Lookup("spark")
	var tvs struct {
		TV []struct {
			Title string `xml:"title,attr"`
			Icon  string `xml:"iconsrc,attr"`
		} `xml:"webtv"`
	}
	if err := xml.Unmarshal([]byte(render(f, hostile)), &tvs); err != nil {
		t.Fatal(err)
	}
	if len(tvs.TV) != len(hostile) || tvs.TV[3].Title != hostile[3].Name || tvs.TV[3].Icon != hostile[3].Logo {
		t.Errorf("spark: %+v", tvs.TV)
	}
}

// The auto scripts run on the receiver as root. They are run here, with the
// receiver's folders in a temporary one: the list arrives as it is and no
// name runs anything.
func TestScriptsRunNothingOfAName(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, key := range []string{"enigma22_script", "enigma216_script", "octagon_script"} {
		f, ok := Lookup(key)
		if !ok {
			t.Fatal(key)
		}
		dir := t.TempDir()
		for _, d := range []string{"etc/enigma2", "var/freetvplus", "bin"} {
			if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		// the receiver's wget: the reload of the lists
		if err := os.WriteFile(filepath.Join(dir, "bin", "wget"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		script := render(f, hostile)
		// a name is a whole line of the feed: the word that ends the list is another one
		if key == "octagon_script" && !strings.Contains(script, "<<'IPTVOS_LIST_END_'\n") {
			t.Errorf("the list does not end on a word of its own:\n%s", script)
		}
		script = strings.NewReplacer("/etc/enigma2/", dir+"/etc/enigma2/", "/var/freetvplus/", dir+"/var/freetvplus/").Replace(script)
		cmd := exec.Command(sh)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(script)
		cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", key, err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "canary")); err == nil {
			t.Errorf("%s: a name ran a command", key)
		}
		of := byKey[f.Of]
		file := filepath.Join(dir, "etc/enigma2", of.FileName(vars))
		if key == "octagon_script" {
			file = filepath.Join(dir, "var/freetvplus/internettv.feed")
		}
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.ReplaceAll(render(of, hostile), "\r\n", "\n"); string(got) != want {
			t.Errorf("%s: the receiver's file is not the list:\n%s", key, got)
		}
		if strings.HasPrefix(key, "enigma") {
			tv, _ := os.ReadFile(filepath.Join(dir, "etc/enigma2/bouquets.tv"))
			if want := "#SERVICE 1:7:1:0:0:0:0:0:0:0:FROM BOUQUET \"" + of.FileName(vars) + "\" ORDER BY bouquet\n"; string(tv) != want {
				t.Errorf("%s: bouquets.tv %q", key, tv)
			}
		}
	}
}

func TestLookup(t *testing.T) {
	if f, ok := Lookup("nothing"); ok || f.Key != "m3u_plus" {
		t.Errorf("unknown type: %v %v", f.Key, ok)
	}
	if f, ok := Lookup("enigma22_script"); !ok || !f.Channels() {
		t.Error("enigma22_script lists channels only")
	}
	if f, _ := Lookup("enigma2"); f.FileName(Vars{Server: "My IPTV!"}) != "userbouquet.my_iptv.tv" || f.FileName(Vars{}) != "userbouquet.iptvos.tv" {
		t.Error("bouquet file names")
	}
	for _, f := range Offered() {
		if f.Hint != "file" && f.Hint != "bouquet" && f.Hint != "script" {
			t.Errorf("%s: hint %q", f.Key, f.Hint)
		}
	}
}
