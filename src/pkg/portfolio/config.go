package portfolio

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

var (
	// ErrInvalidPortfolioConfig is returned when ClientPortfolioConfig fails validation.
	ErrInvalidPortfolioConfig = errors.New("portfolio: invalid client portfolio config")

	// ErrInvalidConstraints is returned when ClientConstraints violate bounds or universe rules.
	ErrInvalidConstraints = errors.New("portfolio: invalid client constraints")

	// ErrInvalidRebalancePolicy is returned when RebalancePolicy parameters are invalid.
	ErrInvalidRebalancePolicy = errors.New("portfolio: invalid rebalance policy")

	// ErrInvalidPortfolioState is returned when portfolio state violates invariants or currency rules.
	ErrInvalidPortfolioState = errors.New("portfolio: invalid portfolio state")

	// ErrInvalidMarketSnapshot is returned when a MarketSnapshot is uninitialized, incomplete, or mismatched.
	ErrInvalidMarketSnapshot = errors.New("portfolio: invalid market snapshot")

	// ErrSuitabilityViolation is returned when target allocations conflict with risk tier,
	// restricted assets, category limits, single-asset caps, or cash floor rules.
	ErrSuitabilityViolation = errors.New("portfolio: suitability or constraint violation")

	// ErrClientNotRegistered is returned when PortfolioAgent cannot find the requested client ID.
	ErrClientNotRegistered = errors.New("portfolio: client not registered")

	// ErrClientAlreadyExists is returned when RegisterClient receives a duplicate client ID.
	ErrClientAlreadyExists = errors.New("portfolio: client already registered")

	// ErrNilContext is returned when Evaluate or EvaluateWithConfig receives a nil context.
	ErrNilContext = errors.New("portfolio: context must not be nil")
)

var (
	zeroDecimal       = decimal.Zero
	oneDecimal        = decimal.NewFromInt(1)
	twoDecimal        = decimal.NewFromInt(2)
	weightSumTol      = decimal.New(1, -4)     // 0.0001 (1 bps), matching domain allocation sum tolerance
	microUnitStep     = decimal.New(1, -6)     // 0.000001 units (ScaleQuantity step)
	paisaStep         = decimal.New(1, -2)     // 0.01 INR (ScaleMoney step)
	defaultDriftBand  = decimal.New(3, -2)     // 0.03 (3.00%)
	defaultFeeRateBps = decimal.NewFromInt(10) // 10 bps = 0.10%
	defaultMinFeeAmt  = decimal.New(1000, -2)  // 10.00 INR
	defaultMinTrade   = decimal.New(10000, -2) // 100.00 INR
	defaultMaxFeeRat  = decimal.New(2, -2)     // 0.02 (2.00%)
	defaultMaxTurn    = decimal.NewFromInt(2)  // 2.000000 (100% sell + 100% buy rotation)
)

func hasMaxScale(d decimal.Decimal, scale int32) bool {
	return d.Equal(d.RoundBank(scale))
}

func validateWeightBound(name string, w decimal.Decimal) error {
	if w.IsNegative() || w.GreaterThan(oneDecimal) {
		return fmt.Errorf("%w: %s must be in [0, 1], got %s", ErrInvalidConstraints, name, w.String())
	}
	if !hasMaxScale(w, domain.ScaleWeight) {
		return fmt.Errorf("%w: %s exceeds %d decimal places: %s", ErrInvalidConstraints, name, domain.ScaleWeight, w.String())
	}
	return nil
}

func validateMetricBound(name string, v decimal.Decimal, maxOne bool) error {
	if !v.IsPositive() {
		return fmt.Errorf("%w: %s must be strictly positive, got %s", ErrInvalidConstraints, name, v.String())
	}
	if maxOne && v.GreaterThan(oneDecimal) {
		return fmt.Errorf("%w: %s must be <= 1, got %s", ErrInvalidConstraints, name, v.String())
	}
	if !hasMaxScale(v, domain.ScaleMetric) {
		return fmt.Errorf("%w: %s exceeds %d decimal places: %s", ErrInvalidConstraints, name, domain.ScaleMetric, v.String())
	}
	return nil
}

func validateCategoryRange(name string, minW, maxW decimal.Decimal) error {
	if err := validateWeightBound("min_"+name, minW); err != nil {
		return err
	}
	if err := validateWeightBound("max_"+name, maxW); err != nil {
		return err
	}
	if minW.GreaterThan(maxW) {
		return fmt.Errorf("%w: min_%s (%s) > max_%s (%s)",
			ErrInvalidConstraints, name, minW.String(), name, maxW.String())
	}
	return nil
}

// ClientConstraints defines client-specific investment bounds, risk limits, and
// restricted instruments aligned with the clients/client_restricted_assets schema.
type ClientConstraints struct {
	MinEquityWeight      decimal.Decimal
	MaxEquityWeight      decimal.Decimal
	MinBondWeight        decimal.Decimal
	MaxBondWeight        decimal.Decimal
	MinGoldWeight        decimal.Decimal
	MaxGoldWeight        decimal.Decimal
	MinCashWeight        decimal.Decimal
	MaxSingleAssetWeight decimal.Decimal
	MaxDrawdownLimit     decimal.Decimal
	MaxAnnualVolatility  decimal.Decimal
	RestrictedAssets     map[domain.AssetID]string
}

// NewClientConstraints constructs explicit ClientConstraints matching the schema-level
// limits (MaxEquityWeight, MinCashWeight, MaxSingleAssetWeight, MaxDrawdownLimit,
// MaxAnnualVolatility, RestrictedAssets) with non-equity category ceilings initialized to 1.0.
func NewClientConstraints(
	maxEquityWeight decimal.Decimal,
	minCashWeight decimal.Decimal,
	maxSingleAssetWeight decimal.Decimal,
	maxDrawdownLimit decimal.Decimal,
	maxAnnualVolatility decimal.Decimal,
	restrictedAssets map[domain.AssetID]string,
) ClientConstraints {
	return ClientConstraints{
		MinEquityWeight:      zeroDecimal,
		MaxEquityWeight:      maxEquityWeight,
		MinBondWeight:        zeroDecimal,
		MaxBondWeight:        oneDecimal,
		MinGoldWeight:        zeroDecimal,
		MaxGoldWeight:        oneDecimal,
		MinCashWeight:        minCashWeight,
		MaxSingleAssetWeight: maxSingleAssetWeight,
		MaxDrawdownLimit:     maxDrawdownLimit,
		MaxAnnualVolatility:  maxAnnualVolatility,
		RestrictedAssets:     cloneRestrictedMap(restrictedAssets),
	}
}

func cloneRestrictedMap(src map[domain.AssetID]string) map[domain.AssetID]string {
	out := make(map[domain.AssetID]string, len(src))
	for id, reason := range src {
		out[id] = reason
	}
	return out
}

// Clone returns an independent deep copy of ClientConstraints.
func (c ClientConstraints) Clone() ClientConstraints {
	cp := c
	cp.RestrictedAssets = cloneRestrictedMap(c.RestrictedAssets)
	return cp
}

// IsAssetRestricted reports whether id is explicitly restricted by client mandate or
// exceeds the risk tier ceiling of profile.
func (c ClientConstraints) IsAssetRestricted(id domain.AssetID, profile domain.RiskProfile) (bool, string, error) {
	if id == domain.AssetCashINR {
		return false, "", nil
	}
	asset, ok := domain.LookupAsset(id)
	if !ok {
		return false, "", fmt.Errorf("%w: asset %q is not registered in DefaultUniverse", ErrInvalidConstraints, id)
	}
	if reason, restricted := c.RestrictedAssets[id]; restricted {
		if strings.TrimSpace(reason) == "" {
			reason = "explicitly restricted by client mandate"
		}
		return true, reason, nil
	}
	maxTier, err := profile.MaxAllowedRiskTier()
	if err != nil {
		return false, "", fmt.Errorf("%w: %v", ErrInvalidConstraints, err)
	}
	if asset.RiskTier > maxTier {
		return true, fmt.Sprintf("risk tier %d exceeds %s max tier %d", asset.RiskTier, profile, maxTier), nil
	}
	return false, "", nil
}

// Validate checks all constraint bounds, scale limits, min<=max ordering, and
// fixed-universe membership of RestrictedAssets.
func (c ClientConstraints) Validate() error {
	if err := validateCategoryRange("equity_weight", c.MinEquityWeight, c.MaxEquityWeight); err != nil {
		return err
	}
	if err := validateCategoryRange("bond_weight", c.MinBondWeight, c.MaxBondWeight); err != nil {
		return err
	}
	if err := validateCategoryRange("gold_weight", c.MinGoldWeight, c.MaxGoldWeight); err != nil {
		return err
	}
	if err := validateWeightBound("min_cash_weight", c.MinCashWeight); err != nil {
		return err
	}
	if err := validateWeightBound("max_single_asset_weight", c.MaxSingleAssetWeight); err != nil {
		return err
	}
	if !c.MaxSingleAssetWeight.IsPositive() {
		return fmt.Errorf("%w: max_single_asset_weight must be strictly positive, got %s",
			ErrInvalidConstraints, c.MaxSingleAssetWeight.String())
	}
	if err := validateMetricBound("max_drawdown_limit", c.MaxDrawdownLimit, true); err != nil {
		return err
	}
	if err := validateMetricBound("max_annual_volatility", c.MaxAnnualVolatility, false); err != nil {
		return err
	}

	minSum := c.MinEquityWeight.Add(c.MinBondWeight).Add(c.MinGoldWeight).Add(c.MinCashWeight)
	if minSum.GreaterThan(oneDecimal.Add(weightSumTol)) {
		return fmt.Errorf("%w: sum of category minimums %s exceeds 1 + %s",
			ErrInvalidConstraints, minSum.String(), weightSumTol.String())
	}

	for id := range c.RestrictedAssets {
		if strings.TrimSpace(string(id)) == "" {
			return fmt.Errorf("%w: restricted asset ID must not be empty", ErrInvalidConstraints)
		}
		if id == domain.AssetCashINR {
			return fmt.Errorf("%w: cannot restrict non-tradable cash asset %s", ErrInvalidConstraints, domain.AssetCashINR)
		}
		if !domain.IsRegisteredAsset(id) {
			return fmt.Errorf("%w: restricted asset %q is not registered in DefaultUniverse", ErrInvalidConstraints, id)
		}
	}
	return nil
}

// RebalancePolicy configures deterministic drift thresholds, transaction cost modeling,
// micro-trade cost-efficiency guards, and per-tick turnover caps.
type RebalancePolicy struct {
	// DriftThreshold is the half-width tolerance band in [0, 1] at ScaleWeight (6dp).
	// When > 0, rebalancing triggers when MaxAbsDrift > DriftThreshold.
	// When == 0, rebalancing triggers whenever MaxAbsDrift > 0 (periodic/every-tick mode).
	DriftThreshold decimal.Decimal

	// FeeSchedule specifies deterministic bps + minimum monetary fee per trade.
	FeeSchedule domain.FeeSchedule

	// MinTradeNotional skips micro-trades whose rounded GrossNotional < MinTradeNotional.
	MinTradeNotional domain.Money

	// MaxFeeToNotionalRatio skips cost-inefficient micro-trades where Fee / GrossNotional
	// exceeds this ratio (in [0, 1); 0 disables the ratio guard while still requiring Fee < GrossNotional).
	MaxFeeToNotionalRatio decimal.Decimal

	// MaxTurnoverRatio caps total gross notional traded per tick (Sells + Buys) as a multiple
	// of ExactNAV in (0, 2] at ScaleWeight (e.g., 2.000000 permits full portfolio rotation).
	MaxTurnoverRatio decimal.Decimal
}

// DefaultRebalancePolicy returns the baseline quantitative rebalancing configuration:
// 3% drift band, 10 bps / 10.00 INR min fee, 100.00 INR minimum trade notional,
// 2% max fee-to-notional ratio, and 2.0x max single-tick rotation.
func DefaultRebalancePolicy() RebalancePolicy {
	return RebalancePolicy{
		DriftThreshold: defaultDriftBand,
		FeeSchedule: domain.FeeSchedule{
			RateBps:    defaultFeeRateBps,
			MinimumFee: domain.NewINR(defaultMinFeeAmt),
		},
		MinTradeNotional:      domain.NewINR(defaultMinTrade),
		MaxFeeToNotionalRatio: defaultMaxFeeRat,
		MaxTurnoverRatio:      defaultMaxTurn,
	}
}

// Validate checks all RebalancePolicy fields, currency alignment, and decimal precision.
func (rp RebalancePolicy) Validate(baseCurrency domain.Currency) error {
	if err := baseCurrency.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRebalancePolicy, err)
	}
	if rp.DriftThreshold.IsNegative() || rp.DriftThreshold.GreaterThan(oneDecimal) {
		return fmt.Errorf("%w: DriftThreshold must be in [0, 1], got %s",
			ErrInvalidRebalancePolicy, rp.DriftThreshold.String())
	}
	if !hasMaxScale(rp.DriftThreshold, domain.ScaleWeight) {
		return fmt.Errorf("%w: DriftThreshold exceeds %d decimal places: %s",
			ErrInvalidRebalancePolicy, domain.ScaleWeight, rp.DriftThreshold.String())
	}
	if err := rp.FeeSchedule.Validate(); err != nil {
		return fmt.Errorf("%w: fee schedule: %v", ErrInvalidRebalancePolicy, err)
	}
	if err := baseCurrency.EnsureSameCurrency(rp.FeeSchedule.MinimumFee.Currency); err != nil {
		return fmt.Errorf("%w: fee schedule currency: %v", ErrInvalidRebalancePolicy, err)
	}
	if err := rp.MinTradeNotional.ValidateNonNegative(); err != nil {
		return fmt.Errorf("%w: MinTradeNotional: %v", ErrInvalidRebalancePolicy, err)
	}
	if err := baseCurrency.EnsureSameCurrency(rp.MinTradeNotional.Currency); err != nil {
		return fmt.Errorf("%w: MinTradeNotional currency: %v", ErrInvalidRebalancePolicy, err)
	}
	if !hasMaxScale(rp.MinTradeNotional.Amount, domain.ScaleMoney) {
		return fmt.Errorf("%w: MinTradeNotional exceeds %d decimal places: %s",
			ErrInvalidRebalancePolicy, domain.ScaleMoney, rp.MinTradeNotional.Amount.String())
	}
	if rp.MaxFeeToNotionalRatio.IsNegative() || !rp.MaxFeeToNotionalRatio.LessThan(oneDecimal) {
		return fmt.Errorf("%w: MaxFeeToNotionalRatio must be in [0, 1), got %s",
			ErrInvalidRebalancePolicy, rp.MaxFeeToNotionalRatio.String())
	}
	if !hasMaxScale(rp.MaxFeeToNotionalRatio, domain.ScaleWeight) {
		return fmt.Errorf("%w: MaxFeeToNotionalRatio exceeds %d decimal places: %s",
			ErrInvalidRebalancePolicy, domain.ScaleWeight, rp.MaxFeeToNotionalRatio.String())
	}
	if !rp.MaxTurnoverRatio.IsPositive() || rp.MaxTurnoverRatio.GreaterThan(twoDecimal) {
		return fmt.Errorf("%w: MaxTurnoverRatio must be in (0, 2], got %s",
			ErrInvalidRebalancePolicy, rp.MaxTurnoverRatio.String())
	}
	if !hasMaxScale(rp.MaxTurnoverRatio, domain.ScaleWeight) {
		return fmt.Errorf("%w: MaxTurnoverRatio exceeds %d decimal places: %s",
			ErrInvalidRebalancePolicy, domain.ScaleWeight, rp.MaxTurnoverRatio.String())
	}
	return nil
}

// ClientPortfolioConfig bundles a client's profile, portfolio identity, investment
// constraints, target weights, and rebalancing policy.
type ClientPortfolioConfig struct {
	Client            domain.Client
	PortfolioID       string
	Constraints       ClientConstraints
	TargetAllocations domain.AllocationWeights
	RebalancePolicy   RebalancePolicy
}

func cloneAllocationWeights(w domain.AllocationWeights) domain.AllocationWeights {
	out := make(domain.AllocationWeights, len(w))
	for id, weight := range w {
		out[id] = weight
	}
	return out
}

// Clone returns an independent deep copy of ClientPortfolioConfig.
func (cfg ClientPortfolioConfig) Clone() ClientPortfolioConfig {
	return ClientPortfolioConfig{
		Client:            cfg.Client,
		PortfolioID:       cfg.PortfolioID,
		Constraints:       cfg.Constraints.Clone(),
		TargetAllocations: cloneAllocationWeights(cfg.TargetAllocations),
		RebalancePolicy:   cfg.RebalancePolicy,
	}
}

// Validate enforces structural, domain, policy, and target-suitability invariants
// across the complete ClientPortfolioConfig.
func (cfg ClientPortfolioConfig) Validate() error {
	if err := cfg.Client.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPortfolioConfig, err)
	}
	if strings.TrimSpace(cfg.PortfolioID) == "" {
		return fmt.Errorf("%w: portfolio ID must not be empty", ErrInvalidPortfolioConfig)
	}
	if err := cfg.Constraints.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPortfolioConfig, err)
	}
	if err := cfg.TargetAllocations.Validate(); err != nil {
		return fmt.Errorf("%w: target allocations: %w", ErrInvalidPortfolioConfig, err)
	}
	if err := cfg.RebalancePolicy.Validate(cfg.Client.BaseCurrency); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPortfolioConfig, err)
	}
	return validateTargetSuitability(cfg.Client, cfg.Constraints, cfg.TargetAllocations)
}

func validateTargetSuitability(
	client domain.Client,
	constraints ClientConstraints,
	targets domain.AllocationWeights,
) error {
	catalog := domain.DefaultUniverseMap()
	nonCashTargets := make(map[domain.AssetID]decimal.Decimal, len(targets))
	cashTarget := zeroDecimal

	// Check deterministic sorted keys for reproducible error messages.
	ids := make([]domain.AssetID, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	for _, id := range ids {
		w := targets[id]
		if !hasMaxScale(w, domain.ScaleWeight) {
			return fmt.Errorf("%w: target weight for %s exceeds %d decimal places: %s",
				ErrInvalidPortfolioConfig, id, domain.ScaleWeight, w.String())
		}
		if id == domain.AssetCashINR {
			cashTarget = w
			continue
		}
		if w.IsPositive() {
			restricted, reason, err := constraints.IsAssetRestricted(id, client.RiskProfile)
			if err != nil {
				return err
			}
			if restricted {
				return fmt.Errorf("%w: client %s allocates target %s to restricted/unsuitable asset %s (%s)",
					ErrSuitabilityViolation, client.ID, w.String(), id, reason)
			}
			if w.GreaterThan(constraints.MaxSingleAssetWeight) {
				return fmt.Errorf("%w: client %s target weight for %s (%s) exceeds max_single_asset_weight (%s)",
					ErrSuitabilityViolation, client.ID, id, w.String(), constraints.MaxSingleAssetWeight.String())
			}
		}
		nonCashTargets[id] = w
	}

	catWeights, err := domain.CalculateCategoryWeights(nonCashTargets, cashTarget, catalog)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPortfolioConfig, err)
	}

	if eq := catWeights[domain.CategoryEquity]; eq.LessThan(constraints.MinEquityWeight) || eq.GreaterThan(constraints.MaxEquityWeight) {
		return fmt.Errorf("%w: client %s target EQUITY weight %s outside [%s, %s]",
			ErrSuitabilityViolation, client.ID, eq.String(),
			constraints.MinEquityWeight.String(), constraints.MaxEquityWeight.String())
	}
	if bd := catWeights[domain.CategoryBond]; bd.LessThan(constraints.MinBondWeight) || bd.GreaterThan(constraints.MaxBondWeight) {
		return fmt.Errorf("%w: client %s target BOND weight %s outside [%s, %s]",
			ErrSuitabilityViolation, client.ID, bd.String(),
			constraints.MinBondWeight.String(), constraints.MaxBondWeight.String())
	}
	if gd := catWeights[domain.CategoryGold]; gd.LessThan(constraints.MinGoldWeight) || gd.GreaterThan(constraints.MaxGoldWeight) {
		return fmt.Errorf("%w: client %s target GOLD weight %s outside [%s, %s]",
			ErrSuitabilityViolation, client.ID, gd.String(),
			constraints.MinGoldWeight.String(), constraints.MaxGoldWeight.String())
	}
	if cashTarget.LessThan(constraints.MinCashWeight) {
		return fmt.Errorf("%w: client %s target CASH weight %s below min_cash_weight %s",
			ErrSuitabilityViolation, client.ID, cashTarget.String(), constraints.MinCashWeight.String())
	}
	return nil
}
