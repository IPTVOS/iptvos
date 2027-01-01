package agent

import (
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/record"
)

func TestWholePart(t *testing.T) {
	rec := func(start, dur int64) record.Rec { return record.Rec{Start: start * 1000, Wall: dur * 1000} }
	for name, c := range map[string]struct {
		first int64
		recs  []record.Rec
		want  error // nil: kept; errAny: some error
	}{
		"whole":                 {0, []record.Rec{rec(98, 52), rec(150, 60)}, nil},
		"nothing":               {0, nil, errNothingRecorded},
		"start deleted":         {101, []record.Rec{rec(101, 99)}, errPartDeleted},
		"a small gap":           {0, []record.Rec{rec(100, 50), rec(159, 41)}, nil},
		"a gap at the start":    {0, []record.Rec{rec(105, 95)}, nil},
		"a large gap":           {0, []record.Rec{rec(100, 50), rec(161, 39)}, errAny},
		"the outside is no use": {0, []record.Rec{rec(0, 150), rec(165, 135)}, errAny},
	} {
		err := wholePart(c.first*1000, c.recs, 100_000, 200_000)
		if (err == nil) != (c.want == nil) || c.want != nil && c.want != errAny && !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

var errAny = errors.New("any")
