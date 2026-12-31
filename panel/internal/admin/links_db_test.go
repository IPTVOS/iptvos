package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLinkToolExpiry: the link tool calls a link expired exactly when the
// check of the links does.
func TestLinkToolExpiry(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	h.guard = &adminauth.Service{}
	if h.links, err = secure.NewPlayBox("a key of this test only"); err != nil {
		t.Fatal(err)
	}
	var line int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password) VALUES ('linktool', 'x') RETURNING id`).Scan(&line); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, line)
		_, _ = h.set.Update(ctx, map[string]any{"bind_token_ip": false, "playlist_links": "play"})
	})
	tok := h.links.Seal(secure.PlayToken{Kind: secure.PlaySeries, LineID: line, ID: 5, PassFP: secure.PasswordFingerprint("x"), Issued: time.Now().Add(-25 * time.Hour).Unix()})
	for _, c := range []struct {
		bind   bool
		links  string
		reason string
	}{{false, "play", ""}, {true, "play", "expired"}, {false, "token", "expired"}, {true, "legacy", ""}} {
		if _, err := h.set.Update(ctx, map[string]any{"bind_token_ip": c.bind, "playlist_links": c.links}); err != nil {
			t.Fatal(err)
		}
		rr := httptest.NewRecorder()
		h.decodeLink(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"link":"https://panel.example.com/play/`+tok+`/ts"}`)).
			WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Admin: &store.Admin{ID: 1, Role: "owner"}, Role: "owner"})))
		var got linkInfo
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || got.LineID != line || got.Reason != c.reason || got.Valid != (c.reason == "") {
			t.Errorf("%+v: %d %s", c, rr.Code, rr.Body)
		}
	}
}
