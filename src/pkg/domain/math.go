package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

var (
	// ErrZeroPortfolioValue indicates division by zero when computing weights on an empty/zero portfolio.
	ErrZeroPortfolioValue = errors.New("portfolio total value is zero")
	// ErrZeroPreviousValue indicates division by zero when computing simple return from a zero base value.
	ErrZeroPreviousValue = errors.New("previous portfolio value must be positive")
	// ErrInsufficientObservations indicates too few return/value points to compute a statistical metric.
	ErrInsufficientObservations = errors.New("insufficient observations")
	// ErrMissingMarketPrice indicates a held position has no matching price in the market snapshot.
	ErrMissingMarketPrice = errors.New("missing market price for held asset")
	// ErrZeroSettlementNotional indicates a positive trade whose rounded settlement notional equals zero.
	ErrZeroSettlementNotional = errors.New("trade settlement notional rounds to zero")
)

// CalculatePositionValueExact computes the unrounded mark-to-market monetary value of a single position.
//
// Formula: V_i,exact = q_i * p_i
// Input units: pos.Quantity in asset units; price.Price in Currency per 1.0 unit
// Output units: unrounded Money in price.Price.Currency
// Rounding policy: none (retains full intermediate precision for canonical NAV aggregation)
// Invalid-input behavior: returns error if pos invalid, price invalid, or AssetIDs mismatch
// Worked example: 0.005 units * 1.00 INR = 0.005 INR (exact).
func CalculatePositionValueExact(pos Position, price MarketPrice) (Money, error) {
	if err := pos.Validate(); err != nil {
		return Money{}, err
	}
	if err := price.Validate(); err != nil {
		return Money{}, err
	}
	if pos.AssetID != price.AssetID {
		return Money{}, fmt.Errorf("position asset %s does not match market price asset %s", pos.AssetID, price.AssetID)
	}
	return Money{
		Amount:   pos.Quantity.Mul(price.Price.Amount),
		Currency: price.Price.Currency,
	}, nil
}

// CalculatePositionValue computes the display/settlement mark-to-market monetary value of a single position.
//
// Canonical NAV Convention (M-01):
// Individually rounded position values are display or single-position settlement representations,
// NOT the source of truth for NAV reconciliation. Because each position can round by up to
// +/- 0.005 INR, the sum of individually rounded position values plus cash can differ from
// canonical CalculatePortfolioValue (which sums exact unrounded position values and rounds once).
//
// Formula: V_i,display = round(q_i * p_i)
// Input units: pos.Quantity in asset units; price.Price in Currency per 1.0 unit
// Output units: Money in price.Price.Currency, rounded to ScaleMoney (2 decimal places)
// Rounding policy: exact product from CalculatePositionValueExact rounded with RoundHalfToEven to ScaleMoney
// Invalid-input behavior: identical to CalculatePositionValueExact
// Worked example: 12.5 units * 100.25 INR = 1253.125 -> 1253.12 INR (RoundHalfToEven).
func CalculatePositionValue(pos Position, price MarketPrice) (Money, error) {
	exact, err := CalculatePositionValueExact(pos, price)
	if err != nil {
		return Money{}, err
	}
	return exact.Round(), nil
}

// CalculatePortfolioValue computes the canonical mark-to-market Net Asset Value (NAV) of a portfolio.
//
// Canonical NAV Convention (M-01):
// Retains full decimal precision for every position valuation (q_i * p_i), sums unrounded
// position values with settled cash, and rounds NAV once at the ScaleMoney boundary.
//
// Formula: V_t = round(Cash + sum_i (q_i * p_i))
// Input units: Portfolio.Cash in BaseCurrency; positions in asset units; prices in BaseCurrency/unit
// Output units: Money in Portfolio.BaseCurrency, rounded to ScaleMoney (2 decimal places)
// Rounding policy: sum exact position products + cash, round once with RoundHalfToEven to ScaleMoney
// Invalid-input behavior: returns error if portfolio invalid, any non-zero held position lacks a price,
// price map key mismatches MarketPrice.AssetID, or any price currency differs from Portfolio.BaseCurrency.
// Worked example: Cash 10.00 INR + 3 positions each worth 0.005 INR -> exact 10.015 -> canonical NAV 10.02 INR.
func CalculatePortfolioValue(p Portfolio, prices map[AssetID]MarketPrice) (Money, error) {
	if err := p.Validate(); err != nil {
		return Money{}, err
	}
	total := p.Cash.Amount
	for assetID, pos := range p.Positions {
		if pos.Quantity.IsZero() {
			continue
		}
		mp, ok := prices[assetID]
		if !ok {
			return Money{}, fmt.Errorf("%w: %s", ErrMissingMarketPrice, assetID)
		}
		if mp.AssetID != assetID {
			return Money{}, fmt.Errorf("price map key %s mismatches MarketPrice.AssetID %s", assetID, mp.AssetID)
		}
		if err := p.BaseCurrency.EnsureSameCurrency(mp.Price.Currency); err != nil {
			return Money{}, fmt.Errorf("asset %s: %w", assetID, err)
		}
		exactVal, err := CalculatePositionValueExact(pos, mp)
		if err != nil {
			return Money{}, err
		}
		total = total.Add(exactVal.Amount)
	}
	return Money{
		Amount:   RoundMoney(total),
		Currency: p.BaseCurrency,
	}, nil
}

// CalculateAllocationWeights computes per-asset weights and settled cash weight relative to total unrounded NAV.
//
// Formula:
//
//	w_i = (q_i * p_i) / V_t,exact
//	w_cash = Cash / V_t,exact
//
// Weight-Sum Convention (L-06):
// Each weight is rounded independently to ScaleWeight (6 decimal places, RoundHalfToEven).
// Therefore w_cash + sum(w_i) equals 1 within weightSumTol (0.0001 = 1 bps), e.g., three equal
// 1/3 positions round to 0.333333 each and sum to 0.999999 without distorting individual weights.
//
// Input units: Portfolio cash/positions and MarketPrices in Portfolio.BaseCurrency
// Output units: dimensionless fractions in [0, 1] rounded to ScaleWeight (6 decimal places);
// returns (assetWeights, cashWeight, nil).
// Rounding policy: intermediate division at IntermediateDivisionPrecision (16), RoundHalfToEven to ScaleWeight.
// Invalid-input behavior: returns ErrZeroPortfolioValue if V_t,exact <= 0, or missing-price/currency errors.
// Worked example: Cash 20000 INR, EQ_BROAD 50000 INR, BOND_GOV_SHORT 30000 INR (NAV 100000 INR) ->
// w(EQ_BROAD)=0.500000, w(BOND_GOV_SHORT)=0.300000, cashWeight=0.200000.
func CalculateAllocationWeights(p Portfolio, prices map[AssetID]MarketPrice) (map[AssetID]decimal.Decimal, decimal.Decimal, error) {
	if err := p.Validate(); err != nil {
		return nil, decimal.Zero, err
	}
	totalRaw := p.Cash.Amount
	posValues := make(map[AssetID]decimal.Decimal, len(p.Positions))

	for assetID, pos := range p.Positions {
		if pos.Quantity.IsZero() {
			posValues[assetID] = decimal.Zero
			continue
		}
		mp, ok := prices[assetID]
		if !ok {
			return nil, decimal.Zero, fmt.Errorf("%w: %s", ErrMissingMarketPrice, assetID)
		}
		if mp.AssetID != assetID {
			return nil, decimal.Zero, fmt.Errorf("price map key %s mismatches MarketPrice.AssetID %s", assetID, mp.AssetID)
		}
		if err := p.BaseCurrency.EnsureSameCurrency(mp.Price.Currency); err != nil {
			return nil, decimal.Zero, fmt.Errorf("asset %s: %w", assetID, err)
		}
		exactVal, err := CalculatePositionValueExact(pos, mp)
		if err != nil {
			return nil, decimal.Zero, err
		}
		posValues[assetID] = exactVal.Amount
		totalRaw = totalRaw.Add(exactVal.Amount)
	}

	if !totalRaw.IsPositive() {
		return nil, decimal.Zero, ErrZeroPortfolioValue
	}

	weights := make(map[AssetID]decimal.Decimal, len(posValues))
	for assetID, val := range posValues {
		w := val.DivRound(totalRaw, IntermediateDivisionPrecision)
		weights[assetID] = RoundWeight(w)
	}
	cashWeight := RoundWeight(p.Cash.Amount.DivRound(totalRaw, IntermediateDivisionPrecision))
	return weights, cashWeight, nil
}

// CombineWeightsWithCash merges tradable asset weights and explicit cashWeight into a complete
// AllocationWeights map using AssetCashINR for settled cash.
//
// Formula: out[id] = assetWeights[id], out[CASH_INR] = cashWeight
// Input units: dimensionless weights in [0, 1] summing to 1 within weightSumTol (0.0001)
// Output units: validated AllocationWeights map rounded to ScaleWeight (6 decimal places)
// Rounding policy: RoundHalfToEven to ScaleWeight
// Invalid-input behavior: rejects weights outside [0, 1], AssetCashINR inside assetWeights,
// or weight totals outside [1 - 0.0001, 1 + 0.0001].
// Worked example: ({EQ_BROAD: 0.60}, 0.40) -> {EQ_BROAD: 0.60, CASH_INR: 0.40}.
func CombineWeightsWithCash(assetWeights map[AssetID]decimal.Decimal, cashWeight decimal.Decimal) (AllocationWeights, error) {
	if cashWeight.IsNegative() || cashWeight.GreaterThan(oneDecimal) {
		return nil, fmt.Errorf("cash weight must be in [0, 1], got %s", cashWeight.String())
	}
	combined := make(AllocationWeights, len(assetWeights)+1)
	for assetID, w := range assetWeights {
		if strings.TrimSpace(string(assetID)) == "" {
			return nil, errors.New("asset ID must not be empty")
		}
		if assetID == AssetCashINR {
			return nil, fmt.Errorf("cash asset %s must be passed via cashWeight, not assetWeights", AssetCashINR)
		}
		if w.IsNegative() || w.GreaterThan(oneDecimal) {
			return nil, fmt.Errorf("weight for %s must be in [0, 1], got %s", assetID, w.String())
		}
		combined[assetID] = RoundWeight(w)
	}
	combined[AssetCashINR] = RoundWeight(cashWeight)
	if err := combined.Validate(); err != nil {
		return nil, err
	}
	return combined, nil
}

// CalculateCategoryWeights aggregates per-asset weights and settled cash into AssetCategory weights.
//
// Tolerance-Boundary Note (R-02):
// Because complete allocations are validated to sum within 1 ± weightSumTol (0.0001),
// individual category weights lie in [0, 1 + weightSumTol] (i.e., up to 1.000100 when a
// single category holds an allocation summing to 1.0001), even though every individual asset
// weight is strictly bounded in [0, 1]. Downstream compliance rules requiring strict <= 1
// category ceilings must account for this documented 1-bps sum tolerance.
//
// Formula: w_category = sum_{i in category} w_i (+ cashWeight for CategoryCash)
// Input units: assetWeights (non-cash registered assets) and cashWeight in [0, 1] whose total
// equals 1 within weightSumTol (0.0001); catalog mapping AssetID -> Asset
// Output units: map[AssetCategory]decimal.Decimal in [0, 1 + weightSumTol] rounded to ScaleWeight (6 places)
// Rounding policy: sum inputs and round per category with RoundHalfToEven to ScaleWeight
// Invalid-input behavior: rejects empty allocations (len(assetWeights)==0 && cashWeight==0),
// any weight outside [0, 1], unregistered assets, AssetCashINR inside assetWeights (prevents
// cash double-counting), total weights outside [1 - 0.0001, 1 + 0.0001], missing or malformed
// catalog entries (asset.ID != assetID), or invalid categories.
// Worked example: EQ_BROAD=0.35, EQ_MIDCAP=0.15, BOND_GOV_SHORT=0.30, cashWeight=0.20 ->
// EQUITY=0.500000, BOND=0.300000, GOLD=0.000000, CASH=0.200000.
func CalculateCategoryWeights(
	assetWeights map[AssetID]decimal.Decimal,
	cashWeight decimal.Decimal,
	catalog map[AssetID]Asset,
) (map[AssetCategory]decimal.Decimal, error) {
	if len(assetWeights) == 0 && cashWeight.IsZero() {
		return nil, errors.New("category weights require non-empty allocation or positive cash weight")
	}
	if cashWeight.IsNegative() || cashWeight.GreaterThan(oneDecimal) {
		return nil, fmt.Errorf("cash weight must be in [0, 1], got %s", cashWeight.String())
	}

	totals := map[AssetCategory]decimal.Decimal{
		CategoryEquity: decimal.Zero,
		CategoryBond:   decimal.Zero,
		CategoryGold:   decimal.Zero,
		CategoryCash:   cashWeight,
	}
	totalWeight := cashWeight

	for assetID, w := range assetWeights {
		if assetID == AssetCashINR {
			return nil, fmt.Errorf("cash asset %s must be passed via cashWeight, not assetWeights, to prevent double-counting", AssetCashINR)
		}
		if !IsRegisteredAsset(assetID) {
			return nil, fmt.Errorf("asset %s is not registered in DefaultUniverse", assetID)
		}
		if w.IsNegative() || w.GreaterThan(oneDecimal) {
			return nil, fmt.Errorf("weight for %s must be in [0, 1], got %s", assetID, w.String())
		}
		asset, ok := catalog[assetID]
		if !ok {
			return nil, fmt.Errorf("asset %s not found in catalog", assetID)
		}
		if asset.ID != assetID {
			return nil, fmt.Errorf("catalog entry key %s does not match Asset.ID %s", assetID, asset.ID)
		}
		if err := asset.Category.Validate(); err != nil {
			return nil, fmt.Errorf("asset %s: %w", assetID, err)
		}
		totals[asset.Category] = totals[asset.Category].Add(w)
		totalWeight = totalWeight.Add(w)
	}

	if totalWeight.Sub(oneDecimal).Abs().GreaterThan(weightSumTol) {
		return nil, fmt.Errorf("total allocation weights must sum to 1 (within %s), got %s", weightSumTol.String(), totalWeight.String())
	}

	for cat, sum := range totals {
		totals[cat] = RoundWeight(sum)
	}
	return totals, nil
}

// CalculatePortfolioDrift computes per-asset signed/absolute drift and aggregate drift metrics
// comparing complete actual weights against target AllocationWeights.
//
// Formula:
//
//	signed_drift_i = w_actual,i - w_target,i
//	abs_drift_i = |w_actual,i - w_target,i|
//	MaxAbsDrift = max_i(abs_drift_i)
//	TotalAbsDrift = sum_i(abs_drift_i)
//
// Input units: complete dimensionless weight maps (actual and target), each weight in [0, 1]
// and each map summing to 1 within weightSumTol (0.0001)
// Output units: PortfolioDriftResult with weights/drifts rounded to ScaleWeight (6 places)
// Rounding policy: each drift component rounded with RoundHalfToEven to ScaleWeight
// Invalid-input behavior: rejects invalid target weights, empty actual weights, any actual weight
// outside [0, 1], empty asset IDs, or actual weight totals outside [1 - 0.0001, 1 + 0.0001].
// Worked example: Target {EQ_BROAD: 0.60, CASH_INR: 0.40}, Actual {EQ_BROAD: 0.65, CASH_INR: 0.35} ->
// EQ_BROAD SignedDrift=+0.050000, CASH_INR SignedDrift=-0.050000, MaxAbsDrift=0.050000, TotalAbsDrift=0.100000.
func CalculatePortfolioDrift(actual map[AssetID]decimal.Decimal, target AllocationWeights) (PortfolioDriftResult, error) {
	if err := target.Validate(); err != nil {
		return PortfolioDriftResult{}, fmt.Errorf("target %w", err)
	}
	if err := AllocationWeights(actual).Validate(); err != nil {
		return PortfolioDriftResult{}, fmt.Errorf("actual %w", err)
	}

	seen := make(map[AssetID]struct{}, len(target)+len(actual))
	for id := range target {
		seen[id] = struct{}{}
	}
	for id := range actual {
		seen[id] = struct{}{}
	}

	byAsset := make(map[AssetID]AssetDrift, len(seen))
	maxAbs := decimal.Zero
	totalAbs := decimal.Zero

	for id := range seen {
		tw := target[id]
		aw := actual[id]
		signed := RoundWeight(aw.Sub(tw))
		absD := RoundWeight(aw.Sub(tw).Abs())
		byAsset[id] = AssetDrift{
			AssetID:      id,
			TargetWeight: RoundWeight(tw),
			ActualWeight: RoundWeight(aw),
			SignedDrift:  signed,
			AbsDrift:     absD,
		}
		if absD.GreaterThan(maxAbs) {
			maxAbs = absD
		}
		totalAbs = totalAbs.Add(absD)
	}

	return PortfolioDriftResult{
		ByAsset:       byAsset,
		MaxAbsDrift:   RoundWeight(maxAbs),
		TotalAbsDrift: RoundWeight(totalAbs),
	}, nil
}

// CalculateSimpleReturn computes the single-period simple return between two valuations
// under the closed-account (no external cash flow) baseline assumption.
//
// Formula: r_t = (V_t - V_{t-1}) / V_{t-1}
// Input units: prevValue, currValue in identical Currency (prevValue > 0, currValue >= 0)
// Output units: dimensionless decimal return >= -1 (e.g. 0.05000000 = +5.0%; > 1 allowed for >100% gains),
// rounded to ScaleMetric (8 places)
// Rounding policy: intermediate division at IntermediateDivisionPrecision (16), RoundHalfToEven to ScaleMetric
// Invalid-input behavior: returns ErrCurrencyMismatch if currencies differ, ErrZeroPreviousValue if
// prevValue <= 0, or error if currValue < 0.
// Worked example: prev=100000.00 INR, curr=105000.00 INR -> 0.05000000 (+5%).
func CalculateSimpleReturn(prevValue, currValue Money) (decimal.Decimal, error) {
	if err := prevValue.Currency.EnsureSameCurrency(currValue.Currency); err != nil {
		return decimal.Zero, err
	}
	if !prevValue.IsPositive() {
		return decimal.Zero, fmt.Errorf("%w: got %s", ErrZeroPreviousValue, prevValue.Amount.String())
	}
	if currValue.IsNegative() {
		return decimal.Zero, fmt.Errorf("current portfolio value must be non-negative, got %s", currValue.Amount.String())
	}
	raw := currValue.Amount.Sub(prevValue.Amount).DivRound(prevValue.Amount, IntermediateDivisionPrecision)
	return RoundMetric(raw), nil
}

// CalculatePortfolioReturn computes the cumulative simple return from initialValue to finalValue
// under the closed-account (no external cash flow) baseline assumption.
//
// Formula: R_T = (V_T - V_0) / V_0
// Input units: initialValue (> 0), finalValue (>= 0) in identical Currency
// Output units: dimensionless cumulative return >= -1 rounded to ScaleMetric (8 decimal places)
// Rounding policy: intermediate division at precision 16, RoundHalfToEven to ScaleMetric
// Invalid-input behavior: identical to CalculateSimpleReturn
// Worked example: initial=100000.00 INR, final=118500.00 INR -> 0.18500000 (+18.5%).
func CalculatePortfolioReturn(initialValue, finalValue Money) (decimal.Decimal, error) {
	return CalculateSimpleReturn(initialValue, finalValue)
}

// CalculatePeriodReturns converts an ordered valuation series [V_0, V_1, ..., V_T]
// into T consecutive simple periodic returns [r_1, ..., r_T].
//
// Formula: r_t = (V_t - V_{t-1}) / V_{t-1} for t = 1..T
// Input units: slice of Money values (len >= 2) in identical Currency
// Output units: slice of dimensionless periodic returns >= -1 rounded to ScaleMetric (8 places)
// Rounding policy: each r_t rounded with RoundHalfToEven to ScaleMetric
// Invalid-input behavior: returns ErrInsufficientObservations if len(values) < 2, or
// currency/zero-value/negative errors from CalculateSimpleReturn.
// Worked example: [100, 110, 99] INR -> [0.10000000, -0.10000000].
func CalculatePeriodReturns(values []Money) ([]decimal.Decimal, error) {
	if len(values) < 2 {
		return nil, fmt.Errorf("%w: need at least 2 valuation points for period returns, got %d", ErrInsufficientObservations, len(values))
	}
	out := make([]decimal.Decimal, 0, len(values)-1)
	for i := 1; i < len(values); i++ {
		r, err := CalculateSimpleReturn(values[i-1], values[i])
		if err != nil {
			return nil, fmt.Errorf("period %d: %w", i, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// CalculateVolatility computes sample periodic volatility and annualized volatility
// for a series of periodic simple returns using Bessel's correction (N - 1 denominator)
// and zero-float64 Newton-Raphson square roots.
//
// Convention:
//   - Sample standard deviation (denominator N - 1) of simple periodic returns.
//   - Annualized by multiplying by sqrt(periodsPerYear), e.g., periodsPerYear = 252
//     for daily trading ticks in PULSE's 504-tick 24-month simulation.
//
// Formula:
//
//	mean = (1 / N) * sum_{t=1}^N r_t
//	sigma_period = sqrt( (1 / (N - 1)) * sum_{t=1}^N (r_t - mean)^2 )
//	sigma_ann = sigma_period * sqrt(periodsPerYear)
//
// Input units: returns as dimensionless periodic simple returns (each r_t >= -1; values > 1 valid);
// periodsPerYear > 0.
// Output units: VolatilityResult with MeanReturn, PeriodicVolatility, AnnualizedVolatility
// rounded to ScaleMetric (8 decimal places).
// Rounding policy: intermediate variance and square roots computed at precision 16+,
// rounded with RoundHalfToEven to ScaleMetric.
// Invalid-input behavior: returns ErrInsufficientObservations if len(returns) < 2;
// rejects any return < -1 (impossible on non-negative long-only NAV) or periodsPerYear <= 0.
// Worked example: returns=[0.01, -0.01, 0.01, -0.01], periodsPerYear=252 ->
// mean=0.00000000, variance=(4 * 0.0001)/3=0.00013333..., PeriodicVolatility=0.01154701,
// AnnualizedVolatility = 0.011547005... * 15.874507866... = 0.18330303 (18.330303%).
func CalculateVolatility(returns []decimal.Decimal, periodsPerYear int) (VolatilityResult, error) {
	if len(returns) < 2 {
		return VolatilityResult{}, fmt.Errorf("%w: need at least 2 returns for sample volatility, got %d", ErrInsufficientObservations, len(returns))
	}
	if periodsPerYear <= 0 {
		return VolatilityResult{}, fmt.Errorf("periodsPerYear must be positive, got %d", periodsPerYear)
	}

	sum := decimal.Zero
	for i, r := range returns {
		if r.LessThan(minusOneDec) {
			return VolatilityResult{}, fmt.Errorf("return observation at index %d cannot be below -1 (-100%%), got %s", i, r.String())
		}
		sum = sum.Add(r)
	}

	n := decimal.NewFromInt(int64(len(returns)))
	nMinus1 := decimal.NewFromInt(int64(len(returns) - 1))
	mean := sum.DivRound(n, IntermediateDivisionPrecision)

	sqDiffSum := decimal.Zero
	for _, r := range returns {
		diff := r.Sub(mean)
		sqDiffSum = sqDiffSum.Add(diff.Mul(diff))
	}
	sampleVariance := sqDiffSum.DivRound(nMinus1, IntermediateDivisionPrecision)

	periodicVol, err := DecimalSqrt(sampleVariance)
	if err != nil {
		return VolatilityResult{}, fmt.Errorf("periodic volatility sqrt: %w", err)
	}
	annualFactor, err := DecimalSqrt(decimal.NewFromInt(int64(periodsPerYear)))
	if err != nil {
		return VolatilityResult{}, fmt.Errorf("annualization sqrt: %w", err)
	}
	annVol := periodicVol.Mul(annualFactor)

	return VolatilityResult{
		PeriodicVolatility:   RoundMetric(periodicVol),
		AnnualizedVolatility: RoundMetric(annVol),
		MeanReturn:           RoundMetric(mean),
		PeriodsPerYear:       periodsPerYear,
		Observations:         len(returns),
	}, nil
}

// CalculateMaxDrawdown computes the worst peak-to-trough fractional decline across
// an ordered series of portfolio valuations.
//
// Precision Consistency (L-03):
// PeakValue and TroughValue preserve the exact input precision used to compute MaxDrawdown
// rather than prematurely rounding to 2dp, ensuring (PeakValue - TroughValue) / PeakValue
// reproduces MaxDrawdown cleanly for both 2dp NAVs and higher-precision synthetic inputs.
//
// Formula:
//
//	Peak_t = max_{0 <= s <= t} V_s
//	DD_t = (Peak_t - V_t) / Peak_t
//	MaxDrawdown = max_{0 <= t <= T} DD_t
//
// Input units: ordered slice of Money values (len >= 1) in identical Currency; V_0 > 0, all V_t >= 0
// Output units: DrawdownResult with MaxDrawdown in [0, 1] rounded to ScaleMetric (8 decimal places)
// Rounding policy: division at IntermediateDivisionPrecision (16), RoundHalfToEven to ScaleMetric
// Invalid-input behavior: returns ErrInsufficientObservations if len(values) == 0,
// ErrCurrencyMismatch on mixed currencies, error if V_0 <= 0 or any V_t < 0.
// Worked example: [100000, 120000, 96000, 110000] INR ->
// Peak=120000 (idx 1), Trough=96000 (idx 2), MaxDrawdown = (120000 - 96000)/120000 = 0.20000000 (20%).
func CalculateMaxDrawdown(values []Money) (DrawdownResult, error) {
	if len(values) == 0 {
		return DrawdownResult{}, fmt.Errorf("%w: need at least 1 valuation point", ErrInsufficientObservations)
	}
	if err := values[0].ValidatePositive(); err != nil {
		return DrawdownResult{}, fmt.Errorf("initial valuation: %w", err)
	}

	baseCurrency := values[0].Currency
	runningPeak := values[0]
	runningPeakIdx := 0

	bestMDD := decimal.Zero
	bestPeak := values[0]
	bestTrough := values[0]
	bestPeakIdx := 0
	bestTroughIdx := 0

	for i := 1; i < len(values); i++ {
		v := values[i]
		if err := baseCurrency.EnsureSameCurrency(v.Currency); err != nil {
			return DrawdownResult{}, fmt.Errorf("valuation index %d: %w", i, err)
		}
		if v.IsNegative() {
			return DrawdownResult{}, fmt.Errorf("valuation index %d must be non-negative, got %s", i, v.Amount.String())
		}

		if v.Amount.GreaterThan(runningPeak.Amount) {
			runningPeak = v
			runningPeakIdx = i
			continue
		}

		dd := runningPeak.Amount.Sub(v.Amount).DivRound(runningPeak.Amount, IntermediateDivisionPrecision)
		if dd.GreaterThan(bestMDD) {
			bestMDD = dd
			bestPeak = runningPeak
			bestTrough = v
			bestPeakIdx = runningPeakIdx
			bestTroughIdx = i
		}
	}

	return DrawdownResult{
		MaxDrawdown: RoundMetric(bestMDD),
		PeakValue:   bestPeak,
		TroughValue: bestTrough,
		PeakIndex:   bestPeakIdx,
		TroughIndex: bestTroughIdx,
	}, nil
}

// CalculateTransactionCost computes exact and settlement gross trade notional and deterministic
// transaction fee without double rounding (L-01).
//
// Settlement & Rounding Convention (L-01):
//   - Percentage fees are computed from the unrounded ExactNotional (quantity * unitPrice).
//   - MinimumFee is applied before the single final fee rounding to ScaleMoney (INR paisa).
//   - Trades whose rounded GrossNotional equals zero (sub-half-paisa notional) are rejected with
//     ErrZeroSettlementNotional so cash-settlement conservation is never violated by zero-value fills.
//
// Formula:
//
//	ExactNotional = quantity * unitPrice
//	GrossNotional = round(ExactNotional) (must be > 0)
//	PercentFeeExact = ExactNotional * (RateBps / 10000)
//	Fee = round(max(PercentFeeExact, MinimumFee))
//
// Input units: quantity > 0 (units); unitPrice > 0 (Money); FeeSchedule in matching currency
// Output units: TransactionCostResult in unitPrice.Currency with GrossNotional and Fee rounded to ScaleMoney (2dp)
// Rounding policy: RoundHalfToEven once at ScaleMoney for GrossNotional and once at ScaleMoney for Fee
// Invalid-input behavior: returns error if quantity <= 0, unitPrice <= 0, schedule invalid,
// currencies mismatch, or GrossNotional rounds to zero (ErrZeroSettlementNotional).
// Worked example: quantity=50.001, unitPrice=1.00 INR, RateBps=1, MinimumFee=0.00 INR ->
// ExactNotional=50.001, GrossNotional=50.00 INR, PercentFeeExact=0.0050001 -> Fee=0.01 INR.
func CalculateTransactionCost(quantity decimal.Decimal, unitPrice Money, schedule FeeSchedule) (TransactionCostResult, error) {
	if !quantity.IsPositive() {
		return TransactionCostResult{}, fmt.Errorf("trade quantity must be strictly positive, got %s", quantity.String())
	}
	if err := unitPrice.ValidatePositive(); err != nil {
		return TransactionCostResult{}, fmt.Errorf("unit price: %w", err)
	}
	if err := schedule.Validate(); err != nil {
		return TransactionCostResult{}, err
	}
	if err := unitPrice.Currency.EnsureSameCurrency(schedule.MinimumFee.Currency); err != nil {
		return TransactionCostResult{}, fmt.Errorf("fee schedule: %w", err)
	}

	exactNotional := quantity.Mul(unitPrice.Amount)
	grossRounded := RoundMoney(exactNotional)
	if !grossRounded.IsPositive() {
		return TransactionCostResult{}, fmt.Errorf("%w: exact notional %s rounds to %s %s", ErrZeroSettlementNotional, exactNotional.String(), grossRounded.String(), unitPrice.Currency)
	}

	rateFraction := schedule.RateBps.DivRound(bpsDivisor, IntermediateDivisionPrecision)
	rawFee := exactNotional.Mul(rateFraction)
	if schedule.MinimumFee.Amount.GreaterThan(rawFee) {
		rawFee = schedule.MinimumFee.Amount
	}
	fee := RoundFee(rawFee)

	return TransactionCostResult{
		ExactNotional: Money{Amount: exactNotional, Currency: unitPrice.Currency},
		GrossNotional: Money{Amount: grossRounded, Currency: unitPrice.Currency},
		Fee:           Money{Amount: fee, Currency: unitPrice.Currency},
	}, nil
}
