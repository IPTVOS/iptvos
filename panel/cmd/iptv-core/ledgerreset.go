package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// ledgerReset empties the credit ledger before going live:
//
//	iptv-core ledger-reset --yes                  all balances become 0
//	iptv-core ledger-reset --yes --keep-balances  balances stay as opening bookings
//
// It is a command on the server only: the panel itself can never change or
// remove bookings.
func ledgerReset(args []string) error {
	fs := flag.NewFlagSet("ledger-reset", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "really remove every credit booking")
	keep := fs.Bool("keep-balances", false, "keep the current balances as opening bookings (default: all 0)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*yes {
		return errors.New("removes every credit booking for good; run again with --yes (and --keep-balances to keep the balances)")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: cfg.DatabaseURL, MaxConns: 2, MinConns: 1})
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	n, err := store.New(pool).ResetLedger(ctx, *keep)
	if err != nil {
		return err
	}
	what := "all balances are 0"
	if *keep {
		what = "balances kept as opening bookings"
	}
	fmt.Printf("credit ledger reset: %d bookings removed, %s\n", n, what)
	return nil
}
