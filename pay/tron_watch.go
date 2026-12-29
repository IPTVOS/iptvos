package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"time"
)

// Read-only chain observation has no access to invoice settlement, wallets or signing.
// The sibling process owns its own data and accepts only one configured test store.
type watchSocket struct{ path, store, network string }
type watchRow struct {
	Order, Asset, Expected, Received, State, Transfer, Address string
	Slot                                                       int
	Expires, Until, Observed                                   int64
	Flagged                                                    bool
}

var duplicateOrder = bad("duplicate_order", "That order is already tracked. Use its existing reservation.")
var unknownOrder = bad("unknown_order", "That order is not tracked.")
var monitorDown = &apiErr{http.StatusServiceUnavailable, "network_down", "This network is not ready right now. Choose another one or try again in a few minutes"}
var amountHeld = bad("no_receiver", "This amount is still held on every free address. Use another amount.")
var receiverBusy = bad("address_open", "A payment window of this address is not over yet, or one of its payments is flagged for follow-up. Try again later.")
var noReceiver = bad("no_receiver", "No receiver is ready. Refresh to check availability.")

var watchAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.[0-9]{1,6})?$`)
var watchNonzero = regexp.MustCompile(`[1-9]`)
var watchOrder = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)

func (c *console) attachWatch(dir string) error {
	if c.TronWatchStore == "" {
		return c.attachPools(dir)
	}
	if c.Network != "testnet" && !c.live() || !regexp.MustCompile(`^st[0-9a-f]{16}$`).MatchString(c.TronWatchStore) {
		return errNotFound
	}
	c.pool = watchSocket{filepath.Join(dir, "tron-watch", "service.sock"), c.TronWatchStore, c.firstNetwork()}
	return c.attachPools(dir)
}
func (w watchSocket) Apply(ctx context.Context, store, actor string, in poolCommand) (*poolSnapshot, error) {
	if store != w.store || in.Action == "link" {
		return nil, errNotFound
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", w.path)
	if err != nil {
		return nil, monitorDown // nothing was asked yet
	}
	defer conn.Close()
	deadline := time.Now().Add(4 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	// An older monitor must reject reservations rather than allocate unchecked addresses.
	if in.Action == "track" {
		in.Action = "reserveVerified"
	}
	if err := json.NewEncoder(conn).Encode([]any{store, actor, in}); err != nil {
		return nil, err
	}
	raw, err := bufio.NewReaderSize(conn, 512<<10).ReadSlice('\n')
	if err != nil {
		return nil, err
	}
	var issue struct{ Error string }
	if json.Unmarshal(raw, &issue) == nil {
		switch issue.Error {
		case "duplicate_order":
			return nil, duplicateOrder
		case "unknown_order":
			return nil, unknownOrder
		case "receiver_busy":
			return nil, receiverBusy
		case "no_receiver":
			return nil, noReceiver
		case "amount_held":
			return nil, amountHeld
		}
	}
	var v poolSnapshot
	if json.Unmarshal(raw, &v) != nil || v.Store != store || (v.Mode != w.network && (w.network != shasta || v.Mode != "Demo")) {
		return nil, errNotFound
	}
	return &v, nil
}
