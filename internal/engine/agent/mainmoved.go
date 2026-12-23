package agent

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// mainMoved handles Main's `main_moved` (protocol 24, #147): the signature
// (Main's token key, this server, not expired), then the new address itself
// (its certificate chains to the link CA this server trusts and names the
// host), then the identity keeps it and the link goes there. Anything that
// fails leaves the link as it is: the old Main, or the operator's
// `iptvos main-address`. Viewers keep playing meanwhile (the bridge, K-251).
func (l *LB) mainMoved(m *uplink.MainMoved) {
	u, err := uplink.VerifyMoved(l.id.TokenKey, l.id.LB, m, time.Now())
	if err != nil {
		l.log.Warn("main_moved refused", "err", err)
		return
	}
	if u == l.client.MainURL() {
		return
	}
	if !l.moving.CompareAndSwap(false, true) {
		return
	}
	go func() { // off the control stream: the probe takes up to 15 s
		defer l.moving.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := uplink.ProbeMain(ctx, u, l.id.CAs, l.id.TLS); err != nil {
			l.log.Error("Main says it moved, but the new address does not answer with the link CA: staying", "to", u, "err", err)
			return
		}
		if l.stateDir != "" {
			if err := uplink.RepointIdentity(l.stateDir, u); err != nil {
				l.log.Error("the new Main address could not be kept: staying", "to", u, "err", err)
				return
			}
		}
		l.log.Info("Main moved: connecting to the new address", "from", l.client.MainURL(), "to", u)
		l.client.SetMainURL(u)
	}()
}

// MainURL is the address of Main the link uses now.
func (l *LB) MainURL() string { return l.client.MainURL() }
