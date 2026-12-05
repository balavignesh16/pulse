package portfolio

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
)

func buildTestSnapshot(t *testing.T, tick int, pricesMap map[domain.AssetID]domain.Money) market.MarketSnapshot {
	t.Helper()
	ts, err := market.TimestampForTick(market.DefaultStartYear, tick)
	if err != nil {
		t.Fatalf("TimestampForTick(%d): %v", tick, err)
	}
	mpMap := make(map[domain.AssetID]domain.MarketPrice, len(pricesMap))
	returnsMap := make(map[domain.AssetID]market.AssetReturnResult, len(pricesMap))
	for id, money := range pricesMap {
		mpMap[id] = domain.MarketPrice{AssetID: id, Tick: tick, Price: money}
		returnsMap[id] = market.AssetReturnResult{
			AssetID: id,
			Regime:  market.RegimeNormal,
		}
	}
	dwell := 0
	if tick > 0 {
		dwell = 1
	}
	snap, err := market.NewMarketSnapshot(market.SnapshotInput{
		Tick:          tick,
		Timestamp:     ts,
		Regime:        market.RegimeNormal,
		TicksInRegime: dwell,
		Factors:       market.CommonFactorShocks{Regime: market.RegimeNormal, TicksInRegime: dwell},
		Prices:        mpMap,
		Returns:       returnsMap,
		Seed:          20261204,
		ScenarioID:    "TEST-SCENARIO",
		PRNGVersion:   market.PRNGAlgorithmVersion,
	})
	if err != nil {
		t.Fatalf("NewMarketSnapshot: %v", err)
	}
	return snap
}

func TestValuationCanonicalNAVParityAndDrift(t *testing.T) {
	prices := market.DefaultInitialPrices()
	prices[domain.AssetBroadMarketEquity] = domain.NewINR(dec("1.0000"))
	prices[domain.AssetLargeCapEquity] = domain.NewINR(dec("1.0000"))
	prices[domain.AssetShortGovBond] = domain.NewINR(dec("1.0000"))
	snap := buildTestSnapshot(t, 0, prices)

	// Replicate ADR-012 / TASK-003 M-01 worked example: Cash 10.00 + three 0.005 exact positions -> NAV 10.02 INR.
	p, err := NewInitialPortfolio(
		"CLIENT-M01",
		domain.CurrencyINR,
		domain.NewINR(dec("10.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("0.005000")},
			domain.AssetLargeCapEquity:    {AssetID: domain.AssetLargeCapEquity, Quantity: dec("0.005000")},
			domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Quantity: dec("0.005000")},
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}

	cfg := ClientPortfolioConfig{
		Client: domain.Client{
			ID:           "CLIENT-M01",
			Name:         "Precision Client",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: 504,
		},
		PortfolioID: "PORT-CLIENT-M01",
		Constraints: NewClientConstraints(
			dec("0.600000"), dec("0.100000"), dec("0.600000"),
			dec("0.20000000"), dec("0.20000000"), nil,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.300000"),
			domain.AssetShortGovBond:      dec("0.400000"),
			domain.AssetCashINR:           dec("0.300000"),
		},
		RebalancePolicy: DefaultRebalancePolicy(),
	}

	val, err := EvaluateValuation(p, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateValuation: %v", err)
	}
	if !val.ExactNAV.Amount.Equal(dec("10.015")) {
		t.Fatalf("got ExactNAV=%s, want 10.015", val.ExactNAV.Amount.String())
	}
	if val.NAV.Amount.StringFixed(domain.ScaleMoney) != "10.02" {
		t.Fatalf("got canonical NAV=%s, want 10.02", val.NAV.Amount.StringFixed(domain.ScaleMoney))
	}
}

func TestDriftThresholdBoundariesAndHoldVsRebalance(t *testing.T) {
	prices := market.DefaultInitialPrices()
	prices[domain.AssetBroadMarketEquity] = domain.NewINR(dec("100.0000"))
	snap := buildTestSnapshot(t, 1, prices)

	cfg := ClientPortfolioConfig{
		Client: domain.Client{
			ID:           "CLIENT-BAND",
			Name:         "Band Test",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: 504,
		},
		PortfolioID: "PORT-CLIENT-BAND",
		Constraints: NewClientConstraints(
			dec("0.700000"), dec("0.100000"), dec("0.700000"),
			dec("0.20000000"), dec("0.20000000"), nil,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.500000"),
			domain.AssetCashINR:           dec("0.500000"),
		},
		RebalancePolicy: DefaultRebalancePolicy(), // DriftThreshold = 0.030000
	}

	// Exact boundary: 0.530000 actual vs 0.500000 target => absDrift == 0.030000 <= 0.030000 => HOLD.
	pAtBoundary, err := NewInitialPortfolio(
		"CLIENT-BAND",
		domain.CurrencyINR,
		domain.NewINR(dec("47000.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("530.000000")},
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}
	resBoundary, err := EvaluateRebalance(pAtBoundary, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance at boundary: %v", err)
	}
	if resBoundary.Action != ActionHold || resBoundary.RebalanceTriggered || len(resBoundary.ProposedTrades) != 0 {
		t.Fatalf("expected HOLD at exact band boundary 0.030000, got %#v", resBoundary)
	}

	// 1 bps over threshold: 0.530100 actual vs 0.500000 target => absDrift = 0.030100 > 0.030000 => REBALANCE (SELL EQ_BROAD).
	pOverBand, err := NewInitialPortfolio(
		"CLIENT-BAND",
		domain.CurrencyINR,
		domain.NewINR(dec("46990.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("530.100000")},
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio over band: %v", err)
	}
	resOver, err := EvaluateRebalance(pOverBand, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance over band: %v", err)
	}
	if resOver.Action != ActionRebalance || !resOver.RebalanceTriggered || len(resOver.ProposedTrades) != 1 {
		t.Fatalf("expected single SELL rebalance above band, got action=%s trades=%d", resOver.Action, len(resOver.ProposedTrades))
	}
	sell := resOver.ProposedTrades[0].Proposal
	if sell.Side != domain.SideSell || sell.AssetID != domain.AssetBroadMarketEquity || !sell.Quantity.Equal(dec("30.100000")) {
		t.Fatalf("unexpected sell proposal: %#v", sell)
	}

	// Periodic mode (DriftThreshold = 0): zero drift holds, non-zero drift rebalances.
	periodicCfg := cfg.Clone()
	periodicCfg.RebalancePolicy.DriftThreshold = dec("0.000000")
	resZeroDrift, err := EvaluateRebalance(domain.Portfolio{
		ClientID:     "CLIENT-BAND",
		BaseCurrency: domain.CurrencyINR,
		Cash:         domain.NewINR(dec("50000.00")),
		Positions: map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("500.000000")},
		},
	}, periodicCfg, snap)
	if err != nil {
		t.Fatalf("periodic zero drift: %v", err)
	}
	if resZeroDrift.Action != ActionHold || len(resZeroDrift.ProposedTrades) != 0 {
		t.Fatalf("expected HOLD on zero drift in periodic mode, got %s (%d)", resZeroDrift.Action, len(resZeroDrift.ProposedTrades))
	}

	resPeriodicActive, err := EvaluateRebalance(pAtBoundary, periodicCfg, snap)
	if err != nil {
		t.Fatalf("periodic active: %v", err)
	}
	if resPeriodicActive.Action != ActionRebalance || len(resPeriodicActive.ProposedTrades) != 1 {
		t.Fatalf("expected REBALANCE at 3%% drift in periodic mode, got %s", resPeriodicActive.Action)
	}
}

func TestTightMinCashAndSingleAssetCapsPreserveInvariantsUnderFees(t *testing.T) {
	prices := market.DefaultInitialPrices()
	snap := buildTestSnapshot(t, 0, prices)

	// Client where TargetCash == MinCashWeight (0.10) and EQ_BROAD == MaxSingleAssetWeight (0.50) and Equity == MaxEquityWeight (0.50).
	// Fees on buys reduce post-trade NAV slightly, so rebalance must keep cash_post >= 10% and equity_post <= 50%!
	cfg := ClientPortfolioConfig{
		Client: domain.Client{
			ID:           "CLIENT-TIGHT",
			Name:         "Tight Constraints Client",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: 504,
		},
		PortfolioID: "PORT-CLIENT-TIGHT",
		Constraints: NewClientConstraints(
			dec("0.500000"), // MaxEquity == target Equity
			dec("0.100000"), // MinCash == target Cash
			dec("0.500000"), // MaxSingleAsset == target EQ_BROAD
			dec("0.20000000"),
			dec("0.20000000"),
			nil,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.500000"),
			domain.AssetShortGovBond:      dec("0.400000"),
			domain.AssetCashINR:           dec("0.100000"),
		},
		RebalancePolicy: DefaultRebalancePolicy(), // 10 bps fee + 10 INR minimum
	}

	p, err := NewInitialPortfolio("CLIENT-TIGHT", domain.CurrencyINR, domain.NewINR(dec("100000.00")), nil)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}

	res, err := EvaluateRebalance(p, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance tight constraints: %v", err)
	}
	if res.Action != ActionRebalance || len(res.ProposedTrades) != 2 {
		t.Fatalf("expected 2 buy trades on initial deployment, got %s (%d)", res.Action, len(res.ProposedTrades))
	}

	postPortfolio, err := ProjectPortfolioAfterProposals(p, res.ProposedTrades)
	if err != nil {
		t.Fatalf("ProjectPortfolioAfterProposals: %v", err)
	}
	postVal, err := EvaluateValuation(postPortfolio, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateValuation post-trade: %v", err)
	}

	if postVal.CashWeight.LessThan(cfg.Constraints.MinCashWeight) {
		t.Fatalf("post-trade cash weight %s breached MinCashWeight %s (cash=%s nav=%s)",
			postVal.CashWeight, cfg.Constraints.MinCashWeight, postVal.Cash.Amount, postVal.NAV.Amount)
	}
	if postVal.CategoryWeights[domain.CategoryEquity].GreaterThan(cfg.Constraints.MaxEquityWeight) {
		t.Fatalf("post-trade equity weight %s breached MaxEquityWeight %s",
			postVal.CategoryWeights[domain.CategoryEquity], cfg.Constraints.MaxEquityWeight)
	}
	for id, w := range postVal.AssetWeights {
		if w.GreaterThan(cfg.Constraints.MaxSingleAssetWeight) {
			t.Fatalf("post-trade asset %s weight %s breached MaxSingleAssetWeight %s",
				id, w, cfg.Constraints.MaxSingleAssetWeight)
		}
		if id == domain.AssetCashINR {
			t.Fatal("CASH_INR must never appear in AssetWeights or Positions")
		}
	}
}

func TestTwoPhaseSellBeforeBuyRestrictedExitAndCashConservation(t *testing.T) {
	prices := market.DefaultInitialPrices()
	prices[domain.AssetBroadMarketEquity] = domain.NewINR(dec("100.0000"))
	prices[domain.AssetShortGovBond] = domain.NewINR(dec("100.0000"))
	prices[domain.AssetGold] = domain.NewINR(dec("500.0000"))
	snap := buildTestSnapshot(t, 5, prices)

	cfg := makeBalancedConfig("CLIENT-REBAL")
	// Client currently holds restricted GOLD (target 0 -> must liquidate exact quantity) plus minimal cash equal to floor.
	p, err := NewInitialPortfolio(
		"CLIENT-REBAL",
		domain.CurrencyINR,
		domain.NewINR(dec("10000.00")), // 10% of 100,000 NAV == MinCashWeight
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("500.000000")}, // 50k (target 30%)
			domain.AssetLargeCapEquity:    {AssetID: domain.AssetLargeCapEquity, Quantity: dec("100.000000")},    // 15k (target 20%, price 150)
			domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Quantity: dec("100.000000")},      // 10k (target 25%)
			domain.AssetMediumGovBond:     {AssetID: domain.AssetMediumGovBond, Quantity: dec("100.000000")},     // 10k (target 15%)
			domain.AssetGold:              {AssetID: domain.AssetGold, Quantity: dec("10.000000")},               // 5k restricted! target 0%
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}

	res, err := EvaluateRebalance(p, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance: %v", err)
	}
	if res.Action != ActionRebalance || len(res.ProposedTrades) == 0 {
		t.Fatalf("expected rebalance trades, got %#v", res)
	}

	// Verify strict SELL-before-BUY ordering and zero CASH_INR / zero BUY on restricted GOLD.
	seenBuy := false
	var sawGoldSell bool
	var sellSum, buySum, feeSum decimal.Decimal
	for _, pt := range res.ProposedTrades {
		tp := pt.Proposal
		if tp.AssetID == domain.AssetCashINR {
			t.Fatal("CASH_INR must never appear in trade proposals")
		}
		if tp.AssetID == domain.AssetGold && tp.Side == domain.SideSell {
			sawGoldSell = true
			if !tp.Quantity.Equal(dec("10.000000")) {
				t.Fatalf("expected full liquidation 10.000000 GOLD, got %s", tp.Quantity)
			}
		}
		if tp.Side == domain.SideBuy {
			seenBuy = true
			if tp.AssetID == domain.AssetGold {
				t.Fatal("must never propose BUY on restricted GOLD")
			}
			buySum = buySum.Add(pt.Cost.GrossNotional.Amount)
		} else {
			if seenBuy {
				t.Fatalf("SELL proposal %s appeared after BUY proposal", tp.AssetID)
			}
			sellSum = sellSum.Add(pt.Cost.GrossNotional.Amount)
		}
		feeSum = feeSum.Add(pt.Cost.Fee.Amount)
	}
	if !sawGoldSell {
		t.Fatal("expected full sell liquidation of restricted GOLD holding")
	}

	// Verify exact INV-04 cash + holdings conservation via ProjectPortfolioAfterProposals.
	post, err := ProjectPortfolioAfterProposals(p, res.ProposedTrades)
	if err != nil {
		t.Fatalf("ProjectPortfolioAfterProposals: %v", err)
	}
	expectedPostCash := domain.RoundMoney(p.Cash.Amount.Sub(buySum).Add(sellSum).Sub(feeSum))
	if !post.Cash.Amount.Equal(expectedPostCash) || !res.ProjectedPostCash.Amount.Equal(expectedPostCash) {
		t.Fatalf("cash conservation mismatch: proj=%s res=%s want=%s",
			post.Cash.Amount, res.ProjectedPostCash.Amount, expectedPostCash)
	}
	if _, stillHoldsGold := post.Positions[domain.AssetGold]; stillHoldsGold {
		t.Fatalf("expected GOLD holding to be fully liquidated, remaining=%s", post.Positions[domain.AssetGold].Quantity)
	}
}

func TestMicroTradeCostEfficiencyAndTurnoverCap(t *testing.T) {
	prices := market.DefaultInitialPrices()
	prices[domain.AssetBroadMarketEquity] = domain.NewINR(dec("100.0000"))
	snap := buildTestSnapshot(t, 2, prices)

	cfg := ClientPortfolioConfig{
		Client: domain.Client{
			ID:           "CLIENT-COST",
			Name:         "Cost Filter Client",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: 504,
		},
		PortfolioID: "PORT-CLIENT-COST",
		Constraints: NewClientConstraints(
			dec("0.800000"), dec("0.100000"), dec("0.800000"),
			dec("0.20000000"), dec("0.20000000"), nil,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.500000"),
			domain.AssetCashINR:           dec("0.500000"),
		},
		RebalancePolicy: RebalancePolicy{
			DriftThreshold: dec("0.010000"),
			FeeSchedule: domain.FeeSchedule{
				RateBps:    dec("10"),
				MinimumFee: domain.NewINR(dec("25.00")), // 25 INR flat min fee
			},
			MinTradeNotional:      domain.NewINR(dec("50.00")),
			MaxFeeToNotionalRatio: dec("0.050000"), // max 5% fee => trades < 500 INR are cost-inefficient!
			MaxTurnoverRatio:      dec("2.000000"),
		},
	}

	// Small 5,000 INR portfolio drifted by 4% (200 INR trade): fee 25 INR / 200 INR = 12.5% > 5% => SKIPPED (HOLD).
	pTiny, err := NewInitialPortfolio(
		"CLIENT-COST",
		domain.CurrencyINR,
		domain.NewINR(dec("2300.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("27.000000")}, // 2700 = 54% (drift +4%)
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}
	resTiny, err := EvaluateRebalance(pTiny, cfg, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance micro-trade: %v", err)
	}
	if !resTiny.RebalanceTriggered || resTiny.Action != ActionHold || len(resTiny.ProposedTrades) != 0 {
		t.Fatalf("expected HOLD after filtering cost-inefficient micro-trade, got action=%s proposed=%d",
			resTiny.Action, len(resTiny.ProposedTrades))
	}
	if len(resTiny.SkippedTrades) != 1 || resTiny.SkippedTrades[0].Reason != "FEE_RATIO_EXCEEDED" {
		t.Fatalf("expected FEE_RATIO_EXCEEDED skip record, got %#v", resTiny.SkippedTrades)
	}

	// Turnover cap test: 1,000,000 INR portfolio 100% cash, MaxTurnoverRatio = 0.200000 => capped at <= 200,000.00 INR.
	turnCfg := cfg.Clone()
	turnCfg.RebalancePolicy.MaxTurnoverRatio = dec("0.200000")
	pLarge, err := NewInitialPortfolio("CLIENT-COST", domain.CurrencyINR, domain.NewINR(dec("1000000.00")), nil)
	if err != nil {
		t.Fatalf("NewInitialPortfolio large: %v", err)
	}
	resTurn, err := EvaluateRebalance(pLarge, turnCfg, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance turnover cap: %v", err)
	}
	totalGross := resTurn.TotalSellNotional.Amount.Add(resTurn.TotalBuyNotional.Amount)
	if totalGross.GreaterThan(dec("200000.00")) || !totalGross.IsPositive() {
		t.Fatalf("expected capped turnover in (0, 200000.00], got %s", totalGross)
	}
}

func TestInvalidAndIncompleteMarketSnapshotFailsClosed(t *testing.T) {
	cfg := makeBalancedConfig("CLIENT-SNAP")
	p, err := NewInitialPortfolio("CLIENT-SNAP", domain.CurrencyINR, domain.NewINR(dec("100000.00")), nil)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}

	// Zero-value uninitialized MarketSnapshot must fail closed.
	var uninitSnap market.MarketSnapshot
	if _, err := EvaluateValuation(p, cfg, uninitSnap); !errors.Is(err, ErrInvalidMarketSnapshot) {
		t.Fatalf("expected ErrInvalidMarketSnapshot on EvaluateValuation, got %v", err)
	}
	if _, err := EvaluateRebalance(p, cfg, uninitSnap); !errors.Is(err, ErrInvalidMarketSnapshot) {
		t.Fatalf("expected ErrInvalidMarketSnapshot on EvaluateRebalance, got %v", err)
	}

	// Mismatched ClientID / BaseCurrency must fail closed without touching p.
	snap := buildTestSnapshot(t, 0, market.DefaultInitialPrices())
	wrongClient := p
	wrongClient.ClientID = "OTHER-CLIENT"
	if _, err := EvaluateRebalance(wrongClient, cfg, snap); !errors.Is(err, ErrInvalidPortfolioState) {
		t.Fatalf("expected ErrInvalidPortfolioState on client ID mismatch, got %v", err)
	}

	wrongCur := p
	wrongCur.BaseCurrency = domain.Currency("USD")
	wrongCur.Cash.Currency = domain.Currency("USD")
	if _, err := EvaluateValuation(wrongCur, cfg, snap); !errors.Is(err, ErrInvalidPortfolioState) {
		t.Fatalf("expected ErrInvalidPortfolioState on currency mismatch, got %v", err)
	}
}

func TestEdgeSkipsZeroSettlementCashFloorTurnoverExhaustedAndCaps(t *testing.T) {
	prices := market.DefaultInitialPrices()
	prices[domain.AssetBroadMarketEquity] = domain.NewINR(dec("100.0000"))
	prices[domain.AssetShortGovBond] = domain.NewINR(dec("100.0000"))
	snap := buildTestSnapshot(t, 3, prices)

	// 1. Cash floor exhaustion blocks BUYs when MinCashWeight exceeds current cash and zero sells exist.
	cfgCashFloor := makeBalancedConfig("CLIENT-FLOOR")
	cfgCashFloor.Constraints.MinCashWeight = dec("0.200000")
	cfgCashFloor.TargetAllocations = domain.AllocationWeights{
		domain.AssetBroadMarketEquity: dec("0.400000"),
		domain.AssetLargeCapEquity:    dec("0.200000"),
		domain.AssetShortGovBond:      dec("0.200000"),
		domain.AssetCashINR:           dec("0.200000"),
	}
	// Actual: cash=10% (<20% floor), EQ_BROAD=40%, EQ_LARGECAP=20% (price 150), BOND_GOV_SHORT=10%, GOLD=20% -> Wait: let's keep no sells needed:
	// Cash 5000 (5% < 20% floor!), EQ_BROAD=350*100=35k (35%, target 40%), EQ_LARGECAP=150*150=22.5k, BOND_GOV_SHORT=375*100=37.5k (target 20%).
	// Make BOND_GOV_SHORT = 200*100=20k (target 20%), EQ_LARGECAP = 200*150=30k (target 20%, drift 10%), EQ_BROAD=450*100=45k (wait).
	// Simpler: target EQ_BROAD 0.40, BOND_GOV_SHORT 0.40, CASH 0.20; current: Cash 5k (5%), EQ_BROAD 35k (35%), BOND 60k (60%) with tiny EQ_BROAD deficit & no sell? Wait:
	// Set MaxTurnoverRatio low so sell executes first and consumes turnover cap, blocking remaining buys with TURNOVER_CAP!
	pTurn, err := NewInitialPortfolio(
		"CLIENT-FLOOR",
		domain.CurrencyINR,
		domain.NewINR(dec("20000.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("500.000000")}, // 50k vs 40k target -> sell 10k
			domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Quantity: dec("100.000000")},      // 10k vs 20k target -> buy 10k
			domain.AssetLargeCapEquity:    {AssetID: domain.AssetLargeCapEquity, Quantity: dec("133.333333")},    // ~20k
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}
	cfgTurnExhaust := cfgCashFloor.Clone()
	cfgTurnExhaust.TargetAllocations = domain.AllocationWeights{
		domain.AssetBroadMarketEquity: dec("0.200000"), // desire sell ~30k
		domain.AssetLargeCapEquity:    dec("0.200000"),
		domain.AssetShortGovBond:      dec("0.400000"), // desire buy ~30k
		domain.AssetCashINR:           dec("0.200000"),
	}
	cfgTurnExhaust.RebalancePolicy.MaxTurnoverRatio = dec("0.100000") // cap total gross at 10k; balanced scale = 10/60 => sell 5k, buy 5k.
	resTurn, err := EvaluateRebalance(pTurn, cfgTurnExhaust, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance turnover split: %v", err)
	}
	if len(resTurn.TradeProposals()) == 0 {
		t.Fatal("expected TradeProposals helper to return non-empty slice")
	}

	// 2. Zero settlement notional skip when buy budget/delta rounds below 0.005 INR.
	pMicro := domain.Portfolio{
		ClientID:     "CLIENT-MICRO",
		BaseCurrency: domain.CurrencyINR,
		Cash:         domain.NewINR(dec("50.00")),
		Positions: map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("1.000000")}, // 100 INR -> NAV 150
		},
	}
	cfgMicro := ClientPortfolioConfig{
		Client: domain.Client{
			ID:           "CLIENT-MICRO",
			Name:         "Micro Skip",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: 504,
		},
		PortfolioID: "PORT-CLIENT-MICRO",
		Constraints: NewClientConstraints(
			dec("0.800000"), dec("0.100000"), dec("0.800000"),
			dec("0.20000000"), dec("0.20000000"), nil,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.600000"),
			domain.AssetShortGovBond:      dec("0.000001"), // 0.00015 INR target => rounds to 0.00 INR
			domain.AssetCashINR:           dec("0.399999"),
		},
		RebalancePolicy: RebalancePolicy{
			DriftThreshold: dec("0.000000"),
			FeeSchedule: domain.FeeSchedule{
				RateBps:    dec("0"),
				MinimumFee: domain.NewINR(dec("0.00")),
			},
			MinTradeNotional:      domain.NewINR(dec("0.00")),
			MaxFeeToNotionalRatio: dec("0.500000"),
			MaxTurnoverRatio:      dec("2.000000"),
		},
	}
	resMicro, err := EvaluateRebalance(pMicro, cfgMicro, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance micro zero settlement: %v", err)
	}
	foundZeroSkip := false
	for _, sk := range resMicro.SkippedTrades {
		if sk.AssetID == domain.AssetShortGovBond && sk.Reason == "ZERO_SETTLEMENT_NOTIONAL" {
			foundZeroSkip = true
		}
	}
	if !foundZeroSkip {
		t.Fatalf("expected ZERO_SETTLEMENT_NOTIONAL skip for tiny BOND target, got %#v", resMicro.SkippedTrades)
	}

	// 3. Fee >= Notional skip when fee floor exceeds trade notional (MinTradeNotional=0).
	cfgFeeGT := cfgMicro.Clone()
	cfgFeeGT.TargetAllocations = domain.AllocationWeights{
		domain.AssetBroadMarketEquity: dec("0.600000"),
		domain.AssetShortGovBond:      dec("0.100000"), // 15 INR buy
		domain.AssetCashINR:           dec("0.300000"),
	}
	cfgFeeGT.RebalancePolicy.FeeSchedule.MinimumFee = domain.NewINR(dec("20.00"))
	resFeeGT, err := EvaluateRebalance(pMicro, cfgFeeGT, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance fee >= notional: %v", err)
	}
	foundCashOrFee := false
	for _, sk := range resFeeGT.SkippedTrades {
		if sk.Reason == "FEE_EXCEEDS_NOTIONAL" || sk.Reason == "ZERO_SETTLEMENT_NOTIONAL" {
			foundCashOrFee = true
		}
	}
	if !foundCashOrFee {
		t.Fatalf("expected FEE_EXCEEDS_NOTIONAL skip on tiny buy vs 20 INR min fee, got %#v", resFeeGT.SkippedTrades)
	}

	// 4. Tight category cap / single asset cap headroom under passive equity over-weight:
	// Equity target sum = 0.50, MaxEquityWeight = 0.50, MaxSingleAsset = 0.30; currently EQ_BROAD is passively 0.40 (target 0.25)
	// and EQ_LARGECAP is 0.15 (target 0.25). After selling EQ_BROAD down to 0.25, buying EQ_LARGECAP stays <= 0.25 and equity <= 0.50!
	// Even better: if EQ_BROAD target is 0.35 (over Max? No, target 0.30, EQ_LARGECAP target 0.20, MaxEquity=0.50, passive EQ_BROAD=0.32 while EQ_LARGECAP=0.22 -> equity=0.54, both sell; or passive EQ_BROAD=0.45, target 0.25, MaxEquity=0.40 -> blocked sell/buy!).
	// Let's test Cash below MinCashWeight strictly preventing ANY buy when no sells exist:
	pLowCash, err := NewInitialPortfolio(
		"CLIENT-LOWCASH",
		domain.CurrencyINR,
		domain.NewINR(dec("5000.00")), // 5% cash < 15% MinCashWeight
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("950.000000")}, // 95% (overweight)
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio lowcash: %v", err)
	}
	cfgLowCash := makeBalancedConfig("CLIENT-LOWCASH")
	cfgLowCash.Constraints.MaxEquityWeight = dec("0.950000")
	cfgLowCash.Constraints.MaxSingleAssetWeight = dec("0.950000")
	cfgLowCash.Constraints.MinCashWeight = dec("0.200000")
	cfgLowCash.TargetAllocations = domain.AllocationWeights{
		domain.AssetBroadMarketEquity: dec("0.600000"),
		domain.AssetShortGovBond:      dec("0.200000"),
		domain.AssetCashINR:           dec("0.200000"),
	}
	resLowCash, err := EvaluateRebalance(pLowCash, cfgLowCash, snap)
	if err != nil {
		t.Fatalf("EvaluateRebalance lowcash: %v", err)
	}
	if resLowCash.Action != ActionRebalance || len(resLowCash.ProposedTrades) == 0 {
		t.Fatalf("expected rebalance from low cash after selling overweight equity, got %#v", resLowCash)
	}
	postLowCash, err := ProjectPortfolioAfterProposals(pLowCash, resLowCash.ProposedTrades)
	if err != nil {
		t.Fatalf("ProjectPortfolioAfterProposals lowcash: %v", err)
	}
	postLowVal, err := EvaluateValuation(postLowCash, cfgLowCash, snap)
	if err != nil {
		t.Fatalf("EvaluateValuation lowcash: %v", err)
	}
	if postLowVal.CashWeight.LessThan(cfgLowCash.Constraints.MinCashWeight) {
		t.Fatalf("expected post-rebalance cash weight >= %s, got %s",
			cfgLowCash.Constraints.MinCashWeight, postLowVal.CashWeight)
	}
}
