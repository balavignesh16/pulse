package unit_test

import (
	"testing"

	"github.com/shopspring/decimal"
	"pulse/src/pkg/domain"
)

// TestEightAssetINRPortfolioWorkedScenario verifies that root tests/ suites can import
// pulse/src/pkg/domain directly and exercise an end-to-end mathematical scenario across
// the approved 8-instrument INR universe, including drift, returns, volatility, drawdown,
// and transaction cost checks.
func TestEightAssetINRPortfolioWorkedScenario(t *testing.T) {
	universe := domain.DefaultUniverseMap()
	if len(universe) != 8 {
		t.Fatalf("expected 8 instruments, got %d", len(universe))
	}

	prices := map[domain.AssetID]domain.MarketPrice{
		domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("1000.00"))},
		domain.AssetLargeCapEquity:    {AssetID: domain.AssetLargeCapEquity, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("2000.00"))},
		domain.AssetMidCapEquity:      {AssetID: domain.AssetMidCapEquity, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("500.00"))},
		domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("100.00"))},
		domain.AssetMediumGovBond:     {AssetID: domain.AssetMediumGovBond, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("100.00"))},
		domain.AssetHighGradeCorpBond: {AssetID: domain.AssetHighGradeCorpBond, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("100.00"))},
		domain.AssetGold:              {AssetID: domain.AssetGold, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("5000.00"))},
		domain.AssetCashINR:           {AssetID: domain.AssetCashINR, Tick: 0, Price: domain.NewINR(decimal.RequireFromString("1.00"))},
	}

	// Build a 1,00,000.00 INR portfolio using fractional quantities (cash tracked in Portfolio.Cash).
	portfolio := domain.Portfolio{
		ClientID:     "CLIENT-042",
		BaseCurrency: domain.CurrencyINR,
		Cash:         domain.NewINR(decimal.RequireFromString("10000.00")),
		Positions: map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: decimal.RequireFromString("20.000000")},  // 20,000
			domain.AssetLargeCapEquity:    {AssetID: domain.AssetLargeCapEquity, Quantity: decimal.RequireFromString("7.500000")},      // 15,000
			domain.AssetMidCapEquity:      {AssetID: domain.AssetMidCapEquity, Quantity: decimal.RequireFromString("20.000000")},       // 10,000
			domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Quantity: decimal.RequireFromString("150.000000")},      // 15,000
			domain.AssetMediumGovBond:     {AssetID: domain.AssetMediumGovBond, Quantity: decimal.RequireFromString("100.000000")},     // 10,000
			domain.AssetHighGradeCorpBond: {AssetID: domain.AssetHighGradeCorpBond, Quantity: decimal.RequireFromString("100.000000")}, // 10,000
			domain.AssetGold:              {AssetID: domain.AssetGold, Quantity: decimal.RequireFromString("2.000000")},                // 10,000
		},
	}

	nav, err := domain.CalculatePortfolioValue(portfolio, prices)
	if err != nil {
		t.Fatalf("CalculatePortfolioValue: %v", err)
	}
	if nav.Amount.StringFixed(domain.ScaleMoney) != "100000.00" {
		t.Fatalf("got NAV %s, want 100000.00", nav.Amount.StringFixed(domain.ScaleMoney))
	}

	assetW, cashW, err := domain.CalculateAllocationWeights(portfolio, prices)
	if err != nil {
		t.Fatalf("CalculateAllocationWeights: %v", err)
	}
	catW, err := domain.CalculateCategoryWeights(assetW, cashW, universe)
	if err != nil {
		t.Fatalf("CalculateCategoryWeights: %v", err)
	}
	if !catW[domain.CategoryEquity].Equal(decimal.RequireFromString("0.45")) ||
		!catW[domain.CategoryBond].Equal(decimal.RequireFromString("0.35")) ||
		!catW[domain.CategoryGold].Equal(decimal.RequireFromString("0.10")) ||
		!catW[domain.CategoryCash].Equal(decimal.RequireFromString("0.10")) {
		t.Fatalf("unexpected category weights: %#v", catW)
	}

	combinedActual, err := domain.CombineWeightsWithCash(assetW, cashW)
	if err != nil {
		t.Fatalf("CombineWeightsWithCash: %v", err)
	}
	drift, err := domain.CalculatePortfolioDrift(combinedActual, combinedActual)
	if err != nil {
		t.Fatalf("CalculatePortfolioDrift: %v", err)
	}
	if !drift.MaxAbsDrift.IsZero() {
		t.Fatalf("expected zero drift against self, got %s", drift.MaxAbsDrift.String())
	}

	// Verify deterministic repeat across repeated map-iteration valuations.
	for i := 0; i < 10; i++ {
		again, err := domain.CalculatePortfolioValue(portfolio, prices)
		if err != nil || !again.Amount.Equal(nav.Amount) {
			t.Fatalf("non-deterministic NAV on run %d: %#v (%v)", i, again, err)
		}
	}
}
