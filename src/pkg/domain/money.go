package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// Currency identifies an ISO-4217 monetary currency code.
type Currency string

const (
	// CurrencyINR is the approved base currency for PULSE simulations (ADR-011).
	CurrencyINR Currency = "INR"
)

var (
	// ErrInvalidCurrency indicates an empty or unsupported currency code.
	ErrInvalidCurrency = errors.New("invalid or unsupported currency")
	// ErrCurrencyMismatch indicates an arithmetic or valuation attempt across mismatched currencies.
	ErrCurrencyMismatch = errors.New("currency mismatch")
)

// Validate checks that c is a supported currency code.
func (c Currency) Validate() error {
	switch c {
	case CurrencyINR:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidCurrency, c)
	}
}

// EnsureSameCurrency verifies that c and other are both valid and identical.
func (c Currency) EnsureSameCurrency(other Currency) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := other.Validate(); err != nil {
		return err
	}
	if c != other {
		return fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, c, other)
	}
	return nil
}

// Money represents an exact decimal monetary amount tagged with an explicit Currency.
// Amounts are kept in decimal units of the currency (e.g., INR rupees, rounded to 2 places
// at settlement boundaries via RoundMoney).
//
// Signed amounts are permitted on Money so P&L deltas and cash differences can be
// represented; callers requiring non-negative balances or positive prices must use
// NewNonNegativeMoney, ValidateNonNegative, or ValidatePositive.
type Money struct {
	Amount   decimal.Decimal
	Currency Currency
}

// NewMoney constructs a signed Money value and validates its currency.
// Negative amounts are allowed by design for signed P&L or cash-flow deltas;
// use NewNonNegativeMoney when constructing balances or prices.
func NewMoney(amount decimal.Decimal, currency Currency) (Money, error) {
	if err := currency.Validate(); err != nil {
		return Money{}, err
	}
	return Money{
		Amount:   amount,
		Currency: currency,
	}, nil
}

// NewNonNegativeMoney constructs a Money value and rejects unsupported currencies or negative amounts.
func NewNonNegativeMoney(amount decimal.Decimal, currency Currency) (Money, error) {
	m, err := NewMoney(amount, currency)
	if err != nil {
		return Money{}, err
	}
	if err := m.ValidateNonNegative(); err != nil {
		return Money{}, err
	}
	return m, nil
}

// NewINR constructs a signed Money value denominated in INR.
func NewINR(amount decimal.Decimal) Money {
	return Money{
		Amount:   amount,
		Currency: CurrencyINR,
	}
}

// INRFromString parses a decimal string into a signed INR Money value.
func INRFromString(s string) (Money, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return Money{}, fmt.Errorf("parse INR amount %q: %w", s, err)
	}
	return NewINR(d), nil
}

// Validate verifies the Money has a supported currency.
func (m Money) Validate() error {
	return m.Currency.Validate()
}

// ValidateNonNegative verifies the Money has a supported currency and Amount >= 0.
func (m Money) ValidateNonNegative() error {
	if err := m.Validate(); err != nil {
		return err
	}
	if m.Amount.IsNegative() {
		return fmt.Errorf("monetary amount must be non-negative, got %s %s", m.Amount.String(), m.Currency)
	}
	return nil
}

// ValidatePositive verifies the Money has a supported currency and Amount > 0.
func (m Money) ValidatePositive() error {
	if err := m.Validate(); err != nil {
		return err
	}
	if !m.Amount.IsPositive() {
		return fmt.Errorf("monetary amount must be positive, got %s %s", m.Amount.String(), m.Currency)
	}
	return nil
}

// IsZero reports whether the monetary amount equals zero.
func (m Money) IsZero() bool {
	return m.Amount.IsZero()
}

// IsNegative reports whether the monetary amount is strictly negative.
func (m Money) IsNegative() bool {
	return m.Amount.IsNegative()
}

// IsPositive reports whether the monetary amount is strictly positive.
func (m Money) IsPositive() bool {
	return m.Amount.IsPositive()
}

// Round returns a copy of m rounded to ScaleMoney (2 decimal places) via RoundHalfToEven.
func (m Money) Round() Money {
	return Money{
		Amount:   RoundMoney(m.Amount),
		Currency: m.Currency,
	}
}

// Add sums m and other, returning ErrCurrencyMismatch if their currencies differ.
func (m Money) Add(other Money) (Money, error) {
	if err := m.Currency.EnsureSameCurrency(other.Currency); err != nil {
		return Money{}, err
	}
	return Money{
		Amount:   m.Amount.Add(other.Amount),
		Currency: m.Currency,
	}, nil
}

// Sub subtracts other from m, returning ErrCurrencyMismatch if their currencies differ.
func (m Money) Sub(other Money) (Money, error) {
	if err := m.Currency.EnsureSameCurrency(other.Currency); err != nil {
		return Money{}, err
	}
	return Money{
		Amount:   m.Amount.Sub(other.Amount),
		Currency: m.Currency,
	}, nil
}

// MulDecimal scales m by a signed dimensionless decimal factor while preserving currency.
// Negative factors are permitted for signed return/delta scaling; use MulNonNegativeDecimal
// when scaling non-negative balances or notional amounts.
func (m Money) MulDecimal(factor decimal.Decimal) (Money, error) {
	if err := m.Validate(); err != nil {
		return Money{}, err
	}
	return Money{
		Amount:   m.Amount.Mul(factor),
		Currency: m.Currency,
	}, nil
}

// MulNonNegativeDecimal scales m by a non-negative factor, rejecting negative factors or amounts.
func (m Money) MulNonNegativeDecimal(factor decimal.Decimal) (Money, error) {
	if err := m.ValidateNonNegative(); err != nil {
		return Money{}, err
	}
	if factor.IsNegative() {
		return Money{}, fmt.Errorf("scale factor must be non-negative, got %s", factor.String())
	}
	return Money{
		Amount:   m.Amount.Mul(factor),
		Currency: m.Currency,
	}, nil
}

// Equal reports whether m and other have identical currencies and equal decimal amounts.
func (m Money) Equal(other Money) (bool, error) {
	if err := m.Currency.EnsureSameCurrency(other.Currency); err != nil {
		return false, err
	}
	return m.Amount.Equal(other.Amount), nil
}
