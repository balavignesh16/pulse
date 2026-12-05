package market

import (
	"errors"
	"fmt"

	"pulse/src/pkg/domain"
)

const (
	// TransitionRowSumBps is the exact basis-point probability sum required per Markov row.
	TransitionRowSumBps uint32 = 10_000

	// DefaultMinDwellTicks is the frozen mandatory minimum dwell before transition sampling.
	// With MinDwellTicks = 15, ticks 1..15 execute without sampling, tick 16 executes and
	// then samples the transition for tick 17, giving E[D_s] = 15 + 1/(1 - p_ss).
	DefaultMinDwellTicks = 15
)

var (
	// ErrInvalidRegime is returned when an unknown Regime enum value is supplied.
	ErrInvalidRegime = errors.New("market: invalid market regime")

	// ErrInvalidRegimeSchedule is returned when a RegimeSchedule is empty, non-contiguous, or invalid.
	ErrInvalidRegimeSchedule = errors.New("market: invalid regime schedule")

	// ErrInvalidMarkovConfig is returned when MarkovRegimeConfig fails row-sum, dwell, or structural checks.
	ErrInvalidMarkovConfig = errors.New("market: invalid Markov regime configuration")

	// ErrForbiddenRegimeTransition is returned fail-closed if a forbidden transition is attempted.
	ErrForbiddenRegimeTransition = errors.New("market: forbidden regime transition")

	// ErrRegimeHorizonComplete is returned when stepping a MarkovRegimeEngine past TotalTicks.
	ErrRegimeHorizonComplete = errors.New("market: regime horizon complete")
)

// Regime represents one of the four frozen market regimes in ADR-019.
type Regime uint8

const (
	RegimeNormal   Regime = 1
	RegimeWhipsaw  Regime = 2
	RegimeCrash    Regime = 3
	RegimeRecovery Regime = 4
)

var canonicalRegimes = [4]Regime{
	RegimeNormal,
	RegimeWhipsaw,
	RegimeCrash,
	RegimeRecovery,
}

// AllRegimes returns a fresh slice of the four canonical regimes in matrix row/column order.
func AllRegimes() []Regime {
	out := make([]Regime, len(canonicalRegimes))
	copy(out, canonicalRegimes[:])
	return out
}

// Validate checks that r is one of the four valid Regime values.
func (r Regime) Validate() error {
	switch r {
	case RegimeNormal, RegimeWhipsaw, RegimeCrash, RegimeRecovery:
		return nil
	default:
		return fmt.Errorf("%w: %d", ErrInvalidRegime, r)
	}
}

// index returns the 0..3 row/column index corresponding to r, failing closed if invalid.
func (r Regime) index() (int, error) {
	switch r {
	case RegimeNormal:
		return 0, nil
	case RegimeWhipsaw:
		return 1, nil
	case RegimeCrash:
		return 2, nil
	case RegimeRecovery:
		return 3, nil
	default:
		return -1, fmt.Errorf("%w: %d", ErrInvalidRegime, r)
	}
}

// String returns the canonical upper-case regime identifier.
func (r Regime) String() string {
	switch r {
	case RegimeNormal:
		return "NORMAL"
	case RegimeWhipsaw:
		return "WHIPSAW"
	case RegimeCrash:
		return "CRASH"
	case RegimeRecovery:
		return "RECOVERY"
	default:
		return fmt.Sprintf("Regime(%d)", r)
	}
}

// RegimeSegment defines an inclusive tick range [StartTick, EndTick] assigned to Regime.
type RegimeSegment struct {
	StartTick int    // inclusive, >= 1
	EndTick   int    // inclusive, >= StartTick
	Regime    Regime // NORMAL | WHIPSAW | CRASH | RECOVERY
}

// RegimeSchedule defines a contiguous deterministic sequence of regime segments covering ticks 1..TotalTicks.
type RegimeSchedule []RegimeSegment

// Validate verifies that sched is non-empty, contiguous without gaps or overlaps from tick 1
// through totalTicks, and contains only valid regimes.
func (sched RegimeSchedule) Validate(totalTicks int) error {
	if totalTicks <= 0 {
		return fmt.Errorf("%w: totalTicks=%d", ErrInvalidTotalTicks, totalTicks)
	}
	if len(sched) == 0 {
		return fmt.Errorf("%w: empty schedule", ErrInvalidRegimeSchedule)
	}
	if sched[0].StartTick != 1 {
		return fmt.Errorf("%w: first segment must start at tick 1, got %d", ErrInvalidRegimeSchedule, sched[0].StartTick)
	}
	for i, seg := range sched {
		if err := seg.Regime.Validate(); err != nil {
			return fmt.Errorf("%w: segment %d: %v", ErrInvalidRegimeSchedule, i, err)
		}
		if seg.StartTick > seg.EndTick {
			return fmt.Errorf("%w: segment %d has StartTick %d > EndTick %d",
				ErrInvalidRegimeSchedule, i, seg.StartTick, seg.EndTick)
		}
		if i > 0 && seg.StartTick != sched[i-1].EndTick+1 {
			return fmt.Errorf("%w: segment %d starts at %d, want contiguous %d",
				ErrInvalidRegimeSchedule, i, seg.StartTick, sched[i-1].EndTick+1)
		}
	}
	last := sched[len(sched)-1]
	if last.EndTick != totalTicks {
		return fmt.Errorf("%w: last segment ends at %d, want %d", ErrInvalidRegimeSchedule, last.EndTick, totalTicks)
	}
	return nil
}

// RegimeAt returns the active regime at tick. For tick == 0, it returns the baseline
// starting regime sched[0].Regime (with zero return update on Tick 0).
func (sched RegimeSchedule) RegimeAt(tick int) (Regime, error) {
	if tick < 0 {
		return 0, fmt.Errorf("%w: %d", ErrInvalidTick, tick)
	}
	if len(sched) == 0 {
		return 0, fmt.Errorf("%w: empty schedule", ErrInvalidRegimeSchedule)
	}
	if tick == 0 {
		if err := sched[0].Regime.Validate(); err != nil {
			return 0, err
		}
		return sched[0].Regime, nil
	}
	for _, seg := range sched {
		if tick >= seg.StartTick && tick <= seg.EndTick {
			if err := seg.Regime.Validate(); err != nil {
				return 0, err
			}
			return seg.Regime, nil
		}
	}
	return 0, fmt.Errorf("%w: tick %d outside schedule range", ErrInvalidRegimeSchedule, tick)
}

// NewSingleRegimeSchedule builds a contiguous schedule holding regime across 1..totalTicks.
func NewSingleRegimeSchedule(regime Regime, totalTicks int) (RegimeSchedule, error) {
	if err := regime.Validate(); err != nil {
		return nil, err
	}
	if totalTicks <= 0 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidTotalTicks, totalTicks)
	}
	return RegimeSchedule{
		{StartTick: 1, EndTick: totalTicks, Regime: regime},
	}, nil
}

// PresetNormalGrowth returns the standard 504-tick steady-expansion schedule.
func PresetNormalGrowth() RegimeSchedule {
	return RegimeSchedule{
		{StartTick: 1, EndTick: domain.SimulationTotalTicks, Regime: RegimeNormal},
	}
}

// PresetHighVolWhipsaw returns the standard 504-tick schedule featuring a 252-tick WHIPSAW middle year.
func PresetHighVolWhipsaw() RegimeSchedule {
	return RegimeSchedule{
		{StartTick: 1, EndTick: 126, Regime: RegimeNormal},
		{StartTick: 127, EndTick: 378, Regime: RegimeWhipsaw},
		{StartTick: 379, EndTick: domain.SimulationTotalTicks, Regime: RegimeNormal},
	}
}

// PresetSharpCrash returns the standard 504-tick schedule with an acute 65-tick CRASH and 125-tick RECOVERY.
func PresetSharpCrash() RegimeSchedule {
	return RegimeSchedule{
		{StartTick: 1, EndTick: 160, Regime: RegimeNormal},
		{StartTick: 161, EndTick: 225, Regime: RegimeCrash},
		{StartTick: 226, EndTick: 350, Regime: RegimeRecovery},
		{StartTick: 351, EndTick: domain.SimulationTotalTicks, Regime: RegimeNormal},
	}
}

// PresetFullCycle returns the standard 504-tick cycle spanning NORMAL, WHIPSAW, CRASH, RECOVERY, and NORMAL.
func PresetFullCycle() RegimeSchedule {
	return RegimeSchedule{
		{StartTick: 1, EndTick: 100, Regime: RegimeNormal},
		{StartTick: 101, EndTick: 190, Regime: RegimeWhipsaw},
		{StartTick: 191, EndTick: 255, Regime: RegimeCrash},
		{StartTick: 256, EndTick: 375, Regime: RegimeRecovery},
		{StartTick: 376, EndTick: domain.SimulationTotalTicks, Regime: RegimeNormal},
	}
}

// DefaultMarkovTransitionMatrix returns the exact frozen 4x4 transition matrix in basis points
// from TASK-005-DESIGN.md Revision 9 §7.2. Row/column order is NORMAL, WHIPSAW, CRASH, RECOVERY.
func DefaultMarkovTransitionMatrix() [4][4]uint32 {
	return [4][4]uint32{
		// NORMAL  WHIPSAW  CRASH  RECOVERY
		{9935, 45, 20, 0},   // From NORMAL (RECOVERY forbidden)
		{600, 9250, 150, 0}, // From WHIPSAW (RECOVERY forbidden)
		{100, 300, 7100, 2500},
		{270, 40, 40, 9650}, // RECOVERY -> CRASH relapse = 40 bps (40/350 exits)
	}
}

// MarkovRegimeConfig configures the stochastic 4-state Markov regime engine.
type MarkovRegimeConfig struct {
	InitialRegime Regime
	MinDwellTicks int
	Transitions   [4][4]uint32
}

// DefaultMarkovRegimeConfig returns the frozen Revision 9 default Markov configuration
// starting in NORMAL with MinDwellTicks = 15 and DefaultMarkovTransitionMatrix().
func DefaultMarkovRegimeConfig() MarkovRegimeConfig {
	return MarkovRegimeConfig{
		InitialRegime: RegimeNormal,
		MinDwellTicks: DefaultMinDwellTicks,
		Transitions:   DefaultMarkovTransitionMatrix(),
	}
}

// TransitionBps returns the configured transition probability in basis points for from -> to.
func (c MarkovRegimeConfig) TransitionBps(from, to Regime) (uint32, error) {
	fromIdx, err := from.index()
	if err != nil {
		return 0, err
	}
	toIdx, err := to.index()
	if err != nil {
		return 0, err
	}
	return c.Transitions[fromIdx][toIdx], nil
}

// Validate enforces all frozen structural invariants of MarkovRegimeConfig:
//   - Valid InitialRegime
//   - MinDwellTicks >= 1 (default calibrated minimum is 15)
//   - Every transition row sums to exact 10,000 basis points
//   - Prohibited transitions: NORMAL -> RECOVERY == 0 and WHIPSAW -> RECOVERY == 0
//     (RECOVERY may only be entered from CRASH, or continued via self-transition)
func (c *MarkovRegimeConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("%w: nil config", ErrInvalidMarkovConfig)
	}
	if err := c.InitialRegime.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMarkovConfig, err)
	}
	if c.MinDwellTicks < 1 {
		return fmt.Errorf("%w: MinDwellTicks must be >= 1, got %d", ErrInvalidMarkovConfig, c.MinDwellTicks)
	}

	normalIdx, _ := RegimeNormal.index()
	whipsawIdx, _ := RegimeWhipsaw.index()
	recoveryIdx, _ := RegimeRecovery.index()

	if c.Transitions[normalIdx][recoveryIdx] != 0 {
		return fmt.Errorf("%w: NORMAL -> RECOVERY must be 0, got %d",
			ErrForbiddenRegimeTransition, c.Transitions[normalIdx][recoveryIdx])
	}
	if c.Transitions[whipsawIdx][recoveryIdx] != 0 {
		return fmt.Errorf("%w: WHIPSAW -> RECOVERY must be 0, got %d",
			ErrForbiddenRegimeTransition, c.Transitions[whipsawIdx][recoveryIdx])
	}

	for r, row := range c.Transitions {
		var sum uint64
		for _, bps := range row {
			sum += uint64(bps)
		}
		if sum != uint64(TransitionRowSumBps) {
			return fmt.Errorf("%w: row %s sums to %d bps, want %d",
				ErrInvalidMarkovConfig, canonicalRegimes[r], sum, TransitionRowSumBps)
		}
	}
	return nil
}

// RegimeTickState captures the regime and 1-based episode dwell counter executed on a tick.
type RegimeTickState struct {
	Tick          int
	Regime        Regime
	TicksInRegime int
}

// MarkovRegimeEngine executes the frozen §7.2 dwell and post-dwell Markov transition protocol:
//   - On Tick 0 and upon every regime switch, ticksInRegime resets to 0.
//   - Each update tick t >= 1 increments ticksInRegime first and runs tick t under activeRegime.
//   - The first MinDwellTicks (15) ticks execute without sampling StreamRegime.
//   - After executing tick 16 (and after each subsequent tick while self-transitioning),
//     when t < TotalTicks, StreamRegime draws u in [0, 9999] to choose the regime for tick t + 1.
//   - A regime change resets ticksInRegime to 0; a self-transition preserves activeRegime and
//     ticksInRegime so sampling continues after each subsequent tick.
type MarkovRegimeEngine struct {
	config        MarkovRegimeConfig
	totalTicks    int
	currentTick   int
	activeRegime  Regime
	ticksInRegime int
}

// NewMarkovRegimeEngine validates cfg and totalTicks (> 0) and initializes the engine at Tick 0.
func NewMarkovRegimeEngine(cfg MarkovRegimeConfig, totalTicks int) (*MarkovRegimeEngine, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if totalTicks <= 0 {
		return nil, fmt.Errorf("%w: got %d", ErrInvalidTotalTicks, totalTicks)
	}
	return &MarkovRegimeEngine{
		config:        cfg,
		totalTicks:    totalTicks,
		currentTick:   0,
		activeRegime:  cfg.InitialRegime,
		ticksInRegime: 0,
	}, nil
}

// CurrentState returns the latest tick state (Tick 0 with TicksInRegime == 0 initially).
func (e *MarkovRegimeEngine) CurrentState() (RegimeTickState, error) {
	if e == nil {
		return RegimeTickState{}, fmt.Errorf("%w: nil engine", ErrInvalidMarkovConfig)
	}
	if err := e.activeRegime.Validate(); err != nil {
		return RegimeTickState{}, err
	}
	return RegimeTickState{
		Tick:          e.currentTick,
		Regime:        e.activeRegime,
		TicksInRegime: e.ticksInRegime,
	}, nil
}

// selectTransition maps an unbiased draw u in [0, 9999] to the next regime, failing closed
// on invalid row/draw values or zero-probability transitions.
func selectTransition(from Regime, row [4]uint32, u uint32) (Regime, error) {
	if u >= TransitionRowSumBps {
		return 0, fmt.Errorf("%w: draw %d out of [0, %d)", ErrInvalidMarkovConfig, u, TransitionRowSumBps)
	}
	var cumulative uint32
	for col, prob := range row {
		cumulative += prob
		if u < cumulative {
			next := canonicalRegimes[col]
			if prob == 0 {
				return 0, fmt.Errorf("%w: %s -> %s", ErrForbiddenRegimeTransition, from, next)
			}
			return next, nil
		}
	}
	return 0, fmt.Errorf("%w: row %s cumulative bps %d < %d", ErrInvalidMarkovConfig, from, cumulative, TransitionRowSumBps)
}

// Step executes the next update tick (currentTick + 1) and applies post-tick Markov
// transition logic using regimeStream strictly when post-dwell sampling is active
// (ticksInRegime > MinDwellTicks and currentTick < totalTicks).
func (e *MarkovRegimeEngine) Step(regimeStream *PCG32) (RegimeTickState, error) {
	if e == nil {
		return RegimeTickState{}, fmt.Errorf("%w: nil engine", ErrInvalidMarkovConfig)
	}
	if err := e.config.Validate(); err != nil {
		return RegimeTickState{}, err
	}
	if err := regimeStream.Validate(); err != nil {
		return RegimeTickState{}, err
	}
	if e.currentTick >= e.totalTicks {
		return RegimeTickState{}, fmt.Errorf("%w: currentTick=%d totalTicks=%d",
			ErrRegimeHorizonComplete, e.currentTick, e.totalTicks)
	}

	e.currentTick++
	e.ticksInRegime++
	executed := RegimeTickState{
		Tick:          e.currentTick,
		Regime:        e.activeRegime,
		TicksInRegime: e.ticksInRegime,
	}

	// Mandatory dwell (1..MinDwellTicks): no transition sampling.
	// Also omit post-horizon transition after the final tick (e.currentTick == e.totalTicks).
	if e.ticksInRegime <= e.config.MinDwellTicks || e.currentTick >= e.totalTicks {
		return executed, nil
	}

	fromIdx, err := e.activeRegime.index()
	if err != nil {
		return RegimeTickState{}, err
	}
	u, err := regimeStream.TryNextUint32N(TransitionRowSumBps)
	if err != nil {
		return RegimeTickState{}, err
	}
	nextRegime, err := selectTransition(e.activeRegime, e.config.Transitions[fromIdx], u)
	if err != nil {
		return RegimeTickState{}, err
	}
	if nextRegime != e.activeRegime {
		if (nextRegime == RegimeRecovery) && (e.activeRegime != RegimeCrash) {
			return RegimeTickState{}, fmt.Errorf("%w: %s -> %s", ErrForbiddenRegimeTransition, e.activeRegime, nextRegime)
		}
		e.activeRegime = nextRegime
		e.ticksInRegime = 0
	}
	return executed, nil
}

// GenerateRegimeSeries steps a validated MarkovRegimeEngine over ticks 1..totalTicks
// and returns the full slice of tick states (indexed 0..totalTicks-1 for ticks 1..totalTicks).
func GenerateRegimeSeries(cfg MarkovRegimeConfig, totalTicks int, regimeStream *PCG32) ([]RegimeTickState, error) {
	engine, err := NewMarkovRegimeEngine(cfg, totalTicks)
	if err != nil {
		return nil, err
	}
	series := make([]RegimeTickState, 0, totalTicks)
	for range totalTicks {
		st, err := engine.Step(regimeStream)
		if err != nil {
			return nil, err
		}
		series = append(series, st)
	}
	return series, nil
}
