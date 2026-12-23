package words

import (
	"errors"
	"regexp"
	"testing"
)

func TestList(t *testing.T) {
	if len(List) < 200 {
		t.Fatalf("%d words", len(List))
	}
	re := regexp.MustCompile(`^[a-z]{4,9}$`)
	seen := map[string]bool{}
	for _, w := range List {
		if !re.MatchString(w) || seen[w] {
			t.Errorf("bad or repeated word %q", w)
		}
		seen[w] = true
	}
}

var nameRe = regexp.MustCompile(`^([a-z]{4,9})([0-9]{1,5})$`)

// TestName: a word, then fewer digits the longer the word.
func TestName(t *testing.T) {
	for range 2000 {
		n := Name()
		m := nameRe.FindStringSubmatch(n)
		if m == nil || len(n) > 16 {
			t.Fatalf("bad name %q", n)
		}
		lo, hi := digitRange(len(m[1]))
		if d := len(m[2]); d < lo || d > hi {
			t.Fatalf("%q: %d digits for a %d-letter word", n, d, len(m[1]))
		}
	}
	if lo, hi := digitRange(5); lo != 3 || hi != 5 {
		t.Error("5 letters:", lo, hi)
	}
	if lo, hi := digitRange(7); lo != 2 || hi != 3 {
		t.Error("7 letters:", lo, hi)
	}
	if lo, hi := digitRange(8); lo != 1 || hi != 2 {
		t.Error("8 letters:", lo, hi)
	}
}

func TestFreeName(t *testing.T) {
	// The first two names are taken: the third comes back.
	var asked []string
	n, err := FreeName(5, func(s string) (bool, error) {
		asked = append(asked, s)
		return len(asked) <= 2, nil
	})
	if err != nil || len(asked) != 3 || n != asked[2] {
		t.Fatalf("%q %v after %v", n, err, asked)
	}

	calls := 0
	if _, err := FreeName(4, func(string) (bool, error) { calls++; return true, nil }); !errors.Is(err, ErrExhausted) || calls != 4 {
		t.Fatalf("all taken: %v after %d", err, calls)
	}

	boom := errors.New("db down")
	if _, err := FreeName(4, func(string) (bool, error) { return false, boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
}
