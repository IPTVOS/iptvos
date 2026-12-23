package store_test

import (
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestWebhooksFor: which hooks receive an event of a line – the team's
// (always), the owner's and those of the accounts above it, never another
// reseller's; a hook with an event list only gets those events.
func TestWebhooksFor(t *testing.T) {
	st, pool, ctx := sfDB(t)
	staff := account(t, ctx, pool, "ops", "admin", nil, 0)
	top := account(t, ctx, pool, "top", store.RoleReseller, nil, 0)
	sub := account(t, ctx, pool, "sub", store.RoleReseller, &top, 0)
	other := account(t, ctx, pool, "other", store.RoleReseller, nil, 0)
	hook := func(account *int64, events ...string) int64 {
		w, err := st.SaveWebhook(ctx, 0, store.Webhook{AccountID: account, URL: "https://hooks.example.com/x", SecretEnc: "x", Events: events, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	panel, team := hook(nil), hook(&staff)
	topH, subH, otherH := hook(&top), hook(&sub), hook(&other)
	onlyCredits := hook(&sub, "credits.low")
	ids := func(event string, owner *int64) []int64 {
		list, err := st.WebhooksFor(ctx, event, owner)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, w := range list {
			out = append(out, w.ID)
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		name  string
		event string
		owner *int64
		want  []int64
	}{
		{"a sub-reseller's line", "line.created", &sub, []int64{panel, team, topH, subH}},
		{"a reseller's line", "line.created", &top, []int64{panel, team, topH}},
		{"an operator line", "line.created", nil, []int64{panel, team}},
		{"another reseller's line", "line.created", &other, []int64{panel, team, otherH}},
		{"an event list", "credits.low", &sub, []int64{panel, team, topH, subH, onlyCredits}},
	} {
		if got := ids(c.event, c.owner); !slices.Equal(got, c.want) {
			t.Errorf("%s: hooks %v, want %v", c.name, got, c.want)
		}
	}
}
