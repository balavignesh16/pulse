package portfolio

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
)

// DecisionAction identifies whether Portfolio Agent recommends holding steady or rebalancing.
type DecisionAction string

const (
	ActionHold      DecisionAction = "HOLD"
	ActionRebalance DecisionAction = "REBALANCE"
)

// ProposedTrade pairs a domain.TradeProposal with its deterministic transaction-cost
// breakdown and pre/post weight attribution.
type ProposedTrade struct {
	Proposal            domain.TradeProposal
	Cost                domain.TransactionCostResult
	AssetCategory       domain.AssetCategory
	PreTradeWeight      decimal.Decimal
	TargetWeight        decimal.Decimal
	EstimatedPostWeight decimal.Decimal
}

// SkippedTrade records a candidate drift leg suppressed by micro-trade cost efficiency,
// minimum notional, cash floor, turnover cap, or constraint protection.
type SkippedTrade struct {
	AssetID         domain.AssetID
	Side            domain.TradeSide
	DesiredNotional domain.Money
	EstimatedFee    domain.Money
	Reason          string
}

// EvaluationResult captures the complete deterministic portfolio evaluation, drift analysis,
// ordered rebalancing proposals (SELLs before BUYs), skipped legs, and projected post-trade state.
type EvaluationResult struct {
	Action                   DecisionAction
	Reason                   string
	Valuation                ValuationSnapshot
	RebalanceTriggered       bool
	TriggerReason            string
	ProposedTrades           []ProposedTrade
	SkippedTrades            []SkippedTrade
	TotalSellNotional        domain.Money
	TotalBuyNotional         domain.Money
	TotalEstimatedFees       domain.Money
	ProjectedPostCash        domain.Money
	ProjectedPostNAV         domain.Money
	ProjectedCategoryWeights map[domain.AssetCategory]decimal.Decimal
}

// TradeProposals returns a freshly allocated slice of domain.TradeProposal values in execution order.
func (er EvaluationResult) TradeProposals() []domain.TradeProposal {
	out := make([]domain.TradeProposal, len(er.ProposedTrades))
	for i, pt := range er.ProposedTrades {
		out[i] = pt.Proposal
	}
	return out
}

type rebalanceLedger struct {
	valuation   ValuationSnapshot
	cfg         ClientPortfolioConfig
	snap        market.MarketSnapshot
	prices      map[domain.AssetID]domain.MarketPrice
	zeroMoney   domain.Money
	projQty     map[domain.AssetID]decimal.Decimal
	projVal     map[domain.AssetID]decimal.Decimal
	projCash    decimal.Decimal
	sellGross   decimal.Decimal
	sellFees    decimal.Decimal
	buyGross    decimal.Decimal
	buyFees     decimal.Decimal
	proposed    []ProposedTrade
	skipped     []SkippedTrade
	maxTurnover decimal.Decimal
	globalScale decimal.Decimal
}

func deterministicProposalIDs(
	scenarioID string,
	seed uint64,
	portfolioID string,
	clientID string,
	accountVersion int64,
	tick int,
	side domain.TradeSide,
	assetID domain.AssetID,
) (proposalID string, idempotencyKey string) {
	payload := fmt.Sprintf("v1|%s|%d|%s|%s|%d|%d|%s|%s",
		scenarioID, seed, portfolioID, clientID, accountVersion, tick, side, assetID)
	sum := sha256.Sum256([]byte(payload))
	hexDigest := hex.EncodeToString(sum[:])
	return "PROP-" + hexDigest[:24], "IDEM-" + hexDigest[24:56]
}

func buildValidatedProposedTrade(
	snap market.MarketSnapshot,
	cfg ClientPortfolioConfig,
	accountVersion int64,
	asset domain.Asset,
	side domain.TradeSide,
	qty decimal.Decimal,
	unitPrice domain.Money,
	cost domain.TransactionCostResult,
	actualW decimal.Decimal,
	targetW decimal.Decimal,
) (ProposedTrade, error) {
	propID, idemKey := deterministicProposalIDs(
		snap.ScenarioID(), snap.Seed(), cfg.PortfolioID, cfg.Client.ID,
		accountVersion, snap.Tick(), side, asset.ID,
	)
	rationale := fmt.Sprintf("tick=%d regime=%s side=%s asset=%s actualW=%s targetW=%s drift=%s estFee=%s",
		snap.Tick(),
		snap.Regime(),
		side,
		asset.ID,
		actualW.StringFixed(domain.ScaleWeight),
		targetW.StringFixed(domain.ScaleWeight),
		actualW.Sub(targetW).RoundBank(domain.ScaleWeight).StringFixed(domain.ScaleWeight),
		cost.Fee.Amount.StringFixed(domain.ScaleMoney),
	)
	tp := domain.TradeProposal{
		ProposalID:     propID,
		IdempotencyKey: idemKey,
		ClientID:       cfg.Client.ID,
		Tick:           snap.Tick(),
		AssetID:        asset.ID,
		Side:           side,
		Quantity:       qty,
		ReferencePrice: unitPrice,
		Rationale:      rationale,
	}
	if err := tp.Validate(); err != nil {
		return ProposedTrade{}, err
	}
	return ProposedTrade{
		Proposal:       tp,
		Cost:           cost,
		AssetCategory:  asset.Category,
		PreTradeWeight: actualW,
		TargetWeight:   targetW,
	}, nil
}

func shouldTriggerRebalance(drift domain.PortfolioDriftResult, policy RebalancePolicy) (bool, string) {
	if policy.DriftThreshold.IsZero() {
		if drift.MaxAbsDrift.IsPositive() {
			return true, fmt.Sprintf("periodic rebalance triggered: maxAbsDrift=%s > 0",
				drift.MaxAbsDrift.StringFixed(domain.ScaleWeight))
		}
		return false, "portfolio matches target weights (maxAbsDrift=0.000000)"
	}
	if drift.MaxAbsDrift.GreaterThan(policy.DriftThreshold) {
		return true, fmt.Sprintf("drift band breached: maxAbsDrift=%s > threshold=%s",
			drift.MaxAbsDrift.StringFixed(domain.ScaleWeight),
			policy.DriftThreshold.StringFixed(domain.ScaleWeight))
	}
	return false, fmt.Sprintf("within drift band: maxAbsDrift=%s <= threshold=%s",
		drift.MaxAbsDrift.StringFixed(domain.ScaleWeight),
		policy.DriftThreshold.StringFixed(domain.ScaleWeight))
}

// ceilMoney rounds a non-negative amount upward to ScaleMoney (2dp) so cash reserves
// never fall 0.01 INR below fractional MinCashWeight floors.
func ceilMoney(d decimal.Decimal) decimal.Decimal {
	if d.IsZero() {
		return zeroDecimal.RoundBank(domain.ScaleMoney)
	}
	trunc := d.Truncate(domain.ScaleMoney)
	if d.GreaterThan(trunc) {
		return trunc.Add(paisaStep)
	}
	return trunc
}

func exceedsFeeEfficiency(cost domain.TransactionCostResult, policy RebalancePolicy) (string, bool) {
	if cost.GrossNotional.Amount.LessThan(policy.MinTradeNotional.Amount) {
		return "BELOW_MIN_NOTIONAL", true
	}
	if !cost.Fee.Amount.LessThan(cost.GrossNotional.Amount) {
		return "FEE_EXCEEDS_NOTIONAL", true
	}
	if policy.MaxFeeToNotionalRatio.IsPositive() {
		feeRatio := cost.Fee.Amount.DivRound(cost.GrossNotional.Amount, domain.IntermediateDivisionPrecision)
		if feeRatio.GreaterThan(policy.MaxFeeToNotionalRatio) {
			return "FEE_RATIO_EXCEEDED", true
		}
	}
	return "", false
}

// maxNotionalForBudget computes a tight upper bound on exact buy notional N so
// N + max(N * RateBps / 10000, MinimumFee) <= cashBudget and N <= turnoverBudget.
func maxNotionalForBudget(cashBudget, turnoverBudget decimal.Decimal, schedule domain.FeeSchedule) decimal.Decimal {
	if !cashBudget.IsPositive() || !turnoverBudget.IsPositive() {
		return zeroDecimal
	}
	byMinFee := cashBudget.Sub(schedule.MinimumFee.Amount)
	if !byMinFee.IsPositive() {
		return zeroDecimal
	}
	limit := byMinFee
	if schedule.RateBps.IsPositive() {
		rate := schedule.RateBps.DivRound(decimal.NewFromInt(10000), domain.IntermediateDivisionPrecision)
		byRate := cashBudget.DivRound(oneDecimal.Add(rate), domain.IntermediateDivisionPrecision)
		if byRate.LessThan(limit) {
			limit = byRate
		}
	}
	if turnoverBudget.LessThan(limit) {
		limit = turnoverBudget
	}
	if !limit.IsPositive() {
		return zeroDecimal
	}
	return limit
}

// EvaluateRebalance deterministically evaluates a portfolio against its ClientPortfolioConfig
// and an immutable MarketSnapshot, returning HOLD or ordered rebalancing TradeProposals
// (SELLs before BUYs) without mutating inputs or executing trades.
func EvaluateRebalance(
	p domain.Portfolio,
	cfg ClientPortfolioConfig,
	snap market.MarketSnapshot,
) (EvaluationResult, error) {
	valuation, err := EvaluateValuation(p, cfg, snap)
	if err != nil {
		return EvaluationResult{}, err
	}

	currency := cfg.Client.BaseCurrency
	zeroMoney := domain.Money{Amount: zeroDecimal.RoundBank(domain.ScaleMoney), Currency: currency}

	triggered, triggerReason := shouldTriggerRebalance(valuation.Drift, cfg.RebalancePolicy)
	if !triggered {
		return EvaluationResult{
			Action:                   ActionHold,
			Reason:                   triggerReason,
			Valuation:                valuation,
			RebalanceTriggered:       false,
			TriggerReason:            triggerReason,
			ProposedTrades:           nil,
			SkippedTrades:            nil,
			TotalSellNotional:        zeroMoney,
			TotalBuyNotional:         zeroMoney,
			TotalEstimatedFees:       zeroMoney,
			ProjectedPostCash:        valuation.Cash,
			ProjectedPostNAV:         valuation.NAV,
			ProjectedCategoryWeights: cloneCategoryWeights(valuation.CategoryWeights),
		}, nil
	}

	universe := domain.DefaultUniverse()
	ledger := &rebalanceLedger{
		valuation:   valuation,
		cfg:         cfg,
		snap:        snap,
		prices:      snap.PricesMap(),
		zeroMoney:   zeroMoney,
		projQty:     make(map[domain.AssetID]decimal.Decimal, len(universe)),
		projVal:     make(map[domain.AssetID]decimal.Decimal, len(universe)),
		projCash:    valuation.Cash.Amount,
		proposed:    make([]ProposedTrade, 0, len(universe)),
		skipped:     make([]SkippedTrade, 0),
		maxTurnover: cfg.RebalancePolicy.MaxTurnoverRatio.Mul(valuation.ExactNAV.Amount),
		globalScale: oneDecimal,
	}

	desiredSell, desiredBuy, err := ledger.classifyDeltas(universe)
	if err != nil {
		return EvaluationResult{}, err
	}

	if err := ledger.planSellProposals(universe, desiredSell); err != nil {
		return EvaluationResult{}, err
	}
	if err := ledger.planBuyProposals(universe, desiredBuy); err != nil {
		return EvaluationResult{}, err
	}

	return ledger.finalizeResult(triggerReason, universe)
}

func (l *rebalanceLedger) recordSkip(id domain.AssetID, side domain.TradeSide, notional, fee domain.Money, reason string) {
	l.skipped = append(l.skipped, SkippedTrade{
		AssetID:         id,
		Side:            side,
		DesiredNotional: notional,
		EstimatedFee:    fee,
		Reason:          reason,
	})
}

func (l *rebalanceLedger) classifyDeltas(universe []domain.Asset) (map[domain.AssetID]decimal.Decimal, map[domain.AssetID]decimal.Decimal, error) {
	desiredSell := make(map[domain.AssetID]decimal.Decimal, len(universe))
	desiredBuy := make(map[domain.AssetID]decimal.Decimal, len(universe))
	sumSell := zeroDecimal
	sumBuy := zeroDecimal
	exactNAV := l.valuation.ExactNAV.Amount

	for _, asset := range universe {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		pv := l.valuation.Positions[asset.ID]
		l.projQty[asset.ID] = pv.Quantity
		l.projVal[asset.ID] = pv.ExactValue.Amount

		targetW := l.cfg.TargetAllocations[asset.ID]
		targetVal := targetW.Mul(exactNAV)
		if pv.ExactValue.Amount.GreaterThan(targetVal) {
			diff := pv.ExactValue.Amount.Sub(targetVal)
			desiredSell[asset.ID] = diff
			sumSell = sumSell.Add(diff)
			continue
		}
		if pv.ExactValue.Amount.LessThan(targetVal) {
			diff := targetVal.Sub(pv.ExactValue.Amount)
			restricted, _, err := l.cfg.Constraints.IsAssetRestricted(asset.ID, l.cfg.Client.RiskProfile)
			if err != nil {
				return nil, nil, err
			}
			if restricted {
				l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(diff), Currency: l.zeroMoney.Currency}, l.zeroMoney, "RESTRICTED_OR_RISK_TIER")
				continue
			}
			desiredBuy[asset.ID] = diff
			sumBuy = sumBuy.Add(diff)
		}
	}

	sumTotal := sumSell.Add(sumBuy)
	if sumTotal.GreaterThan(l.maxTurnover) && sumTotal.IsPositive() {
		l.globalScale = l.maxTurnover.DivRound(sumTotal, domain.IntermediateDivisionPrecision)
	}
	return desiredSell, desiredBuy, nil
}

func (l *rebalanceLedger) planSellProposals(universe []domain.Asset, desiredSell map[domain.AssetID]decimal.Decimal) error {
	for _, asset := range universe {
		rawSell, ok := desiredSell[asset.ID]
		if !ok || !rawSell.IsPositive() {
			continue
		}
		pv := l.valuation.Positions[asset.ID]
		priceMP := l.prices[asset.ID]
		targetW := l.cfg.TargetAllocations[asset.ID]

		var qty decimal.Decimal
		if targetW.IsZero() && l.globalScale.Equal(oneDecimal) {
			qty = pv.Quantity
		} else {
			scaled := rawSell.Mul(l.globalScale)
			qty = domain.RoundQuantity(scaled.DivRound(priceMP.Price.Amount, domain.IntermediateDivisionPrecision))
		}
		if qty.GreaterThan(pv.Quantity) {
			qty = pv.Quantity.Truncate(domain.ScaleQuantity)
		}
		if !qty.IsPositive() {
			continue
		}

		cost, err := domain.CalculateTransactionCost(qty, priceMP.Price, l.cfg.RebalancePolicy.FeeSchedule)
		if errors.Is(err, domain.ErrZeroSettlementNotional) {
			l.recordSkip(asset.ID, domain.SideSell, domain.Money{Amount: domain.RoundMoney(rawSell), Currency: l.zeroMoney.Currency}, l.zeroMoney, "ZERO_SETTLEMENT_NOTIONAL")
			continue
		}
		if err != nil {
			return err
		}
		if skipReason, reject := exceedsFeeEfficiency(cost, l.cfg.RebalancePolicy); reject {
			l.recordSkip(asset.ID, domain.SideSell, cost.GrossNotional, cost.Fee, skipReason)
			continue
		}

		pt, err := buildValidatedProposedTrade(
			l.snap, l.cfg, l.valuation.AccountVersion,
			asset, domain.SideSell, qty, priceMP.Price, cost,
			pv.ActualWeight, targetW,
		)
		if err != nil {
			return err
		}

		l.projCash = l.projCash.Add(cost.GrossNotional.Amount).Sub(cost.Fee.Amount)
		l.projQty[asset.ID] = l.projQty[asset.ID].Sub(qty)
		l.projVal[asset.ID] = l.projQty[asset.ID].Mul(priceMP.Price.Amount)
		l.sellGross = l.sellGross.Add(cost.GrossNotional.Amount)
		l.sellFees = l.sellFees.Add(cost.Fee.Amount)
		l.proposed = append(l.proposed, pt)
	}
	return nil
}

func (l *rebalanceLedger) planBuyProposals(universe []domain.Asset, desiredBuy map[domain.AssetID]decimal.Decimal) error {
	postSellNAV := l.projectedExactNAV(universe)
	minCashRequired := ceilMoney(l.cfg.Constraints.MinCashWeight.Mul(postSellNAV))
	availableBuyCash := l.projCash.Sub(minCashRequired)
	remainingTurnover := l.maxTurnover.Sub(l.sellGross)

	buyCandidates := make([]domain.Asset, 0, len(desiredBuy))
	scaledDesired := make(map[domain.AssetID]decimal.Decimal, len(desiredBuy))
	totalIdealOutflow := zeroDecimal
	totalIdealGross := zeroDecimal
	totalIdealFees := zeroDecimal

	for _, asset := range universe {
		rawBuy, ok := desiredBuy[asset.ID]
		if !ok || !rawBuy.IsPositive() {
			continue
		}
		buyAmt := rawBuy.Mul(l.globalScale)
		maxAssetAmt := l.cfg.Constraints.MaxSingleAssetWeight.Mul(postSellNAV).Sub(l.projVal[asset.ID])
		if !maxAssetAmt.IsPositive() {
			l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(buyAmt), Currency: l.zeroMoney.Currency}, l.zeroMoney, "SINGLE_ASSET_CAP")
			continue
		}
		if buyAmt.GreaterThan(maxAssetAmt) {
			buyAmt = maxAssetAmt
		}
		if !availableBuyCash.IsPositive() {
			l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(buyAmt), Currency: l.zeroMoney.Currency}, l.zeroMoney, "CASH_FLOOR_CONSTRAINT")
			continue
		}
		if !remainingTurnover.IsPositive() {
			l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(buyAmt), Currency: l.zeroMoney.Currency}, l.zeroMoney, "TURNOVER_CAP")
			continue
		}

		scaledDesired[asset.ID] = buyAmt
		buyCandidates = append(buyCandidates, asset)

		priceMP := l.prices[asset.ID]
		qtyEst := buyAmt.DivRound(priceMP.Price.Amount, domain.IntermediateDivisionPrecision).Truncate(domain.ScaleQuantity)
		if !qtyEst.IsPositive() {
			continue
		}
		if costEst, err := domain.CalculateTransactionCost(qtyEst, priceMP.Price, l.cfg.RebalancePolicy.FeeSchedule); err == nil {
			totalIdealGross = totalIdealGross.Add(costEst.GrossNotional.Amount)
			totalIdealFees = totalIdealFees.Add(costEst.Fee.Amount)
			totalIdealOutflow = totalIdealOutflow.Add(costEst.GrossNotional.Amount).Add(costEst.Fee.Amount)
		}
	}

	buyScale := oneDecimal
	if availableBuyCash.IsPositive() && totalIdealOutflow.GreaterThan(availableBuyCash) && totalIdealOutflow.IsPositive() {
		cashScale := availableBuyCash.DivRound(totalIdealOutflow, domain.IntermediateDivisionPrecision)
		if cashScale.LessThan(buyScale) {
			buyScale = cashScale
		}
	}
	if remainingTurnover.IsPositive() && totalIdealGross.GreaterThan(remainingTurnover) && totalIdealGross.IsPositive() {
		turnScale := remainingTurnover.DivRound(totalIdealGross, domain.IntermediateDivisionPrecision)
		if turnScale.LessThan(buyScale) {
			buyScale = turnScale
		}
	}

	// Conservative lower-bound on final post-buy NAV prevents later buy fees from pushing
	// an earlier tight-target asset past MaxSingleAssetWeight or MaxCategoryWeight.
	estFinalNAVFloor := postSellNAV.Sub(totalIdealFees)
	catCurrentVal := currentCategoryValues(l.projVal)
	remCash := availableBuyCash
	remTurn := remainingTurnover

	for _, asset := range buyCandidates {
		desiredAmt := scaledDesired[asset.ID].Mul(buyScale)
		priceMP := l.prices[asset.ID]
		pv := l.valuation.Positions[asset.ID]
		targetW := l.cfg.TargetAllocations[asset.ID]
		maxCatW := categoryCeilingWeight(asset.Category, l.cfg.Constraints)

		catHeadroom := maxCatW.Mul(estFinalNAVFloor).Sub(catCurrentVal[asset.Category])
		if !catHeadroom.IsPositive() {
			l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(desiredAmt), Currency: l.zeroMoney.Currency}, l.zeroMoney, "CATEGORY_CAP")
			continue
		}
		if desiredAmt.GreaterThan(catHeadroom) {
			desiredAmt = catHeadroom
		}

		maxAff := maxNotionalForBudget(remCash, remTurn, l.cfg.RebalancePolicy.FeeSchedule)
		if !maxAff.IsPositive() {
			reason := "CASH_FLOOR_CONSTRAINT"
			if !remTurn.IsPositive() {
				reason = "TURNOVER_CAP"
			}
			l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(desiredAmt), Currency: l.zeroMoney.Currency}, l.zeroMoney, reason)
			continue
		}
		if desiredAmt.GreaterThan(maxAff) {
			desiredAmt = maxAff
		}

		rawQty := desiredAmt.DivRound(priceMP.Price.Amount, domain.IntermediateDivisionPrecision).Truncate(domain.ScaleQuantity)
		qty, cost, okFit, err := fitBuyQuantityToBudgets(
			rawQty, priceMP.Price, l.cfg.RebalancePolicy.FeeSchedule,
			remCash, remTurn,
			l.projVal[asset.ID], catCurrentVal[asset.Category],
			estFinalNAVFloor,
			l.cfg.Constraints.MaxSingleAssetWeight,
			maxCatW,
		)
		if err != nil {
			return err
		}
		if !okFit || !qty.IsPositive() {
			l.recordSkip(asset.ID, domain.SideBuy, domain.Money{Amount: domain.RoundMoney(desiredAmt), Currency: l.zeroMoney.Currency}, l.zeroMoney, "ZERO_SETTLEMENT_NOTIONAL")
			continue
		}
		if skipReason, reject := exceedsFeeEfficiency(cost, l.cfg.RebalancePolicy); reject {
			l.recordSkip(asset.ID, domain.SideBuy, cost.GrossNotional, cost.Fee, skipReason)
			continue
		}

		pt, err := buildValidatedProposedTrade(
			l.snap, l.cfg, l.valuation.AccountVersion,
			asset, domain.SideBuy, qty, priceMP.Price, cost,
			pv.ActualWeight, targetW,
		)
		if err != nil {
			return err
		}

		outflow := cost.GrossNotional.Amount.Add(cost.Fee.Amount)
		remCash = remCash.Sub(outflow)
		remTurn = remTurn.Sub(cost.GrossNotional.Amount)
		l.projCash = l.projCash.Sub(outflow)
		l.projQty[asset.ID] = l.projQty[asset.ID].Add(qty)
		deltaVal := qty.Mul(priceMP.Price.Amount)
		l.projVal[asset.ID] = l.projVal[asset.ID].Add(deltaVal)
		catCurrentVal[asset.Category] = catCurrentVal[asset.Category].Add(deltaVal)
		l.buyGross = l.buyGross.Add(cost.GrossNotional.Amount)
		l.buyFees = l.buyFees.Add(cost.Fee.Amount)
		l.proposed = append(l.proposed, pt)
	}
	return nil
}

func (l *rebalanceLedger) projectedExactNAV(universe []domain.Asset) decimal.Decimal {
	nav := l.projCash
	for _, asset := range universe {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		nav = nav.Add(l.projVal[asset.ID])
	}
	return nav
}

func (l *rebalanceLedger) finalizeResult(triggerReason string, universe []domain.Asset) (EvaluationResult, error) {
	currency := l.zeroMoney.Currency
	projectedNAVExact := l.projectedExactNAV(universe)
	if projectedNAVExact.IsPositive() {
		for i := range l.proposed {
			id := l.proposed[i].Proposal.AssetID
			l.proposed[i].EstimatedPostWeight = domain.RoundWeight(
				l.projVal[id].DivRound(projectedNAVExact, domain.IntermediateDivisionPrecision),
			)
		}
	}

	projCatWeights, err := computeProjectedCategoryWeights(l.projVal, l.projCash, projectedNAVExact)
	if err != nil {
		return EvaluationResult{}, err
	}

	totalFees := l.sellFees.Add(l.buyFees)
	action := ActionRebalance
	reason := triggerReason
	if len(l.proposed) == 0 {
		action = ActionHold
		reason = triggerReason + "; no cost-efficient eligible trades"
	}

	return EvaluationResult{
		Action:                   action,
		Reason:                   reason,
		Valuation:                l.valuation,
		RebalanceTriggered:       true,
		TriggerReason:            triggerReason,
		ProposedTrades:           l.proposed,
		SkippedTrades:            l.skipped,
		TotalSellNotional:        domain.Money{Amount: domain.RoundMoney(l.sellGross), Currency: currency},
		TotalBuyNotional:         domain.Money{Amount: domain.RoundMoney(l.buyGross), Currency: currency},
		TotalEstimatedFees:       domain.Money{Amount: domain.RoundMoney(totalFees), Currency: currency},
		ProjectedPostCash:        domain.Money{Amount: domain.RoundMoney(l.projCash), Currency: currency},
		ProjectedPostNAV:         domain.Money{Amount: domain.RoundMoney(projectedNAVExact), Currency: currency},
		ProjectedCategoryWeights: projCatWeights,
	}, nil
}

func fitBuyQuantityToBudgets(
	qty decimal.Decimal,
	unitPrice domain.Money,
	schedule domain.FeeSchedule,
	remCash decimal.Decimal,
	remTurn decimal.Decimal,
	existingAssetVal decimal.Decimal,
	existingCatVal decimal.Decimal,
	estNAVFloor decimal.Decimal,
	maxSingleWeight decimal.Decimal,
	maxCatWeight decimal.Decimal,
) (decimal.Decimal, domain.TransactionCostResult, bool, error) {
	const maxAdjustSteps = 16
	for step := 0; step < maxAdjustSteps && qty.IsPositive(); step++ {
		cost, err := domain.CalculateTransactionCost(qty, unitPrice, schedule)
		if errors.Is(err, domain.ErrZeroSettlementNotional) {
			return zeroDecimal, domain.TransactionCostResult{}, false, nil
		}
		if err != nil {
			return zeroDecimal, domain.TransactionCostResult{}, false, err
		}
		outflow := cost.GrossNotional.Amount.Add(cost.Fee.Amount)
		if outflow.GreaterThan(remCash) || cost.GrossNotional.Amount.GreaterThan(remTurn) {
			qty = qty.Sub(microUnitStep)
			continue
		}

		if estNAVFloor.IsPositive() {
			addedVal := qty.Mul(unitPrice.Amount)
			projAssetW := domain.RoundWeight(existingAssetVal.Add(addedVal).DivRound(estNAVFloor, domain.IntermediateDivisionPrecision))
			projCatW := domain.RoundWeight(existingCatVal.Add(addedVal).DivRound(estNAVFloor, domain.IntermediateDivisionPrecision))
			if projAssetW.GreaterThan(maxSingleWeight) || projCatW.GreaterThan(maxCatWeight) {
				allowedAsset := maxSingleWeight.Mul(estNAVFloor).Sub(existingAssetVal)
				allowedCat := maxCatWeight.Mul(estNAVFloor).Sub(existingCatVal)
				tightest := allowedAsset
				if allowedCat.LessThan(tightest) {
					tightest = allowedCat
				}
				if !tightest.IsPositive() {
					return zeroDecimal, domain.TransactionCostResult{}, false, nil
				}
				cappedQty := tightest.DivRound(unitPrice.Amount, domain.IntermediateDivisionPrecision).Truncate(domain.ScaleQuantity)
				if !cappedQty.LessThan(qty) {
					cappedQty = qty.Sub(microUnitStep)
				}
				qty = cappedQty
				continue
			}
		}

		return qty, cost, true, nil
	}
	return zeroDecimal, domain.TransactionCostResult{}, false, nil
}

func currentCategoryValues(posValues map[domain.AssetID]decimal.Decimal) map[domain.AssetCategory]decimal.Decimal {
	out := map[domain.AssetCategory]decimal.Decimal{
		domain.CategoryEquity: zeroDecimal,
		domain.CategoryBond:   zeroDecimal,
		domain.CategoryGold:   zeroDecimal,
	}
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		out[asset.Category] = out[asset.Category].Add(posValues[asset.ID])
	}
	return out
}

func categoryCeilingWeight(cat domain.AssetCategory, c ClientConstraints) decimal.Decimal {
	switch cat {
	case domain.CategoryEquity:
		return c.MaxEquityWeight
	case domain.CategoryBond:
		return c.MaxBondWeight
	case domain.CategoryGold:
		return c.MaxGoldWeight
	default:
		return oneDecimal
	}
}

func cloneCategoryWeights(m map[domain.AssetCategory]decimal.Decimal) map[domain.AssetCategory]decimal.Decimal {
	out := make(map[domain.AssetCategory]decimal.Decimal, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func computeProjectedCategoryWeights(
	projVal map[domain.AssetID]decimal.Decimal,
	projCash decimal.Decimal,
	projNAVExact decimal.Decimal,
) (map[domain.AssetCategory]decimal.Decimal, error) {
	if !projNAVExact.IsPositive() {
		return nil, domain.ErrZeroPortfolioValue
	}
	assetW := make(map[domain.AssetID]decimal.Decimal, len(projVal))
	for id, val := range projVal {
		assetW[id] = domain.RoundWeight(val.DivRound(projNAVExact, domain.IntermediateDivisionPrecision))
	}
	cashW := domain.RoundWeight(projCash.DivRound(projNAVExact, domain.IntermediateDivisionPrecision))
	return domain.CalculateCategoryWeights(assetW, cashW, domain.DefaultUniverseMap())
}
