package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestVODRoles: who may pick from a provider, place a title in categories and
// set a line's age lock, asked through the real routes: sign-in, role and the
// rights of a staff account.
func TestVODRoles(t *testing.T) {
	r := newVODRig(t)
	guard, err := adminauth.New(&config.Config{SecretKey: "vod roles test, not a real one", SessionTTL: time.Hour}, r.st, r.c, r.b, r.log, nil)
	if err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(r.set)
	r.guard, r.auth = guard, auth.NewService(r.st, r.c)
	mux := http.NewServeMux()
	r.Register(mux)

	r.playlist.Store(strings.ReplaceAll("#EXTM3U\n#EXTINF:-1 group-title=\"EN | One $T\",Pickme$T Valley (2018)\nhttp://one.example/movie/u/p/$T11.mkv\n", "$T", r.tag))
	r.reload()
	films := r.newCategory(t, "Roles", "vod", false)
	film := r.pickable(t, "movie", "pickme"+r.tag)["EN | One "+r.tag]
	if res := r.pickInto(t, "movie", films, film); res.Movies != 1 {
		t.Fatalf("%+v", res)
	}
	var item int64
	if err := r.pool.QueryRow(r.ctx, `SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`, r.tag).Scan(&item); err != nil {
		t.Fatal(err)
	}

	keys, ids := map[string]string{}, map[string]int64{}
	account := func(name, role, perms string) {
		a, err := r.st.CreateAdmin(r.ctx, store.NewAdmin{Username: name + r.tag, Email: name + r.tag + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		if perms != "" {
			if _, err := r.pool.Exec(r.ctx, `UPDATE admins SET permissions = $2::jsonb WHERE id = $1`, a.ID, perms); err != nil {
				t.Fatal(err)
			}
		}
		k := "ipk_" + secure.RandomToken(24)
		if _, err := r.st.CreateAPIKey(r.ctx, store.APIKey{AdminID: a.ID, Name: "test", Prefix: k[:12], Hash: secure.HashToken(k), Scopes: adminauth.AllScopes}); err != nil {
			t.Fatal(err)
		}
		keys[name], ids[name] = k, a.ID
	}
	account("admin", "admin", "")
	account("viewer", "viewer", "")
	account("vodwrite", "staff", `{"vod":"write"}`)
	account("vodread", "staff", `{"vod":"read"}`)
	account("both", "staff", `{"vod":"write","channels":"write"}`) // picking reads a provider's playlist, as an import does
	account("lines", "staff", `{"lines":"write"}`)
	account("channels", "staff", `{"channels":"write"}`)
	account("reseller", store.RoleReseller, "")
	account("other", store.RoleReseller, "")
	keys["nobody"] = ""

	owner := ids["reseller"]
	line, err := r.st.CreateUser(r.ctx, store.NewUser{Username: "roles" + r.tag, PasswordHash: "x", Status: "active", MaxConnections: 1, OwnerID: &owner}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM users WHERE id = $1`, line.ID) })

	picks := fmt.Sprintf(`{"kind":"movie","category_id":%d,"picks":[{"provider_id":%d,"key":%q}]}`, films, film.ProviderID, film.Key)
	for _, c := range []struct{ method, path, body, may string }{
		{"GET", "/api/admin/titles/pick?kind=movie&q=pickme", "", "admin viewer both"},
		{"POST", "/api/admin/titles/pick", picks, "admin both"},
		{"GET", "/api/admin/titles/unrated", "", "admin viewer vodwrite vodread both"},
		{"PUT", fmt.Sprintf("/api/admin/vod/items/%d/categories", item), fmt.Sprintf(`{"category_ids":[%d]}`, films), "admin vodwrite both"},
		{"PUT", fmt.Sprintf("/api/admin/categories/%d/titles", films), fmt.Sprintf(`{"add":[%d]}`, item), "admin channels both"},
		{"PATCH", fmt.Sprintf("/api/admin/lines/%d", line.ID), `{"age_pin":16,"adult_pin":"4711"}`, "admin lines reseller"},
	} {
		for who, key := range keys {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			if key != "" {
				req.Header.Set("Authorization", "Bearer "+key)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if strings.Contains(" "+c.may+" ", " "+who+" ") {
				if w.Code != http.StatusOK {
					t.Errorf("%s %s by %s: %d %.200s, want 200", c.method, c.path, who, w.Code, w.Body)
				}
			} else if w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized && w.Code != http.StatusNotFound {
				t.Errorf("%s %s by %s: %d %.200s, want a refusal", c.method, c.path, who, w.Code, w.Body)
			}
		}
	}
	time.Sleep(100 * time.Millisecond) // the audit entries are written in the background
}
