package risk_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/storage/seed"
)

func configFromSeed(cs seed.ClientSeed) portfolio.ClientPortfolioConfig {
	restricted := make(map[domain.AssetID]string, len(cs.Restrictions.RestrictedAssets))
	for _, ra := range cs.Restrictions.RestrictedAssets {
		restricted[ra.AssetID] = ra.Reason
	}
	return portfolio.ClientPortfolioConfig{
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
		RebalancePolicy:   portfolio.DefaultRebalancePolicy(),
	}
}

func TestRegressionRiskAcross50SeededClientsDeterminismAndRace(t *testing.T) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}

	configs := make([]portfolio.ClientPortfolioConfig, len(ds.Clients))
	portfolios := make([]domain.Portfolio, len(ds.Clients))
	priorNAVs := make([][]domain.Money, len(ds.Clients))
	for i, cs := range ds.Clients {
		configs[i] = configFromSeed(cs)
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

	mktAgent, err := market.NewMarketAgent(market.DefaultGeneratorConfig(
		seed.DefaultSeed, "RISK-REG-50", market.PresetFullCycle(),
	))
	if err != nil {
		t.Fatalf("NewMarketAgent: %v", err)
	}

	ctx := context.Background()
	histSnaps := make([]market.MarketSnapshot, 0, 65)

	// Step through 60 ticks across NORMAL/WHIPSAW/CRASH transitions and verify end-to-end
	// TASK-003 -> TASK-005 -> TASK-006 -> TASK-007 consistency.
	const simTicks = 60
	var lastSnap market.MarketSnapshot
	for tick := 0; tick <= simTicks; tick++ {
		var snap market.MarketSnapshot
		if tick == 0 {
			snap = mktAgent.CurrentSnapshot()
		} else {
			snap, err = mktAgent.AdvanceTick(ctx)
			if err != nil {
				t.Fatalf("AdvanceTick(%d): %v", tick, err)
			}
		}
		lastSnap = snap
		histSnaps = append(histSnaps, snap)

		for i := range portfolios {
			evalRes, err := portAgent.Evaluate(ctx, portfolios[i], snap)
			if err != nil {
				t.Fatalf("tick %d Evaluate(%s): %v", tick, portfolios[i].ClientID, err)
			}

			proposals := evalRes.TradeProposals()
			batchRes, err := riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{
				Portfolio:           portfolios[i],
				ClientConfig:        configs[i],
				Proposals:           proposals,
				Snapshot:            snap,
				PriorValuations:     priorNAVs[i],
				HistoricalSnapshots: histSnaps,
				RollingWindow:       20,
			})
			if err != nil {
				t.Fatalf("tick %d AssessBatch(%s): %v", tick, portfolios[i].ClientID, err)
			}

			// Verify independently calculated fee & projected NAV parity against TASK-006.
			if len(proposals) > 0 {
				if !batchRes.TotalEstimatedFee.Amount.Equal(evalRes.TotalEstimatedFees.Amount) {
					t.Fatalf("tick %d client %s fee mismatch: risk=%s portfolio=%s",
						tick, portfolios[i].ClientID, batchRes.TotalEstimatedFee.Amount, evalRes.TotalEstimatedFees.Amount)
				}
				if !batchRes.FinalPostTrade.Exposure.NAV.Amount.Equal(evalRes.ProjectedPostNAV.Amount) {
					t.Fatalf("tick %d client %s post NAV mismatch: risk=%s portfolio=%s",
						tick, portfolios[i].ClientID, batchRes.FinalPostTrade.Exposure.NAV.Amount, evalRes.ProjectedPostNAV.Amount)
				}
				// Verify individual assessment Clone isolation.
				cloned := batchRes.LegAssessments[0].Clone()
				if cloned.ProposalID != batchRes.LegAssessments[0].ProposalID {
					t.Fatal("RiskAssessment.Clone() mismatched ProposalID")
				}

				nextP, err := portfolio.ProjectPortfolioAfterProposals(portfolios[i], evalRes.ProposedTrades)
				if err != nil {
					t.Fatalf("ProjectPortfolioAfterProposals(%s): %v", portfolios[i].ClientID, err)
				}
				nextP.AccountVersion++
				portfolios[i] = nextP
				priorNAVs[i] = append(priorNAVs[i], batchRes.FinalPostTrade.Exposure.NAV)
			} else {
				priorNAVs[i] = append(priorNAVs[i], evalRes.Valuation.NAV)
			}
		}
	}

	// Verify concurrent state monitoring (AssessState) across all 50 clients under -race + deterministic replay.
	baselineVols := make([]decimal.Decimal, len(portfolios))
	for i := range portfolios {
		m, _, err := riskAgent.AssessState(ctx, portfolios[i], configs[i], lastSnap, priorNAVs[i][:len(priorNAVs[i])-1], 20, 0)
		if err != nil {
			t.Fatalf("AssessState(%s): %v", portfolios[i].ClientID, err)
		}
		if !m.VolatilityAvailable || m.ReturnObservations != 20 {
			t.Fatalf("expected 20 rolling return observations for %s, got avail=%v obs=%d",
				portfolios[i].ClientID, m.VolatilityAvailable, m.ReturnObservations)
		}
		baselineVols[i] = m.Volatility.AnnualizedVolatility
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(portfolios)*3)
	for round := 0; round < 3; round++ {
		for idx := range portfolios {
			wg.Add(1)
			go func(clientIdx int) {
				defer wg.Done()
				m, _, err := riskAgent.AssessState(ctx, portfolios[clientIdx], configs[clientIdx], lastSnap, priorNAVs[clientIdx][:len(priorNAVs[clientIdx])-1], 20, 0)
				if err != nil {
					errCh <- err
					return
				}
				if !m.Volatility.AnnualizedVolatility.Equal(baselineVols[clientIdx]) {
					errCh <- errors.New("concurrent AssessState volatility mismatch")
				}
			}(idx)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent risk assessment failed: %v", err)
	}
}
