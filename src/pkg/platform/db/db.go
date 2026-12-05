package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"pulse/src/pkg/config"
)

// ConnectAndWait initializes a pgx connection pool and waits until PostgreSQL
// responds to Ping within cfg.ConnectTimeout, using bounded backoff retries.
func ConnectAndWait(ctx context.Context, cfg config.DatabaseConfig, logger *slog.Logger) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("parse postgres DSN: %w", err)
	}
	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}

	waitCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()

	backoff := 250 * time.Millisecond
	const maxBackoff = 3 * time.Second

	for attempt := 1; ; attempt++ {
		pool, err := pgxpool.NewWithConfig(waitCtx, poolCfg)
		if err == nil {
			pingCtx, pingCancel := context.WithTimeout(waitCtx, 2*time.Second)
			pingErr := pool.Ping(pingCtx)
			pingCancel()
			if pingErr == nil {
				logger.Info("postgresql connection ready", "attempt", attempt, "host", cfg.Host, "port", cfg.Port, "database", cfg.Name)
				return pool, nil
			}
			pool.Close()
			err = pingErr
		}

		if waitCtx.Err() != nil {
			return nil, fmt.Errorf("postgresql not ready before timeout (%s): %w", cfg.ConnectTimeout, err)
		}

		logger.Warn("waiting for postgresql readiness", "attempt", attempt, "retry_in", backoff.String(), "error", err.Error())
		timer := time.NewTimer(backoff)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("postgresql readiness cancelled: %w", waitCtx.Err())
		case <-timer.C:
		}

		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// Ping verifies live PostgreSQL connectivity on an initialized pool.
func Ping(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("database pool is nil")
	}
	return pool.Ping(ctx)
}
