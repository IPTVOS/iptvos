package supportbundle

import (
	"strings"
	"testing"
)

func TestSanitizer(t *testing.T) {
	s := NewSanitizer([]byte("key"))
	s.Add("line", "anna")
	s.Add("line", "secret pass phrase")
	s.Add("line", "ab") // too short to replace everywhere
	s.AddURL("provider", "http://u1:p1word@feed.example/live/pathuser/pathpass/1.ts?token=qtoken9")
	got := s.Text("anna and annabel; secret pass phrase; ab; u1 p1word pathuser pathpass qtoken9 at 192.0.2.4")
	for _, bad := range []string{"anna and", "secret pass", "p1word", "pathuser", "pathpass", "qtoken9", "192.0.2.4"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q left in %q", bad, got)
		}
	}
	if !strings.Contains(got, "annabel") || !strings.Contains(got, "; ab;") {
		t.Errorf("more than the known values was replaced: %q", got)
	}
	if a, b := s.Text("anna"), s.Text("x anna y"); !strings.Contains(b, a) || !strings.HasPrefix(a, "line-") {
		t.Errorf("placeholders differ: %q %q", a, b)
	}
	other := NewSanitizer([]byte("another panel"))
	other.Add("line", "anna")
	if other.Text("anna") == s.Text("anna") {
		t.Error("two panels give the same placeholder")
	}
	v := s.Value(map[string]any{"a": []any{"anna", 3.0, map[string]any{"b": "192.0.2.4"}}})
	if strings.Contains(strings.Join(flat(v), " "), "anna") || strings.Contains(strings.Join(flat(v), " "), "192.0.2.4") {
		t.Errorf("nested values: %v", v)
	}
}

// A line called "users" and a password "8080" are replaced where they stand as
// access data or as a name, not wherever a log says users or 8080.
func TestCommonWordsStay(t *testing.T) {
	s := NewSanitizer([]byte("key"))
	s.Add("line", "users")
	s.Add("line", "8080")
	s.Add("line", "timeout")
	if in := "table users on port 8080: timeout"; s.Text(in) != in {
		t.Errorf("%q became %q", in, s.Text(in))
	}
	if got := s.Text("GET /live/users/8080/12.ts"); strings.Contains(got, "users") || strings.Contains(got, "8080") {
		t.Errorf("access data stayed: %q", got)
	}
}

func flat(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, x := range t {
			out = append(out, flat(x)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, x := range t {
			out = append(out, flat(x)...)
		}
		return out
	}
	return nil
}
