package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/retention"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMailFailures: an e-mail the mail server does not take is an error of
// the integration, with its time, and in the list of failed e-mails.
func TestMailFailures(t *testing.T) {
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
	h.st, h.set = store.New(pool), settings.New(store.New(pool))
	h.mail = mailer.New(mailer.Config{Host: "127.0.0.1", Port: 1, From: "panel@example.com", TLS: "none"}) // nobody listens there
	uses := lastuse.New(h.st)
	h.SetUses(uses)
	WatchMail(h.mail, h.st, uses)
	role := "owner"
	mailState := func() (it integration) {
		t.Helper()
		rr := httptest.NewRecorder()
		h.integrations(rr, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Admin: &store.Admin{ID: 1}, Role: role})))
		var out struct{ Items []integration }
		if json.Unmarshal(rr.Body.Bytes(), &out) != nil {
			t.Fatal(rr.Body)
		}
		for _, x := range out.Items {
			if x.Key == "mail" {
				it = x
			}
		}
		return it
	}
	failures := func() string {
		rr := httptest.NewRecorder()
		h.mailFailures(rr, httptest.NewRequest(http.MethodGet, "/", nil))
		return rr.Body.String()
	}
	if it := mailState(); it.State != "ok" || !strings.Contains(failures(), `"items":[]`) {
		t.Fatalf("nothing sent yet: %+v %s", it, failures())
	}
	if h.mail.Send(ctx, mailer.Message{Category: "reset", To: "viewer@example.com"}) == nil {
		t.Fatal("sent")
	}
	_ = h.mail.Send(ctx, mailer.Message{Category: "newsletter", To: "reader@example.com"})
	if it := mailState(); it.State != "error" || it.Error == "" || it.ErrorAt == nil {
		t.Fatalf("a failed e-mail: %+v", it)
	}
	if it := mailState(); it.Problem != "connect" {
		t.Fatalf("nobody listens there: %+v", it)
	}
	// what the mail server said is the owner's to read
	role = "admin"
	if it := mailState(); it.State != "error" || it.Error != "" || it.Problem != "connect" || it.ErrorAt == nil {
		t.Fatalf("for an admin: %+v", it)
	}
	role = "owner"
	if l := failures(); !strings.Contains(l, "viewer@example.com") || strings.Contains(l, "reader@example.com") {
		t.Fatalf("the list: %s", l)
	}
	// the list does not grow without end
	if _, err := pool.Exec(ctx, `INSERT INTO mail_failures (recipient, error, at) SELECT 'x@example.com', 'e', now() - interval '31 days' FROM generate_series(1, 20);
		INSERT INTO mail_failures (recipient, error) SELECT 'y@example.com', 'e' FROM generate_series(1, 600)`); err != nil {
		t.Fatal(err)
	}
	if err := h.st.NoteMailFailure(ctx, "last@example.com", "test", "e"); err != nil {
		t.Fatal(err)
	}
	var n, old int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE recipient = 'x@example.com') FROM mail_failures`).Scan(&n, &old); err != nil || n != 500 || old != 0 {
		t.Fatalf("%d kept, %d old ones, %v", n, old, err)
	}
	// and an old one goes without a new failure: the daily clean-up
	if _, err := pool.Exec(ctx, `INSERT INTO mail_failures (recipient, error, at) VALUES ('x@example.com', 'e', now() - interval '31 days')`); err != nil {
		t.Fatal(err)
	}
	if err := h.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := retention.New(h.st, h.set, h.log).Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE recipient = 'x@example.com') FROM mail_failures`).Scan(&n, &old); err != nil || n != 499 || old != 0 { // the old one was the 500th
		t.Fatalf("after the clean-up: %d kept, %d old ones, %v", n, old, err)
	}
	rr := httptest.NewRecorder()
	h.clearMailFailures(rr, httptest.NewRequest(http.MethodDelete, "/", nil))
	if rr.Code != http.StatusNoContent || !strings.Contains(failures(), `"items":[]`) {
		t.Fatalf("cleared: %d %s", rr.Code, failures())
	}
}
