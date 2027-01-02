// Package retention keeps growing log tables small: rows older than the
// configured number of days are deleted in small batches every few hours.
package retention

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type Service struct {
	st  *store.Store
	set *settings.Service
	log *i18n.Logger

	sweep func(context.Context) (int, error) // files no row refers to any more (SetSweep)

	mu      sync.Mutex
	swept   time.Time // the last sweep
	lastRun time.Time
	last    map[string]int64 // rows deleted per table in the last run
}

func New(st *store.Store, set *settings.Service, log *i18n.Logger) *Service {
	return &Service{st: st, set: set, log: log, last: map[string]int64{}}
}

// SetSweep gives the cleanup the files to remove once a day: uploaded title
// pictures no title shows any more. It returns how many it removed.
func (s *Service) SetSweep(fn func(context.Context) (int, error)) { s.sweep = fn }

// Run cleans up shortly after start and then every 6 hours.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTimer(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		next := 6 * time.Hour
		if _, err := s.Prune(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("log.retention_failed", "error", err.Error())
			next = 30 * time.Minute
		}
		t.Reset(next)
	}
}

// Prune deletes expired rows of every log table now.
func (s *Service) Prune(ctx context.Context) (map[string]int64, error) {
	v := s.set.Get()
	out := map[string]int64{}
	var firstErr error
	for _, t := range store.LogTables {
		days := v.RetainDays(t.Key)
		if days <= 0 {
			continue
		}
		n, err := s.st.PruneLog(ctx, t, time.Now().AddDate(0, 0, -days))
		out[t.Key] = n
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if n > 0 {
			s.log.Info("log.retention_pruned", "table", t.Key, "rows", strconv.FormatInt(n, 10), "days", strconv.Itoa(days))
		}
	}
	// Idempotency keys of API writes live 48 hours, whatever the settings say.
	if _, err := s.st.PurgeIdempotency(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	// Failed e-mails (Settings › E-mail) are kept for 30 days.
	if err := s.st.PruneMailFailures(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	// Messages on set-top boxes stay listed for 30 days.
	if err := s.st.PruneBoxMessages(ctx, v.BroadcastMessage); err != nil && firstErr == nil {
		firstErr = err
	}
	// Cards over the picture: what "times a day" needed on earlier days, old counts.
	if err := s.st.PruneCards(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	// So do the commands sent to them.
	if err := s.st.PruneBoxCommands(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	// Uploaded pictures nothing shows any more, once a day.
	if err := s.runSweep(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	s.mu.Lock()
	s.lastRun, s.last = time.Now(), out
	s.mu.Unlock()
	return out, firstErr
}

// runSweep runs the sweep when the last one is a day ago; one that failed
// is tried again with the next cleanup.
func (s *Service) runSweep(ctx context.Context) error {
	s.mu.Lock()
	due := s.sweep != nil && time.Since(s.swept) >= 24*time.Hour
	s.mu.Unlock()
	if !due {
		return nil
	}
	n, err := s.sweep(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.swept = time.Now()
	s.mu.Unlock()
	if n > 0 {
		s.log.Info("log.title_pictures_swept", "files", strconv.Itoa(n))
	}
	return nil
}

// Clear empties one log table completely.
func (s *Service) Clear(ctx context.Context, key string) error {
	for _, t := range store.LogTables {
		if t.Key == key {
			return s.st.ClearLog(ctx, t)
		}
	}
	return store.ErrNotFound
}

// LastRun returns when the cleanup ran last and what it deleted.
func (s *Service) LastRun() (time.Time, map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make(map[string]int64, len(s.last))
	for k, n := range s.last {
		cp[k] = n
	}
	return s.lastRun, cp
}
