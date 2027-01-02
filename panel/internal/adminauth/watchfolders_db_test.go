package adminauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestWatchFolderRights: who reaches the Watch Folders of the stream
// servers (paths on a server's disk) through the guard they are served
// behind (server.go: Protect("admin")): the owner, admins and staff with
// the library's right; staff read with "read" only. Resellers and the
// Viewer role get nothing, not even the list.
func TestWatchFolderRights(t *testing.T) {
	s, _, mk := sessionService(t)
	ctx := context.Background()
	reached := 0
	h := s.Protect("admin", func(w http.ResponseWriter, r *http.Request) { reached++; w.WriteHeader(http.StatusNoContent) })
	staff := func(name string, perms map[string]string) *store.Admin {
		a := mk(name, "staff")
		if err := s.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		a.Permissions = perms
		return a
	}
	type want struct{ read, write int }
	ok, no := http.StatusNoContent, http.StatusForbidden
	for _, c := range []struct {
		name string
		a    *store.Admin
		want want
	}{
		{"owner", mk("wf-own", "owner"), want{ok, ok}},
		{"admin", mk("wf-adm", "admin"), want{ok, ok}},
		{"staff with the library", staff("wf-lib", map[string]string{"vod": "write"}), want{ok, ok}},
		{"staff reading the library", staff("wf-read", map[string]string{"vod": "read"}), want{ok, no}},
		{"staff with the servers only", staff("wf-srv", map[string]string{"servers": "write", "channels": "write"}), want{no, no}},
		{"staff without rights", staff("wf-none", nil), want{no, no}},
		{"viewer", mk("wf-view", "viewer"), want{no, no}},
		{"reseller", mk("wf-res", store.RoleReseller), want{no, no}},
	} {
		w := httptest.NewRecorder()
		if _, err := s.newSession(ctx, w, httptest.NewRequest("POST", "/api/auth/login", nil), c.a); err != nil {
			t.Fatal(err)
		}
		cookie := w.Result().Cookies()[0]
		for _, q := range []struct {
			method, path string
			want         int
		}{
			{"GET", "/api/admin/vod/watch-folders", c.want.read},
			{"GET", "/api/admin/vod/watch-folders/dirs?server_id=1&path=", c.want.read},
			{"POST", "/api/admin/vod/watch-folders", c.want.write},
			{"PUT", "/api/admin/vod/watch-folders/1", c.want.write},
			{"DELETE", "/api/admin/vod/watch-folders/1", c.want.write},
			{"POST", "/api/admin/vod/watch-folders/scan", c.want.write},
		} {
			r := httptest.NewRequest(q.method, q.path, nil)
			r.AddCookie(cookie)
			r.Header.Set(csrfHeader, "iptvos")
			rec := httptest.NewRecorder()
			before := reached
			h(rec, r)
			if rec.Code != q.want || (reached > before) != (q.want == ok) {
				t.Errorf("%s: %s %s: %d, want %d", c.name, q.method, q.path, rec.Code, q.want)
			}
		}
	}
}
