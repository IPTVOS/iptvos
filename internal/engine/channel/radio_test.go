package channel

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// A radio channel (sound, no picture) with a backup stays on its source: no
// rule that waits for a picture, or judges one, takes it away.
func TestRadioStaysOnItsSource(t *testing.T) {
	t.Parallel()
	moving := new(atomic.Bool)
	for _, c := range []struct {
		name   string
		backup tstest.Gen
	}{{"a radio backup", tstest.Gen{NoVideo: true}}, {"a television backup", tstest.Gen{}}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := poorRun(t, 6*time.Second, picture(moving, tstest.Gen{NoVideo: true}), picture(moving, c.backup))
			if s.ActiveSource != 0 || s.Switches != 0 {
				t.Fatalf("source %d after %d switches: %s", s.ActiveSource, s.Switches, s.LastFailure)
			}
		})
	}
}
