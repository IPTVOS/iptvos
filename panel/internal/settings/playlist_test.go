package settings

import "testing"

func TestPlaylistURL(t *testing.T) {
	v := defaults()
	if v.PlaylistURLStyle != "xui" {
		t.Fatalf("default style %q", v.PlaylistURLStyle)
	}
	for _, c := range []struct{ style, user, pass, typ, output, want string }{
		{"xui", "u", "p", "m3u_plus", "ts", "https://tv.example/playlist/u/p/m3u_plus?output=ts"},
		{"xui", "u", "p", "enigma22_script", "", "https://tv.example/playlist/u/p/enigma22_script"},
		{"xui", "a/b", "p w?#&", "m3u", "hls", "https://tv.example/playlist/a%2Fb/p%20w%3F%23&/m3u?output=hls"},
		{"legacy", "u", "p", "m3u_plus", "ts", "https://tv.example/get.php?output=ts&password=p&type=m3u_plus&username=u"},
		{"legacy", "a/b", "p w&", "m3u", "", "https://tv.example/get.php?password=p+w%26&type=m3u&username=a%2Fb"},
	} {
		v.PlaylistURLStyle = c.style
		if got := v.PlaylistURL("https://tv.example/", c.user, c.pass, c.typ, c.output); got != c.want {
			t.Errorf("%s %q/%q: %s, want %s", c.style, c.user, c.pass, got, c.want)
		}
	}
	// Panels from before the setting have no value stored: the new style.
	v = defaults()
	v.apply(map[string]string{}, true)
	if v.PlaylistURLStyle != "xui" {
		t.Errorf("unset style %q", v.PlaylistURLStyle)
	}
}

func TestNormalizePlaylistURLStyle(t *testing.T) {
	for _, s := range []string{"xui", "legacy"} {
		if got, err := normalize("playlist_url_style", s); err != nil || got != s {
			t.Errorf("%s: %q %v", s, got, err)
		}
	}
	if _, err := normalize("playlist_url_style", "get.php"); err == nil {
		t.Error("unknown style accepted")
	}
	for _, p := range []string{"playlist", "play", "xmltv"} {
		if ValidAccessCode(p) {
			t.Errorf("%s accepted as an access code", p)
		}
	}
}
