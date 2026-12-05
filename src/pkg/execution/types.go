package execution

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/risk"
)

var (
	// ErrNilContext is returned when a nil context.Context is supplied.
	ErrNilContext = errors.New("execution: context must not be nil")

	// ErrEngineUninitialized is returned when operating on an uninitialized Engine or missing dependency.
	ErrEngineUninitialized = errors.New("execution: engine is uninitialized")

	// ErrInvalidExecutionInput is returned fail-closed when request inputs fail structural validation.
	ErrInvalidExecutionInput = errors.New("execution: invalid execution request")

	// ErrApprovalRequired is returned when execution is attempted without an APPROVED ComplianceDecision and token.
	ErrApprovalRequired = errors.New("execution: compliance APPROVED decision with valid token is required")

	// ErrIdempotencyConflict is returned when an existing idempotency_key or proposal_id is reused with mismatched parameters.
	ErrIdempotencyConflict = errors.New("execution: idempotency key or proposal conflict")

	// ErrPortfolioNotFound is returned when the target client portfolio does not exist in PostgreSQL.
	ErrPortfolioNotFound = errors.New("execution: client portfolio not found")

	// ErrInsufficientFunds is returned when a BUY settlement exceeds locked cash balance.
	ErrInsufficientFunds = errors.New("execution: insufficient cash balance for settlement")

	// ErrInsufficientPosition is returned when a SELL settlement exceeds locked asset holding.
	ErrInsufficientPosition = errors.New("execution: insufficient position quantity for sell settlement")

	// ErrInjectedFailure is returned when a test fault-injection hook aborts settlement before commit.
	ErrInjectedFailure = errors.New("execution: injected failure before commit")

	// ErrCommitOutcomeIndeterminate is returned when tx.Commit returns an error and the
	// server-side commit outcome is unknown until reconciled against PostgreSQL state.
	ErrCommitOutcomeIndeterminate = errors.New("execution: commit outcome indeterminate; verify via database state")

	// ErrReconciliationFailed is returned when INV-01/INV-03/INV-04 ledger reconciliation detects a mismatch.
	ErrReconciliationFailed = errors.New("execution: ledger reconciliation failed")
)

// ExecutionStatus classifies the outcome of an execution request.
type ExecutionStatus string

const (
	StatusExecuted         ExecutionStatus = "EXECUTED"
	StatusDuplicateIgnored ExecutionStatus = "DUPLICATE_IGNORED"
)

// ExecuteRequest carries all inputs needed to atomically settle one approved trade proposal.
type ExecuteRequest struct {
	RunID          string
	ExecutionID    string // Optional caller-supplied execution ID; auto-generated if blank
	Proposal       domain.TradeProposal
	RiskAssessment *risk.RiskAssessment // Optional advisory record; persisted idempotently if provided
	AssessmentID   string               // Required only when RiskAssessment is non-nil
	Decision       compliance.ComplianceDecision
	Policy         compliance.Policy
	Snapshot       market.MarketSnapshot
}

// Validate checks structural fields of ExecuteRequest without suppressing Compliance verification.
func (r ExecuteRequest) Validate() error {
	if strings.TrimSpace(r.RunID) == "" {
		return errors.New("run_id must not be empty")
	}
	if err := r.Proposal.Validate(); err != nil {
		return err
	}
	if r.Proposal.ClientID != r.Policy.ClientID {
		return errors.New("proposal client_id must match policy client_id")
	}
	if r.RiskAssessment != nil && strings.TrimSpace(r.AssessmentID) == "" {
		return errors.New("assessment_id is required when risk_assessment is supplied")
	}
	return nil
}

// ApprovedLeg pairs one approved TradeProposal and its ComplianceDecision inside an atomic batch.
type ApprovedLeg struct {
	ExecutionID    string // Optional; auto-generated if blank
	Proposal       domain.TradeProposal
	RiskAssessment *risk.RiskAssessment
	AssessmentID   string
	Decision       compliance.ComplianceDecision
}

// BatchExecuteRequest carries multiple approved legs for single-transaction atomic settlement
// (e.g., SELL then BUY rebalance within the same tick, incrementing account_version once).
type BatchExecuteRequest struct {
	RunID    string
	Legs     []ApprovedLeg
	Policy   compliance.Policy
	Snapshot market.MarketSnapshot
}

// Validate checks structural completeness of BatchExecuteRequest.
func (r BatchExecuteRequest) Validate() error {
	if strings.TrimSpace(r.RunID) == "" {
		return errors.New("run_id must not be empty")
	}
	if len(r.Legs) == 0 {
		return errors.New("batch must contain at least one approved leg")
	}
	seenKeys := make(map[string]struct{}, len(r.Legs))
	seenProps := make(map[string]struct{}, len(r.Legs))
	for i, leg := range r.Legs {
		if err := leg.Proposal.Validate(); err != nil {
			return err
		}
		if leg.Proposal.ClientID != r.Policy.ClientID {
			return errors.New("all batch legs must match policy client_id")
		}
		if _, dup := seenKeys[leg.Proposal.IdempotencyKey]; dup {
			return errors.New("batch contains duplicate idempotency_key across legs")
		}
		seenKeys[leg.Proposal.IdempotencyKey] = struct{}{}
		if _, dup := seenProps[leg.Proposal.ProposalID]; dup {
			return errors.New("batch contains duplicate proposal_id across legs")
		}
		seenProps[leg.Proposal.ProposalID] = struct{}{}
		if leg.RiskAssessment != nil && strings.TrimSpace(leg.AssessmentID) == "" {
			return fmt.Errorf("assessment_id is required when risk_assessment is supplied on leg %d", i)
		}
	}
	return nil
}

// ExecutionRecord represents one persisted row in executions.
type ExecutionRecord struct {
	ExecutionID          string
	ProposalID           string
	ComplianceDecisionID string
	IdempotencyKey       string
	RunID                string
	ClientID             string
	PortfolioID          string
	Tick                 int
	AssetID              domain.AssetID
	Side                 domain.TradeSide
	ExecutedQty          decimal.Decimal
	Currency             domain.Currency
	ExecutedPrice        domain.Money
	GrossNotional        domain.Money
	FeeCharged           domain.Money
	CashBefore           domain.Money
	CashAfter            domain.Money
	AccountVersionBefore int64
	AccountVersionAfter  int64
	Status               string
	ExecutedAt           time.Time
}

// ExecutionResult captures the outcome of Engine.Execute.
type ExecutionResult struct {
	Status     ExecutionStatus
	Record     ExecutionRecord
	AuditSeq   int64
	AuditHash  string
	ExecutedAt time.Time
}

// BatchExecutionResult captures the outcome of Engine.ExecuteApprovedBatch.
type BatchExecutionResult struct {
	Status               ExecutionStatus
	Records              []ExecutionRecord
	AccountVersionBefore int64
	AccountVersionAfter  int64
	CashBefore           domain.Money
	CashAfter            domain.Money
}

// ReconciliationReport summarizes read-only financial and compliance reconciliation for one client.
type ReconciliationReport struct {
	ClientID           string
	PortfolioID        string
	LiveAccountVersion int64
	ExecutionCount     int
	TotalBuyNotional   domain.Money
	TotalSellNotional  domain.Money
	TotalFeesCharged   domain.Money
	ExpectedCash       domain.Money
	LiveCash           domain.Money
	ExpectedPositions  map[domain.AssetID]decimal.Decimal
	LivePositions      map[domain.AssetID]decimal.Decimal
	ApprovedLinksValid bool
	IdempotencyUnique  bool
	CashConserved      bool
	PositionsConserved bool
	Violations         []string
	Reconciled         bool
}
