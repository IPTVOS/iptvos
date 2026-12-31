package lastuse

import (
	"context"
	"errors"
	"testing"
	"time"
)

type mem struct {
	v      map[string]string
	writes int
}

func (m *mem) Setting(_ context.Context, k, def string) (string, error) {
	if v, ok := m.v[k]; ok {
		return v, nil
	}
	return def, nil
}
func (m *mem) SetSetting(_ context.Context, k, v string) error { m.v[k] = v; m.writes++; return nil }

func TestTracker(t *testing.T) {
	ctx, st := context.Background(), &mem{v: map[string]string{}}
	tr, now := New(st), time.Now()
	tr.now = func() time.Time { return now }
	for range 5 {
		tr.Note(TMDB, nil, "")
		now = now.Add(time.Minute)
	}
	if u := tr.Last(ctx, TMDB); u.OKAt == nil || u.Error != "" || st.writes != 1 {
		t.Fatalf("five uses that worked: %+v, %d writes", u, st.writes)
	}
	tr.Note(TMDB, errors.New("refused"), "key")
	tr.Note(TMDB, context.Canceled, "")
	if u := New(st).Last(ctx, TMDB); u.Error != "refused" || u.Problem != "key" || u.ErrorAt == nil || u.OKAt == nil {
		t.Fatalf("after a restart: %+v", u)
	}
	tr.Note(TMDB, nil, "")
	if u := New(st).Last(ctx, TMDB); u.Error != "" || u.Problem != "" || u.ErrorAt == nil {
		t.Fatalf("works again: %+v", u)
	}
	tr.Note(TMDB, errors.New("refused"), "")
	tr.Forget(ctx, TMDB)
	if u := New(st).Last(ctx, TMDB); u.Error != "" {
		t.Fatalf("set up anew: %+v", u)
	}
	var none *Tracker
	none.Note(TMDB, nil, "")
	if none.Last(ctx, TMDB).Error != "" {
		t.Fatal("no tracker")
	}
}
