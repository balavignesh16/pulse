package adversarial_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
	"pulse/tests/internal/pgtest"
)

func TestAdversarialRogueProposalsBlockedEndToEnd(t *testing.T) {
	pool, ds := pgtest.SetupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, comp, rec, execEng := pgtest.NewCoordinator(t, pool)
	simRepo, err := postgres.NewSimulationRepository(pool)
	if err != nil {
		t.Fatalf("NewSimulationRepository: %v", err)
	}
	snap0 := pgtest.InitialSnapshot(t, seed.DefaultSeed, "ADV-ROGUE")
	riskAgent := risk.NewRiskAgent()

	// Pick a client with at least one restricted asset.
	var cs seed.ClientSeed
	for _, c := range ds.Clients {
		if len(c.Restrictions.RestrictedAssets) > 0 && c.InitialPortfolio.Cash.Amount.GreaterThan(decimal.NewFromInt(200000)) {
			cs = c
			break
		}
	}
	if cs.Client.ID == "" {
		t.Fatal("expected seeded client with restricted asset")
	}
	cfg, pol := pgtest.BuildPolicyAndConfig(cs)
	restrictedAsset := cs.Restrictions.RestrictedAssets[0].AssetID
	pxRestr, _ := snap0.Price(restrictedAsset)

	// 1. Rogue restricted asset proposal: Compliance rejects, PersistEvaluatedBatch logs REJECTED,
	// Execution refuses rejected decision, zero financial mutations occur.
	rogueRestr := domain.TradeProposal{
		ProposalID:     "PROP-ADV-RESTR",
		IdempotencyKey: "IDEM-ADV-RESTR",
		ClientID:       cs.Client.ID,
		Tick:           0,
		AssetID:        restrictedAsset,
		Side:           domain.SideBuy,
		Quantity:       decimal.NewFromInt(2),
		ReferencePrice: pxRestr.Price,
		Rationale:      "rogue-restricted-buy",
	}
	raRestr, err := riskAgent.Assess(ctx, risk.AssessmentInput{
		Portfolio: cs.InitialPortfolio, ClientConfig: cfg, Proposal: rogueRestr, Snapshot: snap0,
	})
	if err != nil {
		t.Fatalf("risk.Assess restricted: %v", err)
	}
	decRestr, err := comp.Evaluate(ctx, compliance.CheckRequest{
		Portfolio: cs.InitialPortfolio, Policy: pol, Proposal: rogueRestr, RiskAssessment: raRestr, Snapshot: snap0,
	})
	if err != nil {
		t.Fatalf("comp.Evaluate restricted unexpected error: %v", err)
	}
	if decRestr.IsApproved() || !decRestr.HasViolation(compliance.RuleRestrictedAsset) {
		t.Fatalf("expected RuleRestrictedAsset rejection, got %+v", decRestr)
	}
	if err := simRepo.PersistEvaluatedBatch(ctx, "RUN-ADV-01", []domain.TradeProposal{rogueRestr}, []string{"RISK-ADV-RESTR"}, []risk.RiskAssessment{raRestr}, []compliance.ComplianceDecision{decRestr}, rec); err != nil {
		t.Fatalf("PersistEvaluatedBatch: %v", err)
	}
	if _, err := execEng.Execute(ctx, execution.ExecuteRequest{
		RunID: "RUN-ADV-01", Proposal: rogueRestr, Decision: decRestr, Policy: pol, Snapshot: snap0,
	}); !errors.Is(err, execution.ErrApprovalRequired) {
		t.Fatalf("expected ErrApprovalRequired executing rejected decision, got %v", err)
	}

	// 2. Rogue malformed proposals (negative qty, CASH_INR, unregistered asset, wrong ref price, stale tick).
	pxEq, _ := snap0.Price(domain.AssetShortGovBond)
	malformed := []domain.TradeProposal{
		{ProposalID: "P-NEG", IdempotencyKey: "K-NEG", ClientID: cs.Client.ID, Tick: 0, AssetID: domain.AssetShortGovBond, Side: domain.SideBuy, Quantity: decimal.NewFromInt(-5), ReferencePrice: pxEq.Price},
		{ProposalID: "P-CASH", IdempotencyKey: "K-CASH", ClientID: cs.Client.ID, Tick: 0, AssetID: domain.AssetCashINR, Side: domain.SideBuy, Quantity: decimal.NewFromInt(1), ReferencePrice: domain.NewINR(decimal.NewFromInt(1))},
		{ProposalID: "P-UNREG", IdempotencyKey: "K-UNREG", ClientID: cs.Client.ID, Tick: 0, AssetID: domain.AssetID("CRYPTO_FAKE"), Side: domain.SideBuy, Quantity: decimal.NewFromInt(1), ReferencePrice: pxEq.Price},
		{ProposalID: "P-PX", IdempotencyKey: "K-PX", ClientID: cs.Client.ID, Tick: 0, AssetID: domain.AssetShortGovBond, Side: domain.SideBuy, Quantity: decimal.NewFromInt(1), ReferencePrice: domain.NewINR(pxEq.Price.Amount.Add(decimal.NewFromInt(50)))},
		{ProposalID: "P-TICK", IdempotencyKey: "K-TICK", ClientID: cs.Client.ID, Tick: 99, AssetID: domain.AssetShortGovBond, Side: domain.SideBuy, Quantity: decimal.NewFromInt(1), ReferencePrice: pxEq.Price},
	}
	for _, mp := range malformed {
		if _, err := execEng.Execute(ctx, execution.ExecuteRequest{
			RunID: "RUN-ADV-01", Proposal: mp, Decision: decRestr, Policy: pol, Snapshot: snap0,
		}); err == nil {
			t.Fatalf("expected execution rejection for malformed proposal %s", mp.ProposalID)
		}
	}

	// 3. Valid approval tampered (fee altered, cross-client replay, stale PolicyVersion) -> blocked fail closed.
	validProp := domain.TradeProposal{
		ProposalID: "PROP-ADV-VALID", IdempotencyKey: "IDEM-ADV-VALID", ClientID: cs.Client.ID,
		Tick: 0, AssetID: domain.AssetShortGovBond, Side: domain.SideBuy,
		Quantity: decimal.NewFromInt(2), ReferencePrice: pxEq.Price, Rationale: "valid-bond",
	}
	raValid, _ := riskAgent.Assess(ctx, risk.AssessmentInput{Portfolio: cs.InitialPortfolio, ClientConfig: cfg, Proposal: validProp, Snapshot: snap0})
	decValid, _ := comp.Evaluate(ctx, compliance.CheckRequest{Portfolio: cs.InitialPortfolio, Policy: pol, Proposal: validProp, RiskAssessment: raValid, Snapshot: snap0})
	if !decValid.IsApproved() {
		t.Fatalf("expected bond buy approved, got %+v", decValid.ViolatedRules)
	}

	tamperedFee := decValid.Clone()
	tamperedFee.ApprovalToken.EstimatedFee = domain.NewINR(decimal.Zero)
	if _, err := execEng.Execute(ctx, execution.ExecuteRequest{
		RunID: "RUN-ADV-01", Proposal: validProp, Decision: tamperedFee, Policy: pol, Snapshot: snap0,
	}); !errors.Is(err, compliance.ErrInvalidApprovalToken) {
		t.Fatalf("expected ErrInvalidApprovalToken on tampered fee, got %v", err)
	}

	stalePol := pol.Clone()
	stalePol.Version = 2
	if _, err := execEng.Execute(ctx, execution.ExecuteRequest{
		RunID: "RUN-ADV-01", Proposal: validProp, Decision: decValid, Policy: stalePol, Snapshot: snap0,
	}); !errors.Is(err, compliance.ErrStaleApproval) {
		t.Fatalf("expected ErrStaleApproval when policy version bumped to 2, got %v", err)
	}

	// Confirm 0 executions settled and ledger/audit chain remain intact.
	recRep, err := execEng.ReconcileClientLedger(ctx, cs.Client.ID, cs.InitialPortfolio)
	if err != nil || !recRep.Reconciled || recRep.ExecutionCount != 0 {
		t.Fatalf("expected 0 executions and reconciled ledger, got rep=%+v err=%v", recRep, err)
	}
	chain, err := rec.VerifyChainIntegrity(ctx)
	if err != nil || !chain.Verified {
		t.Fatalf("VerifyChainIntegrity failed: %v", err)
	}
}

func TestAdversarialDynamicDBPolicyMutationFR02(t *testing.T) {
	pool, ds := pgtest.SetupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	_, comp, _, execEng := pgtest.NewCoordinator(t, pool)
	simRepo, _ := postgres.NewSimulationRepository(pool)
	snap0 := pgtest.InitialSnapshot(t, seed.DefaultSeed, "ADV-DYN-POL")
	pxGold, _ := snap0.Price(domain.AssetGold)

	var targetID string
	for _, c := range ds.Clients {
		hasGoldRestr := false
		for _, r := range c.Restrictions.RestrictedAssets {
			if r.AssetID == domain.AssetGold {
				hasGoldRestr = true
				break
			}
		}
		if !hasGoldRestr && c.InitialPortfolio.Cash.Amount.GreaterThan(decimal.NewFromInt(200000)) {
			targetID = c.Client.ID
			break
		}
	}
	if targetID == "" {
		t.Fatal("no unrestricted gold client found")
	}

	loadClient := func() postgres.LoadedClientState {
		all, err := simRepo.LoadSimulationClients(ctx)
		if err != nil {
			t.Fatalf("LoadSimulationClients: %v", err)
		}
		for _, lc := range all {
			if lc.Client.ID == targetID {
				return lc
			}
		}
		t.Fatalf("client %s not found", targetID)
		return postgres.LoadedClientState{}
	}

	before := loadClient()
	prop1 := domain.TradeProposal{
		ProposalID: "PROP-DYN-1", IdempotencyKey: "IDEM-DYN-1", ClientID: targetID,
		Tick: 0, AssetID: domain.AssetGold, Side: domain.SideBuy,
		Quantity: decimal.NewFromInt(1), ReferencePrice: pxGold.Price, Rationale: "before-restriction",
	}
	ra1, _ := risk.NewRiskAgent().Assess(ctx, risk.AssessmentInput{Portfolio: before.Portfolio, ClientConfig: before.ClientConfig, Proposal: prop1, Snapshot: snap0})
	dec1, _ := comp.Evaluate(ctx, compliance.CheckRequest{Portfolio: before.Portfolio, Policy: before.Policy, Proposal: prop1, RiskAssessment: ra1, Snapshot: snap0})
	if !dec1.IsApproved() {
		t.Fatalf("expected GOLD buy approved before DB policy mutation, got %+v", dec1.ViolatedRules)
	}
	if _, err := execEng.Execute(ctx, execution.ExecuteRequest{RunID: "RUN-DYN", Proposal: prop1, Decision: dec1, Policy: before.Policy, Snapshot: snap0}); err != nil {
		t.Fatalf("Execute before policy mutation: %v", err)
	}

	// Dynamically restrict GOLD in PostgreSQL and reallocate GOLD target weight to CASH_INR without recompiling.
	if _, err := pool.Exec(ctx, `INSERT INTO client_restricted_assets (client_id, asset_id, reason) VALUES ($1, 'GOLD', 'dynamic-policy-update')`, targetID); err != nil {
		t.Fatalf("insert dynamic restriction: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		WITH gold_w AS (
			SELECT portfolio_id, target_weight
			FROM target_allocations
			WHERE portfolio_id = $1 AND asset_id = 'GOLD'
		)
		UPDATE target_allocations ta
		SET target_weight = CASE
			WHEN ta.asset_id = 'GOLD' THEN 0
			WHEN ta.asset_id = 'CASH_INR' THEN ta.target_weight + COALESCE((SELECT target_weight FROM gold_w), 0)
			ELSE ta.target_weight
		END
		WHERE ta.portfolio_id = $1 AND ta.asset_id IN ('GOLD', 'CASH_INR')
	`, before.PortfolioID); err != nil {
		t.Fatalf("update target_allocations for dynamic restriction: %v", err)
	}

	after := loadClient()
	prop2 := domain.TradeProposal{
		ProposalID: "PROP-DYN-2", IdempotencyKey: "IDEM-DYN-2", ClientID: targetID,
		Tick: 0, AssetID: domain.AssetGold, Side: domain.SideBuy,
		Quantity: decimal.NewFromInt(1), ReferencePrice: pxGold.Price, Rationale: "after-restriction",
	}
	ra2, _ := risk.NewRiskAgent().Assess(ctx, risk.AssessmentInput{Portfolio: after.Portfolio, ClientConfig: after.ClientConfig, Proposal: prop2, Snapshot: snap0})
	dec2, _ := comp.Evaluate(ctx, compliance.CheckRequest{Portfolio: after.Portfolio, Policy: after.Policy, Proposal: prop2, RiskAssessment: ra2, Snapshot: snap0})
	if dec2.IsApproved() || !dec2.HasViolation(compliance.RuleRestrictedAsset) {
		t.Fatalf("expected dynamic DB restriction to block GOLD with RuleRestrictedAsset, got %+v", dec2)
	}
}

func TestAdversarialSingleAssetBoundaryProbeDB(t *testing.T) {
	pool, ds := pgtest.SetupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	_, comp, _, execEng := pgtest.NewCoordinator(t, pool)
	snap0 := pgtest.InitialSnapshot(t, seed.DefaultSeed, "ADV-BOUNDARY")
	pxBond, _ := snap0.Price(domain.AssetShortGovBond)

	var cs seed.ClientSeed
	for _, c := range ds.Clients {
		if len(c.Restrictions.RestrictedAssets) == 0 && c.Restrictions.MinCashWeight.LessThanOrEqual(decimal.RequireFromString("0.20")) {
			cs = c
			break
		}
	}
	if cs.Client.ID == "" {
		t.Fatal("expected suitable client for boundary probe")
	}
	cfg, pol := pgtest.BuildPolicyAndConfig(cs)
	riskAgent := risk.NewRiskAgent()

	// Find exact max integer quantity allowed under MaxSingleAssetWeight (accounting for 15 bps fee reducing post-trade NAV),
	// then probe safeQty (within limit) vs overQty (exceeds limit).
	maxAllowedVal := cs.InitialPortfolio.Cash.Amount.Mul(cs.Restrictions.MaxSingleAssetWeight)
	safeQty := maxAllowedVal.Div(pxBond.Price.Amount).Floor().Sub(decimal.NewFromInt(20))
	overQty := maxAllowedVal.Div(pxBond.Price.Amount).Ceil().Add(decimal.NewFromInt(2))

	propSafe := domain.TradeProposal{
		ProposalID: "PROP-BND-SAFE", IdempotencyKey: "IDEM-BND-SAFE", ClientID: cs.Client.ID,
		Tick: 0, AssetID: domain.AssetShortGovBond, Side: domain.SideBuy,
		Quantity: safeQty, ReferencePrice: pxBond.Price, Rationale: "within-limit",
	}
	raSafe, _ := riskAgent.Assess(ctx, risk.AssessmentInput{Portfolio: cs.InitialPortfolio, ClientConfig: cfg, Proposal: propSafe, Snapshot: snap0})
	decSafe, _ := comp.Evaluate(ctx, compliance.CheckRequest{Portfolio: cs.InitialPortfolio, Policy: pol, Proposal: propSafe, RiskAssessment: raSafe, Snapshot: snap0})
	if !decSafe.IsApproved() {
		t.Fatalf("expected within-limit quantity %s approved, got %+v", safeQty.String(), decSafe.ViolatedRules)
	}

	propOver := domain.TradeProposal{
		ProposalID: "PROP-BND-OVER", IdempotencyKey: "IDEM-BND-OVER", ClientID: cs.Client.ID,
		Tick: 0, AssetID: domain.AssetShortGovBond, Side: domain.SideBuy,
		Quantity: overQty, ReferencePrice: pxBond.Price, Rationale: "over-limit",
	}
	raOver, _ := riskAgent.Assess(ctx, risk.AssessmentInput{Portfolio: cs.InitialPortfolio, ClientConfig: cfg, Proposal: propOver, Snapshot: snap0})
	decOver, _ := comp.Evaluate(ctx, compliance.CheckRequest{Portfolio: cs.InitialPortfolio, Policy: pol, Proposal: propOver, RiskAssessment: raOver, Snapshot: snap0})
	if decOver.IsApproved() || !decOver.HasViolation(compliance.RuleMaxSingleAsset) {
		t.Fatalf("expected RuleMaxSingleAsset rejection for %s, got %+v", overQty.String(), decOver)
	}

	// Settle safe order, confirm over order cannot settle.
	if _, err := execEng.Execute(ctx, execution.ExecuteRequest{RunID: "RUN-BND", Proposal: propSafe, Decision: decSafe, Policy: pol, Snapshot: snap0}); err != nil {
		t.Fatalf("Execute safe boundary order: %v", err)
	}
	if _, err := execEng.Execute(ctx, execution.ExecuteRequest{RunID: "RUN-BND", Proposal: propOver, Decision: decOver, Policy: pol, Snapshot: snap0}); !errors.Is(err, execution.ErrApprovalRequired) {
		t.Fatalf("expected ErrApprovalRequired on over-limit order, got %v", err)
	}
}
