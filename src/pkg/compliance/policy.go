package compliance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

var (
	// ErrInvalidPolicy indicates a malformed or out-of-bounds compliance Policy.
	ErrInvalidPolicy = errors.New("compliance: invalid policy")

	zeroDecimal  = decimal.Zero
	oneDecimal   = decimal.NewFromInt(1)
	twoDecimal   = decimal.NewFromInt(2)
	weightSumTol = decimal.New(1, -4) // 0.0001 (1 bps, ADR-012 / ADR-014 R-02)
)

func hasMaxScale(d decimal.Decimal, scale int32) bool {
	return d.Equal(d.RoundBank(scale))
}

// Policy defines the client-specific, versioned constraint and suitability policy
// independently enforced by the Compliance Engine.
type Policy struct {
	PolicyID              string
	Version               int64
	Active                bool
	EffectiveTick         int
	ExpiresAtTick         int // < 0 means no expiry tick; >= 0 rejects when snap.Tick() > ExpiresAtTick
	ClientID              string
	RiskProfile           domain.RiskProfile
	BaseCurrency          domain.Currency
	MinEquityWeight       decimal.Decimal
	MaxEquityWeight       decimal.Decimal
	MinBondWeight         decimal.Decimal
	MaxBondWeight         decimal.Decimal
	MinGoldWeight         decimal.Decimal
	MaxGoldWeight         decimal.Decimal
	MinCashWeight         decimal.Decimal
	MaxSingleAssetWeight  decimal.Decimal
	MaxDrawdownLimit      decimal.Decimal
	MaxAnnualVolatility   decimal.Decimal
	MaxOrderNotionalRatio decimal.Decimal // Max single order GrossNotional / PreTradeExactNAV in (0, 1]
	MaxTickTurnoverRatio  decimal.Decimal // Max cumulative tick GrossNotional / PreTradeExactNAV in (0, 2]
	FeeSchedule           domain.FeeSchedule
	RestrictedAssets      map[domain.AssetID]string
}

// NewPolicy constructs a versioned Policy with full category bounds initialized to [0, 1]
// for bonds/gold and order/turnover caps initialized to 1.0x / 2.0x NAV.
func NewPolicy(
	policyID string,
	version int64,
	client domain.Client,
	maxEquityWeight decimal.Decimal,
	minCashWeight decimal.Decimal,
	maxSingleAssetWeight decimal.Decimal,
	maxDrawdownLimit decimal.Decimal,
	maxAnnualVolatility decimal.Decimal,
	feeSchedule domain.FeeSchedule,
	restrictedAssets map[domain.AssetID]string,
) Policy {
	return Policy{
		PolicyID:              policyID,
		Version:               version,
		Active:                true,
		EffectiveTick:         0,
		ExpiresAtTick:         -1,
		ClientID:              client.ID,
		RiskProfile:           client.RiskProfile,
		BaseCurrency:          client.BaseCurrency,
		MinEquityWeight:       zeroDecimal,
		MaxEquityWeight:       maxEquityWeight,
		MinBondWeight:         zeroDecimal,
		MaxBondWeight:         oneDecimal,
		MinGoldWeight:         zeroDecimal,
		MaxGoldWeight:         oneDecimal,
		MinCashWeight:         minCashWeight,
		MaxSingleAssetWeight:  maxSingleAssetWeight,
		MaxDrawdownLimit:      maxDrawdownLimit,
		MaxAnnualVolatility:   maxAnnualVolatility,
		MaxOrderNotionalRatio: oneDecimal,
		MaxTickTurnoverRatio:  twoDecimal,
		FeeSchedule:           feeSchedule,
		RestrictedAssets:      cloneStringAssetMap(restrictedAssets),
	}
}

func cloneStringAssetMap(src map[domain.AssetID]string) map[domain.AssetID]string {
	out := make(map[domain.AssetID]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// Clone returns an independent deep copy of Policy.
func (p Policy) Clone() Policy {
	cp := p
	cp.RestrictedAssets = cloneStringAssetMap(p.RestrictedAssets)
	return cp
}

func validateWeightField(name string, w decimal.Decimal) error {
	if w.IsNegative() || w.GreaterThan(oneDecimal) {
		return fmt.Errorf("%w: %s must be in [0, 1], got %s", ErrInvalidPolicy, name, w.String())
	}
	if !hasMaxScale(w, domain.ScaleWeight) {
		return fmt.Errorf("%w: %s exceeds %d decimal places: %s", ErrInvalidPolicy, name, domain.ScaleWeight, w.String())
	}
	return nil
}

func validateWeightPair(name string, minW, maxW decimal.Decimal) error {
	if err := validateWeightField("min_"+name, minW); err != nil {
		return err
	}
	if err := validateWeightField("max_"+name, maxW); err != nil {
		return err
	}
	if minW.GreaterThan(maxW) {
		return fmt.Errorf("%w: min_%s (%s) > max_%s (%s)",
			ErrInvalidPolicy, name, minW.String(), name, maxW.String())
	}
	return nil
}

// Validate checks structural, numeric, scale, currency, and fixed-universe invariants on p.
func (p Policy) Validate() error {
	if strings.TrimSpace(p.PolicyID) == "" {
		return fmt.Errorf("%w: PolicyID must not be empty", ErrInvalidPolicy)
	}
	if p.Version <= 0 {
		return fmt.Errorf("%w: Version must be >= 1, got %d", ErrInvalidPolicy, p.Version)
	}
	if p.EffectiveTick < 0 {
		return fmt.Errorf("%w: EffectiveTick must be non-negative, got %d", ErrInvalidPolicy, p.EffectiveTick)
	}
	if p.ExpiresAtTick >= 0 && p.ExpiresAtTick < p.EffectiveTick {
		return fmt.Errorf("%w: ExpiresAtTick (%d) < EffectiveTick (%d)", ErrInvalidPolicy, p.ExpiresAtTick, p.EffectiveTick)
	}
	if strings.TrimSpace(p.ClientID) == "" {
		return fmt.Errorf("%w: ClientID must not be empty", ErrInvalidPolicy)
	}
	if err := p.RiskProfile.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	if err := p.BaseCurrency.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	if err := validateWeightPair("equity_weight", p.MinEquityWeight, p.MaxEquityWeight); err != nil {
		return err
	}
	if err := validateWeightPair("bond_weight", p.MinBondWeight, p.MaxBondWeight); err != nil {
		return err
	}
	if err := validateWeightPair("gold_weight", p.MinGoldWeight, p.MaxGoldWeight); err != nil {
		return err
	}
	if err := validateWeightField("min_cash_weight", p.MinCashWeight); err != nil {
		return err
	}
	if err := validateWeightField("max_single_asset_weight", p.MaxSingleAssetWeight); err != nil {
		return err
	}
	if !p.MaxSingleAssetWeight.IsPositive() {
		return fmt.Errorf("%w: max_single_asset_weight must be positive, got %s", ErrInvalidPolicy, p.MaxSingleAssetWeight.String())
	}

	if !p.MaxDrawdownLimit.IsPositive() || p.MaxDrawdownLimit.GreaterThan(oneDecimal) || !hasMaxScale(p.MaxDrawdownLimit, domain.ScaleMetric) {
		return fmt.Errorf("%w: max_drawdown_limit invalid: %s", ErrInvalidPolicy, p.MaxDrawdownLimit.String())
	}
	if !p.MaxAnnualVolatility.IsPositive() || !hasMaxScale(p.MaxAnnualVolatility, domain.ScaleMetric) {
		return fmt.Errorf("%w: max_annual_volatility invalid: %s", ErrInvalidPolicy, p.MaxAnnualVolatility.String())
	}

	if !p.MaxOrderNotionalRatio.IsPositive() || p.MaxOrderNotionalRatio.GreaterThan(oneDecimal) || !hasMaxScale(p.MaxOrderNotionalRatio, domain.ScaleWeight) {
		return fmt.Errorf("%w: MaxOrderNotionalRatio must be in (0, 1] at %ddp, got %s",
			ErrInvalidPolicy, domain.ScaleWeight, p.MaxOrderNotionalRatio.String())
	}
	if !p.MaxTickTurnoverRatio.IsPositive() || p.MaxTickTurnoverRatio.GreaterThan(twoDecimal) || !hasMaxScale(p.MaxTickTurnoverRatio, domain.ScaleWeight) {
		return fmt.Errorf("%w: MaxTickTurnoverRatio must be in (0, 2] at %ddp, got %s",
			ErrInvalidPolicy, domain.ScaleWeight, p.MaxTickTurnoverRatio.String())
	}

	minSum := p.MinEquityWeight.Add(p.MinBondWeight).Add(p.MinGoldWeight).Add(p.MinCashWeight)
	if minSum.GreaterThan(oneDecimal.Add(weightSumTol)) {
		return fmt.Errorf("%w: sum of category minimums %s exceeds 1 + %s", ErrInvalidPolicy, minSum.String(), weightSumTol.String())
	}

	if err := p.FeeSchedule.Validate(); err != nil {
		return fmt.Errorf("%w: fee schedule: %v", ErrInvalidPolicy, err)
	}
	if err := p.BaseCurrency.EnsureSameCurrency(p.FeeSchedule.MinimumFee.Currency); err != nil {
		return fmt.Errorf("%w: fee schedule currency: %v", ErrInvalidPolicy, err)
	}

	for id := range p.RestrictedAssets {
		if strings.TrimSpace(string(id)) == "" {
			return fmt.Errorf("%w: restricted asset ID must not be empty", ErrInvalidPolicy)
		}
		if id == domain.AssetCashINR {
			return fmt.Errorf("%w: cannot restrict non-tradable %s", ErrInvalidPolicy, domain.AssetCashINR)
		}
		if !domain.IsRegisteredAsset(id) {
			return fmt.Errorf("%w: restricted asset %q is not registered in DefaultUniverse", ErrInvalidPolicy, id)
		}
	}
	return nil
}

// IsEffectiveAt checks whether policy is active and valid at tick.
func (p Policy) IsEffectiveAt(tick int) error {
	if !p.Active {
		return fmt.Errorf("%w: policy %s v%d is inactive", ErrInvalidPolicy, p.PolicyID, p.Version)
	}
	if tick < p.EffectiveTick {
		return fmt.Errorf("%w: policy %s v%d not yet effective at tick %d (effectiveTick=%d)",
			ErrInvalidPolicy, p.PolicyID, p.Version, tick, p.EffectiveTick)
	}
	if p.ExpiresAtTick >= 0 && tick > p.ExpiresAtTick {
		return fmt.Errorf("%w: policy %s v%d expired after tick %d (tick=%d)",
			ErrInvalidPolicy, p.PolicyID, p.Version, p.ExpiresAtTick, tick)
	}
	return nil
}

// IsAssetProhibited reports whether id is barred for the client by explicit restriction
// or RiskProfile.MaxAllowedRiskTier().
func (p Policy) IsAssetProhibited(id domain.AssetID) (bool, string, error) {
	if id == domain.AssetCashINR {
		return false, "", nil
	}
	asset, ok := domain.LookupAsset(id)
	if !ok {
		return false, "", fmt.Errorf("%w: unregistered asset %q", ErrInvalidPolicy, id)
	}
	if reason, ok := p.RestrictedAssets[id]; ok {
		if strings.TrimSpace(reason) == "" {
			reason = "restricted by client mandate"
		}
		return true, reason, nil
	}
	maxTier, err := p.RiskProfile.MaxAllowedRiskTier()
	if err != nil {
		return false, "", fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	if asset.RiskTier > maxTier {
		return true, fmt.Sprintf("asset risk tier %d exceeds %s max tier %d", asset.RiskTier, p.RiskProfile, maxTier), nil
	}
	return false, "", nil
}

// ComputePolicyHash computes a canonical SHA-256 hex digest over all normative Policy fields.
func ComputePolicyHash(p Policy) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	restrictedKeys := make([]string, 0, len(p.RestrictedAssets))
	for id := range p.RestrictedAssets {
		restrictedKeys = append(restrictedKeys, string(id))
	}
	sort.Strings(restrictedKeys)

	var b strings.Builder
	fmt.Fprintf(&b, "pol_v1|%s|%d|%t|%d|%d|%s|%s|%s|",
		p.PolicyID, p.Version, p.Active, p.EffectiveTick, p.ExpiresAtTick,
		p.ClientID, p.RiskProfile, p.BaseCurrency)
	fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|",
		p.MinEquityWeight.StringFixed(domain.ScaleWeight),
		p.MaxEquityWeight.StringFixed(domain.ScaleWeight),
		p.MinBondWeight.StringFixed(domain.ScaleWeight),
		p.MaxBondWeight.StringFixed(domain.ScaleWeight),
		p.MinGoldWeight.StringFixed(domain.ScaleWeight),
		p.MaxGoldWeight.StringFixed(domain.ScaleWeight),
		p.MinCashWeight.StringFixed(domain.ScaleWeight),
		p.MaxSingleAssetWeight.StringFixed(domain.ScaleWeight),
		p.MaxDrawdownLimit.StringFixed(domain.ScaleMetric),
		p.MaxAnnualVolatility.StringFixed(domain.ScaleMetric),
		p.MaxOrderNotionalRatio.StringFixed(domain.ScaleWeight),
		p.MaxTickTurnoverRatio.StringFixed(domain.ScaleWeight),
		p.FeeSchedule.RateBps.String(),
		p.FeeSchedule.MinimumFee.Amount.StringFixed(domain.ScaleMoney),
	)
	for _, k := range restrictedKeys {
		fmt.Fprintf(&b, "%s=%s;", k, p.RestrictedAssets[domain.AssetID(k)])
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}

// ComputeClientStateHash computes a deterministic SHA-256 hex digest binding
// ClientID, BaseCurrency, settled Cash, AccountVersion, and canonical ordered Positions.
func ComputeClientStateHash(p domain.Portfolio) (string, error) {
	if err := p.Validate(); err != nil {
		return "", fmt.Errorf("state hash invalid portfolio: %w", err)
	}
	if !hasMaxScale(p.Cash.Amount, domain.ScaleMoney) {
		return "", fmt.Errorf("state hash cash %s exceeds %d decimal places", p.Cash.Amount.String(), domain.ScaleMoney)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "state_v1|%s|%s|%s|%d|",
		p.ClientID, p.BaseCurrency, p.Cash.Amount.StringFixed(domain.ScaleMoney), p.AccountVersion)

	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		pos, ok := p.Positions[asset.ID]
		if !ok || pos.Quantity.IsZero() {
			continue
		}
		if !hasMaxScale(pos.Quantity, domain.ScaleQuantity) {
			return "", fmt.Errorf("state hash position %s quantity %s exceeds %d decimal places",
				asset.ID, pos.Quantity.String(), domain.ScaleQuantity)
		}
		fmt.Fprintf(&b, "%s:%s;", asset.ID, pos.Quantity.StringFixed(domain.ScaleQuantity))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}
