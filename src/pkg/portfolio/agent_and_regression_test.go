package portfolio_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/storage/seed"
)

func dec(s string) decimal.Decimal {
	return decimal.RequireFromString(s)
}

func configFromSeedClient(cs seed.ClientSeed) portfolio.ClientPortfolioConfig {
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

func TestPortfolioAgentAtomicityConcurrencyAndDeterminism(t *testing.T) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}

	configs := make([]portfolio.ClientPortfolioConfig, len(ds.Clients))
	for i, cs := range ds.Clients {
		configs[i] = configFromSeedClient(cs)
	}

	// Duplicate config inside NewPortfolioAgent fails atomically.
	dupConfigs := append(append([]portfolio.ClientPortfolioConfig(nil), configs...), configs[0])
	if _, err := portfolio.NewPortfolioAgent(dupConfigs...); !errors.Is(err, portfolio.ErrClientAlreadyExists) {
		t.Fatalf("expected ErrClientAlreadyExists on duplicate init config, got %v", err)
	}

	agent, err := portfolio.NewPortfolioAgent(configs...)
	if err != nil {
		t.Fatalf("NewPortfolioAgent: %v", err)
	}
	if gotIDs := agent.RegisteredClientIDs(); len(gotIDs) != seed.ExpectedClientCount {
		t.Fatalf("expected %d registered clients, got %d", seed.ExpectedClientCount, len(gotIDs))
	}

	// Duplicate RegisterClient fails without mutating existing entry.
	if err := agent.RegisterClient(configs[0]); !errors.Is(err, portfolio.ErrClientAlreadyExists) {
		t.Fatalf("expected ErrClientAlreadyExists on RegisterClient duplicate, got %v", err)
	}

	// Invalid UpsertClientConfig fails atomically and leaves prior config untouched.
	badCfg := configs[0].Clone()
	badCfg.Constraints.MaxEquityWeight = dec("-0.100000")
	if err := agent.UpsertClientConfig(badCfg); !errors.Is(err, portfolio.ErrInvalidConstraints) {
		t.Fatalf("expected ErrInvalidConstraints on invalid upsert, got %v", err)
	}
	preserved, err := agent.ClientConfig(configs[0].Client.ID)
	if err != nil || !preserved.Constraints.MaxEquityWeight.Equal(configs[0].Constraints.MaxEquityWeight) {
		t.Fatalf("failed upsert altered existing client config: (%#v, %v)", preserved, err)
	}

	mktAgent, err := market.NewMarketAgent(market.DefaultGeneratorConfig(
		seed.DefaultSeed, "REG-AGENT", market.PresetNormalGrowth(),
	))
	if err != nil {
		t.Fatalf("NewMarketAgent: %v", err)
	}
	snap0 := mktAgent.CurrentSnapshot()

	// Context cancellation & nil context fail closed.
	if _, err := agent.Evaluate(nil, ds.Clients[0].InitialPortfolio, snap0); !errors.Is(err, portfolio.ErrNilContext) {
		t.Fatalf("expected ErrNilContext, got %v", err)
	}
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := agent.Evaluate(cancelledCtx, ds.Clients[0].InitialPortfolio, snap0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Concurrent evaluation across all 50 clients (safe for -race) + determinism parity.
	ctx := context.Background()
	baseline := make([]portfolio.EvaluationResult, len(ds.Clients))
	for i, cs := range ds.Clients {
		res, err := agent.Evaluate(ctx, cs.InitialPortfolio, snap0)
		if err != nil {
			t.Fatalf("sequential Evaluate(%s): %v", cs.Client.ID, err)
		}
		baseline[i] = res
	}

	const rounds = 4
	var wg sync.WaitGroup
	errs := make(chan error, rounds*len(ds.Clients))
	for r := 0; r < rounds; r++ {
		for idx, cs := range ds.Clients {
			wg.Add(1)
			go func(clientIdx int, clientSeed seed.ClientSeed) {
				defer wg.Done()
				got, err := agent.Evaluate(ctx, clientSeed.InitialPortfolio, snap0)
				if err != nil {
					errs <- err
					return
				}
				want := baseline[clientIdx]
				if got.Action != want.Action ||
					!got.Valuation.NAV.Amount.Equal(want.Valuation.NAV.Amount) ||
					len(got.ProposedTrades) != len(want.ProposedTrades) {
					errs <- errors.New("non-deterministic evaluation summary across concurrent workers")
					return
				}
				for j := range got.ProposedTrades {
					gp, wp := got.ProposedTrades[j].Proposal, want.ProposedTrades[j].Proposal
					if gp.ProposalID != wp.ProposalID ||
						gp.IdempotencyKey != wp.IdempotencyKey ||
						gp.AssetID != wp.AssetID ||
						gp.Side != wp.Side ||
						!gp.Quantity.Equal(wp.Quantity) ||
						!gp.ReferencePrice.Amount.Equal(wp.ReferencePrice.Amount) ||
						gp.Rationale != wp.Rationale {
						errs <- errors.New("non-deterministic proposal field across concurrent workers")
						return
					}
				}
			}(idx, cs)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent deterministic check failed: %v", err)
	}
}

func TestRegression50SeededClients504TicksConservationAndReplay(t *testing.T) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}

	runSimulation := func(mktSeed uint64, scenarioID string, sched market.RegimeSchedule) ([]domain.Money, []int) {
		mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(mktSeed, scenarioID, sched))
		if err != nil {
			t.Fatalf("NewMarketAgent: %v", err)
		}
		configs := make([]portfolio.ClientPortfolioConfig, len(ds.Clients))
		portfolios := make([]domain.Portfolio, len(ds.Clients))
		initialCash := make([]decimal.Decimal, len(ds.Clients))
		cumBuys := make([]decimal.Decimal, len(ds.Clients))
		cumSells := make([]decimal.Decimal, len(ds.Clients))
		cumFees := make([]decimal.Decimal, len(ds.Clients))
		tradeCounts := make([]int, len(ds.Clients))

		for i, cs := range ds.Clients {
			cfg := configFromSeedClient(cs)
			configs[i] = cfg
			p, err := portfolio.NewInitialPortfolio(cs.Client.ID, cs.Client.BaseCurrency, cs.InitialPortfolio.Cash, cs.InitialPortfolio.Positions)
			if err != nil {
				t.Fatalf("NewInitialPortfolio(%s): %v", cs.Client.ID, err)
			}
			portfolios[i] = p
			initialCash[i] = p.Cash.Amount
		}

		agent, err := portfolio.NewPortfolioAgent(configs...)
		if err != nil {
			t.Fatalf("NewPortfolioAgent: %v", err)
		}
		ctx := context.Background()

		seenIdemKeys := make(map[string]struct{})
		for tick := 0; tick <= mkt.TotalTicks(); tick++ {
			var snap market.MarketSnapshot
			if tick == 0 {
				snap = mkt.CurrentSnapshot()
			} else {
				var err error
				snap, err = mkt.AdvanceTick(ctx)
				if err != nil {
					t.Fatalf("AdvanceTick(%d): %v", tick, err)
				}
			}

			for i := range portfolios {
				res, err := agent.Evaluate(ctx, portfolios[i], snap)
				if err != nil {
					t.Fatalf("tick %d Evaluate(%s): %v", tick, portfolios[i].ClientID, err)
				}
				if len(res.ProposedTrades) == 0 {
					continue
				}

				for _, pt := range res.ProposedTrades {
					tp := pt.Proposal
					if tp.AssetID == domain.AssetCashINR {
						t.Fatalf("tick %d proposed CASH_INR trade", tick)
					}
					if _, dup := seenIdemKeys[tp.IdempotencyKey]; dup {
						t.Fatalf("duplicate idempotency key generated: %s", tp.IdempotencyKey)
					}
					seenIdemKeys[tp.IdempotencyKey] = struct{}{}

					restricted, _, err := configs[i].Constraints.IsAssetRestricted(tp.AssetID, configs[i].Client.RiskProfile)
					if err != nil {
						t.Fatalf("IsAssetRestricted: %v", err)
					}
					if tp.Side == domain.SideBuy && restricted {
						t.Fatalf("client %s proposed BUY on restricted asset %s", tp.ClientID, tp.AssetID)
					}

					if tp.Side == domain.SideBuy {
						cumBuys[i] = cumBuys[i].Add(pt.Cost.GrossNotional.Amount)
					} else {
						cumSells[i] = cumSells[i].Add(pt.Cost.GrossNotional.Amount)
					}
					cumFees[i] = cumFees[i].Add(pt.Cost.Fee.Amount)
					tradeCounts[i]++
				}

				// Advance in-memory test projection cleanly and verify exact cash conservation + cash reserve.
				nextP, err := portfolio.ProjectPortfolioAfterProposals(portfolios[i], res.ProposedTrades)
				if err != nil {
					t.Fatalf("tick %d ProjectPortfolioAfterProposals(%s): %v", tick, portfolios[i].ClientID, err)
				}
				nextP.AccountVersion++
				portfolios[i] = nextP

				expectedCash := domain.RoundMoney(initialCash[i].Sub(cumBuys[i]).Add(cumSells[i]).Sub(cumFees[i]))
				if !portfolios[i].Cash.Amount.Equal(expectedCash) {
					t.Fatalf("tick %d client %s cash conservation failed: got %s want %s",
						tick, portfolios[i].ClientID, portfolios[i].Cash.Amount, expectedCash)
				}

				postVal, err := portfolio.EvaluateValuation(portfolios[i], configs[i], snap)
				if err != nil {
					t.Fatalf("tick %d post Valuation(%s): %v", tick, portfolios[i].ClientID, err)
				}
				if postVal.CashWeight.LessThan(configs[i].Constraints.MinCashWeight) {
					t.Fatalf("tick %d client %s cash weight %s < min_cash %s",
						tick, portfolios[i].ClientID, postVal.CashWeight, configs[i].Constraints.MinCashWeight)
				}
			}
		}

		finalSnap := mkt.CurrentSnapshot()
		finalNAVs := make([]domain.Money, len(portfolios))
		for i := range portfolios {
			val, err := portfolio.EvaluateValuation(portfolios[i], configs[i], finalSnap)
			if err != nil {
				t.Fatalf("final valuation(%s): %v", portfolios[i].ClientID, err)
			}
			if !val.NAV.IsPositive() {
				t.Fatalf("non-positive final NAV for %s: %s", portfolios[i].ClientID, val.NAV.Amount)
			}
			finalNAVs[i] = val.NAV
		}
		return finalNAVs, tradeCounts
	}

	// Deterministic replay parity on full multi-regime cycle + out-of-sample crash stress run.
	navA, tradesA := runSimulation(20261204, "FULL-CYCLE-REPLAY", market.PresetFullCycle())
	navB, tradesB := runSimulation(20261204, "FULL-CYCLE-REPLAY", market.PresetFullCycle())

	totalTrades := 0
	for i := range navA {
		if !navA[i].Amount.Equal(navB[i].Amount) || tradesA[i] != tradesB[i] {
			t.Fatalf("replay divergence for client index %d: (%s,%d) vs (%s,%d)",
				i, navA[i].Amount, tradesA[i], navB[i].Amount, tradesB[i])
		}
		totalTrades += tradesA[i]
	}
	if totalTrades == 0 {
		t.Fatal("expected non-zero trades across 50 clients over 504 ticks")
	}

	// Out-of-sample sharp crash seed must also complete with zero errors and conservation preserved.
	navCrash, tradesCrash := runSimulation(999111222, "OOS-CRASH", market.PresetSharpCrash())
	if len(navCrash) != seed.ExpectedClientCount || len(tradesCrash) != seed.ExpectedClientCount {
		t.Fatalf("unexpected crash client count: %d", len(navCrash))
	}
}

func TestPortfolioAgentRegistrationUpsertAndStatelessPaths(t *testing.T) {
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}
	cfg0 := configFromSeedClient(ds.Clients[0])
	cfg1 := configFromSeedClient(ds.Clients[1])

	// Empty agent + incremental RegisterClient + valid UpsertClientConfig + EvaluateWithConfig.
	agent, err := portfolio.NewPortfolioAgent()
	if err != nil {
		t.Fatalf("empty NewPortfolioAgent: %v", err)
	}
	if err := agent.RegisterClient(cfg0); err != nil {
		t.Fatalf("RegisterClient: %v", err)
	}
	if _, err := agent.ClientConfig("UNKNOWN"); !errors.Is(err, portfolio.ErrClientNotRegistered) {
		t.Fatalf("expected ErrClientNotRegistered, got %v", err)
	}

	updatedCfg0 := cfg0.Clone()
	updatedCfg0.RebalancePolicy.DriftThreshold = dec("0.050000")
	if err := agent.UpsertClientConfig(updatedCfg0); err != nil {
		t.Fatalf("valid UpsertClientConfig: %v", err)
	}
	gotCfg0, err := agent.ClientConfig(cfg0.Client.ID)
	if err != nil || !gotCfg0.RebalancePolicy.DriftThreshold.Equal(dec("0.050000")) {
		t.Fatalf("UpsertClientConfig did not persist: (%#v, %v)", gotCfg0, err)
	}

	mkt, err := market.NewMarketAgent(market.DefaultGeneratorConfig(
		seed.DefaultSeed, "STATELESS-CHECK", market.PresetNormalGrowth(),
	))
	if err != nil {
		t.Fatalf("NewMarketAgent: %v", err)
	}
	snap := mkt.CurrentSnapshot()
	ctx := context.Background()

	// EvaluateWithConfig succeeds even when cfg1 is NOT registered inside agent.
	resStateless, err := agent.EvaluateWithConfig(ctx, ds.Clients[1].InitialPortfolio, cfg1, snap)
	if err != nil {
		t.Fatalf("EvaluateWithConfig: %v", err)
	}
	if len(resStateless.TradeProposals()) == 0 {
		t.Fatal("expected initial deployment proposals via EvaluateWithConfig")
	}
	// Verify nil agent guards fail closed.
	var nilAgent *portfolio.PortfolioAgent
	if err := nilAgent.RegisterClient(cfg0); !errors.Is(err, portfolio.ErrInvalidPortfolioConfig) {
		t.Fatalf("expected ErrInvalidPortfolioConfig on nil RegisterClient, got %v", err)
	}
	if err := nilAgent.UpsertClientConfig(cfg0); !errors.Is(err, portfolio.ErrInvalidPortfolioConfig) {
		t.Fatalf("expected ErrInvalidPortfolioConfig on nil UpsertClientConfig, got %v", err)
	}
	if _, err := nilAgent.EvaluateWithConfig(ctx, ds.Clients[1].InitialPortfolio, cfg1, snap); !errors.Is(err, portfolio.ErrInvalidPortfolioConfig) {
		t.Fatalf("expected ErrInvalidPortfolioConfig on nil EvaluateWithConfig, got %v", err)
	}
	if _, err := nilAgent.Evaluate(ctx, ds.Clients[0].InitialPortfolio, snap); !errors.Is(err, portfolio.ErrInvalidPortfolioConfig) {
		t.Fatalf("expected ErrInvalidPortfolioConfig on nil Evaluate, got %v", err)
	}
	if ids := nilAgent.RegisteredClientIDs(); ids != nil {
		t.Fatalf("expected nil IDs on nil agent, got %#v", ids)
	}
}
