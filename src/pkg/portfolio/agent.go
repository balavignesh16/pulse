package portfolio

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
)

// PortfolioAgent deterministically evaluates client portfolios against registered
// ClientPortfolioConfigs (or explicit stateless configs) and immutable MarketSnapshots.
// It is safe for concurrent use across worker goroutines: registry mutations validate
// atomically before taking locks and all returned data structures are defensively copied.
//
// PortfolioAgent strictly generates TradeProposals and valuation/drift diagnostics;
// it never executes trades, bypasses Compliance Engine, or mutates settled balances.
type PortfolioAgent struct {
	mu      sync.RWMutex
	configs map[string]ClientPortfolioConfig
}

// NewPortfolioAgent atomically validates all provided client configurations (rejecting
// invalid configs or duplicate ClientIDs) and constructs a PortfolioAgent.
func NewPortfolioAgent(configs ...ClientPortfolioConfig) (*PortfolioAgent, error) {
	staged := make(map[string]ClientPortfolioConfig, len(configs))
	for i, cfg := range configs {
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("config[%d]: %w", i, err)
		}
		if _, exists := staged[cfg.Client.ID]; exists {
			return nil, fmt.Errorf("%w: %s", ErrClientAlreadyExists, cfg.Client.ID)
		}
		staged[cfg.Client.ID] = cfg.Clone()
	}
	return &PortfolioAgent{configs: staged}, nil
}

// RegisterClient atomically validates and registers a new ClientPortfolioConfig.
// Fails closed with ErrClientAlreadyExists if clientID is already registered without
// modifying existing registry state.
func (a *PortfolioAgent) RegisterClient(cfg ClientPortfolioConfig) error {
	if a == nil {
		return fmt.Errorf("%w: portfolio agent is nil", ErrInvalidPortfolioConfig)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	cloned := cfg.Clone()

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.configs[cloned.Client.ID]; exists {
		return fmt.Errorf("%w: %s", ErrClientAlreadyExists, cloned.Client.ID)
	}
	a.configs[cloned.Client.ID] = cloned
	return nil
}

// UpsertClientConfig validates cfg completely before atomically inserting or replacing
// the configuration for cfg.Client.ID. On any validation error, existing state is untouched.
func (a *PortfolioAgent) UpsertClientConfig(cfg ClientPortfolioConfig) error {
	if a == nil {
		return fmt.Errorf("%w: portfolio agent is nil", ErrInvalidPortfolioConfig)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	cloned := cfg.Clone()

	a.mu.Lock()
	defer a.mu.Unlock()
	a.configs[cloned.Client.ID] = cloned
	return nil
}

// ClientConfig returns a defensive copy of the registered config for clientID.
func (a *PortfolioAgent) ClientConfig(clientID string) (ClientPortfolioConfig, error) {
	if a == nil {
		return ClientPortfolioConfig{}, fmt.Errorf("%w: portfolio agent is nil", ErrInvalidPortfolioConfig)
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	cfg, ok := a.configs[clientID]
	if !ok {
		return ClientPortfolioConfig{}, fmt.Errorf("%w: %s", ErrClientNotRegistered, clientID)
	}
	return cfg.Clone(), nil
}

// RegisteredClientIDs returns all registered client IDs in sorted order.
func (a *PortfolioAgent) RegisteredClientIDs() []string {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	ids := make([]string, 0, len(a.configs))
	for id := range a.configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Evaluate checks context cancellation, looks up the registered config for portfolio.ClientID,
// and executes EvaluateRebalance deterministically without mutating inputs or agent state.
func (a *PortfolioAgent) Evaluate(
	ctx context.Context,
	portfolio domain.Portfolio,
	snap market.MarketSnapshot,
) (EvaluationResult, error) {
	if ctx == nil {
		return EvaluationResult{}, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return EvaluationResult{}, err
	}
	if a == nil {
		return EvaluationResult{}, fmt.Errorf("%w: portfolio agent is nil", ErrInvalidPortfolioConfig)
	}
	cfg, err := a.ClientConfig(portfolio.ClientID)
	if err != nil {
		return EvaluationResult{}, err
	}
	return EvaluateRebalance(portfolio, cfg, snap)
}

// EvaluateWithConfig checks context cancellation and evaluates portfolio against an explicit
// ClientPortfolioConfig and immutable MarketSnapshot without mutating inputs or registry state.
func (a *PortfolioAgent) EvaluateWithConfig(
	ctx context.Context,
	portfolio domain.Portfolio,
	cfg ClientPortfolioConfig,
	snap market.MarketSnapshot,
) (EvaluationResult, error) {
	if ctx == nil {
		return EvaluationResult{}, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return EvaluationResult{}, err
	}
	if a == nil {
		return EvaluationResult{}, fmt.Errorf("%w: portfolio agent is nil", ErrInvalidPortfolioConfig)
	}
	return EvaluateRebalance(portfolio, cfg, snap)
}
