package admin

import "testing"

// TestPackagePatchShopFields: a PATCH with one or some of a package's shop
// fields saves them and leaves the others alone.
func TestPackagePatchShopFields(t *testing.T) {
	e := newLineEnv(t)
	owner := e.account("pkgpatch", "owner", 0)
	id := e.pkg("patch", 1, 1)
	for _, body := range []string{`{"badge":"New"}`, `{"tagline":"For two"}`, `{"compare_cents":999}`, `{"first_only":true}`, `{"features":"One"}`} {
		if c := e.call(e.h.updatePackage, owner, "PATCH", int64(id), body, nil); c != 200 {
			t.Fatalf("%s: %d", body, c)
		}
	}
	p, err := e.st.PackageByID(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Badge != "New" || p.Tagline != "For two" || p.CompareCents != 999 || !p.FirstOnly || p.RenewOnly || p.Features != "One" {
		t.Errorf("stored: badge %q, tagline %q, compare %d, first %v, renew %v, features %q", p.Badge, p.Tagline, p.CompareCents, p.FirstOnly, p.RenewOnly, p.Features)
	}
	if c := e.call(e.h.updatePackage, owner, "PATCH", int64(id), `{"first_only":false,"renew_only":true}`, nil); c != 200 {
		t.Fatalf("renewals only: %d", c)
	}
	if p, err = e.st.PackageByID(e.ctx, id); err != nil || p.FirstOnly || !p.RenewOnly || p.Badge != "New" {
		t.Errorf("then: first %v, renew %v, badge %q, %v", p.FirstOnly, p.RenewOnly, p.Badge, err)
	}
}
