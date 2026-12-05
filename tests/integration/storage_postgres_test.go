package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

func openTestPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("PULSE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PULSE_TEST_DATABASE_URL not set; skipping live PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin postgres pool: %v", err)
	}
	if err := adminPool.Ping(ctx); err != nil {
		adminPool.Close()
		t.Fatalf("ping postgres: %v", err)
	}

	schemaName := fmt.Sprintf("pulse_test_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schemaName)); err != nil {
		adminPool.Close()
		t.Fatalf("create isolated test schema %s: %v", schemaName, err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		t.Fatalf("parse test DSN: %v", err)
	}
	cfg.MaxConns = 12
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, fmt.Sprintf("SET search_path TO %s", schemaName))
		return err
	}

	testPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		t.Fatalf("create isolated test pool: %v", err)
	}

	t.Cleanup(func() {
		testPool.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = adminPool.Exec(cleanCtx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
	})

	return testPool, schemaName
}

func setupMigratedSeededDB(t *testing.T) (*pgxpool.Pool, seed.Dataset) {
	t.Helper()
	pool, _ := openTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	migrator, err := postgres.NewMigrator(pool)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	defer migrator.Close()

	if _, err := migrator.Up(ctx); err != nil {
		t.Fatalf("migrator.Up: %v", err)
	}

	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}
	if _, err := postgres.SeedDataset(ctx, pool, ds); err != nil {
		t.Fatalf("SeedDataset: %v", err)
	}
	return pool, ds
}

func TestPostgresMigrationsAndIdempotency(t *testing.T) {
	pool, _ := openTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	migrator, err := postgres.NewMigrator(pool)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	defer migrator.Close()

	pending, err := migrator.HasPending(ctx)
	if err != nil || !pending {
		t.Fatalf("expected pending migrations on fresh schema, got pending=%v err=%v", pending, err)
	}

	results, err := migrator.Up(ctx)
	if err != nil || len(results) == 0 {
		t.Fatalf("expected migrations applied, got (%d, %v)", len(results), err)
	}

	version, err := migrator.Version(ctx)
	if err != nil || version < 1 {
		t.Fatalf("expected version >= 1, got (%d, %v)", version, err)
	}

	pendingAfter, err := migrator.HasPending(ctx)
	if err != nil || pendingAfter {
		t.Fatalf("expected no pending migrations after Up, got pending=%v err=%v", pendingAfter, err)
	}

	// Running Up again must be a safe no-op.
	again, err := migrator.Up(ctx)
	if err != nil || len(again) != 0 {
		t.Fatalf("expected 0 migrations on second Up, got (%d, %v)", len(again), err)
	}

	statuses, err := migrator.Status(ctx)
	if err != nil || len(statuses) == 0 {
		t.Fatalf("expected migration statuses, got (%d, %v)", len(statuses), err)
	}
}

func TestPostgresIdempotent50ClientSeeding(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var clientCount, assetCount, portfolioCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM clients`).Scan(&clientCount); err != nil {
		t.Fatalf("count clients: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM assets`).Scan(&assetCount); err != nil {
		t.Fatalf("count assets: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM portfolios`).Scan(&portfolioCount); err != nil {
		t.Fatalf("count portfolios: %v", err)
	}
	if clientCount != 50 || assetCount != 8 || portfolioCount != 50 {
		t.Fatalf("unexpected seed counts: clients=%d assets=%d portfolios=%d", clientCount, assetCount, portfolioCount)
	}

	repo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		t.Fatalf("NewPortfolioRepository: %v", err)
	}
	updated, err := repo.UpdateCashWithLock(ctx, "CLIENT-001", func(_ context.Context, _ postgres.LockedPortfolio) (decimal.Decimal, error) {
		return decimal.RequireFromString("123.45"), nil
	})
	if err != nil {
		t.Fatalf("UpdateCashWithLock: %v", err)
	}
	if updated.AccountVersion != 1 {
		t.Fatalf("expected version 1, got %d", updated.AccountVersion)
	}

	// Re-running SeedDataset must insert 0 rows and preserve existing mutated portfolio state.
	report2, err := postgres.SeedDataset(ctx, pool, ds)
	if err != nil {
		t.Fatalf("second SeedDataset: %v", err)
	}
	if report2.AssetsInserted != 0 || report2.ClientsInserted != 0 || report2.PortfoliosInserted != 0 || report2.AllocationsInserted != 0 {
		t.Fatalf("expected 0 rows inserted on idempotent re-seed, got %#v", report2)
	}
	after, err := repo.GetPortfolio(ctx, "CLIENT-001")
	if err != nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	if !after.CashBalance.Amount.Equal(updated.CashBalance.Amount) || after.AccountVersion != 1 {
		t.Fatalf("idempotent re-seed clobbered existing portfolio: got %#v, want %#v", after, updated)
	}
}

func TestPostgresConstraintsForeignKeysAndPrecision(t *testing.T) {
	pool, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		t.Fatalf("NewPortfolioRepository: %v", err)
	}

	// 1. CHECK: negative cash rejected.
	if _, err := pool.Exec(ctx, `UPDATE portfolios SET cash_balance = -1.00 WHERE client_id = 'CLIENT-001'`); err == nil {
		t.Fatal("expected CHECK constraint failure on negative cash_balance")
	}

	// 2. CHECK: CASH_INR in positions rejected.
	if _, err := pool.Exec(ctx, `INSERT INTO positions (portfolio_id, asset_id, quantity) VALUES ('PORT-CLIENT-001', 'CASH_INR', 10.000000)`); err == nil {
		t.Fatal("expected CHECK constraint failure when inserting CASH_INR into positions")
	}

	// 3. CHECK: negative position quantity rejected.
	if _, err := pool.Exec(ctx, `INSERT INTO positions (portfolio_id, asset_id, quantity) VALUES ('PORT-CLIENT-001', 'EQ_BROAD', -0.000001)`); err == nil {
		t.Fatal("expected CHECK constraint failure on negative position quantity")
	}

	// 4. FK: unregistered asset rejected in positions, target_allocations, client_restricted_assets, market_prices.
	if _, err := pool.Exec(ctx, `INSERT INTO positions (portfolio_id, asset_id, quantity) VALUES ('PORT-CLIENT-001', 'NOT_REGISTERED', 1.000000)`); err == nil {
		t.Fatal("expected FK failure for unregistered asset in positions")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO target_allocations (portfolio_id, asset_id, target_weight) VALUES ('PORT-CLIENT-001', 'NOT_REGISTERED', 0.100000)`); err == nil {
		t.Fatal("expected FK failure for unregistered asset in target_allocations")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO market_prices (asset_id, tick, currency, price) VALUES ('NOT_REGISTERED', 0, 'INR', 100.0000)`); err == nil {
		t.Fatal("expected FK failure for unregistered asset in market_prices")
	}

	// 5. CHECK: non-positive market price and non-INR currency rejected.
	if _, err := pool.Exec(ctx, `INSERT INTO market_prices (asset_id, tick, currency, price) VALUES ('EQ_BROAD', 0, 'INR', 0.0000)`); err == nil {
		t.Fatal("expected CHECK failure for zero market price")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO market_prices (asset_id, tick, currency, price) VALUES ('EQ_BROAD', 0, 'USD', 100.0000)`); err == nil {
		t.Fatal("expected CHECK failure for USD currency")
	}

	// 6. Unique/PK violations on positions and market_prices.
	if _, err := pool.Exec(ctx, `INSERT INTO positions (portfolio_id, asset_id, quantity) VALUES ('PORT-CLIENT-001', 'EQ_BROAD', 12.345678)`); err != nil {
		t.Fatalf("insert valid position: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO positions (portfolio_id, asset_id, quantity) VALUES ('PORT-CLIENT-001', 'EQ_BROAD', 1.000000)`); err == nil {
		t.Fatal("expected PK violation on duplicate (portfolio_id, asset_id)")
	}

	// 7. Decimal precision round-trip for position quantity (6dp) and market price (4dp).
	positions, err := repo.GetPositions(ctx, "PORT-CLIENT-001")
	if err != nil {
		t.Fatalf("GetPositions: %v", err)
	}
	if !positions[domain.AssetBroadMarketEquity].Quantity.Equal(decimal.RequireFromString("12.345678")) {
		t.Fatalf("quantity precision mismatch: got %s", positions[domain.AssetBroadMarketEquity].Quantity.String())
	}

	mp := domain.MarketPrice{
		AssetID: domain.AssetBroadMarketEquity,
		Tick:    42,
		Price:   domain.NewINR(decimal.RequireFromString("1234.5678")),
	}
	if err := repo.InsertMarketPrice(ctx, mp); err != nil {
		t.Fatalf("InsertMarketPrice: %v", err)
	}
	if err := repo.InsertMarketPrice(ctx, mp); err == nil {
		t.Fatal("expected duplicate PK error on (asset_id, tick)")
	}
	prices, err := repo.GetMarketPricesAtTick(ctx, 42)
	if err != nil {
		t.Fatalf("GetMarketPricesAtTick: %v", err)
	}
	if !prices[domain.AssetBroadMarketEquity].Price.Amount.Equal(decimal.RequireFromString("1234.5678")) {
		t.Fatalf("price precision mismatch: got %s", prices[domain.AssetBroadMarketEquity].Price.Amount.String())
	}

	// 8. M-01: Half-even persistence rounding round-trip for position quantity and market price.
	tiePositions := []struct {
		asset domain.AssetID
		in    string
		want  string
	}{
		{domain.AssetLargeCapEquity, "0.0000005", "0"},
		{domain.AssetMidCapEquity, "0.0000015", "0.000002"},
	}
	for _, tc := range tiePositions {
		if err := repo.UpsertPosition(ctx, "PORT-CLIENT-001", domain.Position{
			AssetID:  tc.asset,
			Quantity: decimal.RequireFromString(tc.in),
		}); err != nil {
			t.Fatalf("UpsertPosition(%s, %s): %v", tc.asset, tc.in, err)
		}
	}
	afterTiePos, err := repo.GetPositions(ctx, "PORT-CLIENT-001")
	if err != nil {
		t.Fatalf("GetPositions after ties: %v", err)
	}
	for _, tc := range tiePositions {
		got := afterTiePos[tc.asset].Quantity
		want := decimal.RequireFromString(tc.want)
		if !got.Equal(want) {
			t.Fatalf("half-even quantity round-trip for %s (%s): got %s, want %s", tc.asset, tc.in, got.String(), want.String())
		}
	}

	tiePrices := []struct {
		asset domain.AssetID
		tick  int
		in    string
		want  string
	}{
		{domain.AssetBroadMarketEquity, 43, "1.23445", "1.2344"},
		{domain.AssetLargeCapEquity, 43, "1.23455", "1.2346"},
	}
	for _, tc := range tiePrices {
		if err := repo.InsertMarketPrice(ctx, domain.MarketPrice{
			AssetID: tc.asset,
			Tick:    tc.tick,
			Price:   domain.NewINR(decimal.RequireFromString(tc.in)),
		}); err != nil {
			t.Fatalf("InsertMarketPrice(%s, %s): %v", tc.asset, tc.in, err)
		}
	}
	tick43Prices, err := repo.GetMarketPricesAtTick(ctx, 43)
	if err != nil {
		t.Fatalf("GetMarketPricesAtTick(43): %v", err)
	}
	for _, tc := range tiePrices {
		got := tick43Prices[tc.asset].Price.Amount
		want := decimal.RequireFromString(tc.want)
		if !got.Equal(want) {
			t.Fatalf("half-even price round-trip for %s (%s): got %s, want %s", tc.asset, tc.in, got.String(), want.String())
		}
	}

	// 9. M-02: DB CHECK constraint rejects unregistered asset IDs directly on assets table.
	if _, err := pool.Exec(ctx, `INSERT INTO assets (asset_id, name, category, currency, risk_tier, tradable) VALUES ('UNREGISTERED_ETF', 'Unregistered ETF', 'EQUITY', 'INR', 4, TRUE)`); err == nil {
		t.Fatal("expected CHECK constraint chk_assets_registered_universe failure for unregistered asset ID")
	}
}

func TestPostgresSameClientConcurrentLockingAndDifferentClientParallelism(t *testing.T) {
	pool, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		t.Fatalf("NewPortfolioRepository: %v", err)
	}

	initial, err := repo.GetPortfolio(ctx, "CLIENT-001")
	if err != nil {
		t.Fatalf("GetPortfolio: %v", err)
	}

	// 1. Concurrent updates to the SAME client must serialize cleanly with zero lost updates.
	const workers = 10
	delta := decimal.RequireFromString("100.00")
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.UpdateCashWithLock(ctx, "CLIENT-001", func(_ context.Context, _ postgres.LockedPortfolio) (decimal.Decimal, error) {
				return delta, nil
			})
			errCh <- err
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent same-client update error: %v", err)
		}
	}

	final, err := repo.GetPortfolio(ctx, "CLIENT-001")
	if err != nil {
		t.Fatalf("GetPortfolio final: %v", err)
	}
	wantCash := initial.CashBalance.Amount.Add(decimal.RequireFromString("1000.00"))
	if !final.CashBalance.Amount.Equal(wantCash) || final.AccountVersion != initial.AccountVersion+workers {
		t.Fatalf("lost update detected: got cash=%s ver=%d, want cash=%s ver=%d",
			final.CashBalance.Amount.String(), final.AccountVersion, wantCash.String(), initial.AccountVersion+workers)
	}

	// 2. Explicit row lock on CLIENT-002 must block CLIENT-002 updates while allowing CLIENT-003 concurrently.
	txLock, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatalf("begin lock tx: %v", err)
	}
	defer func() { _ = txLock.Rollback(ctx) }()

	var lockedID string
	if err := txLock.QueryRow(ctx, `SELECT portfolio_id FROM portfolios WHERE client_id = 'CLIENT-002' FOR UPDATE`).Scan(&lockedID); err != nil {
		t.Fatalf("lock CLIENT-002: %v", err)
	}

	// Different client (CLIENT-003) proceeds immediately while CLIENT-002 is locked.
	c3Ctx, c3Cancel := context.WithTimeout(ctx, 2*time.Second)
	defer c3Cancel()
	if _, err := repo.UpdateCashWithLock(c3Ctx, "CLIENT-003", func(_ context.Context, _ postgres.LockedPortfolio) (decimal.Decimal, error) {
		return decimal.RequireFromString("50.00"), nil
	}); err != nil {
		t.Fatalf("different client CLIENT-003 blocked by CLIENT-002 lock: %v", err)
	}

	// Same client (CLIENT-002) must block until txLock releases.
	c2Done := make(chan error, 1)
	go func() {
		_, err := repo.UpdateCashWithLock(ctx, "CLIENT-002", func(_ context.Context, _ postgres.LockedPortfolio) (decimal.Decimal, error) {
			return decimal.RequireFromString("25.00"), nil
		})
		c2Done <- err
	}()

	select {
	case err := <-c2Done:
		t.Fatalf("expected CLIENT-002 update to wait while FOR UPDATE lock held, finished early with err=%v", err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := txLock.Commit(ctx); err != nil {
		t.Fatalf("commit txLock: %v", err)
	}
	if err := <-c2Done; err != nil {
		t.Fatalf("CLIENT-002 update after lock release failed: %v", err)
	}
}

func TestPostgresRollbackAndContextCancellation(t *testing.T) {
	pool, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		t.Fatalf("NewPortfolioRepository: %v", err)
	}

	before, err := repo.GetPortfolio(ctx, "CLIENT-005")
	if err != nil {
		t.Fatalf("GetPortfolio before: %v", err)
	}

	// 1. Callback error triggers rollback with zero state mutation.
	sentinelErr := errors.New("simulated failure")
	if _, err := repo.UpdateCashWithLock(ctx, "CLIENT-005", func(_ context.Context, _ postgres.LockedPortfolio) (decimal.Decimal, error) {
		return decimal.RequireFromString("999.00"), sentinelErr
	}); !errors.Is(err, sentinelErr) {
		t.Fatalf("expected sentinelErr, got %v", err)
	}

	// 2. Context cancellation inside transaction rolls back cleanly.
	cancelCtx, cancelFn := context.WithCancel(ctx)
	if _, err := repo.UpdateCashWithLock(cancelCtx, "CLIENT-005", func(_ context.Context, _ postgres.LockedPortfolio) (decimal.Decimal, error) {
		cancelFn()
		return decimal.RequireFromString("500.00"), nil
	}); err == nil {
		t.Fatal("expected error when context cancelled before update/commit")
	}

	after, err := repo.GetPortfolio(ctx, "CLIENT-005")
	if err != nil {
		t.Fatalf("GetPortfolio after: %v", err)
	}
	if !after.CashBalance.Amount.Equal(before.CashBalance.Amount) || after.AccountVersion != before.AccountVersion {
		t.Fatalf("rollback failed: before=%#v after=%#v", before, after)
	}
}
