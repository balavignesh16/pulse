package invariants_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/src/pkg/simulation"
	"pulse/tests/internal/pgtest"
)

type valuationRow struct {
	Tick           int
	ClientID       string
	AccountVersion int64
	CashBalance    string
	HoldingsValue  string
	NAV            string
	CashWeight     string
	EquityWeight   string
	BondWeight     string
	GoldWeight     string
}

type positionRow struct {
	PortfolioID string
	AssetID     string
	Quantity    string
}

type marketPriceRow struct {
	Tick    int
	AssetID string
	Price   string
	Regime  string
}

type decisionRow struct {
	Tick          int
	ClientID      string
	Verdict       string
	ViolatedRules string
}

func fetchValuations(t *testing.T, ctx context.Context, pool *pgxpool.Pool, runID string) []valuationRow {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT tick, client_id, account_version,
		       cash_balance::text, holdings_value::text, nav::text,
		       cash_weight::text, equity_weight::text, bond_weight::text, gold_weight::text
		FROM portfolio_valuations
		WHERE run_id = $1
		ORDER BY tick ASC, client_id ASC
	`, runID)
	if err != nil {
		t.Fatalf("query portfolio_valuations: %v", err)
	}
	defer rows.Close()

	var out []valuationRow
	for rows.Next() {
		var r valuationRow
		if err := rows.Scan(
			&r.Tick, &r.ClientID, &r.AccountVersion,
			&r.CashBalance, &r.HoldingsValue, &r.NAV,
			&r.CashWeight, &r.EquityWeight, &r.BondWeight, &r.GoldWeight,
		); err != nil {
			t.Fatalf("scan portfolio_valuations: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows portfolio_valuations: %v", err)
	}
	return out
}

func fetchPositions(t *testing.T, ctx context.Context, pool *pgxpool.Pool) []positionRow {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT portfolio_id, asset_id, quantity::text
		FROM positions
		ORDER BY portfolio_id ASC, asset_id ASC
	`)
	if err != nil {
		t.Fatalf("query positions: %v", err)
	}
	defer rows.Close()

	var out []positionRow
	for rows.Next() {
		var r positionRow
		if err := rows.Scan(&r.PortfolioID, &r.AssetID, &r.Quantity); err != nil {
			t.Fatalf("scan positions: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows positions: %v", err)
	}
	return out
}

func fetchMarketPrices(t *testing.T, ctx context.Context, pool *pgxpool.Pool, runID string) []marketPriceRow {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT tick, asset_id, price::text, regime
		FROM market_prices
		WHERE run_id = $1
		ORDER BY tick ASC, asset_id ASC
	`, runID)
	if err != nil {
		t.Fatalf("query market_prices: %v", err)
	}
	defer rows.Close()

	var out []marketPriceRow
	for rows.Next() {
		var r marketPriceRow
		if err := rows.Scan(&r.Tick, &r.AssetID, &r.Price, &r.Regime); err != nil {
			t.Fatalf("scan market_prices: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows market_prices: %v", err)
	}
	return out
}

func fetchComplianceDecisions(t *testing.T, ctx context.Context, pool *pgxpool.Pool, runID string) []decisionRow {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT checked_at_tick, client_id, verdict, violated_rules_json::text
		FROM compliance_decisions
		WHERE run_id = $1
		ORDER BY checked_at_tick ASC, client_id ASC, decision_id ASC
	`, runID)
	if err != nil {
		t.Fatalf("query compliance_decisions: %v", err)
	}
	defer rows.Close()

	var out []decisionRow
	for rows.Next() {
		var r decisionRow
		if err := rows.Scan(&r.Tick, &r.ClientID, &r.Verdict, &r.ViolatedRules); err != nil {
			t.Fatalf("scan compliance_decisions: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows compliance_decisions: %v", err)
	}
	return out
}

// TestSystemInvariantsTickByTickReplayParityAndPositionsINV07 verifies INV-07
// across two independent isolated PostgreSQL schemas with WorkerCount=1 vs WorkerCount=8:
// tick-by-tick portfolio_valuations, final positions, market_prices, and compliance_decisions
// must match identically.
func TestSystemInvariantsTickByTickReplayParityAndPositionsINV07(t *testing.T) {
	pool1, _ := pgtest.SetupMigratedSeededDB(t)
	pool2, _ := pgtest.SetupMigratedSeededDB(t)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	coord1, _, _, _ := pgtest.NewCoordinator(t, pool1)
	coord2, _, _, _ := pgtest.NewCoordinator(t, pool2)

	const ticks = 100
	const seedVal uint64 = 20260711
	cfg1 := simulation.DefaultRunConfig("RUN-INV07-PARITY", "SCEN-INV07-PARITY", seedVal, simulation.ProfileFullCycle, 1)
	cfg1.TotalTicks = ticks

	cfg2 := simulation.DefaultRunConfig("RUN-INV07-PARITY", "SCEN-INV07-PARITY", seedVal, simulation.ProfileFullCycle, 8)
	cfg2.TotalTicks = ticks

	sum1, err := coord1.Run(ctx, cfg1)
	if err != nil {
		t.Fatalf("WorkerCount=1 run failed: %v", err)
	}
	sum2, err := coord2.Run(ctx, cfg2)
	if err != nil {
		t.Fatalf("WorkerCount=8 run failed: %v", err)
	}

	if sum1.Status != "COMPLETED" || sum2.Status != "COMPLETED" {
		t.Fatalf("expected COMPLETED runs, got %s and %s", sum1.Status, sum2.Status)
	}
	if !sum1.Invariants.AllSatisfied || !sum2.Invariants.AllSatisfied {
		t.Fatalf("expected all invariants satisfied, got inv1=%+v inv2=%+v", sum1.Invariants, sum2.Invariants)
	}
	if sum1.TotalProposals != sum2.TotalProposals ||
		sum1.TotalApproved != sum2.TotalApproved ||
		sum1.TotalRejected != sum2.TotalRejected ||
		sum1.TotalExecutions != sum2.TotalExecutions ||
		sum1.TotalFeesINR != sum2.TotalFeesINR {
		t.Fatalf("summary mismatch between WorkerCount=1 (%+v) and WorkerCount=8 (%+v)", sum1, sum2)
	}

	vals1 := fetchValuations(t, ctx, pool1, cfg1.RunID)
	vals2 := fetchValuations(t, ctx, pool2, cfg2.RunID)
	if len(vals1) != 50*(ticks+1) || len(vals1) != len(vals2) {
		t.Fatalf("valuation row count mismatch: len1=%d len2=%d expected=%d", len(vals1), len(vals2), 50*(ticks+1))
	}
	for i := range vals1 {
		if vals1[i] != vals2[i] {
			t.Fatalf("INV-07 valuation mismatch at index %d: w1=%+v w8=%+v", i, vals1[i], vals2[i])
		}
	}

	pos1 := fetchPositions(t, ctx, pool1)
	pos2 := fetchPositions(t, ctx, pool2)
	if len(pos1) != len(pos2) {
		t.Fatalf("positions row count mismatch: len1=%d len2=%d", len(pos1), len(pos2))
	}
	for i := range pos1 {
		if pos1[i] != pos2[i] {
			t.Fatalf("INV-07 position mismatch at index %d: w1=%+v w8=%+v", i, pos1[i], pos2[i])
		}
	}

	mp1 := fetchMarketPrices(t, ctx, pool1, cfg1.RunID)
	mp2 := fetchMarketPrices(t, ctx, pool2, cfg2.RunID)
	if len(mp1) == 0 || len(mp1) != len(mp2) {
		t.Fatalf("market_prices row count mismatch: len1=%d len2=%d", len(mp1), len(mp2))
	}
	for i := range mp1 {
		if mp1[i] != mp2[i] {
			t.Fatalf("INV-07 market_prices mismatch at index %d: w1=%+v w8=%+v", i, mp1[i], mp2[i])
		}
	}

	dec1 := fetchComplianceDecisions(t, ctx, pool1, cfg1.RunID)
	dec2 := fetchComplianceDecisions(t, ctx, pool2, cfg2.RunID)
	if len(dec1) != len(dec2) {
		t.Fatalf("compliance_decisions row count mismatch: len1=%d len2=%d", len(dec1), len(dec2))
	}
	for i := range dec1 {
		if dec1[i] != dec2[i] {
			t.Fatalf("INV-07 compliance_decisions mismatch at index %d: w1=%+v w8=%+v", i, dec1[i], dec2[i])
		}
	}

	t.Logf("INV-07 parity verified across %d valuations, %d positions, %d market_prices, %d compliance_decisions",
		len(vals1), len(pos1), len(mp1), len(dec1))
}

// TestSystemInvariantsFullHorizonMarkov50x504 verifies INV-01 through INV-06 across a full
// 50-client x 504-tick Markov-switching simulation against live PostgreSQL within 180s.
func TestSystemInvariantsFullHorizonMarkov50x504(t *testing.T) {
	pool, _ := pgtest.SetupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	coord, _, rec, _ := pgtest.NewCoordinator(t, pool)
	cfg := simulation.DefaultRunConfig("RUN-FULL-MARKOV-504", "SCEN-FULL-MARKOV-504", 20260504, simulation.ProfileMarkov, 8)

	start := time.Now()
	sum, err := coord.Run(ctx, cfg)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("full 50x504 Markov run failed after %s: %v", elapsed, err)
	}
	if elapsed >= 180*time.Second {
		t.Fatalf("full 50x504 Markov run exceeded 180s budget: %s", elapsed)
	}
	if sum.Status != "COMPLETED" || sum.CompletedTick != 504 || !sum.Invariants.AllSatisfied {
		t.Fatalf("unexpected completion/invariant state: status=%s tick=%d inv=%+v", sum.Status, sum.CompletedTick, sum.Invariants)
	}

	var valCount, negCashCount, nonPosQtyCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM portfolio_valuations WHERE run_id = $1`, cfg.RunID).Scan(&valCount); err != nil {
		t.Fatalf("count portfolio_valuations: %v", err)
	}
	if valCount != 50*505 {
		t.Fatalf("expected 25250 portfolio_valuations rows (50 clients x ticks 0..504), got %d", valCount)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM portfolios WHERE cash_balance < 0`).Scan(&negCashCount); err != nil {
		t.Fatalf("count negative cash_balance: %v", err)
	}
	if negCashCount != 0 {
		t.Fatalf("INV-01 breach: found %d portfolios with negative cash_balance", negCashCount)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM positions WHERE quantity <= 0`).Scan(&nonPosQtyCount); err != nil {
		t.Fatalf("count non-positive positions: %v", err)
	}
	if nonPosQtyCount != 0 {
		t.Fatalf("INV-01 breach: found %d positions with quantity <= 0", nonPosQtyCount)
	}

	chainRep, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chainRep.Verified {
		t.Fatalf("VerifyChainIntegrity failed: rep=%+v err=%v", chainRep, err)
	}
	compRep, err := rec.VerifyAuditCompleteness(ctx, cfg.RunID)
	if err != nil || !compRep.Complete {
		t.Fatalf("VerifyAuditCompleteness failed: rep=%+v err=%v", compRep, err)
	}

	t.Logf("50x504 Markov completed in %s: proposals=%d approved=%d rejected=%d executions=%d fees=%s chain_events=%d",
		elapsed.Round(time.Millisecond), sum.TotalProposals, sum.TotalApproved, sum.TotalRejected, sum.TotalExecutions, sum.TotalFeesINR, chainRep.TotalEvents)
	_ = fmt.Sprintf("verified")
}
