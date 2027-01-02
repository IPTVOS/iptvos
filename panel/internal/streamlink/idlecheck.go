package streamlink

import (
	"context"
	"slices"
	"strings"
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
	// did after it ended; idleCheckStops for a server that stops the channel
	// only after its idle time.
	idleCheckAfter = 10 * time.Second
	idleCheckStops = 70 * time.Second
)

// IdleCheck is how a check went.
type IdleCheck struct {
	OK     bool
	Source int    // the source that played (0 the primary)
	Error  string // why none did
	Busy   bool   // no result: the provider had no connection to give, or wants fewer requests
}

// CheckIdle checks channel id. done false: it says nothing about the channel,
// as it runs already, its viewers read the source themselves (direct) or it is made of files, no server can take
// it, or it got no provider connection.
func (e *Engine) CheckIdle(ctx context.Context, id int64) (res IdleCheck, done bool) {
	key, sent := chanID(id), time.Now()
	e.mu.Lock()
	target := e.idleTarget(key, sent)
	sources, after := len(e.chanSrc[key]), idleCheckAfter
	if l := e.live[target]; l != nil && l.rep.Protocol < zapProtocol {
		after = idleCheckStops
	}
	if target != 0 {
		if e.idleChecks == nil {
			e.idleChecks = map[string]time.Time{}
		}
		e.idleChecks[key] = sent.Add(idleCheckWait + after)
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
		e.idleChecks[key] = now.Add(after)
		e.mu.Unlock()
	}()
	if e.control(target, key, uplink.ControlStart) != nil {
		return res, false
	}
	ctx, cancel := context.WithTimeout(ctx, idleCheckWait)
	defer cancel()
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	failed, busy := "", false // the last failure of a source, and that one was not tried for want of a connection
	tried, fails := map[int]bool{}, uint64(0)
	over := func(all bool) (IdleCheck, bool) {
		if busy {
			return IdleCheck{Busy: true}, false
		}
		return IdleCheck{Error: failed}, all && failed != ""
	}
	for {
		e.mu.Lock()
		cs, ok := e.stateAfter(target, key, sent)
		e.mu.Unlock()
		if ok {
			if cs.State == uplink.ChannelRunning {
				return IdleCheck{OK: true, Source: cs.Source}, true
			}
			tried[cs.Source], fails = true, uint64(cs.Failures)
			if cs.Failures > 0 && cs.LastFailure != "" {
				if noVerdict(cs.LastFailure) {
					busy = true
				} else {
					failed = cs.LastFailure
				}
			}
			if cs.State == uplink.ChannelDown && cs.Reason == uplink.ReasonBreakerOpen {
				return over(true)
			}
		}
		select {
		case <-ctx.Done():
			if ctx.Err() != context.DeadlineExceeded {
				return res, false // the panel stops
			}
			// a source is tried twice before the next one
			return over(len(tried) >= sources || fails >= uint64(2*sources))
		case <-t.C:
		}
	}
}

// noVerdict: a failure that says nothing about the source. It was not read
// for want of a provider connection (the agent's words: errProviderFull,
// errSlotUnavailable), or the provider wants fewer requests.
func noVerdict(msg string) bool {
	return strings.Contains(msg, "provider are in use") || strings.Contains(msg, "no provider connection") ||
		failureReason(msg) == store.StartProviderRateLimit
}

// idleTarget is the server that checks channel key (0: no check) (e.mu held).
func (e *Engine) idleTarget(key string, now time.Time) uint32 {
	c, ok := e.chanInfo[key]
	if !ok || c.Opts.Direct() || isPlayout(c.Source) || isIngest(c.Source) {
		return 0
	}
	running, target := e.carriers(key, now)
	if len(running) > 0 || e.kept[key] { // its server starts it by itself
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

// PoolRoom is how many connections provider id has free for channel ch, when
// the panel hands them out itself (ok): those of the accounts that can open
// one of its addresses.
func (e *Engine) PoolRoom(id, ch int64) (free int, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pools[id]
	if p == nil {
		return 0, false
	}
	fits := func(a poolAccount) bool {
		return slices.ContainsFunc(e.chanSrc[chanID(ch)], func(s uplink.Source) bool {
			if s.Provider != id {
				return false
			}
			_, ok := p.accountURL(s.URL, a)
			return ok
		})
	}
	for _, a := range p.accounts {
		if !fits(a) {
			continue
		}
		free += max(e.capOf(id, p, a)-e.slotsOn(id, a.id), 0)
	}
	return max(free-e.titlesOn(id), 0), true
}

// withoutChecks is a report without the channels that run for a check only
// (e.mu held).
func (e *Engine) withoutChecks(rep uplink.Report, now time.Time) uplink.Report {
	if len(e.idleChecks) > 0 {
		rep.ChannelStates = slices.DeleteFunc(slices.Clone(rep.ChannelStates), func(cs uplink.ChannelState) bool { return e.checkingIdle(cs, now) })
	}
	return rep
}
