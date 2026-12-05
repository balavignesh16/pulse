package market

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

func TestMarketAgentLifecycleMatchesGenerator(t *testing.T) {
	cfg := DefaultGeneratorConfig(20261204, "agent-full-cycle", PresetFullCycle())
	gen, err := NewGenerator(cfg)
	if err != nil {
		t.Fatalf("NewGenerator error: %v", err)
	}
	genSnaps, err := gen.GenerateAll()
	if err != nil {
		t.Fatalf("GenerateAll error: %v", err)
	}

	agent, err := NewMarketAgent(cfg)
	if err != nil {
		t.Fatalf("NewMarketAgent error: %v", err)
	}
	if agent.CurrentTick() != 0 || agent.TotalTicks() != domain.SimulationTotalTicks {
		t.Fatalf("initial cursor=(%d,%d), want (0,504)", agent.CurrentTick(), agent.TotalTicks())
	}
	if !agent.CurrentSnapshot().Equals(genSnaps[0]) {
		t.Fatal("agent Tick 0 snapshot != generator Tick 0 snapshot")
	}
	s0, err := agent.SnapshotAt(0)
	if err != nil || !s0.Equals(genSnaps[0]) {
		t.Fatalf("SnapshotAt(0) = (%v, err=%v)", s0.Tick(), err)
	}
	if _, err := agent.SnapshotAt(-1); !errors.Is(err, ErrTickOutOfRange) {
		t.Fatalf("SnapshotAt(-1) error = %v, want ErrTickOutOfRange", err)
	}
	if _, err := agent.SnapshotAt(1); !errors.Is(err, ErrTickOutOfRange) {
		t.Fatalf("SnapshotAt(1) before advance error = %v, want ErrTickOutOfRange", err)
	}

	ctx := context.Background()
	for tick := 1; tick <= agent.TotalTicks(); tick++ {
		snap, err := agent.AdvanceTick(ctx)
		if err != nil {
			t.Fatalf("AdvanceTick(%d) error: %v", tick, err)
		}
		if agent.CurrentTick() != tick {
			t.Fatalf("CurrentTick = %d, want %d", agent.CurrentTick(), tick)
		}
		if !snap.Equals(genSnaps[tick]) || !agent.CurrentSnapshot().Equals(genSnaps[tick]) {
			t.Fatalf("tick %d agent snapshot != generator snapshot", tick)
		}
		at, err := agent.SnapshotAt(tick)
		if err != nil || !at.Equals(genSnaps[tick]) {
			t.Fatalf("SnapshotAt(%d) mismatch (err=%v)", tick, err)
		}
	}

	// Verify defensive History() copy cannot mutate agent history.
	hist, err := agent.History()
	if err != nil || len(hist) != 505 {
		t.Fatalf("History() len=%d err=%v, want len=505", len(hist), err)
	}
	hist[0] = MarketSnapshot{}
	fresh0, err := agent.SnapshotAt(0)
	if err != nil || fresh0.Validate() != nil {
		t.Fatal("mutating History() slice corrupted agent's internal Tick 0 snapshot")
	}
}

func TestMarketAgentHorizonContextAndReset(t *testing.T) {
	// Invalid config fails constructor.
	if _, err := NewMarketAgent(GeneratorConfig{}); err == nil {
		t.Fatal("NewMarketAgent accepted empty config")
	}

	// Nil and uninitialized agent checks.
	var nilAgent *MarketAgent
	if nilAgent.CurrentTick() != 0 || nilAgent.TotalTicks() != 0 {
		t.Fatal("nilAgent tick accessors expected zero")
	}
	if err := nilAgent.CurrentSnapshot().Validate(); !errors.Is(err, ErrSnapshotUninitialized) {
		t.Fatalf("nilAgent.CurrentSnapshot().Validate = %v, want ErrSnapshotUninitialized", err)
	}
	if _, err := nilAgent.SnapshotAt(0); !errors.Is(err, ErrAgentUninitialized) {
		t.Fatalf("nilAgent.SnapshotAt(0) = %v, want ErrAgentUninitialized", err)
	}
	if _, err := nilAgent.History(); !errors.Is(err, ErrAgentUninitialized) {
		t.Fatalf("nilAgent.History() = %v, want ErrAgentUninitialized", err)
	}
	if err := nilAgent.Reset(); !errors.Is(err, ErrAgentUninitialized) {
		t.Fatalf("nilAgent.Reset() = %v, want ErrAgentUninitialized", err)
	}
	if _, err := nilAgent.AdvanceTick(context.Background()); !errors.Is(err, ErrAgentUninitialized) {
		t.Fatalf("nilAgent.AdvanceTick = %v, want ErrAgentUninitialized", err)
	}

	mCfg := DefaultMarkovRegimeConfig()
	cfg := GeneratorConfig{
		Seed:          20261204,
		ScenarioID:    "agent-horizon-reset",
		TotalTicks:    20,
		StartYear:     DefaultStartYear,
		InitialPrices: DefaultInitialPrices(),
		MarkovConfig:  &mCfg,
		ModelParams:   DefaultMarketModelParams(),
	}
	agent, err := NewMarketAgent(cfg)
	if err != nil {
		t.Fatalf("NewMarketAgent error: %v", err)
	}

	// Nil context check.
	//nolint:staticcheck // intentionally verify fail-closed handling of nil context
	if _, err := agent.AdvanceTick(nil); !errors.Is(err, ErrNilContext) {
		t.Fatalf("AdvanceTick(nil) = %v, want ErrNilContext", err)
	}

	// Canceled context mid-horizon leaves cursor at 0.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := agent.AdvanceTick(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("AdvanceTick(canceled) = %v, want context.Canceled", err)
	}
	if agent.CurrentTick() != 0 {
		t.Fatalf("canceled AdvanceTick mutated cursor to %d", agent.CurrentTick())
	}

	// Advance to full horizon and verify ErrHorizonComplete on repeated calls.
	ctx := context.Background()
	pass1 := make([]MarketSnapshot, 0, 21)
	pass1 = append(pass1, agent.CurrentSnapshot())
	for range 20 {
		s, err := agent.AdvanceTick(ctx)
		if err != nil {
			t.Fatalf("AdvanceTick error: %v", err)
		}
		pass1 = append(pass1, s)
	}

	// Cancelled context MUST still be checked BEFORE ErrHorizonComplete at end of horizon (§9.4).
	if _, err := agent.AdvanceTick(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("at horizon end, canceled AdvanceTick error = %v, want context.Canceled", err)
	}
	for repeat := range 3 {
		if _, err := agent.AdvanceTick(ctx); !errors.Is(err, ErrHorizonComplete) {
			t.Fatalf("past-horizon repeat %d error = %v, want ErrHorizonComplete", repeat, err)
		}
		if agent.CurrentTick() != 20 || !agent.CurrentSnapshot().Equals(pass1[20]) {
			t.Fatal("past-horizon AdvanceTick mutated cursor or snapshot")
		}
	}

	// Reset clears history and replays identically.
	if err := agent.Reset(); err != nil {
		t.Fatalf("Reset() error: %v", err)
	}
	if agent.CurrentTick() != 0 || !agent.CurrentSnapshot().Equals(pass1[0]) {
		t.Fatal("Reset did not restore Tick 0")
	}
	if _, err := agent.SnapshotAt(1); !errors.Is(err, ErrTickOutOfRange) {
		t.Fatalf("SnapshotAt(1) after Reset = %v, want ErrTickOutOfRange", err)
	}
	for tk := 1; tk <= 20; tk++ {
		s, err := agent.AdvanceTick(ctx)
		if err != nil {
			t.Fatalf("post-Reset AdvanceTick(%d) error: %v", tk, err)
		}
		if !s.Equals(pass1[tk]) {
			t.Fatalf("post-Reset replay mismatch at tick %d", tk)
		}
	}
}

func TestMarketAgentFailureAtomicityAndConcurrency(t *testing.T) {
	// Atomicity probe on deliberate negative-drift failure.
	base := DefaultMarketModelParams()
	stress := cloneModelMaps(base.common, base.assets)
	stress.common[RegimeCrash] = CommonFactorParams{SigmaMarket: BasisPointsFromInt(100)}
	stress.assets[domain.AssetMidCapEquity][RegimeCrash] = AssetRegimeParams{
		Mu:         BasisPointsFromInt(-6000),
		BetaMarket: betaStr("1.00"),
		BetaRate:   betaStr("0.00"),
		SigmaIdio:  BasisPointsFromInt(50),
	}
	initPrices := DefaultInitialPrices()
	initPrices[domain.AssetMidCapEquity] = domain.NewINR(decimal.RequireFromString("10.0000"))

	cfg := GeneratorConfig{
		Seed:           20261204,
		ScenarioID:     "agent-atomicity",
		TotalTicks:     40,
		StartYear:      DefaultStartYear,
		InitialPrices:  initPrices,
		RegimeSchedule: NewSingleRegimeScheduleNoErr(RegimeCrash, 40),
		ModelParams:    stress,
	}
	agent, err := NewMarketAgent(cfg)
	if err != nil {
		t.Fatalf("NewMarketAgent(stress) error: %v", err)
	}

	ctx := context.Background()
	failedAt := -1
	for tk := 1; tk <= 40; tk++ {
		prevTick := agent.CurrentTick()
		prevSnap := agent.CurrentSnapshot()
		_, err := agent.AdvanceTick(ctx)
		if err != nil {
			if !errors.Is(err, ErrGeneratedPriceNonPositive) {
				t.Fatalf("tick %d unexpected error = %v, want ErrGeneratedPriceNonPositive", tk, err)
			}
			if agent.CurrentTick() != prevTick || !agent.CurrentSnapshot().Equals(prevSnap) {
				t.Fatal("failed AdvanceTick partially advanced agent tick or snapshot")
			}
			if _, histErr := agent.SnapshotAt(tk); !errors.Is(histErr, ErrTickOutOfRange) {
				t.Fatalf("SnapshotAt(%d) after failed advance = %v, want ErrTickOutOfRange", tk, histErr)
			}
			failedAt = tk
			break
		}
	}
	if failedAt <= 1 {
		t.Fatalf("expected failure at tick > 1, got %d", failedAt)
	}

	// Concurrent independent MarketAgent workers under -race.
	const workers = 12
	mCfg := DefaultMarkovRegimeConfig()
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := range workers {
		seed := uint64(6000 + w*41)
		wg.Add(1)
		go func(masterSeed uint64) {
			defer wg.Done()
			workerCfg := GeneratorConfig{
				Seed:          masterSeed,
				ScenarioID:    "concurrent-agent",
				TotalTicks:    100,
				StartYear:     DefaultStartYear,
				InitialPrices: DefaultInitialPrices(),
				MarkovConfig:  &mCfg,
				ModelParams:   DefaultMarketModelParams(),
			}
			a, err := NewMarketAgent(workerCfg)
			if err != nil {
				errs <- err
				return
			}
			g, err := NewGenerator(workerCfg)
			if err != nil {
				errs <- err
				return
			}
			refSnaps, err := g.GenerateAll()
			if err != nil {
				errs <- err
				return
			}
			for tk := 1; tk <= 100; tk++ {
				s, err := a.AdvanceTick(ctx)
				if err != nil {
					errs <- err
					return
				}
				if !s.Equals(refSnaps[tk]) {
					errs <- errors.New("concurrent MarketAgent vs Generator mismatch")
					return
				}
			}
		}(seed)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent agent worker failed: %v", err)
		}
	}
}
