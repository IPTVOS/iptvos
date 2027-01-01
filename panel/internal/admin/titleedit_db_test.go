package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/logos"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestEditTitleDetails: who may edit a title's details by hand, what is
// refused, and that the change is in the audit log.
func TestEditTitleDetails(t *testing.T) {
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
	h.vod = vod.New(h.st, nil, h.log)
	h.logos = logos.New(h.st, t.TempDir(), h.log)
	mux := http.NewServeMux()
	h.registerTitleEdit(mux)

	sfx := words.Digits(8)
	name, kind, remote := "Edit rights "+sfx, "series", "remote"
	lib, err := h.st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.st.DeleteLibrary(ctx, lib.ID) })
	show := store.RemoteTitle{Key: "rights:" + sfx, Title: "Own Recording " + sfx, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "http://files.test/" + sfx + ".mkv"}}}
	res, err := h.st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(res.ItemIDs[show.Ref()], 10)
	eps, _ := h.st.ItemEpisodes(ctx, res.ItemIDs[show.Ref()])
	ep := strconv.FormatInt(eps[0].ID, 10)

	session := func(name, role string, perms map[string]string) string {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		tok := name + sfx
		if err := c.KVSet(ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	who := map[string]string{
		"admin": session("eadmin", "admin", nil), "viewer": session("eviewer", "viewer", nil),
		"vod":     session("evod", "staff", map[string]string{"vod": "write"}),
		"vodread": session("evodr", "staff", map[string]string{"vod": "read"}),
		"support": session("esup", "staff", map[string]string{"support": "write"}),
	}
	call := func(as, method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: who[as]})
		r.Header.Set("X-Requested-With", "iptvos")
		r.Header.Set("Content-Type", ctype)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	jsonCall := func(as, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return call(as, method, path, []byte(body), "application/json")
	}

	// the right: the read-only role and staff without the library's right may not
	for _, x := range []struct{ method, path, body string }{
		{"PATCH", "/api/admin/titles/" + id + "/details", `{"overview":"Typed by hand."}`},
		{"PATCH", "/api/admin/titles/" + id + "/episodes/" + ep, `{"title":"First part"}`},
		{"PUT", "/api/admin/titles/" + id + "/seasons/1", `{"name":"Spring"}`},
		{"POST", "/api/admin/vod/match-rules", `{"kind":"movie","title":"Rights ` + sfx + `","tmdb_id":900030}`},
	} {
		for as, may := range map[string]bool{"viewer": false, "vodread": false, "support": false, "vod": true, "admin": true} {
			w := jsonCall(as, x.method, x.path, x.body)
			if got := w.Code != http.StatusForbidden; got != may || may && w.Code >= 300 && w.Code != http.StatusConflict {
				t.Errorf("%s %s as %s: %d %s", x.method, x.path, as, w.Code, w.Body)
			}
		}
	}
	t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM vod_match_rules WHERE title = $1`, "Rights "+sfx) })
	it, err := h.st.ItemByID(ctx, res.ItemIDs[show.Ref()])
	if err != nil || it.Overview != "Typed by hand." || len(it.OwnFields) != 1 {
		t.Fatalf("after the edits: %+v %v", it, err)
	}

	// refused: an address that is no picture's, a trailer that is no YouTube video, a field that does not exist
	for body, want := range map[string]int{
		`{"poster":"javascript:alert(1)"}`: 400, `{"backdrop":"//other.test/x.jpg"}`: 400, `{"trailer":"https://video.test/watch?v=abcdefghijk"}`: 400,
		`{"title":""}`: 400, `{"year":12}`: 400, `{"release":["library_id"]}`: 400, `{"tmdb_id":5}`: 400, `{"rating":11}`: 400,
		`{"trailer":"https://www.youtube.com/watch?v=abcdefghijk&t=3","year":2024,"country":"Norway"}`: 200,
	} {
		if w := jsonCall("admin", "PATCH", "/api/admin/titles/"+id+"/details", body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if it, _ = h.st.ItemByID(ctx, it.ID); it.Trailer != "abcdefghijk" || it.Country != "Norway" || it.Year == nil || *it.Year != 2024 {
		t.Errorf("trailer %q, country %q, year %v", it.Trailer, it.Country, it.Year)
	}

	// a picture of one's own: checked and written anew like a channel logo
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 300, 450)))
	w := call("admin", "POST", "/api/admin/titles/picture", pic.Bytes(), "image/png")
	var up struct{ URL string }
	_ = json.Unmarshal(w.Body.Bytes(), &up)
	if w.Code != http.StatusCreated || !strings.HasPrefix(up.URL, "/logos/own/titles/") || !strings.HasSuffix(up.URL, ".jpg") {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if w := call("admin", "POST", "/api/admin/titles/picture", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), "image/svg+xml"); w.Code != 400 {
		t.Errorf("an SVG was taken: %d", w.Code)
	}
	if w := call("viewer", "POST", "/api/admin/titles/picture", pic.Bytes(), "image/png"); w.Code != http.StatusForbidden {
		t.Errorf("the read-only role uploaded: %d", w.Code)
	}
	if w := jsonCall("admin", "PATCH", "/api/admin/titles/"+id+"/details", `{"poster":"`+up.URL+`"}`); w.Code != 200 {
		t.Errorf("poster: %d %s", w.Code, w.Body)
	}

	// the audit log has the edit, with who and what
	var n int
	for range 50 {
		_ = h.st.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'titles.details' AND target_id = $1 AND actor = $2 AND status = 200
			AND details->>'overview' = 'Typed by hand.'`, id, "eadmin"+sfx).Scan(&n)
		if n > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n == 0 {
		t.Error("the edit is not in the audit log")
	}
	t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM audit_log WHERE actor LIKE '%' || $1`, sfx) })
}
