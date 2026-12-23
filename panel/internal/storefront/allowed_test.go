package storefront

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestOpen: a published storefront is open, a draft or none is not.
func TestOpen(t *testing.T) {
	pub, draft := &store.Storefront{Status: "published"}, &store.Storefront{Status: "draft"}
	if !Open(pub) || Open(draft) || Open(nil) {
		t.Fatal("only a published storefront is open")
	}
}
