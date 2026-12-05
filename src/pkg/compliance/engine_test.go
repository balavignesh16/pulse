package compliance

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
)

func dec(s string) decimal.Decimal {
	return decimal.RequireFromString(s)
}

func makeSnapshot(t *testing.T, tick int, overrides map[domain.AssetID]domain.Money) market.MarketSnapshot {
	t.Helper()
	ts, err := market.TimestampForTick(market.DefaultStartYear, tick)
	if err != nil {
		t.Fatalf("TimestampForTick(%d): %v", tick, err)
	}
	prices := market.DefaultInitialPrices()
	for id, m := range overrides {
		prices[id] = m
	}
	mpMap := make(map[domain.AssetID]domain.MarketPrice, len(prices))
	retMap := make(map[domain.AssetID]market.AssetReturnResult, len(prices))
	for id, m := range prices {
		mpMap[id] = domain.MarketPrice{AssetID: id, Tick: tick, Price: m}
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
		ScenarioID:    "COMP-TEST",
		PRNGVersion:   market.PRNGAlgorithmVersion,
	})
	if err != nil {
		t.Fatalf("NewMarketSnapshot: %v", err)
	}
	return snap
}

func makeClientAndPolicy(clientID string) (domain.Client, Policy, portfolio.ClientPortfolioConfig) {
	client := domain.Client{
		ID:           clientID,
		Name:         "Compliance Test Client",
		Objective:    domain.ObjectiveBalanced,
		RiskProfile:  domain.RiskBalanced,
		BaseCurrency: domain.CurrencyINR,
		HorizonTicks: 504,
	}
	feeSched := domain.FeeSchedule{
		RateBps:    dec("0"),
		MinimumFee: domain.NewINR(dec("0.00")),
	}
	restricted := map[domain.AssetID]string{domain.AssetGold: "client mandate excludes gold"}
	pol := NewPolicy(
		"POL-"+clientID,
		1,
		client,
		dec("0.500000"),   // MaxEquityWeight
		dec("0.100000"),   // MinCashWeight
		dec("0.500000"),   // MaxSingleAssetWeight
		dec("0.15000000"), // MaxDrawdownLimit
		dec("0.20000000"), // MaxAnnualVolatility
		feeSched,
		restricted,
	)
	cfg := portfolio.ClientPortfolioConfig{
		Client:      client,
		PortfolioID: "PORT-" + clientID,
		Constraints: portfolio.NewClientConstraints(
			dec("0.500000"), dec("0.100000"), dec("0.500000"),
			dec("0.15000000"), dec("0.20000000"), restricted,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.400000"),
			domain.AssetShortGovBond:      dec("0.400000"),
			domain.AssetCashINR:           dec("0.200000"),
		},
		RebalancePolicy: portfolio.RebalancePolicy{
			DriftThreshold:        dec("0.030000"),
			FeeSchedule:           feeSched,
			MinTradeNotional:      domain.NewINR(dec("10.00")),
			MaxFeeToNotionalRatio: dec("0.050000"),
			MaxTurnoverRatio:      dec("2.000000"),
		},
	}
	return client, pol, cfg
}

func assessWithRisk(
	t *testing.T,
	p domain.Portfolio,
	cfg portfolio.ClientPortfolioConfig,
	prop domain.TradeProposal,
	snap market.MarketSnapshot,
	prior []domain.Money,
	histSnaps []market.MarketSnapshot,
) risk.RiskAssessment {
	t.Helper()
	ra, err := risk.NewRiskAgent().Assess(context.Background(), risk.AssessmentInput{
		Portfolio:           p,
		ClientConfig:        cfg,
		Proposal:            prop,
		Snapshot:            snap,
		PriorValuations:     prior,
		HistoricalSnapshots: histSnaps,
	})
	if err != nil {
		t.Fatalf("risk.Assess: %v", err)
	}
	return ra
}

func TestPolicyValidationAndEngineConstructors(t *testing.T) {
	if _, err := NewEngine([]byte("too-short")); !errors.Is(err, ErrEngineUninitialized) {
		t.Fatalf("expected ErrEngineUninitialized on short key, got %v", err)
	}
	if _, err := NewDeterministicEngine("   "); !errors.Is(err, ErrEngineUninitialized) {
		t.Fatalf("expected ErrEngineUninitialized on blank seed, got %v", err)
	}

	_, validPol, _ := makeClientAndPolicy("CLIENT-POL")
	if err := validPol.Validate(); err != nil {
		t.Fatalf("expected valid policy, got %v", err)
	}
	if prohibited, _, err := validPol.IsAssetProhibited(domain.AssetMidCapEquity); err != nil || !prohibited {
		t.Fatalf("expected MidCapEquity (tier 4) prohibited for Balanced (max tier 3), got (%v, %v)", prohibited, err)
	}

	invalidCases := []struct {
		name   string
		mutate func(p *Policy)
	}{
		{"blank policy ID", func(p *Policy) { p.PolicyID = "" }},
		{"zero version", func(p *Policy) { p.Version = 0 }},
		{"negative effective tick", func(p *Policy) { p.EffectiveTick = -1 }},
		{"expiry before effective", func(p *Policy) { p.EffectiveTick = 10; p.ExpiresAtTick = 5 }},
		{"blank client ID", func(p *Policy) { p.ClientID = " " }},
		{"min equity > max equity", func(p *Policy) { p.MinEquityWeight = dec("0.600000") }},
		{"zero max single asset", func(p *Policy) { p.MaxSingleAssetWeight = dec("0") }},
		{"zero drawdown limit", func(p *Policy) { p.MaxDrawdownLimit = dec("0") }},
		{"zero volatility limit", func(p *Policy) { p.MaxAnnualVolatility = dec("0") }},
		{"zero order ratio", func(p *Policy) { p.MaxOrderNotionalRatio = dec("0") }},
		{"turnover > 2", func(p *Policy) { p.MaxTickTurnoverRatio = dec("2.000001") }},
		{"minimum sum > 1", func(p *Policy) { p.MinBondWeight = dec("0.950000"); p.MinCashWeight = dec("0.100000") }},
		{"restrict CASH_INR", func(p *Policy) { p.RestrictedAssets[domain.AssetCashINR] = "bad" }},
		{"restrict unknown asset", func(p *Policy) { p.RestrictedAssets[domain.AssetID("UNKNOWN")] = "bad" }},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			cp := validPol.Clone()
			tc.mutate(&cp)
			if err := cp.Validate(); !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("expected ErrInvalidPolicy, got %v", err)
			}
		})
	}
}

func TestBoundaryConditionsExactLimitPassVsOneBpsReject(t *testing.T) {
	ctx := context.Background()
	eng, err := NewDeterministicEngine("boundary-suite")
	if err != nil {
		t.Fatalf("NewDeterministicEngine: %v", err)
	}

	snap := makeSnapshot(t, 1, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})

	_, pol, cfg := makeClientAndPolicy("CLIENT-BND")
	// Portfolio starts with 20k ShortGovBond + 80k Cash = 100,000 NAV.
	baseP, _ := portfolio.NewInitialPortfolio("CLIENT-BND", domain.CurrencyINR, domain.NewINR(dec("80000.00")), map[domain.AssetID]domain.Position{
		domain.AssetShortGovBond: {AssetID: domain.AssetShortGovBond, Quantity: dec("200.000000")},
	})

	// 1. Exact single-asset & equity limit: Buy 500 EQ_BROAD (50k -> weight == 0.500000 == Max) -> APPROVED.
	propExact := domain.TradeProposal{
		ProposalID: "PROP-EXACT", IdempotencyKey: "IDEM-EXACT", ClientID: "CLIENT-BND", Tick: 1,
		AssetID: domain.AssetBroadMarketEquity, Side: domain.SideBuy, Quantity: dec("500.000000"),
		ReferencePrice: domain.NewINR(dec("100.0000")), Rationale: "exact limit",
	}
	raExact := assessWithRisk(t, baseP, cfg, propExact, snap, nil, nil)
	decExact, err := eng.Evaluate(ctx, CheckRequest{Portfolio: baseP, Policy: pol, Proposal: propExact, RiskAssessment: raExact, Snapshot: snap})
	if err != nil || !decExact.IsApproved() {
		t.Fatalf("expected exact limit pass, got (%#v, %v)", decExact, err)
	}

	// Verify cryptographic ApprovalToken binds cleanly.
	if err := eng.VerifyApproval(decExact, propExact, baseP, pol, snap); err != nil {
		t.Fatalf("VerifyApproval failed on legitimate decision: %v", err)
	}

	// 2. 1 bps over limit: Buy 500.10 EQ_BROAD (50,010 -> weight == 0.500100 > 0.500000) -> REJECTED!
	propOver := propExact
	propOver.ProposalID = "PROP-OVER"
	propOver.IdempotencyKey = "IDEM-OVER"
	propOver.Quantity = dec("500.100000")
	raOver := assessWithRisk(t, baseP, cfg, propOver, snap, nil, nil)
	decOver, err := eng.Evaluate(ctx, CheckRequest{Portfolio: baseP, Policy: pol, Proposal: propOver, RiskAssessment: raOver, Snapshot: snap})
	if err != nil {
		t.Fatalf("unexpected error on business rule rejection: %v", err)
	}
	if decOver.IsApproved() || decOver.Verdict != VerdictRejected || !decOver.HasViolation(RuleMaxSingleAsset) || !decOver.HasViolation(RuleAssetClassBounds) {
		t.Fatalf("expected rejection with MaxSingleAsset and AssetClassBounds at +1 bps, got %#v", decOver)
	}

	// 3. MinCashWeight boundary: MinCash = 0.100000 => Buy 700 EQ_BROAD (70k bond+eq limit bumped) leaves 10k cash = 0.100000 APPROVED,
	// whereas Buy 700.10 leaves 9,990 cash = 0.099900 REJECTED!
	polCash := pol.Clone()
	polCash.MaxEquityWeight = dec("0.800000")
	polCash.MaxSingleAssetWeight = dec("0.800000")
	cfgCash := cfg.Clone()
	cfgCash.Constraints.MaxEquityWeight = dec("0.800000")
	cfgCash.Constraints.MaxSingleAssetWeight = dec("0.800000")

	propCashExact := domain.TradeProposal{
		ProposalID: "PROP-CE", IdempotencyKey: "IDEM-CE", ClientID: "CLIENT-BND", Tick: 1,
		AssetID: domain.AssetBroadMarketEquity, Side: domain.SideBuy, Quantity: dec("700.000000"),
		ReferencePrice: domain.NewINR(dec("100.0000")), Rationale: "exact cash floor",
	}
	decCE, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: baseP, Policy: polCash, Proposal: propCashExact,
		RiskAssessment: assessWithRisk(t, baseP, cfgCash, propCashExact, snap, nil, nil), Snapshot: snap,
	})
	if err != nil || !decCE.IsApproved() {
		t.Fatalf("expected exact min_cash=0.100000 pass, got (%#v, %v)", decCE, err)
	}

	propCashBreach := propCashExact
	propCashBreach.ProposalID = "PROP-CB"
	propCashBreach.Quantity = dec("700.100000") // 0.099900 cash < 0.100000
	decCB, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: baseP, Policy: polCash, Proposal: propCashBreach,
		RiskAssessment: assessWithRisk(t, baseP, cfgCash, propCashBreach, snap, nil, nil), Snapshot: snap,
	})
	if err != nil || decCB.Verdict != VerdictRejected || !decCB.HasViolation(RuleMinCashReserve) {
		t.Fatalf("expected RuleMinCashReserve rejection at 0.099900, got (%#v, %v)", decCB, err)
	}

	// 4. Order size and cumulative tick turnover boundary checks.
	polTurn := pol.Clone()
	polTurn.MaxOrderNotionalRatio = dec("0.200000") // 20k
	polTurn.MaxTickTurnoverRatio = dec("0.300000")  // 30k cumulative
	propOrderOver := propExact
	propOrderOver.ProposalID = "PROP-ORD"
	propOrderOver.Quantity = dec("200.100000") // 20,010 > 20k
	decOrd, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: baseP, Policy: polTurn, Proposal: propOrderOver,
		RiskAssessment: raExact, Snapshot: snap,
	})
	// Note: raExact was computed for 500 not 200.1 -> caught upfront by RiskAssessmentMismatch unless matching RA is passed!
	if err == nil || !decOrd.HasViolation(RuleRiskAssessmentMismatch) {
		t.Fatalf("expected mismatch rejection for unpaired RiskAssessment, got (%#v, %v)", decOrd, err)
	}
	raOrderOver := assessWithRisk(t, baseP, cfg, propOrderOver, snap, nil, nil)
	decOrd, err = eng.Evaluate(ctx, CheckRequest{
		Portfolio: baseP, Policy: polTurn, Proposal: propOrderOver,
		RiskAssessment: raOrderOver, Snapshot: snap,
	})
	if err != nil || !decOrd.HasViolation(RuleMaxOrderSize) {
		t.Fatalf("expected RuleMaxOrderSize violation, got (%#v, %v)", decOrd, err)
	}
	propWithinOrder := propExact
	propWithinOrder.ProposalID = "PROP-TURN"
	propWithinOrder.Quantity = dec("150.000000") // 15k <= 20k order, but 15k + 16k prior = 31k > 30k turnover!
	decTurn, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: baseP, Policy: polTurn, Proposal: propWithinOrder,
		RiskAssessment:         assessWithRisk(t, baseP, cfg, propWithinOrder, snap, nil, nil),
		Snapshot:               snap,
		PriorTickGrossNotional: domain.NewINR(dec("16000.00")),
	})
	if err != nil || !decTurn.HasViolation(RuleMaxTurnover) {
		t.Fatalf("expected RuleMaxTurnover violation, got (%#v, %v)", decTurn, err)
	}
}

func TestAdversarialRogueProposalsCrashAndTokenTampering(t *testing.T) {
	ctx := context.Background()
	eng, _ := NewDeterministicEngine("adversarial-suite")
	otherEng, _ := NewDeterministicEngine("forged-attacker-key")
	_, pol, cfg := makeClientAndPolicy("CLIENT-ADV")

	s0 := makeSnapshot(t, 0, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s1 := makeSnapshot(t, 1, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("60.0000")), // -40% equity crash!
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	hist := []market.MarketSnapshot{s0, s1}
	priorPeak := []domain.Money{domain.NewINR(dec("100000.00"))}

	// Client starts with 600 EQ_BROAD (now worth 36k = 47.37%), 100 BOND (10k), 30k cash => NAV = 76,000 (-24% crash drawdown > 15% limit!).
	pCrash, _ := portfolio.NewInitialPortfolio("CLIENT-ADV", domain.CurrencyINR, domain.NewINR(dec("30000.00")), map[domain.AssetID]domain.Position{
		domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("600.000000")},
		domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Quantity: dec("100.000000")},
	})

	// 1. During active crash drawdown, BUY EQ_BROAD (even if within MaxEquity=50%) is REJECTED by Drawdown Guardrail!
	buyEq := domain.TradeProposal{
		ProposalID: "PROP-CBUY", IdempotencyKey: "IDEM-CBUY", ClientID: "CLIENT-ADV", Tick: 1,
		AssetID: domain.AssetBroadMarketEquity, Side: domain.SideBuy, Quantity: dec("30.000000"),
		ReferencePrice: domain.NewINR(dec("60.0000")), Rationale: "buy dip during crash",
	}
	decCrashBuy, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: pCrash, Policy: pol, Proposal: buyEq,
		RiskAssessment: assessWithRisk(t, pCrash, cfg, buyEq, s1, priorPeak, hist), Snapshot: s1,
	})
	if err != nil || decCrashBuy.IsApproved() || !decCrashBuy.HasViolation(RuleMaxDrawdownGuardrail) {
		t.Fatalf("expected crash equity BUY rejected by RuleMaxDrawdownGuardrail, got (%#v, %v)", decCrashBuy, err)
	}

	// 2. During active crash drawdown, risk-reducing SELL EQ_BROAD -> Cash is APPROVED!
	sellEq := domain.TradeProposal{
		ProposalID: "PROP-CSELL", IdempotencyKey: "IDEM-CSELL", ClientID: "CLIENT-ADV", Tick: 1,
		AssetID: domain.AssetBroadMarketEquity, Side: domain.SideSell, Quantity: dec("200.000000"),
		ReferencePrice: domain.NewINR(dec("60.0000")), Rationale: "de-risk equity during crash",
	}
	decCrashSell, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: pCrash, Policy: pol, Proposal: sellEq,
		RiskAssessment: assessWithRisk(t, pCrash, cfg, sellEq, s1, priorPeak, hist), Snapshot: s1,
	})
	if err != nil || !decCrashSell.IsApproved() {
		t.Fatalf("expected risk-reducing equity SELL during crash approved, got (%#v, %v)", decCrashSell, err)
	}

	// 3. Token verification against stale/tampered/forged states MUST fail closed!
	// 3a. Cash changed without bumping AccountVersion -> ErrStaleApproval!
	tamperedCashP := pCrash
	tamperedCashP.Cash = domain.NewINR(dec("30001.00"))
	if err := eng.VerifyApproval(decCrashSell, sellEq, tamperedCashP, pol, s1); !errors.Is(err, ErrStaleApproval) {
		t.Fatalf("expected ErrStaleApproval on cash drift, got %v", err)
	}
	// 3b. AccountVersion incremented -> ErrStaleApproval!
	bumpedVerP := pCrash
	bumpedVerP.AccountVersion = 1
	if err := eng.VerifyApproval(decCrashSell, sellEq, bumpedVerP, pol, s1); !errors.Is(err, ErrStaleApproval) {
		t.Fatalf("expected ErrStaleApproval on version increment, got %v", err)
	}
	// 3c. Policy version changed -> ErrStaleApproval!
	bumpedPol := pol.Clone()
	bumpedPol.Version = 2
	if err := eng.VerifyApproval(decCrashSell, sellEq, pCrash, bumpedPol, s1); !errors.Is(err, ErrStaleApproval) {
		t.Fatalf("expected ErrStaleApproval on policy version change, got %v", err)
	}
	// 3d. Tampered proposal quantity -> ErrInvalidApprovalToken!
	tamperedProp := sellEq
	tamperedProp.Quantity = dec("250.000000")
	if err := eng.VerifyApproval(decCrashSell, tamperedProp, pCrash, pol, s1); !errors.Is(err, ErrInvalidApprovalToken) {
		t.Fatalf("expected ErrInvalidApprovalToken on quantity tamper, got %v", err)
	}
	// 3e. Forged token signed by attacker key -> ErrInvalidApprovalToken!
	if err := otherEng.VerifyApproval(decCrashSell, sellEq, pCrash, pol, s1); !errors.Is(err, ErrInvalidApprovalToken) {
		t.Fatalf("expected ErrInvalidApprovalToken on foreign signer key, got %v", err)
	}

	// 4. Restricted asset & RiskTier rogue proposals blocked on BUY, allowed on SELL.
	buyGold := domain.TradeProposal{
		ProposalID: "PROP-GOLD", IdempotencyKey: "IDEM-GOLD", ClientID: "CLIENT-ADV", Tick: 1,
		AssetID: domain.AssetGold, Side: domain.SideBuy, Quantity: dec("5.000000"),
		ReferencePrice: domain.NewINR(dec("500.0000")), Rationale: "rogue gold buy",
	}
	decGold, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: pCrash, Policy: pol, Proposal: buyGold,
		RiskAssessment: assessWithRisk(t, pCrash, cfg, buyGold, s1, nil, nil), Snapshot: s1,
	})
	if err != nil || !decGold.HasViolation(RuleRestrictedAsset) {
		t.Fatalf("expected RuleRestrictedAsset on rogue GOLD buy, got (%#v, %v)", decGold, err)
	}

	buyMidCap := domain.TradeProposal{
		ProposalID: "PROP-MID", IdempotencyKey: "IDEM-MID", ClientID: "CLIENT-ADV", Tick: 1,
		AssetID: domain.AssetMidCapEquity, Side: domain.SideBuy, Quantity: dec("10.000000"),
		ReferencePrice: domain.NewINR(dec("80.0000")), Rationale: "unsuitable tier 4 buy",
	}
	decMid, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: pCrash, Policy: pol, Proposal: buyMidCap,
		RiskAssessment: assessWithRisk(t, pCrash, cfg, buyMidCap, s1, nil, nil), Snapshot: s1,
	})
	if err != nil || !decMid.HasViolation(RuleRiskTierUnsuitable) {
		t.Fatalf("expected RuleRiskTierUnsuitable on Balanced client buying tier-4 MidCap, got (%#v, %v)", decMid, err)
	}

	// 5. Fail-closed fault/context/stale policy checks always produce VerdictRejected.
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	decCancelled, err := eng.Evaluate(cancelledCtx, CheckRequest{Portfolio: pCrash, Policy: pol, Proposal: sellEq, Snapshot: s1})
	if !errors.Is(err, context.Canceled) || decCancelled.Verdict != VerdictRejected || !decCancelled.HasViolation(RuleContextInvalid) {
		t.Fatalf("expected fail-closed VerdictRejected on cancelled context, got (%#v, %v)", decCancelled, err)
	}

	inactivePol := pol.Clone()
	inactivePol.Active = false
	decStalePol, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCrash, Policy: inactivePol, Proposal: sellEq, Snapshot: s1})
	if !errors.Is(err, ErrInvalidRequest) || decStalePol.Verdict != VerdictRejected || !decStalePol.HasViolation(RuleInvalidOrStalePolicy) {
		t.Fatalf("expected fail-closed VerdictRejected on inactive policy, got (%#v, %v)", decStalePol, err)
	}
}

func TestVolatilityCeilingPassiveDriftR02AndFailClosedPaths(t *testing.T) {
	ctx := context.Background()
	eng, _ := NewDeterministicEngine("vol-passive-r02")
	_, pol, cfg := makeClientAndPolicy("CLIENT-VOL")

	// Build 4 volatile equity snapshots (+10%, -10%, +10%) to trigger MaxAnnualVolatility breach.
	s0 := makeSnapshot(t, 0, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("100.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s1 := makeSnapshot(t, 1, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("110.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s2 := makeSnapshot(t, 2, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("99.0000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	s3 := makeSnapshot(t, 3, map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(dec("108.9000")),
		domain.AssetShortGovBond:      domain.NewINR(dec("100.0000")),
	})
	hist := []market.MarketSnapshot{s0, s1, s2, s3}

	// No drawdown breach (prior peak below current), but huge pro-forma volatility!
	pCash, _ := portfolio.NewInitialPortfolio("CLIENT-VOL", domain.CurrencyINR, domain.NewINR(dec("100000.00")), nil)
	propVolBuy := domain.TradeProposal{
		ProposalID: "PROP-VBUY", IdempotencyKey: "IDEM-VBUY", ClientID: "CLIENT-VOL", Tick: 3,
		AssetID: domain.AssetBroadMarketEquity, Side: domain.SideBuy, Quantity: dec("300.000000"),
		ReferencePrice: domain.NewINR(dec("108.9000")), Rationale: "vol breach test",
	}
	decVolBuy, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: pCash, Policy: pol, Proposal: propVolBuy,
		RiskAssessment: assessWithRisk(t, pCash, cfg, propVolBuy, s3, nil, hist), Snapshot: s3,
	})
	if err != nil || decVolBuy.IsApproved() || !decVolBuy.HasViolation(RuleMaxAnnualVolatility) {
		t.Fatalf("expected RuleMaxAnnualVolatility rejection, got (%#v, %v)", decVolBuy, err)
	}

	// Clone isolation on rejected & approved decisions.
	clonedRej := decVolBuy.Clone()
	clonedRej.ViolatedRules[0].RuleCode = RuleMaxOrderSize
	if decVolBuy.HasViolation(RuleMaxOrderSize) {
		t.Fatal("decision Clone mutated original ViolatedRules")
	}

	// Passive single-asset drift breach: EQ_BROAD passively at 60% (> MaxSingle=50%, MaxEq=50%), SELL down 5% APPROVED!
	pPassiveOver, _ := portfolio.NewInitialPortfolio("CLIENT-VOL", domain.CurrencyINR, domain.NewINR(dec("40000.00")), map[domain.AssetID]domain.Position{
		domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("550.964187")}, // ~60,000
	})
	sellPassive := domain.TradeProposal{
		ProposalID: "PROP-PSV", IdempotencyKey: "IDEM-PSV", ClientID: "CLIENT-VOL", Tick: 3,
		AssetID: domain.AssetBroadMarketEquity, Side: domain.SideSell, Quantity: dec("100.000000"),
		ReferencePrice: domain.NewINR(dec("108.9000")), Rationale: "passive breach partial trim",
	}
	decPassiveSell, err := eng.Evaluate(ctx, CheckRequest{
		Portfolio: pPassiveOver, Policy: pol, Proposal: sellPassive,
		RiskAssessment: assessWithRisk(t, pPassiveOver, cfg, sellPassive, s3, nil, hist), Snapshot: s3,
	})
	if err != nil || !decPassiveSell.IsApproved() {
		t.Fatalf("expected passive overweight corrective SELL approved, got (%#v, %v)", decPassiveSell, err)
	}
	clonedApp := decPassiveSell.Clone()
	clonedApp.ApprovalToken.Signature = "tampered"
	if decPassiveSell.ApprovalToken.Signature == "tampered" {
		t.Fatal("decision Clone mutated original ApprovalToken")
	}

	// Additional fail-closed checks: nil engine, nil ctx, invalid proposal, mismatched client,
	// expired policy, stale snapshot, insufficient cash/holding, and tampered RiskAssessment.
	var nilEng *Engine
	if d, err := nilEng.Evaluate(ctx, CheckRequest{}); !errors.Is(err, ErrEngineUninitialized) || d.Verdict != VerdictRejected {
		t.Fatalf("nil engine must reject fail-closed: (%#v, %v)", d, err)
	}
	if d, err := eng.Evaluate(nil, CheckRequest{}); !errors.Is(err, ErrNilContext) || d.Verdict != VerdictRejected {
		t.Fatalf("nil ctx must reject fail-closed: (%#v, %v)", d, err)
	}

	// Mismatched client ID across proposal/portfolio.
	wrongID := propVolBuy
	wrongID.ClientID = "OTHER"
	if d, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCash, Policy: pol, Proposal: wrongID, Snapshot: s3}); !errors.Is(err, ErrInvalidRequest) || !d.HasViolation(RuleIdentityMismatch) {
		t.Fatalf("expected RuleIdentityMismatch, got (%#v, %v)", d, err)
	}

	// Expired policy.
	expiredPol := pol.Clone()
	expiredPol.ExpiresAtTick = 2
	if d, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCash, Policy: expiredPol, Proposal: propVolBuy, Snapshot: s3}); !errors.Is(err, ErrInvalidRequest) || !d.HasViolation(RuleInvalidOrStalePolicy) {
		t.Fatalf("expected expired policy rejection, got (%#v, %v)", d, err)
	}

	// Reference price mismatch & uninitialized snapshot.
	badPrice := propVolBuy
	badPrice.ReferencePrice = domain.NewINR(dec("50.0000"))
	if d, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCash, Policy: pol, Proposal: badPrice, Snapshot: s3}); !errors.Is(err, ErrInvalidRequest) || !d.HasViolation(RuleStaleOrInvalidMarket) {
		t.Fatalf("expected reference price mismatch rejection, got (%#v, %v)", d, err)
	}
	var zeroSnap market.MarketSnapshot
	if d, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCash, Policy: pol, Proposal: propVolBuy, Snapshot: zeroSnap}); !errors.Is(err, ErrInvalidRequest) || !d.HasViolation(RuleStaleOrInvalidMarket) {
		t.Fatalf("expected zero snapshot rejection, got (%#v, %v)", d, err)
	}

	// Insufficient cash BUY & oversell SELL.
	bigBuy := propVolBuy
	bigBuy.Quantity = dec("5000.000000")
	if d, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCash, Policy: pol, Proposal: bigBuy, Snapshot: s3}); !errors.Is(err, ErrInvalidRequest) || !d.HasViolation(RuleInsufficientCash) {
		t.Fatalf("expected RuleInsufficientCash, got (%#v, %v)", d, err)
	}
	overSell := propVolBuy
	overSell.Side = domain.SideSell
	overSell.Quantity = dec("1.000000")
	if d, err := eng.Evaluate(ctx, CheckRequest{Portfolio: pCash, Policy: pol, Proposal: overSell, Snapshot: s3}); !errors.Is(err, ErrInvalidRequest) || !d.HasViolation(RuleInsufficientHolding) {
		t.Fatalf("expected RuleInsufficientHolding, got (%#v, %v)", d, err)
	}

	// EvaluateBatch mismatch & rejected-leg non-advancement test.
	if _, err := eng.EvaluateBatch(ctx, BatchCheckRequest{
		Portfolio: pCash, Policy: pol,
		Proposals: []domain.TradeProposal{propVolBuy}, RiskAssessments: nil, Snapshot: s3,
	}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("expected ErrInvalidRequest on batch length mismatch, got %v", err)
	}
}
