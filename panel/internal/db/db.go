// Package db owns the PostgreSQL connection pool and schema migrations
// (migrate.go).
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PoolOptions struct {
	URL      string
	MaxConns int32
	MinConns int32
	// MaxConnIdleTime closes a connection unused this long (down to MinConns);
	// 0 is 5 minutes. The keeper (idle.go) runs until ctx is done.
	MaxConnIdleTime time.Duration
	// OnRetry is called for every failed connection attempt while waiting.
	OnRetry func(err error)
}

// Connect opens a pgx connection pool, retrying for up to a minute so the
// service survives the database container starting slowly.
func Connect(ctx context.Context, o PoolOptions) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(o.URL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	cfg.MaxConns = o.MaxConns
	cfg.MinConns = o.MinConns
	cfg.MaxConnIdleTime = 5 * time.Minute
	if o.MaxConnIdleTime > 0 {
		cfg.MaxConnIdleTime = o.MaxConnIdleTime
	}
	cfg.MaxConnLifetime = time.Hour
	// idle connections are closed by the keeper (idle.go)
	cfg.HealthCheckPeriod = cfg.MaxConnLifetime
	// the host command tells the panel's statements from an operator's by this
	// name (deploy/panel/iptvos, db_works)
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = "iptv-core"
	}
	k := newKeeper(cfg.MaxConnIdleTime, cfg.MinConns, cfg.MaxConns)
	cfg.ConnConfig.Tracer = k
	cfg.BeforeClose = k.forget

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(time.Minute)
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = pool.Ping(pingCtx)
		cancel()
		if err == nil {
			go k.run(ctx, pool)
			return pool, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("connect to database: %w", err)
		}
		if o.OnRetry != nil {
			o.OnRetry(err)
		}
		time.Sleep(2 * time.Second)
	}
}
