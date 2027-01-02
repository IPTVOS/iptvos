package agent

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// answerReachCheck looks at the play addresses Main named from this server
// (uplink.MsgReachCheck: the name, the port, the certificate, the answer)
// and sends Main what it saw. One request at a time: another that comes
// meanwhile is dropped, and Main counts this server as not having answered.
// It only looks; nothing here changes where viewers go.
func (l *LB) answerReachCheck(req *uplink.ReachCheckRequest) {
	if req == nil || req.Ref == "" || len(req.Ref) > 64 || len(req.Targets) == 0 || len(req.Targets) > reachcheck.MaxTargets {
		return
	}
	if !l.reachBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer l.reachBusy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ans := uplink.ReachCheckAnswer{Ref: req.Ref, Results: make([]reachcheck.Result, len(req.Targets))}
		var wg sync.WaitGroup
		for i, t := range req.Targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ans.Results[i] = reachcheck.Checker{}.Check(ctx, t)
			}()
		}
		wg.Wait()
		if err := l.client.ReachCheck(ctx, ans); err != nil {
			l.log.Debug("reach check not sent", "err", err)
		}
	}()
}
