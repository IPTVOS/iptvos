package site

import (
	"crypto/rand"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// A/B tests of a hero: half of the visitors see variant B. The variant a
// visitor got is kept in a cookie for 30 days, so the page stays the same
// for them; the checkout sends the cookie along with the order, which is
// how a paid order is counted for a variant.

const (
	abCookie = "sf_ab"
	abMaxAge = 30 * 24 * time.Hour
	abKeep   = 4 // tests remembered per visitor (what the checkout accepts)
)

var abTestRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// parseAB reads the cookie ("hero-1:b.hero-2:a": no character a cookie
// would have to quote) into test → variant.
func parseAB(v string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(v, ".") {
		test, variant, ok := strings.Cut(strings.TrimSpace(part), ":")
		if ok && abTestRe.MatchString(test) && (variant == "a" || variant == "b") && len(out) < abKeep*2 {
			out[test] = variant
		}
	}
	return out
}

// formatAB writes the cookie value, tests in a stable order.
func formatAB(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+":"+m[k])
	}
	return strings.Join(parts, ".")
}

// assignAB gives every test of a page a variant: the one the visitor has
// already, else a new one from coin. It returns the variants of the page's
// tests, the map to remember (the page's tests first; older ones are dropped
// beyond abKeep) and whether the cookie has to be set.
func assignAB(have map[string]string, tests []string, coin func() bool) (page, keep map[string]string, changed bool) {
	page, keep = map[string]string{}, map[string]string{}
	for _, t := range tests {
		v, ok := have[t]
		if !ok {
			v = "a"
			if coin() {
				v = "b"
			}
			changed = true
		}
		page[t] = v
		if len(keep) < abKeep {
			keep[t] = v
		}
	}
	rest := make([]string, 0, len(have))
	for t := range have {
		if _, ok := page[t]; !ok {
			rest = append(rest, t)
		}
	}
	sort.Strings(rest)
	for _, t := range rest {
		if len(keep) >= abKeep {
			changed = true // one fell out
			break
		}
		keep[t] = have[t]
	}
	return page, keep, changed
}

// coin is a fair coin.
func coin() bool {
	var b [1]byte
	_, _ = rand.Read(b[:])
	return b[0]&1 == 1
}

// abTests lists the ids of the heroes of a page that run a test.
func abTests(p *store.StorefrontPage) []string {
	var out []string
	for _, sec := range p.Sections {
		if sec.Type != "hero" || sec.Hidden {
			continue
		}
		v, err := storefront.Decode(sec)
		if err != nil {
			continue
		}
		if h := v.(*storefront.Hero); h.AB && h.B != nil && abTestRe.MatchString(sec.ID) {
			out = append(out, sec.ID)
		}
	}
	return out
}

// setABCookie remembers the visitor's variants. The cookie is readable by
// the shop's script: the checkout sends it with the order.
func setABCookie(w http.ResponseWriter, r *http.Request, m map[string]string) {
	http.SetCookie(w, &http.Cookie{Name: abCookie, Value: formatAB(m), Path: "/", MaxAge: int(abMaxAge / time.Second),
		SameSite: http.SameSiteLaxMode, Secure: httpx.IsHTTPS(r)})
}
