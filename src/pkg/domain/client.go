package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// InvestmentObjective describes a client's primary portfolio goal.
type InvestmentObjective string

const (
	ObjectivePreservation InvestmentObjective = "PRESERVATION"
	ObjectiveIncome       InvestmentObjective = "INCOME"
	ObjectiveBalanced     InvestmentObjective = "BALANCED"
	ObjectiveGrowth       InvestmentObjective = "GROWTH"
)

// Validate verifies the InvestmentObjective is recognized.
func (o InvestmentObjective) Validate() error {
	switch o {
	case ObjectivePreservation, ObjectiveIncome, ObjectiveBalanced, ObjectiveGrowth:
		return nil
	default:
		return fmt.Errorf("invalid investment objective %q", o)
	}
}

// RiskProfile captures a client's risk tolerance category.
type RiskProfile string

const (
	RiskConservative RiskProfile = "CONSERVATIVE"
	RiskModerate     RiskProfile = "MODERATE"
	RiskBalanced     RiskProfile = "BALANCED"
	RiskGrowth       RiskProfile = "GROWTH"
	RiskAggressive   RiskProfile = "AGGRESSIVE"
)

// Validate verifies the RiskProfile is recognized.
func (r RiskProfile) Validate() error {
	switch r {
	case RiskConservative, RiskModerate, RiskBalanced, RiskGrowth, RiskAggressive:
		return nil
	default:
		return fmt.Errorf("invalid risk profile %q", r)
	}
}

// MaxAllowedRiskTier maps a RiskProfile to an upper bound on instrument RiskTier (1..5).
func (r RiskProfile) MaxAllowedRiskTier() (int, error) {
	switch r {
	case RiskConservative:
		return 2, nil
	case RiskModerate:
		return 3, nil
	case RiskBalanced:
		return 3, nil
	case RiskGrowth:
		return 4, nil
	case RiskAggressive:
		return 5, nil
	default:
		return 0, fmt.Errorf("invalid risk profile %q", r)
	}
}

// Client represents one of the managed client accounts in the simulation.
type Client struct {
	ID           string
	Name         string
	Objective    InvestmentObjective
	RiskProfile  RiskProfile
	BaseCurrency Currency
	HorizonTicks int
}

// Validate verifies all Client fields.
func (c Client) Validate() error {
	if strings.TrimSpace(c.ID) == "" {
		return errors.New("client ID must not be empty")
	}
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("client %s name must not be empty", c.ID)
	}
	if err := c.Objective.Validate(); err != nil {
		return fmt.Errorf("client %s: %w", c.ID, err)
	}
	if err := c.RiskProfile.Validate(); err != nil {
		return fmt.Errorf("client %s: %w", c.ID, err)
	}
	if err := c.BaseCurrency.Validate(); err != nil {
		return fmt.Errorf("client %s: %w", c.ID, err)
	}
	if c.HorizonTicks <= 0 {
		return fmt.Errorf("client %s horizon ticks must be positive, got %d", c.ID, c.HorizonTicks)
	}
	return nil
}

// AllocationWeights maps each AssetID to a dimensionless target fraction in [0, 1]
// whose sum equals 1.000000 (within weightSumTol = 0.0001).
type AllocationWeights map[AssetID]decimal.Decimal

// Validate verifies that weights are non-empty, reference registered DefaultUniverse
// instruments, are individually in [0, 1], and sum to 1 within 1 bps (weightSumTol = 0.0001).
func (w AllocationWeights) Validate() error {
	if len(w) == 0 {
		return errors.New("allocation weights must not be empty")
	}
	sum := decimal.Zero
	for assetID, weight := range w {
		if strings.TrimSpace(string(assetID)) == "" {
			return errors.New("allocation weights contain empty asset ID")
		}
		if !IsRegisteredAsset(assetID) {
			return fmt.Errorf("allocation weight asset %s is not registered in DefaultUniverse", assetID)
		}
		if weight.IsNegative() || weight.GreaterThan(oneDecimal) {
			return fmt.Errorf("weight for %s must be in [0, 1], got %s", assetID, weight.String())
		}
		sum = sum.Add(weight)
	}
	if sum.Sub(oneDecimal).Abs().GreaterThan(weightSumTol) {
		return fmt.Errorf("allocation weights must sum to 1 (within %s), got %s", weightSumTol.String(), sum.String())
	}
	return nil
}

// AssetDrift captures actual vs. target weight deviation for a single asset.
type AssetDrift struct {
	AssetID      AssetID
	TargetWeight decimal.Decimal // Target allocation fraction in [0, 1]
	ActualWeight decimal.Decimal // Actual allocation fraction in [0, 1]
	SignedDrift  decimal.Decimal // ActualWeight - TargetWeight (+ means overweight, - means underweight)
	AbsDrift     decimal.Decimal // |ActualWeight - TargetWeight|
}

// PortfolioDriftResult summarizes per-asset and aggregate allocation drift.
type PortfolioDriftResult struct {
	ByAsset       map[AssetID]AssetDrift
	MaxAbsDrift   decimal.Decimal // max_i |w_i - w*_i|
	TotalAbsDrift decimal.Decimal // sum_i |w_i - w*_i|
}
