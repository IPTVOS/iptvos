package account

import "testing"

// A line whose username is locked (too many wrong passwords, from any
// address) cannot be signed in to through the customer area either.
func TestLockedLogin(t *testing.T) {
	locked := func(name string) bool { return name == "alice" }
	cases := []struct {
		in   credentials
		want bool
	}{
		{credentials{Username: "alice", Password: "x"}, true},
		{credentials{Username: " alice ", Password: "x"}, true},
		{credentials{Username: "bob", Password: "x"}, false},
		{credentials{Username: "", Password: "x"}, false},
		{credentials{MAC: "00:1A:79:00:00:01", Code: "k", Username: "alice"}, false}, // MAG sign-in has its own limit
	}
	for _, c := range cases {
		if got := lockedLogin(c.in, locked); got != c.want {
			t.Errorf("%+v: %v, want %v", c.in, got, c.want)
		}
	}
}
