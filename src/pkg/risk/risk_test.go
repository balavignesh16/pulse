package risk

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
)

func dec(s string) decimal.Decimal {
	return decimal.RequireFromString(s)
}

func makeSnapshotAtTick(t *testing.T, tick int, overrides map[domain.AssetID]domain.Money) market.MarketSnapshot {
	t.Helper()
	ts, err := market.TimestampForTick(market.DefaultStartYear, tick)
	if err != nil {
		t.Fatalf("TimestampForTick(%d): %v", tick, err)
	}
	prices := market.DefaultInitialPrices()
	for k, v := range overrides {
		prices[k] = v
	}
	mpMap := make(map[domain.AssetID]domain.MarketPrice, len(prices))
	retMap := make(map[domain.AssetID]market.AssetReturnResult, len(prices))
	for id, money := range prices {
		mpMap[id] = domain.MarketPrice{AssetID: id, Tick: tick, Price: money}
		retMap[id] = market.AssetReturnResult{AssetID: id, Regime: market.RegimeNormal}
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
		Returns:       retMap,
		Seed:          20261204,
		ScenarioID:    "RISK-TEST",
		PRNGVersion:   market.PRNGAlgorithmVersion,
	})
	if err != nil {
		t.Fatalf("NewMarketSnapshot(%d): %v", tick, err)
	}
	return snap
}

func makeTestConfig(clientID string) portfolio.ClientPortfolioConfig {
	return portfolio.ClientPortfolioConfig{
		Client: domain.Client{
			ID:           clientID,
			Name:         "Risk Test Client",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: domain.SimulationTotalTicks,
		},
		PortfolioID: "PORT-" + clientID,
		Constraints: portfolio.NewClientConstraints(
			dec("0.600000"),
			dec("0.100000"),
			dec("0.500000"),
			dec("0.15000000"), // MaxDrawdownLimit = 15%
			dec("0.20000000"), // MaxAnnualVolatility = 20%
			map[domain.AssetID]string{domain.AssetGold: "mandate excludes gold"},
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.400000"),
			domain.AssetShortGovBond:      dec("0.400000"),
			domain.AssetCashINR:           dec("0.200000"),
		},
		RebalancePolicy: portfolio.DefaultRebalancePolicy(),
	}
}

func makeProposal(clientID string, tick int, assetID domain.AssetID, side domain.TradeSide, qty, price string) domain.TradeProposal {
	return domain.TradeProposal{
		ProposalID:     "PROP-" + clientID + "-" + string(assetID),
		IdempotencyKey: "IDEM-" + clientID + "-" + string(assetID),
		ClientID:       clientID,
		Tick:           tick,
		AssetID:        assetID,
		Side:           side,
		Quantity:       dec(qty),
		ReferencePrice: domain.NewINR(dec(price)),
		Rationale:      "risk unit test proposal",
	}
}

func TestHandComputedRealizedVolatilityAndDrawdown(t *testing.T) {
	ctx := context.Background()
	agent := NewRiskAgent()
	cfg := makeTestConfig("CLIENT-REF")

	// Market price at tick 3: EQ_BROAD = 100.0000, BOND_GOV_SHORT = 100.0000.
	snap := makeSnapshotAtTick(t, 3, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})

	// Portfolio current pre-trade NAV = 50000 cash + 500 * 100 EQ_BROAD = 100,000.00 INR.
	p, err := portfolio.NewInitialPortfolio(
		"CLIENT-REF",
		domain.CurrencyINR,
		domain.NewINR(dec("50000.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("500.000000")},
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}

	// Prior valuations: Peak 125,000.00 -> Trough 95,000.00 -> 105,000.00, current pre-trade 100,000.00.
	// Period returns:
	//   r1 = (95000 - 125000) / 125000 = -0.24000000
	//   r2 = (105000 - 95000) / 95000  = +0.10526316
	//   r3 = (100000 - 105000) / 105000 = -0.04761905
	// Running peak = 125,000.00; MaxDrawdown = (125000 - 95000)/125000 = 0.24000000 (24%);
	// CurrentDrawdown = (125000 - 100000)/125000 = 0.20000000 (20%);
	// CumulativeReturn = (100000 - 125000)/125000 = -0.20000000 (-20%).
	prior := []domain.Money{
		domain.NewINR(dec("125000.00")),
		domain.NewINR(dec("95000.00")),
		domain.NewINR(dec("105000.00")),
	}

	// Sell 200 EQ_BROAD (gross 20,000, fee 20.00 => post NAV = 99,980.00).
	prop := makeProposal("CLIENT-REF", 3, domain.AssetBroadMarketEquity, domain.SideSell, "200.000000", "100.0000")
	res, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:       p,
		ClientConfig:    cfg,
		Proposal:        prop,
		Snapshot:        snap,
		PriorValuations: prior,
	})
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if res.PreTrade.VolatilityMethod != MethodRealizedNAV || !res.PreTrade.VolatilityAvailable {
		t.Fatalf("expected realized NAV volatility, got %#v", res.PreTrade.VolatilityMethod)
	}
	if !res.PreTrade.Drawdown.MaxDrawdown.Equal(dec("0.24000000")) {
		t.Fatalf("PreTrade MaxDrawdown = %s, want 0.24000000", res.PreTrade.Drawdown.MaxDrawdown)
	}
	if !res.PreTrade.CurrentDrawdown.Equal(dec("0.20000000")) {
		t.Fatalf("PreTrade CurrentDrawdown = %s, want 0.20000000", res.PreTrade.CurrentDrawdown)
	}
	if !res.PreTrade.CumulativeReturn.Equal(dec("-0.20000000")) {
		t.Fatalf("PreTrade CumulativeReturn = %s, want -0.20000000", res.PreTrade.CumulativeReturn)
	}

	// Independent calculation of PreTrade sample volatility on [-0.24, 0.10526316, -0.04761905]:
	r1 := dec("-0.24000000")
	r2 := dec("10000").DivRound(dec("95000"), 16).RoundBank(8)
	r3 := dec("-5000").DivRound(dec("105000"), 16).RoundBank(8)
	mean := r1.Add(r2).Add(r3).DivRound(dec("3"), 16)
	varSum := r1.Sub(mean).Mul(r1.Sub(mean)).Add(r2.Sub(mean).Mul(r2.Sub(mean))).Add(r3.Sub(mean).Mul(r3.Sub(mean)))
	sampleVar := varSum.DivRound(dec("2"), 16)
	perVol, _ := domain.DecimalSqrt(sampleVar)
	annFactor, _ := domain.DecimalSqrt(dec("252"))
	expectedAnnVol := domain.RoundMetric(perVol.Mul(annFactor))
	if !res.PreTrade.Volatility.AnnualizedVolatility.Equal(expectedAnnVol) {
		t.Fatalf("AnnualizedVolatility = %s, independent hand-calc = %s",
			res.PreTrade.Volatility.AnnualizedVolatility, expectedAnnVol)
	}

	// Verify PostTrade NAV = 99980.00 (100000 - 20 INR fee), EQ_BROAD = 30000 / 99980 = 0.300060,
	// Cash = 69980 / 99980 = 0.699940, CurrentDrawdown = (125000 - 99980)/125000 = 0.20016000.
	if res.FeeCost.Fee.Amount.StringFixed(2) != "20.00" {
		t.Fatalf("Fee = %s, want 20.00", res.FeeCost.Fee.Amount.StringFixed(2))
	}
	if res.PostTrade.Exposure.NAV.Amount.StringFixed(2) != "99980.00" {
		t.Fatalf("PostTrade NAV = %s, want 99980.00", res.PostTrade.Exposure.NAV.Amount.StringFixed(2))
	}
	if !res.PostTrade.CurrentDrawdown.Equal(dec("0.20016000")) {
		t.Fatalf("PostTrade CurrentDrawdown = %s, want 0.20016000", res.PostTrade.CurrentDrawdown)
	}
	if !res.IsRiskReducing {
		t.Fatal("expected selling equity from 50% down to ~30% to be classified IsRiskReducing=true")
	}
	if !res.HasBreach(FlagCurrentDrawdownBreach) || !res.HasBreach(FlagMaxDrawdownBreach) || !res.HasBreach(FlagVolatilityBreach) {
		t.Fatalf("expected drawdown & volatility breaches to be flagged, got %#v", res.PostTradeFlags)
	}

	// Verify RollingWindow = 2 restricts realized returns to [r2, r3] & DrawdownWindow = 2 restricts peak to [105000, 100000].
	resWindow, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:       p,
		ClientConfig:    cfg,
		Proposal:        prop,
		Snapshot:        snap,
		PriorValuations: prior,
		RollingWindow:   2,
		DrawdownWindow:  2,
	})
	if err != nil {
		t.Fatalf("Assess with windows: %v", err)
	}
	if resWindow.PreTrade.ReturnObservations != 2 {
		t.Fatalf("expected 2 return observations under RollingWindow=2, got %d", resWindow.PreTrade.ReturnObservations)
	}
	// DrawdownWindow=2 has [105000, 100000] => (105000-100000)/105000 = 0.04761905 < 15% limit!
	if !resWindow.PreTrade.Drawdown.MaxDrawdown.Equal(dec("0.04761905")) {
		t.Fatalf("windowed MaxDrawdown = %s, want 0.04761905", resWindow.PreTrade.Drawdown.MaxDrawdown)
	}
	if resWindow.HasBreach(FlagMaxDrawdownBreach) {
		t.Fatal("did not expect historical MaxDrawdown breach inside 2-tick DrawdownWindow")
	}
}

func TestProFormaSnapshotVolatilityAndCrashRiskClassification(t *testing.T) {
	ctx := context.Background()
	agent := NewRiskAgent()
	cfg := makeTestConfig("CLIENT-PF")

	// Build 4 snapshots [0..3] where EQ_BROAD alternates +10%, -10%, +10% (high volatility!)
	// while BOND_GOV_SHORT stays stable at 100.0000 (0% volatility).
	s0 := makeSnapshotAtTick(t, 0, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s1 := makeSnapshotAtTick(t, 1, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("110.0000")), // +10%
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s2 := makeSnapshotAtTick(t, 2, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("99.0000")), // -10%
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s3 := makeSnapshotAtTick(t, 3, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("108.9000")), // +10% (still down ~40% vs crash peak if prior drawdown is high)
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	histSnaps := []market.MarketSnapshot{s0, s1, s2, s3}

	// Scenario A: Client starts 100% Cash and proposes buying ~40% EQ_BROAD -> Pro-Forma Vol jumps from 0 to huge!
	pCash, _ := portfolio.NewInitialPortfolio("CLIENT-PF", domain.CurrencyINR, domain.NewINR(dec("108900.00")), nil)
	buyEq := makeProposal("CLIENT-PF", 3, domain.AssetBroadMarketEquity, domain.SideBuy, "400.000000", "108.9000")
	resBuy, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:           pCash,
		ClientConfig:        cfg,
		Proposal:            buyEq,
		Snapshot:            s3,
		PriorValuations:     []domain.Money{domain.NewINR(dec("200000.00")), domain.NewINR(dec("150000.00")), domain.NewINR(dec("108900.00"))}, // active crash drawdown!
		HistoricalSnapshots: histSnaps,
	})
	if err != nil {
		t.Fatalf("Assess BUY equity: %v", err)
	}
	if resBuy.PostTrade.VolatilityMethod != MethodProFormaSnapshots || !resBuy.PostTrade.VolatilityAvailable {
		t.Fatalf("expected ProForma snapshot volatility, got %s", resBuy.PostTrade.VolatilityMethod)
	}
	if !resBuy.PreTrade.Volatility.AnnualizedVolatility.IsZero() {
		t.Fatalf("expected 0 pre-trade pro-forma vol for 100%% cash, got %s", resBuy.PreTrade.Volatility.AnnualizedVolatility)
	}
	if !resBuy.DeltaAnnualVolatility.IsPositive() || !resBuy.HasBreach(FlagVolatilityBreach) {
		t.Fatalf("expected positive delta vol and volatility breach on equity buy during volatile period, delta=%s flags=%#v",
			resBuy.DeltaAnnualVolatility, resBuy.PostTradeFlags)
	}
	if resBuy.IsRiskReducing {
		t.Fatal("equity BUY during crash/high-vol must NOT be classified IsRiskReducing=true")
	}

	// Scenario B: Client holds high equity during crash and proposes SELL EQ_BROAD -> IsRiskReducing=true, DeltaAnnualVolatility < 0!
	pLong, _ := portfolio.NewInitialPortfolio(
		"CLIENT-PF",
		domain.CurrencyINR,
		domain.NewINR(dec("65340.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("400.000000")},
		},
	)
	sellEq := makeProposal("CLIENT-PF", 3, domain.AssetBroadMarketEquity, domain.SideSell, "300.000000", "108.9000")
	resSell, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:           pLong,
		ClientConfig:        cfg,
		Proposal:            sellEq,
		Snapshot:            s3,
		PriorValuations:     []domain.Money{domain.NewINR(dec("200000.00")), domain.NewINR(dec("150000.00")), domain.NewINR(dec("115000.00"))},
		HistoricalSnapshots: []market.MarketSnapshot{s0, s1, s2}, // Verify omitting final current snapshot (ending at tick 2) auto-appends s3!
	})
	if err != nil {
		t.Fatalf("Assess SELL equity: %v", err)
	}
	if !resSell.DeltaAnnualVolatility.IsNegative() || !resSell.DeltaEquityWeight.IsNegative() {
		t.Fatalf("expected negative deltaVol and deltaEq on sell, got vol=%s eq=%s", resSell.DeltaAnnualVolatility, resSell.DeltaEquityWeight)
	}
	if !resSell.IsRiskReducing {
		t.Fatal("selling high-vol equity during crash must be classified IsRiskReducing=true")
	}
}

func TestExactThresholdBoundariesAndCategoryConcentrationFlags(t *testing.T) {
	ctx := context.Background()
	agent := NewRiskAgent()
	snap := makeSnapshotAtTick(t, 1, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})

	cfg := makeTestConfig("CLIENT-BND")
	cfg.Constraints.MinBondWeight = dec("0.200000")
	cfg.Constraints.MaxEquityWeight = dec("0.500000")
	cfg.Constraints.MaxSingleAssetWeight = dec("0.500000")
	cfg.Constraints.MinCashWeight = dec("0.100000")
	cfg.RebalancePolicy.FeeSchedule = domain.FeeSchedule{RateBps: dec("0"), MinimumFee: domain.NewINR(dec("0.00"))}

	// Target check requires compliant target allocations; hold cash/bond cleanly.
	cfg.TargetAllocations = domain.AllocationWeights{
		domain.AssetBroadMarketEquity: dec("0.400000"),
		domain.AssetShortGovBond:      dec("0.400000"),
		domain.AssetCashINR:           dec("0.200000"),
	}

	// Exact equality test: After buying 500 EQ_BROAD (50k) with 20k bond + 30k cash => EQ=0.500000, MaxSingle=0.500000, Bond=0.200000, Cash=0.300000 => ZERO breaches!
	pExact, _ := portfolio.NewInitialPortfolio(
		"CLIENT-BND",
		domain.CurrencyINR,
		domain.NewINR(dec("80000.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetShortGovBond: {AssetID: domain.AssetShortGovBond, Quantity: dec("200.000000")},
		},
	)
	propExact := makeProposal("CLIENT-BND", 1, domain.AssetBroadMarketEquity, domain.SideBuy, "500.000000", "100.0000")
	resExact, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:    pExact,
		ClientConfig: cfg,
		Proposal:     propExact,
		Snapshot:     snap,
	})
	if err != nil {
		t.Fatalf("Assess exact boundary: %v", err)
	}
	if resExact.PostTradeBreached || len(resExact.BreachFlags()) != 0 {
		t.Fatalf("expected 0 breaches at exact limits, got %#v", resExact.BreachFlags())
	}
	if !resExact.WithinAllThresholds() {
		t.Fatal("expected WithinAllThresholds=true at exact limits")
	}

	// 1 micro-step / 1 bps over SingleAsset & Equity limit: buy 501 EQ_BROAD (weight 0.501000 > 0.500000) -> flags SingleAsset & Equity!
	propOver := makeProposal("CLIENT-BND", 1, domain.AssetBroadMarketEquity, domain.SideBuy, "501.000000", "100.0000")
	resOver, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:    pExact,
		ClientConfig: cfg,
		Proposal:     propOver,
		Snapshot:     snap,
	})
	if err != nil {
		t.Fatalf("Assess 10 bps over limit: %v", err)
	}
	if !resOver.HasBreach(FlagSingleAssetConcentration) || !resOver.HasBreach(FlagEquityExposureBreach) {
		t.Fatalf("expected single-asset and equity breaches, got %#v", resOver.BreachFlags())
	}

	// Cash floor breach + restricted asset exposure breach.
	buyGold := makeProposal("CLIENT-BND", 1, domain.AssetGold, domain.SideBuy, "150.000000", "500.0000") // 75k of 80k cash -> cash becomes 5% < 10%, GOLD restricted!
	resRestricted, err := agent.Assess(ctx, AssessmentInput{
		Portfolio:    pExact,
		ClientConfig: cfg,
		Proposal:     buyGold,
		Snapshot:     snap,
	})
	if err != nil {
		t.Fatalf("Assess restricted+cash: %v", err)
	}
	if !resRestricted.HasBreach(FlagRestrictedAssetExposure) || !resRestricted.HasBreach(FlagCashFloorBreach) {
		t.Fatalf("expected restricted asset and cash floor breaches, got %#v", resRestricted.BreachFlags())
	}
}

func TestFailClosedSnapshotsErrorsAndBatchAtomicity(t *testing.T) {
	ctx := context.Background()
	agent := NewRiskAgent()
	cfg := makeTestConfig("CLIENT-FAIL")
	p, _ := portfolio.NewInitialPortfolio("CLIENT-FAIL", domain.CurrencyINR, domain.NewINR(dec("50000.00")), map[domain.AssetID]domain.Position{
		domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("100.000000")},
	})
	snap1 := makeSnapshotAtTick(t, 1, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
	})
	validProp := makeProposal("CLIENT-FAIL", 1, domain.AssetBroadMarketEquity, domain.SideBuy, "10.000000", "100.0000")

	// Nil agent, nil ctx, cancelled ctx.
	var nilAgent *RiskAgent
	if _, err := nilAgent.Assess(ctx, AssessmentInput{}); !errors.Is(err, ErrAgentUninitialized) {
		t.Fatalf("expected ErrAgentUninitialized, got %v", err)
	}
	if _, err := agent.Assess(nil, AssessmentInput{}); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext, got %v", err)
	}
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := agent.Assess(cancelledCtx, AssessmentInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Uninitialized snapshot, stale tick, mismatched price, bad windows, insufficient cash/holding.
	var uninit market.MarketSnapshot
	if _, err := agent.Assess(ctx, AssessmentInput{Portfolio: p, ClientConfig: cfg, Proposal: validProp, Snapshot: uninit}); !errors.Is(err, ErrInvalidMarketSnapshot) {
		t.Fatalf("expected ErrInvalidMarketSnapshot, got %v", err)
	}

	staleProp := validProp
	staleProp.Tick = 0
	if _, err := agent.Assess(ctx, AssessmentInput{Portfolio: p, ClientConfig: cfg, Proposal: staleProp, Snapshot: snap1}); !errors.Is(err, ErrStaleOrMismatchedSnapshot) {
		t.Fatalf("expected ErrStaleOrMismatchedSnapshot, got %v", err)
	}

	wrongPriceProp := validProp
	wrongPriceProp.ReferencePrice = domain.NewINR(dec("99.9900"))
	if _, err := agent.Assess(ctx, AssessmentInput{Portfolio: p, ClientConfig: cfg, Proposal: wrongPriceProp, Snapshot: snap1}); !errors.Is(err, ErrReferencePriceMismatch) {
		t.Fatalf("expected ErrReferencePriceMismatch, got %v", err)
	}

	if _, err := agent.Assess(ctx, AssessmentInput{Portfolio: p, ClientConfig: cfg, Proposal: validProp, Snapshot: snap1, RollingWindow: 1}); !errors.Is(err, ErrInvalidRiskInput) {
		t.Fatalf("expected ErrInvalidRiskInput on RollingWindow=1, got %v", err)
	}

	oversizedBuy := makeProposal("CLIENT-FAIL", 1, domain.AssetBroadMarketEquity, domain.SideBuy, "600.000000", "100.0000")
	if _, err := agent.Assess(ctx, AssessmentInput{Portfolio: p, ClientConfig: cfg, Proposal: oversizedBuy, Snapshot: snap1}); !errors.Is(err, ErrInsufficientCash) {
		t.Fatalf("expected ErrInsufficientCash, got %v", err)
	}

	oversizedSell := makeProposal("CLIENT-FAIL", 1, domain.AssetBroadMarketEquity, domain.SideSell, "200.000000", "100.0000")
	if _, err := agent.Assess(ctx, AssessmentInput{Portfolio: p, ClientConfig: cfg, Proposal: oversizedSell, Snapshot: snap1}); !errors.Is(err, ErrInsufficientHolding) {
		t.Fatalf("expected ErrInsufficientHolding, got %v", err)
	}

	// Non-contiguous historical snapshots fail closed.
	s0 := makeSnapshotAtTick(t, 0, nil)
	s2 := makeSnapshotAtTick(t, 2, nil)
	if _, err := agent.Assess(ctx, AssessmentInput{
		Portfolio: p, ClientConfig: cfg, Proposal: validProp, Snapshot: s2,
		HistoricalSnapshots: []market.MarketSnapshot{s0, s2},
	}); !errors.Is(err, ErrStaleOrMismatchedSnapshot) {
		t.Fatalf("expected ErrStaleOrMismatchedSnapshot on gap 0->2, got %v", err)
	}

	// AssessBatch sequential dependency (SELL generates cash for subsequent BUY) & failure atomicity.
	sellLeg := makeProposal("CLIENT-FAIL", 1, domain.AssetBroadMarketEquity, domain.SideSell, "50.000000", "100.0000") // +4990 net -> cash ~54,990
	buyLeg := makeProposal("CLIENT-FAIL", 1, domain.AssetShortGovBond, domain.SideBuy, "520.000000", "100.0000")       // needs 52,000 + 52 fee > initial 50,000, succeeds after SELL!
	batchRes, err := agent.AssessBatch(ctx, BatchAssessmentInput{
		Portfolio:    p,
		ClientConfig: cfg,
		Proposals:    []domain.TradeProposal{sellLeg, buyLeg},
		Snapshot:     snap1,
	})
	if err != nil {
		t.Fatalf("AssessBatch sequential sell->buy: %v", err)
	}
	if len(batchRes.LegAssessments) != 2 {
		t.Fatalf("expected 2 leg assessments, got %d", len(batchRes.LegAssessments))
	}
	// Verify original p untouched!
	if !p.Cash.Amount.Equal(dec("50000.00")) || !p.Positions[domain.AssetBroadMarketEquity].Quantity.Equal(dec("100.000000")) {
		t.Fatalf("AssessBatch mutated caller portfolio: %#v", p)
	}

	// Failing leg 2 in AssessBatch rejects entire batch without mutating p.
	if _, err := agent.AssessBatch(ctx, BatchAssessmentInput{
		Portfolio:    p,
		ClientConfig: cfg,
		Proposals:    []domain.TradeProposal{sellLeg, oversizedBuy},
		Snapshot:     snap1,
	}); !errors.Is(err, ErrInsufficientCash) {
		t.Fatalf("expected ErrInsufficientCash in failed batch, got %v", err)
	}

	// Empty AssessBatch evaluates initial state cleanly without proposals.
	emptyBatch, err := agent.AssessBatch(ctx, BatchAssessmentInput{
		Portfolio:    p,
		ClientConfig: cfg,
		Proposals:    nil,
		Snapshot:     snap1,
	})
	if err != nil {
		t.Fatalf("empty AssessBatch: %v", err)
	}
	if len(emptyBatch.LegAssessments) != 0 || !emptyBatch.FinalPostTrade.Exposure.NAV.Amount.Equal(emptyBatch.InitialPreTrade.Exposure.NAV.Amount) {
		t.Fatalf("unexpected empty AssessBatch result: %#v", emptyBatch)
	}

	// AssessState nil/cancelled/bad-window/bad-prior-valuation error paths.
	var badAgent *RiskAgent
	if _, _, err := badAgent.AssessState(ctx, p, cfg, snap1, nil, 0, 0); !errors.Is(err, ErrAgentUninitialized) {
		t.Fatalf("expected ErrAgentUninitialized on AssessState, got %v", err)
	}
	if _, _, err := agent.AssessState(nil, p, cfg, snap1, nil, 0, 0); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext on AssessState, got %v", err)
	}
	if _, _, err := agent.AssessState(cancelledCtx, p, cfg, snap1, nil, 0, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on AssessState, got %v", err)
	}
	if _, _, err := agent.AssessState(ctx, p, cfg, snap1, nil, 0, -1); !errors.Is(err, ErrInvalidRiskInput) {
		t.Fatalf("expected ErrInvalidRiskInput on negative DrawdownWindow, got %v", err)
	}
	badPrior := []domain.Money{domain.NewINR(dec("0.00"))}
	if _, _, err := agent.AssessState(ctx, p, cfg, snap1, badPrior, 0, 0); !errors.Is(err, ErrInvalidRiskInput) {
		t.Fatalf("expected ErrInvalidRiskInput on zero prior[0], got %v", err)
	}

	// Verify category minimum breach flag (below MinBondWeight).
	minBondCfg := cfg.Clone()
	minBondCfg.Constraints.MinBondWeight = dec("0.200000")
	_, minFlags, err := agent.AssessState(ctx, p, minBondCfg, snap1, nil, 0, 0)
	if err != nil {
		t.Fatalf("AssessState min bond breach: %v", err)
	}
	sawBondMin := false
	for _, f := range minFlags {
		if f.Code == FlagBondExposureBreach && f.Severity == SeverityBreach {
			sawBondMin = true
		}
	}
	if !sawBondMin {
		t.Fatalf("expected FlagBondExposureBreach when 0 bond vs MinBondWeight 0.20, got %#v", minFlags)
	}
}
