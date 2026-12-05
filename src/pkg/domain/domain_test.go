package domain

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func dec(s string) decimal.Decimal {
	return decimal.RequireFromString(s)
}

func assertScaleAndValue(t *testing.T, name string, got decimal.Decimal, scale int32, wantFixed string) {
	t.Helper()
	if got.Exponent() < -scale {
		t.Fatalf("%s: exponent %d exceeds scale %d (value=%s)", name, got.Exponent(), scale, got.String())
	}
	if got.StringFixed(scale) != wantFixed {
		t.Fatalf("%s: StringFixed(%d) = %s, want %s (raw=%s)", name, scale, got.StringFixed(scale), wantFixed, got.String())
	}
}

func TestRoundingHalfToEvenPolicyAndScale(t *testing.T) {
	tests := []struct {
		name      string
		got       decimal.Decimal
		scale     int32
		wantFixed string
	}{
		{"money tie to even down", RoundMoney(dec("1253.125")), ScaleMoney, "1253.12"},
		{"money tie to even up", RoundMoney(dec("1253.135")), ScaleMoney, "1253.14"},
		{"price 4 places", RoundPrice(dec("101.23455")), ScalePrice, "101.2346"},
		{"quantity 6 places", RoundQuantity(dec("12.1234565")), ScaleQuantity, "12.123456"},
		{"weight 6 places", RoundWeight(dec("0.3333335")), ScaleWeight, "0.333334"},
		{"metric 8 places", RoundMetric(dec("0.183303025")), ScaleMetric, "0.18330302"},
		{"fee 2 places", RoundFee(dec("49.995")), ScaleMoney, "50.00"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertScaleAndValue(t, tc.name, tc.got, tc.scale, tc.wantFixed)
		})
	}
}

func TestDecimalSqrt(t *testing.T) {
	tests := []struct {
		name    string
		input   decimal.Decimal
		want    string
		wantErr bool
	}{
		{"zero", dec("0"), "0", false},
		{"negative zero", dec("-0"), "0", false},
		{"one", dec("1"), "1", false},
		{"four", dec("4"), "2", false},
		{"nine", dec("9"), "3", false},
		{"quarter", dec("0.25"), "0.5", false},
		{"six_quarter", dec("6.25"), "2.5", false},
		{"near_one_below_L02", dec("0.9999999999999999"), "0.9999999999999999", false},
		{"near_one_above", dec("1.0000000000000001"), "1", false},
		{"trading days 252", dec("252"), "15.8745078663875435", false},
		{"small decimal", dec("0.0001"), "0.01", false},
		{"tiny decimal 1e-12", dec("0.000000000001"), "0.000001", false},
		{"tiny decimal 1e-30", dec("1e-30"), "0.000000000000001", false},
		{"large decimal 1e12", dec("1000000000000"), "1000000", false},
		{"large decimal 1e30", dec("1e30"), "1000000000000000", false},
		{"negative fails", dec("-0.01"), "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecimalSqrt(tc.input)
			if tc.wantErr {
				if !errors.Is(err, ErrNegativeSquareRoot) {
					t.Fatalf("expected ErrNegativeSquareRoot, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Exponent() < -IntermediateDivisionPrecision {
				t.Fatalf("DecimalSqrt(%s) exponent %d exceeds %d", tc.input.String(), got.Exponent(), IntermediateDivisionPrecision)
			}
			if !got.Equal(dec(tc.want)) {
				t.Fatalf("DecimalSqrt(%s) = %s, want %s", tc.input.String(), got.String(), tc.want)
			}
		})
	}
}

func TestMoneyAndCurrencyContracts(t *testing.T) {
	// Signed NewMoney and MulDecimal are valid by design for deltas/P&L.
	delta, err := NewMoney(dec("-50.25"), CurrencyINR)
	if err != nil {
		t.Fatalf("NewMoney signed delta failed: %v", err)
	}
	if !delta.IsNegative() || delta.IsZero() {
		t.Fatalf("expected negative non-zero Money, got %#v", delta)
	}
	scaledNeg, err := NewINR(dec("100")).MulDecimal(dec("-2"))
	if err != nil || !scaledNeg.Amount.Equal(dec("-200")) {
		t.Fatalf("MulDecimal(-2) = (%#v, %v), want -200 INR", scaledNeg, err)
	}

	// Non-negative constructors/helpers reject negative values.
	if _, err := NewNonNegativeMoney(dec("-1"), CurrencyINR); err == nil {
		t.Fatal("expected NewNonNegativeMoney to reject negative amount")
	}
	if _, err := NewNonNegativeMoney(dec("10"), Currency("USD")); !errors.Is(err, ErrInvalidCurrency) {
		t.Fatalf("expected ErrInvalidCurrency, got %v", err)
	}
	if _, err := NewINR(dec("100")).MulNonNegativeDecimal(dec("-0.5")); err == nil {
		t.Fatal("expected MulNonNegativeDecimal to reject negative factor")
	}
	if _, err := NewINR(dec("-10")).MulNonNegativeDecimal(dec("2")); err == nil {
		t.Fatal("expected MulNonNegativeDecimal to reject negative base money")
	}

	a := NewINR(dec("1000.50"))
	b := NewINR(dec("250.25"))
	sum, err := a.Add(b)
	if err != nil || !sum.Amount.Equal(dec("1250.75")) {
		t.Fatalf("Add = (%#v, %v)", sum, err)
	}
	diff, err := b.Sub(a)
	if err != nil || !diff.Amount.Equal(dec("-750.25")) {
		t.Fatalf("Sub = (%#v, %v)", diff, err)
	}
	eq, err := a.Equal(NewINR(dec("1000.5")))
	if err != nil || !eq {
		t.Fatalf("Equal = (%v, %v), want (true, nil)", eq, err)
	}
	if !NewINR(decimal.Zero).IsZero() {
		t.Fatal("expected zero INR IsZero == true")
	}

	foreign := Money{Amount: dec("10"), Currency: Currency("USD")}
	if _, err := a.Equal(foreign); !errors.Is(err, ErrInvalidCurrency) {
		t.Fatalf("expected ErrInvalidCurrency on Equal mismatch, got %v", err)
	}
	if _, err := a.Add(foreign); err == nil {
		t.Fatal("expected error adding INR and USD")
	}
	if _, err := a.Sub(Money{Amount: dec("10"), Currency: ""}); err == nil {
		t.Fatal("expected error subtracting empty currency")
	}
	if _, err := INRFromString("not-a-number"); err == nil {
		t.Fatal("expected parse error for invalid string")
	}
	if err := (Money{Amount: dec("0"), Currency: CurrencyINR}).ValidatePositive(); err == nil {
		t.Fatal("expected ValidatePositive to reject zero")
	}
}

func TestDefaultUniverseAndAssetValidation(t *testing.T) {
	universe := DefaultUniverse()
	if len(universe) != 8 {
		t.Fatalf("expected 8 synthetic instruments, got %d", len(universe))
	}
	seen := make(map[AssetID]bool, len(universe))
	for _, asset := range universe {
		if err := asset.Validate(); err != nil {
			t.Fatalf("invalid default asset %s: %v", asset.ID, err)
		}
		if asset.Currency != CurrencyINR {
			t.Fatalf("expected INR currency on %s, got %s", asset.ID, asset.Currency)
		}
		if seen[asset.ID] {
			t.Fatalf("duplicate asset ID %s", asset.ID)
		}
		seen[asset.ID] = true
	}

	invalidAssets := []Asset{
		{ID: "", Name: "Empty ID", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 1},
		{ID: "A1", Name: "", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 1},
		{ID: "A1", Name: "Bad Cat", Category: AssetCategory("CRYPTO"), Currency: CurrencyINR, RiskTier: 1},
		{ID: "A1", Name: "Bad Cur", Category: CategoryEquity, Currency: Currency("USD"), RiskTier: 1},
		{ID: "A1", Name: "Low Tier", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 0},
		{ID: "A1", Name: "High Tier", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 6},
	}
	for i, a := range invalidAssets {
		if err := a.Validate(); err == nil {
			t.Fatalf("case %d: expected invalid asset error for %#v", i, a)
		}
	}
}

func TestClientPortfolioAndAllocationWeightsValidation(t *testing.T) {
	client := Client{
		ID:           "CLIENT-001",
		Name:         "Aarav Conservative",
		Objective:    ObjectivePreservation,
		RiskProfile:  RiskConservative,
		BaseCurrency: CurrencyINR,
		HorizonTicks: SimulationTotalTicks,
	}
	if err := client.Validate(); err != nil {
		t.Fatalf("expected valid client, got %v", err)
	}
	// Extended 10x horizon is valid by design.
	extended := client
	extended.HorizonTicks = SimulationTotalTicks * 10
	if err := extended.Validate(); err != nil {
		t.Fatalf("expected variable/10x horizon to be valid, got %v", err)
	}

	for profile, wantTier := range map[RiskProfile]int{
		RiskConservative: 2,
		RiskModerate:     3,
		RiskBalanced:     3,
		RiskGrowth:       4,
		RiskAggressive:   5,
	} {
		if tier, err := profile.MaxAllowedRiskTier(); err != nil || tier != wantTier {
			t.Fatalf("MaxAllowedRiskTier(%s) = (%d, %v), want %d", profile, tier, err, wantTier)
		}
	}
	if _, err := RiskProfile("UNKNOWN").MaxAllowedRiskTier(); err == nil {
		t.Fatal("expected error for unknown risk profile")
	}

	invalidClients := []Client{
		{ID: "", Name: "N", Objective: ObjectiveBalanced, RiskProfile: RiskBalanced, BaseCurrency: CurrencyINR, HorizonTicks: 10},
		{ID: "C1", Name: "", Objective: ObjectiveBalanced, RiskProfile: RiskBalanced, BaseCurrency: CurrencyINR, HorizonTicks: 10},
		{ID: "C1", Name: "N", Objective: InvestmentObjective("YOLO"), RiskProfile: RiskBalanced, BaseCurrency: CurrencyINR, HorizonTicks: 10},
		{ID: "C1", Name: "N", Objective: ObjectiveBalanced, RiskProfile: RiskProfile("EXTREME"), BaseCurrency: CurrencyINR, HorizonTicks: 10},
		{ID: "C1", Name: "N", Objective: ObjectiveBalanced, RiskProfile: RiskBalanced, BaseCurrency: Currency("USD"), HorizonTicks: 10},
		{ID: "C1", Name: "N", Objective: ObjectiveBalanced, RiskProfile: RiskBalanced, BaseCurrency: CurrencyINR, HorizonTicks: 0},
	}
	for i, c := range invalidClients {
		if err := c.Validate(); err == nil {
			t.Fatalf("client case %d: expected error", i)
		}
	}

	// AllocationWeights tolerance boundaries (weightSumTol = 0.0001).
	for _, tc := range []struct {
		name    string
		w       AllocationWeights
		wantErr bool
	}{
		{"exact 1", AllocationWeights{AssetBroadMarketEquity: dec("0.20"), AssetShortGovBond: dec("0.60"), AssetCashINR: dec("0.20")}, false},
		{"lower tolerance boundary 0.9999", AllocationWeights{AssetBroadMarketEquity: dec("0.4999"), AssetCashINR: dec("0.5000")}, false},
		{"upper tolerance boundary 1.0001", AllocationWeights{AssetBroadMarketEquity: dec("0.5001"), AssetCashINR: dec("0.5000")}, false},
		{"below tolerance 0.9998", AllocationWeights{AssetBroadMarketEquity: dec("0.4998"), AssetCashINR: dec("0.5000")}, true},
		{"above tolerance 1.0002", AllocationWeights{AssetBroadMarketEquity: dec("0.5002"), AssetCashINR: dec("0.5000")}, true},
		{"empty", AllocationWeights{}, true},
		{"empty key", AllocationWeights{"": dec("1")}, true},
		{"negative weight", AllocationWeights{AssetBroadMarketEquity: dec("-0.10"), AssetShortGovBond: dec("1.10")}, true},
		{"weight > 1", AllocationWeights{AssetBroadMarketEquity: dec("1.05")}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.w.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}

	// Position and Portfolio validation including CASH_INR double-counting guard (L-05).
	if err := (Position{AssetID: AssetCashINR, Quantity: dec("10")}).Validate(); err == nil {
		t.Fatal("expected Position.Validate to reject CASH_INR")
	}
	if err := (Position{AssetID: "", Quantity: dec("1")}).Validate(); err == nil {
		t.Fatal("expected Position.Validate to reject empty AssetID")
	}
	if err := (Position{AssetID: AssetGold, Quantity: dec("-0.1")}).Validate(); err == nil {
		t.Fatal("expected Position.Validate to reject negative quantity")
	}
	invalidPortfolios := []Portfolio{
		{ClientID: "", BaseCurrency: CurrencyINR, Cash: NewINR(decimal.Zero)},
		{ClientID: "P1", BaseCurrency: Currency("USD"), Cash: NewINR(decimal.Zero)},
		{ClientID: "P1", BaseCurrency: CurrencyINR, Cash: Money{Amount: dec("10"), Currency: Currency("USD")}},
		{ClientID: "P1", BaseCurrency: CurrencyINR, Cash: NewINR(dec("-1"))},
		{ClientID: "P1", BaseCurrency: CurrencyINR, Cash: NewINR(decimal.Zero), AccountVersion: -1},
		{ClientID: "P1", BaseCurrency: CurrencyINR, Cash: NewINR(decimal.Zero), Positions: map[AssetID]Position{
			AssetGold: {AssetID: AssetBroadMarketEquity, Quantity: dec("1")},
		}},
		{ClientID: "P1", BaseCurrency: CurrencyINR, Cash: NewINR(decimal.Zero), Positions: map[AssetID]Position{
			AssetCashINR: {AssetID: AssetCashINR, Quantity: dec("10")},
		}},
	}
	for i, p := range invalidPortfolios {
		if err := p.Validate(); err == nil {
			t.Fatalf("portfolio case %d: expected validation error", i)
		}
	}
}

func TestPositionAndPortfolioValuation_M01Regression(t *testing.T) {
	// Standard display position value test.
	pos := Position{AssetID: AssetBroadMarketEquity, Quantity: dec("12.5")}
	price := MarketPrice{AssetID: AssetBroadMarketEquity, Tick: 1, Price: NewINR(dec("100.25"))}

	posExact, err := CalculatePositionValueExact(pos, price)
	if err != nil || !posExact.Amount.Equal(dec("1253.125")) {
		t.Fatalf("CalculatePositionValueExact = (%#v, %v), want 1253.125", posExact, err)
	}
	posVal, err := CalculatePositionValue(pos, price)
	if err != nil {
		t.Fatalf("CalculatePositionValue failed: %v", err)
	}
	assertScaleAndValue(t, "position value", posVal.Amount, ScaleMoney, "1253.12")

	// M-01 Regression: cash 10.00 + three positions worth 0.005 each.
	// Canonical NAV = RoundMoney(10.00 + 3*0.005) = RoundMoney(10.015) = 10.02 INR.
	// Individual rounded display values each round 0.005 -> 0.00 INR (sum with cash = 10.00 INR).
	m01Portfolio := Portfolio{
		ClientID:     "CLIENT-M01",
		BaseCurrency: CurrencyINR,
		Cash:         NewINR(dec("10.00")),
		Positions: map[AssetID]Position{
			AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Quantity: dec("0.005")},
			AssetLargeCapEquity:    {AssetID: AssetLargeCapEquity, Quantity: dec("0.005")},
			AssetMidCapEquity:      {AssetID: AssetMidCapEquity, Quantity: dec("0.005")},
		},
	}
	m01Prices := map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Tick: 0, Price: NewINR(dec("1.00"))},
		AssetLargeCapEquity:    {AssetID: AssetLargeCapEquity, Tick: 0, Price: NewINR(dec("1.00"))},
		AssetMidCapEquity:      {AssetID: AssetMidCapEquity, Tick: 0, Price: NewINR(dec("1.00"))},
	}

	canonicalNAV, err := CalculatePortfolioValue(m01Portfolio, m01Prices)
	if err != nil {
		t.Fatalf("M-01 CalculatePortfolioValue failed: %v", err)
	}
	assertScaleAndValue(t, "M-01 canonical NAV", canonicalNAV.Amount, ScaleMoney, "10.02")

	// Prove exact reconciliation: Cash + sum(CalculatePositionValueExact) rounded once == canonical NAV,
	// whereas sum of rounded display values diverges by 0.02 INR.
	exactSum := m01Portfolio.Cash.Amount
	displaySum := m01Portfolio.Cash.Amount
	for id, p := range m01Portfolio.Positions {
		ev, err := CalculatePositionValueExact(p, m01Prices[id])
		if err != nil {
			t.Fatalf("exact pos %s: %v", id, err)
		}
		dv, err := CalculatePositionValue(p, m01Prices[id])
		if err != nil {
			t.Fatalf("display pos %s: %v", id, err)
		}
		exactSum = exactSum.Add(ev.Amount)
		displaySum = displaySum.Add(dv.Amount)
	}
	if !RoundMoney(exactSum).Equal(canonicalNAV.Amount) {
		t.Fatalf("exact sum rounded (%s) != canonical NAV (%s)", RoundMoney(exactSum).String(), canonicalNAV.Amount.String())
	}
	if !displaySum.Equal(dec("10.00")) {
		t.Fatalf("expected rounded display sum 10.00, got %s", displaySum.String())
	}

	// Cash-only portfolio with empty positions map.
	cashOnly := Portfolio{ClientID: "CASH-ONLY", BaseCurrency: CurrencyINR, Cash: NewINR(dec("5000.00"))}
	navCash, err := CalculatePortfolioValue(cashOnly, nil)
	if err != nil {
		t.Fatalf("cash-only NAV failed: %v", err)
	}
	assertScaleAndValue(t, "cash-only NAV", navCash.Amount, ScaleMoney, "5000.00")

	// Error paths for valuation.
	if _, err := CalculatePositionValue(pos, MarketPrice{AssetID: AssetGold, Tick: 1, Price: NewINR(dec("100"))}); err == nil {
		t.Fatal("expected AssetID mismatch error")
	}
	if _, err := CalculatePortfolioValue(m01Portfolio, map[AssetID]MarketPrice{
		AssetBroadMarketEquity: m01Prices[AssetBroadMarketEquity],
	}); !errors.Is(err, ErrMissingMarketPrice) {
		t.Fatalf("expected ErrMissingMarketPrice, got %v", err)
	}
	badKeyPrices := map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetGold, Tick: 0, Price: NewINR(dec("1.00"))},
		AssetLargeCapEquity:    m01Prices[AssetLargeCapEquity],
		AssetMidCapEquity:      m01Prices[AssetMidCapEquity],
	}
	if _, err := CalculatePortfolioValue(m01Portfolio, badKeyPrices); err == nil {
		t.Fatal("expected error for mismatched price map key")
	}
}

func TestAllocationWeightsCategoryWeightsAndDrift_M02_L06(t *testing.T) {
	universe := DefaultUniverseMap()

	// L-06: Three equal assets -> 0.333333 each, sum = 0.999999 (within weightSumTol = 0.0001).
	equalP := Portfolio{
		ClientID:     "EQUAL-3",
		BaseCurrency: CurrencyINR,
		Cash:         NewINR(decimal.Zero),
		Positions: map[AssetID]Position{
			AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Quantity: dec("1")},
			AssetLargeCapEquity:    {AssetID: AssetLargeCapEquity, Quantity: dec("1")},
			AssetMidCapEquity:      {AssetID: AssetMidCapEquity, Quantity: dec("1")},
		},
	}
	equalPrices := map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Tick: 0, Price: NewINR(dec("100.00"))},
		AssetLargeCapEquity:    {AssetID: AssetLargeCapEquity, Tick: 0, Price: NewINR(dec("100.00"))},
		AssetMidCapEquity:      {AssetID: AssetMidCapEquity, Tick: 0, Price: NewINR(dec("100.00"))},
	}
	eqWeights, eqCashW, err := CalculateAllocationWeights(equalP, equalPrices)
	if err != nil {
		t.Fatalf("three equal assets weights failed: %v", err)
	}
	weightSum := eqCashW
	for id, w := range eqWeights {
		assertScaleAndValue(t, string(id), w, ScaleWeight, "0.333333")
		weightSum = weightSum.Add(w)
	}
	assertScaleAndValue(t, "3-equal weight sum", weightSum, ScaleWeight, "0.999999")
	combinedEqual, err := CombineWeightsWithCash(eqWeights, eqCashW)
	if err != nil {
		t.Fatalf("CombineWeightsWithCash failed for 0.999999 within tolerance: %v", err)
	}
	if _, err := CombineWeightsWithCash(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("0.5")}, dec("1.2")); err == nil {
		t.Fatal("expected CombineWeightsWithCash to reject cash > 1")
	}
	if _, err := CombineWeightsWithCash(map[AssetID]decimal.Decimal{AssetCashINR: dec("0.5")}, dec("0.5")); err == nil {
		t.Fatal("expected CombineWeightsWithCash to reject CASH_INR in assetWeights")
	}
	if _, err := CombineWeightsWithCash(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("1.2")}, dec("0")); err == nil {
		t.Fatal("expected CombineWeightsWithCash to reject asset weight > 1")
	}
	if _, err := CombineWeightsWithCash(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("0.4")}, dec("0.4")); err == nil {
		t.Fatal("expected CombineWeightsWithCash to reject sum != 1")
	}

	// Category weights for 3 equal assets + zero cash.
	eqCat, err := CalculateCategoryWeights(eqWeights, eqCashW, universe)
	if err != nil {
		t.Fatalf("CalculateCategoryWeights equal failed: %v", err)
	}
	assertScaleAndValue(t, "equity cat sum", eqCat[CategoryEquity], ScaleWeight, "0.999999")

	// Cash-only allocation weights -> cashWeight = 1.000000, valid category weights.
	cashOnlyP := Portfolio{ClientID: "CASH-100", BaseCurrency: CurrencyINR, Cash: NewINR(dec("5000"))}
	cwMap, cw, err := CalculateAllocationWeights(cashOnlyP, nil)
	if err != nil || len(cwMap) != 0 {
		t.Fatalf("cash-only weights = (%#v, %s, %v)", cwMap, cw.String(), err)
	}
	assertScaleAndValue(t, "cash-only weight", cw, ScaleWeight, "1.000000")
	cashCat, err := CalculateCategoryWeights(cwMap, cw, universe)
	if err != nil {
		t.Fatalf("cash-only category weights failed: %v", err)
	}
	assertScaleAndValue(t, "cash-only category", cashCat[CategoryCash], ScaleWeight, "1.000000")

	// Zero total NAV -> ErrZeroPortfolioValue.
	empty := Portfolio{ClientID: "EMPTY", BaseCurrency: CurrencyINR, Cash: NewINR(decimal.Zero)}
	if _, _, err := CalculateAllocationWeights(empty, equalPrices); !errors.Is(err, ErrZeroPortfolioValue) {
		t.Fatalf("expected ErrZeroPortfolioValue, got %v", err)
	}

	// M-02 & L-05 rejection cases for CalculateCategoryWeights.
	for _, tc := range []struct {
		name   string
		assets map[AssetID]decimal.Decimal
		cash   decimal.Decimal
	}{
		{"empty allocation", nil, decimal.Zero},
		{"asset weight > 1", map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("2.0")}, dec("0.5")},
		{"cash weight > 1", map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("0.0")}, dec("1.5")},
		{"negative asset weight", map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("-0.1")}, dec("1.1")},
		{"negative cash weight", map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("1.1")}, dec("-0.1")},
		{"CASH_INR double counting", map[AssetID]decimal.Decimal{AssetCashINR: dec("0.5")}, dec("0.5")},
		{"sum != 1", map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("0.8")}, dec("0.8")},
		{"unknown catalog asset", map[AssetID]decimal.Decimal{"UNKNOWN": dec("1.0")}, dec("0")},
	} {
		t.Run("cat_reject_"+tc.name, func(t *testing.T) {
			if _, err := CalculateCategoryWeights(tc.assets, tc.cash, universe); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// M-02 rejection & missing-key behavior for CalculatePortfolioDrift.
	target := AllocationWeights{
		AssetBroadMarketEquity: dec("0.60"),
		AssetCashINR:           dec("0.40"),
	}
	actual := map[AssetID]decimal.Decimal{
		AssetBroadMarketEquity: dec("0.65"),
		AssetCashINR:           dec("0.35"),
	}
	drift, err := CalculatePortfolioDrift(actual, target)
	if err != nil {
		t.Fatalf("CalculatePortfolioDrift failed: %v", err)
	}
	assertScaleAndValue(t, "signed drift equity", drift.ByAsset[AssetBroadMarketEquity].SignedDrift, ScaleWeight, "0.050000")
	assertScaleAndValue(t, "signed drift cash", drift.ByAsset[AssetCashINR].SignedDrift, ScaleWeight, "-0.050000")
	assertScaleAndValue(t, "max abs drift", drift.MaxAbsDrift, ScaleWeight, "0.050000")
	assertScaleAndValue(t, "total abs drift", drift.TotalAbsDrift, ScaleWeight, "0.100000")

	// Missing keys on both sides with complete sum = 1.
	driftCross, err := CalculatePortfolioDrift(
		map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("0.50"), AssetMidCapEquity: dec("0.50")},
		AllocationWeights{AssetBroadMarketEquity: dec("0.60"), AssetShortGovBond: dec("0.40")},
	)
	if err != nil {
		t.Fatalf("cross-key drift failed: %v", err)
	}
	assertScaleAndValue(t, "missing target key actual=0.50", driftCross.ByAsset[AssetMidCapEquity].SignedDrift, ScaleWeight, "0.500000")
	assertScaleAndValue(t, "missing actual key target=0.40", driftCross.ByAsset[AssetShortGovBond].SignedDrift, ScaleWeight, "-0.400000")
	assertScaleAndValue(t, "combined equal drift vs same", combinedEqual[AssetBroadMarketEquity], ScaleWeight, "0.333333")

	// M-02: Invalid drift inputs must fail closed.
	if _, err := CalculatePortfolioDrift(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("1.5")}, target); err == nil {
		t.Fatal("expected error for actual weight > 1")
	}
	if _, err := CalculatePortfolioDrift(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("0.5")}, target); err == nil {
		t.Fatal("expected error for actual weights not summing to 1")
	}
	if _, err := CalculatePortfolioDrift(actual, AllocationWeights{AssetBroadMarketEquity: dec("0.5")}); err == nil {
		t.Fatal("expected error for invalid target weights")
	}
}

func TestReturnsAndVolatility_M02Regression(t *testing.T) {
	r, err := CalculateSimpleReturn(NewINR(dec("100000")), NewINR(dec("105000")))
	if err != nil {
		t.Fatalf("CalculateSimpleReturn failed: %v", err)
	}
	assertScaleAndValue(t, "simple return", r, ScaleMetric, "0.05000000")

	// Positive return > 1 (e.g. +150%) is valid.
	bigGain, err := CalculatePortfolioReturn(NewINR(dec("100000")), NewINR(dec("250000")))
	if err != nil {
		t.Fatalf("big gain failed: %v", err)
	}
	assertScaleAndValue(t, "cumulative +150% return", bigGain, ScaleMetric, "1.50000000")

	totalLoss, err := CalculatePortfolioReturn(NewINR(dec("100000")), NewINR(dec("0")))
	if err != nil {
		t.Fatalf("total loss failed: %v", err)
	}
	assertScaleAndValue(t, "total loss", totalLoss, ScaleMetric, "-1.00000000")

	if _, err := CalculateSimpleReturn(NewINR(dec("0")), NewINR(dec("100"))); !errors.Is(err, ErrZeroPreviousValue) {
		t.Fatalf("expected ErrZeroPreviousValue, got %v", err)
	}

	series, err := CalculatePeriodReturns([]Money{
		NewINR(dec("100")),
		NewINR(dec("110")),
		NewINR(dec("99")),
	})
	if err != nil {
		t.Fatalf("CalculatePeriodReturns failed: %v", err)
	}
	if len(series) != 2 {
		t.Fatalf("expected 2 returns, got %d", len(series))
	}
	assertScaleAndValue(t, "period 1", series[0], ScaleMetric, "0.10000000")
	assertScaleAndValue(t, "period 2", series[1], ScaleMetric, "-0.10000000")

	if _, err := CalculatePeriodReturns([]Money{NewINR(dec("100"))}); !errors.Is(err, ErrInsufficientObservations) {
		t.Fatalf("expected ErrInsufficientObservations, got %v", err)
	}

	// Sample volatility worked example + non-zero mean + monthly annualization.
	res, err := CalculateVolatility([]decimal.Decimal{
		dec("0.01"), dec("-0.01"), dec("0.01"), dec("-0.01"),
	}, TradingDaysPerYear)
	if err != nil {
		t.Fatalf("CalculateVolatility failed: %v", err)
	}
	assertScaleAndValue(t, "mean", res.MeanReturn, ScaleMetric, "0.00000000")
	assertScaleAndValue(t, "periodic vol", res.PeriodicVolatility, ScaleMetric, "0.01154701")
	assertScaleAndValue(t, "annualized vol", res.AnnualizedVolatility, ScaleMetric, "0.18330303")

	monthlyRes, err := CalculateVolatility([]decimal.Decimal{dec("0.01"), dec("0.02"), dec("0.03")}, 12)
	if err != nil {
		t.Fatalf("monthly CalculateVolatility failed: %v", err)
	}
	assertScaleAndValue(t, "monthly mean", monthlyRes.MeanReturn, ScaleMetric, "0.02000000")
	assertScaleAndValue(t, "monthly periodic vol", monthlyRes.PeriodicVolatility, ScaleMetric, "0.01000000")
	assertScaleAndValue(t, "monthly annualized vol", monthlyRes.AnnualizedVolatility, ScaleMetric, "0.03464102")

	// Positive returns > 1 (e.g. +150%, +200%) and boundary -1 (-100%) are allowed.
	if _, err := CalculateVolatility([]decimal.Decimal{dec("-1"), dec("1.5")}, TradingDaysPerYear); err != nil {
		t.Fatalf("expected boundary returns [-1, 1.5] to be valid, got %v", err)
	}

	// M-02: Simple returns < -1 MUST be rejected.
	if _, err := CalculateVolatility([]decimal.Decimal{dec("-2.0"), dec("0.5")}, TradingDaysPerYear); err == nil {
		t.Fatal("expected error for impossible return -2.0 (< -1)")
	}
	if _, err := CalculateVolatility([]decimal.Decimal{dec("-1.000001"), dec("0.1")}, TradingDaysPerYear); err == nil {
		t.Fatal("expected error for return -1.000001 (< -1)")
	}
	if _, err := CalculateVolatility([]decimal.Decimal{dec("0.01")}, TradingDaysPerYear); !errors.Is(err, ErrInsufficientObservations) {
		t.Fatalf("expected ErrInsufficientObservations, got %v", err)
	}
	if _, err := CalculateVolatility([]decimal.Decimal{dec("0.01"), dec("0.02")}, 0); err == nil {
		t.Fatal("expected error for non-positive periodsPerYear")
	}
}

func TestCalculateMaxDrawdown_L03Regression(t *testing.T) {
	tests := []struct {
		name       string
		values     []Money
		wantMDD    string
		wantPeak   string
		wantTrough string
		wantPeakI  int
		wantTrI    int
		wantErr    bool
	}{
		{
			name: "worked 20pct drawdown",
			values: []Money{
				NewINR(dec("100000")),
				NewINR(dec("120000")),
				NewINR(dec("96000")),
				NewINR(dec("110000")),
			},
			wantMDD:    "0.20000000",
			wantPeak:   "120000",
			wantTrough: "96000",
			wantPeakI:  1,
			wantTrI:    2,
		},
		{
			name: "L-03 high-precision peak and trough preserved for exact recomputation",
			values: []Money{
				NewINR(dec("80.000")),
				NewINR(dec("50.001")),
			},
			wantMDD:    "0.37498750",
			wantPeak:   "80.000",
			wantTrough: "50.001",
			wantPeakI:  0,
			wantTrI:    1,
		},
		{
			name: "recovery and deeper second drawdown",
			values: []Money{
				NewINR(dec("100")),
				NewINR(dec("80")),
				NewINR(dec("120")),
				NewINR(dec("60")),
			},
			wantMDD:    "0.50000000",
			wantPeak:   "120",
			wantTrough: "60",
			wantPeakI:  2,
			wantTrI:    3,
		},
		{
			name: "zero trough full loss",
			values: []Money{
				NewINR(dec("100")),
				NewINR(dec("0")),
				NewINR(dec("50")),
			},
			wantMDD:    "1.00000000",
			wantPeak:   "100",
			wantTrough: "0",
			wantPeakI:  0,
			wantTrI:    1,
		},
		{
			name: "monotonic growth zero drawdown",
			values: []Money{
				NewINR(dec("100000")),
				NewINR(dec("105000")),
				NewINR(dec("112000")),
			},
			wantMDD:    "0.00000000",
			wantPeak:   "100000",
			wantTrough: "100000",
			wantPeakI:  0,
			wantTrI:    0,
		},
		{
			name: "single point zero drawdown",
			values: []Money{
				NewINR(dec("100000")),
			},
			wantMDD:    "0.00000000",
			wantPeak:   "100000",
			wantTrough: "100000",
			wantPeakI:  0,
			wantTrI:    0,
		},
		{
			name:    "empty series errors",
			values:  []Money{},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := CalculateMaxDrawdown(tc.values)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertScaleAndValue(t, "MaxDrawdown", res.MaxDrawdown, ScaleMetric, tc.wantMDD)
			if !res.PeakValue.Amount.Equal(dec(tc.wantPeak)) || !res.TroughValue.Amount.Equal(dec(tc.wantTrough)) {
				t.Fatalf("peak/trough = (%s, %s), want (%s, %s)", res.PeakValue.Amount.String(), res.TroughValue.Amount.String(), tc.wantPeak, tc.wantTrough)
			}
			if res.PeakIndex != tc.wantPeakI || res.TroughIndex != tc.wantTrI {
				t.Fatalf("indices = (%d, %d), want (%d, %d)", res.PeakIndex, res.TroughIndex, tc.wantPeakI, tc.wantTrI)
			}
			// L-03 invariant: recomputing MDD from reported PeakValue and TroughValue matches MaxDrawdown.
			recomputed := RoundMetric(res.PeakValue.Amount.Sub(res.TroughValue.Amount).DivRound(res.PeakValue.Amount, IntermediateDivisionPrecision))
			if !recomputed.Equal(res.MaxDrawdown) {
				t.Fatalf("recomputed MDD %s != reported MaxDrawdown %s", recomputed.String(), res.MaxDrawdown.String())
			}
		})
	}
}

func TestCalculateTransactionCost_L01AndL05Regression(t *testing.T) {
	schedule := FeeSchedule{
		RateBps:    dec("10"), // 10 bps = 0.10%
		MinimumFee: NewINR(dec("15.00")),
	}

	// Proportional fee exceeds minimum: 10 * 5000 = 50000 -> 0.10% = 50.00 INR
	large, err := CalculateTransactionCost(dec("10"), NewINR(dec("5000.00")), schedule)
	if err != nil {
		t.Fatalf("large order cost failed: %v", err)
	}
	assertScaleAndValue(t, "large gross", large.GrossNotional.Amount, ScaleMoney, "50000.00")
	assertScaleAndValue(t, "large fee", large.Fee.Amount, ScaleMoney, "50.00")

	// Exact minimum fee tie: 15000 * 10 bps = 15.00 == MinimumFee 15.00
	tie, err := CalculateTransactionCost(dec("15"), NewINR(dec("1000.00")), schedule)
	if err != nil {
		t.Fatalf("tie order cost failed: %v", err)
	}
	assertScaleAndValue(t, "tie fee", tie.Fee.Amount, ScaleMoney, "15.00")

	// Minimum fee floor applies: 0.5 * 1000 = 500 -> 0.10% = 0.50 < 15.00 -> 15.00 INR
	small, err := CalculateTransactionCost(dec("0.5"), NewINR(dec("1000.00")), schedule)
	if err != nil {
		t.Fatalf("small order cost failed: %v", err)
	}
	assertScaleAndValue(t, "small gross", small.GrossNotional.Amount, ScaleMoney, "500.00")
	assertScaleAndValue(t, "small min fee", small.Fee.Amount, ScaleMoney, "15.00")

	// L-01: Single-rounding from unrounded ExactNotional (zero minimum fee).
	noMin1Bps := FeeSchedule{RateBps: dec("1"), MinimumFee: NewINR(dec("0.00"))}
	// 50.001 * 1 bp = 0.0050001 -> half-even 0.01 INR (old rounded-notional code produced 0.00)
	case50, err := CalculateTransactionCost(dec("50.001"), NewINR(dec("1.00")), noMin1Bps)
	if err != nil {
		t.Fatalf("50.001 @ 1bp failed: %v", err)
	}
	if !case50.ExactNotional.Amount.Equal(dec("50.001")) {
		t.Fatalf("expected ExactNotional 50.001, got %s", case50.ExactNotional.Amount.String())
	}
	assertScaleAndValue(t, "50.001 gross", case50.GrossNotional.Amount, ScaleMoney, "50.00")
	assertScaleAndValue(t, "50.001 @ 1bp fee", case50.Fee.Amount, ScaleMoney, "0.01")

	// 149.995 * 1 bp = 0.0149995 -> half-even 0.01 INR (old rounded-notional code produced 0.02)
	case149, err := CalculateTransactionCost(dec("149.995"), NewINR(dec("1.00")), noMin1Bps)
	if err != nil {
		t.Fatalf("149.995 @ 1bp failed: %v", err)
	}
	assertScaleAndValue(t, "149.995 gross", case149.GrossNotional.Amount, ScaleMoney, "150.00")
	assertScaleAndValue(t, "149.995 @ 1bp fee", case149.Fee.Amount, ScaleMoney, "0.01")

	// L-01: Sub-half-paisa trade whose gross notional rounds to 0.00 INR is rejected.
	if _, err := CalculateTransactionCost(dec("1"), NewINR(dec("0.005")), schedule); !errors.Is(err, ErrZeroSettlementNotional) {
		t.Fatalf("expected ErrZeroSettlementNotional for 0.005 INR notional, got %v", err)
	}

	// L-05: FeeSchedule validation bounds.
	invalidSchedules := []FeeSchedule{
		{RateBps: dec("-1"), MinimumFee: NewINR(dec("0"))},
		{RateBps: dec("10001"), MinimumFee: NewINR(dec("0"))},
		{RateBps: dec("10"), MinimumFee: NewINR(dec("-1"))},
		{RateBps: dec("10"), MinimumFee: NewINR(dec("15.005"))},
		{RateBps: dec("10"), MinimumFee: Money{Amount: dec("0"), Currency: Currency("USD")}},
	}
	for i, fs := range invalidSchedules {
		if _, err := CalculateTransactionCost(dec("10"), NewINR(dec("100")), fs); err == nil {
			t.Fatalf("schedule case %d: expected error", i)
		}
	}

	if _, err := CalculateTransactionCost(dec("0"), NewINR(dec("100")), schedule); err == nil {
		t.Fatal("expected error for zero quantity")
	}
	if _, err := CalculateTransactionCost(dec("1"), NewINR(dec("-10")), schedule); err == nil {
		t.Fatal("expected error for negative price")
	}
}

func TestTradeProposalAndMarketPriceValidation(t *testing.T) {
	validProposal := TradeProposal{
		ProposalID:     "PROP-001",
		IdempotencyKey: "IDEMP-001",
		ClientID:       "CLIENT-001",
		Tick:           5,
		AssetID:        AssetBroadMarketEquity,
		Side:           SideBuy,
		Quantity:       dec("1.250000"),
		ReferencePrice: NewINR(dec("1000.00")),
		Rationale:      "rebalance underweight equity",
	}
	if err := validProposal.Validate(); err != nil {
		t.Fatalf("expected valid proposal, got %v", err)
	}

	invalidProposals := []struct {
		name string
		mod  func(p *TradeProposal)
	}{
		{"empty proposal ID", func(p *TradeProposal) { p.ProposalID = "" }},
		{"empty idempotency key", func(p *TradeProposal) { p.IdempotencyKey = "" }},
		{"empty client ID", func(p *TradeProposal) { p.ClientID = "" }},
		{"negative tick", func(p *TradeProposal) { p.Tick = -1 }},
		{"empty asset ID", func(p *TradeProposal) { p.AssetID = "" }},
		{"non-tradable CASH_INR", func(p *TradeProposal) { p.AssetID = AssetCashINR }},
		{"invalid side", func(p *TradeProposal) { p.Side = TradeSide("HOLD") }},
		{"zero quantity", func(p *TradeProposal) { p.Quantity = decimal.Zero }},
		{"negative quantity", func(p *TradeProposal) { p.Quantity = dec("-1") }},
		{"zero price", func(p *TradeProposal) { p.ReferencePrice = NewINR(decimal.Zero) }},
		{"foreign currency", func(p *TradeProposal) { p.ReferencePrice = Money{Amount: dec("10"), Currency: Currency("USD")} }},
	}

	for _, tc := range invalidProposals {
		t.Run(tc.name, func(t *testing.T) {
			p := validProposal
			tc.mod(&p)
			if err := p.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	if err := (MarketPrice{AssetID: "", Tick: 0, Price: NewINR(dec("100"))}).Validate(); err == nil {
		t.Fatal("expected error for empty asset ID")
	}
	if err := (MarketPrice{AssetID: AssetGold, Tick: -1, Price: NewINR(dec("5000"))}).Validate(); err == nil {
		t.Fatal("expected error for negative market tick")
	}
	if err := (MarketPrice{AssetID: AssetGold, Tick: 0, Price: NewINR(dec("0"))}).Validate(); err == nil {
		t.Fatal("expected error for zero market price")
	}
	if err := (MarketPrice{AssetID: AssetGold, Tick: 0, Price: Money{Amount: dec("10"), Currency: Currency("USD")}}).Validate(); err == nil {
		t.Fatal("expected error for foreign currency market price")
	}
}

func TestCurrencyMismatchAndNegativeInputGuards(t *testing.T) {
	usdMoney := Money{Amount: dec("100"), Currency: Currency("USD")}
	inrMoney := NewINR(dec("100"))

	if _, err := CalculateSimpleReturn(inrMoney, usdMoney); err == nil {
		t.Fatal("expected error on currency mismatch in CalculateSimpleReturn")
	}
	if _, err := CalculatePortfolioReturn(inrMoney, usdMoney); err == nil {
		t.Fatal("expected error on currency mismatch in CalculatePortfolioReturn")
	}
	if _, err := CalculateSimpleReturn(inrMoney, NewINR(dec("-1"))); err == nil {
		t.Fatal("expected error on negative current value in CalculateSimpleReturn")
	}
	if _, err := CalculatePeriodReturns([]Money{inrMoney, usdMoney}); err == nil {
		t.Fatal("expected error on currency mismatch in CalculatePeriodReturns")
	}
	if _, err := CalculatePeriodReturns([]Money{inrMoney, NewINR(dec("0")), inrMoney}); err == nil {
		t.Fatal("expected error on intermediate zero value in CalculatePeriodReturns")
	}
	if _, err := CalculateMaxDrawdown([]Money{inrMoney, usdMoney}); err == nil {
		t.Fatal("expected error on currency mismatch in CalculateMaxDrawdown")
	}
	if _, err := CalculateMaxDrawdown([]Money{inrMoney, NewINR(dec("-5"))}); err == nil {
		t.Fatal("expected error on negative valuation in CalculateMaxDrawdown")
	}
	if _, err := CalculateMaxDrawdown([]Money{NewINR(dec("0")), inrMoney}); err == nil {
		t.Fatal("expected error on zero initial valuation in CalculateMaxDrawdown")
	}
}

func TestCleanupPass_R01_R02_R03_R05(t *testing.T) {
	// R-01: Documented finite-guard behavior for adversarial 1e-45 tie inputs:
	// result stays within 1 ulp (1e-16) of exact 16dp tie and rounds cleanly at 8dp ScaleMetric.
	tieRoot := dec("0.12345678901234555").Sub(dec("1e-45"))
	tieInput := tieRoot.Mul(tieRoot)
	gotSqrt, err := DecimalSqrt(tieInput)
	if err != nil {
		t.Fatalf("DecimalSqrt adversarial tie input failed: %v", err)
	}
	if gotSqrt.Sub(tieRoot).Abs().GreaterThan(dec("1e-16")) {
		t.Fatalf("DecimalSqrt adversarial tie error exceeded 1e-16: got %s, ref %s", gotSqrt.String(), tieRoot.String())
	}
	if RoundMetric(gotSqrt).StringFixed(ScaleMetric) != "0.12345679" {
		t.Fatalf("8dp metric rounding affected: got %s", RoundMetric(gotSqrt).StringFixed(ScaleMetric))
	}

	// R-02: Category weights at upper 1-bps sum tolerance boundary (1.000100) while rejecting individual > 1.
	universe := DefaultUniverseMap()
	catBoundary, err := CalculateCategoryWeights(
		map[AssetID]decimal.Decimal{
			AssetBroadMarketEquity: dec("0.5001"),
			AssetLargeCapEquity:    dec("0.5000"),
		},
		decimal.Zero,
		universe,
	)
	if err != nil {
		t.Fatalf("R-02 boundary category weights failed: %v", err)
	}
	assertScaleAndValue(t, "R-02 equity tolerance boundary", catBoundary[CategoryEquity], ScaleWeight, "1.000100")

	// R-03: Remaining Money/Constructor success & invalid currency branches.
	posMoney, err := NewNonNegativeMoney(dec("250.50"), CurrencyINR)
	if err != nil || !posMoney.Amount.Equal(dec("250.50")) {
		t.Fatalf("NewNonNegativeMoney success = (%#v, %v)", posMoney, err)
	}
	parsedMoney, err := INRFromString(" 123.45 ")
	if err != nil || !parsedMoney.Amount.Equal(dec("123.45")) {
		t.Fatalf("INRFromString success = (%#v, %v)", parsedMoney, err)
	}
	scaledPos, err := posMoney.MulNonNegativeDecimal(dec("2"))
	if err != nil || !scaledPos.Amount.Equal(dec("501.00")) {
		t.Fatalf("MulNonNegativeDecimal success = (%#v, %v)", scaledPos, err)
	}
	if _, err := (Money{Amount: dec("10"), Currency: Currency("USD")}).MulDecimal(dec("2")); err == nil {
		t.Fatal("expected MulDecimal to reject invalid currency")
	}

	// R-03: CalculatePositionValueExact & CalculatePortfolioValue uncovered error/skip paths.
	if _, err := CalculatePositionValueExact(Position{AssetID: "", Quantity: dec("1")}, MarketPrice{AssetID: AssetGold, Tick: 0, Price: NewINR(dec("10"))}); err == nil {
		t.Fatal("expected invalid position error")
	}
	if _, err := CalculatePositionValueExact(Position{AssetID: AssetGold, Quantity: dec("1")}, MarketPrice{AssetID: AssetGold, Tick: -1, Price: NewINR(dec("10"))}); err == nil {
		t.Fatal("expected invalid price error")
	}

	zeroQtyPortfolio := Portfolio{
		ClientID:     "ZERO-QTY",
		BaseCurrency: CurrencyINR,
		Cash:         NewINR(dec("100.00")),
		Positions: map[AssetID]Position{
			AssetGold:              {AssetID: AssetGold, Quantity: decimal.Zero},
			AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Quantity: dec("1")},
		},
	}
	validPrices := map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Tick: 1, Price: NewINR(dec("50.00"))},
	}
	navZeroSkip, err := CalculatePortfolioValue(zeroQtyPortfolio, validPrices)
	if err != nil || !navZeroSkip.Amount.Equal(dec("150.00")) {
		t.Fatalf("CalculatePortfolioValue zero-qty skip = (%#v, %v)", navZeroSkip, err)
	}
	if _, err := CalculatePortfolioValue(Portfolio{ClientID: ""}, validPrices); err == nil {
		t.Fatal("expected invalid portfolio error")
	}
	if _, err := CalculatePortfolioValue(zeroQtyPortfolio, map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Tick: 1, Price: Money{Amount: dec("50"), Currency: Currency("USD")}},
	}); err == nil {
		t.Fatal("expected currency mismatch error in CalculatePortfolioValue")
	}

	// R-03: CalculateAllocationWeights uncovered error/skip paths.
	wZeroSkip, cwZeroSkip, err := CalculateAllocationWeights(zeroQtyPortfolio, validPrices)
	if err != nil || !wZeroSkip[AssetGold].IsZero() || !cwZeroSkip.Equal(RoundWeight(dec("100").Div(dec("150")))) {
		t.Fatalf("CalculateAllocationWeights zero-qty skip = (%#v, %s, %v)", wZeroSkip, cwZeroSkip.String(), err)
	}
	if _, _, err := CalculateAllocationWeights(Portfolio{ClientID: ""}, validPrices); err == nil {
		t.Fatal("expected invalid portfolio error in CalculateAllocationWeights")
	}
	if _, _, err := CalculateAllocationWeights(zeroQtyPortfolio, map[AssetID]MarketPrice{}); !errors.Is(err, ErrMissingMarketPrice) {
		t.Fatalf("expected ErrMissingMarketPrice in CalculateAllocationWeights, got %v", err)
	}
	if _, _, err := CalculateAllocationWeights(zeroQtyPortfolio, map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetGold, Tick: 1, Price: NewINR(dec("50"))},
	}); err == nil {
		t.Fatal("expected price-key mismatch in CalculateAllocationWeights")
	}
	if _, _, err := CalculateAllocationWeights(zeroQtyPortfolio, map[AssetID]MarketPrice{
		AssetBroadMarketEquity: {AssetID: AssetBroadMarketEquity, Tick: 1, Price: Money{Amount: dec("50"), Currency: Currency("USD")}},
	}); err == nil {
		t.Fatal("expected currency mismatch in CalculateAllocationWeights")
	}

	// R-03: CombineWeightsWithCash empty asset ID & CalculateCategoryWeights malformed catalog.
	if _, err := CombineWeightsWithCash(map[AssetID]decimal.Decimal{"": dec("0.5")}, dec("0.5")); err == nil {
		t.Fatal("expected CombineWeightsWithCash to reject empty asset ID")
	}
	badCatCatalog := DefaultUniverseMap()
	badCatCatalog[AssetBroadMarketEquity] = Asset{ID: AssetBroadMarketEquity, Name: "Bad", Category: AssetCategory("INVALID"), Currency: CurrencyINR, RiskTier: 1, Tradable: true}
	if _, err := CalculateCategoryWeights(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("1")}, decimal.Zero, badCatCatalog); err == nil {
		t.Fatal("expected CalculateCategoryWeights to reject invalid catalog category")
	}
	mismatchCatalog := DefaultUniverseMap()
	mismatchCatalog[AssetBroadMarketEquity] = Asset{ID: AssetGold, Name: "Mismatch", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 1, Tradable: true}
	if _, err := CalculateCategoryWeights(map[AssetID]decimal.Decimal{AssetBroadMarketEquity: dec("1")}, decimal.Zero, mismatchCatalog); err == nil {
		t.Fatal("expected CalculateCategoryWeights to reject mismatched catalog Asset.ID")
	}

	// R-05: Fixed DefaultUniverse enforcement rejects unregistered AssetIDs everywhere.
	unregistered := AssetID("NOT_IN_UNIVERSE")
	if err := (Position{AssetID: unregistered, Quantity: dec("1")}).Validate(); err == nil {
		t.Fatal("expected Position.Validate to reject unregistered asset")
	}
	if err := (MarketPrice{AssetID: unregistered, Tick: 0, Price: NewINR(dec("100"))}).Validate(); err == nil {
		t.Fatal("expected MarketPrice.Validate to reject unregistered asset")
	}
	if err := (TradeProposal{
		ProposalID: "P1", IdempotencyKey: "K1", ClientID: "C1", Tick: 0,
		AssetID: unregistered, Side: SideBuy, Quantity: dec("1"), ReferencePrice: NewINR(dec("100")),
	}).Validate(); err == nil {
		t.Fatal("expected TradeProposal.Validate to reject unregistered asset")
	}
	if err := (AllocationWeights{unregistered: dec("1")}).Validate(); err == nil {
		t.Fatal("expected AllocationWeights.Validate to reject unregistered asset")
	}
	if _, err := CombineWeightsWithCash(map[AssetID]decimal.Decimal{unregistered: dec("0.5")}, dec("0.5")); err == nil {
		t.Fatal("expected CombineWeightsWithCash to reject unregistered asset")
	}
	if _, err := CalculateCategoryWeights(map[AssetID]decimal.Decimal{unregistered: dec("1")}, decimal.Zero, universe); err == nil {
		t.Fatal("expected CalculateCategoryWeights to reject unregistered asset")
	}
}
