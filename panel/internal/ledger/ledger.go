// Package ledger checks the credit ledger once a day: the hash chain is
// intact, every booking adds up to zero and every cached balance equals the
// sum of its account's rows. A failed check is a critical notification.
package ledger

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const every = 24 * time.Hour

type Service struct {
	st     *store.Store
	log    *i18n.Logger
	notify *notify.Service

	mu   sync.Mutex
	last *store.LedgerCheck
}

func New(st *store.Store, log *i18n.Logger) *Service { return &Service{st: st, log: log} }

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// Run checks shortly after the start and then daily.
func (s *Service) Run(ctx context.Context) {
	first := time.NewTimer(2 * time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	_, _ = s.Check(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = s.Check(ctx)
		}
	}
}

// Check runs the check now and keeps the result.
func (s *Service) Check(ctx context.Context) (*store.LedgerCheck, error) {
	c, err := s.st.CheckLedger(ctx)
	if err != nil {
		s.log.Error("log.ledger_check_failed", "error", err.Error())
		return nil, err
	}
	s.mu.Lock()
	s.last = c
	s.mu.Unlock()
	if c.OK {
		return c, nil
	}
	broken := ""
	if c.BrokenAt != nil {
		broken = strconv.FormatInt(*c.BrokenAt, 10)
	}
	s.log.Error("log.ledger_inconsistent", "row", broken, "unbalanced", strconv.Itoa(len(c.Unbalanced)), "accounts", strconv.Itoa(len(c.Mismatch)))
	if s.notify != nil {
		s.notify.Notify(notify.Event{Type: notify.TypeSecurity, Level: notify.LevelCritical, Key: "notify.ledger_inconsistent",
			Link: "/orders?tab=ledger", Args: map[string]string{"row": broken, "unbalanced": strconv.Itoa(len(c.Unbalanced)),
				"accounts": strconv.Itoa(len(c.Mismatch))}, Dedupe: "ledger:" + time.Now().Format("2006-01-02")})
	}
	return c, nil
}

// Last is the result of the last check (nil before the first).
func (s *Service) Last() *store.LedgerCheck {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}
