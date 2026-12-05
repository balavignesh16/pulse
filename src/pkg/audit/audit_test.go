package audit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/risk"
)

func TestNewRecorderAndGuardChecks(t *testing.T) {
	if _, err := NewRecorder(nil); !errors.Is(err, ErrRecorderUninitialized) {
		t.Fatalf("expected ErrRecorderUninitialized for nil pool, got %v", err)
	}

	var rec *Recorder
	if _, err := rec.RecordProposal(context.Background(), "run-1", domain.TradeProposal{}); !errors.Is(err, ErrInvalidAuditInput) {
		t.Fatalf("expected invalid audit input for empty proposal before pool check, got %v", err)
	}
	if _, err := rec.ListByRun(context.Background(), "run-1"); !errors.Is(err, ErrRecorderUninitialized) {
		t.Fatalf("expected ErrRecorderUninitialized for nil recorder, got %v", err)
	}
	if _, err := rec.ListByRun(nil, "run-1"); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext for nil ctx, got %v", err)
	}
	if _, err := rec.RecordInTx(nil, nil, AuditInput{}); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext on RecordInTx, got %v", err)
	}
	if _, err := rec.RecordInTx(context.Background(), nil, AuditInput{}); !errors.Is(err, ErrRecorderUninitialized) {
		t.Fatalf("expected ErrRecorderUninitialized on RecordInTx with nil tx, got %v", err)
	}
	if _, err := rec.VerifyChainIntegrity(context.Background()); !errors.Is(err, ErrRecorderUninitialized) {
		t.Fatalf("expected ErrRecorderUninitialized on VerifyChainIntegrity, got %v", err)
	}
	if _, err := rec.VerifyAuditCompleteness(context.Background(), "run-1"); !errors.Is(err, ErrRecorderUninitialized) {
		t.Fatalf("expected ErrRecorderUninitialized on VerifyAuditCompleteness, got %v", err)
	}
}

func TestAuditInputValidationByStage(t *testing.T) {
	cases := []struct {
		name    string
		input   AuditInput
		wantErr bool
	}{
		{
			name: "valid proposal",
			input: AuditInput{
				RunID:      "run-1",
				Tick:       0,
				ClientID:   "CLI-001",
				Stage:      StageProposal,
				ProposalID: "prop-1",
				Payload:    map[string]string{"a": "b"},
			},
			wantErr: false,
		},
		{
			name: "compliance missing decision id",
			input: AuditInput{
				RunID:      "run-1",
				Tick:       0,
				ClientID:   "CLI-001",
				Stage:      StageComplianceDecision,
				ProposalID: "prop-1",
				Payload:    map[string]string{"a": "b"},
			},
			wantErr: true,
		},
		{
			name: "execution missing execution id",
			input: AuditInput{
				RunID:      "run-1",
				Tick:       0,
				ClientID:   "CLI-001",
				Stage:      StageExecution,
				ProposalID: "prop-1",
				DecisionID: "dec-1",
				Payload:    map[string]string{"a": "b"},
			},
			wantErr: true,
		},
		{
			name: "execution failure valid without decision or execution id",
			input: AuditInput{
				RunID:      "run-1",
				Tick:       1,
				ClientID:   "CLI-001",
				Stage:      StageExecutionFailure,
				ProposalID: "prop-1",
				Payload:    ExecutionFailureAuditPayload{ProposalID: "prop-1", ErrorCode: "ERR"},
			},
			wantErr: false,
		},
		{
			name: "unknown stage rejected",
			input: AuditInput{
				RunID:      "run-1",
				Tick:       0,
				ClientID:   "CLI-001",
				Stage:      AuditStage("UNKNOWN"),
				ProposalID: "prop-1",
				Payload:    map[string]string{"a": "b"},
			},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		err := tc.input.Validate()
		if (err != nil) != tc.wantErr {
			t.Fatalf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
}

func TestCanonicalJSONAndHashDeterminismAcrossJSONBReordering(t *testing.T) {
	original := ExecutionAuditPayload{
		ExecutionID:          "exec-1",
		ProposalID:           "prop-1",
		ComplianceDecisionID: "dec-1",
		IdempotencyKey:       "idem-1",
		ClientID:             "CLI-001",
		PortfolioID:          "port-1",
		Tick:                 2,
		AssetID:              "EQ_NIFTY50",
		Side:                 "BUY",
		ExecutedQty:          "10.500000",
		Currency:             "INR",
		ExecutedPrice:        "1000.2500",
		GrossNotional:        "10502.63",
		FeeCharged:           "10.50",
		CashBefore:           "50000.00",
		CashAfter:            "39486.87",
		AccountVersionBefore: 0,
		AccountVersionAfter:  1,
		Status:               "EXECUTED",
	}

	c1, err := CanonicalPayloadJSON(original)
	if err != nil {
		t.Fatalf("CanonicalPayloadJSON failed: %v", err)
	}

	// Simulate PostgreSQL jsonb normalization reordering keys and inserting spaces.
	var asMap map[string]any
	if err := json.Unmarshal([]byte(c1), &asMap); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	reorderedRaw := json.RawMessage(`{ "status": "EXECUTED", "tick": 2, "asset_id": "EQ_NIFTY50", "cash_after": "39486.87", "cash_before": "50000.00", "client_id": "CLI-001", "compliance_decision_id": "dec-1", "currency": "INR", "executed_price": "1000.2500", "executed_qty": "10.500000", "execution_id": "exec-1", "fee_charged": "10.50", "gross_notional": "10502.63", "idempotency_key": "idem-1", "portfolio_id": "port-1", "proposal_id": "prop-1", "side": "BUY", "account_version_after": 1, "account_version_before": 0 }`)
	c2, err := canonicalizeJSONString(string(reorderedRaw))
	if err != nil {
		t.Fatalf("canonicalize reordered JSON failed: %v", err)
	}
	if c1 != c2 {
		t.Fatalf("canonical JSON mismatch after simulated JSONB normalization:\nc1=%s\nc2=%s", c1, c2)
	}

	h1 := ComputeEventHash(1, "evt-1", "run-1", 2, "CLI-001", StageExecution, "prop-1", "dec-1", "exec-1", c1, GenesisPrevHash)
	h2 := ComputeEventHash(1, "evt-1", "run-1", 2, "CLI-001", StageExecution, "prop-1", "dec-1", "exec-1", c2, GenesisPrevHash)
	if h1 != h2 {
		t.Fatalf("event hash changed across canonical JSONB round-trip: %s vs %s", h1, h2)
	}

	// Verify delimiter-injection resistance via length-prefixed framing.
	hA := ComputeEventHash(1, "a|b", "c", 0, "CLI-001", StageProposal, "p", "", "", "{}", GenesisPrevHash)
	hB := ComputeEventHash(1, "a", "b|c", 0, "CLI-001", StageProposal, "p", "", "", "{}", GenesisPrevHash)
	if hA == hB {
		t.Fatalf("expected length-prefixed hashing to distinguish boundary shift")
	}
}

func TestAuditPayloadBuildersPreserveScale(t *testing.T) {
	prop := domain.TradeProposal{
		ProposalID:     "prop-1",
		IdempotencyKey: "idem-1",
		ClientID:       "CLI-001",
		Tick:           3,
		AssetID:        domain.AssetBroadMarketEquity,
		Side:           domain.SideBuy,
		Quantity:       decimal.RequireFromString("1.2345674"),
		ReferencePrice: domain.NewINR(decimal.RequireFromString("250.12345")),
		Rationale:      "rebalance",
	}
	pp := NewProposalAuditPayload(prop)
	if pp.Quantity != "1.234567" || pp.ReferencePrice != "250.1234" {
		t.Fatalf("unexpected proposal payload scales: qty=%s price=%s", pp.Quantity, pp.ReferencePrice)
	}

	ra := risk.RiskAssessment{
		ProposalID:     "prop-1",
		ClientID:       "CLI-001",
		Tick:           3,
		AccountVersion: 2,
		FeeCost: domain.TransactionCostResult{
			GrossNotional: domain.NewINR(decimal.RequireFromString("100.5")),
			Fee:           domain.NewINR(decimal.RequireFromString("5")),
		},
		PreTrade: risk.StateRiskMetrics{
			Exposure: risk.ExposureSnapshot{
				NAV:        domain.NewINR(decimal.RequireFromString("1000")),
				CashWeight: decimal.RequireFromString("0.5"),
			},
		},
		PostTrade: risk.StateRiskMetrics{
			Exposure: risk.ExposureSnapshot{
				NAV:                  domain.NewINR(decimal.RequireFromString("995")),
				CashWeight:           decimal.RequireFromString("0.4"),
				MaxSingleAssetWeight: decimal.RequireFromString("0.6"),
				EquityWeight:         decimal.RequireFromString("0.6"),
			},
			CurrentDrawdown: decimal.RequireFromString("0.01"),
			Volatility: domain.VolatilityResult{
				AnnualizedVolatility: decimal.RequireFromString("0.12"),
			},
		},
		PostTradeFlags: []risk.RiskFlag{
			{Code: risk.FlagSingleAssetConcentration, Severity: risk.SeverityBreach},
		},
		PostTradeBreached: true,
	}
	rp := NewRiskAssessmentAuditPayload("risk-1", ra)
	if rp.PreNAV != "1000.00" || rp.PostMaxSingleAssetWeight != "0.600000" || len(rp.PostTradeBreachFlagCodes) != 1 {
		t.Fatalf("unexpected risk audit payload: %+v", rp)
	}

	dec := compliance.ComplianceDecision{
		DecisionID:     "dec-1",
		ProposalID:     "prop-1",
		IdempotencyKey: "idem-1",
		ClientID:       "CLI-001",
		PolicyID:       "pol-1",
		PolicyVersion:  1,
		Verdict:        compliance.VerdictRejected,
		ViolatedRules: []compliance.RuleViolation{
			{RuleCode: compliance.RuleRestrictedAsset, AssetID: domain.AssetMidCapEquity, Message: "restricted"},
		},
	}
	cp := NewComplianceDecisionAuditPayload(dec)
	if cp.TokenPresent || cp.TokenSignature != "" || len(cp.ViolatedRules) != 1 {
		t.Fatalf("unexpected compliance audit payload: %+v", cp)
	}
}
