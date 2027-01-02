package agent

import "time"

// After an update the sources stay with the workers that read them, which
// run the program of before (worker/program.go). A channel moves to a worker
// of the new one when its source is opened again. One that plays on without
// an end is moved here: at once while nobody watches it, after renewAfter in
// any case. It reads its source again then, as after a short fault of the
// source: its viewers stay.

// Variables for tests.
var (
	renewAfter = 24 * time.Hour
	renewEvery = 5 * time.Second // one channel each time
)

func (a *Agent) renewWorkers(every, after time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
		}
		if a.ho.frozen() {
			continue
		}
		a.mu.Lock()
		pool := a.pool
		a.mu.Unlock()
		for id, since := range pool.Outdated() {
			c := a.runningChannel(id)
			if c == nil || (!c.Unwatched() && time.Since(since) < after) {
				continue
			}
			a.log.Info("channel moves to a worker of the new program", "channel", id)
			c.Restart()
			break
		}
	}
}
