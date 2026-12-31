package tickets

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// noteList takes the notifications of the team.
type noteList struct{ keys []string }

func (l *noteList) Notify(e notify.Event) { l.keys = append(l.keys, e.Key) }

// dbService is a service on the test database that sends no e-mail.
func dbService(t *testing.T) (*Service, *store.Store, *noteList) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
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
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	n := &noteList{}
	s := New(st, nil, mailer.New(mailer.Config{}), b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), set, nil, "")
	s.notify = n
	return s, st, n
}

// TestNewTicketNotifiedWithRuleReply: a rule that answers new tickets does
// not swallow the team's "new ticket".
func TestNewTicketNotifiedWithRuleReply(t *testing.T) {
	s, st, n := dbService(t)
	ctx := context.Background()
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	res, err := st.CreateAdmin(ctx, store.NewAdmin{Username: "ruled" + sfx, Email: "ruled" + sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller})
	if err != nil {
		t.Fatal(err)
	}
	a := Actor{AdminID: res.ID, Role: res.Role, Name: res.Username, Email: res.Email}
	if _, err := s.Create(ctx, a, CreateInput{Subject: "Help", Body: "No picture"}); err != nil {
		t.Fatal(err)
	}
	if len(n.keys) != 1 || n.keys[0] != "notify.ticket_new" {
		t.Fatalf("without a rule: %v", n.keys)
	}
	rep, err := st.SaveTicketReply(ctx, store.TicketReply{Title: "Received", Body: "We got your ticket"})
	if err != nil {
		t.Fatal(err)
	}
	rule, err := st.SaveTicketRule(ctx, store.TicketRule{Name: "Received", Enabled: true, Trigger: "created", Actions: []store.RuleAction{{Type: "reply", Value: strconv.Itoa(rep.ID)}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { rule.Enabled = false; _, _ = st.SaveTicketRule(ctx, *rule) }()
	n.keys = nil
	if _, err := s.Create(ctx, a, CreateInput{Subject: "Help 2", Body: "No picture"}); err != nil {
		t.Fatal(err)
	}
	if len(n.keys) != 1 || n.keys[0] != "notify.ticket_new" {
		t.Fatalf("with an automatic reply: the team was notified of %v, want [notify.ticket_new]", n.keys)
	}
}
