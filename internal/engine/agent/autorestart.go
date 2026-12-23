package agent

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
)

// Auto-Restart (plan §8, #102): a running channel whose config names a
// time (Options.AutoRestart, "HH:MM") is restarted then every day, by the
// server's local clock: its sources are read again with the viewers
// staying (a stale channel is rebuilt with its new settings, control.go).
// A channel that does not run then is left alone; it starts fresh anyway.

// autoRestartTick is how often the times are checked.
const autoRestartTick = 15 * time.Second

// autoRestartWindow: a restart due at HH:MM still happens when the check
// comes a little late, never hours later.
const autoRestartWindow = 2 * time.Minute

func (a *Agent) autoRestartLoop() {
	t := time.NewTicker(autoRestartTick)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case now := <-t.C:
			a.autoRestart(now)
		}
	}
}

// autoRestart restarts the running channels due at now (local time).
func (a *Agent) autoRestart(now time.Time) {
	local := now.Local()
	var due []string
	a.mu.Lock()
	if a.autoDone == nil {
		a.autoDone = map[string]time.Time{}
	}
	tab := a.tab()
	for id, c := range a.running {
		at, ok := autoRestartDue(tab.configs[id].AutoRestart, local) // the time in force now, also for a stale channel
		if !ok || !a.autoDone[id].Before(at) {
			continue
		}
		select {
		case <-c.Done():
			continue
		default:
		}
		a.autoDone[id] = at
		due = append(due, id)
	}
	a.mu.Unlock()
	for _, id := range due {
		if a.restartChannel(id) {
			a.log.Info("channel restarted at its auto-restart time", "channel", id)
		}
	}
}

// autoRestartDue is today's restart time of clock ("HH:MM") when now (local)
// lies within the window after it.
func autoRestartDue(clock string, now time.Time) (time.Time, bool) {
	if clock == "" {
		return time.Time{}, false
	}
	h, m, ok := channel.Clock(clock)
	if !ok {
		return time.Time{}, false
	}
	at := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if now.Before(at) || now.Sub(at) >= autoRestartWindow {
		return time.Time{}, false
	}
	return at, true
}
