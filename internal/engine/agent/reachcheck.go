package agent

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// maxReachWait bounds the requests of Main that run or wait.
const maxReachWait = 8

// answerReachCheck looks at the play addresses Main named from this server
// (uplink.MsgReachCheck: the name, the port, the certificate, the answer)
// and sends Main what it saw. One request after another: Main asks about every
// server with a finding, and a second one waits for the first. Beyond
// maxReachWait it is dropped, and Main counts this server as not having
// answered. It only looks; nothing here changes where viewers go.
func (l *LB) answerReachCheck(req *uplink.ReachCheckRequest) {
	if req == nil || req.Ref == "" || len(req.Ref) > 64 || len(req.Targets) == 0 || len(req.Targets) > reachcheck.MaxTargets {
		return
	}
	if l.reachWait.Add(1) > maxReachWait {
		l.reachWait.Add(-1)
		return
	}
	check := reachcheck.Checker{Own: map[netip.Addr]bool{}}
	for _, s := range req.Own {
		if a, err := netip.ParseAddr(s); err == nil {
			check.Own[a.Unmap()] = true
		}
	}
	go func() {
		defer l.reachWait.Add(-1)
		l.reachTurn.Lock()
		defer l.reachTurn.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ans := uplink.ReachCheckAnswer{Ref: req.Ref, Results: make([]reachcheck.Result, len(req.Targets))}
		var wg sync.WaitGroup
		for i, t := range req.Targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ans.Results[i] = check.Check(ctx, t)
			}()
		}
		wg.Wait()
		if err := l.client.ReachCheck(ctx, ans); err != nil {
			l.log.Debug("reach check not sent", "err", err)
		}
	}()
}
