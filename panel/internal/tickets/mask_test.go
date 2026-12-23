package tickets

import "testing"

func TestMask(t *testing.T) {
	cases := []struct{ in, want string }{
		{"my password: hunter22 please help", "my password: •••••• please help"},
		{"Passwort=Geheim123", "Passwort=••••••"},
		{"http://tv.example.com/get.php?username=bob&password=s3cret&type=m3u", "http://tv.example.com/get.php?username=bob&password=••••••&type=m3u"},
		{"http://tv.example.com:8080/live/bob/s3cret/123.ts", "http://tv.example.com:8080/live/bob/••••••/123.ts"},
		{"https://tv.example.com:443/playlist/bob/s3cret/m3u_plus?output=ts", "https://tv.example.com:443/playlist/bob/••••••/m3u_plus?output=ts"},
		{"the code is XyZ987 ok", "the code is •••••• ok"}, // the line's own password
		{"nothing secret here", "nothing secret here"},
	}
	for _, c := range cases {
		got, _ := Mask(c.in, "XyZ987")
		if got != c.want {
			t.Errorf("%q → %q, want %q", c.in, got, c.want)
		}
	}
	if _, m := Mask("hello"); m {
		t.Error("nothing masked must report false")
	}
}
