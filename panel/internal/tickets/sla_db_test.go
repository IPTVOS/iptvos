package tickets

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func ticketDB(t *testing.T) (context.Context, *pgxpool.Pool, *Service) {
	t.Helper()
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
	return ctx, pool, &Service{st: store.New(pool)}
}

// TestSLAKeepsWhatHappened: another priority or category moves the due times
// of what is still to come; the first response, its due time and a wait for
// the requester that goes on stay. A closed ticket is never "overdue".
func TestSLAKeepsWhatHappened(t *testing.T) {
	ctx, pool, s := ticketDB(t)
	if _, err := pool.Exec(ctx, `DELETE FROM ticket_sla`); err != nil {
		t.Fatal(err)
	}
	cat, err := s.st.SaveTicketCategory(ctx, store.TicketCategory{Name: "Billing " + token(), Audience: "all", DefaultPriority: "normal", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.SLAPolicy{
		{Name: "any", FirstResponseMinutes: 60, ResolutionMinutes: 600, Enabled: true},
		{Name: "billing", CategoryID: &cat.ID, FirstResponseMinutes: 30, ResolutionMinutes: 120, Enabled: true},
	} {
		if _, err := s.st.SaveSLAPolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	mk := func() *store.Ticket {
		t.Helper()
		tk, err := s.st.CreateTicket(ctx, store.TicketInput{Kind: "customer", Subject: "No picture", Priority: "normal", Via: "web", ReplyToken: token(),
			RequesterEmail: "ann@example.test", Context: []byte("{}"), Status: "open"}, store.TicketMessage{Kind: "reply", Side: "requester", Body: "Hello", Via: "web"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.applySLA(ctx, tk)
		return tk
	}
	get := func(id int64) (due, paused *time.Time, breached bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT first_response_due, sla_paused_at, sla_first_breached FROM tickets WHERE id = $1`, id).Scan(&due, &paused, &breached); err != nil {
			t.Fatal(err)
		}
		return
	}

	// answered late, then waiting for the requester since yesterday; a rule moves it to another category
	tk := mk()
	if _, err := pool.Exec(ctx, `UPDATE tickets SET created_at = now() - interval '2 days', first_response_due = now() - interval '47 hours', first_response_at = now() - interval '40 hours',
		sla_first_breached = true, status = 'pending', sla_paused_at = now() - interval '1 day' WHERE id = $1`, tk.ID); err != nil {
		t.Fatal(err)
	}
	rule := store.TicketRule{Name: "r", Actions: []store.RuleAction{{Type: "set_category", Value: strconv.Itoa(cat.ID)}, {Type: "add_tag", Value: "Money"}, {Type: "add_tag", Value: "money"}}}
	cur, _ := s.st.TicketByID(ctx, tk.ID)
	got := s.applyRule(ctx, rule, cur)
	due, paused, breached := get(tk.ID)
	if due == nil || !breached {
		t.Errorf("the late first response is gone from the statistics: due %v, missed %v", due, breached)
	}
	if paused == nil || time.Since(*paused) < 23*time.Hour {
		t.Errorf("the wait for the requester starts again: %v", paused)
	}
	var sla *int
	var res time.Time
	if err := pool.QueryRow(ctx, `SELECT sla_id, resolution_due FROM tickets WHERE id = $1`, tk.ID).Scan(&sla, &res); err != nil {
		t.Fatal(err)
	}
	if d := res.Sub(got.CreatedAt); d < 119*time.Minute || d > 121*time.Minute {
		t.Errorf("a rule's new category keeps the old due time: %s", d)
	}
	if n := len(slices.DeleteFunc(slices.Clone(got.Tags), func(x string) bool { return x != "money" })); n != 1 {
		t.Errorf("tags: %v", got.Tags)
	}

	// closed without an answer: not overdue any more
	silent := mk()
	if _, err := pool.Exec(ctx, `UPDATE tickets SET first_response_due = now() - interval '1 hour', status = 'closed', closed_at = now() WHERE id = $1`, silent.ID); err != nil {
		t.Fatal(err)
	}
	list, _, err := s.st.ListTickets(ctx, store.TicketFilter{Any: true, Overdue: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.ID == silent.ID {
			t.Error("a closed ticket is listed as overdue")
		}
	}
}

// TestLongNames: cutting a text to its limit keeps whole characters.
func TestLongNames(t *testing.T) {
	name := strings.Repeat("ü", 200) + ".png"
	if got := cleanName(name); got != strings.Repeat("ü", 116)+".png" {
		t.Errorf("file name %q", got)
	}
	if got := cleanName("a\xffb.png"); got != "a_b.png" {
		t.Errorf("file name %q", got)
	}
}
