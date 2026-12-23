package requests

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

func TestNewSeason(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		seasons []tmdb.SeasonInfo
		want    bool
	}{
		{[]tmdb.SeasonInfo{{Number: 1, AirDate: "2024-01-01"}, {Number: 2, AirDate: "2026-10-01"}}, true},
		{[]tmdb.SeasonInfo{{Number: 1, AirDate: "2026-10-01"}}, false},              // a first season is a new series
		{[]tmdb.SeasonInfo{{Number: 0, AirDate: "2026-10-01"}}, false},              // specials
		{[]tmdb.SeasonInfo{{Number: 2, AirDate: "2026-12-01"}}, false},              // announced, not started
		{[]tmdb.SeasonInfo{{Number: 3, AirDate: "2025-01-01"}, {Number: 4}}, false}, // old, and no date
	} {
		if got := newSeason(c.seasons, now); got != c.want {
			t.Errorf("%+v: %v", c.seasons, got)
		}
	}
}
