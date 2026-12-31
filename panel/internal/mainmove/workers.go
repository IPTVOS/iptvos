package mainmove

import (
	"context"
	"sync"
)

// Workers runs the panel's background work (newsletters, billing, mail,
// provider logins, downloads, backups, the guide …) only while this panel
// has not moved away (#147): a panel that moved is read only, its database
// is no longer the one in use, and work done here would run twice (mail,
// invoices, provider logins) beside the new Main's. One place decides it:
// every runner iptv-core starts goes through Go.
//
//   - on a panel that moved, Go starts nothing;
//   - when the panel moves while it runs (the claim, mark-moved), the
//     context every runner got is cancelled and each stops at its next
//     tick.
//
// What must keep running on a moved panel (its web server and the moved
// notice, the stream engine's link port that tells load balancers where
// Main went, the settings reload, the update check, the host's metrics) is
// started with the process context, not here.
type Workers struct {
	ctx    context.Context
	cancel context.CancelFunc
	s      *Service
	mu     sync.Mutex
	names  []string
	wg     sync.WaitGroup
}

// Workers returns the runner of this panel's background work under ctx.
func (s *Service) Workers(ctx context.Context) *Workers {
	wctx, cancel := context.WithCancel(ctx)
	w := &Workers{ctx: wctx, cancel: cancel, s: s}
	if s != nil {
		s.OnMoved(cancel)
	}
	return w
}

// Go starts fn with the workers' context unless this panel moved away.
// It tells whether fn was started.
func (w *Workers) Go(name string, fn func(ctx context.Context)) bool {
	if moved, _ := w.s.Moved(); moved || w.ctx.Err() != nil {
		return false
	}
	w.mu.Lock()
	w.names = append(w.names, name)
	w.mu.Unlock()
	w.wg.Go(func() { fn(w.ctx) })
	return true
}

// Wait returns when every runner has finished, after their context ended:
// what one is doing (an e-mail under way) is recorded. False: ctx ended first.
func (w *Workers) Wait(ctx context.Context) bool {
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// Context is the context the runners get: cancelled when the panel moves.
func (w *Workers) Context() context.Context { return w.ctx }

// Started lists the runners started (the tests').
func (w *Workers) Started() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.names...)
}
