package risk

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
)

var (
	// ErrNilContext is returned when a nil context.Context is passed to RiskAgent methods.
	ErrNilContext = errors.New("risk: context must not be nil")

	// ErrAgentUninitialized is returned when operating on a nil *RiskAgent.
	ErrAgentUninitialized = errors.New("risk: risk agent is nil")

	// ErrInvalidRiskInput is returned when AssessmentInput, valuation history, or window parameters fail validation.
	ErrInvalidRiskInput = errors.New("risk: invalid risk assessment input")

	// ErrInvalidMarketSnapshot is returned when the supplied MarketSnapshot is uninitialized or invalid.
	ErrInvalidMarketSnapshot = errors.New("risk: invalid market snapshot")

	// ErrStaleOrMismatchedSnapshot is returned when proposal tick or historical snapshot ordering conflicts with Snapshot.
	ErrStaleOrMismatchedSnapshot = errors.New("risk: stale or mismatched market snapshot")

	// ErrReferencePriceMismatch is returned when TradeProposal.ReferencePrice deviates from MarketSnapshot price.
	ErrReferencePriceMismatch = errors.New("risk: proposal reference price mismatches market snapshot")

	// ErrInsufficientCash is returned when a proposed BUY plus independently derived fee exceeds available cash.
	ErrInsufficientCash = errors.New("risk: insufficient cash for proposed buy notional and fee")

	// ErrInsufficientHolding is returned when a proposed SELL exceeds held asset quantity.
	ErrInsufficientHolding = errors.New("risk: insufficient asset quantity for proposed sell")
)

// RiskFlagCode identifies a structured risk ceiling breach or observational status code.
type RiskFlagCode string

const (
	FlagVolatilityBreach              RiskFlagCode = "RISK_ANNUAL_VOLATILITY_BREACH"
	FlagCurrentDrawdownBreach         RiskFlagCode = "RISK_CURRENT_DRAWDOWN_BREACH"
	FlagMaxDrawdownBreach             RiskFlagCode = "RISK_MAX_DRAWDOWN_BREACH"
	FlagSingleAssetConcentration      RiskFlagCode = "RISK_SINGLE_ASSET_CONCENTRATION_BREACH"
	FlagEquityExposureBreach          RiskFlagCode = "RISK_EQUITY_EXPOSURE_BREACH"
	FlagBondExposureBreach            RiskFlagCode = "RISK_BOND_EXPOSURE_BREACH"
	FlagGoldExposureBreach            RiskFlagCode = "RISK_GOLD_EXPOSURE_BREACH"
	FlagCashFloorBreach               RiskFlagCode = "RISK_MIN_CASH_RESERVE_BREACH"
	FlagRestrictedAssetExposure       RiskFlagCode = "RISK_RESTRICTED_ASSET_EXPOSURE"
	FlagInsufficientVolatilityHistory RiskFlagCode = "RISK_INSUFFICIENT_VOLATILITY_HISTORY"
)

// FlagSeverity classifies whether a RiskFlag indicates a threshold breach or informational state.
type FlagSeverity string

const (
	SeverityInfo   FlagSeverity = "INFO"
	SeverityBreach FlagSeverity = "BREACH"
)

// VolatilityMethod records how periodic/annualized volatility was derived.
type VolatilityMethod string

const (
	MethodInsufficientHistory VolatilityMethod = "INSUFFICIENT_HISTORY"
	MethodRealizedNAV         VolatilityMethod = "REALIZED_NAV"
	MethodProFormaSnapshots   VolatilityMethod = "PRO_FORMA_SNAPSHOTS"
)

// RiskFlag annotates a threshold comparison or statistical condition detected during risk evaluation.
type RiskFlag struct {
	Code      RiskFlagCode
	Severity  FlagSeverity
	Metric    string
	Threshold decimal.Decimal
	Actual    decimal.Decimal
	AssetID   domain.AssetID
	Message   string
}

// ExposureSnapshot captures canonical valuation, asset weights, category exposures,
// and single-asset concentration at a point in time.
type ExposureSnapshot struct {
	ExactNAV             domain.Money
	NAV                  domain.Money
	Cash                 domain.Money
	CashWeight           decimal.Decimal
	AssetWeights         map[domain.AssetID]decimal.Decimal
	CategoryWeights      map[domain.AssetCategory]decimal.Decimal
	MaxSingleAssetID     domain.AssetID
	MaxSingleAssetWeight decimal.Decimal
	EquityWeight         decimal.Decimal
	BondWeight           decimal.Decimal
	GoldWeight           decimal.Decimal
}

// Clone returns a deep copy of ExposureSnapshot.
func (e ExposureSnapshot) Clone() ExposureSnapshot {
	aw := make(map[domain.AssetID]decimal.Decimal, len(e.AssetWeights))
	for k, v := range e.AssetWeights {
		aw[k] = v
	}
	cw := make(map[domain.AssetCategory]decimal.Decimal, len(e.CategoryWeights))
	for k, v := range e.CategoryWeights {
		cw[k] = v
	}
	e.AssetWeights = aw
	e.CategoryWeights = cw
	return e
}

// StateRiskMetrics aggregates exposure, volatility, drawdown, and return metrics
// for either a pre-trade or projected post-trade portfolio state.
type StateRiskMetrics struct {
	Exposure            ExposureSnapshot
	VolatilityAvailable bool
	VolatilityMethod    VolatilityMethod
	Volatility          domain.VolatilityResult
	Drawdown            domain.DrawdownResult
	CurrentDrawdown     decimal.Decimal // (Peak_t - V_t) / Peak_t rounded to ScaleMetric (8dp)
	CumulativeReturn    decimal.Decimal // (V_t - V_0) / V_0 rounded to ScaleMetric (8dp)
	ReturnObservations  int
}

// Clone returns a deep copy of StateRiskMetrics.
func (s StateRiskMetrics) Clone() StateRiskMetrics {
	s.Exposure = s.Exposure.Clone()
	return s
}

// AssessmentInput supplies all state, policy, market, and history inputs for
// single-proposal pre-trade and post-trade risk evaluation.
type AssessmentInput struct {
	Portfolio           domain.Portfolio
	ClientConfig        portfolio.ClientPortfolioConfig
	Proposal            domain.TradeProposal
	Snapshot            market.MarketSnapshot
	PriorValuations     []domain.Money          // Ordered prior NAVs [V_0..V_{t-1}]; nil/empty allowed on Tick 0 or no-history baseline
	HistoricalSnapshots []market.MarketSnapshot // Optional ordered market snapshots ending at Snapshot (or t-1) for pro-forma post-trade volatility
	RollingWindow       int                     // 0 uses all observations; >= 2 uses trailing RollingWindow returns
	DrawdownWindow      int                     // 0 uses full valuation series; >= 1 uses trailing DrawdownWindow points
}

// RiskAssessment captures complete pre-trade vs. post-trade risk metrics,
// independent fee derivation, deltas, risk-direction indicator, and threshold breach flags.
// RiskAssessment is strictly advisory/evaluative and carries no Compliance decision.
type RiskAssessment struct {
	ProposalID                string
	ClientID                  string
	Tick                      int
	AccountVersion            int64
	FeeCost                   domain.TransactionCostResult
	PreTrade                  StateRiskMetrics
	PostTrade                 StateRiskMetrics
	DeltaAnnualVolatility     decimal.Decimal
	DeltaMaxSingleAssetWeight decimal.Decimal
	DeltaEquityWeight         decimal.Decimal
	DeltaCurrentDrawdown      decimal.Decimal
	IsRiskReducing            bool
	PreTradeFlags             []RiskFlag
	PostTradeFlags            []RiskFlag
	PreTradeBreached          bool
	PostTradeBreached         bool
}

// BreachFlags returns a freshly allocated slice of post-trade SeverityBreach flags.
func (ra RiskAssessment) BreachFlags() []RiskFlag {
	out := make([]RiskFlag, 0, len(ra.PostTradeFlags))
	for _, f := range ra.PostTradeFlags {
		if f.Severity == SeverityBreach {
			out = append(out, f)
		}
	}
	return out
}

// HasBreach reports whether PostTradeFlags contains a breach flag with code.
func (ra RiskAssessment) HasBreach(code RiskFlagCode) bool {
	for _, f := range ra.PostTradeFlags {
		if f.Severity == SeverityBreach && f.Code == code {
			return true
		}
	}
	return false
}

// WithinAllThresholds reports whether zero post-trade threshold breaches occurred.
func (ra RiskAssessment) WithinAllThresholds() bool {
	return !ra.PostTradeBreached
}

// Clone returns an independent deep copy of RiskAssessment.
func (ra RiskAssessment) Clone() RiskAssessment {
	cp := ra
	cp.PreTrade = ra.PreTrade.Clone()
	cp.PostTrade = ra.PostTrade.Clone()
	if ra.PreTradeFlags != nil {
		cp.PreTradeFlags = append([]RiskFlag(nil), ra.PreTradeFlags...)
	}
	if ra.PostTradeFlags != nil {
		cp.PostTradeFlags = append([]RiskFlag(nil), ra.PostTradeFlags...)
	}
	return cp
}

// BatchAssessmentInput supplies an ordered slice of proposals for cumulative multi-leg
// risk assessment within a single simulation tick.
type BatchAssessmentInput struct {
	Portfolio           domain.Portfolio
	ClientConfig        portfolio.ClientPortfolioConfig
	Proposals           []domain.TradeProposal
	Snapshot            market.MarketSnapshot
	PriorValuations     []domain.Money
	HistoricalSnapshots []market.MarketSnapshot
	RollingWindow       int
	DrawdownWindow      int
}

// BatchRiskAssessment captures cumulative initial pre-trade state, sequential per-leg
// assessments, and final projected post-batch risk state without mutating inputs.
type BatchRiskAssessment struct {
	ClientID          string
	Tick              int
	AccountVersion    int64
	InitialPreTrade   StateRiskMetrics
	FinalPostTrade    StateRiskMetrics
	LegAssessments    []RiskAssessment
	FinalFlags        []RiskFlag
	AnyBreached       bool
	TotalEstimatedFee domain.Money
}

func validateWindowParams(rollingWindow, drawdownWindow int) error {
	if rollingWindow < 0 || rollingWindow == 1 {
		return fmt.Errorf("%w: RollingWindow must be 0 (all) or >= 2, got %d", ErrInvalidRiskInput, rollingWindow)
	}
	if drawdownWindow < 0 {
		return fmt.Errorf("%w: DrawdownWindow must be >= 0, got %d", ErrInvalidRiskInput, drawdownWindow)
	}
	return nil
}
