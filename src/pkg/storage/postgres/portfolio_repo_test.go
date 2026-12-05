package postgres

import (
	"testing"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/storage/seed"

	"github.com/shopspring/decimal"
)

func TestPreparePositionWriteHalfEvenRounding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		qty  string
		want string
	}{
		{
			name: "tie to even rounds down to zero at 6dp",
			qty:  "0.0000005",
			want: "0.000000",
		},
		{
			name: "tie to even rounds up at 6dp",
			qty:  "0.0000015",
			want: "0.000002",
		},
		{
			name: "immediately below tie rounds down",
			qty:  "0.0000004",
			want: "0.000000",
		},
		{
			name: "immediately above tie rounds up",
			qty:  "0.0000006",
			want: "0.000001",
		},
		{
			name: "half even tie at non-zero even sixth digit rounds down",
			qty:  "0.1234565",
			want: "0.123456",
		},
		{
			name: "half even tie at odd sixth digit rounds up",
			qty:  "0.1234575",
			want: "0.123458",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pos := domain.Position{
				AssetID:  domain.AssetBroadMarketEquity,
				Quantity: decimal.RequireFromString(tc.qty),
			}
			got, err := preparePositionWrite(pos)
			if err != nil {
				t.Fatalf("preparePositionWrite(%s) unexpected error: %v", tc.qty, err)
			}
			if got != tc.want {
				t.Fatalf("preparePositionWrite(%s) = %s, want %s", tc.qty, got, tc.want)
			}
			if formatted := formatQuantityHalfEven(pos.Quantity); formatted != tc.want {
				t.Fatalf("formatQuantityHalfEven(%s) = %s, want %s", tc.qty, formatted, tc.want)
			}
		})
	}
}

func TestPrepareMarketPriceWriteHalfEvenRounding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		price string
		want  string
	}{
		{
			name:  "tie to even rounds down at 4dp",
			price: "1.23445",
			want:  "1.2344",
		},
		{
			name:  "tie to even rounds up at 4dp",
			price: "1.23455",
			want:  "1.2346",
		},
		{
			name:  "immediately below tie rounds down at 4dp",
			price: "1.23444",
			want:  "1.2344",
		},
		{
			name:  "immediately above tie rounds up at 4dp",
			price: "1.23446",
			want:  "1.2345",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mp := domain.MarketPrice{
				Tick:    1,
				AssetID: domain.AssetBroadMarketEquity,
				Price:   domain.NewINR(decimal.RequireFromString(tc.price)),
			}
			got, err := prepareMarketPriceWrite(mp)
			if err != nil {
				t.Fatalf("prepareMarketPriceWrite(%s) unexpected error: %v", tc.price, err)
			}
			if got != tc.want {
				t.Fatalf("prepareMarketPriceWrite(%s) = %s, want %s", tc.price, got, tc.want)
			}
		})
	}

	t.Run("rejects price that rounds to zero at 4dp", func(t *testing.T) {
		t.Parallel()
		mp := domain.MarketPrice{
			Tick:    1,
			AssetID: domain.AssetBroadMarketEquity,
			Price:   domain.NewINR(decimal.RequireFromString("0.00004")),
		}
		if _, err := prepareMarketPriceWrite(mp); err == nil {
			t.Fatal("expected error for price rounding to 0.0000, got nil")
		}
	})
}

func TestParseRoundedDecimalEnforcesScaleAndHalfEven(t *testing.T) {
	t.Parallel()

	qty, err := parseRoundedDecimal("0.0000005", domain.RoundQuantity)
	if err != nil {
		t.Fatalf("parseRoundedDecimal quantity error: %v", err)
	}
	if !qty.Equal(decimal.Zero) {
		t.Fatalf("expected 0.0000005 to round to 0, got %s", qty.String())
	}
	if qty.Exponent() < -domain.ScaleQuantity {
		t.Fatalf("expected quantity exponent >= -%d, got %d", domain.ScaleQuantity, qty.Exponent())
	}

	priceMoney, err := parseMoney("1.23445", string(domain.CurrencyINR), domain.RoundPrice)
	if err != nil {
		t.Fatalf("parseMoney price error: %v", err)
	}
	wantPrice := decimal.RequireFromString("1.2344")
	if !priceMoney.Amount.Equal(wantPrice) {
		t.Fatalf("expected 1.23445 to round to %s, got %s", wantPrice, priceMoney.Amount)
	}
	if priceMoney.Amount.Exponent() < -domain.ScalePrice {
		t.Fatalf("expected price exponent >= -%d, got %d", domain.ScalePrice, priceMoney.Amount.Exponent())
	}

	cashMoney, err := parseMoney("10.005", string(domain.CurrencyINR), domain.RoundMoney)
	if err != nil {
		t.Fatalf("parseMoney cash error: %v", err)
	}
	wantCash := decimal.RequireFromString("10.00")
	if !cashMoney.Amount.Equal(wantCash) {
		t.Fatalf("expected 10.005 to round half-even to %s, got %s", wantCash, cashMoney.Amount)
	}
}

func TestRegisteredUniverseEnforcement(t *testing.T) {
	t.Parallel()

	t.Run("default seed dataset passes validation with all 8 registered assets", func(t *testing.T) {
		t.Parallel()
		ds, err := seed.GenerateDefaultDataset()
		if err != nil {
			t.Fatalf("GenerateDefaultDataset error: %v", err)
		}
		if len(ds.Assets) != 8 {
			t.Fatalf("expected 8 assets, got %d", len(ds.Assets))
		}
		if err := ValidateSeedDataset(ds); err != nil {
			t.Fatalf("ValidateSeedDataset(default) error: %v", err)
		}
	})

	t.Run("seed rejects unregistered asset ID", func(t *testing.T) {
		t.Parallel()
		ds, err := seed.GenerateDefaultDataset()
		if err != nil {
			t.Fatalf("GenerateDefaultDataset error: %v", err)
		}
		ds.Assets = append(ds.Assets, domain.Asset{
			ID:       domain.AssetID("NOT_IN_UNIVERSE"),
			Name:     "Unregistered ETF",
			Category: domain.CategoryEquity,
			Currency: domain.CurrencyINR,
			RiskTier: 4,
			Tradable: true,
		})
		if err := ValidateSeedDataset(ds); err == nil {
			t.Fatal("expected ValidateSeedDataset to reject unregistered asset ID")
		}
	})

	t.Run("seed rejects tampered canonical asset definition", func(t *testing.T) {
		t.Parallel()
		ds, err := seed.GenerateDefaultDataset()
		if err != nil {
			t.Fatalf("GenerateDefaultDataset error: %v", err)
		}
		for i := range ds.Assets {
			if ds.Assets[i].ID == domain.AssetCashINR {
				ds.Assets[i].Tradable = true
			}
		}
		if err := ValidateSeedDataset(ds); err == nil {
			t.Fatal("expected ValidateSeedDataset to reject tampered CASH_INR asset")
		}
	})

	t.Run("seed rejects unregistered restricted asset on client", func(t *testing.T) {
		t.Parallel()
		ds, err := seed.GenerateDefaultDataset()
		if err != nil {
			t.Fatalf("GenerateDefaultDataset error: %v", err)
		}
		ds.Clients[0].Restrictions.RestrictedAssets = []seed.RestrictedAsset{
			{AssetID: domain.AssetID("NOT_IN_UNIVERSE"), Reason: "test unregistered"},
		}
		if err := ValidateSeedDataset(ds); err == nil {
			t.Fatal("expected ValidateSeedDataset to reject unregistered restricted asset")
		}
	})

	t.Run("positions accept all 7 tradable assets and reject cash and unregistered assets", func(t *testing.T) {
		t.Parallel()
		for _, asset := range domain.DefaultUniverse() {
			pos := domain.Position{
				AssetID:  asset.ID,
				Quantity: decimal.RequireFromString("1.000000"),
			}
			_, err := preparePositionWrite(pos)
			if asset.Tradable {
				if err != nil {
					t.Fatalf("preparePositionWrite(%s) unexpected error: %v", asset.ID, err)
				}
			} else if err == nil {
				t.Fatalf("preparePositionWrite(%s) expected rejection for non-tradable cash asset", asset.ID)
			}
		}

		unregistered := domain.Position{
			AssetID:  domain.AssetID("NOT_IN_UNIVERSE"),
			Quantity: decimal.RequireFromString("1.000000"),
		}
		if _, err := preparePositionWrite(unregistered); err == nil {
			t.Fatal("expected preparePositionWrite to reject unregistered asset")
		}
	})

	t.Run("market prices accept all 8 registered assets and reject unregistered assets", func(t *testing.T) {
		t.Parallel()
		for _, asset := range domain.DefaultUniverse() {
			mp := domain.MarketPrice{
				Tick:    0,
				AssetID: asset.ID,
				Price:   domain.NewINR(decimal.RequireFromString("1.0000")),
			}
			if _, err := prepareMarketPriceWrite(mp); err != nil {
				t.Fatalf("prepareMarketPriceWrite(%s) unexpected error: %v", asset.ID, err)
			}
		}

		unregistered := domain.MarketPrice{
			Tick:    0,
			AssetID: domain.AssetID("NOT_IN_UNIVERSE"),
			Price:   domain.NewINR(decimal.RequireFromString("100.0000")),
		}
		if _, err := prepareMarketPriceWrite(unregistered); err == nil {
			t.Fatal("expected prepareMarketPriceWrite to reject unregistered asset")
		}
	})
}
