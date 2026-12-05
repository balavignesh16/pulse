package risk

import (
	"fmt"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
)

func computeExposureSnapshot(p domain.Portfolio, prices map[domain.AssetID]domain.MarketPrice) (ExposureSnapshot, error) {
	nav, err := domain.CalculatePortfolioValue(p, prices)
	if err != nil {
		return ExposureSnapshot{}, err
	}
	exactTotal := p.Cash.Amount
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		pos, ok := p.Positions[asset.ID]
		if !ok || pos.Quantity.IsZero() {
			continue
		}
		mp, ok := prices[asset.ID]
		if !ok {
			return ExposureSnapshot{}, fmt.Errorf("%w: missing price for held asset %s", ErrInvalidMarketSnapshot, asset.ID)
		}
		exactPos, err := domain.CalculatePositionValueExact(pos, mp)
		if err != nil {
			return ExposureSnapshot{}, err
		}
		exactTotal = exactTotal.Add(exactPos.Amount)
	}

	assetWeights, cashWeight, err := domain.CalculateAllocationWeights(p, prices)
	if err != nil {
		return ExposureSnapshot{}, err
	}
	catWeights, err := domain.CalculateCategoryWeights(assetWeights, cashWeight, domain.DefaultUniverseMap())
	if err != nil {
		return ExposureSnapshot{}, err
	}

	var maxID domain.AssetID
	maxW := decimal.Zero
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		w := assetWeights[asset.ID]
		if w.GreaterThan(maxW) {
			maxW = w
			maxID = asset.ID
		}
	}

	return ExposureSnapshot{
		ExactNAV:             domain.Money{Amount: exactTotal, Currency: p.BaseCurrency},
		NAV:                  nav,
		Cash:                 p.Cash,
		CashWeight:           cashWeight,
		AssetWeights:         assetWeights,
		CategoryWeights:      catWeights,
		MaxSingleAssetID:     maxID,
		MaxSingleAssetWeight: domain.RoundWeight(maxW),
		EquityWeight:         catWeights[domain.CategoryEquity],
		BondWeight:           catWeights[domain.CategoryBond],
		GoldWeight:           catWeights[domain.CategoryGold],
	}, nil
}

func validateAndAppendSeries(prior []domain.Money, current domain.Money, baseCurrency domain.Currency) ([]domain.Money, error) {
	if err := current.ValidatePositive(); err != nil {
		return nil, fmt.Errorf("%w: current valuation must be positive: %v", ErrInvalidRiskInput, err)
	}
	if err := baseCurrency.EnsureSameCurrency(current.Currency); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRiskInput, err)
	}

	out := make([]domain.Money, 0, len(prior)+1)
	for i, v := range prior {
		if err := baseCurrency.EnsureSameCurrency(v.Currency); err != nil {
			return nil, fmt.Errorf("%w: prior valuation[%d]: %v", ErrInvalidRiskInput, i, err)
		}
		if i == 0 {
			if err := v.ValidatePositive(); err != nil {
				return nil, fmt.Errorf("%w: prior valuation[0] must be positive: %v", ErrInvalidRiskInput, err)
			}
		} else if err := v.ValidateNonNegative(); err != nil {
			return nil, fmt.Errorf("%w: prior valuation[%d]: %v", ErrInvalidRiskInput, i, err)
		}
		out = append(out, v)
	}
	out = append(out, current)
	return out, nil
}

func sliceValuationWindow(series []domain.Money, window int) []domain.Money {
	if window > 0 && len(series) > window {
		start := len(series) - window
		for start < len(series) && !series[start].IsPositive() {
			start++
		}
		if start < len(series) {
			return series[start:]
		}
	}
	return series
}

func computeDrawdownAndReturn(series []domain.Money, drawdownWindow int) (domain.DrawdownResult, decimal.Decimal, decimal.Decimal, error) {
	if len(series) == 0 {
		return domain.DrawdownResult{}, decimal.Zero, decimal.Zero, fmt.Errorf("%w: empty valuation series", ErrInvalidRiskInput)
	}

	windowed := sliceValuationWindow(series, drawdownWindow)
	ddRes, err := domain.CalculateMaxDrawdown(windowed)
	if err != nil {
		return domain.DrawdownResult{}, decimal.Zero, decimal.Zero, err
	}

	runningPeak := windowed[0].Amount
	for i := 1; i < len(windowed); i++ {
		if windowed[i].Amount.GreaterThan(runningPeak) {
			runningPeak = windowed[i].Amount
		}
	}
	currVal := windowed[len(windowed)-1].Amount
	currDD := decimal.Zero
	if runningPeak.IsPositive() && currVal.LessThan(runningPeak) {
		rawDD := runningPeak.Sub(currVal).DivRound(runningPeak, domain.IntermediateDivisionPrecision)
		currDD = domain.RoundMetric(rawDD)
	}

	cumRet := decimal.Zero
	if len(series) >= 2 {
		cumRet, err = domain.CalculatePortfolioReturn(series[0], series[len(series)-1])
		if err != nil {
			return domain.DrawdownResult{}, decimal.Zero, decimal.Zero, err
		}
	}
	return ddRes, currDD, cumRet, nil
}

func computeRealizedVolatility(series []domain.Money, rollingWindow int) (bool, domain.VolatilityResult, int, error) {
	if len(series) < 2 {
		return false, domain.VolatilityResult{}, 0, nil
	}
	returns, err := domain.CalculatePeriodReturns(series)
	if err != nil {
		return false, domain.VolatilityResult{}, 0, err
	}
	if rollingWindow >= 2 && len(returns) > rollingWindow {
		returns = returns[len(returns)-rollingWindow:]
	}
	if len(returns) < 2 {
		return false, domain.VolatilityResult{}, len(returns), nil
	}
	volRes, err := domain.CalculateVolatility(returns, domain.TradingDaysPerYear)
	if err != nil {
		return false, domain.VolatilityResult{}, len(returns), err
	}
	return true, volRes, len(returns), nil
}

func normalizeSnapshotHistory(history []market.MarketSnapshot, current market.MarketSnapshot) ([]market.MarketSnapshot, error) {
	if len(history) == 0 {
		return nil, nil
	}
	out := make([]market.MarketSnapshot, 0, len(history)+1)
	for i, s := range history {
		if err := s.Validate(); err != nil {
			return nil, fmt.Errorf("%w: historical snapshot[%d]: %v", ErrInvalidMarketSnapshot, i, err)
		}
		if s.ScenarioID() != current.ScenarioID() || s.Seed() != current.Seed() {
			return nil, fmt.Errorf("%w: historical snapshot[%d] metadata (%s,%d) mismatches current (%s,%d)",
				ErrStaleOrMismatchedSnapshot, i, s.ScenarioID(), s.Seed(), current.ScenarioID(), current.Seed())
		}
		if i > 0 && s.Tick() != history[i-1].Tick()+1 {
			return nil, fmt.Errorf("%w: non-contiguous historical snapshot ticks %d -> %d",
				ErrStaleOrMismatchedSnapshot, history[i-1].Tick(), s.Tick())
		}
		out = append(out, s)
	}

	last := out[len(out)-1]
	switch {
	case last.Tick() == current.Tick():
		if !last.Equals(current) {
			return nil, fmt.Errorf("%w: final historical snapshot at tick %d differs from current snapshot",
				ErrStaleOrMismatchedSnapshot, current.Tick())
		}
	case last.Tick() == current.Tick()-1:
		out = append(out, current)
	default:
		return nil, fmt.Errorf("%w: historical snapshots end at tick %d, incompatible with current tick %d",
			ErrStaleOrMismatchedSnapshot, last.Tick(), current.Tick())
	}
	return out, nil
}

// computeProFormaVolatility calculates lookback periodic and annualized portfolio
// volatility using constant weights over historical snapshot asset simple returns.
func computeProFormaVolatility(
	weights map[domain.AssetID]decimal.Decimal,
	snapshots []market.MarketSnapshot,
	rollingWindow int,
) (bool, domain.VolatilityResult, int, error) {
	if len(snapshots) < 2 {
		return false, domain.VolatilityResult{}, 0, nil
	}
	totalPeriods := len(snapshots) - 1
	startPeriod := 1
	if rollingWindow >= 2 && totalPeriods > rollingWindow {
		startPeriod = len(snapshots) - rollingWindow
	}
	count := len(snapshots) - startPeriod
	if count < 2 {
		return false, domain.VolatilityResult{}, count, nil
	}

	portReturns := make([]decimal.Decimal, 0, count)
	universe := domain.DefaultUniverse()
	for idx := startPeriod; idx < len(snapshots); idx++ {
		prevPrices := snapshots[idx-1].PricesMap()
		currPrices := snapshots[idx].PricesMap()
		periodRet := decimal.Zero
		for _, asset := range universe {
			if asset.ID == domain.AssetCashINR {
				continue
			}
			w := weights[asset.ID]
			if w.IsZero() {
				continue
			}
			assetRet, err := domain.CalculateSimpleReturn(prevPrices[asset.ID].Price, currPrices[asset.ID].Price)
			if err != nil {
				return false, domain.VolatilityResult{}, 0, err
			}
			periodRet = periodRet.Add(w.Mul(assetRet))
		}
		portReturns = append(portReturns, domain.RoundMetric(periodRet))
	}

	volRes, err := domain.CalculateVolatility(portReturns, domain.TradingDaysPerYear)
	if err != nil {
		return false, domain.VolatilityResult{}, len(portReturns), err
	}
	return true, volRes, len(portReturns), nil
}

func evaluateThresholdFlags(
	metrics StateRiskMetrics,
	p domain.Portfolio,
	cfg portfolio.ClientPortfolioConfig,
) ([]RiskFlag, bool, error) {
	flags := make([]RiskFlag, 0, 8)
	anyBreached := false
	c := cfg.Constraints

	if !metrics.VolatilityAvailable {
		flags = append(flags, RiskFlag{
			Code:      FlagInsufficientVolatilityHistory,
			Severity:  SeverityInfo,
			Metric:    "return_observations",
			Threshold: decimal.NewFromInt(2),
			Actual:    decimal.NewFromInt(int64(metrics.ReturnObservations)),
			Message:   fmt.Sprintf("annualized volatility skipped: need >= 2 return observations, got %d", metrics.ReturnObservations),
		})
	} else if metrics.Volatility.AnnualizedVolatility.GreaterThan(c.MaxAnnualVolatility) {
		anyBreached = true
		flags = append(flags, RiskFlag{
			Code:      FlagVolatilityBreach,
			Severity:  SeverityBreach,
			Metric:    "annualized_volatility",
			Threshold: c.MaxAnnualVolatility,
			Actual:    metrics.Volatility.AnnualizedVolatility,
			Message: fmt.Sprintf("annualized volatility %s exceeds limit %s",
				metrics.Volatility.AnnualizedVolatility.StringFixed(domain.ScaleMetric),
				c.MaxAnnualVolatility.StringFixed(domain.ScaleMetric)),
		})
	}

	if metrics.CurrentDrawdown.GreaterThan(c.MaxDrawdownLimit) {
		anyBreached = true
		flags = append(flags, RiskFlag{
			Code:      FlagCurrentDrawdownBreach,
			Severity:  SeverityBreach,
			Metric:    "current_drawdown",
			Threshold: c.MaxDrawdownLimit,
			Actual:    metrics.CurrentDrawdown,
			Message: fmt.Sprintf("current drawdown %s exceeds max_drawdown_limit %s",
				metrics.CurrentDrawdown.StringFixed(domain.ScaleMetric),
				c.MaxDrawdownLimit.StringFixed(domain.ScaleMetric)),
		})
	}
	if metrics.Drawdown.MaxDrawdown.GreaterThan(c.MaxDrawdownLimit) {
		anyBreached = true
		flags = append(flags, RiskFlag{
			Code:      FlagMaxDrawdownBreach,
			Severity:  SeverityBreach,
			Metric:    "max_drawdown",
			Threshold: c.MaxDrawdownLimit,
			Actual:    metrics.Drawdown.MaxDrawdown,
			Message: fmt.Sprintf("historical max drawdown %s exceeds max_drawdown_limit %s",
				metrics.Drawdown.MaxDrawdown.StringFixed(domain.ScaleMetric),
				c.MaxDrawdownLimit.StringFixed(domain.ScaleMetric)),
		})
	}

	// Evaluate per-asset concentration and restricted/risk-tier holdings in deterministic universe order.
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		w := metrics.Exposure.AssetWeights[asset.ID]
		pos := p.Positions[asset.ID]
		if w.GreaterThan(c.MaxSingleAssetWeight) {
			anyBreached = true
			flags = append(flags, RiskFlag{
				Code:      FlagSingleAssetConcentration,
				Severity:  SeverityBreach,
				Metric:    "single_asset_weight",
				Threshold: c.MaxSingleAssetWeight,
				Actual:    w,
				AssetID:   asset.ID,
				Message: fmt.Sprintf("asset %s weight %s exceeds max_single_asset_weight %s",
					asset.ID, w.StringFixed(domain.ScaleWeight), c.MaxSingleAssetWeight.StringFixed(domain.ScaleWeight)),
			})
		}
		if pos.Quantity.IsPositive() {
			restricted, reason, err := c.IsAssetRestricted(asset.ID, cfg.Client.RiskProfile)
			if err != nil {
				return nil, false, err
			}
			if restricted {
				anyBreached = true
				flags = append(flags, RiskFlag{
					Code:      FlagRestrictedAssetExposure,
					Severity:  SeverityBreach,
					Metric:    "restricted_asset_weight",
					Threshold: decimal.Zero.RoundBank(domain.ScaleWeight),
					Actual:    w,
					AssetID:   asset.ID,
					Message:   fmt.Sprintf("holds restricted/unsuitable asset %s (%s)", asset.ID, reason),
				})
			}
		}
	}

	categoryChecks := []struct {
		cat   domain.AssetCategory
		code  RiskFlagCode
		label string
		minW  decimal.Decimal
		maxW  decimal.Decimal
	}{
		{domain.CategoryEquity, FlagEquityExposureBreach, "equity_weight", c.MinEquityWeight, c.MaxEquityWeight},
		{domain.CategoryBond, FlagBondExposureBreach, "bond_weight", c.MinBondWeight, c.MaxBondWeight},
		{domain.CategoryGold, FlagGoldExposureBreach, "gold_weight", c.MinGoldWeight, c.MaxGoldWeight},
	}
	for _, chk := range categoryChecks {
		w := metrics.Exposure.CategoryWeights[chk.cat]
		if w.LessThan(chk.minW) {
			anyBreached = true
			flags = append(flags, RiskFlag{
				Code:      chk.code,
				Severity:  SeverityBreach,
				Metric:    chk.label,
				Threshold: chk.minW,
				Actual:    w,
				Message: fmt.Sprintf("%s %s is below minimum %s",
					chk.label, w.StringFixed(domain.ScaleWeight), chk.minW.StringFixed(domain.ScaleWeight)),
			})
		} else if w.GreaterThan(chk.maxW) {
			anyBreached = true
			flags = append(flags, RiskFlag{
				Code:      chk.code,
				Severity:  SeverityBreach,
				Metric:    chk.label,
				Threshold: chk.maxW,
				Actual:    w,
				Message: fmt.Sprintf("%s %s exceeds maximum %s",
					chk.label, w.StringFixed(domain.ScaleWeight), chk.maxW.StringFixed(domain.ScaleWeight)),
			})
		}
	}

	if metrics.Exposure.CashWeight.LessThan(c.MinCashWeight) {
		anyBreached = true
		flags = append(flags, RiskFlag{
			Code:      FlagCashFloorBreach,
			Severity:  SeverityBreach,
			Metric:    "cash_weight",
			Threshold: c.MinCashWeight,
			Actual:    metrics.Exposure.CashWeight,
			AssetID:   domain.AssetCashINR,
			Message: fmt.Sprintf("cash weight %s is below min_cash_weight %s",
				metrics.Exposure.CashWeight.StringFixed(domain.ScaleWeight),
				c.MinCashWeight.StringFixed(domain.ScaleWeight)),
		})
	}

	return flags, anyBreached, nil
}
