package compliance_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/storage/seed"
)

func buildConfigsAndPolicies(cs seed.ClientSeed) (portfolio.ClientPortfolioConfig, compliance.Policy) {
	restricted := make(map[domain.AssetID]string, len(cs.Restrictions.RestrictedAssets))
	for _, ra := range cs.Restrictions.RestrictedAssets {
		restricted[ra.AssetID] = ra.Reason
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

func TestRegression50SeededClientsPipelineReplayAndRace(t *testing.T) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}

	configs := make([]portfolio.ClientPortfolioConfig, len(ds.Clients))
	policies := make([]compliance.Policy, len(ds.Clients))
	portfolios := make([]domain.Portfolio, len(ds.Clients))
	for i, cs := range ds.Clients {
		cfg, pol := buildConfigsAndPolicies(cs)
		configs[i] = cfg
		policies[i] = pol
		p, err := portfolio.NewInitialPortfolio(cs.Client.ID, cs.Client.BaseCurrency, cs.InitialPortfolio.Cash, cs.InitialPortfolio.Positions)
		if err != nil {
			t.Fatalf("NewInitialPortfolio(%s): %v", cs.Client.ID, err)
		}
		portfolios[i] = p
	}

	portAgent, err := portfolio.NewPortfolioAgent(configs...)
	if err != nil {
		t.Fatalf("NewPortfolioAgent: %v", err)
	}
	riskAgent := risk.NewRiskAgent()
	compEng, err := compliance.NewDeterministicEngine("50-client-regression-v1")
	if err != nil {
		t.Fatalf("NewDeterministicEngine: %v", err)
	}

	runPipeline := func() (approvedCnt, rejectedCnt int, lastSnap market.MarketSnapshot, finalPortfolios []domain.Portfolio) {
		localPorts := append([]domain.Portfolio(nil), portfolios...)
		priorNAVs := make([][]domain.Money, len(localPorts))
		histSnaps := make([]market.MarketSnapshot, 0, 50)

		mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(
			seed.DefaultSeed, "COMP-50-REG", market.PresetFullCycle(),
		))
		if err != nil {
			t.Fatalf("NewMarketAgent: %v", err)
		}
		ctx := context.Background()

		for tick := 0; tick <= 45; tick++ {
			var snap market.MarketSnapshot
			if tick == 0 {
				snap = mkt.CurrentSnapshot()
			} else {
				snap, err = mkt.AdvanceTick(ctx)
				if err != nil {
					t.Fatalf("AdvanceTick(%d): %v", tick, err)
				}
			}
			lastSnap = snap
			histSnaps = append(histSnaps, snap)

			for i := range localPorts {
				evalRes, err := portAgent.Evaluate(ctx, localPorts[i], snap)
				if err != nil {
					t.Fatalf("tick %d Evaluate(%s): %v", tick, localPorts[i].ClientID, err)
				}
				proposals := evalRes.TradeProposals()
				if len(proposals) == 0 {
					val, err := portfolio.EvaluateValuation(localPorts[i], configs[i], snap)
					if err != nil {
						t.Fatalf("EvaluateValuation: %v", err)
					}
					priorNAVs[i] = append(priorNAVs[i], val.NAV)
					continue
				}

				batchRisk, err := riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{
					Portfolio:           localPorts[i],
					ClientConfig:        configs[i],
					Proposals:           proposals,
					Snapshot:            snap,
					PriorValuations:     priorNAVs[i],
					HistoricalSnapshots: histSnaps,
					RollingWindow:       20,
				})
				if err != nil {
					t.Fatalf("tick %d AssessBatch(%s): %v", tick, localPorts[i].ClientID, err)
				}

				decisions, err := compEng.EvaluateBatch(ctx, compliance.BatchCheckRequest{
					Portfolio:       localPorts[i],
					Policy:          policies[i],
					Proposals:       proposals,
					RiskAssessments: batchRisk.LegAssessments,
					Snapshot:        snap,
				})
				if err != nil {
					t.Fatalf("tick %d EvaluateBatch(%s): %v", tick, localPorts[i].ClientID, err)
				}
				if len(decisions) != len(proposals) {
					t.Fatalf("expected %d decisions, got %d", len(proposals), len(decisions))
				}

				// Verify every APPROVED decision passes VerifyApproval, and update running state only for approved trades.
				runningP := localPorts[i]
				approvedInTick := 0
				for j, dec := range decisions {
					if dec.IsApproved() {
						approvedCnt++
						approvedInTick++
						if err := compEng.VerifyApproval(dec, proposals[j], runningP, policies[i], snap); err != nil {
							t.Fatalf("VerifyApproval failed on tick %d client %s leg %d: %v", tick, localPorts[i].ClientID, j, err)
						}
						nextP, err := portfolio.ProjectPortfolioAfterProposals(runningP, []portfolio.ProposedTrade{evalRes.ProposedTrades[j]})
						if err != nil {
							t.Fatalf("ProjectPortfolioAfterProposals: %v", err)
						}
						runningP = nextP
					} else {
						rejectedCnt++
						if len(dec.ViolatedRules) == 0 {
							t.Fatalf("rejected decision missing ViolatedRules")
						}
					}
				}
				if approvedInTick > 0 {
					runningP.AccountVersion++
				}
				localPorts[i] = runningP
				val, err := portfolio.EvaluateValuation(localPorts[i], configs[i], snap)
				if err != nil {
					t.Fatalf("post Valuation: %v", err)
				}
				priorNAVs[i] = append(priorNAVs[i], val.NAV)
			}
		}
		return approvedCnt, rejectedCnt, lastSnap, localPorts
	}

	app1, rej1, snapA, portsA := runPipeline()
	app2, rej2, _, portsB := runPipeline()
	if app1 == 0 {
		t.Fatal("expected non-zero approved trades across 50-client regression")
	}
	if app1 != app2 || rej1 != rej2 {
		t.Fatalf("deterministic replay mismatch: (%d,%d) vs (%d,%d)", app1, rej1, app2, rej2)
	}
	for i := range portsA {
		if !portsA[i].Cash.Amount.Equal(portsB[i].Cash.Amount) || portsA[i].AccountVersion != portsB[i].AccountVersion {
			t.Fatalf("replay state divergence for client %d", i)
		}
	}

	// Concurrent 50-client Compliance check under WSL -race + FR-02 policy-change verification.
	ctx := context.Background()
	var wg sync.WaitGroup
	errCh := make(chan error, len(ds.Clients)*2)
	for round := 0; round < 2; round++ {
		for idx := range ds.Clients {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				// Evaluate modifying policy (reducing MaxEquityWeight to 0.000000) blocks Equity BUY dynamically (FR-02).
				if policies[i].MaxEquityWeight.IsZero() {
					return
				}
				prop := domain.TradeProposal{
					ProposalID:     "PROP-FR02-" + policies[i].ClientID,
					IdempotencyKey: "IDEM-FR02-" + policies[i].ClientID,
					ClientID:       policies[i].ClientID,
					Tick:           snapA.Tick(),
					AssetID:        domain.AssetBroadMarketEquity,
					Side:           domain.SideBuy,
					Quantity:       decimal.NewFromInt(10),
					ReferencePrice: func() domain.Money { mp, _ := snapA.Price(domain.AssetBroadMarketEquity); return mp.Price }(),
					Rationale:      "FR-02 dynamic policy tightening check",
				}
				tightCfg := configs[i].Clone()
				tightCfg.Constraints.MaxEquityWeight = decimal.Zero
				tightCfg.TargetAllocations = domain.AllocationWeights{domain.AssetCashINR: decimal.NewFromInt(1)}
				tightPol := policies[i].Clone()
				tightPol.MaxEquityWeight = decimal.Zero
				tightPol.Version++

				// Assess against a fresh cash-heavy portfolio for clean test signal.
				testP := ds.Clients[i].InitialPortfolio
				ra, err := riskAgent.Assess(ctx, risk.AssessmentInput{
					Portfolio:    testP,
					ClientConfig: tightCfg,
					Proposal:     prop,
					Snapshot:     snapA,
				})
				if err != nil {
					errCh <- err
					return
				}
				dec, err := compEng.Evaluate(ctx, compliance.CheckRequest{
					Portfolio:      testP,
					Policy:         tightPol,
					Proposal:       prop,
					RiskAssessment: ra,
					Snapshot:       snapA,
				})
				if err != nil {
					errCh <- err
					return
				}
				if dec.IsApproved() || !dec.HasViolation(compliance.RuleAssetClassBounds) {
					errCh <- errors.New("modified policy failed to block equity buy dynamically")
				}
			}(idx)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent FR-02 compliance test failed: %v", err)
	}
}
