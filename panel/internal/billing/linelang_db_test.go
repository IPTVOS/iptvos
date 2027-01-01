package billing

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestBoughtLineSpeaksTheBuyersLanguage: a line of a shop order has the
// customer's language, like a trial; without one the panel's default.
func TestBoughtLineSpeaksTheBuyersLanguage(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Any", 30, 1, 1000, 0)
	t.Cleanup(func() { e.exec(`DELETE FROM restream_packages WHERE name = 'Relay'`) })
	for lang, want := range map[string]string{"de": "de", "": "en", "xx": "en"} {
		e.exec(`UPDATE customers SET lang = $2 WHERE id = $1`, e.c.ID, lang)
		for _, kind := range []string{"line", "restream"} {
			o := &store.Order{Ref: randomToken(18), Kind: "line", LineKind: kind, PackageID: &pkg, Days: 30, CustomerID: &e.c.ID}
			if kind == "restream" {
				id := e.num(`INSERT INTO restream_packages (name, max_connections, price_cents) VALUES ('Relay', 1, 500) RETURNING id`)
				o.RestreamPackageID = &id
			}
			nu, err := e.s.newLine(e.ctx, o)
			if err != nil {
				t.Fatal(err)
			}
			if nu.LangPreference != want {
				t.Errorf("%s of a customer with %q: %q, want %q", kind, lang, nu.LangPreference, want)
			}
		}
	}
}
