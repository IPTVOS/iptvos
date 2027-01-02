package agent

import (
	"cmp"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Control applies one of Main's channel controls (protocol 7, #82):
// start the channel now, stop it now, or read its sources again with the
// viewers staying (a channel that is not running is started).
func (a *Agent) Control(id, action string) {
	switch action {
	case uplink.ControlStart:
		a.failures.Forget(id)
		if _, err := a.channel(id); err != nil {
			a.log.Warn("channel not started for Main", "channel", id, "err", err)
			return
		}
		a.log.Info("channel started for Main", "channel", id)
	case uplink.ControlRestart:
		a.failures.Forget(id)
		if a.restartChannel(id) {
			a.log.Info("channel restarted for Main", "channel", id)
			return
		}
		if _, err := a.channel(id); err != nil {
			a.log.Warn("channel not started for Main's restart", "channel", id, "err", err)
			return
		}
		a.log.Info("channel started for Main's restart", "channel", id)
	case uplink.ControlStop:
		a.mu.Lock()
		c := a.running[id]
		delete(a.running, id)
		a.mu.Unlock()
		if c != nil {
			c.Stop() // its viewers' connections end with its buffer
			a.log.Info("channel stopped for Main", "channel", id)
		}
	case uplink.ControlYield:
		a.yieldKept(id) // one that is only kept running is nobody's
		a.recr().yield(id, cmp.Or(a.keep.yield, keepYield))
		a.mu.Lock()
		c := a.running[id]
		if c == nil || !c.Unwatched() || a.ho.frozen() {
			a.mu.Unlock()
			return
		}
		delete(a.running, id)
		a.mu.Unlock()
		c.Stop()
		a.log.Info("channel nobody watches stopped for another one", "channel", id)
	default:
		a.log.Warn("unknown channel control from Main", "channel", id, "action", action)
	}
}

// restartChannel restarts running channel id: it reads its sources again
// with its viewers staying, or, when its settings changed since it started
// (stale), it is rebuilt with the new ones (its viewers reconnect). False:
// it does not run.
func (a *Agent) restartChannel(id string) bool {
	c := a.runningChannel(id)
	if c == nil {
		return false
	}
	if !a.stale(c) || a.ho.frozen() { // handing over: never stopped, the new process starts it with its config
		c.Restart()
		return true
	}
	a.mu.Lock()
	if a.running[id] == c {
		delete(a.running, id)
	}
	a.mu.Unlock()
	c.Stop()
	if _, err := a.channel(id); err != nil {
		a.log.Warn("channel not started again with its new settings", "channel", id, "err", err)
	}
	return true
}

// runningChannel is the channel id while it runs (nil otherwise).
func (a *Agent) runningChannel(id string) *channel.Channel {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.running[id]
	if c == nil {
		return nil
	}
	select {
	case <-c.Done():
		return nil
	default:
		return c
	}
}
