package webhooks

import (
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestEventsFor: what each kind of account may ask for.
func TestEventsFor(t *testing.T) {
	has := func(a *store.Admin, e string) bool { return slices.Contains(EventsFor(a), e) }
	if got := EventsFor(nil); !slices.Equal(got, Events) {
		t.Errorf("the panel's own: %v", got)
	}
	if got := EventsFor(&store.Admin{Role: "admin"}); !slices.Equal(got, Events) {
		t.Errorf("admin: %v", got)
	}
	r := &store.Admin{Role: store.RoleReseller}
	for _, e := range teamOnly {
		if has(r, e) {
			t.Errorf("a reseller gets %s", e)
		}
	}
	if !has(r, "ticket.created") || !has(r, "line.created") {
		t.Errorf("reseller: %v", EventsFor(r))
	}
	s := &store.Admin{Role: "staff", Permissions: map[string]string{"channels": "read"}}
	if !has(s, "channel.up") || has(s, "server.up") || has(s, "ticket.answered") || !has(s, "line.created") {
		t.Errorf("staff: %v", EventsFor(s))
	}
}
