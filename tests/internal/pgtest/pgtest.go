// Package pgtest provides isolated-schema PostgreSQL test helpers for tests/ suites.
package pgtest

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/simulation"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

// OpenPool connects to PULSE_TEST_DATABASE_URL and creates an isolated per-test schema.
func OpenPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("PULSE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PULSE_TEST_DATABASE_URL not set; skipping live PostgreSQL test")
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

	schemaName := fmt.Sprintf("pulse_t11_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schemaName)); err != nil {
		adminPool.Close()
		t.Fatalf("create isolated schema %s: %v", schemaName, err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		t.Fatalf("parse DSN: %v", err)
	}
	cfg.MaxConns = 14
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, fmt.Sprintf("SET search_path TO %s", schemaName))
		return err
	}

	testPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		t.Fatalf("create test pool: %v", err)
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

// SetupMigratedSeededDB opens an isolated schema, applies migrations 00001..00004, and seeds 50 clients.
func SetupMigratedSeededDB(t *testing.T) (*pgxpool.Pool, seed.Dataset) {
	t.Helper()
	pool, _ := OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	migrator, err := postgres.NewMigrator(pool)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	if _, err := migrator.Up(ctx); err != nil {
		_ = migrator.Close()
		t.Fatalf("migrator.Up: %v", err)
	}
	_ = migrator.Close()

	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}
	if _, err := postgres.SeedDataset(ctx, pool, ds); err != nil {
		t.Fatalf("SeedDataset: %v", err)
	}
	return pool, ds
}

// NewCoordinator builds a simulation Coordinator wired with a strong HMAC key.
func NewCoordinator(t *testing.T, pool *pgxpool.Pool) (*simulation.Coordinator, *compliance.Engine, *audit.Recorder, *execution.Engine) {
	t.Helper()
	rawKey := []byte("pulse-task011-verification-hmac-key-32b!")
	fp, err := simulation.ComputeKeyFingerprint(rawKey)
	if err != nil {
		t.Fatalf("ComputeKeyFingerprint: %v", err)
	}
	comp, err := compliance.NewEngine(rawKey)
	if err != nil {
		t.Fatalf("compliance.NewEngine: %v", err)
	}
	rec, err := audit.NewRecorder(pool)
	if err != nil {
		t.Fatalf("audit.NewRecorder: %v", err)
	}
	exec, err := execution.NewEngine(pool, comp, rec)
	if err != nil {
		t.Fatalf("execution.NewEngine: %v", err)
	}
	coord, err := simulation.NewCoordinator(pool, comp, fp, rec, exec)
	if err != nil {
		t.Fatalf("simulation.NewCoordinator: %v", err)
	}
	return coord, comp, rec, exec
}

// BuildPolicyAndConfig builds matching Portfolio and Compliance configurations from a seed client.
func BuildPolicyAndConfig(cs seed.ClientSeed) (portfolio.ClientPortfolioConfig, compliance.Policy) {
	restricted := make(map[domain.AssetID]string, len(cs.Restrictions.RestrictedAssets))
	for _, ra := range cs.Restrictions.RestrictedAssets {
		restricted[ra.AssetID] = ra.Reason
	}
	rebalPol := portfolio.DefaultRebalancePolicy()
	cfg := portfolio.ClientPortfolioConfig{
		Client:      cs.Client,
		PortfolioID: cs.PortfolioID,
		Constraints: portfolio.NewClientConstraints(
			cs.Restrictions.MaxEquityWeight,
			cs.Restrictions.MinCashWeight,
			cs.Restrictions.MaxSingleAssetWeight,
			cs.Restrictions.MaxDrawdownLimit,
			cs.Restrictions.MaxAnnualVolatility,
			restricted,
		),
		TargetAllocations: cs.TargetAllocations,
		RebalancePolicy:   rebalPol,
	}
	pol := compliance.NewPolicy(
		"POL-"+cs.Client.ID,
		1,
		cs.Client,
		cs.Restrictions.MaxEquityWeight,
		cs.Restrictions.MinCashWeight,
		cs.Restrictions.MaxSingleAssetWeight,
		cs.Restrictions.MaxDrawdownLimit,
		cs.Restrictions.MaxAnnualVolatility,
		rebalPol.FeeSchedule,
		restricted,
	)
	return cfg, pol
}

// InitialSnapshot returns Tick 0 MarketSnapshot for seedVal and scenarioID.
func InitialSnapshot(t *testing.T, seedVal uint64, scenarioID string) market.MarketSnapshot {
	t.Helper()
	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(seedVal, scenarioID, market.PresetNormalGrowth()))
	if err != nil {
		t.Fatalf("NewMarketAgent: %v", err)
	}
	return mkt.CurrentSnapshot()
}
