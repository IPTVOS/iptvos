package tickets

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// TestTicketWebhooks: a ticket and its answers reach those who may read it,
// without what was written; notes and the requester's messages send nothing.
func TestTicketWebhooks(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.Default())
	st := store.New(pool)
	s := New(st, nil, nil, b, log, settings.New(st), nil, "")
	s.SetWebhooks(webhooks.New(st, nil, log))
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	hooks := map[int64]string{}
	mk := func(name string, parent *int64) *store.Admin {
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller, ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		w, err := st.SaveWebhook(ctx, 0, store.Webhook{AccountID: &a.ID, URL: "https://hooks.example.com/x", SecretEnc: "x", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		hooks[w.ID] = name
		return a
	}
	top := mk("top", nil)
	sub := mk("sub", &top.ID)
	mk("other", nil)

	asks := Actor{AdminID: sub.ID, Role: sub.Role, Name: sub.Username}
	tk, err := s.Create(ctx, asks, CreateInput{Subject: "No picture", Body: "secret words"})
	if err != nil {
		t.Fatal(err)
	}
	answers := Actor{AdminID: top.ID, Role: top.Role, Name: top.Username}
	for _, r := range []struct {
		a    Actor
		note bool
	}{{answers, true}, {asks, false}, {answers, false}} {
		if _, err := s.Reply(ctx, r.a, tk, ReplyInput{Body: "secret words", Note: r.note}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := pool.Query(ctx, `SELECT webhook_id, event, body FROM webhook_outbox`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id int64
		var ev, body string
		if err := rows.Scan(&id, &ev, &body); err != nil {
			t.Fatal(err)
		}
		if hooks[id] == "" {
			continue
		}
		if strings.Contains(body, "secret") || !strings.Contains(body, "No picture") {
			t.Errorf("%s: %s", ev, body)
		}
		got = append(got, hooks[id]+" "+ev)
	}
	slices.Sort(got)
	if want := []string{"sub ticket.answered", "sub ticket.created", "top ticket.answered", "top ticket.created"}; !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
}
