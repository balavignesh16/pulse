package portfolio

import (
	"fmt"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

// NewInitialPortfolio atomically validates and constructs a fresh Tick-0
// domain.Portfolio (AccountVersion = 0) with deep-cloned non-cash positions.
// Requires settled ScaleMoney cash precision, ScaleQuantity position precision,
// and strictly positive total initial capital (either cash > 0 or >= 1 positive holding).
func NewInitialPortfolio(
	clientID string,
	baseCurrency domain.Currency,
	initialCash domain.Money,
	initialPositions map[domain.AssetID]domain.Position,
) (domain.Portfolio, error) {
	raw := domain.Portfolio{
		ClientID:       clientID,
		BaseCurrency:   baseCurrency,
		Cash:           initialCash,
		Positions:      initialPositions,
		AccountVersion: 0,
	}
	cloned, err := ClonePortfolio(raw)
	if err != nil {
		return domain.Portfolio{}, err
	}
	hasPositiveHolding := false
	for _, pos := range cloned.Positions {
		if pos.Quantity.IsPositive() {
			hasPositiveHolding = true
			break
		}
	}
	if !cloned.Cash.IsPositive() && !hasPositiveHolding {
		return domain.Portfolio{}, fmt.Errorf("%w: initial portfolio for %s must have positive cash or positive holdings",
			ErrInvalidPortfolioState, clientID)
	}
	return cloned, nil
}

// ClonePortfolio validates structural, currency, non-negative, and decimal-scale
// invariants on p and returns an independent deep copy without mutating p.
func ClonePortfolio(p domain.Portfolio) (domain.Portfolio, error) {
	if err := p.Validate(); err != nil {
		return domain.Portfolio{}, fmt.Errorf("%w: %v", ErrInvalidPortfolioState, err)
	}
	if !hasMaxScale(p.Cash.Amount, domain.ScaleMoney) {
		return domain.Portfolio{}, fmt.Errorf("%w: portfolio %s cash %s exceeds %d decimal places",
			ErrInvalidPortfolioState, p.ClientID, p.Cash.Amount.String(), domain.ScaleMoney)
	}

	clonedPositions := make(map[domain.AssetID]domain.Position, len(p.Positions))
	for id, pos := range p.Positions {
		if !hasMaxScale(pos.Quantity, domain.ScaleQuantity) {
			return domain.Portfolio{}, fmt.Errorf("%w: position %s quantity %s exceeds %d decimal places",
				ErrInvalidPortfolioState, id, pos.Quantity.String(), domain.ScaleQuantity)
		}
		if pos.Quantity.IsZero() {
			continue
		}
		clonedPositions[id] = domain.Position{
			AssetID:  pos.AssetID,
			Quantity: pos.Quantity,
		}
	}

	return domain.Portfolio{
		ClientID:       p.ClientID,
		BaseCurrency:   p.BaseCurrency,
		Cash:           domain.Money{Amount: p.Cash.Amount, Currency: p.Cash.Currency},
		Positions:      clonedPositions,
		AccountVersion: p.AccountVersion,
	}, nil
}

// ProjectPortfolioAfterProposals computes a hypothetical post-trade portfolio copy
// assuming all proposed trades settle at their ReferencePrice and EstimatedFee,
// without modifying the input portfolio or simulating Execution Engine settlement.
// If any leg fails validation, mismatches client/currency, or causes negative cash
// or negative asset quantity, an error is returned atomically with zero side effects.
func ProjectPortfolioAfterProposals(p domain.Portfolio, proposals []ProposedTrade) (domain.Portfolio, error) {
	next, err := ClonePortfolio(p)
	if err != nil {
		return domain.Portfolio{}, err
	}

	for i, pt := range proposals {
		tp := pt.Proposal
		if err := tp.Validate(); err != nil {
			return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d]: %v", ErrInvalidPortfolioState, i, err)
		}
		if tp.ClientID != next.ClientID {
			return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d] client %s != portfolio client %s",
				ErrInvalidPortfolioState, i, tp.ClientID, next.ClientID)
		}
		if !hasMaxScale(tp.Quantity, domain.ScaleQuantity) {
			return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d] quantity %s exceeds %d decimal places",
				ErrInvalidPortfolioState, i, tp.Quantity.String(), domain.ScaleQuantity)
		}
		if err := next.BaseCurrency.EnsureSameCurrency(pt.Cost.GrossNotional.Currency); err != nil {
			return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d]: %v", ErrInvalidPortfolioState, i, err)
		}
		if err := next.BaseCurrency.EnsureSameCurrency(pt.Cost.Fee.Currency); err != nil {
			return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d]: %v", ErrInvalidPortfolioState, i, err)
		}

		switch tp.Side {
		case domain.SideSell:
			pos, ok := next.Positions[tp.AssetID]
			if !ok || pos.Quantity.LessThan(tp.Quantity) {
				held := decimal.Zero
				if ok {
					held = pos.Quantity
				}
				return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d] sells %s %s exceeding held %s",
					ErrInvalidPortfolioState, i, tp.Quantity.String(), tp.AssetID, held.String())
			}
			rem := pos.Quantity.Sub(tp.Quantity)
			if rem.IsZero() {
				delete(next.Positions, tp.AssetID)
			} else {
				next.Positions[tp.AssetID] = domain.Position{AssetID: tp.AssetID, Quantity: rem}
			}
			netCredit := pt.Cost.GrossNotional.Amount.Sub(pt.Cost.Fee.Amount)
			updatedCash := domain.RoundMoney(next.Cash.Amount.Add(netCredit))
			if updatedCash.IsNegative() {
				return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d] sell yields negative cash %s",
					ErrInvalidPortfolioState, i, updatedCash.String())
			}
			next.Cash = domain.Money{Amount: updatedCash, Currency: next.BaseCurrency}

		case domain.SideBuy:
			outflow := pt.Cost.GrossNotional.Amount.Add(pt.Cost.Fee.Amount)
			updatedCash := domain.RoundMoney(next.Cash.Amount.Sub(outflow))
			if updatedCash.IsNegative() {
				return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d] buy requires %s exceeding cash %s",
					ErrInvalidPortfolioState, i, outflow.String(), next.Cash.Amount.String())
			}
			next.Cash = domain.Money{Amount: updatedCash, Currency: next.BaseCurrency}
			curQty := next.Positions[tp.AssetID].Quantity
			next.Positions[tp.AssetID] = domain.Position{
				AssetID:  tp.AssetID,
				Quantity: domain.RoundQuantity(curQty.Add(tp.Quantity)),
			}

		default:
			return domain.Portfolio{}, fmt.Errorf("%w: proposal[%d] invalid side %q", ErrInvalidPortfolioState, i, tp.Side)
		}
	}

	return next, nil
}
