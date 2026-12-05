package portfolio

import (
	"errors"
	"testing"

	"pulse/src/pkg/domain"
)

func TestNewInitialPortfolioAndCloneAtomicity(t *testing.T) {
	inputPositions := map[domain.AssetID]domain.Position{
		domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("10.500000")},
		domain.AssetShortGovBond:      {AssetID: domain.AssetShortGovBond, Quantity: dec("0")}, // normalized away on clone
	}
	p, err := NewInitialPortfolio(
		"CLIENT-001",
		domain.CurrencyINR,
		domain.NewINR(dec("250000.00")),
		inputPositions,
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}
	if p.AccountVersion != 0 {
		t.Fatalf("expected AccountVersion=0, got %d", p.AccountVersion)
	}
	if _, hasZero := p.Positions[domain.AssetShortGovBond]; hasZero {
		t.Fatal("expected zero-quantity position to be normalized away on clone")
	}

	// Mutate caller's input map and confirm internal positions are isolated.
	inputPositions[domain.AssetBroadMarketEquity] = domain.Position{
		AssetID:  domain.AssetBroadMarketEquity,
		Quantity: dec("999.000000"),
	}
	if !p.Positions[domain.AssetBroadMarketEquity].Quantity.Equal(dec("10.500000")) {
		t.Fatalf("caller map mutation leaked into initial portfolio: %s", p.Positions[domain.AssetBroadMarketEquity].Quantity)
	}

	// Cash-only seeded portfolio works with nil positions map.
	cashOnly, err := NewInitialPortfolio("CLIENT-002", domain.CurrencyINR, domain.NewINR(dec("500000.00")), nil)
	if err != nil {
		t.Fatalf("cash-only NewInitialPortfolio: %v", err)
	}
	if cashOnly.Positions == nil || len(cashOnly.Positions) != 0 {
		t.Fatalf("expected non-nil empty positions map, got %#v", cashOnly.Positions)
	}

	// Invalid initial portfolios fail closed.
	invalidCases := []struct {
		name string
		cid  string
		cur  domain.Currency
		cash domain.Money
		pos  map[domain.AssetID]domain.Position
	}{
		{"blank client ID", " ", domain.CurrencyINR, domain.NewINR(dec("1000.00")), nil},
		{"unsupported currency", "C1", domain.Currency("USD"), domain.Money{Amount: dec("1000.00"), Currency: domain.Currency("USD")}, nil},
		{"negative cash", "C1", domain.CurrencyINR, domain.NewINR(dec("-1.00")), nil},
		{"sub-paisa cash precision", "C1", domain.CurrencyINR, domain.NewINR(dec("100.005")), nil},
		{"zero cash and no holdings", "C1", domain.CurrencyINR, domain.NewINR(dec("0.00")), nil},
		{"CASH_INR inside positions", "C1", domain.CurrencyINR, domain.NewINR(dec("100.00")), map[domain.AssetID]domain.Position{
			domain.AssetCashINR: {AssetID: domain.AssetCashINR, Quantity: dec("10")},
		}},
		{"quantity exceeds 6dp", "C1", domain.CurrencyINR, domain.NewINR(dec("100.00")), map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("1.1234567")},
		}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewInitialPortfolio(tc.cid, tc.cur, tc.cash, tc.pos); !errors.Is(err, ErrInvalidPortfolioState) {
				t.Fatalf("expected ErrInvalidPortfolioState, got %v", err)
			}
		})
	}
}

func TestProjectPortfolioAfterProposalsAtomicity(t *testing.T) {
	base, err := NewInitialPortfolio(
		"CLIENT-010",
		domain.CurrencyINR,
		domain.NewINR(dec("10000.00")),
		map[domain.AssetID]domain.Position{
			domain.AssetBroadMarketEquity: {AssetID: domain.AssetBroadMarketEquity, Quantity: dec("5.000000")},
		},
	)
	if err != nil {
		t.Fatalf("NewInitialPortfolio: %v", err)
	}

	validSell := ProposedTrade{
		Proposal: domain.TradeProposal{
			ProposalID:     "P1",
			IdempotencyKey: "K1",
			ClientID:       "CLIENT-010",
			Tick:           1,
			AssetID:        domain.AssetBroadMarketEquity,
			Side:           domain.SideSell,
			Quantity:       dec("2.000000"),
			ReferencePrice: domain.NewINR(dec("100.0000")),
		},
		Cost: domain.TransactionCostResult{
			ExactNotional: domain.NewINR(dec("200.0000")),
			GrossNotional: domain.NewINR(dec("200.00")),
			Fee:           domain.NewINR(dec("10.00")),
		},
	}
	oversizedBuy := ProposedTrade{
		Proposal: domain.TradeProposal{
			ProposalID:     "P2",
			IdempotencyKey: "K2",
			ClientID:       "CLIENT-010",
			Tick:           1,
			AssetID:        domain.AssetShortGovBond,
			Side:           domain.SideBuy,
			Quantity:       dec("200.000000"),
			ReferencePrice: domain.NewINR(dec("100.0000")),
		},
		Cost: domain.TransactionCostResult{
			ExactNotional: domain.NewINR(dec("20000.0000")),
			GrossNotional: domain.NewINR(dec("20000.00")),
			Fee:           domain.NewINR(dec("20.00")),
		},
	}

	// Failing second leg must roll back cleanly (base remains unmodified; error returned).
	if _, err := ProjectPortfolioAfterProposals(base, []ProposedTrade{validSell, oversizedBuy}); !errors.Is(err, ErrInvalidPortfolioState) {
		t.Fatalf("expected ErrInvalidPortfolioState on cash shortfall, got %v", err)
	}
	if !base.Cash.Amount.Equal(dec("10000.00")) || !base.Positions[domain.AssetBroadMarketEquity].Quantity.Equal(dec("5.000000")) {
		t.Fatalf("failed projection mutated input portfolio: %#v", base)
	}

	// Overselling held quantity fails atomically.
	oversell := validSell
	oversell.Proposal.Quantity = dec("6.000000")
	if _, err := ProjectPortfolioAfterProposals(base, []ProposedTrade{oversell}); !errors.Is(err, ErrInvalidPortfolioState) {
		t.Fatalf("expected ErrInvalidPortfolioState on oversell, got %v", err)
	}
}
