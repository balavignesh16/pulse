package domain

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// Simulation horizon and frequency conventions (ADR-010).
const (
	SimulationMonths     = 24
	TradingDaysPerYear   = 252
	SimulationTotalTicks = 504 // 24 months = 2 trading years * 252 daily trading ticks
)

// Explicit decimal scale conventions and rounding policy.
//
// Rounding Policy:
// All monetary, price, quantity, weight, fee, and metric rounding uses
// RoundHalfToEven (Banker's Rounding via shopspring/decimal RoundBank) unless
// explicitly documented otherwise. Half-to-even eliminates systematic upward
// rounding drift across 504 daily ticks and 50 client accounts.
const (
	ScaleMoney    int32 = 2 // INR paisa precision (0.01 INR)
	ScalePrice    int32 = 4 // Synthetic market price precision (0.0001 INR)
	ScaleQuantity int32 = 6 // Fractional unit precision (0.000001 units)
	ScaleWeight   int32 = 6 // Portfolio weight / drift precision (0.000001 = 0.01 bps)
	ScaleMetric   int32 = 8 // Returns, volatility, drawdown precision

	// IntermediateDivisionPrecision sets the decimal division precision used in
	// intermediate divisions and DecimalSqrt output rounding.
	IntermediateDivisionPrecision int32 = 16

	// MaxFeeRateBps caps transaction fee rates at 100% of trade notional (10,000 bps).
	MaxFeeRateBps int64 = 10000
)

var (
	// ErrNegativeSquareRoot indicates an attempt to take the square root of a negative decimal.
	ErrNegativeSquareRoot = errors.New("cannot compute square root of negative value")

	bpsDivisor   = decimal.NewFromInt(10000)
	twoDecimal   = decimal.NewFromInt(2)
	sqrtTol      = decimal.New(1, -36) // 1e-36 guard convergence tolerance for 16dp near-tie safety
	oneDecimal   = decimal.NewFromInt(1)
	minusOneDec  = decimal.NewFromInt(-1)
	maxFeeRate   = decimal.NewFromInt(MaxFeeRateBps)
	weightSumTol = decimal.New(1, -4) // 0.0001 (1 bps) validation tolerance for allocation weight sums
)

// RoundMoney rounds a monetary amount to ScaleMoney (2 decimal places, INR paisa)
// using RoundHalfToEven (Banker's Rounding).
func RoundMoney(d decimal.Decimal) decimal.Decimal {
	return d.RoundBank(ScaleMoney)
}

// RoundPrice rounds a unit price to ScalePrice (4 decimal places) using RoundHalfToEven.
func RoundPrice(d decimal.Decimal) decimal.Decimal {
	return d.RoundBank(ScalePrice)
}

// RoundQuantity rounds a fractional asset quantity to ScaleQuantity (6 decimal places)
// using RoundHalfToEven.
func RoundQuantity(d decimal.Decimal) decimal.Decimal {
	return d.RoundBank(ScaleQuantity)
}

// RoundWeight rounds a portfolio allocation weight or drift to ScaleWeight (6 decimal places)
// using RoundHalfToEven.
func RoundWeight(d decimal.Decimal) decimal.Decimal {
	return d.RoundBank(ScaleWeight)
}

// RoundMetric rounds return, volatility, and drawdown metrics to ScaleMetric (8 decimal places)
// using RoundHalfToEven.
func RoundMetric(d decimal.Decimal) decimal.Decimal {
	return d.RoundBank(ScaleMetric)
}

// RoundFee rounds a transaction fee to ScaleMoney (2 decimal places, INR paisa)
// using RoundHalfToEven.
func RoundFee(d decimal.Decimal) decimal.Decimal {
	return d.RoundBank(ScaleMoney)
}

// DecimalSqrt computes the deterministic square root of a non-negative decimal
// without converting to float64, using Newton-Raphson iteration:
//
//	x_{n+1} = (x_n + S / x_n) / 2
//
// Formula: sqrt(S)
// Input units: dimensionless non-negative decimal S
// Output units: dimensionless decimal rounded to IntermediateDivisionPrecision (16 places)
// Rounding policy & guard-precision contract (R-01):
// Intermediate divisions use at least 44 guard digits (scaling via -approxExp+32 for tiny
// inputs) with a 1e-36 convergence tolerance before RoundHalfToEven to 16 decimal places.
// This resolves near-tie practical cases such as 0.9999999999999999 and guarantees accuracy
// far beyond the 8-decimal output scale of volatility/return metrics. For adversarial inputs
// whose exact root lies within ~1e-44 of an exact 16-decimal tie, a 1-ulp (1e-16) rounding
// boundary deviation at 16dp is a known finite-guard limitation and does not affect 8dp metrics.
// Invalid-input behavior: returns ErrNegativeSquareRoot if S < 0
// Worked example: DecimalSqrt(252) -> 15.8745078663875435
func DecimalSqrt(s decimal.Decimal) (decimal.Decimal, error) {
	if s.IsNegative() {
		return decimal.Zero, fmt.Errorf("%w: %s", ErrNegativeSquareRoot, s.String())
	}
	if s.IsZero() {
		return decimal.Zero, nil
	}
	if s.Equal(oneDecimal) {
		return oneDecimal, nil
	}

	// Choose a magnitude-aware positive initial guess using decimal exponent so
	// Newton-Raphson converges quickly for both tiny (1e-30) and large (1e30) values.
	approxExp := (int32(len(s.Coefficient().String())) + s.Exponent()) / 2
	x := decimal.New(1, approxExp)
	if !x.IsPositive() {
		x = oneDecimal
	}

	// Use deep guard precision (at least 44 decimal places, and >= 32 places past
	// the square root's magnitude for very small positive inputs) to avoid 1-ulp
	// tie misrounding at 16 decimal places (e.g. 0.9999999999999999).
	divPrec := int32(44)
	if needed := -approxExp + 32; needed > divPrec {
		divPrec = needed
	}

	const maxIterations = 128
	var prevDiff decimal.Decimal
	for i := 0; i < maxIterations; i++ {
		q := s.DivRound(x, divPrec)
		next := x.Add(q).DivRound(twoDecimal, divPrec)
		diff := next.Sub(x).Abs()
		x = next

		relLimit := sqrtTol.Mul(x.Abs())
		if diff.IsZero() || diff.LessThanOrEqual(relLimit) {
			break
		}
		// Break cleanly if last-digit ULP rounding stabilizes after convergence.
		if i > 8 && diff.Equal(prevDiff) {
			break
		}
		prevDiff = diff
	}
	return x.RoundBank(IntermediateDivisionPrecision), nil
}
