package subtitles

import "testing"

// TestBudget: what the panel takes by itself in a day stays below the
// account's limit and leaves downloads for use by hand.
func TestBudget(t *testing.T) {
	for _, x := range []struct {
		budget, reserve, limit int
		auto, keep             int
	}{
		{0, 0, 20, 10, 5},      // a free account: half, five kept
		{0, 0, 1000, 500, 100}, // a VIP account: half, a tenth kept
		{900, 300, 1000, 700, 300},
		{50, 0, 20, 15, 5}, // more than the account has: what is left after the kept ones
		{0, 0, 5, 0, 5},    // an account of five: all kept for use by hand
		{10, 3, 0, 10, 3},  // the limit is not known yet
	} {
		if auto, keep := budget(Config{Budget: x.budget, Reserve: x.reserve}, x.limit); auto != x.auto || keep != x.keep {
			t.Errorf("budget %d, reserve %d, limit %d: %d by itself, %d kept; want %d, %d", x.budget, x.reserve, x.limit, auto, keep, x.auto, x.keep)
		}
	}
}

// TestLanguages: every language has a track code, each code once, and the
// other names of a language in files are the same language.
func TestLanguages(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range Languages {
		if len(l[0]) < 2 || len(l[1]) != 3 || seen[l[0]] {
			t.Errorf("%v", l)
		}
		seen[l[0]] = true
	}
	for in, want := range map[string]string{"de": "ger", "deu": "ger", "GER": "ger", "pt-br": "por", "pob": "por", "zho": "chi", "en": "eng", "xyz": "xyz", "": ""} {
		if got := trackOf(in); got != want {
			t.Errorf("trackOf(%q) = %q, want %q", in, got, want)
		}
	}
	if Track("xx") != "" || Track("tr") != "tur" {
		t.Error("Track")
	}
}
