package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestEPGSourceAddress: the read-only role sees where a guide comes from, the
// login in its address only who works with the sources.
func TestEPGSourceAddress(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	name, u := "Guide", "http://epg.example.com/xmltv.php?username=u1&password=p1"
	src, err := h.st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &u})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.st.DeleteEPGSource(ctx, src.ID) })
	for role, want := range map[string]string{"viewer": `"url":"http://epg.example.com/…"`, "admin": `username=u1`} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/admin/epg/sources", nil)
		h.listEPGSources(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: role, Admin: &store.Admin{Username: "ann", Role: role}})))
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %s", role, w.Body)
		}
	}
}
