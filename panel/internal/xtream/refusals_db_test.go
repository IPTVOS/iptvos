package xtream

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// fullEngine has no connection left for any line.
type fullEngine struct{}

func (fullEngine) PlayURL(context.Context, int64, int, string, int64, bool) (string, bool, error) {
	return "", true, nil
}

func (fullEngine) VODPlayURL(context.Context, int64, int, string, int64, int64, bool) (string, bool, bool, error) {
	return "", true, true, nil
}

func (fullEngine) TimeshiftURL(context.Context, int64, int, string, int64, time.Time, int, bool) (string, bool, error) {
	return "", true, nil
}

// A line's refusals name the connection limit, and every refusal names the
// address it came from.
func TestRefusalsAreKept(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	id := p.channel("full", 3, true)
	last := func(line int64) string {
		t.Helper()
		d := p.h.c.Denials(ctx, line)
		if len(d) != 1 {
			return fmt.Sprintf("%d refusals", len(d))
		}
		return d[0].Reason + " " + d[0].IP
	}
	const ip = "192.0.2.1" // httptest's client

	p.h.SetStreamEngine(fullEngine{})
	start := time.Now().Add(-2 * time.Hour).UTC().Format("2006-01-02:15-04")
	for name, path := range map[string]string{"live": "/live/%s/pw/%d.m3u8", "catch-up": "/timeshift/%s/pw/60/" + start + "/%d.m3u8"} {
		u := p.line("line", "pw", id)
		if w := p.do("GET", fmt.Sprintf(path, u.Username, id), nil); w.Code == http.StatusFound {
			t.Fatalf("%s: %d", name, w.Code)
		}
		if got := last(u.ID); got != "max_connections "+ip {
			t.Errorf("%s: %q", name, got)
		}
	}

	wrong := p.line("line", "pw", id)
	p.do("GET", fmt.Sprintf("/live/%s/other/%d.m3u8", wrong.Username, id), nil)
	if got := last(wrong.ID); got != "wrong_password "+ip {
		t.Errorf("wrong password: %q", got)
	}
	old := p.line("line", "pw", id)
	if _, err := p.pool.Exec(ctx, `UPDATE users SET exp_date = now() - interval '1 day' WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	p.do("GET", fmt.Sprintf("/live/%s/pw/%d.m3u8", old.Username, id), nil)
	if got := last(old.ID); got != "expired "+ip {
		t.Errorf("expired: %q", got)
	}
}
