package tickets

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMailFailedEvent: the history of a ticket names in a word why an e-mail
// was not sent. What the mail server answered word for word, as older
// events have it, is only for the owner.
func TestMailFailedEvent(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	s := New(st, nil, mailer.New(mailer.Config{Host: "127.0.0.1", Port: 1, From: "panel@example.com", TLS: "none"}), // nobody listens there
		b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), nil, nil, "")
	reseller, err := st.CreateAdmin(ctx, store.NewAdmin{Username: "mail-events", Email: "mail-events@example.com", PasswordHash: "x", Role: store.RoleReseller})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		handler *int64
		a       Actor
		raw     bool
	}{
		{nil, Actor{Team: true, Role: "owner"}, true},
		{nil, Actor{Team: true, Role: "admin"}, false},
		{&reseller.ID, Actor{AdminID: reseller.ID, Role: reseller.Role}, false},
	} {
		tk, err := st.CreateTicket(ctx, store.TicketInput{Subject: "Help", Kind: "customer", HandlerID: c.handler, Priority: "normal", Via: "web", ReplyToken: token(), Lang: "en"},
			store.TicketMessage{Kind: "reply", Side: "requester", Body: "Hello", Via: "web"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.send(ctx, tk, store.TicketMessage{}, "viewer@example.com", "en", "IPTVOS", "Re: Help", "Hello")
		if err := st.AddTicketEvent(ctx, tk.ID, nil, "", "mail_failed", map[string]any{"to": "viewer@example.com", "error": "550 mx.example.com refused"}); err != nil {
			t.Fatal(err)
		}
		v, err := s.Get(ctx, c.a, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		var got []map[string]any
		for _, e := range v.Events {
			if e.Type == "mail_failed" {
				var d map[string]any
				if err := json.Unmarshal(e.Data, &d); err != nil {
					t.Fatal(err)
				}
				got = append(got, d)
			}
		}
		if len(got) != 2 || got[0]["to"] != "viewer@example.com" || got[0]["reason"] != "connect" || got[0]["error"] != nil {
			t.Fatalf("%s: a new event: %v", c.a.Role, got)
		}
		if raw, _ := got[1]["error"].(string); strings.Contains(raw, "mx.example.com") != c.raw || got[1]["to"] != "viewer@example.com" {
			t.Errorf("%s: an older event: %v", c.a.Role, got[1])
		}
	}
}
