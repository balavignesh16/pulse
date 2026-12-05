package market

import (
	"errors"
	"sync"
	"testing"

	"pulse/src/pkg/domain"
)

func TestRegimeEnumAndSchedules(t *testing.T) {
	all := AllRegimes()
	wantAll := []Regime{RegimeNormal, RegimeWhipsaw, RegimeCrash, RegimeRecovery}
	if len(all) != len(wantAll) {
		t.Fatalf("len(AllRegimes()) = %d, want %d", len(all), len(wantAll))
	}
	wantNames := []string{"NORMAL", "WHIPSAW", "CRASH", "RECOVERY"}
	for i, r := range all {
		if r != wantAll[i] {
			t.Fatalf("AllRegimes()[%d] = %d, want %d", i, r, wantAll[i])
		}
		if err := r.Validate(); err != nil {
			t.Fatalf("%s Validate() unexpected error: %v", wantNames[i], err)
		}
		if r.String() != wantNames[i] {
			t.Fatalf("String() = %q, want %q", r.String(), wantNames[i])
		}
	}

	for _, bad := range []Regime{0, 5, 255} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidRegime) {
			t.Fatalf("Regime(%d).Validate() error = %v, want ErrInvalidRegime", bad, err)
		}
	}

	presets := []struct {
		name  string
		sched RegimeSchedule
	}{
		{name: "PresetNormalGrowth", sched: PresetNormalGrowth()},
		{name: "PresetHighVolWhipsaw", sched: PresetHighVolWhipsaw()},
		{name: "PresetSharpCrash", sched: PresetSharpCrash()},
		{name: "PresetFullCycle", sched: PresetFullCycle()},
	}
	for _, tc := range presets {
		if err := tc.sched.Validate(domain.SimulationTotalTicks); err != nil {
			t.Fatalf("%s Validate(504) unexpected error: %v", tc.name, err)
		}
		r0, err := tc.sched.RegimeAt(0)
		if err != nil || r0 != RegimeNormal {
			t.Fatalf("%s RegimeAt(0) = (%v, %v), want (NORMAL, nil)", tc.name, r0, err)
		}
	}

	// Spot-check boundary ticks on PresetHighVolWhipsaw and PresetFullCycle.
	whip := PresetHighVolWhipsaw()
	if r, _ := whip.RegimeAt(126); r != RegimeNormal {
		t.Fatalf("PresetHighVolWhipsaw tick 126 = %v, want NORMAL", r)
	}
	if r, _ := whip.RegimeAt(127); r != RegimeWhipsaw {
		t.Fatalf("PresetHighVolWhipsaw tick 127 = %v, want WHIPSAW", r)
	}
	if r, _ := whip.RegimeAt(378); r != RegimeWhipsaw {
		t.Fatalf("PresetHighVolWhipsaw tick 378 = %v, want WHIPSAW", r)
	}
	if r, _ := whip.RegimeAt(379); r != RegimeNormal {
		t.Fatalf("PresetHighVolWhipsaw tick 379 = %v, want NORMAL", r)
	}

	singleCrash, err := NewSingleRegimeSchedule(RegimeCrash, 100)
	if err != nil || singleCrash.Validate(100) != nil {
		t.Fatalf("NewSingleRegimeSchedule(CRASH, 100) failed: %v", err)
	}
	if _, err := NewSingleRegimeSchedule(Regime(99), 100); !errors.Is(err, ErrInvalidRegime) {
		t.Fatalf("NewSingleRegimeSchedule invalid regime = %v, want ErrInvalidRegime", err)
	}
	if _, err := NewSingleRegimeSchedule(RegimeNormal, 0); !errors.Is(err, ErrInvalidTotalTicks) {
		t.Fatalf("NewSingleRegimeSchedule(NORMAL, 0) = %v, want ErrInvalidTotalTicks", err)
	}

	invalidSchedules := []struct {
		name  string
		sched RegimeSchedule
		ticks int
		want  error
	}{
		{name: "bad_total_ticks", sched: PresetNormalGrowth(), ticks: 0, want: ErrInvalidTotalTicks},
		{name: "empty", sched: RegimeSchedule{}, ticks: 504, want: ErrInvalidRegimeSchedule},
		{name: "start_not_1", sched: RegimeSchedule{{2, 504, RegimeNormal}}, ticks: 504, want: ErrInvalidRegimeSchedule},
		{name: "end_mismatch", sched: RegimeSchedule{{1, 500, RegimeNormal}}, ticks: 504, want: ErrInvalidRegimeSchedule},
		{name: "reversed_bounds", sched: RegimeSchedule{{1, 100, RegimeNormal}, {120, 110, RegimeCrash}}, ticks: 110, want: ErrInvalidRegimeSchedule},
		{name: "gap", sched: RegimeSchedule{{1, 100, RegimeNormal}, {102, 504, RegimeNormal}}, ticks: 504, want: ErrInvalidRegimeSchedule},
		{name: "overlap", sched: RegimeSchedule{{1, 100, RegimeNormal}, {100, 504, RegimeNormal}}, ticks: 504, want: ErrInvalidRegimeSchedule},
		{name: "invalid_regime", sched: RegimeSchedule{{1, 504, Regime(9)}}, ticks: 504, want: ErrInvalidRegimeSchedule},
	}
	for _, tc := range invalidSchedules {
		if err := tc.sched.Validate(tc.ticks); !errors.Is(err, tc.want) {
			t.Fatalf("%s Validate error = %v, want %v", tc.name, err, tc.want)
		}
	}

	if _, err := whip.RegimeAt(-1); !errors.Is(err, ErrInvalidTick) {
		t.Fatalf("RegimeAt(-1) = %v, want ErrInvalidTick", err)
	}
	if _, err := whip.RegimeAt(505); !errors.Is(err, ErrInvalidRegimeSchedule) {
		t.Fatalf("RegimeAt(505) = %v, want ErrInvalidRegimeSchedule", err)
	}
}

func TestDefaultMarkovMatrixIntegrityAndValidation(t *testing.T) {
	cfg := DefaultMarkovRegimeConfig()
	if cfg.InitialRegime != RegimeNormal {
		t.Fatalf("InitialRegime = %v, want NORMAL", cfg.InitialRegime)
	}
	if cfg.MinDwellTicks != DefaultMinDwellTicks || DefaultMinDwellTicks != 15 {
		t.Fatalf("MinDwellTicks = %d (default const %d), want 15", cfg.MinDwellTicks, DefaultMinDwellTicks)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultMarkovRegimeConfig().Validate() unexpected error: %v", err)
	}

	wantMatrix := [4][4]uint32{
		{9935, 45, 20, 0},
		{600, 9250, 150, 0},
		{100, 300, 7100, 2500},
		{270, 40, 40, 9650},
	}
	for r := range 4 {
		var rowSum uint32
		for c := range 4 {
			if cfg.Transitions[r][c] != wantMatrix[r][c] {
				t.Fatalf("matrix[%d][%d] = %d, want %d", r, c, cfg.Transitions[r][c], wantMatrix[r][c])
			}
			bps, err := cfg.TransitionBps(canonicalRegimes[r], canonicalRegimes[c])
			if err != nil || bps != wantMatrix[r][c] {
				t.Fatalf("TransitionBps(%s,%s) = (%d,%v), want (%d,nil)",
					canonicalRegimes[r], canonicalRegimes[c], bps, err, wantMatrix[r][c])
			}
			rowSum += cfg.Transitions[r][c]
		}
		if rowSum != TransitionRowSumBps {
			t.Fatalf("row %d sum = %d, want %d", r, rowSum, TransitionRowSumBps)
		}
	}

	// Nil and invalid config error paths.
	var nilCfg *MarkovRegimeConfig
	if err := nilCfg.Validate(); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("nil Validate() = %v, want ErrInvalidMarkovConfig", err)
	}

	badInit := DefaultMarkovRegimeConfig()
	badInit.InitialRegime = Regime(0)
	if err := badInit.Validate(); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("bad InitialRegime Validate() = %v, want ErrInvalidMarkovConfig", err)
	}

	badDwell := DefaultMarkovRegimeConfig()
	badDwell.MinDwellTicks = 0
	if err := badDwell.Validate(); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("MinDwellTicks=0 Validate() = %v, want ErrInvalidMarkovConfig", err)
	}

	badRowSumLow := DefaultMarkovRegimeConfig()
	badRowSumLow.Transitions[0][0]--
	if err := badRowSumLow.Validate(); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("row sum 9999 Validate() = %v, want ErrInvalidMarkovConfig", err)
	}

	badRowSumHigh := DefaultMarkovRegimeConfig()
	badRowSumHigh.Transitions[2][2]++
	if err := badRowSumHigh.Validate(); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("row sum 10001 Validate() = %v, want ErrInvalidMarkovConfig", err)
	}

	badNormToRec := DefaultMarkovRegimeConfig()
	badNormToRec.Transitions[0] = [4]uint32{9934, 45, 20, 1}
	if err := badNormToRec.Validate(); !errors.Is(err, ErrForbiddenRegimeTransition) {
		t.Fatalf("NORMAL -> RECOVERY non-zero Validate() = %v, want ErrForbiddenRegimeTransition", err)
	}

	badWhipToRec := DefaultMarkovRegimeConfig()
	badWhipToRec.Transitions[1] = [4]uint32{599, 9250, 150, 1}
	if err := badWhipToRec.Validate(); !errors.Is(err, ErrForbiddenRegimeTransition) {
		t.Fatalf("WHIPSAW -> RECOVERY non-zero Validate() = %v, want ErrForbiddenRegimeTransition", err)
	}
}

func TestMarkovEveryPermittedAndForbiddenTransition(t *testing.T) {
	cfg := DefaultMarkovRegimeConfig()

	// Exhaustive u in [0, 9999] bucket audit for every source regime.
	for rIdx, from := range canonicalRegimes {
		counts := make(map[Regime]uint32)
		for u := uint32(0); u < TransitionRowSumBps; u++ {
			next, err := selectTransition(from, cfg.Transitions[rIdx], u)
			if err != nil {
				t.Fatalf("selectTransition(%s, %d) unexpected error: %v", from, u, err)
			}
			counts[next]++
		}
		for cIdx, to := range canonicalRegimes {
			if counts[to] != cfg.Transitions[rIdx][cIdx] {
				t.Fatalf("bucket count %s -> %s = %d, want %d", from, to, counts[to], cfg.Transitions[rIdx][cIdx])
			}
		}
		if (from == RegimeNormal || from == RegimeWhipsaw) && counts[RegimeRecovery] != 0 {
			t.Fatalf("forbidden transition %s -> RECOVERY selected %d times", from, counts[RegimeRecovery])
		}
	}

	// Exact boundary edge checks across every row.
	edgeCases := []struct {
		from Regime
		u    uint32
		want Regime
	}{
		{RegimeNormal, 0, RegimeNormal},
		{RegimeNormal, 9934, RegimeNormal},
		{RegimeNormal, 9935, RegimeWhipsaw},
		{RegimeNormal, 9979, RegimeWhipsaw},
		{RegimeNormal, 9980, RegimeCrash},
		{RegimeNormal, 9999, RegimeCrash},

		{RegimeWhipsaw, 0, RegimeNormal},
		{RegimeWhipsaw, 599, RegimeNormal},
		{RegimeWhipsaw, 600, RegimeWhipsaw},
		{RegimeWhipsaw, 9849, RegimeWhipsaw},
		{RegimeWhipsaw, 9850, RegimeCrash},
		{RegimeWhipsaw, 9999, RegimeCrash},

		{RegimeCrash, 0, RegimeNormal},
		{RegimeCrash, 99, RegimeNormal},
		{RegimeCrash, 100, RegimeWhipsaw},
		{RegimeCrash, 399, RegimeWhipsaw},
		{RegimeCrash, 400, RegimeCrash},
		{RegimeCrash, 7499, RegimeCrash},
		{RegimeCrash, 7500, RegimeRecovery},
		{RegimeCrash, 9999, RegimeRecovery},

		{RegimeRecovery, 0, RegimeNormal},
		{RegimeRecovery, 269, RegimeNormal},
		{RegimeRecovery, 270, RegimeWhipsaw},
		{RegimeRecovery, 309, RegimeWhipsaw},
		{RegimeRecovery, 310, RegimeCrash}, // relapse boundary start
		{RegimeRecovery, 349, RegimeCrash}, // relapse boundary end
		{RegimeRecovery, 350, RegimeRecovery},
		{RegimeRecovery, 9999, RegimeRecovery},
	}
	for _, tc := range edgeCases {
		idx, _ := tc.from.index()
		got, err := selectTransition(tc.from, cfg.Transitions[idx], tc.u)
		if err != nil || got != tc.want {
			t.Fatalf("selectTransition(%s, u=%d) = (%v, %v), want (%v, nil)", tc.from, tc.u, got, err, tc.want)
		}
	}

	// Out-of-bounds u and incomplete row fail closed.
	if _, err := selectTransition(RegimeNormal, cfg.Transitions[0], TransitionRowSumBps); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("u=10000 error = %v, want ErrInvalidMarkovConfig", err)
	}
	if _, err := selectTransition(RegimeNormal, [4]uint32{5000, 0, 0, 0}, 6000); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("incomplete row error = %v, want ErrInvalidMarkovConfig", err)
	}
}

func TestMarkovMinimumDwellAndTick15Tick16Semantics(t *testing.T) {
	// Deterministic cyclic forced-exit config: MinDwellTicks = 15, zero self-transitions,
	// cycling NORMAL -> WHIPSAW -> CRASH -> RECOVERY -> NORMAL without violating forbidden transitions.
	cycleCfg := MarkovRegimeConfig{
		InitialRegime: RegimeNormal,
		MinDwellTicks: DefaultMinDwellTicks,
		Transitions: [4][4]uint32{
			{0, 10000, 0, 0}, // NORMAL -> WHIPSAW
			{0, 0, 10000, 0}, // WHIPSAW -> CRASH
			{0, 0, 0, 10000}, // CRASH -> RECOVERY
			{10000, 0, 0, 0}, // RECOVERY -> NORMAL
		},
	}
	if err := cycleCfg.Validate(); err != nil {
		t.Fatalf("cycleCfg.Validate() error: %v", err)
	}

	const totalTicks = 80
	engine, err := NewMarkovRegimeEngine(cycleCfg, totalTicks)
	if err != nil {
		t.Fatalf("NewMarkovRegimeEngine error: %v", err)
	}
	stream := NewPRNGStreams(20261204).Regime

	st0, err := engine.CurrentState()
	if err != nil || st0.Tick != 0 || st0.Regime != RegimeNormal || st0.TicksInRegime != 0 {
		t.Fatalf("Tick 0 state = %+v (err=%v), want Tick=0 NORMAL TicksInRegime=0", st0, err)
	}

	expectedOrder := []Regime{RegimeNormal, RegimeWhipsaw, RegimeCrash, RegimeRecovery, RegimeNormal}
	for tick := 1; tick <= totalTicks; tick++ {
		beforeState := stream.State()
		st, err := engine.Step(stream)
		if err != nil {
			t.Fatalf("Step tick %d error: %v", tick, err)
		}

		episodeIdx := (tick - 1) / 16
		episodePos := ((tick - 1) % 16) + 1
		if st.Tick != tick || st.Regime != expectedOrder[episodeIdx] || st.TicksInRegime != episodePos {
			t.Fatalf("tick %d = %+v, want Regime=%v TicksInRegime=%d",
				tick, st, expectedOrder[episodeIdx], episodePos)
		}

		afterState := stream.State()
		if episodePos <= 15 {
			// Ticks 1..15 of each episode execute with ZERO transition sampling.
			if afterState != beforeState {
				t.Fatalf("tick %d (episodePos=%d <= 15) sampled StreamRegime unexpectedly", tick, episodePos)
			}
		} else {
			// Tick 16 executes under the current regime AND samples after execution for tick+1.
			if tick < totalTicks && afterState == beforeState {
				t.Fatalf("tick %d (episodePos=16) did NOT sample StreamRegime after tick 16", tick)
			}
		}
	}

	// Self-transition after tick 16 must continue sampling on tick 17 and increment TicksInRegime -> 17.
	selfThenExit := DefaultMarkovRegimeConfig()
	selfStream := NewPRNGStreams(20261204).Regime
	e2, err := NewMarkovRegimeEngine(selfThenExit, domain.SimulationTotalTicks)
	if err != nil {
		t.Fatalf("NewMarkovRegimeEngine default error: %v", err)
	}
	for tick := 1; tick <= 15; tick++ {
		before := selfStream.State()
		st, err := e2.Step(selfStream)
		if err != nil || st.Regime != RegimeNormal || st.TicksInRegime != tick {
			t.Fatalf("default tick %d = (%+v,%v)", tick, st, err)
		}
		if selfStream.State() != before {
			t.Fatalf("default tick %d consumed StreamRegime during mandatory dwell", tick)
		}
	}
	before16 := selfStream.State()
	st16, err := e2.Step(selfStream)
	if err != nil || st16.Regime != RegimeNormal || st16.TicksInRegime != 16 {
		t.Fatalf("default tick 16 = (%+v,%v)", st16, err)
	}
	if selfStream.State() == before16 {
		t.Fatal("default tick 16 did not sample transition for tick 17")
	}

	// Tick 17 continues sampling; if seed 20261204 self-transitioned (very likely: 99.35%), TicksInRegime == 17.
	before17 := selfStream.State()
	st17, err := e2.Step(selfStream)
	if err != nil {
		t.Fatalf("default tick 17 error: %v", err)
	}
	if st17.Regime == RegimeNormal && st17.TicksInRegime != 17 {
		t.Fatalf("self-transition tick 17 TicksInRegime = %d, want 17", st17.TicksInRegime)
	}
	if st17.Regime == RegimeNormal && selfStream.State() == before17 {
		t.Fatal("self-transition tick 17 did not sample transition for tick 18")
	}

	// Final tick (tick == totalTicks == 504) must NEVER sample post-horizon transition.
	stayCfg := MarkovRegimeConfig{
		InitialRegime: RegimeNormal,
		MinDwellTicks: 15,
		Transitions: [4][4]uint32{
			{10000, 0, 0, 0},
			{10000, 0, 0, 0},
			{10000, 0, 0, 0},
			{10000, 0, 0, 0},
		},
	}
	stayStream := NewPRNGStreams(42).Regime
	stayRef, _ := stayStream.Clone()
	_, err = GenerateRegimeSeries(stayCfg, domain.SimulationTotalTicks, stayStream)
	if err != nil {
		t.Fatalf("all-stay GenerateRegimeSeries error: %v", err)
	}
	for range 488 { // ticks 16..503 = 488 draws; tick 504 draws 0
		stayRef.NextUint32N(TransitionRowSumBps)
	}
	if stayStream.State() != stayRef.State() {
		t.Fatalf("expected exactly 488 regime transition draws across 504 ticks: got state %d, want %d",
			stayStream.State(), stayRef.State())
	}
}

func TestMarkovRecoveryEntryRelapseAndDeterministicReplay(t *testing.T) {
	cfg := DefaultMarkovRegimeConfig()

	// Verify deterministic replay and seed sensitivity on default 504-tick horizon.
	traceA, err := GenerateRegimeSeries(cfg, domain.SimulationTotalTicks, NewPRNGStreams(20261204).Regime)
	if err != nil {
		t.Fatalf("traceA error: %v", err)
	}
	traceB, err := GenerateRegimeSeries(cfg, domain.SimulationTotalTicks, NewPRNGStreams(20261204).Regime)
	if err != nil {
		t.Fatalf("traceB error: %v", err)
	}
	traceOther, err := GenerateRegimeSeries(cfg, domain.SimulationTotalTicks, NewPRNGStreams(20261205).Regime)
	if err != nil {
		t.Fatalf("traceOther error: %v", err)
	}
	for i := range traceA {
		if traceA[i] != traceB[i] {
			t.Fatalf("replay mismatch at index %d: %+v vs %+v", i, traceA[i], traceB[i])
		}
	}
	diffCount := 0
	for i := range traceA {
		if traceA[i] != traceOther[i] {
			diffCount++
		}
	}
	if diffCount == 0 {
		t.Fatal("distinct seeds produced identical 504-tick Markov regime paths")
	}

	// Across 300 deterministic 504-tick seeds (151,200 ticks), verify:
	//   - Zero NORMAL -> RECOVERY and zero WHIPSAW -> RECOVERY transitions
	//   - Every completed episode dwell >= 16 ticks and contiguous TicksInRegime
	//   - Both CRASH -> RECOVERY entry and RECOVERY -> CRASH relapse occur under calibrated matrix.
	sawCrashToRecovery := false
	sawRecoveryRelapse := false
	for s := range 300 {
		seed := uint64(1000 + s)
		series, err := GenerateRegimeSeries(cfg, domain.SimulationTotalTicks, NewPRNGStreams(seed).Regime)
		if err != nil {
			t.Fatalf("seed %d GenerateRegimeSeries error: %v", seed, err)
		}
		episodeLen := 0
		for i, st := range series {
			if st.Tick != i+1 {
				t.Fatalf("seed %d tick mismatch at %d: %d", seed, i, st.Tick)
			}
			if i == 0 || series[i-1].Regime == st.Regime {
				episodeLen++
				if st.TicksInRegime != episodeLen {
					t.Fatalf("seed %d tick %d TicksInRegime=%d, want %d", seed, st.Tick, st.TicksInRegime, episodeLen)
				}
				continue
			}
			prev := series[i-1].Regime
			if episodeLen < DefaultMinDwellTicks+1 {
				t.Fatalf("seed %d episode %s ended after %d ticks (< 16)", seed, prev, episodeLen)
			}
			if st.Regime == RegimeRecovery && prev != RegimeCrash {
				t.Fatalf("seed %d illegal transition %s -> RECOVERY at tick %d", seed, prev, st.Tick)
			}
			if prev == RegimeCrash && st.Regime == RegimeRecovery {
				sawCrashToRecovery = true
			}
			if prev == RegimeRecovery && st.Regime == RegimeCrash {
				sawRecoveryRelapse = true
			}
			if st.TicksInRegime != 1 {
				t.Fatalf("seed %d tick %d new episode TicksInRegime=%d, want 1", seed, st.Tick, st.TicksInRegime)
			}
			episodeLen = 1
		}
	}
	if !sawCrashToRecovery {
		t.Fatal("expected CRASH -> RECOVERY entry across 300 deterministic 504-tick seeds")
	}
	if !sawRecoveryRelapse {
		t.Fatal("expected RECOVERY -> CRASH relapse across 300 deterministic 504-tick seeds")
	}
}

func TestMarkovLongRunInvariants(t *testing.T) {
	cfg := DefaultMarkovRegimeConfig()
	const horizon = 50_000
	series, err := GenerateRegimeSeries(cfg, horizon, NewPRNGStreams(20261204).Regime)
	if err != nil {
		t.Fatalf("long-run GenerateRegimeSeries error: %v", err)
	}

	counts := make(map[Regime]int)
	episodeLen := 0
	for i, st := range series {
		counts[st.Regime]++
		if i == 0 || series[i-1].Regime == st.Regime {
			episodeLen++
			continue
		}
		prev := series[i-1].Regime
		if episodeLen < DefaultMinDwellTicks+1 {
			t.Fatalf("long-run episode %s violated min dwell at tick %d: len=%d", prev, st.Tick, episodeLen)
		}
		if st.Regime == RegimeRecovery && prev != RegimeCrash {
			t.Fatalf("long-run forbidden transition %s -> RECOVERY at tick %d", prev, st.Tick)
		}
		episodeLen = 1
	}

	for _, r := range AllRegimes() {
		if counts[r] == 0 {
			t.Fatalf("long-run occupancy for %s was zero over %d ticks", r, horizon)
		}
	}
	// Sanity bounds relative to frozen theoretical stationary distribution (~76.6% / ~10.2% / ~4.3% / ~8.8%).
	if counts[RegimeNormal] <= counts[RegimeWhipsaw]+counts[RegimeCrash]+counts[RegimeRecovery] {
		t.Fatalf("NORMAL failed majority stationary invariant over %d ticks: %v", horizon, counts)
	}
	if counts[RegimeCrash] >= counts[RegimeNormal] {
		t.Fatalf("CRASH unexpectedly exceeded NORMAL over %d ticks: %v", horizon, counts)
	}
}

func TestMarkovErrorPathsAndConcurrency(t *testing.T) {
	var nilEngine *MarkovRegimeEngine
	if _, err := nilEngine.CurrentState(); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("nilEngine.CurrentState error = %v, want ErrInvalidMarkovConfig", err)
	}
	if _, err := nilEngine.Step(NewPRNGStreams(1).Regime); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("nilEngine.Step error = %v, want ErrInvalidMarkovConfig", err)
	}

	badCfg := DefaultMarkovRegimeConfig()
	badCfg.MinDwellTicks = 0
	if _, err := NewMarkovRegimeEngine(badCfg, 504); !errors.Is(err, ErrInvalidMarkovConfig) {
		t.Fatalf("NewMarkovRegimeEngine invalid config = %v, want ErrInvalidMarkovConfig", err)
	}
	if _, err := NewMarkovRegimeEngine(DefaultMarkovRegimeConfig(), 0); !errors.Is(err, ErrInvalidTotalTicks) {
		t.Fatalf("NewMarkovRegimeEngine totalTicks=0 = %v, want ErrInvalidTotalTicks", err)
	}

	engine, err := NewMarkovRegimeEngine(DefaultMarkovRegimeConfig(), 16)
	if err != nil {
		t.Fatalf("NewMarkovRegimeEngine error: %v", err)
	}
	if _, err := engine.Step(nil); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("Step(nil) = %v, want ErrUninitializedPRNG", err)
	}
	if _, err := engine.Step(&PCG32{}); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("Step(zero PCG32) = %v, want ErrUninitializedPRNG", err)
	}

	s := NewPRNGStreams(7).Regime
	for range 16 {
		if _, err := engine.Step(s); err != nil {
			t.Fatalf("unexpected Step error within horizon: %v", err)
		}
	}
	if _, err := engine.Step(s); !errors.Is(err, ErrRegimeHorizonComplete) {
		t.Fatalf("Step past horizon = %v, want ErrRegimeHorizonComplete", err)
	}

	// Concurrent independent regime engines under -race.
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := range workers {
		seed := uint64(5000 + w*17)
		wg.Add(1)
		go func(masterSeed uint64) {
			defer wg.Done()
			got, err := GenerateRegimeSeries(DefaultMarkovRegimeConfig(), domain.SimulationTotalTicks, NewPRNGStreams(masterSeed).Regime)
			if err != nil {
				errs <- err
				return
			}
			want, err := GenerateRegimeSeries(DefaultMarkovRegimeConfig(), domain.SimulationTotalTicks, NewPRNGStreams(masterSeed).Regime)
			if err != nil {
				errs <- err
				return
			}
			for i := range got {
				if got[i] != want[i] {
					errs <- errors.New("concurrent Markov series mismatch")
					return
				}
			}
		}(seed)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent worker failed: %v", err)
		}
	}
}
