package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
)

// TestTicketMailboxErrors: what the mailbox's server answers word for word is
// for the owner; other team accounts get the reason in plain words.
func TestTicketMailboxErrors(t *testing.T) {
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
	// a mail server that refuses the login or, when folder is set, the folder
	var folder atomic.Bool
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = c.Write([]byte("* OK [CAPABILITY IMAP4rev1] ready\r\n"))
				for sc := bufio.NewScanner(c); sc.Scan(); {
					tag, cmd, _ := strings.Cut(sc.Text(), " ")
					no := strings.HasPrefix(cmd, "LOGIN") && !folder.Load() || strings.HasPrefix(cmd, "EXAMINE") || strings.HasPrefix(cmd, "SELECT")
					if no {
						_, _ = c.Write([]byte(tag + " NO imap-7.internal says no\r\n"))
						continue
					}
					_, _ = c.Write([]byte(tag + " OK done\r\n"))
				}
			}()
		}
	}()
	h := testHandler(t)
	h.st = store.New(pool)
	box, err := secure.NewBox(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	h.tickets = tickets.New(h.st, box, nil, h.b, h.log, settings.New(h.st), nil, "")
	poll := func() {
		t.Helper()
		start := time.Now()
		round, stop := context.WithCancel(ctx)
		defer stop()
		go h.tickets.Run(round)
		for time.Since(start) < 10*time.Second {
			if _, st := h.tickets.Mailbox(ctx); st.LastPoll != nil && st.LastPoll.After(start) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the mailbox is not read")
	}
	pw := "x"
	setup := func(port int) {
		t.Helper()
		if err := h.tickets.SetMailbox(ctx, tickets.Mailbox{Enabled: true, Address: "support@example.com", Host: "127.0.0.1", Port: port, TLS: "none", User: "support", Folder: "INBOX"}, &pw); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(role string, f http.HandlerFunc) string {
		rr := httptest.NewRecorder()
		f(rr, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Admin: &store.Admin{ID: 1}, Role: role})))
		var out struct {
			Error  struct{ Message string }
			Status struct {
				LastError string `json:"last_error"`
			}
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Error.Message + out.Status.LastError
	}
	port := ln.Addr().(*net.TCPAddr).Port
	for _, c := range []struct {
		port   int
		folder bool
		raw    string
		want   string
	}{
		{port, false, "imap-7.internal", "refuses the user name or password"},
		{port, true, "imap-7.internal", "folder"},
		{1, false, "127.0.0.1:1", "cannot be reached"},
	} {
		setup(c.port)
		folder.Store(c.folder)
		if got := ask("owner", h.testTicketMailbox); !strings.Contains(got, c.raw) {
			t.Errorf("the owner's test: %q", got)
		}
		if got := ask("admin", h.testTicketMailbox); strings.Contains(got, c.raw) || !strings.Contains(got, c.want) {
			t.Errorf("an admin's test: %q, want %q", got, c.want)
		}
		poll()
		if got := ask("owner", h.getTicketMailbox); !strings.Contains(got, c.raw) {
			t.Errorf("the owner's status: %q", got)
		}
		if got := ask("admin", h.getTicketMailbox); strings.Contains(got, c.raw) || !strings.Contains(got, c.want) {
			t.Errorf("an admin's status: %q, want %q", got, c.want)
		}
	}
}
