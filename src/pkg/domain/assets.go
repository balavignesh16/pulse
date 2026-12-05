package domain

import (
	"errors"
	"fmt"
	"strings"
)

// AssetCategory classifies instruments by broad economic risk/return role.
type AssetCategory string

const (
	CategoryEquity AssetCategory = "EQUITY"
	CategoryBond   AssetCategory = "BOND"
	CategoryGold   AssetCategory = "GOLD"
	CategoryCash   AssetCategory = "CASH"
)

// Validate checks whether the AssetCategory is recognized.
func (c AssetCategory) Validate() error {
	switch c {
	case CategoryEquity, CategoryBond, CategoryGold, CategoryCash:
		return nil
	default:
		return fmt.Errorf("invalid asset category %q", c)
	}
}

// AssetID uniquely identifies a synthetic instrument in the PULSE asset universe.
type AssetID string

// Canonical synthetic instrument identifiers (ADR-011).
const (
	AssetBroadMarketEquity AssetID = "EQ_BROAD"
	AssetLargeCapEquity    AssetID = "EQ_LARGECAP"
	AssetMidCapEquity      AssetID = "EQ_MIDCAP"
	AssetShortGovBond      AssetID = "BOND_GOV_SHORT"
	AssetMediumGovBond     AssetID = "BOND_GOV_MED"
	AssetHighGradeCorpBond AssetID = "BOND_CORP_HG"
	AssetGold              AssetID = "GOLD"
	AssetCashINR           AssetID = "CASH_INR"
)

// Asset describes a tradable or cash synthetic instrument in the simulation universe.
type Asset struct {
	ID       AssetID
	Name     string
	Category AssetCategory
	Currency Currency
	RiskTier int // 1 (lowest risk, e.g. cash/short gov bond) to 5 (highest)
	Tradable bool
}

// Validate verifies structural validity of an Asset definition.
func (a Asset) Validate() error {
	if strings.TrimSpace(string(a.ID)) == "" {
		return errors.New("asset ID must not be empty")
	}
	if strings.TrimSpace(a.Name) == "" {
		return fmt.Errorf("asset %s name must not be empty", a.ID)
	}
	if err := a.Category.Validate(); err != nil {
		return fmt.Errorf("asset %s: %w", a.ID, err)
	}
	if err := a.Currency.Validate(); err != nil {
		return fmt.Errorf("asset %s: %w", a.ID, err)
	}
	if a.RiskTier < 1 || a.RiskTier > 5 {
		return fmt.Errorf("asset %s risk tier must be in [1,5], got %d", a.ID, a.RiskTier)
	}
	return nil
}

// DefaultUniverse returns the approved 8-instrument synthetic INR universe (ADR-011).
func DefaultUniverse() []Asset {
	return []Asset{
		{ID: AssetBroadMarketEquity, Name: "Broad-Market Equity", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 3, Tradable: true},
		{ID: AssetLargeCapEquity, Name: "Large-Cap Equity", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 3, Tradable: true},
		{ID: AssetMidCapEquity, Name: "Mid-Cap Equity", Category: CategoryEquity, Currency: CurrencyINR, RiskTier: 4, Tradable: true},
		{ID: AssetShortGovBond, Name: "Short-Duration Government Bond", Category: CategoryBond, Currency: CurrencyINR, RiskTier: 1, Tradable: true},
		{ID: AssetMediumGovBond, Name: "Medium-Duration Government Bond", Category: CategoryBond, Currency: CurrencyINR, RiskTier: 2, Tradable: true},
		{ID: AssetHighGradeCorpBond, Name: "High-Grade Corporate Bond", Category: CategoryBond, Currency: CurrencyINR, RiskTier: 2, Tradable: true},
		{ID: AssetGold, Name: "Gold", Category: CategoryGold, Currency: CurrencyINR, RiskTier: 3, Tradable: true},
		{ID: AssetCashINR, Name: "Cash", Category: CategoryCash, Currency: CurrencyINR, RiskTier: 1, Tradable: false},
	}
}

// DefaultUniverseMap indexes DefaultUniverse by AssetID for O(1) lookup.
func DefaultUniverseMap() map[AssetID]Asset {
	assets := DefaultUniverse()
	m := make(map[AssetID]Asset, len(assets))
	for _, a := range assets {
		m[a.ID] = a
	}
	return m
}

var defaultUniverseRegistry = DefaultUniverseMap()

// LookupAsset returns the registered Asset definition from DefaultUniverse if present.
func LookupAsset(id AssetID) (Asset, bool) {
	a, ok := defaultUniverseRegistry[id]
	return a, ok
}

// IsRegisteredAsset reports whether id belongs to the fixed 8-instrument DefaultUniverse.
func IsRegisteredAsset(id AssetID) bool {
	_, ok := defaultUniverseRegistry[id]
	return ok
}

// MarketPrice represents an observed price for a single asset at a specific simulation tick.
// Price is denominated in the instrument's currency per 1.0 unit of asset.
type MarketPrice struct {
	AssetID AssetID
	Tick    int
	Price   Money
}

// Validate checks that the market price references a registered instrument in DefaultUniverse,
// has a non-negative tick, valid currency, and strictly positive price.
func (mp MarketPrice) Validate() error {
	if strings.TrimSpace(string(mp.AssetID)) == "" {
		return errors.New("market price asset ID must not be empty")
	}
	if !IsRegisteredAsset(mp.AssetID) {
		return fmt.Errorf("market price asset %s is not registered in DefaultUniverse", mp.AssetID)
	}
	if mp.Tick < 0 {
		return fmt.Errorf("market price tick must be non-negative, got %d", mp.Tick)
	}
	if err := mp.Price.ValidatePositive(); err != nil {
		return fmt.Errorf("market price for %s at tick %d: %w", mp.AssetID, mp.Tick, err)
	}
	return nil
}
