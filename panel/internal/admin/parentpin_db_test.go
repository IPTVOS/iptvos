package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestLineParentPin: the team and the line's reseller set the parental PIN of
// a MAG line's box – four digits, on MAG lines only; "" is the default again.
func TestLineParentPin(t *testing.T) {
	h := lineHandler(t)
	ctx := context.Background()
	sfx := words.Digits(8)
	res, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: "ppres" + sfx, Email: "ppres" + sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	mac := "00:1A:79:" + sfx[:2] + ":" + sfx[2:4] + ":" + sfx[4:6]
	line := func(n store.NewUser) *store.User {
		n.Status, n.MaxConnections, n.OwnerID = "active", 1, &res.ID
		u, err := h.st.CreateUser(ctx, n, nil)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	box, plain := line(store.NewUser{Username: "ppbox" + sfx, Kind: "mag", MACs: []string{mac}}), line(store.NewUser{Username: "ppline" + sfx})
	t.Cleanup(func() {
		_, _ = h.st.DeleteUser(ctx, box.ID)
		_, _ = h.st.DeleteUser(ctx, plain.ID)
		_, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, res.ID)
	})
	team := &adminauth.Principal{Role: "admin", Admin: &store.Admin{Username: "ann", Role: "admin"}}
	for _, c := range []struct {
		name string
		p    *adminauth.Principal
		u    *store.User
		pin  string
		want int
	}{
		{"team", team, box, "2468", http.StatusOK},
		{"reseller", &adminauth.Principal{Role: res.Role, Admin: res}, box, "1357", http.StatusOK},
		{"five digits", team, box, "12345", http.StatusBadRequest},
		{"letters", team, box, "12a4", http.StatusBadRequest},
		{"not a MAG line", team, plain, "1357", http.StatusBadRequest},
		{"default again", team, box, "", http.StatusOK},
	} {
		r := httptest.NewRequest("PATCH", "/api/admin/lines/x", strings.NewReader(`{"parent_pin":"`+c.pin+`"}`))
		r.SetPathValue("id", strconv.FormatInt(c.u.ID, 10))
		w := httptest.NewRecorder()
		h.updateLine(w, r.WithContext(adminauth.WithPrincipal(ctx, c.p)))
		var got struct {
			ParentPin string `json:"parent_pin"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != c.want || w.Code == http.StatusOK && got.ParentPin != c.pin {
			t.Errorf("%s: %d %q %s", c.name, w.Code, got.ParentPin, w.Body)
		}
	}
	if code, body := postLine(h, team, `{"kind":"mag","username":"","macs":["00:1A:79:`+sfx[2:4]+`:`+sfx[4:6]+`:`+sfx[6:]+`"],"parent_pin":"8642","owner_id":`+strconv.FormatInt(res.ID, 10)+`}`); code != http.StatusCreated || !strings.Contains(body, `"parent_pin":"8642"`) {
		t.Errorf("create: %d %s", code, body)
	} else {
		_, _ = h.st.Pool().Exec(ctx, `DELETE FROM users WHERE owner_id = $1 AND parent_pin = '8642'`, res.ID)
	}
}

func postLine(h *Handler, p *adminauth.Principal, body string) (int, string) {
	r := httptest.NewRequest("POST", "/api/admin/lines", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.createLine(w, r.WithContext(adminauth.WithPrincipal(r.Context(), p)))
	return w.Code, w.Body.String()
}

// lineHandler is a handler that creates and edits lines on the test database.
func lineHandler(t *testing.T) *Handler {
	h := newsHandler(t)
	h.cfg.SessionTTL = time.Hour
	c, err := cache.New(context.Background(), cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	guard, err := adminauth.New(h.cfg, h.st, c, h.b, h.log, nil)
	if err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(h.set)
	return New(h.cfg, h.b, h.log, auth.NewService(h.st, c), h.st, c, nil, guard, nil, h.set, nil, nil, nil, nil, nil, nil, nil)
}
