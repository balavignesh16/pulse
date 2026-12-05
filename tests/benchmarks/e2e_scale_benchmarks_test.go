package benchmarks_test

import (
	"context"
	"fmt"
	"math"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/market"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/simulation"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

func openBenchDB(tb testing.TB, maxConns int32, clientCount int) (*pgxpool.Pool, seed.Dataset) {
	tb.Helper()
	dsn := os.Getenv("PULSE_TEST_DATABASE_URL")
	if dsn == "" {
		tb.Skip("PULSE_TEST_DATABASE_URL not set; skipping live PostgreSQL benchmark")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		tb.Fatalf("connect admin postgres pool: %v", err)
	}
	if err := adminPool.Ping(ctx); err != nil {
		adminPool.Close()
		tb.Fatalf("ping postgres: %v", err)
	}

	schemaName := fmt.Sprintf("pulse_t12_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schemaName)); err != nil {
		adminPool.Close()
		tb.Fatalf("create isolated schema %s: %v", schemaName, err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		tb.Fatalf("parse DSN: %v", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	} else {
		cfg.MaxConns = 16
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, fmt.Sprintf("SET search_path TO %s", schemaName))
		return err
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		tb.Fatalf("create bench pool: %v", err)
	}

	tb.Cleanup(func() {
		pool.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		_, _ = adminPool.Exec(cleanCtx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
	})

	migrator, err := postgres.NewMigrator(pool)
	if err != nil {
		tb.Fatalf("NewMigrator: %v", err)
	}
	if _, err := migrator.Up(ctx); err != nil {
		_ = migrator.Close()
		tb.Fatalf("migrator.Up: %v", err)
	}
	_ = migrator.Close()

	baseDS, err := seed.GenerateDefaultDataset()
	if err != nil {
		tb.Fatalf("GenerateDefaultDataset: %v", err)
	}
	ds := scaleDataset(baseDS, clientCount)
	if _, err := postgres.SeedDataset(ctx, pool, ds); err != nil {
		tb.Fatalf("SeedDataset(%d clients): %v", len(ds.Clients), err)
	}
	return pool, ds
}

func scaleDataset(base seed.Dataset, clientCount int) seed.Dataset {
	if clientCount <= len(base.Clients) {
		return base
	}
	out := seed.Dataset{
		Assets:  base.Assets,
		Clients: make([]seed.ClientSeed, 0, clientCount),
	}
	for i := 0; i < clientCount; i++ {
		tmpl := base.Clients[i%len(base.Clients)]
		cid := fmt.Sprintf("CLIENT-%03d", i+1)

		c := tmpl.Client
		c.ID = cid
		c.Name = fmt.Sprintf("Bench Client %03d", i+1)

		p := tmpl.InitialPortfolio
		p.ClientID = cid
		p.Positions = map[domain.AssetID]domain.Position{}

		restr := tmpl.Restrictions
		raList := make([]seed.RestrictedAsset, len(tmpl.Restrictions.RestrictedAssets))
		copy(raList, tmpl.Restrictions.RestrictedAssets)
		restr.RestrictedAssets = raList

		targets := tmpl.TargetAllocations

		out.Clients = append(out.Clients, seed.ClientSeed{
			Client:            c,
			PortfolioID:       fmt.Sprintf("PORT-%03d", i+1),
			Restrictions:      restr,
			InitialPortfolio:  p,
			TargetAllocations: targets,
		})
	}
	return out
}

func newBenchCoordinator(tb testing.TB, pool *pgxpool.Pool) *simulation.Coordinator {
	tb.Helper()
	rawKey := []byte("pulse-task012-benchmark-hmac-key-32b!")
	fp, err := simulation.ComputeKeyFingerprint(rawKey)
	if err != nil {
		tb.Fatalf("ComputeKeyFingerprint: %v", err)
	}
	comp, err := compliance.NewEngine(rawKey)
	if err != nil {
		tb.Fatalf("compliance.NewEngine: %v", err)
	}
	rec, err := audit.NewRecorder(pool)
	if err != nil {
		tb.Fatalf("audit.NewRecorder: %v", err)
	}
	execEng, err := execution.NewEngine(pool, comp, rec)
	if err != nil {
		tb.Fatalf("execution.NewEngine: %v", err)
	}
	coord, err := simulation.NewCoordinator(pool, comp, fp, rec, execEng)
	if err != nil {
		tb.Fatalf("simulation.NewCoordinator: %v", err)
	}
	return coord
}

func BenchmarkExecutionSingleTradePostgres(b *testing.B) {
	pool, ds := openBenchDB(b, 8, 50)
	ctx := context.Background()

	rawKey := []byte("pulse-task012-benchmark-hmac-key-32b!")
	comp, err := compliance.NewEngine(rawKey)
	if err != nil {
		b.Fatalf("compliance.NewEngine: %v", err)
	}
	rec, err := audit.NewRecorder(pool)
	if err != nil {
		b.Fatalf("audit.NewRecorder: %v", err)
	}
	execEng, err := execution.NewEngine(pool, comp, rec)
	if err != nil {
		b.Fatalf("execution.NewEngine: %v", err)
	}
	repo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		b.Fatalf("NewPortfolioRepository: %v", err)
	}
	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(seed.DefaultSeed, "BENCH-EXEC", market.PresetNormalGrowth()))
	if err != nil {
		b.Fatalf("NewMarketAgent: %v", err)
	}
	snap := mkt.CurrentSnapshot()
	px, _ := snap.Price(domain.AssetShortGovBond)
	cs := ds.Clients[0]
	cfg, pol := buildBenchPolicyAndConfig(cs)
	raAgent := risk.NewRiskAgent()

	latencies := make([]time.Duration, 0, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		lp, err := repo.GetPortfolio(ctx, cs.Client.ID)
		if err != nil {
			b.Fatalf("GetPortfolio: %v", err)
		}
		positions, err := repo.GetPositions(ctx, lp.PortfolioID)
		if err != nil {
			b.Fatalf("GetPositions: %v", err)
		}
		curPort := domain.Portfolio{
			ClientID:       lp.ClientID,
			BaseCurrency:   lp.BaseCurrency,
			Cash:           lp.CashBalance,
			AccountVersion: lp.AccountVersion,
			Positions:      positions,
		}
		prop := domain.TradeProposal{
			ProposalID:     fmt.Sprintf("PROP-EX-BENCH-%d", i),
			IdempotencyKey: fmt.Sprintf("IDEM-EX-BENCH-%d", i),
			ClientID:       cs.Client.ID,
			Tick:           snap.Tick(),
			AssetID:        domain.AssetShortGovBond,
			Side:           domain.SideBuy,
			Quantity:       decimal.NewFromInt(1),
			ReferencePrice: px.Price,
			Rationale:      "exec-bench",
		}
		ra, err := raAgent.Assess(ctx, risk.AssessmentInput{
			Portfolio:    curPort,
			ClientConfig: cfg,
			Proposal:     prop,
			Snapshot:     snap,
		})
		if err != nil {
			b.Fatalf("Assess: %v", err)
		}
		dec, err := comp.Evaluate(ctx, compliance.CheckRequest{
			Portfolio:      curPort,
			Policy:         pol,
			Proposal:       prop,
			RiskAssessment: ra,
			Snapshot:       snap,
		})
		if err != nil || !dec.IsApproved() {
			b.Fatalf("Evaluate: dec=%+v err=%v", dec, err)
		}
		b.StartTimer()
		t0 := time.Now()
		res, err := execEng.Execute(ctx, execution.ExecuteRequest{
			RunID:          "BENCH-EXEC",
			Proposal:       prop,
			RiskAssessment: &ra,
			AssessmentID:   fmt.Sprintf("ASSESS-EX-BENCH-%d", i),
			Decision:       dec,
			Policy:         pol,
			Snapshot:       snap,
		})
		latencies = append(latencies, time.Since(t0))
		if err != nil || res.Status != "EXECUTED" {
			b.Fatalf("Execute: res=%+v err=%v", res, err)
		}
	}
	b.StopTimer()
	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		b.ReportMetric(float64(latencies[len(latencies)*50/100].Microseconds()), "p50_us")
		b.ReportMetric(float64(latencies[len(latencies)*95/100].Microseconds()), "p95_us")
		b.ReportMetric(float64(latencies[len(latencies)*99/100].Microseconds()), "p99_us")
	}
}

func BenchmarkSimulationBaseline50x504(b *testing.B) {
	for _, workers := range []int{1, 4, 8} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			pool, _ := openBenchDB(b, 16, 50)
			coord := newBenchCoordinator(b, pool)
			ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
			defer cancel()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cfg := simulation.DefaultRunConfig(
					fmt.Sprintf("BENCH-50x504-W%d-%d", workers, i),
					"SCEN-BENCH-50x504",
					seed.DefaultSeed,
					simulation.ProfileMarkov,
					workers,
				)
				t0 := time.Now()
				sum, err := coord.Run(ctx, cfg)
				elapsed := time.Since(t0)
				if err != nil || !sum.Invariants.AllSatisfied {
					b.Fatalf("Run failed: err=%v inv=%+v", err, sum.Invariants)
				}
				clientTicks := float64(sum.ClientCount * (sum.CompletedTick + 1))
				b.ReportMetric(elapsed.Seconds(), "wall_s")
				b.ReportMetric(clientTicks/elapsed.Seconds(), "client_ticks/s")
				b.ReportMetric(float64(sum.TotalProposals)/elapsed.Seconds(), "proposals/s")
				b.ReportMetric(float64(sum.TotalExecutions)/elapsed.Seconds(), "executions/s")
			}
		})
	}
}

func BenchmarkSimulationScale500Clients(b *testing.B) {
	for _, ticks := range []int{50, 100} {
		b.Run(fmt.Sprintf("clients=500_ticks=%d", ticks), func(b *testing.B) {
			pool, _ := openBenchDB(b, 24, 500)
			coord := newBenchCoordinator(b, pool)
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
			defer cancel()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cfg := simulation.DefaultRunConfig(
					fmt.Sprintf("BENCH-500x%d-%d", ticks, i),
					"SCEN-BENCH-500",
					seed.DefaultSeed,
					simulation.ProfileMarkov,
					8,
				)
				cfg.TotalTicks = ticks
				t0 := time.Now()
				sum, err := coord.Run(ctx, cfg)
				elapsed := time.Since(t0)
				if err != nil || !sum.Invariants.AllSatisfied {
					b.Fatalf("500-client Run failed: err=%v inv=%+v", err, sum.Invariants)
				}
				clientTicks := float64(sum.ClientCount * (sum.CompletedTick + 1))
				b.ReportMetric(elapsed.Seconds(), "wall_s")
				b.ReportMetric(clientTicks/elapsed.Seconds(), "client_ticks/s")
				b.ReportMetric(float64(sum.TotalProposals)/elapsed.Seconds(), "proposals/s")
				b.ReportMetric(float64(sum.TotalExecutions)/elapsed.Seconds(), "executions/s")
			}
		})
	}
}

func BenchmarkSimulationScale500x504Full(b *testing.B) {
	pool, _ := openBenchDB(b, 24, 500)
	coord := newBenchCoordinator(b, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 420*time.Second)
	defer cancel()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cfg := simulation.DefaultRunConfig(
			fmt.Sprintf("BENCH-500x504-%d", i),
			"SCEN-BENCH-500x504",
			seed.DefaultSeed,
			simulation.ProfileMarkov,
			8,
		)
		t0 := time.Now()
		sum, err := coord.Run(ctx, cfg)
		elapsed := time.Since(t0)
		if err != nil || !sum.Invariants.AllSatisfied {
			b.Fatalf("500x504 Run failed: err=%v inv=%+v", err, sum.Invariants)
		}
		clientTicks := float64(sum.ClientCount * (sum.CompletedTick + 1))
		b.ReportMetric(elapsed.Seconds(), "wall_s")
		b.ReportMetric(clientTicks/elapsed.Seconds(), "client_ticks/s")
		b.ReportMetric(float64(sum.TotalProposals)/elapsed.Seconds(), "proposals/s")
		b.ReportMetric(float64(sum.TotalExecutions)/elapsed.Seconds(), "executions/s")
		b.Logf("500x504 Markov: elapsed=%s proposals=%d approved=%d rejected=%d executions=%d fees=%s",
			elapsed.Round(time.Millisecond), sum.TotalProposals, sum.TotalApproved, sum.TotalRejected, sum.TotalExecutions, sum.TotalFeesINR)
	}
}

func BenchmarkSimulationFinancialAndDBProfile50x504(b *testing.B) {
	for _, prof := range []simulation.RegimeProfile{simulation.ProfileFullCycle, simulation.ProfileMarkov} {
		b.Run(string(prof), func(b *testing.B) {
			pool, _ := openBenchDB(b, 16, 50)
			coord := newBenchCoordinator(b, pool)
			ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
			defer cancel()

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cfg := simulation.DefaultRunConfig(
					fmt.Sprintf("BENCH-FIN-%s-%d", prof, i),
					"SCEN-BENCH-FIN",
					seed.DefaultSeed,
					prof,
					8,
				)
				t0 := time.Now()
				sum, err := coord.Run(ctx, cfg)
				elapsed := time.Since(t0)
				if err != nil || !sum.Invariants.AllSatisfied {
					b.Fatalf("Run(%s) failed: err=%v inv=%+v", prof, err, sum.Invariants)
				}
				b.StopTimer()
				b.ReportMetric(elapsed.Seconds(), "wall_s")
				logFinancialAndDBSummary(b, ctx, pool, sum)
				b.StartTimer()
			}
		})
	}
}

func logFinancialAndDBSummary(b *testing.B, ctx context.Context, pool *pgxpool.Pool, sum simulation.SimulationSummary) {
	b.Helper()
	type tierAgg struct {
		count     int
		sumCumRet float64
		sumVol    float64
		sumMDD    float64
		sumInit   float64
		sumFees   float64
	}
	tiers := map[string]*tierAgg{}
	var totalInit, totalFees float64
	for _, c := range sum.Clients {
		t, ok := tiers[c.RiskProfile]
		if !ok {
			t = &tierAgg{}
			tiers[c.RiskProfile] = t
		}
		cumRet, _ := c.CumulativeReturn.Float64()
		vol, _ := c.AnnualVolatility.Float64()
		mdd, _ := c.MaxDrawdown.Float64()
		initV, _ := c.InitialNAV.Float64()
		feesV, _ := c.TotalFeesCharged.Float64()
		t.count++
		t.sumCumRet += cumRet
		t.sumVol += vol
		t.sumMDD += mdd
		t.sumInit += initV
		t.sumFees += feesV
		totalInit += initV
		totalFees += feesV
	}
	const rf = 0.04
	b.Logf("=== Financial Summary (%s, 50x504, elapsed=%dms, proposals=%d, approved=%d, rejected=%d, execs=%d, fees=%s INR / %.2f bps of init NAV) ===",
		sum.RegimeProfile, sum.ElapsedMS, sum.TotalProposals, sum.TotalApproved, sum.TotalRejected, sum.TotalExecutions, sum.TotalFeesINR, (totalFees/totalInit)*10000.0)
	for _, name := range []string{"CONSERVATIVE", "MODERATE", "BALANCED", "GROWTH", "AGGRESSIVE"} {
		t, ok := tiers[name]
		if !ok || t.count == 0 {
			continue
		}
		meanCum := t.sumCumRet / float64(t.count)
		meanAnn := math.Pow(1.0+meanCum, 0.5) - 1.0 // 504 ticks = 2.0 years
		meanVol := t.sumVol / float64(t.count)
		meanMDD := t.sumMDD / float64(t.count)
		sharpe := 0.0
		if meanVol > 0 {
			sharpe = (meanAnn - rf) / meanVol
		}
		b.Logf("  Tier %-12s n=%2d mean_cum=%+6.2f%% mean_ann=%+6.2f%% mean_vol=%5.2f%% sharpe(Rf=4%%)=%+5.2f mean_mdd=%5.2f%%",
			name, t.count, meanCum*100.0, meanAnn*100.0, meanVol*100.0, sharpe, meanMDD*100.0)
	}

	rows, err := pool.Query(ctx, `
		SELECT relname, n_tup_ins, n_tup_upd, idx_scan, seq_scan
		FROM pg_stat_user_tables
		WHERE schemaname = current_schema()
		ORDER BY n_tup_ins + n_tup_upd DESC
	`)
	if err == nil {
		defer rows.Close()
		b.Logf("=== PostgreSQL Table Activity (schema=%s) ===", sum.RunID)
		for rows.Next() {
			var rel string
			var ins, upd, idx, seq int64
			if err := rows.Scan(&rel, &ins, &upd, &idx, &seq); err == nil {
				b.Logf("  %-26s ins=%6d upd=%6d idx_scan=%7d seq_scan=%5d", rel, ins, upd, idx, seq)
			}
		}
	}
}
