package seed

import (
	"testing"

	"github.com/shopspring/decimal"
	"pulse/src/pkg/domain"
)

func TestGenerateDefaultDataset_DeterministicAnd50DistinctClients(t *testing.T) {
	ds1, err := GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset 1 failed: %v", err)
	}
	ds2, err := GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset 2 failed: %v", err)
	}

	if len(ds1.Assets) != 8 {
		t.Fatalf("expected 8 assets, got %d", len(ds1.Assets))
	}
	if len(ds1.Clients) != ExpectedClientCount {
		t.Fatalf("expected %d clients, got %d", ExpectedClientCount, len(ds1.Clients))
	}

	seenClients := make(map[string]bool, ExpectedClientCount)
	seenPortfolios := make(map[string]bool, ExpectedClientCount)
	seenObjectives := make(map[domain.InvestmentObjective]bool)
	seenProfiles := make(map[domain.RiskProfile]bool)
	restrictedCount := 0

	for i, c1 := range ds1.Clients {
		c2 := ds2.Clients[i]

		if c1.Client.ID != c2.Client.ID || c1.PortfolioID != c2.PortfolioID ||
			!c1.InitialPortfolio.Cash.Amount.Equal(c2.InitialPortfolio.Cash.Amount) {
			t.Fatalf("non-deterministic output at index %d", i)
		}
		if seenClients[c1.Client.ID] {
			t.Fatalf("duplicate client ID %s", c1.Client.ID)
		}
		seenClients[c1.Client.ID] = true

		if seenPortfolios[c1.PortfolioID] {
			t.Fatalf("duplicate portfolio ID %s", c1.PortfolioID)
		}
		seenPortfolios[c1.PortfolioID] = true

		if len(c1.InitialPortfolio.Positions) != 0 {
			t.Fatalf("client %s initial portfolio must separate cash from positions", c1.Client.ID)
		}
		if err := c1.TargetAllocations.Validate(); err != nil {
			t.Fatalf("client %s target allocations invalid: %v", c1.Client.ID, err)
		}

		sum := decimal.Zero
		for assetID, w := range c1.TargetAllocations {
			sum = sum.Add(w)
			if !c2.TargetAllocations[assetID].Equal(w) {
				t.Fatalf("non-deterministic weight for %s/%s", c1.Client.ID, assetID)
			}
		}
		if !sum.Equal(decimal.NewFromInt(1)) {
			t.Fatalf("client %s target sum = %s, want exact 1", c1.Client.ID, sum.String())
		}

		for _, ra := range c1.Restrictions.RestrictedAssets {
			restrictedCount++
			if ra.AssetID == domain.AssetCashINR {
				t.Fatalf("client %s restricted CASH_INR", c1.Client.ID)
			}
			if w, ok := c1.TargetAllocations[ra.AssetID]; ok && w.IsPositive() {
				t.Fatalf("client %s allocates positive weight to restricted asset %s", c1.Client.ID, ra.AssetID)
			}
		}

		seenObjectives[c1.Client.Objective] = true
		seenProfiles[c1.Client.RiskProfile] = true
	}

	if len(seenObjectives) < 4 {
		t.Fatalf("expected all 4 objectives represented, got %d", len(seenObjectives))
	}
	if len(seenProfiles) < 5 {
		t.Fatalf("expected all 5 risk profiles represented, got %d", len(seenProfiles))
	}
	if restrictedCount == 0 {
		t.Fatal("expected restricted assets across client profiles")
	}
}
