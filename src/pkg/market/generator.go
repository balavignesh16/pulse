package market

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"pulse/src/pkg/domain"
)

var (
	// ErrInvalidGeneratorConfig is returned when GeneratorConfig fails structural,
	// mutual-exclusivity, horizon, calendar, initial-price, or model validation.
	ErrInvalidGeneratorConfig = errors.New("market: invalid generator configuration")

	// ErrGeneratorUninitialized is returned when operating on a nil or uninitialized Generator.
	ErrGeneratorUninitialized = errors.New("market: generator is nil or uninitialized")
)

// GeneratorConfig configures deterministic synthetic market generation (§9.3).
// Exactly one of RegimeSchedule (non-empty) or MarkovConfig (non-nil) must be provided.
type GeneratorConfig struct {
	Seed           uint64
	ScenarioID     string
	TotalTicks     int
	StartYear      int
	InitialPrices  map[domain.AssetID]domain.Money
	RegimeSchedule RegimeSchedule
	MarkovConfig   *MarkovRegimeConfig
	ModelParams    MarketModelParams
}

// DefaultGeneratorConfig populates frozen Revision 9 defaults (§9.3):
// TotalTicks = 504, StartYear = 2025, DefaultInitialPrices(), and DefaultMarketModelParams().
func DefaultGeneratorConfig(seed uint64, scenarioID string, schedule RegimeSchedule) GeneratorConfig {
	return GeneratorConfig{
		Seed:           seed,
		ScenarioID:     scenarioID,
		TotalTicks:     domain.SimulationTotalTicks,
		StartYear:      DefaultStartYear,
		InitialPrices:  DefaultInitialPrices(),
		RegimeSchedule: cloneRegimeSchedule(schedule),
		MarkovConfig:   nil,
		ModelParams:    DefaultMarketModelParams(),
	}
}

func cloneRegimeSchedule(sched RegimeSchedule) RegimeSchedule {
	if sched == nil {
		return nil
	}
	cp := make(RegimeSchedule, len(sched))
	copy(cp, sched)
	return cp
}

func cloneGeneratorConfig(cfg GeneratorConfig) GeneratorConfig {
	clonedPrices := make(map[domain.AssetID]domain.Money, len(cfg.InitialPrices))
	for k, v := range cfg.InitialPrices {
		clonedPrices[k] = v
	}
	var markovCopy *MarkovRegimeConfig
	if cfg.MarkovConfig != nil {
		m := *cfg.MarkovConfig
		markovCopy = &m
	}
	var paramsCopy MarketModelParams
	if cfg.ModelParams.common != nil || cfg.ModelParams.assets != nil {
		paramsCopy = cloneModelMaps(cfg.ModelParams.common, cfg.ModelParams.assets)
	}
	return GeneratorConfig{
		Seed:           cfg.Seed,
		ScenarioID:     cfg.ScenarioID,
		TotalTicks:     cfg.TotalTicks,
		StartYear:      cfg.StartYear,
		InitialPrices:  clonedPrices,
		RegimeSchedule: cloneRegimeSchedule(cfg.RegimeSchedule),
		MarkovConfig:   markovCopy,
		ModelParams:    paramsCopy,
	}
}

// Validate enforces all Revision 9 §9.3 configuration invariants before generator construction.
func (cfg GeneratorConfig) Validate() error {
	if strings.TrimSpace(cfg.ScenarioID) == "" {
		return fmt.Errorf("%w: ScenarioID must not be blank", ErrInvalidGeneratorConfig)
	}
	if cfg.TotalTicks <= 0 {
		return fmt.Errorf("%w: %v", ErrInvalidTotalTicks, cfg.TotalTicks)
	}
	if err := validateStartYear(cfg.StartYear); err != nil {
		return err
	}
	maxOffsetYear := (cfg.TotalTicks - 1) / domain.TradingDaysPerYear
	if cfg.StartYear+maxOffsetYear > MaxCalendarYear {
		return fmt.Errorf("%w: end year %d exceeds %d",
			ErrCalendarYearOverflow, cfg.StartYear+maxOffsetYear, MaxCalendarYear)
	}
	if _, err := ValidateInitialPrices(cfg.InitialPrices); err != nil {
		return err
	}

	hasSchedule := len(cfg.RegimeSchedule) > 0
	hasMarkov := cfg.MarkovConfig != nil
	if hasSchedule == hasMarkov {
		return fmt.Errorf("%w: RegimeSchedule and MarkovConfig are mutually exclusive and exactly one must be provided",
			ErrInvalidGeneratorConfig)
	}
	if hasSchedule {
		if err := cfg.RegimeSchedule.Validate(cfg.TotalTicks); err != nil {
			return err
		}
	} else {
		if err := cfg.MarkovConfig.Validate(); err != nil {
			return err
		}
	}

	if err := cfg.ModelParams.Validate(); err != nil {
		return err
	}
	return nil
}

type scheduleRegimeTracker struct {
	schedule      RegimeSchedule
	prevRegime    Regime
	ticksInRegime int
}

func (st *scheduleRegimeTracker) step(tick int) (RegimeTickState, error) {
	nextRegime, err := st.schedule.RegimeAt(tick)
	if err != nil {
		return RegimeTickState{}, err
	}
	// Preserve continuous episode dwell across contiguous segments sharing the same Regime;
	// reset dwell to 0 on transition so entry begins at ticksInRegime == 1 (§5.3).
	if st.ticksInRegime == 0 || nextRegime != st.prevRegime {
		st.ticksInRegime = 1
	} else {
		st.ticksInRegime++
	}
	st.prevRegime = nextRegime
	return RegimeTickState{
		Tick:          tick,
		Regime:        nextRegime,
		TicksInRegime: st.ticksInRegime,
	}, nil
}

// Generator deterministically produces immutable tick-0 and tick-t MarketSnapshots
// across the configured horizon using isolated domain-separated PRNG streams.
type Generator struct {
	config          GeneratorConfig
	calendar        []time.Time
	streams         *PRNGStreams
	markovEngine    *MarkovRegimeEngine
	scheduleTracker *scheduleRegimeTracker
	initialSnapshot MarketSnapshot
	currentSnapshot MarketSnapshot
	currentTick     int
}

func initGeneratorState(cfg GeneratorConfig, calendar []time.Time) (
	*PRNGStreams,
	*MarkovRegimeEngine,
	*scheduleRegimeTracker,
	MarketSnapshot,
	error,
) {
	streams := NewPRNGStreams(cfg.Seed)

	var initialRegime Regime
	var markovEngine *MarkovRegimeEngine
	var schedTracker *scheduleRegimeTracker

	if cfg.MarkovConfig != nil {
		var err error
		markovEngine, err = NewMarkovRegimeEngine(*cfg.MarkovConfig, cfg.TotalTicks)
		if err != nil {
			return nil, nil, nil, MarketSnapshot{}, err
		}
		initialRegime = cfg.MarkovConfig.InitialRegime
	} else {
		var err error
		initialRegime, err = cfg.RegimeSchedule.RegimeAt(0)
		if err != nil {
			return nil, nil, nil, MarketSnapshot{}, err
		}
		schedTracker = &scheduleRegimeTracker{
			schedule:      cfg.RegimeSchedule,
			prevRegime:    initialRegime,
			ticksInRegime: 0,
		}
	}

	snap0, err := BuildInitialSnapshot(
		cfg.Seed,
		cfg.ScenarioID,
		cfg.StartYear,
		initialRegime,
		cfg.InitialPrices,
	)
	if err != nil {
		return nil, nil, nil, MarketSnapshot{}, err
	}
	if !snap0.Timestamp().Equal(calendar[0]) {
		return nil, nil, nil, MarketSnapshot{}, fmt.Errorf("%w: Tick 0 calendar mismatch", ErrInvalidSnapshot)
	}

	return streams, markovEngine, schedTracker, snap0, nil
}

// NewGenerator validates cfg, precomputes the deterministic 252-session/year IST
// calendar, initializes the 3 PRNG streams, and builds the Tick 0 MarketSnapshot (§9.3).
func NewGenerator(cfg GeneratorConfig) (*Generator, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	safeCfg := cloneGeneratorConfig(cfg)
	cal, err := GenerateCalendar(safeCfg.StartYear, safeCfg.TotalTicks)
	if err != nil {
		return nil, err
	}
	streams, markov, schedTracker, snap0, err := initGeneratorState(safeCfg, cal)
	if err != nil {
		return nil, err
	}

	return &Generator{
		config:          safeCfg,
		calendar:        cal,
		streams:         streams,
		markovEngine:    markov,
		scheduleTracker: schedTracker,
		initialSnapshot: snap0,
		currentSnapshot: snap0,
		currentTick:     0,
	}, nil
}

// Config returns a defensive copy of the validated GeneratorConfig.
func (g *Generator) Config() GeneratorConfig {
	if g == nil {
		return GeneratorConfig{}
	}
	return cloneGeneratorConfig(g.config)
}

// CurrentSnapshot returns the latest generated MarketSnapshot (Tick 0 initially).
func (g *Generator) CurrentSnapshot() MarketSnapshot {
	if g == nil {
		return MarketSnapshot{}
	}
	return g.currentSnapshot
}

// CurrentTick returns the generator's current cursor tick (0 initially).
func (g *Generator) CurrentTick() int {
	if g == nil {
		return 0
	}
	return g.currentTick
}

func (g *Generator) cloneStreams() (*PRNGStreams, error) {
	reg, err := g.streams.Regime.Clone()
	if err != nil {
		return nil, err
	}
	fac, err := g.streams.Factors.Clone()
	if err != nil {
		return nil, err
	}
	idio, err := g.streams.Idio.Clone()
	if err != nil {
		return nil, err
	}
	return &PRNGStreams{
		MasterSeed:       g.streams.MasterSeed,
		AlgorithmVersion: g.streams.AlgorithmVersion,
		Regime:           reg,
		Factors:          fac,
		Idio:             idio,
	}, nil
}

// AdvanceTick atomically generates and returns Tick (currentTick + 1) snapshot.
// If currentTick >= TotalTicks, it returns ErrHorizonComplete. If any step fails
// (e.g., ErrGeneratedPriceNonPositive), PRNG streams, regime state, and currentSnapshot
// remain completely untouched.
func (g *Generator) AdvanceTick() (MarketSnapshot, error) {
	if g == nil || g.streams == nil || len(g.calendar) == 0 {
		return MarketSnapshot{}, ErrGeneratorUninitialized
	}
	if err := g.streams.Validate(); err != nil {
		return MarketSnapshot{}, err
	}
	if g.currentTick >= g.config.TotalTicks {
		return MarketSnapshot{}, fmt.Errorf("%w: currentTick=%d totalTicks=%d",
			ErrHorizonComplete, g.currentTick, g.config.TotalTicks)
	}

	nextTick := g.currentTick + 1
	tmpStreams, err := g.cloneStreams()
	if err != nil {
		return MarketSnapshot{}, err
	}

	var nextMarkov *MarkovRegimeEngine
	var nextSched *scheduleRegimeTracker
	var regState RegimeTickState

	if g.markovEngine != nil {
		mCopy := *g.markovEngine
		nextMarkov = &mCopy
		regState, err = nextMarkov.Step(tmpStreams.Regime)
		if err != nil {
			return MarketSnapshot{}, err
		}
	} else {
		if g.scheduleTracker == nil {
			return MarketSnapshot{}, ErrGeneratorUninitialized
		}
		sCopy := *g.scheduleTracker
		nextSched = &sCopy
		regState, err = nextSched.step(nextTick)
		if err != nil {
			return MarketSnapshot{}, err
		}
	}

	returns, err := GenerateTickReturns(
		regState.Regime,
		regState.TicksInRegime,
		g.config.ModelParams,
		tmpStreams.Factors,
		tmpStreams.Idio,
	)
	if err != nil {
		return MarketSnapshot{}, err
	}

	nextSnap, err := AdvanceSnapshot(
		g.currentSnapshot,
		g.calendar[nextTick],
		regState,
		returns,
	)
	if err != nil {
		return MarketSnapshot{}, err
	}

	// Commit only after full tick validation and snapshot construction succeed.
	g.streams = tmpStreams
	g.markovEngine = nextMarkov
	g.scheduleTracker = nextSched
	g.currentSnapshot = nextSnap
	g.currentTick = nextTick
	return nextSnap, nil
}

// Reset restores PRNG streams, regime state, and cursor cleanly to Tick 0.
func (g *Generator) Reset() error {
	if g == nil || len(g.calendar) == 0 {
		return ErrGeneratorUninitialized
	}
	streams, markov, schedTracker, snap0, err := initGeneratorState(g.config, g.calendar)
	if err != nil {
		return err
	}
	g.streams = streams
	g.markovEngine = markov
	g.scheduleTracker = schedTracker
	g.initialSnapshot = snap0
	g.currentSnapshot = snap0
	g.currentTick = 0
	return nil
}

// GenerateAll deterministically produces the complete slice of TotalTicks + 1
// snapshots (Ticks 0..TotalTicks) without mutating g if any tick fails.
func (g *Generator) GenerateAll() ([]MarketSnapshot, error) {
	if g == nil || len(g.calendar) == 0 {
		return nil, ErrGeneratorUninitialized
	}

	streams, markov, schedTracker, snap0, err := initGeneratorState(g.config, g.calendar)
	if err != nil {
		return nil, err
	}
	tmpGen := &Generator{
		config:          g.config,
		calendar:        g.calendar,
		streams:         streams,
		markovEngine:    markov,
		scheduleTracker: schedTracker,
		initialSnapshot: snap0,
		currentSnapshot: snap0,
		currentTick:     0,
	}

	snapshots := make([]MarketSnapshot, 0, g.config.TotalTicks+1)
	snapshots = append(snapshots, snap0)
	for tick := 1; tick <= g.config.TotalTicks; tick++ {
		snap, err := tmpGen.AdvanceTick()
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snap)
	}

	// Commit final state only after the entire horizon succeeds.
	g.streams = tmpGen.streams
	g.markovEngine = tmpGen.markovEngine
	g.scheduleTracker = tmpGen.scheduleTracker
	g.initialSnapshot = snap0
	g.currentSnapshot = tmpGen.currentSnapshot
	g.currentTick = tmpGen.currentTick
	return snapshots, nil
}
