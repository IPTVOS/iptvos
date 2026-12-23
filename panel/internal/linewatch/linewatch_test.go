package linewatch

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/settings"
)

func TestOver(t *testing.T) {
	cases := []struct {
		maxIPs, maxCountries, ips, countries int
		want                                 bool
	}{
		{10, 2, 10, 2, false}, // at the limit is fine
		{10, 2, 11, 1, true},
		{10, 2, 3, 3, true},
		{0, 2, 500, 1, false}, // IP rule off
		{10, 0, 2, 40, false}, // country rule off
		{0, 0, 999, 99, false},
	}
	for _, c := range cases {
		v := &settings.Values{ShareMaxIPs: c.maxIPs, ShareMaxCountries: c.maxCountries}
		if got := Over(v, c.ips, c.countries); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}
