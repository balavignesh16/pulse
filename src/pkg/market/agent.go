package market

import (
	"context"
	"errors"
	"fmt"
)

var (
	// ErrHorizonComplete is returned when attempting to advance past TotalTicks (§9.4).
	ErrHorizonComplete = errors.New("market: simulation horizon complete")

	// ErrTickOutOfRange is returned when SnapshotAt requests tick < 0 or > currentTick (§9.4).
	ErrTickOutOfRange = errors.New("market: requested tick out of generated range")

	// ErrAgentUninitialized is returned when operating on a nil or improperly initialized MarketAgent.
	ErrAgentUninitialized = errors.New("market: market agent is nil or uninitialized")

	// ErrNilContext is returned when a nil context.Context is passed to AdvanceTick.
	ErrNilContext = errors.New("market: context must not be nil")
)

// MarketAgent exposes a deterministic, stateful tick-stepping cursor over synthetic
// market history with zero access to client or portfolio state (§3, §9.4).
type MarketAgent struct {
	generator   *Generator
	currentTick int
	history     []MarketSnapshot
}

// NewMarketAgent validates cfg via NewGenerator and initializes the agent at Tick 0 (§9.4).
func NewMarketAgent(cfg GeneratorConfig) (*MarketAgent, error) {
	gen, err := NewGenerator(cfg)
	if err != nil {
		return nil, err
	}
	snap0 := gen.CurrentSnapshot()
	return &MarketAgent{
		generator:   gen,
		currentTick: 0,
		history:     []MarketSnapshot{snap0},
	}, nil
}

// CurrentTick returns the current generated tick cursor (0 initially).
func (a *MarketAgent) CurrentTick() int {
	if a == nil {
		return 0
	}
	return a.currentTick
}

// TotalTicks returns the configured update horizon length (default 504).
func (a *MarketAgent) TotalTicks() int {
	if a == nil || a.generator == nil {
		return 0
	}
	return a.generator.config.TotalTicks
}

// CurrentSnapshot returns the immutable MarketSnapshot at currentTick, or a zero-value
// uninitialized snapshot if a is nil.
func (a *MarketAgent) CurrentSnapshot() MarketSnapshot {
	if a == nil || a.currentTick < 0 || a.currentTick >= len(a.history) {
		return MarketSnapshot{}
	}
	return a.history[a.currentTick]
}

// AdvanceTick checks ctx.Err() first, enforces the configured horizon (returning
// ErrHorizonComplete once currentTick >= TotalTicks), and atomically generates Tick
// currentTick+1 (§9.4). On failure (including ErrGeneratedPriceNonPositive), cursor,
// history, and PRNG streams remain completely unchanged.
func (a *MarketAgent) AdvanceTick(ctx context.Context) (MarketSnapshot, error) {
	if ctx == nil {
		return MarketSnapshot{}, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return MarketSnapshot{}, err
	}
	if a == nil || a.generator == nil {
		return MarketSnapshot{}, ErrAgentUninitialized
	}
	if a.currentTick >= a.generator.config.TotalTicks {
		return MarketSnapshot{}, fmt.Errorf("%w: currentTick=%d totalTicks=%d",
			ErrHorizonComplete, a.currentTick, a.generator.config.TotalTicks)
	}

	nextSnap, err := a.generator.AdvanceTick()
	if err != nil {
		return MarketSnapshot{}, err
	}
	a.history = append(a.history, nextSnap)
	a.currentTick++
	return nextSnap, nil
}

// SnapshotAt returns the previously generated snapshot for tick in [0, currentTick] (§9.4),
// returning ErrTickOutOfRange otherwise.
func (a *MarketAgent) SnapshotAt(tick int) (MarketSnapshot, error) {
	if a == nil || a.generator == nil || len(a.history) == 0 {
		return MarketSnapshot{}, ErrAgentUninitialized
	}
	if tick < 0 || tick > a.currentTick || tick >= len(a.history) {
		return MarketSnapshot{}, fmt.Errorf("%w: requested=%d currentTick=%d",
			ErrTickOutOfRange, tick, a.currentTick)
	}
	return a.history[tick], nil
}

// History returns a defensive slice copy of generated snapshots from Tick 0 through currentTick.
func (a *MarketAgent) History() ([]MarketSnapshot, error) {
	if a == nil || a.generator == nil || len(a.history) == 0 {
		return nil, ErrAgentUninitialized
	}
	out := make([]MarketSnapshot, len(a.history))
	copy(out, a.history)
	return out, nil
}

// Reset restores cursor, PRNG streams, regime engine state, and history back to Tick 0 (§9.4).
func (a *MarketAgent) Reset() error {
	if a == nil || a.generator == nil {
		return ErrAgentUninitialized
	}
	if err := a.generator.Reset(); err != nil {
		return err
	}
	a.currentTick = 0
	a.history = []MarketSnapshot{a.generator.CurrentSnapshot()}
	return nil
}
