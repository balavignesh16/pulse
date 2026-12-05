package audit

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/risk"
)

const (
	// ChainScopeGlobal identifies the global hash-chain head row in audit_chain_head.
	ChainScopeGlobal = "GLOBAL"

	// GenesisPrevHash is the 64-zero previous hash preceding event_seq = 1.
	GenesisPrevHash = "0000000000000000000000000000000000000000000000000000000000000000"
)

var (
	// ErrNilContext is returned when a nil context.Context is passed to an audit method.
	ErrNilContext = errors.New("audit: context must not be nil")

	// ErrRecorderUninitialized is returned when operating on a nil *Recorder or nil pool.
	ErrRecorderUninitialized = errors.New("audit: recorder is uninitialized")

	// ErrInvalidAuditInput is returned when required audit metadata or payload fields are missing or invalid.
	ErrInvalidAuditInput = errors.New("audit: invalid audit event input")

	// ErrAuditChainCorrupted is returned when sequence numbering, prev_event_hash linkage,
	// payload integrity, or audit_chain_head synchronization fails verification.
	ErrAuditChainCorrupted = errors.New("audit: hash chain verification failed")
)

// AuditStage classifies the lifecycle stage recorded in audit_events.
type AuditStage string

const (
	StageProposal           AuditStage = "PROPOSAL"
	StageRiskAssessment     AuditStage = "RISK_ASSESSMENT"
	StageComplianceDecision AuditStage = "COMPLIANCE_DECISION"
	StageExecution          AuditStage = "EXECUTION"
	StageExecutionFailure   AuditStage = "EXECUTION_FAILURE"
)

// Validate verifies that Stage is one of the allowed immutable lifecycle stages.
func (s AuditStage) Validate() error {
	switch s {
	case StageProposal, StageRiskAssessment, StageComplianceDecision, StageExecution, StageExecutionFailure:
		return nil
	default:
		return errors.New("audit: unknown audit stage: " + string(s))
	}
}

// AuditEvent is the persisted immutable audit ledger record from audit_events.
type AuditEvent struct {
	EventSeq      int64
	EventID       string
	RunID         string
	Tick          int
	ClientID      string
	Stage         AuditStage
	ProposalID    string
	DecisionID    string
	ExecutionID   string
	PayloadJSON   json.RawMessage
	PrevEventHash string
	EventHash     string
	CreatedAt     time.Time
}

// AuditInput supplies fields to append one immutable event to audit_events.
type AuditInput struct {
	EventID     string // Optional caller-supplied ID; auto-generated if blank
	RunID       string
	Tick        int
	ClientID    string
	Stage       AuditStage
	ProposalID  string
	DecisionID  string
	ExecutionID string
	Payload     any
}

// Validate verifies structural completeness and stage-specific link invariants of AuditInput.
func (in AuditInput) Validate() error {
	if strings.TrimSpace(in.RunID) == "" {
		return errors.New("run_id must not be empty")
	}
	if in.Tick < 0 {
		return errors.New("tick must be non-negative")
	}
	if strings.TrimSpace(in.ClientID) == "" {
		return errors.New("client_id must not be empty")
	}
	if err := in.Stage.Validate(); err != nil {
		return err
	}
	if in.Payload == nil {
		return errors.New("payload must not be nil")
	}
	switch in.Stage {
	case StageProposal, StageRiskAssessment:
		if strings.TrimSpace(in.ProposalID) == "" {
			return errors.New("proposal_id is required for stage " + string(in.Stage))
		}
	case StageComplianceDecision:
		if strings.TrimSpace(in.ProposalID) == "" || strings.TrimSpace(in.DecisionID) == "" {
			return errors.New("proposal_id and decision_id are required for COMPLIANCE_DECISION")
		}
	case StageExecution:
		if strings.TrimSpace(in.ProposalID) == "" || strings.TrimSpace(in.DecisionID) == "" || strings.TrimSpace(in.ExecutionID) == "" {
			return errors.New("proposal_id, decision_id, and execution_id are required for EXECUTION")
		}
	case StageExecutionFailure:
		if strings.TrimSpace(in.ProposalID) == "" {
			return errors.New("proposal_id is required for EXECUTION_FAILURE")
		}
	}
	return nil
}

// ProposalAuditPayload is the JSON-canonical payload recorded for StageProposal.
// Monetary and quantity fields are encoded as canonical decimal strings so JSONB
// round-trips preserve exact scale during chain hash verification.
type ProposalAuditPayload struct {
	ProposalID     string `json:"proposal_id"`
	IdempotencyKey string `json:"idempotency_key"`
	ClientID       string `json:"client_id"`
	Tick           int    `json:"tick"`
	AssetID        string `json:"asset_id"`
	Side           string `json:"side"`
	Quantity       string `json:"quantity"`
	Currency       string `json:"currency"`
	ReferencePrice string `json:"reference_price"`
	Rationale      string `json:"rationale"`
}

// NewProposalAuditPayload builds a canonical proposal audit payload from a TradeProposal.
func NewProposalAuditPayload(p domain.TradeProposal) ProposalAuditPayload {
	return ProposalAuditPayload{
		ProposalID:     p.ProposalID,
		IdempotencyKey: p.IdempotencyKey,
		ClientID:       p.ClientID,
		Tick:           p.Tick,
		AssetID:        string(p.AssetID),
		Side:           string(p.Side),
		Quantity:       domain.RoundQuantity(p.Quantity).StringFixed(domain.ScaleQuantity),
		Currency:       string(p.ReferencePrice.Currency),
		ReferencePrice: domain.RoundPrice(p.ReferencePrice.Amount).StringFixed(domain.ScalePrice),
		Rationale:      p.Rationale,
	}
}

// RiskAssessmentAuditPayload is the JSON-canonical payload recorded for StageRiskAssessment.
type RiskAssessmentAuditPayload struct {
	AssessmentID             string          `json:"assessment_id"`
	ProposalID               string          `json:"proposal_id"`
	ClientID                 string          `json:"client_id"`
	Tick                     int             `json:"tick"`
	AccountVersion           int64           `json:"account_version"`
	FeeGrossNotional         string          `json:"fee_gross_notional"`
	FeeCharged               string          `json:"fee_charged"`
	PreNAV                   string          `json:"pre_nav"`
	PostNAV                  string          `json:"post_nav"`
	PreCashWeight            string          `json:"pre_cash_weight"`
	PostCashWeight           string          `json:"post_cash_weight"`
	PostMaxSingleAssetWeight string          `json:"post_max_single_asset_weight"`
	PostEquityWeight         string          `json:"post_equity_weight"`
	PostCurrentDrawdown      string          `json:"post_current_drawdown"`
	PostAnnualVolatility     string          `json:"post_annual_volatility"`
	VolatilityAvailable      bool            `json:"volatility_available"`
	IsRiskReducing           bool            `json:"is_risk_reducing"`
	PreTradeBreached         bool            `json:"pre_trade_breached"`
	PostTradeBreached        bool            `json:"post_trade_breached"`
	PostTradeBreachFlagCodes []string        `json:"post_trade_breach_flag_codes"`
	Flags                    []risk.RiskFlag `json:"-"`
}

// NewRiskAssessmentAuditPayload builds a canonical risk audit payload.
func NewRiskAssessmentAuditPayload(assessmentID string, a risk.RiskAssessment) RiskAssessmentAuditPayload {
	breachCodes := make([]string, 0)
	for _, f := range a.PostTradeFlags {
		if f.Severity == risk.SeverityBreach {
			breachCodes = append(breachCodes, string(f.Code))
		}
	}
	return RiskAssessmentAuditPayload{
		AssessmentID:             assessmentID,
		ProposalID:               a.ProposalID,
		ClientID:                 a.ClientID,
		Tick:                     a.Tick,
		AccountVersion:           a.AccountVersion,
		FeeGrossNotional:         domain.RoundMoney(a.FeeCost.GrossNotional.Amount).StringFixed(domain.ScaleMoney),
		FeeCharged:               domain.RoundMoney(a.FeeCost.Fee.Amount).StringFixed(domain.ScaleMoney),
		PreNAV:                   domain.RoundMoney(a.PreTrade.Exposure.NAV.Amount).StringFixed(domain.ScaleMoney),
		PostNAV:                  domain.RoundMoney(a.PostTrade.Exposure.NAV.Amount).StringFixed(domain.ScaleMoney),
		PreCashWeight:            domain.RoundWeight(a.PreTrade.Exposure.CashWeight).StringFixed(domain.ScaleWeight),
		PostCashWeight:           domain.RoundWeight(a.PostTrade.Exposure.CashWeight).StringFixed(domain.ScaleWeight),
		PostMaxSingleAssetWeight: domain.RoundWeight(a.PostTrade.Exposure.MaxSingleAssetWeight).StringFixed(domain.ScaleWeight),
		PostEquityWeight:         domain.RoundWeight(a.PostTrade.Exposure.EquityWeight).StringFixed(domain.ScaleWeight),
		PostCurrentDrawdown:      domain.RoundMetric(a.PostTrade.CurrentDrawdown).StringFixed(domain.ScaleMetric),
		PostAnnualVolatility:     domain.RoundMetric(a.PostTrade.Volatility.AnnualizedVolatility).StringFixed(domain.ScaleMetric),
		VolatilityAvailable:      a.PostTrade.VolatilityAvailable,
		IsRiskReducing:           a.IsRiskReducing,
		PreTradeBreached:         a.PreTradeBreached,
		PostTradeBreached:        a.PostTradeBreached,
		PostTradeBreachFlagCodes: breachCodes,
	}
}

// ComplianceViolationPayload is a canonical string-encoded violation summary for JSONB logging.
type ComplianceViolationPayload struct {
	RuleCode string `json:"rule_code"`
	AssetID  string `json:"asset_id"`
	Limit    string `json:"limit"`
	Actual   string `json:"actual"`
	Message  string `json:"message"`
}

// ComplianceDecisionAuditPayload is the JSON-canonical payload recorded for StageComplianceDecision.
type ComplianceDecisionAuditPayload struct {
	DecisionID      string                       `json:"decision_id"`
	ProposalID      string                       `json:"proposal_id"`
	IdempotencyKey  string                       `json:"idempotency_key"`
	ClientID        string                       `json:"client_id"`
	PolicyID        string                       `json:"policy_id"`
	PolicyVersion   int64                        `json:"policy_version"`
	AccountVersion  int64                        `json:"account_version"`
	CheckedAtTick   int                          `json:"checked_at_tick"`
	Verdict         string                       `json:"verdict"`
	ClientStateHash string                       `json:"client_state_hash"`
	PolicyHash      string                       `json:"policy_hash"`
	ViolatedRules   []ComplianceViolationPayload `json:"violated_rules"`
	TokenPresent    bool                         `json:"token_present"`
	TokenSignature  string                       `json:"token_signature"`
}

// NewComplianceDecisionAuditPayload builds a canonical compliance audit payload.
func NewComplianceDecisionAuditPayload(d compliance.ComplianceDecision) ComplianceDecisionAuditPayload {
	violations := make([]ComplianceViolationPayload, 0, len(d.ViolatedRules))
	for _, v := range d.ViolatedRules {
		violations = append(violations, ComplianceViolationPayload{
			RuleCode: string(v.RuleCode),
			AssetID:  string(v.AssetID),
			Limit:    v.Limit,
			Actual:   v.Actual,
			Message:  v.Message,
		})
	}
	sig := ""
	if d.ApprovalToken != nil {
		sig = d.ApprovalToken.Signature
	}
	return ComplianceDecisionAuditPayload{
		DecisionID:      d.DecisionID,
		ProposalID:      d.ProposalID,
		IdempotencyKey:  d.IdempotencyKey,
		ClientID:        d.ClientID,
		PolicyID:        d.PolicyID,
		PolicyVersion:   d.PolicyVersion,
		AccountVersion:  d.AccountVersion,
		CheckedAtTick:   d.CheckedAtTick,
		Verdict:         string(d.Verdict),
		ClientStateHash: d.ClientStateHash,
		PolicyHash:      d.PolicyHash,
		ViolatedRules:   violations,
		TokenPresent:    d.ApprovalToken != nil,
		TokenSignature:  sig,
	}
}

// ExecutionAuditPayload is the JSON-canonical payload recorded for StageExecution.
type ExecutionAuditPayload struct {
	ExecutionID          string `json:"execution_id"`
	ProposalID           string `json:"proposal_id"`
	ComplianceDecisionID string `json:"compliance_decision_id"`
	IdempotencyKey       string `json:"idempotency_key"`
	ClientID             string `json:"client_id"`
	PortfolioID          string `json:"portfolio_id"`
	Tick                 int    `json:"tick"`
	AssetID              string `json:"asset_id"`
	Side                 string `json:"side"`
	ExecutedQty          string `json:"executed_qty"`
	Currency             string `json:"currency"`
	ExecutedPrice        string `json:"executed_price"`
	GrossNotional        string `json:"gross_notional"`
	FeeCharged           string `json:"fee_charged"`
	CashBefore           string `json:"cash_before"`
	CashAfter            string `json:"cash_after"`
	AccountVersionBefore int64  `json:"account_version_before"`
	AccountVersionAfter  int64  `json:"account_version_after"`
	Status               string `json:"status"`
}

// ExecutionFailureAuditPayload is the JSON-canonical payload recorded in a separate
// transaction after a failed, rolled-back, or commit-indeterminate execution attempt.
type ExecutionFailureAuditPayload struct {
	ProposalID     string `json:"proposal_id"`
	DecisionID     string `json:"decision_id"`
	IdempotencyKey string `json:"idempotency_key"`
	ClientID       string `json:"client_id"`
	Tick           int    `json:"tick"`
	AssetID        string `json:"asset_id"`
	Side           string `json:"side"`
	ErrorCode      string `json:"error_code"`
	ErrorMessage   string `json:"error_message"`
	RolledBack     bool   `json:"rolled_back"`
	OutcomeStatus  string `json:"outcome_status,omitempty"`
}

// ChainVerificationReport summarizes VerifyChainIntegrity verification across audit_events.
type ChainVerificationReport struct {
	ScopeID     string
	TotalEvents int64
	HeadSeq     int64
	HeadHash    string
	Verified    bool
}

// AuditCompletenessReport summarizes INV-06 stage completeness for a single run_id.
type AuditCompletenessReport struct {
	RunID           string
	ProposalCount   int
	RiskCount       int
	ComplianceCount int
	ExecutionCount  int
	FailureCount    int
	MissingEntries  []string
	Complete        bool
}
