package confedit

import "testing"

func TestSet(t *testing.T) {
	cases := []struct{ in, key, val, want string }{
		{`{"a": 1, "main": {"x": "y"}}`, "vod", `{"l":"/v"}`, `{"vod": {"l":"/v"}, "a": 1, "main": {"x": "y"}}`},
		{" {  }\n", "vod", `1`, " {\"vod\": 1  }\n"},
		{`{"a": 1,  "vod" :  {"old": true} , "b": [1]}`, "vod", `{"new":1}`, `{"a": 1,  "vod" :  {"new":1} , "b": [1]}`},
		{`{"vod": null}`, "vod", `{}`, `{"vod": {}}`},
		{`{"vod": 1, "vod": 2}`, "vod", `3`, `{"vod": 1, "vod": 3}`},     // the last, as encoding/json reads it
		{`{"x": {"vod": 1}}`, "vod", `2`, `{"vod": 2, "x": {"vod": 1}}`}, // top level only
	}
	for _, c := range cases {
		got, err := Set([]byte(c.in), c.key, []byte(c.val))
		if err != nil || string(got) != c.want {
			t.Errorf("Set(%q): %q %v, want %q", c.in, got, err, c.want)
		}
		if v, err := Get(got, c.key); err != nil || string(v) != c.val {
			t.Errorf("Get after Set(%q): %q %v", c.in, v, err)
		}
	}
	if v, err := Get([]byte(`{"a": 1}`), "vod"); err != nil || v != nil {
		t.Fatalf("missing: %q %v", v, err)
	}
	for _, bad := range []string{``, `[]`, `null`, `{"a": 1`, `{"a": 1} x`, `"s"`} {
		if _, err := Set([]byte(bad), "vod", []byte(`1`)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := Set([]byte(`{}`), "vod", []byte(`{`)); err == nil {
		t.Error("a broken value accepted")
	}
}

func TestCaseVariant(t *testing.T) {
	for _, in := range []string{`{"Vod": {}}`, `{"vod": 1, "VOD": 2}`} {
		if _, err := Get([]byte(in), "vod"); err == nil {
			t.Errorf("Get %s accepted", in)
		}
		if _, err := Set([]byte(in), "vod", []byte(`1`)); err == nil {
			t.Errorf("Set %s accepted", in)
		}
	}
}
