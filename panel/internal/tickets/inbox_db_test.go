package tickets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/server"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestInboxKeepsMailForNextRound: a mail the panel could not keep, because
// its database did not answer or the panel stopped, stays unread and is
// imported by the next round; one that is nobody's is read once.
func TestInboxKeepsMailForNextRound(t *testing.T) {
	s, st, _ := dbService(t)
	ctx := context.Background()
	id := time.Now().UnixNano()
	from := fmt.Sprintf("inbox%d@example.com", id)
	acc, err := st.CreateAdmin(ctx, store.NewAdmin{Username: fmt.Sprintf("inbox%d", id), Email: from, PasswordHash: "x", Role: store.RoleReseller})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTicket(ctx, store.TicketInput{Subject: "Help", Kind: "escalation", AccountID: &acc.ID, Priority: "normal", Via: "web", ReplyToken: token(), Lang: "en",
		RequesterEmail: from, RequesterName: acc.Username}, store.TicketMessage{Kind: "reply", Side: "requester", Body: "Hello", Via: "web"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(memory.New()) // user "username", password "password", one mail in INBOX, read
	srv.AllowInsecureAuth = true
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	b := Mailbox{Enabled: true, Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, TLS: "none", User: "username", Folder: "INBOX", password: "password"}
	inbox := func(do func(*client.Client) error) {
		t.Helper()
		c, err := client.Dial(l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Logout() }()
		if err := c.Login("username", "password"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Select("INBOX", false); err != nil {
			t.Fatal(err)
		}
		if err := do(c); err != nil {
			t.Fatal(err)
		}
	}
	unread := func() (n int) {
		t.Helper()
		inbox(func(c *client.Client) error {
			cr := imap.NewSearchCriteria()
			cr.WithoutFlags = []string{imap.SeenFlag}
			ids, err := c.Search(cr)
			n = len(ids)
			return err
		})
		return n
	}
	mail := func(n int, subject string) string {
		return fmt.Sprintf("From: %s\r\nTo: help@example.com\r\nSubject: %s\r\nMessage-ID: <%d.%d@example.com>\r\nContent-Type: text/plain\r\n\r\nmy answer\r\n", from, subject, id, n)
	}
	inbox(func(c *client.Client) error {
		for i, subject := range []string{"Offer", fmt.Sprintf("Re: Help [#%d-%s]", tk.ID, tk.ReplyToken)} {
			if err := c.Append("INBOX", nil, time.Now(), bytes.NewReader([]byte(mail(i, subject)))); err != nil {
				return err
			}
		}
		return nil
	})
	base := unread()

	// the panel stops
	stopped, stop := context.WithCancel(ctx)
	stop()
	if err := s.readInbox(stopped, b); err != nil {
		t.Fatal(err)
	}
	if n := unread(); n != base || s.inbox.Rejected != 0 {
		t.Fatalf("stopping: %d of %d unread, %d rejected", n, base, s.inbox.Rejected)
	}
	// the database is away: neither can be judged
	gone, err := db.Connect(ctx, db.PoolOptions{URL: os.Getenv("IPTVOS_TEST_DATABASE_URL"), MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	gone.Close()
	s.st = store.New(gone)
	err = s.readInbox(ctx, b)
	if err == nil || !strings.Contains(err.Error(), "database") || MailboxProblem(err) != "other" {
		t.Fatalf("database away: %v", err)
	}
	s.st = st
	if n := unread(); n != base || s.inbox.Imported != 0 || s.inbox.Rejected != 0 {
		t.Fatalf("database away: %d unread, %d imported", n, s.inbox.Imported)
	}
	// both are back
	if err := s.readInbox(ctx, b); err != nil {
		t.Fatal(err)
	}
	msgs, err := st.TicketMessages(ctx, tk.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if n := unread(); n != 0 || s.inbox.Imported != 1 || len(msgs) != 2 || msgs[1].Body != "my answer" {
		t.Fatalf("next round: %d unread, %+v, %d messages", n, s.inbox, len(msgs))
	}
}

func TestNotNow(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{ErrTooOld, false},
		{fmt.Errorf("x: %w", store.ErrNotFound), false},
		{&pgconn.PgError{Code: "22021"}, false}, // invalid characters: they stay invalid
		{&pgconn.PgError{Code: "57P01"}, true},  // the database shuts down
		{context.DeadlineExceeded, true},
		{errors.New("closed pool"), true},
	} {
		if got := notNow(c.err); got != c.want {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}
