package portfolio

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

func dec(s string) decimal.Decimal {
	return decimal.RequireFromString(s)
}

func makeBalancedConfig(clientID string) ClientPortfolioConfig {
	return ClientPortfolioConfig{
		Client: domain.Client{
			ID:           clientID,
			Name:         "Balanced Test Client",
			Objective:    domain.ObjectiveBalanced,
			RiskProfile:  domain.RiskBalanced,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: domain.SimulationTotalTicks,
		},
		PortfolioID: "PORT-" + clientID,
		Constraints: NewClientConstraints(
			dec("0.600000"),
			dec("0.100000"),
			dec("0.400000"),
			dec("0.20000000"),
			dec("0.18000000"),
			map[domain.AssetID]string{domain.AssetGold: "client mandate excludes gold"},
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetBroadMarketEquity: dec("0.300000"),
			domain.AssetLargeCapEquity:    dec("0.200000"),
			domain.AssetShortGovBond:      dec("0.250000"),
			domain.AssetMediumGovBond:     dec("0.150000"),
			domain.AssetCashINR:           dec("0.100000"),
		},
		RebalancePolicy: DefaultRebalancePolicy(),
	}
}

func TestClientPortfolioConfigValidation(t *testing.T) {
	validCfg := makeBalancedConfig("CLIENT-001")
	if err := validCfg.Validate(); err != nil {
		t.Fatalf("expected valid balanced config, got error: %v", err)
	}

	// Verify Conservative zero equity ceiling is valid and distinct from unset bond/gold bounds.
	conservativeCfg := ClientPortfolioConfig{
		Client: domain.Client{
			ID:           "CLIENT-CONS",
			Name:         "Conservative Client",
			Objective:    domain.ObjectivePreservation,
			RiskProfile:  domain.RiskConservative,
			BaseCurrency: domain.CurrencyINR,
			HorizonTicks: domain.SimulationTotalTicks,
		},
		PortfolioID: "PORT-CLIENT-CONS",
		Constraints: NewClientConstraints(
			dec("0.000000"),
			dec("0.200000"),
			dec("0.600000"),
			dec("0.10000000"),
			dec("0.09000000"),
			nil,
		),
		TargetAllocations: domain.AllocationWeights{
			domain.AssetShortGovBond:  dec("0.500000"),
			domain.AssetMediumGovBond: dec("0.300000"),
			domain.AssetCashINR:       dec("0.200000"),
		},
		RebalancePolicy: DefaultRebalancePolicy(),
	}
	if err := conservativeCfg.Validate(); err != nil {
		t.Fatalf("expected valid conservative config, got error: %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(cfg *ClientPortfolioConfig)
		wantErr error
	}{
		{
			name:    "blank portfolio id",
			mutate:  func(c *ClientPortfolioConfig) { c.PortfolioID = "   " },
			wantErr: ErrInvalidPortfolioConfig,
		},
		{
			name:    "invalid risk profile",
			mutate:  func(c *ClientPortfolioConfig) { c.Client.RiskProfile = "RECKLESS" },
			wantErr: ErrInvalidPortfolioConfig,
		},
		{
			name:    "negative min equity",
			mutate:  func(c *ClientPortfolioConfig) { c.Constraints.MinEquityWeight = dec("-0.01") },
			wantErr: ErrInvalidConstraints,
		},
		{
			name: "min equity exceeds max equity",
			mutate: func(c *ClientPortfolioConfig) {
				c.Constraints.MinEquityWeight = dec("0.40")
				c.Constraints.MaxEquityWeight = dec("0.30")
			},
			wantErr: ErrInvalidConstraints,
		},
		{
			name:    "zero max single asset weight",
			mutate:  func(c *ClientPortfolioConfig) { c.Constraints.MaxSingleAssetWeight = dec("0") },
			wantErr: ErrInvalidConstraints,
		},
		{
			name:    "excess precision constraint weight",
			mutate:  func(c *ClientPortfolioConfig) { c.Constraints.MinCashWeight = dec("0.1000001") },
			wantErr: ErrInvalidConstraints,
		},
		{
			name:    "max drawdown above 1",
			mutate:  func(c *ClientPortfolioConfig) { c.Constraints.MaxDrawdownLimit = dec("1.05000000") },
			wantErr: ErrInvalidConstraints,
		},
		{
			name:    "non-positive volatility",
			mutate:  func(c *ClientPortfolioConfig) { c.Constraints.MaxAnnualVolatility = dec("0") },
			wantErr: ErrInvalidConstraints,
		},
		{
			name: "minimum weights sum above 1",
			mutate: func(c *ClientPortfolioConfig) {
				c.Constraints.MinEquityWeight = dec("0.50")
				c.Constraints.MinBondWeight = dec("0.45")
				c.Constraints.MinCashWeight = dec("0.10")
			},
			wantErr: ErrInvalidConstraints,
		},
		{
			name: "cannot restrict CASH_INR",
			mutate: func(c *ClientPortfolioConfig) {
				c.Constraints.RestrictedAssets[domain.AssetCashINR] = "invalid"
			},
			wantErr: ErrInvalidConstraints,
		},
		{
			name: "cannot restrict unregistered asset",
			mutate: func(c *ClientPortfolioConfig) {
				c.Constraints.RestrictedAssets[domain.AssetID("CRYPTO_BTC")] = "unknown"
			},
			wantErr: ErrInvalidConstraints,
		},
		{
			name: "target allocates to explicitly restricted asset",
			mutate: func(c *ClientPortfolioConfig) {
				c.TargetAllocations[domain.AssetBroadMarketEquity] = dec("0.200000")
				c.TargetAllocations[domain.AssetGold] = dec("0.100000")
			},
			wantErr: ErrSuitabilityViolation,
		},
		{
			name: "target violates risk tier ceiling",
			mutate: func(c *ClientPortfolioConfig) {
				// Mid-cap equity is RiskTier 4; Balanced max risk tier is 3.
				c.TargetAllocations[domain.AssetBroadMarketEquity] = dec("0.200000")
				c.TargetAllocations[domain.AssetMidCapEquity] = dec("0.100000")
			},
			wantErr: ErrSuitabilityViolation,
		},
		{
			name: "target breaches single asset limit",
			mutate: func(c *ClientPortfolioConfig) {
				c.TargetAllocations[domain.AssetBroadMarketEquity] = dec("0.450000")
				c.TargetAllocations[domain.AssetShortGovBond] = dec("0.100000")
			},
			wantErr: ErrSuitabilityViolation,
		},
		{
			name: "target breaches max equity weight",
			mutate: func(c *ClientPortfolioConfig) {
				c.TargetAllocations[domain.AssetBroadMarketEquity] = dec("0.350000")
				c.TargetAllocations[domain.AssetLargeCapEquity] = dec("0.300000")
				c.TargetAllocations[domain.AssetShortGovBond] = dec("0.100000")
			},
			wantErr: ErrSuitabilityViolation,
		},
		{
			name: "target breaches min cash weight",
			mutate: func(c *ClientPortfolioConfig) {
				c.TargetAllocations[domain.AssetCashINR] = dec("0.050000")
				c.TargetAllocations[domain.AssetShortGovBond] = dec("0.300000")
			},
			wantErr: ErrSuitabilityViolation,
		},
		{
			name: "target omits forgotten bond ceiling cleanly",
			mutate: func(c *ClientPortfolioConfig) {
				c.Constraints.MaxBondWeight = dec("0.200000")
			},
			wantErr: ErrSuitabilityViolation,
		},
		{
			name:    "negative drift threshold",
			mutate:  func(c *ClientPortfolioConfig) { c.RebalancePolicy.DriftThreshold = dec("-0.01") },
			wantErr: ErrInvalidRebalancePolicy,
		},
		{
			name:    "fee rate above 10000 bps",
			mutate:  func(c *ClientPortfolioConfig) { c.RebalancePolicy.FeeSchedule.RateBps = dec("10001") },
			wantErr: ErrInvalidRebalancePolicy,
		},
		{
			name:    "min trade notional exceeds 2dp",
			mutate:  func(c *ClientPortfolioConfig) { c.RebalancePolicy.MinTradeNotional = domain.NewINR(dec("10.005")) },
			wantErr: ErrInvalidRebalancePolicy,
		},
		{
			name:    "fee ratio equal to 1",
			mutate:  func(c *ClientPortfolioConfig) { c.RebalancePolicy.MaxFeeToNotionalRatio = dec("1.000000") },
			wantErr: ErrInvalidRebalancePolicy,
		},
		{
			name:    "zero max turnover ratio",
			mutate:  func(c *ClientPortfolioConfig) { c.RebalancePolicy.MaxTurnoverRatio = dec("0") },
			wantErr: ErrInvalidRebalancePolicy,
		},
		{
			name:    "turnover ratio above 2",
			mutate:  func(c *ClientPortfolioConfig) { c.RebalancePolicy.MaxTurnoverRatio = dec("2.000001") },
			wantErr: ErrInvalidRebalancePolicy,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validCfg.Clone()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected error wrapping %v, got nil", tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestClientPortfolioConfigCloneIsolation(t *testing.T) {
	orig := makeBalancedConfig("CLIENT-CLONE")
	cloned := orig.Clone()

	// Mutate original maps after Clone().
	orig.Constraints.RestrictedAssets[domain.AssetShortGovBond] = "tamper"
	orig.TargetAllocations[domain.AssetCashINR] = dec("0.990000")

	restricted, _, err := cloned.Constraints.IsAssetRestricted(domain.AssetShortGovBond, cloned.Client.RiskProfile)
	if err != nil {
		t.Fatalf("IsAssetRestricted: %v", err)
	}
	if restricted {
		t.Fatal("mutating original RestrictedAssets leaked into cloned config")
	}
	if !cloned.TargetAllocations[domain.AssetCashINR].Equal(dec("0.100000")) {
		t.Fatalf("mutating original TargetAllocations leaked into cloned config: %s", cloned.TargetAllocations[domain.AssetCashINR])
	}
}
