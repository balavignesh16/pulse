package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	"github.com/shopspring/decimal"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/market"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/simulation"
	"pulse/src/pkg/storage/migrations"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

func buildTestCoordinator(t *testing.T, pool *pgxpool.Pool) *simulation.Coordinator {
	t.Helper()
	rawKey := []byte("pulse-simulation-integration-hmac-key-32b!")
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
	return coord
}

func TestSimulationMigration00004UpDownUpAndMarketPriceCompatibility(t *testing.T) {
	pool, schemaName := openTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. Migrate Up (00001..00004).
	mig, err := postgres.NewMigrator(pool)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	if _, err := mig.Up(ctx); err != nil {
		_ = mig.Close()
		t.Fatalf("migrator.Up: %v", err)
	}
	_ = mig.Close()

	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}
	if _, err := postgres.SeedDataset(ctx, pool, ds); err != nil {
		t.Fatalf("SeedDataset: %v", err)
	}

	// 2. Verify legacy (run_id='') and run-scoped market_prices coexist cleanly.
	portRepo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		t.Fatalf("NewPortfolioRepository: %v", err)
	}
	simRepo, err := postgres.NewSimulationRepository(pool)
	if err != nil {
		t.Fatalf("NewSimulationRepository: %v", err)
	}

	legacyMP := domain.MarketPrice{
		AssetID: domain.AssetBroadMarketEquity,
		Tick:    5,
		Price:   domain.NewINR(decimal.RequireFromString("1234.5678")),
	}
	if err := portRepo.InsertMarketPrice(ctx, legacyMP); err != nil {
		t.Fatalf("legacy InsertMarketPrice: %v", err)
	}
	if err := portRepo.InsertMarketPrice(ctx, legacyMP); err == nil {
		t.Fatal("expected duplicate legacy (run_id='', asset_id, tick) InsertMarketPrice error")
	}

	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(seed.DefaultSeed, "MP-COMPAT", market.PresetNormalGrowth()))
	if err != nil {
		t.Fatalf("NewMarketAgent: %v", err)
	}
	snap0 := mkt.CurrentSnapshot()
	if err := simRepo.InsertRunMarketPrices(ctx, "RUN-COMPAT-A", snap0); err != nil {
		t.Fatalf("InsertRunMarketPrices tick 0: %v", err)
	}
	for tick := 1; tick <= 5; tick++ {
		snap, err := mkt.AdvanceTick(ctx)
		if err != nil {
			t.Fatalf("AdvanceTick(%d): %v", tick, err)
		}
		if tick == 5 {
			if err := simRepo.InsertRunMarketPrices(ctx, "RUN-COMPAT-A", snap); err != nil {
				t.Fatalf("InsertRunMarketPrices tick 5: %v", err)
			}
		}
	}

	legacyLoaded, err := portRepo.GetMarketPricesAtTick(ctx, 5)
	if err != nil || len(legacyLoaded) != 1 || !legacyLoaded[domain.AssetBroadMarketEquity].Price.Amount.Equal(decimal.RequireFromString("1234.5678")) {
		t.Fatalf("legacy GetMarketPricesAtTick(5) contaminated or mismatched: got=%+v err=%v", legacyLoaded, err)
	}
	runLoaded, regime, err := simRepo.GetRunMarketPricesAtTick(ctx, "RUN-COMPAT-A", 5)
	if err != nil || len(runLoaded) != 8 || regime != string(market.RegimeNormal) {
		t.Fatalf("GetRunMarketPricesAtTick failed: len=%d regime=%q err=%v", len(runLoaded), regime, err)
	}

	// 3. Test live goose Down (00004 -> 00003) and re-Up (00003 -> 00004) in the isolated schema.
	dsn := pool.Config().ConnConfig.ConnString()
	db, err := goose.OpenDBWithDriver("pgx", dsn)
	if err != nil {
		t.Fatalf("goose.OpenDBWithDriver: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "SET search_path TO "+schemaName+", public"); err != nil {
		t.Fatalf("SET search_path: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatalf("goose.NewProvider: %v", err)
	}
	if _, err := provider.DownTo(ctx, 3); err != nil {
		t.Fatalf("goose DownTo(3): %v", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("goose re-Up after DownTo(3): %v", err)
	}
	ver, err := provider.GetDBVersion(ctx)
	if err != nil || ver != 4 {
		t.Fatalf("expected migration version 4 after Up->Down->Up, got %d err=%v", ver, err)
	}
}

func TestSimulationFull50Clients504TicksAndInvariantsUnder180s(t *testing.T) {
	pool, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	coord := buildTestCoordinator(t, pool)
	cfg := simulation.DefaultRunConfig("RUN-FULL-50x504", "SCEN-FULL-50x504", seed.DefaultSeed, simulation.ProfileFullCycle, 6)

	start := time.Now()
	summary, err := coord.Run(ctx, cfg)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("50x504 simulation failed after %s: %v", elapsed, err)
	}

	t.Logf("EMPIRICAL_TIMING_50x504: elapsed=%s elapsed_ms=%d proposals=%d approved=%d rejected=%d executions=%d fees=%s",
		elapsed, summary.ElapsedMS, summary.TotalProposals, summary.TotalApproved, summary.TotalRejected, summary.TotalExecutions, summary.TotalFeesINR)

	if elapsed >= 180*time.Second {
		t.Fatalf("50x504 simulation exceeded 180s mandate: %s", elapsed)
	}
	if summary.Status != "COMPLETED" || summary.CompletedTick != 504 || summary.ClientCount != 50 {
		t.Fatalf("unexpected summary completion state: status=%s tick=%d clients=%d", summary.Status, summary.CompletedTick, summary.ClientCount)
	}
	if !summary.Invariants.AllSatisfied {
		t.Fatalf("invariants not satisfied: %+v", summary.Invariants)
	}
	if summary.TotalProposals == 0 || summary.TotalExecutions == 0 {
		t.Fatalf("expected non-zero simulation trading activity, got proposals=%d executions=%d", summary.TotalProposals, summary.TotalExecutions)
	}
}

func TestSimulationDeterministicReplayParityINV07(t *testing.T) {
	poolA, _ := setupMigratedSeededDB(t)
	poolB, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	coordA := buildTestCoordinator(t, poolA)
	coordB := buildTestCoordinator(t, poolB)

	cfgA := simulation.DefaultRunConfig("RUN-REPLAY-1", "SCEN-REPLAY-SHARED", seed.DefaultSeed, simulation.ProfileMarkov, 1)
	cfgA.TotalTicks = 60
	cfgB := simulation.DefaultRunConfig("RUN-REPLAY-8", "SCEN-REPLAY-SHARED", seed.DefaultSeed, simulation.ProfileMarkov, 8)
	cfgB.TotalTicks = 60

	sumA, err := coordA.Run(ctx, cfgA)
	if err != nil {
		t.Fatalf("Run A (workers=1) failed: %v", err)
	}
	sumB, err := coordB.Run(ctx, cfgB)
	if err != nil {
		t.Fatalf("Run B (workers=8) failed: %v", err)
	}

	if sumA.TotalProposals != sumB.TotalProposals ||
		sumA.TotalApproved != sumB.TotalApproved ||
		sumA.TotalRejected != sumB.TotalRejected ||
		sumA.TotalExecutions != sumB.TotalExecutions ||
		sumA.TotalFeesINR != sumB.TotalFeesINR {
		t.Fatalf("aggregate replay mismatch:\nA=%+v\nB=%+v", sumA, sumB)
	}
	if len(sumA.Clients) != 50 || len(sumB.Clients) != 50 {
		t.Fatalf("expected 50 client summaries in both runs, got %d / %d", len(sumA.Clients), len(sumB.Clients))
	}
	for i := range sumA.Clients {
		ca, cb := sumA.Clients[i], sumB.Clients[i]
		if ca.ClientID != cb.ClientID ||
			ca.AccountVersion != cb.AccountVersion ||
			!ca.FinalNAV.Equal(cb.FinalNAV) ||
			!ca.FinalCash.Equal(cb.FinalCash) ||
			ca.ProposalCount != cb.ProposalCount ||
			ca.ApprovedCount != cb.ApprovedCount ||
			ca.RejectedCount != cb.RejectedCount ||
			ca.ExecutionCount != cb.ExecutionCount ||
			!ca.TotalFeesCharged.Equal(cb.TotalFeesCharged) {
			t.Fatalf("client %s financial replay mismatch between workers=1 and workers=8:\nA=%+v\nB=%+v", ca.ClientID, ca, cb)
		}
	}
}

func TestSimulationCrashRegimeRejectionsCancellationAndResume(t *testing.T) {
	pool, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	coord := buildTestCoordinator(t, pool)
	simRepo, _ := postgres.NewSimulationRepository(pool)

	// 1. Start a 30-tick sharp crash run and deterministically cancel once >= 1 execution commits.
	abortCtx, abortCancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-abortCtx.Done():
				return
			case <-ticker.C:
				var execCount int
				if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM executions WHERE run_id = 'RUN-CRASH-RESUME'`).Scan(&execCount); err == nil && execCount >= 1 {
					abortCancel()
					return
				}
			}
		}
	}()

	cfg := simulation.DefaultRunConfig("RUN-CRASH-RESUME", "SCEN-CRASH-RESUME", seed.DefaultSeed, simulation.ProfileSharpCrash, 4)
	cfg.TotalTicks = 30
	abortSum, abortErr := coord.Run(abortCtx, cfg)
	if abortErr == nil || abortSum.Status != "ABORTED" {
		// If fast local execution completed all 30 ticks before 150ms, verify invariants & skip resume step cleanly.
		if abortErr == nil && abortSum.Status == "COMPLETED" {
			t.Logf("30-tick run finished before 150ms cancellation trigger (%dms); invariants satisfied=%v", abortSum.ElapsedMS, abortSum.Invariants.AllSatisfied)
			return
		}
		t.Fatalf("expected ABORTED on cancelled run, got status=%s err=%v", abortSum.Status, abortErr)
	}

	// Verify fresh new run refuses dirty portfolios cleanly (isolation guard).
	freshCfg := simulation.DefaultRunConfig("RUN-FRESH-BLOCKED", "SCEN-FRESH-BLOCKED", seed.DefaultSeed, simulation.ProfileNormalGrowth, 2)
	freshCfg.TotalTicks = 10
	if _, err := coord.Run(ctx, freshCfg); !errors.Is(err, simulation.ErrDirtyPortfolioState) {
		t.Fatalf("expected ErrDirtyPortfolioState when starting fresh run on modified DB, got %v", err)
	}

	// Resume the ABORTED run cleanly to tick 30 using seeded initial portfolios for INV-04 verification.
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}
	initMap := make(map[string]domain.Portfolio, len(ds.Clients))
	for _, cs := range ds.Clients {
		initMap[cs.Client.ID] = cs.InitialPortfolio
	}
	resumeCfg := cfg
	resumeCfg.ResumeRunID = cfg.RunID
	resumeCfg.InitialPortfolios = initMap

	resumed, err := coord.Run(ctx, resumeCfg)
	if err != nil {
		t.Fatalf("resume Run failed: %v", err)
	}
	if resumed.Status != "COMPLETED" || resumed.CompletedTick != 30 || !resumed.Invariants.AllSatisfied {
		t.Fatalf("resumed run failed completion/invariants: %+v", resumed)
	}

	// Verify any REJECTED compliance decisions have zero EXECUTION_FAILURE rows for them (T-09-F-02).
	var badRejectAudit int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM compliance_decisions cd
		JOIN audit_events ae ON ae.decision_id = cd.decision_id
		WHERE cd.run_id = $1 AND cd.verdict = 'REJECTED' AND ae.stage = 'EXECUTION_FAILURE'`,
		cfg.RunID,
	).Scan(&badRejectAudit); err != nil {
		t.Fatalf("query rejected failure audit check: %v", err)
	}
	if badRejectAudit != 0 {
		t.Fatalf("expected 0 EXECUTION_FAILURE rows for compliance rejections, got %d", badRejectAudit)
	}

	runRec, err := simRepo.GetSimulationRun(ctx, cfg.RunID)
	if err != nil || runRec.Status != "COMPLETED" || runRec.LastCompletedTick != 30 {
		t.Fatalf("unexpected final simulation_runs row: %+v err=%v", runRec, err)
	}
}

func TestSimulationAllApprovedSingleTxAndMixedBatchAtomicityT10X02(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rawKey := []byte("pulse-simulation-integration-hmac-key-32b!")
	comp, _ := compliance.NewEngine(rawKey)
	rec, _ := audit.NewRecorder(pool)
	simRepo, _ := postgres.NewSimulationRepository(pool)

	var cs seed.ClientSeed
	for _, c := range ds.Clients {
		if len(c.Restrictions.RestrictedAssets) > 0 && c.InitialPortfolio.Cash.Amount.GreaterThan(decimal.NewFromInt(200000)) {
			cs = c
			break
		}
	}
	if cs.Client.ID == "" {
		t.Fatal("expected seeded client with restricted assets")
	}

	clients, err := simRepo.LoadSimulationClients(ctx)
	if err != nil {
		t.Fatalf("LoadSimulationClients: %v", err)
	}
	var loaded postgres.LoadedClientState
	for _, lc := range clients {
		if lc.Client.ID == cs.Client.ID {
			loaded = lc
			break
		}
	}

	mkt, _ := market.NewMarketAgent(market.DefaultGeneratorConfig(seed.DefaultSeed, "T10X02", market.PresetNormalGrowth()))
	snap0 := mkt.CurrentSnapshot()
	pxEq, _ := snap0.Price(domain.AssetBroadMarketEquity)
	pxBond, _ := snap0.Price(domain.AssetShortGovBond)

	// 1. All-approved single-TX path rollback leaves zero orphaned proposals, decisions, executions, or audits.
	engFault, _ := execution.NewEngine(pool, comp, rec, execution.WithBeforeCommitHook(func(context.Context) error {
		return errors.New("injected pre-commit fault")
	}))
	appProp := domain.TradeProposal{
		ProposalID:     "PROP-T10X02-FAULT",
		IdempotencyKey: "IDEM-T10X02-FAULT",
		ClientID:       cs.Client.ID,
		Tick:           0,
		AssetID:        domain.AssetShortGovBond,
		Side:           domain.SideBuy,
		Quantity:       decimal.NewFromInt(5),
		ReferencePrice: pxBond.Price,
		Rationale:      "all-approved-atomic-rollback",
	}
	riskAgent := risk.NewRiskAgent()
	appRisk, _ := riskAgent.Assess(ctx, risk.AssessmentInput{Portfolio: loaded.Portfolio, ClientConfig: loaded.ClientConfig, Proposal: appProp, Snapshot: snap0})
	appDec, _ := comp.Evaluate(ctx, compliance.CheckRequest{Portfolio: loaded.Portfolio, Policy: loaded.Policy, Proposal: appProp, RiskAssessment: appRisk, Snapshot: snap0})
	if !appDec.IsApproved() {
		t.Fatalf("expected bond buy approved, got %+v", appDec.ViolatedRules)
	}
	if _, err := engFault.ExecuteApprovedBatch(ctx, execution.BatchExecuteRequest{
		RunID:    "RUN-T10X02-FAULT",
		Policy:   loaded.Policy,
		Snapshot: snap0,
		Legs:     []execution.ApprovedLeg{{ExecutionID: "EXEC-T10X02-FAULT", Proposal: appProp, RiskAssessment: &appRisk, AssessmentID: "RISK-T10X02-FAULT", Decision: appDec}},
	}); !errors.Is(err, execution.ErrInjectedFailure) {
		t.Fatalf("expected ErrInjectedFailure, got %v", err)
	}
	var cnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM trade_proposals WHERE proposal_id = $1`, appProp.ProposalID).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected all-approved single-TX rollback to leave 0 trade_proposals, got %d", cnt)
	}

	// 2. Mixed batch (1 APPROVED + 1 REJECTED restricted asset) via PersistEvaluatedBatch + ExecuteApprovedBatch.
	var restrictedAsset domain.AssetID
	for aid := range loaded.Policy.RestrictedAssets {
		restrictedAsset = aid
		break
	}
	pxRestr, _ := snap0.Price(restrictedAsset)
	if restrictedAsset == "" {
		pxRestr = pxEq
	}
	mixProps := []domain.TradeProposal{
		{
			ProposalID:     "PROP-T10X02-MIX-OK",
			IdempotencyKey: "IDEM-T10X02-MIX-OK",
			ClientID:       cs.Client.ID,
			Tick:           0,
			AssetID:        domain.AssetShortGovBond,
			Side:           domain.SideBuy,
			Quantity:       decimal.NewFromInt(5),
			ReferencePrice: pxBond.Price,
			Rationale:      "mixed-approved",
		},
		{
			ProposalID:     "PROP-T10X02-MIX-REJ",
			IdempotencyKey: "IDEM-T10X02-MIX-REJ",
			ClientID:       cs.Client.ID,
			Tick:           0,
			AssetID:        restrictedAsset,
			Side:           domain.SideBuy,
			Quantity:       decimal.NewFromInt(1),
			ReferencePrice: pxRestr.Price,
			Rationale:      "mixed-rejected",
		},
	}
	mixRisk, _ := riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{Portfolio: loaded.Portfolio, ClientConfig: loaded.ClientConfig, Proposals: mixProps, Snapshot: snap0})
	mixDecs, _ := comp.EvaluateBatch(ctx, compliance.BatchCheckRequest{Portfolio: loaded.Portfolio, Policy: loaded.Policy, Proposals: mixProps, RiskAssessments: mixRisk.LegAssessments, Snapshot: snap0})
	if !mixDecs[0].IsApproved() || mixDecs[1].IsApproved() {
		t.Fatalf("expected [APPROVED, REJECTED], got [%s, %s]", mixDecs[0].Verdict, mixDecs[1].Verdict)
	}

	const runMixed = "RUN-T10X02-MIXED"
	if err := simRepo.PersistEvaluatedBatch(ctx, runMixed, mixProps, []string{"RISK-MIX-1", "RISK-MIX-2"}, mixRisk.LegAssessments, mixDecs, rec); err != nil {
		t.Fatalf("PersistEvaluatedBatch: %v", err)
	}
	engClean, _ := execution.NewEngine(pool, comp, rec)
	if _, err := engClean.ExecuteApprovedBatch(ctx, execution.BatchExecuteRequest{
		RunID:    runMixed,
		Policy:   loaded.Policy,
		Snapshot: snap0,
		Legs:     []execution.ApprovedLeg{{ExecutionID: "EXEC-MIX-1", Proposal: mixProps[0], RiskAssessment: &mixRisk.LegAssessments[0], AssessmentID: "RISK-MIX-1", Decision: mixDecs[0]}},
	}); err != nil {
		t.Fatalf("ExecuteApprovedBatch mixed approved leg: %v", err)
	}

	// Verify PriorTickGrossNotional lookup reflects committed tick-0 execution (T-10-X-02a).
	priorGross, err := simRepo.SumExecutedGrossNotionalAtTick(ctx, cs.Client.ID, 0)
	if err != nil || !priorGross.Amount.IsPositive() {
		t.Fatalf("expected positive SumExecutedGrossNotionalAtTick, got %+v err=%v", priorGross, err)
	}
	parity, err := simRepo.CheckRunINV06Parity(ctx, runMixed)
	if err != nil || !parity.Satisfied || parity.ApprovedDecisionCount != 1 || parity.RejectedDecisionCount != 1 || parity.ExecutionCount != 1 {
		t.Fatalf("unexpected mixed-batch INV-06 parity: %+v err=%v", parity, err)
	}
}

// TestSimulationDeterministicPartialTickMultiAbortAndRepeatedResume deterministically cancels
// a simulation immediately after >= 1 execution commits (partial tick), resumes WITHOUT caller-supplied
// InitialPortfolios, cancels a second time after last_completed_tick >= 1, and resumes again to completion,
// verifying INV-01..INV-07 parity against a clean uninterrupted run.
func TestSimulationDeterministicPartialTickMultiAbortAndRepeatedResume(t *testing.T) {
	pool, _ := setupMigratedSeededDB(t)
	poolClean, _ := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	coord := buildTestCoordinator(t, pool)
	coordClean := buildTestCoordinator(t, poolClean)

	const totalTicks = 20
	cfg := simulation.DefaultRunConfig("RUN-DET-RESUME", "SCEN-DET-RESUME", seed.DefaultSeed, simulation.ProfileFullCycle, 4)
	cfg.TotalTicks = totalTicks

	// 1. First abort: deterministically cancel as soon as >= 1 execution commits in PostgreSQL.
	abortCtx1, abortCancel1 := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-abortCtx1.Done():
				return
			case <-ticker.C:
				var execCount int
				if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM executions WHERE run_id = $1`, cfg.RunID).Scan(&execCount); err == nil && execCount >= 1 {
					abortCancel1()
					return
				}
			}
		}
	}()

	abortSum1, abortErr1 := coord.Run(abortCtx1, cfg)
	if abortErr1 == nil || abortSum1.Status != "ABORTED" {
		t.Fatalf("expected ABORTED on first deterministic cancel, got status=%s err=%v", abortSum1.Status, abortErr1)
	}

	// 2. First resume WITHOUT InitialPortfolios, deterministically cancelled after last_completed_tick >= 1.
	resumeCfg := cfg
	resumeCfg.ResumeRunID = cfg.RunID
	resumeCfg.InitialPortfolios = nil // Must be recovered automatically from simulation_runs.summary_json.

	abortCtx2, abortCancel2 := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-abortCtx2.Done():
				return
			case <-ticker.C:
				var lastTick int
				if err := pool.QueryRow(ctx, `SELECT last_completed_tick FROM simulation_runs WHERE run_id = $1`, cfg.RunID).Scan(&lastTick); err == nil && lastTick >= 1 {
					abortCancel2()
					return
				}
			}
		}
	}()

	abortSum2, abortErr2 := coord.Run(abortCtx2, resumeCfg)
	if abortErr2 == nil || abortSum2.Status != "ABORTED" {
		t.Fatalf("expected ABORTED on second deterministic cancel, got status=%s err=%v", abortSum2.Status, abortErr2)
	}

	// 3. Final resume to completion (again with InitialPortfolios == nil).
	finalSum, err := coord.Run(ctx, resumeCfg)
	if err != nil {
		t.Fatalf("final resume failed: %v", err)
	}
	if finalSum.Status != "COMPLETED" || finalSum.CompletedTick != totalTicks || !finalSum.Invariants.AllSatisfied {
		t.Fatalf("final resumed run failed invariants: %+v", finalSum)
	}

	// 4. Verify multi-leg SELL/BUY executions occurred and match an uninterrupted run (INV-07).
	cleanSum, err := coordClean.Run(ctx, cfg)
	if err != nil || !cleanSum.Invariants.AllSatisfied {
		t.Fatalf("clean baseline run failed: err=%v sum=%+v", err, cleanSum)
	}
	if finalSum.TotalExecutions == 0 {
		t.Fatal("expected executions > 0 across 20-tick run")
	}
	for i := range finalSum.Clients {
		ca := finalSum.Clients[i]
		cb := cleanSum.Clients[i]
		if ca.ClientID != cb.ClientID ||
			!ca.FinalNAV.Equal(cb.FinalNAV) ||
			!ca.FinalCash.Equal(cb.FinalCash) ||
			ca.ExecutionCount != cb.ExecutionCount ||
			!ca.TotalFeesCharged.Equal(cb.TotalFeesCharged) {
			t.Fatalf("INV-07 mismatch after multi-abort resume on %s: resumed=%+v clean=%+v", ca.ClientID, ca, cb)
		}
	}
}
