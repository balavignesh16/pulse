package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/storage/seed"
)

func buildTestPolicyAndConfig(cs seed.ClientSeed) (portfolio.ClientPortfolioConfig, compliance.Policy) {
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

func makeProductionTestCompliance(t *testing.T) *compliance.Engine {
	t.Helper()
	comp, err := compliance.NewEngine([]byte("pulse-integration-hmac-secret-key-009"))
	if err != nil {
		t.Fatalf("compliance.NewEngine: %v", err)
	}
	return comp
}

func makeTestMarketAgentAndSnap(t *testing.T) (*market.MarketAgent, market.MarketSnapshot) {
	t.Helper()
	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(
		seed.DefaultSeed, "EXEC-INT-TEST", market.PresetFullCycle(),
	))
	if err != nil {
		t.Fatalf("NewMarketAgent: %v", err)
	}
	return mkt, mkt.CurrentSnapshot()
}

func findClientWithoutRestriction(t *testing.T, clients []seed.ClientSeed, asset domain.AssetID) seed.ClientSeed {
	t.Helper()
	for _, cs := range clients {
		blocked := false
		for _, r := range cs.Restrictions.RestrictedAssets {
			if r.AssetID == asset {
				blocked = true
				break
			}
		}
		if !blocked && cs.InitialPortfolio.Cash.Amount.GreaterThan(decimal.NewFromInt(200000)) {
			return cs
		}
	}
	t.Fatalf("no suitable un-restricted seeded client found for %s", asset)
	return seed.ClientSeed{}
}

func buildSmallApprovedBuy(
	t *testing.T,
	comp *compliance.Engine,
	riskAgent *risk.RiskAgent,
	cs seed.ClientSeed,
	p domain.Portfolio,
	snap market.MarketSnapshot,
	propID, idemKey string,
	asset domain.AssetID,
	qty decimal.Decimal,
) (execution.ExecuteRequest, compliance.ComplianceDecision) {
	t.Helper()
	cfg, pol := buildTestPolicyAndConfig(cs)
	px, err := snap.Price(asset)
	if err != nil {
		t.Fatalf("snap.Price(%s): %v", asset, err)
	}
	prop := domain.TradeProposal{
		ProposalID:     propID,
		IdempotencyKey: idemKey,
		ClientID:       cs.Client.ID,
		Tick:           snap.Tick(),
		AssetID:        asset,
		Side:           domain.SideBuy,
		Quantity:       domain.RoundQuantity(qty),
		ReferencePrice: px.Price,
		Rationale:      "integration-test-buy",
	}
	ctx := context.Background()
	ra, err := riskAgent.Assess(ctx, risk.AssessmentInput{
		Portfolio:    p,
		ClientConfig: cfg,
		Proposal:     prop,
		Snapshot:     snap,
	})
	if err != nil {
		t.Fatalf("risk.Assess: %v", err)
	}
	dec, err := comp.Evaluate(ctx, compliance.CheckRequest{
		Portfolio:      p,
		Policy:         pol,
		Proposal:       prop,
		RiskAssessment: ra,
		Snapshot:       snap,
	})
	if err != nil {
		t.Fatalf("comp.Evaluate: %v", err)
	}
	if !dec.IsApproved() {
		t.Fatalf("expected small buy approved for %s, got %s: %+v", cs.Client.ID, dec.Verdict, dec.ViolatedRules)
	}
	return execution.ExecuteRequest{
		RunID:          "RUN-INT-001",
		Proposal:       prop,
		RiskAssessment: &ra,
		AssessmentID:   "RISK-" + propID,
		Decision:       dec,
		Policy:         pol,
		Snapshot:       snap,
	}, dec
}

func TestExecutionAuditRejectionsForgedStaleINV01(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, err := audit.NewRecorder(pool)
	if err != nil {
		t.Fatalf("audit.NewRecorder: %v", err)
	}
	eng, err := execution.NewEngine(pool, comp, rec)
	if err != nil {
		t.Fatalf("execution.NewEngine: %v", err)
	}

	_, snap := makeTestMarketAgentAndSnap(t)
	cs := findClientWithoutRestriction(t, ds.Clients, domain.AssetBroadMarketEquity)
	riskAgent := risk.NewRiskAgent()

	validReq, validDec := buildSmallApprovedBuy(
		t, comp, riskAgent, cs, cs.InitialPortfolio, snap,
		"PROP-FORGE-01", "IDEM-FORGE-01", domain.AssetBroadMarketEquity, decimal.NewFromInt(2),
	)

	// 1. Rejected verdict fails closed with ErrApprovalRequired.
	rejectedReq := validReq
	rejectedReq.Decision = validDec.Clone()
	rejectedReq.Decision.Verdict = compliance.VerdictRejected
	rejectedReq.Decision.ApprovalToken = nil
	rejectedReq.Decision.ViolatedRules = []compliance.RuleViolation{{RuleCode: compliance.RuleMaxOrderSize, Message: "rejected"}}
	if _, err := eng.Execute(ctx, rejectedReq); !errors.Is(err, execution.ErrApprovalRequired) {
		t.Fatalf("expected ErrApprovalRequired on rejected verdict, got %v", err)
	}

	// 2. Forged signature fails closed with compliance.ErrInvalidApprovalToken.
	forgedReq := validReq
	forgedReq.Decision = validDec.Clone()
	forgedReq.Decision.ApprovalToken.Signature = "deadbeef" + forgedReq.Decision.ApprovalToken.Signature[8:]
	if _, err := eng.Execute(ctx, forgedReq); !errors.Is(err, compliance.ErrInvalidApprovalToken) {
		t.Fatalf("expected ErrInvalidApprovalToken on forged signature, got %v", err)
	}

	// 3. Stale AccountVersion fails closed with compliance.ErrStaleApproval.
	stalePortfolio := cs.InitialPortfolio
	stalePortfolio.AccountVersion = 9
	staleReq, _ := buildSmallApprovedBuy(
		t, comp, riskAgent, cs, stalePortfolio, snap,
		"PROP-STALE-01", "IDEM-STALE-01", domain.AssetBroadMarketEquity, decimal.NewFromInt(2),
	)
	if _, err := eng.Execute(ctx, staleReq); !errors.Is(err, compliance.ErrStaleApproval) {
		t.Fatalf("expected ErrStaleApproval when live account_version=0 and token=9, got %v", err)
	}

	// Verify zero financial mutations occurred and 3 EXECUTION_FAILURE audit events recorded cleanly.
	var execCnt int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM executions`).Scan(&execCnt); err != nil {
		t.Fatalf("count executions: %v", err)
	}
	if execCnt != 0 {
		t.Fatalf("expected 0 executions after rejected/forged/stale attempts, got %d", execCnt)
	}

	report, err := eng.ReconcileClientLedger(ctx, cs.Client.ID, cs.InitialPortfolio)
	if err != nil || !report.Reconciled {
		t.Fatalf("ReconcileClientLedger after failed executions: report=%+v err=%v", report, err)
	}

	chain, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chain.Verified || chain.TotalEvents != 3 {
		t.Fatalf("VerifyChainIntegrity after 3 failures: chain=%+v err=%v", chain, err)
	}
}

func TestExecutionConcurrentIdempotencyINV03(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, _ := audit.NewRecorder(pool)
	eng, _ := execution.NewEngine(pool, comp, rec)

	_, snap := makeTestMarketAgentAndSnap(t)
	cs := findClientWithoutRestriction(t, ds.Clients, domain.AssetBroadMarketEquity)
	req, _ := buildSmallApprovedBuy(
		t, comp, risk.NewRiskAgent(), cs, cs.InitialPortfolio, snap,
		"PROP-IDEM-01", "IDEM-CONC-01", domain.AssetBroadMarketEquity, decimal.NewFromInt(3),
	)

	const workers = 10
	results := make([]execution.ExecutionResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			results[idx], errs[idx] = eng.Execute(ctx, req)
		}(i)
	}
	close(startGate)
	wg.Wait()

	var executedCnt, duplicateCnt int
	var firstExecID string
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d unexpected error: %v", i, errs[i])
		}
		if firstExecID == "" {
			firstExecID = results[i].Record.ExecutionID
		} else if results[i].Record.ExecutionID != firstExecID {
			t.Fatalf("worker %d got mismatched ExecutionID %s vs %s", i, results[i].Record.ExecutionID, firstExecID)
		}
		switch results[i].Status {
		case execution.StatusExecuted:
			executedCnt++
		case execution.StatusDuplicateIgnored:
			duplicateCnt++
		default:
			t.Fatalf("unexpected status %s", results[i].Status)
		}
	}
	if executedCnt != 1 || duplicateCnt != workers-1 {
		t.Fatalf("expected 1 EXECUTED and %d DUPLICATE_IGNORED, got %d executed / %d duplicate", workers-1, executedCnt, duplicateCnt)
	}

	// Conflicting reuse of existing idempotency_key with changed quantity fails safely.
	conflictReq := req
	conflictReq.Proposal.Quantity = decimal.NewFromInt(5)
	if _, err := eng.Execute(ctx, conflictReq); !errors.Is(err, execution.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict on modified quantity reuse, got %v", err)
	}

	report, err := eng.ReconcileClientLedger(ctx, cs.Client.ID, cs.InitialPortfolio)
	if err != nil || !report.Reconciled || report.ExecutionCount != 1 || report.LiveAccountVersion != 1 {
		t.Fatalf("ReconcileClientLedger: report=%+v err=%v", report, err)
	}
	if _, err := rec.VerifyAuditCompleteness(ctx, req.RunID); err != nil {
		t.Fatalf("VerifyAuditCompleteness: %v", err)
	}
	if _, err := rec.VerifyChainIntegrity(ctx); err != nil {
		t.Fatalf("VerifyChainIntegrity: %v", err)
	}
}

func TestExecutionConcurrentConflictingSameAccountVersion(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, _ := audit.NewRecorder(pool)
	eng, _ := execution.NewEngine(pool, comp, rec)

	_, snap := makeTestMarketAgentAndSnap(t)
	cs := findClientWithoutRestriction(t, ds.Clients, domain.AssetBroadMarketEquity)
	riskAgent := risk.NewRiskAgent()

	reqA, _ := buildSmallApprovedBuy(
		t, comp, riskAgent, cs, cs.InitialPortfolio, snap,
		"PROP-RACE-A", "IDEM-RACE-A", domain.AssetBroadMarketEquity, decimal.NewFromInt(2),
	)
	reqB, _ := buildSmallApprovedBuy(
		t, comp, riskAgent, cs, cs.InitialPortfolio, snap,
		"PROP-RACE-B", "IDEM-RACE-B", domain.AssetGold, decimal.NewFromInt(2),
	)

	var wg sync.WaitGroup
	gate := make(chan struct{})
	res := make([]execution.ExecutionResult, 2)
	errs := make([]error, 2)
	reqs := []execution.ExecuteRequest{reqA, reqB}

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-gate
			res[idx], errs[idx] = eng.Execute(ctx, reqs[idx])
		}(i)
	}
	close(gate)
	wg.Wait()

	successes := 0
	staleFailures := 0
	for i := 0; i < 2; i++ {
		if errs[i] == nil && res[i].Status == execution.StatusExecuted {
			successes++
		} else if errors.Is(errs[i], compliance.ErrStaleApproval) {
			staleFailures++
		} else {
			t.Fatalf("unexpected outcome for worker %d: res=%+v err=%v", i, res[i], errs[i])
		}
	}
	if successes != 1 || staleFailures != 1 {
		t.Fatalf("expected 1 winner + 1 ErrStaleApproval loser, got successes=%d stale=%d", successes, staleFailures)
	}

	report, err := eng.ReconcileClientLedger(ctx, cs.Client.ID, cs.InitialPortfolio)
	if err != nil || !report.Reconciled || report.ExecutionCount != 1 {
		t.Fatalf("ReconcileClientLedger: report=%+v err=%v", report, err)
	}
	if _, err := rec.VerifyChainIntegrity(ctx); err != nil {
		t.Fatalf("VerifyChainIntegrity: %v", err)
	}
}

func TestExecutionMidTxFaultRollbackAndContextCancelINV05(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, _ := audit.NewRecorder(pool)
	cs := findClientWithoutRestriction(t, ds.Clients, domain.AssetBroadMarketEquity)
	_, snap := makeTestMarketAgentAndSnap(t)
	req, _ := buildSmallApprovedBuy(
		t, comp, risk.NewRiskAgent(), cs, cs.InitialPortfolio, snap,
		"PROP-FAULT-01", "IDEM-FAULT-01", domain.AssetBroadMarketEquity, decimal.NewFromInt(2),
	)

	// Case 1: Deterministic hook failure right before Commit rolls back ALL financial + execution audit writes.
	engFault, err := execution.NewEngine(pool, comp, rec, execution.WithBeforeCommitHook(func(ctx context.Context) error {
		return errors.New("simulated crash before commit")
	}))
	if err != nil {
		t.Fatalf("NewEngine with fault hook: %v", err)
	}
	if _, err := engFault.Execute(ctx, req); !errors.Is(err, execution.ErrInjectedFailure) {
		t.Fatalf("expected ErrInjectedFailure, got %v", err)
	}

	// Case 2: Caller cancels context inside hook right before Commit -> TX rolls back, failure audit still persists.
	cancelCtx, cancelTrigger := context.WithCancel(ctx)
	engCancel, _ := execution.NewEngine(pool, comp, rec, execution.WithBeforeCommitHook(func(innerCtx context.Context) error {
		cancelTrigger()
		return innerCtx.Err()
	}))
	req2 := req
	req2.Proposal.ProposalID = "PROP-FAULT-02"
	req2.Proposal.IdempotencyKey = "IDEM-FAULT-02"
	// Build matching token for PROP-FAULT-02.
	req2, _ = buildSmallApprovedBuy(
		t, comp, risk.NewRiskAgent(), cs, cs.InitialPortfolio, snap,
		"PROP-FAULT-02", "IDEM-FAULT-02", domain.AssetBroadMarketEquity, decimal.NewFromInt(2),
	)
	if _, err := engCancel.Execute(cancelCtx, req2); err == nil {
		t.Fatal("expected error when context cancelled before commit")
	}

	// Verify 0 executions, 0 trade_proposals, 0 positions, account_version=0, and 2 EXECUTION_FAILURE events!
	var execCnt, propCnt, posCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM executions`).Scan(&execCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM trade_proposals`).Scan(&propCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM positions WHERE portfolio_id = $1`, cs.PortfolioID).Scan(&posCnt)
	if execCnt != 0 || propCnt != 0 || posCnt != 0 {
		t.Fatalf("expected complete rollback (0 exec/prop/pos), got exec=%d prop=%d pos=%d", execCnt, propCnt, posCnt)
	}

	chain, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chain.Verified || chain.TotalEvents != 2 {
		t.Fatalf("expected 2 intact EXECUTION_FAILURE audit events, got chain=%+v err=%v", chain, err)
	}
	events, err := rec.ListByClient(ctx, req.RunID, cs.Client.ID)
	if err != nil || len(events) != 2 || events[0].Stage != audit.StageExecutionFailure || events[1].Stage != audit.StageExecutionFailure {
		t.Fatalf("expected 2 EXECUTION_FAILURE events, got %+v err=%v", events, err)
	}
}

func TestExecutionBatchSellBuyAtomicRebalanceAndReconcileINV04INV06(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, _ := audit.NewRecorder(pool)
	eng, _ := execution.NewEngine(pool, comp, rec)

	mkt, snap0 := makeTestMarketAgentAndSnap(t)
	cs := findClientWithoutRestriction(t, ds.Clients, domain.AssetBroadMarketEquity)
	cfg, pol := buildTestPolicyAndConfig(cs)
	riskAgent := risk.NewRiskAgent()

	// Step 1 (Tick 0): Buy 20 units of EQ_BROAD so client holds an equity position.
	buyReq, _ := buildSmallApprovedBuy(
		t, comp, riskAgent, cs, cs.InitialPortfolio, snap0,
		"PROP-REBAL-INIT", "IDEM-REBAL-INIT", domain.AssetBroadMarketEquity, decimal.NewFromInt(20),
	)
	res0, err := eng.Execute(ctx, buyReq)
	if err != nil || res0.Status != execution.StatusExecuted || res0.Record.AccountVersionAfter != 1 {
		t.Fatalf("initial buy execution failed: res=%+v err=%v", res0, err)
	}

	// Advance market to Tick 1.
	snap1, err := mkt.AdvanceTick(ctx)
	if err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}

	// Construct post-tick-0 portfolio matching live DB state.
	portAfter0 := cs.InitialPortfolio
	portAfter0.Cash = res0.Record.CashAfter
	portAfter0.AccountVersion = 1
	portAfter0.Positions = map[domain.AssetID]domain.Position{
		domain.AssetBroadMarketEquity: {
			AssetID:  domain.AssetBroadMarketEquity,
			Quantity: decimal.RequireFromString("20.000000"),
		},
	}

	pxEq, _ := snap1.Price(domain.AssetBroadMarketEquity)
	pxBond, _ := snap1.Price(domain.AssetShortGovBond)

	// Step 2 (Tick 1): Atomic 2-leg batch: SELL 10 EQ_BROAD, BUY 5 BOND_GOV_SHORT.
	sellProp := domain.TradeProposal{
		ProposalID:     "PROP-BATCH-SELL",
		IdempotencyKey: "IDEM-BATCH-SELL",
		ClientID:       cs.Client.ID,
		Tick:           snap1.Tick(),
		AssetID:        domain.AssetBroadMarketEquity,
		Side:           domain.SideSell,
		Quantity:       decimal.NewFromInt(10),
		ReferencePrice: pxEq.Price,
		Rationale:      "trim-equity",
	}
	buyProp := domain.TradeProposal{
		ProposalID:     "PROP-BATCH-BUY",
		IdempotencyKey: "IDEM-BATCH-BUY",
		ClientID:       cs.Client.ID,
		Tick:           snap1.Tick(),
		AssetID:        domain.AssetShortGovBond,
		Side:           domain.SideBuy,
		Quantity:       decimal.NewFromInt(5),
		ReferencePrice: pxBond.Price,
		Rationale:      "add-bond",
	}
	proposals := []domain.TradeProposal{sellProp, buyProp}

	batchRisk, err := riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{
		Portfolio:    portAfter0,
		ClientConfig: cfg,
		Proposals:    proposals,
		Snapshot:     snap1,
	})
	if err != nil {
		t.Fatalf("AssessBatch: %v", err)
	}
	decisions, err := comp.EvaluateBatch(ctx, compliance.BatchCheckRequest{
		Portfolio:       portAfter0,
		Policy:          pol,
		Proposals:       proposals,
		RiskAssessments: batchRisk.LegAssessments,
		Snapshot:        snap1,
	})
	if err != nil || len(decisions) != 2 || !decisions[0].IsApproved() || !decisions[1].IsApproved() {
		t.Fatalf("EvaluateBatch failed or rejected: dec=%+v err=%v", decisions, err)
	}

	batchReq := execution.BatchExecuteRequest{
		RunID:    "RUN-INT-001",
		Policy:   pol,
		Snapshot: snap1,
		Legs: []execution.ApprovedLeg{
			{
				Proposal:       sellProp,
				RiskAssessment: &batchRisk.LegAssessments[0],
				AssessmentID:   "RISK-BATCH-SELL",
				Decision:       decisions[0],
			},
			{
				Proposal:       buyProp,
				RiskAssessment: &batchRisk.LegAssessments[1],
				AssessmentID:   "RISK-BATCH-BUY",
				Decision:       decisions[1],
			},
		},
	}

	batchRes, err := eng.ExecuteApprovedBatch(ctx, batchReq)
	if err != nil {
		t.Fatalf("ExecuteApprovedBatch: %v", err)
	}
	if batchRes.Status != execution.StatusExecuted || batchRes.AccountVersionBefore != 1 || batchRes.AccountVersionAfter != 2 {
		t.Fatalf("unexpected batch result: %+v", batchRes)
	}
	if !batchRes.Records[0].CashAfter.Amount.Equal(batchRes.Records[1].CashBefore.Amount) {
		t.Fatalf("expected leg 0 cash_after (%s) == leg 1 cash_before (%s)", batchRes.Records[0].CashAfter.Amount.String(), batchRes.Records[1].CashBefore.Amount.String())
	}

	// Retry full batch -> StatusDuplicateIgnored with zero mutations.
	retryRes, err := eng.ExecuteApprovedBatch(ctx, batchReq)
	if err != nil || retryRes.Status != execution.StatusDuplicateIgnored {
		t.Fatalf("expected DUPLICATE_IGNORED on batch retry, got res=%+v err=%v", retryRes, err)
	}

	// Reconcile full ledger conservation (INV-01, INV-03, INV-04) & audit completeness (INV-06).
	report, err := eng.ReconcileClientLedger(ctx, cs.Client.ID, cs.InitialPortfolio)
	if err != nil || !report.Reconciled || report.ExecutionCount != 3 || report.LiveAccountVersion != 2 {
		t.Fatalf("ReconcileClientLedger failed: report=%+v err=%v", report, err)
	}
	compReport, err := rec.VerifyAuditCompleteness(ctx, "RUN-INT-001")
	if err != nil || !compReport.Complete {
		t.Fatalf("VerifyAuditCompleteness failed: report=%+v err=%v", compReport, err)
	}
	chainReport, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chainReport.Verified {
		t.Fatalf("VerifyChainIntegrity failed: report=%+v err=%v", chainReport, err)
	}
}

func TestAuditImmutabilityTriggerAndConcurrentChainSerialization(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rec, err := audit.NewRecorder(pool)
	if err != nil {
		t.Fatalf("audit.NewRecorder: %v", err)
	}

	const totalWriters = 20
	var wg sync.WaitGroup
	errs := make([]error, totalWriters)
	gate := make(chan struct{})

	for i := 0; i < totalWriters; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cs := ds.Clients[idx%len(ds.Clients)]
			prop := domain.TradeProposal{
				ProposalID:     fmt.Sprintf("PROP-CONC-%02d", idx),
				IdempotencyKey: fmt.Sprintf("IDEM-CONC-%02d", idx),
				ClientID:       cs.Client.ID,
				Tick:           idx % 3,
				AssetID:        domain.AssetBroadMarketEquity,
				Side:           domain.SideBuy,
				Quantity:       decimal.NewFromInt(int64(idx + 1)),
				ReferencePrice: domain.NewINR(decimal.RequireFromString("100.2500")),
				Rationale:      "concurrent-audit-test",
			}
			<-gate
			_, errs[idx] = rec.RecordProposal(ctx, "RUN-AUDIT-CONC", prop)
		}(i)
	}
	close(gate)
	wg.Wait()

	for i, werr := range errs {
		if werr != nil {
			t.Fatalf("concurrent audit writer %d failed: %v", i, werr)
		}
	}

	chain, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chain.Verified || chain.TotalEvents != totalWriters || chain.HeadSeq != totalWriters {
		t.Fatalf("VerifyChainIntegrity failed under concurrency: chain=%+v err=%v", chain, err)
	}

	// Verify immutable append-only trigger blocks both UPDATE and DELETE on audit_events.
	if _, err := pool.Exec(ctx, `UPDATE audit_events SET client_id = 'CLIENT-002' WHERE event_seq = 1`); err == nil {
		t.Fatal("expected SQL UPDATE on audit_events to be rejected by immutability trigger")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM audit_events WHERE event_seq = 1`); err == nil {
		t.Fatal("expected SQL DELETE on audit_events to be rejected by immutability trigger")
	}
}

func TestExecutionBatchSellBuyInvertedIDOrderingT09F03(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, _ := audit.NewRecorder(pool)
	eng, _ := execution.NewEngine(pool, comp, rec)

	mkt, snap0 := makeTestMarketAgentAndSnap(t)
	var chosen seed.ClientSeed
	found := false
	for _, cs := range ds.Clients {
		if cs.Restrictions.MaxSingleAssetWeight.GreaterThanOrEqual(decimal.RequireFromString("0.40")) &&
			cs.Restrictions.MinCashWeight.LessThanOrEqual(decimal.RequireFromString("0.20")) &&
			len(cs.Restrictions.RestrictedAssets) == 0 {
			chosen = cs
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no unrestricted client with >=40% single-asset cap and <=20% cash floor found")
	}

	cfg, pol := buildTestPolicyAndConfig(chosen)
	riskAgent := risk.NewRiskAgent()

	// Deploy ~75% of initial cash across two bond holdings at Tick 0 so remaining cash is ~25%.
	pxShort, _ := snap0.Price(domain.AssetShortGovBond)
	pxMed, _ := snap0.Price(domain.AssetMediumGovBond)
	qtyShort := domain.RoundQuantity(chosen.InitialPortfolio.Cash.Amount.Mul(decimal.RequireFromString("0.38")).Div(pxShort.Price.Amount))
	qtyMed := domain.RoundQuantity(chosen.InitialPortfolio.Cash.Amount.Mul(decimal.RequireFromString("0.38")).Div(pxMed.Price.Amount))

	initProps := []domain.TradeProposal{
		{
			ProposalID:     "PROP-T09F03-INIT1",
			IdempotencyKey: "IDEM-T09F03-INIT1",
			ClientID:       chosen.Client.ID,
			Tick:           0,
			AssetID:        domain.AssetShortGovBond,
			Side:           domain.SideBuy,
			Quantity:       qtyShort,
			ReferencePrice: pxShort.Price,
			Rationale:      "seed-short-bond",
		},
		{
			ProposalID:     "PROP-T09F03-INIT2",
			IdempotencyKey: "IDEM-T09F03-INIT2",
			ClientID:       chosen.Client.ID,
			Tick:           0,
			AssetID:        domain.AssetMediumGovBond,
			Side:           domain.SideBuy,
			Quantity:       qtyMed,
			ReferencePrice: pxMed.Price,
			Rationale:      "seed-med-bond",
		},
	}
	initRisk, err := riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{
		Portfolio:    chosen.InitialPortfolio,
		ClientConfig: cfg,
		Proposals:    initProps,
		Snapshot:     snap0,
	})
	if err != nil {
		t.Fatalf("init AssessBatch: %v", err)
	}
	initDecs, err := comp.EvaluateBatch(ctx, compliance.BatchCheckRequest{
		Portfolio:       chosen.InitialPortfolio,
		Policy:          pol,
		Proposals:       initProps,
		RiskAssessments: initRisk.LegAssessments,
		Snapshot:        snap0,
	})
	if err != nil || !initDecs[0].IsApproved() || !initDecs[1].IsApproved() {
		t.Fatalf("init EvaluateBatch failed: dec=%+v err=%v", initDecs, err)
	}
	initRes, err := eng.ExecuteApprovedBatch(ctx, execution.BatchExecuteRequest{
		RunID:    "RUN-T09F03",
		Policy:   pol,
		Snapshot: snap0,
		Legs: []execution.ApprovedLeg{
			{ExecutionID: "EXEC-T09F03-01", Proposal: initProps[0], Decision: initDecs[0]},
			{ExecutionID: "EXEC-T09F03-02", Proposal: initProps[1], Decision: initDecs[1]},
		},
	})
	if err != nil {
		t.Fatalf("init ExecuteApprovedBatch: %v", err)
	}

	// Advance to Tick 1. Now sell ~90% of ShortGovBond (~34% NAV) and buy Gold (~30% NAV > ~24% remaining cash!).
	// Give SELL a lexicographically larger ExecutionID ("EXEC-Z-SELL") than BUY ("EXEC-A-BUY") so any
	// buggy ordering by execution_id ASC replays BUY before SELL and triggers negative interim cash.
	snap1, err := mkt.AdvanceTick(ctx)
	if err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	port1 := chosen.InitialPortfolio
	port1.Cash = initRes.CashAfter
	port1.AccountVersion = 1
	port1.Positions = map[domain.AssetID]domain.Position{
		domain.AssetShortGovBond:  {AssetID: domain.AssetShortGovBond, Quantity: qtyShort},
		domain.AssetMediumGovBond: {AssetID: domain.AssetMediumGovBond, Quantity: qtyMed},
	}

	pxShort1, _ := snap1.Price(domain.AssetShortGovBond)
	pxGold1, _ := snap1.Price(domain.AssetGold)
	sellQty := domain.RoundQuantity(qtyShort.Mul(decimal.RequireFromString("0.90")))
	buyNotionalTarget := port1.Cash.Amount.Add(decimal.NewFromInt(25000)) // strictly > pre-SELL cash!
	buyQty := domain.RoundQuantity(buyNotionalTarget.Div(pxGold1.Price.Amount))

	rebalProps := []domain.TradeProposal{
		{
			ProposalID:     "PROP-T09F03-SELL",
			IdempotencyKey: "IDEM-T09F03-SELL",
			ClientID:       chosen.Client.ID,
			Tick:           1,
			AssetID:        domain.AssetShortGovBond,
			Side:           domain.SideSell,
			Quantity:       sellQty,
			ReferencePrice: pxShort1.Price,
			Rationale:      "sell-before-buy-tight-cash",
		},
		{
			ProposalID:     "PROP-T09F03-BUY",
			IdempotencyKey: "IDEM-T09F03-BUY",
			ClientID:       chosen.Client.ID,
			Tick:           1,
			AssetID:        domain.AssetGold,
			Side:           domain.SideBuy,
			Quantity:       buyQty,
			ReferencePrice: pxGold1.Price,
			Rationale:      "buy-requires-sell-proceeds",
		},
	}
	rebalRisk, err := riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{
		Portfolio:    port1,
		ClientConfig: cfg,
		Proposals:    rebalProps,
		Snapshot:     snap1,
	})
	if err != nil {
		t.Fatalf("rebal AssessBatch: %v", err)
	}
	rebalDecs, err := comp.EvaluateBatch(ctx, compliance.BatchCheckRequest{
		Portfolio:       port1,
		Policy:          pol,
		Proposals:       rebalProps,
		RiskAssessments: rebalRisk.LegAssessments,
		Snapshot:        snap1,
	})
	if err != nil || !rebalDecs[0].IsApproved() || !rebalDecs[1].IsApproved() {
		t.Fatalf("rebal EvaluateBatch rejected: dec=%+v err=%v", rebalDecs, err)
	}
	if _, err := eng.ExecuteApprovedBatch(ctx, execution.BatchExecuteRequest{
		RunID:    "RUN-T09F03",
		Policy:   pol,
		Snapshot: snap1,
		Legs: []execution.ApprovedLeg{
			{ExecutionID: "EXEC-Z-SELL", Proposal: rebalProps[0], Decision: rebalDecs[0]},
			{ExecutionID: "EXEC-A-BUY", Proposal: rebalProps[1], Decision: rebalDecs[1]},
		},
	}); err != nil {
		t.Fatalf("rebal ExecuteApprovedBatch: %v", err)
	}

	report, err := eng.ReconcileClientLedger(ctx, chosen.Client.ID, chosen.InitialPortfolio)
	if err != nil || !report.Reconciled || report.ExecutionCount != 4 {
		t.Fatalf("ReconcileClientLedger failed under inverted ExecutionIDs: report=%+v err=%v", report, err)
	}
}

func TestExecutionCommitAckLossIndeterminateAndRetryRecoveryT10X02b(t *testing.T) {
	pool, ds := setupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	comp := makeProductionTestCompliance(t)
	rec, _ := audit.NewRecorder(pool)
	cs := findClientWithoutRestriction(t, ds.Clients, domain.AssetBroadMarketEquity)
	_, snap := makeTestMarketAgentAndSnap(t)
	req, _ := buildSmallApprovedBuy(
		t, comp, risk.NewRiskAgent(), cs, cs.InitialPortfolio, snap,
		"PROP-ACKLOSS-01", "IDEM-ACKLOSS-01", domain.AssetBroadMarketEquity, decimal.NewFromInt(2),
	)

	// Simulate post-commit acknowledgement loss: PostgreSQL commits cleanly, then client sees an error.
	engAckLoss, err := execution.NewEngine(pool, comp, rec, execution.WithCommitWrapper(func(innerCtx context.Context, commitFn func(context.Context) error) error {
		if cErr := commitFn(innerCtx); cErr != nil {
			return cErr
		}
		return errors.New("simulated network EOF after SQL COMMIT")
	}))
	if err != nil {
		t.Fatalf("NewEngine with CommitWrapper: %v", err)
	}

	if _, err := engAckLoss.Execute(ctx, req); !errors.Is(err, execution.ErrCommitOutcomeIndeterminate) {
		t.Fatalf("expected ErrCommitOutcomeIndeterminate, got %v", err)
	}

	// Verify audit_events does NOT falsely claim rolled_back=true for an indeterminate commit.
	var rolledBackFlag bool
	var outcomeStatus, errCode string
	if err := pool.QueryRow(ctx, `
		SELECT (payload_json->>'rolled_back')::boolean,
		       COALESCE(payload_json->>'outcome_status', ''),
		       COALESCE(payload_json->>'error_code', '')
		FROM audit_events
		WHERE proposal_id = $1 AND stage = 'EXECUTION_FAILURE'`,
		req.Proposal.ProposalID,
	).Scan(&rolledBackFlag, &outcomeStatus, &errCode); err != nil {
		t.Fatalf("query EXECUTION_FAILURE payload: %v", err)
	}
	if rolledBackFlag || outcomeStatus != "INDETERMINATE" || errCode != "EXEC_COMMIT_INDETERMINATE" {
		t.Fatalf("unexpected indeterminate failure payload: rolled_back=%v outcome_status=%q error_code=%q", rolledBackFlag, outcomeStatus, errCode)
	}

	// Retry via standard engine resolves indeterminate outcome cleanly via idempotency (StatusDuplicateIgnored).
	engClean, _ := execution.NewEngine(pool, comp, rec)
	retryRes, err := engClean.Execute(ctx, req)
	if err != nil || retryRes.Status != execution.StatusDuplicateIgnored {
		t.Fatalf("expected StatusDuplicateIgnored on indeterminate retry, got res=%+v err=%v", retryRes, err)
	}

	report, err := engClean.ReconcileClientLedger(ctx, cs.Client.ID, cs.InitialPortfolio)
	if err != nil || !report.Reconciled || report.ExecutionCount != 1 {
		t.Fatalf("ReconcileClientLedger failed: report=%+v err=%v", report, err)
	}
	chain, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chain.Verified {
		t.Fatalf("VerifyChainIntegrity failed: chain=%+v err=%v", chain, err)
	}
}
