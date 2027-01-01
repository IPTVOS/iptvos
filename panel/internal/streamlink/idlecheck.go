package streamlink

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A check of a channel nobody watches (package streamhealth asks for it): the
// channel is started on its server as for a viewer, so the same server, the
// same address and the backups are tried, and stopped once it plays or every
// source has failed. Its failures are the check's result and raise no alarm
// of their own (checkingIdle).

const (
	// idleCheckWait is the longest a check waits for the outcome.
	idleCheckWait = 40 * time.Second
	// idleCheckAfter is how long the reports may still show what the check
	// did after it ended.
	idleCheckAfter = 10 * time.Second
)

// IdleCheck is how a check went.
type IdleCheck struct {
	OK     bool
	Source int    // the source that played (0 the primary)
	Error  string // why none did
}

// CheckIdle checks channel id. done false: it says nothing about the channel,
// as it runs already, its viewers read the source themselves (direct) or it is made of files, no server can take
// it, or it got no provider connection.
func (e *Engine) CheckIdle(ctx context.Context, id int64) (res IdleCheck, done bool) {
	key, sent := chanID(id), time.Now()
	e.mu.Lock()
	target := e.idleTarget(key, sent)
	if target != 0 {
		if e.idleChecks == nil {
			e.idleChecks = map[string]time.Time{}
		}
		e.idleChecks[key] = sent.Add(idleCheckWait + idleCheckAfter)
	}
	e.mu.Unlock()
	if target == 0 {
		return res, false
	}
	defer func() {
		_ = e.control(target, key, uplink.ControlYield) // stays when a viewer came; an older agent stops it after its idle time
		now := time.Now()
		e.mu.Lock()
		for k, until := range e.idleChecks {
			if now.After(until) {
				delete(e.idleChecks, k)
			}
		}
		e.idleChecks[key] = now.Add(idleCheckAfter)
		e.mu.Unlock()
	}()
	if e.control(target, key, uplink.ControlStart) != nil {
		return res, false
	}
	ctx, cancel := context.WithTimeout(ctx, idleCheckWait)
	defer cancel()
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	failed := "" // the last failure; other sources may still be tried
	for {
		e.mu.Lock()
		cs, ok := e.stateAfter(target, key, sent)
		e.mu.Unlock()
		if ok {
			if cs.State == uplink.ChannelRunning {
				return IdleCheck{OK: true, Source: cs.Source}, true
			}
			if cs.Failures > 0 && cs.LastFailure != "" {
				failed = cs.LastFailure
			}
			if cs.State == uplink.ChannelDown && cs.Reason == uplink.ReasonBreakerOpen {
				return idleFailed(failed)
			}
		}
		select {
		case <-ctx.Done():
			if ctx.Err() != context.DeadlineExceeded {
				return res, false // the panel stops
			}
			return idleFailed(failed)
		case <-t.C:
		}
	}
}

// idleFailed is the result of a check without a playing source. Nothing
// failed: it waited for a connection; too many requests: the provider's
// limit, not the channel.
func idleFailed(msg string) (IdleCheck, bool) {
	return IdleCheck{Error: msg}, msg != "" && failureReason(msg) != store.StartProviderRateLimit
}

// idleTarget is the server that checks channel key (0: no check) (e.mu held).
func (e *Engine) idleTarget(key string, now time.Time) uint32 {
	c, ok := e.chanInfo[key]
	if !ok || c.Opts.Direct() || isPlayout(c.Source) {
		return 0
	}
	running, target := e.carriers(key, now)
	if len(running) > 0 {
		return 0
	}
	return target
}

// stateAfter is channel key's state in a report server id sent after t
// (e.mu held).
func (e *Engine) stateAfter(id uint32, key string, t time.Time) (uplink.ChannelState, bool) {
	if l := e.live[id]; l != nil && l.repAt.After(t) {
		for _, cs := range l.rep.ChannelStates {
			if cs.ID == key {
				return cs, true
			}
		}
	}
	return uplink.ChannelState{}, false
}

// checkingIdle: channel cs runs for a check only, so the stream health hears
// of it from the check (e.mu held).
func (e *Engine) checkingIdle(cs uplink.ChannelState, now time.Time) bool {
	return cs.Viewers == 0 && now.Before(e.idleChecks[cs.ID])
}

// PoolRoom is how many connections provider id has free, when the panel hands
// them out itself (ok).
func (e *Engine) PoolRoom(id int64) (free int, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pools[id]
	if p == nil {
		return 0, false
	}
	for _, a := range p.accounts {
		free += max(e.capOf(id, p, a)-e.slotsOn(id, a.id), 0)
	}
	return max(free-e.titlesOn(id), 0), true
}
