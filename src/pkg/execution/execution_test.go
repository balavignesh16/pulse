package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
)

func TestNewEngineAndFailClosedGuards(t *testing.T) {
	comp, err := compliance.NewEngine([]byte("unit-test-hmac-secret-key-32-bytes!"))
	if err != nil {
		t.Fatalf("compliance.NewEngine: %v", err)
	}
	dummyPool := &pgxpool.Pool{}
	rec, err := audit.NewRecorder(dummyPool)
	if err != nil {
		t.Fatalf("audit.NewRecorder: %v", err)
	}

	if _, err := NewEngine(nil, comp, rec); !errors.Is(err, ErrEngineUninitialized) {
		t.Fatalf("expected ErrEngineUninitialized for nil pool, got %v", err)
	}
	if _, err := NewEngine(dummyPool, nil, rec); !errors.Is(err, ErrEngineUninitialized) {
		t.Fatalf("expected ErrEngineUninitialized for nil compliance engine, got %v", err)
	}
	if _, err := NewEngine(dummyPool, comp, nil); !errors.Is(err, ErrEngineUninitialized) {
		t.Fatalf("expected ErrEngineUninitialized for nil audit recorder, got %v", err)
	}

	eng, err := NewEngine(dummyPool, comp, rec)
	if err != nil {
		t.Fatalf("NewEngine unexpected failure: %v", err)
	}

	if _, err := eng.Execute(nil, ExecuteRequest{}); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext, got %v", err)
	}
	if _, err := eng.ExecuteApprovedBatch(nil, BatchExecuteRequest{}); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext on batch, got %v", err)
	}
	if _, err := eng.ReconcileClientLedger(nil, "CLI-001", domain.Portfolio{}); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext on reconcile, got %v", err)
	}

	var nilEng *Engine
	if _, err := nilEng.Execute(context.Background(), ExecuteRequest{}); !errors.Is(err, ErrEngineUninitialized) {
		t.Fatalf("expected ErrEngineUninitialized for nil engine, got %v", err)
	}
}

func TestExecuteAndBatchStructuralValidation(t *testing.T) {
	req := ExecuteRequest{
		RunID: "",
		Proposal: domain.TradeProposal{
			ProposalID:     "p1",
			IdempotencyKey: "k1",
			ClientID:       "CLI-001",
			Tick:           0,
			AssetID:        domain.AssetBroadMarketEquity,
			Side:           domain.SideBuy,
			Quantity:       decimal.NewFromInt(1),
			ReferencePrice: domain.NewINR(decimal.NewFromInt(100)),
		},
		Policy: compliance.Policy{ClientID: "CLI-001"},
	}
	if err := req.Validate(); err == nil {
		t.Fatal("expected error for blank RunID")
	}
	req.RunID = "run-1"
	req.Policy.ClientID = "CLI-002"
	if err := req.Validate(); err == nil {
		t.Fatal("expected error for proposal/policy client mismatch")
	}

	leg1 := ApprovedLeg{Proposal: req.Proposal}
	leg1.Proposal.ProposalID = "p1"
	leg1.Proposal.IdempotencyKey = "same-key"
	leg2 := ApprovedLeg{Proposal: req.Proposal}
	leg2.Proposal.ProposalID = "p2"
	leg2.Proposal.IdempotencyKey = "same-key"

	batch := BatchExecuteRequest{
		RunID:  "run-1",
		Legs:   []ApprovedLeg{leg1, leg2},
		Policy: compliance.Policy{ClientID: "CLI-001"},
	}
	if err := batch.Validate(); err == nil {
		t.Fatal("expected error for duplicate idempotency_key across batch legs")
	}

	leg2.Proposal.IdempotencyKey = "other-key"
	leg2.Proposal.ProposalID = "p1"
	batch.Legs = []ApprovedLeg{leg1, leg2}
	if err := batch.Validate(); err == nil {
		t.Fatal("expected error for duplicate proposal_id across batch legs")
	}

	emptyBatch := BatchExecuteRequest{RunID: "run-1", Policy: compliance.Policy{ClientID: "CLI-001"}}
	if err := emptyBatch.Validate(); err == nil {
		t.Fatal("expected error for empty batch")
	}
}

func TestExecuteRejectsNonApprovedBeforeDBWithoutRunIDFailureWrite(t *testing.T) {
	// Note: ExecuteRequest with missing compliance approval fails before pool use.
	// Using a blank RunID ensures recordFailureIfAuditable does not attempt a DB write with dummy pool.
	comp, _ := compliance.NewEngine([]byte("unit-test-hmac-secret-key-32-bytes!"))
	dummyPool := &pgxpool.Pool{}
	rec, _ := audit.NewRecorder(dummyPool)
	eng, _ := NewEngine(dummyPool, comp, rec)

	_, err := eng.Execute(context.Background(), ExecuteRequest{
		RunID: "",
		Proposal: domain.TradeProposal{
			ProposalID:     "p1",
			IdempotencyKey: "k1",
			ClientID:       "CLI-001",
			Tick:           0,
			AssetID:        domain.AssetBroadMarketEquity,
			Side:           domain.SideBuy,
			Quantity:       decimal.NewFromInt(1),
			ReferencePrice: domain.NewINR(decimal.NewFromInt(100)),
		},
		Decision: compliance.ComplianceDecision{Verdict: compliance.VerdictRejected},
		Policy:   compliance.Policy{ClientID: "CLI-001"},
		Snapshot: market.MarketSnapshot{},
	})
	if !errors.Is(err, ErrInvalidExecutionInput) {
		t.Fatalf("expected ErrInvalidExecutionInput, got %v", err)
	}
}

func TestHelpersClassifyAndPositionsEqual(t *testing.T) {
	if classifyErrorCode(compliance.ErrStaleApproval) != "EXEC_STALE_APPROVAL" {
		t.Fatalf("unexpected error classification for ErrStaleApproval")
	}
	if classifyErrorCode(ErrIdempotencyConflict) != "EXEC_IDEMPOTENCY_CONFLICT" {
		t.Fatalf("unexpected error classification for ErrIdempotencyConflict")
	}
	if classifyErrorCode(ErrInjectedFailure) != "EXEC_INJECTED_FAILURE" {
		t.Fatalf("unexpected error classification for ErrInjectedFailure")
	}

	a := map[domain.AssetID]decimal.Decimal{
		domain.AssetBroadMarketEquity: decimal.RequireFromString("10.000000"),
		domain.AssetGold:              decimal.Zero,
	}
	b := map[domain.AssetID]decimal.Decimal{
		domain.AssetBroadMarketEquity: decimal.RequireFromString("10"),
	}
	if !positionsEqual(a, b) {
		t.Fatal("expected positionsEqual to treat omitted zero quantity as equal")
	}

	if _, err := parseMoneyText("123.456", "USD", domain.ScaleMoney); err == nil {
		t.Fatal("expected error for non-INR currency")
	}
	m, err := parseMoneyText("123.455", "INR", domain.ScaleMoney)
	if err != nil || !m.Amount.Equal(decimal.RequireFromString("123.46")) {
		t.Fatalf("unexpected rounded parsed money: %+v err=%v", m, err)
	}
}
