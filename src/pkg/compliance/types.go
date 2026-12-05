package compliance

import (
	"errors"
	"strings"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/risk"
)

var (
	// ErrNilContext is returned when Evaluate or EvaluateBatch receives a nil context.
	ErrNilContext = errors.New("compliance: context must not be nil")

	// ErrEngineUninitialized is returned when an Engine or its signing key is uninitialized.
	ErrEngineUninitialized = errors.New("compliance: engine is uninitialized")

	// ErrInvalidRequest is returned fail-closed when CheckRequest inputs are invalid, stale, or inconsistent.
	ErrInvalidRequest = errors.New("compliance: invalid or inconsistent compliance request")

	// ErrApprovalRejected is returned when verifying a non-approved decision.
	ErrApprovalRejected = errors.New("compliance: decision verdict is not APPROVED")

	// ErrInvalidApprovalToken is returned when an ApprovalToken signature or binding fails verification.
	ErrInvalidApprovalToken = errors.New("compliance: invalid or forged approval token")

	// ErrStaleApproval is returned when client state, policy version, or market tick moved after approval issuance.
	ErrStaleApproval = errors.New("compliance: approval binding does not match current state, policy, or tick")
)

// Verdict represents the binary fail-closed output of the Compliance Engine.
type Verdict string

const (
	VerdictApproved Verdict = "APPROVED"
	VerdictRejected Verdict = "REJECTED"
)

// RuleCode identifies the exact rule responsible for a Compliance rejection.
type RuleCode string

const (
	RuleContextInvalid         RuleCode = "COMP_CONTEXT_INVALID"
	RuleEngineUninitialized    RuleCode = "COMP_ENGINE_UNINITIALIZED"
	RuleInvalidProposal        RuleCode = "COMP_INVALID_PROPOSAL"
	RuleInvalidPortfolio       RuleCode = "COMP_INVALID_PORTFOLIO"
	RuleIdentityMismatch       RuleCode = "COMP_IDENTITY_MISMATCH"
	RuleInvalidOrStalePolicy   RuleCode = "COMP_INVALID_OR_STALE_POLICY"
	RuleStaleOrInvalidMarket   RuleCode = "COMP_STALE_OR_INVALID_MARKET"
	RuleRiskAssessmentMismatch RuleCode = "COMP_RISK_ASSESSMENT_MISMATCH"
	RuleZeroSettlementNotional RuleCode = "COMP_ZERO_SETTLEMENT_NOTIONAL"
	RuleInsufficientCash       RuleCode = "COMP_INSUFFICIENT_CASH"
	RuleInsufficientHolding    RuleCode = "COMP_INSUFFICIENT_HOLDING"
	RuleRestrictedAsset        RuleCode = "COMP_RESTRICTED_ASSET"
	RuleRiskTierUnsuitable     RuleCode = "COMP_RISK_TIER_UNSUITABLE"
	RuleMinCashReserve         RuleCode = "COMP_MIN_CASH_RESERVE"
	RuleMaxSingleAsset         RuleCode = "COMP_MAX_SINGLE_ASSET"
	RuleAssetClassBounds       RuleCode = "COMP_ASSET_CLASS_BOUNDS"
	RuleMaxDrawdownGuardrail   RuleCode = "COMP_MAX_DRAWDOWN_GUARDRAIL"
	RuleMaxAnnualVolatility    RuleCode = "COMP_MAX_ANNUAL_VOLATILITY"
	RuleMaxOrderSize           RuleCode = "COMP_MAX_ORDER_SIZE"
	RuleMaxTurnover            RuleCode = "COMP_MAX_TURNOVER"
)

// RuleViolation records one violated constraint or fail-closed safety condition.
type RuleViolation struct {
	RuleCode RuleCode
	AssetID  domain.AssetID
	Limit    string
	Actual   string
	Message  string
}

// ApprovalToken binds an APPROVED ComplianceDecision via HMAC-SHA256 to the exact
// proposal, policy version/hash, client state hash/version, tick, and settlement fee.
type ApprovalToken struct {
	DecisionID      string
	ProposalID      string
	IdempotencyKey  string
	ClientID        string
	PolicyID        string
	PolicyVersion   int64
	PolicyHash      string
	AccountVersion  int64
	ClientStateHash string
	Tick            int
	Side            domain.TradeSide
	AssetID         domain.AssetID
	Quantity        decimal.Decimal
	ReferencePrice  domain.Money
	EstimatedFee    domain.Money
	Signature       string // Hex-encoded HMAC-SHA256 digest over canonical binding payload
}

// ComplianceDecision is the deterministic, auditable decision issued by the Compliance Engine.
type ComplianceDecision struct {
	DecisionID      string
	Verdict         Verdict
	ProposalID      string
	IdempotencyKey  string
	ClientID        string
	PolicyID        string
	PolicyVersion   int64
	AccountVersion  int64
	CheckedAtTick   int
	ClientStateHash string
	PolicyHash      string
	ViolatedRules   []RuleViolation
	ApprovalToken   *ApprovalToken // Non-nil iff Verdict == VerdictApproved
}

// IsApproved reports true only when Verdict is APPROVED, zero violations exist,
// and an ApprovalToken with a non-empty HMAC signature is attached.
func (d ComplianceDecision) IsApproved() bool {
	return d.Verdict == VerdictApproved &&
		len(d.ViolatedRules) == 0 &&
		d.ApprovalToken != nil &&
		strings.TrimSpace(d.ApprovalToken.Signature) != ""
}

// HasViolation reports whether ViolatedRules contains code.
func (d ComplianceDecision) HasViolation(code RuleCode) bool {
	for _, v := range d.ViolatedRules {
		if v.RuleCode == code {
			return true
		}
	}
	return false
}

// Clone returns an independent deep copy of ComplianceDecision.
func (d ComplianceDecision) Clone() ComplianceDecision {
	cp := d
	if d.ViolatedRules != nil {
		cp.ViolatedRules = append([]RuleViolation(nil), d.ViolatedRules...)
	}
	if d.ApprovalToken != nil {
		tok := *d.ApprovalToken
		cp.ApprovalToken = &tok
	}
	return cp
}

// CheckRequest supplies all inputs for independent Compliance evaluation of a single TradeProposal.
type CheckRequest struct {
	Portfolio              domain.Portfolio
	Policy                 Policy
	Proposal               domain.TradeProposal
	RiskAssessment         risk.RiskAssessment
	Snapshot               market.MarketSnapshot
	PriorTickGrossNotional domain.Money // Cumulative already-approved/executed gross notional in Snapshot.Tick(); zero INR on first order
}

// BatchCheckRequest supplies an ordered slice of proposals and paired RiskAssessments
// within a single tick for sequential compliance validation without mutating inputs.
type BatchCheckRequest struct {
	Portfolio              domain.Portfolio
	Policy                 Policy
	Proposals              []domain.TradeProposal
	RiskAssessments        []risk.RiskAssessment
	Snapshot               market.MarketSnapshot
	PriorTickGrossNotional domain.Money
}
