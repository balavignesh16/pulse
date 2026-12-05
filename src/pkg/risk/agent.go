package risk

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
)

// RiskAgent evaluates pre-trade and post-trade portfolio volatility, historical/rolling
// max drawdown, single-asset concentration, and asset-class exposure for proposed trades.
// It is stateless and safe for concurrent execution across disjoint client accounts.
type RiskAgent struct{}

// NewRiskAgent constructs a RiskAgent.
func NewRiskAgent() *RiskAgent {
	return &RiskAgent{}
}

// AssessState evaluates current mark-to-market risk metrics and threshold flags for
// a portfolio at snap without simulating a proposed trade.
func (a *RiskAgent) AssessState(
	ctx context.Context,
	p domain.Portfolio,
	cfg portfolio.ClientPortfolioConfig,
	snap market.MarketSnapshot,
	priorValuations []domain.Money,
	rollingWindow int,
	drawdownWindow int,
) (StateRiskMetrics, []RiskFlag, error) {
	if ctx == nil {
		return StateRiskMetrics{}, nil, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return StateRiskMetrics{}, nil, err
	}
	if a == nil {
		return StateRiskMetrics{}, nil, ErrAgentUninitialized
	}
	cleanPortfolio, cleanCfg, err := validatePortfolioAndConfig(p, cfg, snap, rollingWindow, drawdownWindow)
	if err != nil {
		return StateRiskMetrics{}, nil, err
	}
	metrics, err := buildStateMetrics(cleanPortfolio, snap.PricesMap(), priorValuations, nil, rollingWindow, drawdownWindow)
	if err != nil {
		return StateRiskMetrics{}, nil, err
	}
	flags, _, err := evaluateThresholdFlags(metrics, cleanPortfolio, cleanCfg)
	if err != nil {
		return StateRiskMetrics{}, nil, err
	}
	return metrics, flags, nil
}

// Assess evaluates pre-trade and projected post-trade risk metrics for a single
// TradeProposal against Portfolio, ClientConfig, immutable MarketSnapshot, and history.
// Fails closed on stale/mismatched snapshot tick, mismatched reference price, invalid
// quantities, insufficient cash/holdings, or inconsistent history without mutating inputs.
func (a *RiskAgent) Assess(ctx context.Context, input AssessmentInput) (RiskAssessment, error) {
	if ctx == nil {
		return RiskAssessment{}, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return RiskAssessment{}, err
	}
	if a == nil {
		return RiskAssessment{}, ErrAgentUninitialized
	}
	cleanPortfolio, cleanCfg, err := validatePortfolioAndConfig(
		input.Portfolio, input.ClientConfig, input.Snapshot,
		input.RollingWindow, input.DrawdownWindow,
	)
	if err != nil {
		return RiskAssessment{}, err
	}
	histSnaps, err := normalizeSnapshotHistory(input.HistoricalSnapshots, input.Snapshot)
	if err != nil {
		return RiskAssessment{}, err
	}
	return assessSingleProposal(
		cleanPortfolio,
		cleanCfg,
		input.Proposal,
		input.Snapshot,
		input.PriorValuations,
		histSnaps,
		input.RollingWindow,
		input.DrawdownWindow,
	)
}

// AssessBatch evaluates an ordered slice of proposals sequentially on cloned in-memory
// state so multi-leg rebalances (e.g. SELL proceeds funding subsequent BUYs) reflect exact
// cumulative exposure, concentration, drawdown, and volatility changes atomically.
func (a *RiskAgent) AssessBatch(ctx context.Context, input BatchAssessmentInput) (BatchRiskAssessment, error) {
	if ctx == nil {
		return BatchRiskAssessment{}, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return BatchRiskAssessment{}, err
	}
	if a == nil {
		return BatchRiskAssessment{}, ErrAgentUninitialized
	}
	cleanPortfolio, cleanCfg, err := validatePortfolioAndConfig(
		input.Portfolio, input.ClientConfig, input.Snapshot,
		input.RollingWindow, input.DrawdownWindow,
	)
	if err != nil {
		return BatchRiskAssessment{}, err
	}
	histSnaps, err := normalizeSnapshotHistory(input.HistoricalSnapshots, input.Snapshot)
	if err != nil {
		return BatchRiskAssessment{}, err
	}

	prices := input.Snapshot.PricesMap()
	initialPre, err := buildStateMetrics(
		cleanPortfolio, prices, input.PriorValuations, histSnaps,
		input.RollingWindow, input.DrawdownWindow,
	)
	if err != nil {
		return BatchRiskAssessment{}, err
	}

	running := cleanPortfolio
	legs := make([]RiskAssessment, 0, len(input.Proposals))
	totalFee := decimal.Zero

	for i, prop := range input.Proposals {
		legAssessment, err := assessSingleProposal(
			running,
			cleanCfg,
			prop,
			input.Snapshot,
			input.PriorValuations,
			histSnaps,
			input.RollingWindow,
			input.DrawdownWindow,
		)
		if err != nil {
			return BatchRiskAssessment{}, fmt.Errorf("proposal[%d]: %w", i, err)
		}
		running, err = applyProposalCopy(running, prop, legAssessment.FeeCost)
		if err != nil {
			return BatchRiskAssessment{}, fmt.Errorf("proposal[%d]: %w", i, err)
		}
		totalFee = totalFee.Add(legAssessment.FeeCost.Fee.Amount)
		legs = append(legs, legAssessment)
	}

	finalPost := initialPre
	finalFlags, anyBreached, err := evaluateThresholdFlags(finalPost, running, cleanCfg)
	if err != nil {
		return BatchRiskAssessment{}, err
	}
	if len(legs) > 0 {
		last := legs[len(legs)-1]
		finalPost = last.PostTrade
		finalFlags = append([]RiskFlag(nil), last.PostTradeFlags...)
		anyBreached = last.PostTradeBreached
	}

	return BatchRiskAssessment{
		ClientID:          cleanPortfolio.ClientID,
		Tick:              input.Snapshot.Tick(),
		AccountVersion:    cleanPortfolio.AccountVersion,
		InitialPreTrade:   initialPre,
		FinalPostTrade:    finalPost,
		LegAssessments:    legs,
		FinalFlags:        finalFlags,
		AnyBreached:       anyBreached,
		TotalEstimatedFee: domain.Money{Amount: domain.RoundMoney(totalFee), Currency: cleanPortfolio.BaseCurrency},
	}, nil
}

func validatePortfolioAndConfig(
	p domain.Portfolio,
	cfg portfolio.ClientPortfolioConfig,
	snap market.MarketSnapshot,
	rollingWindow int,
	drawdownWindow int,
) (domain.Portfolio, portfolio.ClientPortfolioConfig, error) {
	if err := validateWindowParams(rollingWindow, drawdownWindow); err != nil {
		return domain.Portfolio{}, portfolio.ClientPortfolioConfig{}, err
	}
	cleanPortfolio, err := portfolio.ClonePortfolio(p)
	if err != nil {
		return domain.Portfolio{}, portfolio.ClientPortfolioConfig{}, fmt.Errorf("%w: %v", ErrInvalidRiskInput, err)
	}
	if err := cfg.Validate(); err != nil {
		return domain.Portfolio{}, portfolio.ClientPortfolioConfig{}, fmt.Errorf("%w: %v", ErrInvalidRiskInput, err)
	}
	if cleanPortfolio.ClientID != cfg.Client.ID {
		return domain.Portfolio{}, portfolio.ClientPortfolioConfig{}, fmt.Errorf("%w: portfolio client %s != config client %s",
			ErrInvalidRiskInput, cleanPortfolio.ClientID, cfg.Client.ID)
	}
	if cleanPortfolio.BaseCurrency != cfg.Client.BaseCurrency {
		return domain.Portfolio{}, portfolio.ClientPortfolioConfig{}, fmt.Errorf("%w: portfolio currency %s != config currency %s",
			ErrInvalidRiskInput, cleanPortfolio.BaseCurrency, cfg.Client.BaseCurrency)
	}
	if err := snap.Validate(); err != nil {
		return domain.Portfolio{}, portfolio.ClientPortfolioConfig{}, fmt.Errorf("%w: %v", ErrInvalidMarketSnapshot, err)
	}
	return cleanPortfolio, cfg.Clone(), nil
}

func assessSingleProposal(
	cleanPortfolio domain.Portfolio,
	cleanCfg portfolio.ClientPortfolioConfig,
	prop domain.TradeProposal,
	snap market.MarketSnapshot,
	priorValuations []domain.Money,
	histSnaps []market.MarketSnapshot,
	rollingWindow int,
	drawdownWindow int,
) (RiskAssessment, error) {
	if err := prop.Validate(); err != nil {
		return RiskAssessment{}, fmt.Errorf("%w: proposal: %v", ErrInvalidRiskInput, err)
	}
	if prop.ClientID != cleanPortfolio.ClientID {
		return RiskAssessment{}, fmt.Errorf("%w: proposal client %s != portfolio client %s",
			ErrInvalidRiskInput, prop.ClientID, cleanPortfolio.ClientID)
	}
	if !prop.Quantity.Equal(domain.RoundQuantity(prop.Quantity)) {
		return RiskAssessment{}, fmt.Errorf("%w: proposal quantity %s exceeds %d decimal places",
			ErrInvalidRiskInput, prop.Quantity.String(), domain.ScaleQuantity)
	}
	if prop.Tick != snap.Tick() {
		return RiskAssessment{}, fmt.Errorf("%w: proposal tick %d != snapshot tick %d",
			ErrStaleOrMismatchedSnapshot, prop.Tick, snap.Tick())
	}

	snapPrice, err := snap.Price(prop.AssetID)
	if err != nil {
		return RiskAssessment{}, fmt.Errorf("%w: %v", ErrInvalidMarketSnapshot, err)
	}
	if err := cleanPortfolio.BaseCurrency.EnsureSameCurrency(prop.ReferencePrice.Currency); err != nil {
		return RiskAssessment{}, fmt.Errorf("%w: proposal reference price currency: %v", ErrInvalidRiskInput, err)
	}
	if !prop.ReferencePrice.Amount.Equal(snapPrice.Price.Amount) {
		return RiskAssessment{}, fmt.Errorf("%w: proposal reference price %s != snapshot price %s for %s",
			ErrReferencePriceMismatch, prop.ReferencePrice.Amount.String(), snapPrice.Price.Amount.String(), prop.AssetID)
	}

	cost, err := domain.CalculateTransactionCost(prop.Quantity, snapPrice.Price, cleanCfg.RebalancePolicy.FeeSchedule)
	if err != nil {
		return RiskAssessment{}, fmt.Errorf("%w: transaction cost: %v", ErrInvalidRiskInput, err)
	}

	prices := snap.PricesMap()
	preMetrics, err := buildStateMetrics(
		cleanPortfolio, prices, priorValuations, histSnaps,
		rollingWindow, drawdownWindow,
	)
	if err != nil {
		return RiskAssessment{}, err
	}
	preFlags, preBreached, err := evaluateThresholdFlags(preMetrics, cleanPortfolio, cleanCfg)
	if err != nil {
		return RiskAssessment{}, err
	}

	postPortfolio, err := applyProposalCopy(cleanPortfolio, prop, cost)
	if err != nil {
		return RiskAssessment{}, err
	}
	postMetrics, err := buildStateMetrics(
		postPortfolio, prices, priorValuations, histSnaps,
		rollingWindow, drawdownWindow,
	)
	if err != nil {
		return RiskAssessment{}, err
	}
	postFlags, postBreached, err := evaluateThresholdFlags(postMetrics, postPortfolio, cleanCfg)
	if err != nil {
		return RiskAssessment{}, err
	}

	deltaVol := decimal.Zero
	if preMetrics.VolatilityAvailable && postMetrics.VolatilityAvailable {
		deltaVol = postMetrics.Volatility.AnnualizedVolatility.Sub(preMetrics.Volatility.AnnualizedVolatility)
	}
	deltaSingle := postMetrics.Exposure.MaxSingleAssetWeight.Sub(preMetrics.Exposure.MaxSingleAssetWeight)
	deltaEq := postMetrics.Exposure.EquityWeight.Sub(preMetrics.Exposure.EquityWeight)
	deltaCurrDD := postMetrics.CurrentDrawdown.Sub(preMetrics.CurrentDrawdown)

	isRiskReducing := classifyRiskReducing(
		prop, cleanCfg, preMetrics, postMetrics,
		preBreached, postBreached, deltaVol, deltaSingle, deltaEq,
	)

	return RiskAssessment{
		ProposalID:                prop.ProposalID,
		ClientID:                  prop.ClientID,
		Tick:                      snap.Tick(),
		AccountVersion:            cleanPortfolio.AccountVersion,
		FeeCost:                   cost,
		PreTrade:                  preMetrics,
		PostTrade:                 postMetrics,
		DeltaAnnualVolatility:     deltaVol,
		DeltaMaxSingleAssetWeight: deltaSingle,
		DeltaEquityWeight:         deltaEq,
		DeltaCurrentDrawdown:      deltaCurrDD,
		IsRiskReducing:            isRiskReducing,
		PreTradeFlags:             preFlags,
		PostTradeFlags:            postFlags,
		PreTradeBreached:          preBreached,
		PostTradeBreached:         postBreached,
	}, nil
}

func buildStateMetrics(
	p domain.Portfolio,
	prices map[domain.AssetID]domain.MarketPrice,
	priorValuations []domain.Money,
	histSnaps []market.MarketSnapshot,
	rollingWindow int,
	drawdownWindow int,
) (StateRiskMetrics, error) {
	exp, err := computeExposureSnapshot(p, prices)
	if err != nil {
		return StateRiskMetrics{}, err
	}
	series, err := validateAndAppendSeries(priorValuations, exp.NAV, p.BaseCurrency)
	if err != nil {
		return StateRiskMetrics{}, err
	}
	ddRes, currDD, cumRet, err := computeDrawdownAndReturn(series, drawdownWindow)
	if err != nil {
		return StateRiskMetrics{}, err
	}

	var (
		volAvail bool
		volRes   domain.VolatilityResult
		obs      int
		method   VolatilityMethod
	)
	if len(histSnaps) >= 3 {
		volAvail, volRes, obs, err = computeProFormaVolatility(exp.AssetWeights, histSnaps, rollingWindow)
		if err != nil {
			return StateRiskMetrics{}, err
		}
		if volAvail {
			method = MethodProFormaSnapshots
		}
	}
	if !volAvail {
		volAvail, volRes, obs, err = computeRealizedVolatility(series, rollingWindow)
		if err != nil {
			return StateRiskMetrics{}, err
		}
		if volAvail {
			method = MethodRealizedNAV
		} else {
			method = MethodInsufficientHistory
		}
	}

	return StateRiskMetrics{
		Exposure:            exp,
		VolatilityAvailable: volAvail,
		VolatilityMethod:    method,
		Volatility:          volRes,
		Drawdown:            ddRes,
		CurrentDrawdown:     currDD,
		CumulativeReturn:    cumRet,
		ReturnObservations:  obs,
	}, nil
}

func applyProposalCopy(
	base domain.Portfolio,
	prop domain.TradeProposal,
	cost domain.TransactionCostResult,
) (domain.Portfolio, error) {
	next, err := portfolio.ClonePortfolio(base)
	if err != nil {
		return domain.Portfolio{}, err
	}

	switch prop.Side {
	case domain.SideSell:
		held, ok := next.Positions[prop.AssetID]
		if !ok || held.Quantity.LessThan(prop.Quantity) {
			heldQty := decimal.Zero
			if ok {
				heldQty = held.Quantity
			}
			return domain.Portfolio{}, fmt.Errorf("%w: sell %s %s exceeds held %s",
				ErrInsufficientHolding, prop.Quantity.String(), prop.AssetID, heldQty.String())
		}
		rem := held.Quantity.Sub(prop.Quantity)
		if rem.IsZero() {
			delete(next.Positions, prop.AssetID)
		} else {
			next.Positions[prop.AssetID] = domain.Position{AssetID: prop.AssetID, Quantity: domain.RoundQuantity(rem)}
		}
		updatedCash := domain.RoundMoney(next.Cash.Amount.Add(cost.GrossNotional.Amount).Sub(cost.Fee.Amount))
		if updatedCash.IsNegative() {
			return domain.Portfolio{}, fmt.Errorf("%w: sell proceeds after fee yield negative cash %s",
				ErrInsufficientCash, updatedCash.String())
		}
		next.Cash = domain.Money{Amount: updatedCash, Currency: next.BaseCurrency}
		return next, nil

	case domain.SideBuy:
		outflow := cost.GrossNotional.Amount.Add(cost.Fee.Amount)
		updatedCash := domain.RoundMoney(next.Cash.Amount.Sub(outflow))
		if updatedCash.IsNegative() {
			return domain.Portfolio{}, fmt.Errorf("%w: buy requires %s %s exceeding cash %s",
				ErrInsufficientCash, outflow.String(), next.BaseCurrency, next.Cash.Amount.String())
		}
		next.Cash = domain.Money{Amount: updatedCash, Currency: next.BaseCurrency}
		curQty := next.Positions[prop.AssetID].Quantity
		next.Positions[prop.AssetID] = domain.Position{
			AssetID:  prop.AssetID,
			Quantity: domain.RoundQuantity(curQty.Add(prop.Quantity)),
		}
		return next, nil

	default:
		return domain.Portfolio{}, fmt.Errorf("%w: invalid trade side %q", ErrInvalidRiskInput, prop.Side)
	}
}

func classifyRiskReducing(
	prop domain.TradeProposal,
	cfg portfolio.ClientPortfolioConfig,
	pre StateRiskMetrics,
	post StateRiskMetrics,
	preBreached bool,
	postBreached bool,
	deltaVol decimal.Decimal,
	deltaSingle decimal.Decimal,
	deltaEq decimal.Decimal,
) bool {
	if prop.Side == domain.SideBuy {
		restricted, _, err := cfg.Constraints.IsAssetRestricted(prop.AssetID, cfg.Client.RiskProfile)
		if err != nil || restricted {
			return false
		}
	}
	if !preBreached && postBreached {
		return false
	}
	if post.Exposure.CashWeight.LessThan(cfg.Constraints.MinCashWeight) &&
		post.Exposure.CashWeight.LessThan(pre.Exposure.CashWeight) {
		return false
	}
	if pre.VolatilityAvailable && post.VolatilityAvailable && deltaVol.IsNegative() && !deltaEq.IsPositive() {
		return true
	}
	if deltaEq.IsNegative() && !post.Exposure.MaxSingleAssetWeight.GreaterThan(cfg.Constraints.MaxSingleAssetWeight) {
		return true
	}
	if deltaSingle.IsNegative() && !deltaEq.IsPositive() {
		return true
	}
	return false
}
