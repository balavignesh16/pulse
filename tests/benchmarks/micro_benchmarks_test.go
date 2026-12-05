package benchmarks_test

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/storage/seed"
)

func buildBenchPolicyAndConfig(cs seed.ClientSeed) (portfolio.ClientPortfolioConfig, compliance.Policy) {
	restricted := make(map[domain.AssetID]string, len(cs.Restrictions.RestrictedAssets))
	for _, r := range cs.Restrictions.RestrictedAssets {
		restricted[r.AssetID] = r.Reason
	}
	rebalPol := portfolio.DefaultRebalancePolicy()
	cfg := portfolio.ClientPortfolioConfig{
		Client:      cs.Client,
		PortfolioID: cs.PortfolioID,
		Constraints: portfolio.NewClientConstraints(
			cs.Restrictions.MaxEquityWeight,
			cs.Restrictions.MinCashWeight,
			cs.Restrictions.MaxSingleAssetWeight,
			cs.Restrictions.MaxDrawdownLimit,
			cs.Restrictions.MaxAnnualVolatility,
			restricted,
		),
		TargetAllocations: cs.TargetAllocations,
		RebalancePolicy:   rebalPol,
	}
	pol := compliance.NewPolicy(
		"POL-"+cs.Client.ID,
		1,
		cs.Client,
		cs.Restrictions.MaxEquityWeight,
		cs.Restrictions.MinCashWeight,
		cs.Restrictions.MaxSingleAssetWeight,
		cs.Restrictions.MaxDrawdownLimit,
		cs.Restrictions.MaxAnnualVolatility,
		rebalPol.FeeSchedule,
		restricted,
	)
	return cfg, pol
}

func BenchmarkMarketGeneration504Ticks(b *testing.B) {
	cfg := market.DefaultGeneratorConfig(seed.DefaultSeed, "BENCH-MKT-504", market.PresetNormalGrowth())
	cfg.RegimeSchedule = nil
	mc := market.DefaultMarkovRegimeConfig()
	cfg.MarkovConfig = &mc
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mkt, err := market.NewMarketAgent(cfg)
		if err != nil {
			b.Fatalf("NewMarketAgent: %v", err)
		}
		for tick := 1; tick <= domain.SimulationTotalTicks; tick++ {
			if _, err := mkt.AdvanceTick(ctx); err != nil {
				b.Fatalf("AdvanceTick %d: %v", tick, err)
			}
		}
	}
}

func BenchmarkPortfolioEvaluateRebalance(b *testing.B) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		b.Fatalf("GenerateDefaultDataset: %v", err)
	}
	cs := ds.Clients[0]
	cfg, _ := buildBenchPolicyAndConfig(cs)
	agent, err := portfolio.NewPortfolioAgent(cfg)
	if err != nil {
		b.Fatalf("NewPortfolioAgent: %v", err)
	}
	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(seed.DefaultSeed, "BENCH-PORT", market.PresetNormalGrowth()))
	if err != nil {
		b.Fatalf("NewMarketAgent: %v", err)
	}
	snap := mkt.CurrentSnapshot()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := agent.Evaluate(ctx, cs.InitialPortfolio, snap); err != nil {
			b.Fatalf("Evaluate: %v", err)
		}
	}
}

func BenchmarkRiskAssess(b *testing.B) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		b.Fatalf("GenerateDefaultDataset: %v", err)
	}
	cs := ds.Clients[0]
	cfg, _ := buildBenchPolicyAndConfig(cs)
	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(seed.DefaultSeed, "BENCH-RISK", market.PresetNormalGrowth()))
	if err != nil {
		b.Fatalf("NewMarketAgent: %v", err)
	}
	ctx := context.Background()
	snaps := make([]market.MarketSnapshot, 0, 22)
	snaps = append(snaps, mkt.CurrentSnapshot())
	for t := 1; t <= 20; t++ {
		s, err := mkt.AdvanceTick(ctx)
		if err != nil {
			b.Fatalf("AdvanceTick: %v", err)
		}
		snaps = append(snaps, s)
	}
	snap := snaps[len(snaps)-1]
	px, _ := snap.Price(domain.AssetShortGovBond)
	prop := domain.TradeProposal{
		ProposalID:     "PROP-BENCH-RISK",
		IdempotencyKey: "IDEM-BENCH-RISK",
		ClientID:       cs.Client.ID,
		Tick:           snap.Tick(),
		AssetID:        domain.AssetShortGovBond,
		Side:           domain.SideBuy,
		Quantity:       decimal.NewFromInt(50),
		ReferencePrice: px.Price,
		Rationale:      "bench",
	}
	ra := risk.NewRiskAgent()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ra.Assess(ctx, risk.AssessmentInput{
			Portfolio:           cs.InitialPortfolio,
			ClientConfig:        cfg,
			Proposal:            prop,
			Snapshot:            snap,
			HistoricalSnapshots: snaps,
		}); err != nil {
			b.Fatalf("RiskAgent.Assess: %v", err)
		}
	}
}

func BenchmarkComplianceEvaluate(b *testing.B) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		b.Fatalf("GenerateDefaultDataset: %v", err)
	}
	cs := ds.Clients[0]
	cfg, pol := buildBenchPolicyAndConfig(cs)
	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(seed.DefaultSeed, "BENCH-COMP", market.PresetNormalGrowth()))
	if err != nil {
		b.Fatalf("NewMarketAgent: %v", err)
	}
	snap := mkt.CurrentSnapshot()
	px, _ := snap.Price(domain.AssetShortGovBond)
	prop := domain.TradeProposal{
		ProposalID:     "PROP-BENCH-COMP",
		IdempotencyKey: "IDEM-BENCH-COMP",
		ClientID:       cs.Client.ID,
		Tick:           snap.Tick(),
		AssetID:        domain.AssetShortGovBond,
		Side:           domain.SideBuy,
		Quantity:       decimal.NewFromInt(50),
		ReferencePrice: px.Price,
		Rationale:      "bench",
	}
	ctx := context.Background()
	ra, err := risk.NewRiskAgent().Assess(ctx, risk.AssessmentInput{
		Portfolio:    cs.InitialPortfolio,
		ClientConfig: cfg,
		Proposal:     prop,
		Snapshot:     snap,
	})
	if err != nil {
		b.Fatalf("RiskAgent.Assess: %v", err)
	}
	comp, err := compliance.NewEngine([]byte("pulse-task012-benchmark-hmac-key-32b!"))
	if err != nil {
		b.Fatalf("compliance.NewEngine: %v", err)
	}

	latencies := make([]time.Duration, 0, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		dec, err := comp.Evaluate(ctx, compliance.CheckRequest{
			Portfolio:      cs.InitialPortfolio,
			Policy:         pol,
			Proposal:       prop,
			RiskAssessment: ra,
			Snapshot:       snap,
		})
		latencies = append(latencies, time.Since(t0))
		if err != nil || !dec.IsApproved() {
			b.Fatalf("compliance.Evaluate failed: dec=%+v err=%v", dec, err)
		}
	}
	b.StopTimer()
	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p50 := latencies[len(latencies)*50/100]
		p95 := latencies[len(latencies)*95/100]
		p99 := latencies[len(latencies)*99/100]
		b.ReportMetric(float64(p50.Nanoseconds()), "p50_ns")
		b.ReportMetric(float64(p95.Nanoseconds()), "p95_ns")
		b.ReportMetric(float64(p99.Nanoseconds()), "p99_ns")
		_ = fmt.Sprintf("p50=%s p95=%s p99=%s", p50, p95, p99)
	}
}
