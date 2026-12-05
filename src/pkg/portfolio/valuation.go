package portfolio

import (
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
)

// PositionValuation captures mark-to-market value, weight, and drift for one registered non-cash asset.
type PositionValuation struct {
	AssetID      domain.AssetID
	Category     domain.AssetCategory
	Quantity     decimal.Decimal
	UnitPrice    domain.Money
	ExactValue   domain.Money // Unrounded q_i * p_i used for canonical NAV
	DisplayValue domain.Money // Rounded to ScaleMoney (2dp) for display only
	ActualWeight decimal.Decimal
	TargetWeight decimal.Decimal
	SignedDrift  decimal.Decimal // ActualWeight - TargetWeight
	AbsDrift     decimal.Decimal // |ActualWeight - TargetWeight|
}

// ValuationSnapshot captures deterministic mark-to-market NAV, asset/category weights,
// and target allocation drift for a client portfolio against a validated MarketSnapshot.
type ValuationSnapshot struct {
	ClientID         string
	PortfolioID      string
	AccountVersion   int64
	Tick             int
	Timestamp        time.Time
	Regime           market.Regime
	BaseCurrency     domain.Currency
	Cash             domain.Money
	CashWeight       decimal.Decimal
	TargetCashWeight decimal.Decimal
	CashSignedDrift  decimal.Decimal
	CashAbsDrift     decimal.Decimal
	ExactNAV         domain.Money // Cash + sum(ExactValue), unrounded
	NAV              domain.Money // Canonical NAV rounded once at ScaleMoney (2dp)
	AssetWeights     map[domain.AssetID]decimal.Decimal
	CategoryWeights  map[domain.AssetCategory]decimal.Decimal
	Positions        map[domain.AssetID]PositionValuation
	Drift            domain.PortfolioDriftResult
}

func computeExactNAV(p domain.Portfolio, prices map[domain.AssetID]domain.MarketPrice) (domain.Money, error) {
	total := p.Cash.Amount
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		pos, ok := p.Positions[asset.ID]
		if !ok || pos.Quantity.IsZero() {
			continue
		}
		mp, ok := prices[asset.ID]
		if !ok {
			return domain.Money{}, fmt.Errorf("%w: missing market price for %s", ErrInvalidMarketSnapshot, asset.ID)
		}
		exactPos, err := domain.CalculatePositionValueExact(pos, mp)
		if err != nil {
			return domain.Money{}, err
		}
		total = total.Add(exactPos.Amount)
	}
	return domain.Money{Amount: total, Currency: p.BaseCurrency}, nil
}

// EvaluateValuation computes canonical mark-to-market NAV, per-asset/category weights,
// and allocation drift using the accepted domain math functions and an immutable
// market.MarketSnapshot. Inputs are validated fail-closed and never mutated.
func EvaluateValuation(p domain.Portfolio, cfg ClientPortfolioConfig, snap market.MarketSnapshot) (ValuationSnapshot, error) {
	cleanPortfolio, err := ClonePortfolio(p)
	if err != nil {
		return ValuationSnapshot{}, err
	}
	if err := cfg.Validate(); err != nil {
		return ValuationSnapshot{}, err
	}
	if cleanPortfolio.ClientID != cfg.Client.ID {
		return ValuationSnapshot{}, fmt.Errorf("%w: portfolio client %s does not match config client %s",
			ErrInvalidPortfolioState, cleanPortfolio.ClientID, cfg.Client.ID)
	}
	if cleanPortfolio.BaseCurrency != cfg.Client.BaseCurrency {
		return ValuationSnapshot{}, fmt.Errorf("%w: portfolio currency %s does not match config currency %s",
			ErrInvalidPortfolioState, cleanPortfolio.BaseCurrency, cfg.Client.BaseCurrency)
	}
	if err := snap.Validate(); err != nil {
		return ValuationSnapshot{}, fmt.Errorf("%w: %v", ErrInvalidMarketSnapshot, err)
	}

	prices := snap.PricesMap()
	nav, err := domain.CalculatePortfolioValue(cleanPortfolio, prices)
	if err != nil {
		return ValuationSnapshot{}, err
	}
	exactNAV, err := computeExactNAV(cleanPortfolio, prices)
	if err != nil {
		return ValuationSnapshot{}, err
	}
	assetWeights, cashWeight, err := domain.CalculateAllocationWeights(cleanPortfolio, prices)
	if err != nil {
		return ValuationSnapshot{}, err
	}
	combinedActual, err := domain.CombineWeightsWithCash(assetWeights, cashWeight)
	if err != nil {
		return ValuationSnapshot{}, err
	}
	catWeights, err := domain.CalculateCategoryWeights(assetWeights, cashWeight, domain.DefaultUniverseMap())
	if err != nil {
		return ValuationSnapshot{}, err
	}
	driftRes, err := domain.CalculatePortfolioDrift(combinedActual, cfg.TargetAllocations)
	if err != nil {
		return ValuationSnapshot{}, err
	}

	positions := make(map[domain.AssetID]PositionValuation, len(domain.DefaultUniverse())-1)
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		pos := cleanPortfolio.Positions[asset.ID]
		qty := pos.Quantity
		if pos.AssetID == "" {
			qty = zeroDecimal
			pos = domain.Position{AssetID: asset.ID, Quantity: zeroDecimal}
		}
		mp := prices[asset.ID]
		exactVal, err := domain.CalculatePositionValueExact(pos, mp)
		if err != nil {
			return ValuationSnapshot{}, err
		}
		displayVal := exactVal.Round()
		d := driftRes.ByAsset[asset.ID]
		positions[asset.ID] = PositionValuation{
			AssetID:      asset.ID,
			Category:     asset.Category,
			Quantity:     qty,
			UnitPrice:    mp.Price,
			ExactValue:   exactVal,
			DisplayValue: displayVal,
			ActualWeight: d.ActualWeight,
			TargetWeight: d.TargetWeight,
			SignedDrift:  d.SignedDrift,
			AbsDrift:     d.AbsDrift,
		}
	}

	cashDrift := driftRes.ByAsset[domain.AssetCashINR]
	return ValuationSnapshot{
		ClientID:         cleanPortfolio.ClientID,
		PortfolioID:      cfg.PortfolioID,
		AccountVersion:   cleanPortfolio.AccountVersion,
		Tick:             snap.Tick(),
		Timestamp:        snap.Timestamp(),
		Regime:           snap.Regime(),
		BaseCurrency:     cleanPortfolio.BaseCurrency,
		Cash:             cleanPortfolio.Cash,
		CashWeight:       cashWeight,
		TargetCashWeight: cashDrift.TargetWeight,
		CashSignedDrift:  cashDrift.SignedDrift,
		CashAbsDrift:     cashDrift.AbsDrift,
		ExactNAV:         exactNAV,
		NAV:              nav,
		AssetWeights:     assetWeights,
		CategoryWeights:  catWeights,
		Positions:        positions,
		Drift:            driftRes,
	}, nil
}
