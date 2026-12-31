package admin

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/statuspage"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStatusPageGuide: the guide is out of order on the public page when what
// players get has no programmes ahead – not after a failed or missed import
// while it still has some, not when nothing is known of it, and not for a
// source whose subscription or trial ended.
func TestStatusPageGuide(t *testing.T) {
	ctx, st := epgTestStore(t)
	pool := st.Pool()
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Status test'`) }
	clean()
	defer clean()
	h := testHandler(t)
	h.st = st
	name, url := "Status test", "http://epg.example/s"
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &url})
	if err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		until     any // from now; nil = not known
		lastError string
		offset    int
		want      statuspage.Result
	}{
		"fine":                               {"3 days", "", 0, statuspage.ResultOK},
		"imports fail, guide left":           {"3 days", "download failed: 503", 0, statuspage.ResultOK},
		"imports fail, guide run out":        {"-1 hour", "download failed: 503", 0, statuspage.ResultDegraded},
		"run out, but later by its offset":   {"-1 hour", "", 120, statuspage.ResultOK},
		"not known, old error (an update)":   {nil, "download failed: 503", 0, statuspage.ResultOK},
		"the trial ended, its guide ran out": {"-1 hour", epg.ErrNotEntitled.Error(), 0, statuspage.ResultOK},
	} {
		if _, err := pool.Exec(ctx, `UPDATE epg_sources SET guide_until = now() + $2::text::interval, last_error = $3, time_offset = $4,
			last_ok_at = NULL, last_fetched_at = now() - interval '9 days' WHERE id = $1`, src.ID, c.until, c.lastError, c.offset); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, p := range h.statusProbes(ctx) {
			if p.key == "epg" {
				found = true
				if p.result != c.want {
					t.Errorf("%s: %v (%s), want %v", what, p.result, p.why, c.want)
				}
			}
		}
		if !found {
			t.Fatal("the guide is not checked")
		}
	}
}
