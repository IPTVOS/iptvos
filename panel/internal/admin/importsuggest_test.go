package admin

import (
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestSuggestBouquetsByGroupName(t *testing.T) {
	none := readBouquets(nil)
	for _, c := range []struct {
		name, typ string
		want      string // new bouquet, "" for no suggestion
	}{
		{"DE | Allgemein", "live", "Germany"},
		{"DE.General", "live", "Germany"},
		{"&#x20;DE.General", "live", "Germany"},
		{"DE: General", "live", "Germany"},
		{"De: General", "live", "Germany"},
		{"DEUTSCH - ALLGEMEIN", "live", "Germany"},
		{"|DE| Sport", "live", "Germany"},
		{"[DE] Sport", "live", "Germany"},
		{"🇩🇪 Sport", "live", "Germany"},
		{"Österreich", "live", "Austria"},
		{"ITALIA Sky", "live", "Italy"},
		{"Sky Italia", "live", "Italy"},
		{"IT Sky", "live", "Italy"},
		{"TÜRKİYE ULUSAL", "live", "Turkey"},
		{"EX-YU | Sport", "live", "Ex-Yu"},
		{"UK | Sports", "live", "United Kingdom"},
		{"In Cinemas Now", "live", ""}, // "In" is not India here
		{"IN CINEMA", "live", ""},      // nor in capitals
		{"IN CINEMAS", "vod", "Movies"},
		{"NO SIGNAL", "live", ""},
		{"BE IN SPORTS", "live", ""},
		{"AT&T", "live", ""},
		{"AL JAZEERA", "live", ""},
		{"IN | Hindi", "live", "India"}, // before a separator it is the code
		{"NO: Sport", "live", "Norway"},
		{"US | News", "live", "United States"},
		{"Sports", "live", ""},
		{"IT | Serie A", "live", "Italy"}, // football, not series
		{"IT | Film", "vod", "Movies"},
		{"MOVI", "vod", "Movies"},
		{"SERIE", "vod", "Series"},
		{"SERIJE", "vod", "Series"},
		{"EXYU | Serije", "vod", "Series"},
		{"XXX | Adult", "live", "Adult"},
		{"DE | XXX", "live", "Adult"}, // never the country bouquet
	} {
		got := suggestBouquets(&previewGroup{Name: c.name, Type: c.typ}, none)
		switch {
		case c.want == "" && got != nil:
			t.Errorf("%q: want no suggestion, got %+v", c.name, got)
		case c.want != "" && (got == nil || got.New != c.want || len(got.IDs) > 0):
			t.Errorf("%q: want new %q, got %+v", c.name, c.want, got)
		}
	}
}

func TestSuggestBouquetsTicksExisting(t *testing.T) {
	bqs := readBouquets([]store.Bouquet{
		{ID: 1, Name: "Italia"}, {ID: 2, Name: "VOD"}, {ID: 3, Name: "Serien"},
		{ID: 4, Name: "DE"}, {ID: 5, Name: "Adult"}, {ID: 6, Name: "France Basic"}, {ID: 7, Name: "France Premium"},
		{ID: 8, Name: "Turkey Movies"}, {ID: 9, Name: "Türkiye"},
	})
	for _, c := range []struct {
		name, typ string
		ids       []int
		new       string
	}{
		{"ITALIA Sky", "live", []int{1}, ""},
		{"DE | Allgemein", "live", []int{4}, ""},
		{"IT | Film", "vod", []int{2, 1}, ""},  // VOD bouquet and the country's
		{"SERIJE", "vod", []int{3}, ""},        // series bouquet before VOD
		{"TR | Filmler", "vod", []int{8}, ""},  // "Turkey Movies" is both
		{"FR | General", "live", nil, ""},      // two France bouquets: no guess, no new one
		{"ES | General", "live", nil, "Spain"}, // none yet
		{"DE | XXX", "live", []int{5}, ""},     // adult only
		{"18+ Adults Only", "vod", []int{5}, ""},
	} {
		checkSuggest(t, bqs, c.name, c.typ, c.ids, c.new)
	}
}

func TestSuggestBouquetsNoGuessWhenAmbiguous(t *testing.T) {
	bqs := readBouquets([]store.Bouquet{
		{ID: 1, Name: "Germany"}, {ID: 2, Name: "DE"}, {ID: 3, Name: "Italy"}, {ID: 4, Name: "Italia"},
		{ID: 5, Name: "Movies"}, {ID: 6, Name: "Filme"}, {ID: 7, Name: "Italy Movies Basic"}, {ID: 8, Name: "Italy Movies Premium"},
	})
	for _, c := range []struct {
		name, typ string
		ids       []int
		new       string
	}{
		{"DE | Allgemein", "live", nil, ""}, // "Germany" and "DE"
		{"IT | Serie A", "live", nil, ""},   // "Italy" and "Italia"
		{"FR | Film", "vod", nil, "France"}, // "Movies" and "Filme": no movies bouquet, no new one
		{"IT | Film", "vod", nil, ""},       // two "Italy Movies …"
	} {
		checkSuggest(t, bqs, c.name, c.typ, c.ids, c.new)
	}
	// the review must not take them for unrecognized groups (and put them into the bouquet for those)
	for _, name := range []string{"DE | Allgemein", "IT | Serie A"} {
		if s := suggestBouquets(&previewGroup{Name: name, Type: "live"}, bqs); s == nil || !s.Ambiguous {
			t.Errorf("%q: want ambiguous, got %+v", name, s)
		}
	}
	adult := readBouquets([]store.Bouquet{{ID: 1, Name: "Adult"}, {ID: 2, Name: "XXX"}})
	if s := suggestBouquets(&previewGroup{Name: "XXX | Hot", Type: "live"}, adult); s == nil || !s.Ambiguous {
		t.Errorf("two adult bouquets: want ambiguous, got %+v", s)
	}
}

func checkSuggest(t *testing.T, bqs []readBouquet, name, typ string, wantIDs []int, wantNew string) {
	t.Helper()
	got := suggestBouquets(&previewGroup{Name: name, Type: typ}, bqs)
	var ids []int
	var nb string
	if got != nil {
		ids, nb = got.IDs, got.New
	}
	if !slices.Equal(ids, wantIDs) || nb != wantNew {
		t.Errorf("%q: want %v %q, got %v %q", name, wantIDs, wantNew, ids, nb)
	}
}
