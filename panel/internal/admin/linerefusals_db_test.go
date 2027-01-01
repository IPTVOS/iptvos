package admin

import (
	"net/http"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
)

// The IP history of a line also says why it was refused lately – to its
// reseller too, never to another one.
func TestLineIPsRefusals(t *testing.T) {
	e := newLineEnv(t)
	mine, other := e.account("mine", "reseller", 0), e.account("other", "reseller", 0)
	id := e.line("refused", mine, e.pkg("p", 1, 1), 1, 30)
	e.c.RecordDenial(e.ctx, id, "max_connections", "198.51.100.7")
	var out struct {
		Denials []cache.Denial `json:"denials"`
	}
	if c := e.call(e.h.lineIPs, mine, "GET", id, "", &out); c != http.StatusOK || len(out.Denials) != 1 ||
		out.Denials[0].Reason != "max_connections" || out.Denials[0].IP != "198.51.100.7" {
		t.Fatalf("%d %+v", c, out)
	}
	if c := e.call(e.h.lineIPs, other, "GET", id, "", nil); c == http.StatusOK {
		t.Fatal("another reseller sees the line's refusals")
	}
}
