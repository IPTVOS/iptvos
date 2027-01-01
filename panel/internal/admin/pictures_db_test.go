package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestLivePictureRights: the pictures are open to who may read the channel
// list and to nobody else, and no cache keeps them.
func TestLivePictureRights(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	h.cfg.SessionTTL = time.Hour
	if h.guard, err = adminauth.New(h.cfg, h.st, c, h.b, h.log, nil); err != nil {
		t.Fatal(err)
	}
	h.engine2 = &fakeEngine2{pics: map[int64][]byte{5: []byte("\xff\xd8\xffpicture")}}
	mux := http.NewServeMux()
	h.registerPreview(mux)
	mux.HandleFunc("GET /api/admin/streams", h.protect(h.listStreams))

	sfx := words.Digits(8)
	session := func(name, role string, perms map[string]string) string {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		if err := c.KVSet(ctx, "as:"+secure.HashToken(name+sfx), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return name + sfx
	}
	get := func(tok, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if tok != "" {
			r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: tok})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for name, who := range map[string]struct {
		tok  string
		want int
	}{
		"owner":           {session("powner", "owner", nil), http.StatusOK},
		"viewer":          {session("pviewer", "viewer", nil), http.StatusOK},
		"channels, read":  {session("pchan", "staff", map[string]string{"channels": "read"}), http.StatusOK},
		"another area":    {session("pbill", "staff", map[string]string{"billing": "write"}), http.StatusForbidden},
		"reseller":        {session("pres", "reseller", nil), http.StatusForbidden},
		"nobody":          {"", http.StatusUnauthorized},
		"a stale session": {"gone" + sfx, http.StatusUnauthorized},
	} {
		for _, path := range []string{"/api/admin/streams", "/api/admin/streams/pictures", "/api/admin/streams/5/picture"} {
			w := get(who.tok, path)
			if w.Code != who.want {
				t.Errorf("%s: %s %d, want %d", name, path, w.Code, who.want)
			}
			if w.Code != http.StatusOK && w.Header().Get("Content-Type") == "image/jpeg" {
				t.Errorf("%s: a picture with %d", name, w.Code)
			}
		}
	}

	owner := session("pown2", "owner", nil)
	w := get(owner, "/api/admin/streams/5/picture")
	if w.Body.String() != "\xff\xd8\xffpicture" || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "private, no-store" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Last-Modified") == "" {
		t.Errorf("picture: %q %v", w.Body, w.Header())
	}
	if w := get(owner, "/api/admin/streams/6/picture"); w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("no picture: %d %v", w.Code, w.Header())
	}
	var list struct {
		On       bool
		Pictures map[string]struct{ V, Age int64 }
	}
	w = get(owner, "/api/admin/streams/pictures")
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || !list.On || len(list.Pictures) != 1 || list.Pictures["5"].Age != 12 || list.Pictures["5"].V == 0 {
		t.Errorf("list %s: %v", w.Body, err)
	}
	h.engine2 = nil // the stream servers are switched off
	if w := get(owner, "/api/admin/streams/5/picture"); w.Code != http.StatusNotFound {
		t.Errorf("without the engine: %d", w.Code)
	}
	if w := get(owner, "/api/admin/streams/pictures"); w.Code != http.StatusOK || w.Body.String() != "{\"on\":false,\"pictures\":{}}\n" {
		t.Errorf("without the engine: %d %q", w.Code, w.Body)
	}
}
