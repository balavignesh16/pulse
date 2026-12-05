package market

import (
	"errors"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

func TestGeneratorConfigValidationAndImmutability(t *testing.T) {
	validSched := DefaultGeneratorConfig(20261204, "sched-valid", PresetNormalGrowth())
	if err := validSched.Validate(); err != nil {
		t.Fatalf("DefaultGeneratorConfig.Validate() unexpected error: %v", err)
	}

	mCfg := DefaultMarkovRegimeConfig()
	validMarkov := GeneratorConfig{
		Seed:          20261204,
		ScenarioID:    "markov-valid",
		TotalTicks:    domain.SimulationTotalTicks,
		StartYear:     DefaultStartYear,
		InitialPrices: DefaultInitialPrices(),
		MarkovConfig:  &mCfg,
		ModelParams:   DefaultMarketModelParams(),
	}
	if err := validMarkov.Validate(); err != nil {
		t.Fatalf("validMarkov.Validate() unexpected error: %v", err)
	}

	assertInvalid := func(name string, cfg GeneratorConfig, wantErr error) {
		t.Helper()
		if err := cfg.Validate(); !errors.Is(err, wantErr) {
			t.Fatalf("%s Validate() error = %v, want %v", name, err, wantErr)
		}
		if _, err := NewGenerator(cfg); !errors.Is(err, wantErr) {
			t.Fatalf("%s NewGenerator() error = %v, want %v", name, err, wantErr)
		}
	}

	c := DefaultGeneratorConfig(1, "  ", PresetNormalGrowth())
	assertInvalid("blank_scenario", c, ErrInvalidGeneratorConfig)

	c = DefaultGeneratorConfig(1, "s", PresetNormalGrowth())
	c.TotalTicks = 0
	assertInvalid("zero_total_ticks", c, ErrInvalidTotalTicks)

	c = DefaultGeneratorConfig(1, "s", PresetNormalGrowth())
	c.StartYear = 1899
	assertInvalid("start_year_below_min", c, ErrInvalidStartYear)

	c = DefaultGeneratorConfig(1, "s", PresetNormalGrowth())
	c.StartYear = 10000
	assertInvalid("start_year_above_max", c, ErrInvalidStartYear)

	c = DefaultGeneratorConfig(1, "s", NewSingleRegimeScheduleNoErr(RegimeNormal, 505))
	c.StartYear = 9998
	c.TotalTicks = 505 // 9998 + 504/252 = 10000 > 9999
	assertInvalid("calendar_year_overflow", c, ErrCalendarYearOverflow)

	c = DefaultGeneratorConfig(1, "s", PresetNormalGrowth())
	c.InitialPrices[domain.AssetBroadMarketEquity] = domain.NewINR(decimal.RequireFromString("9.9999"))
	assertInvalid("low_initial_price", c, ErrInvalidInitialPrice)

	c = DefaultGeneratorConfig(1, "s", PresetNormalGrowth())
	c.InitialPrices[domain.AssetCashINR] = domain.NewINR(decimal.RequireFromString("1.0500"))
	assertInvalid("bad_cash_initial_price", c, ErrCashPriceInvariant)

	c = DefaultGeneratorConfig(1, "s", PresetNormalGrowth())
	c.MarkovConfig = &mCfg
	assertInvalid("both_schedule_and_markov", c, ErrInvalidGeneratorConfig)

	c = DefaultGeneratorConfig(1, "s", nil)
	c.MarkovConfig = nil
	assertInvalid("neither_schedule_nor_markov", c, ErrInvalidGeneratorConfig)

	c = DefaultGeneratorConfig(1, "s", RegimeSchedule{{1, 100, RegimeNormal}, {102, 504, RegimeNormal}})
	assertInvalid("gap_in_schedule", c, ErrInvalidRegimeSchedule)

	badM := DefaultMarkovRegimeConfig()
	badM.Transitions[0][0] = 0
	c = validMarkov
	c.MarkovConfig = &badM
	assertInvalid("bad_markov_row_sum", c, ErrInvalidMarkovConfig)

	// Defensive copy on NewGenerator: mutating caller config after construction must not affect gen.
	mutPrices := DefaultInitialPrices()
	mutSched := PresetHighVolWhipsaw()
	cfgMut := DefaultGeneratorConfig(42, "mut-test", mutSched)
	cfgMut.InitialPrices = mutPrices

	gen, err := NewGenerator(cfgMut)
	if err != nil {
		t.Fatalf("NewGenerator(cfgMut) error: %v", err)
	}
	mutPrices[domain.AssetBroadMarketEquity] = domain.NewINR(decimal.NewFromInt(999))
	mutSched[0].Regime = RegimeCrash

	p0, _ := gen.CurrentSnapshot().Price(domain.AssetBroadMarketEquity)
	if !p0.Price.Amount.Equal(decimal.RequireFromString("100.0000")) {
		t.Fatalf("mutated caller InitialPrices leaked into generator: %s", p0.Price.Amount)
	}
	if gen.Config().RegimeSchedule[0].Regime != RegimeNormal {
		t.Fatal("mutated caller RegimeSchedule leaked into generator")
	}
}

func NewSingleRegimeScheduleNoErr(r Regime, ticks int) RegimeSchedule {
	s, err := NewSingleRegimeSchedule(r, ticks)
	if err != nil {
		panic(err)
	}
	return s
}

func TestGeneratorTick0And504PresetsAndMarkov(t *testing.T) {
	presets := []struct {
		name  string
		sched RegimeSchedule
	}{
		{name: "PresetNormalGrowth", sched: PresetNormalGrowth()},
		{name: "PresetHighVolWhipsaw", sched: PresetHighVolWhipsaw()},
		{name: "PresetSharpCrash", sched: PresetSharpCrash()},
		{name: "PresetFullCycle", sched: PresetFullCycle()},
	}

	presetVols := make(map[string]decimal.Decimal)
	for _, tc := range presets {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultGeneratorConfig(20261204, tc.name, tc.sched)
			gen, err := NewGenerator(cfg)
			if err != nil {
				t.Fatalf("NewGenerator(%s) error: %v", tc.name, err)
			}
			snaps, err := gen.GenerateAll()
			if err != nil {
				t.Fatalf("GenerateAll(%s) error: %v", tc.name, err)
			}
			if len(snaps) != domain.SimulationTotalTicks+1 {
				t.Fatalf("len(snaps) = %d, want 505", len(snaps))
			}

			// Tick 0 baseline invariant checks.
			if snaps[0].Tick() != 0 || snaps[0].TicksInRegime() != 0 {
				t.Fatalf("Tick 0 invalid state: tick=%d dwell=%d", snaps[0].Tick(), snaps[0].TicksInRegime())
			}
			for _, a := range domain.DefaultUniverse() {
				ar, err := snaps[0].AssetReturn(a.ID)
				if err != nil || !ar.Return.IsZero() {
					t.Fatalf("Tick 0 %s return non-zero: (%+v, %v)", a.ID, ar, err)
				}
			}

			yearCounts := map[int]int{}
			broadReturns := make([]decimal.Decimal, 0, domain.SimulationTotalTicks)
			for tk := 1; tk < len(snaps); tk++ {
				if snaps[tk].Tick() != tk {
					t.Fatalf("tick mismatch at %d: %d", tk, snaps[tk].Tick())
				}
				if !snaps[tk].Timestamp().After(snaps[tk-1].Timestamp()) {
					t.Fatalf("non-monotonic timestamp at %d", tk)
				}
				yearCounts[snaps[tk].Timestamp().Year()]++
				pcash, _ := snaps[tk].Price(domain.AssetCashINR)
				if !pcash.Price.Amount.Equal(decimal.RequireFromString("1.0000")) {
					t.Fatalf("CASH_INR changed at tick %d: %s", tk, pcash.Price.Amount)
				}
				ar, _ := snaps[tk].AssetReturn(domain.AssetBroadMarketEquity)
				broadReturns = append(broadReturns, ar.Return)
			}
			if yearCounts[2025] != 252 || yearCounts[2026] != 252 {
				t.Fatalf("session counts per year = %v, want 252/252", yearCounts)
			}

			vol, err := domain.CalculateVolatility(broadReturns, domain.TradingDaysPerYear)
			if err != nil {
				t.Fatalf("CalculateVolatility(%s) error: %v", tc.name, err)
			}
			presetVols[tc.name] = vol.AnnualizedVolatility

			// §5.3 / §10 #3: Verify relative WHIPSAW phase at Tick 127..132 in PresetHighVolWhipsaw.
			if tc.name == "PresetHighVolWhipsaw" {
				for offset := range 6 {
					tick := 127 + offset
					s := snaps[tick]
					wantPulse := bpsStr("75")
					if offset >= 3 {
						wantPulse = bpsStr("-75")
					}
					if s.Regime() != RegimeWhipsaw || s.TicksInRegime() != offset+1 || !s.CommonFactors().WhipsawPulse.Equal(wantPulse) {
						t.Fatalf("PresetHighVolWhipsaw tick %d: regime=%s dwell=%d pulse=%s, want WHIPSAW dwell=%d pulse=%s",
							tick, s.Regime(), s.TicksInRegime(), s.CommonFactors().WhipsawPulse, offset+1, wantPulse)
					}
				}
			}
		})
	}

	if !presetVols["PresetHighVolWhipsaw"].GreaterThan(presetVols["PresetNormalGrowth"]) {
		t.Fatalf("expected PresetHighVolWhipsaw vol (%s) > PresetNormalGrowth (%s)",
			presetVols["PresetHighVolWhipsaw"], presetVols["PresetNormalGrowth"])
	}

	// Segment continuity test (§5.3): adjacent same-regime WHIPSAW segments preserve episode dwell.
	contSched := RegimeSchedule{
		{1, 10, RegimeNormal},
		{11, 13, RegimeWhipsaw},
		{14, 20, RegimeWhipsaw},
	}
	contCfg := DefaultGeneratorConfig(42, "whipsaw-continuity", contSched)
	contCfg.TotalTicks = 20
	contGen, err := NewGenerator(contCfg)
	if err != nil {
		t.Fatalf("contGen error: %v", err)
	}
	contSnaps, err := contGen.GenerateAll()
	if err != nil {
		t.Fatalf("contGen.GenerateAll error: %v", err)
	}
	if contSnaps[14].TicksInRegime() != 4 || !contSnaps[14].CommonFactors().WhipsawPulse.Equal(bpsStr("-75")) {
		t.Fatalf("tick 14 continuity failed: dwell=%d pulse=%s, want dwell=4 pulse=-75 bps",
			contSnaps[14].TicksInRegime(), contSnaps[14].CommonFactors().WhipsawPulse)
	}

	// 504-tick Markov run + 5,040-tick multi-year deterministic & Markov stress positivity (§10 #4).
	mCfg := DefaultMarkovRegimeConfig()
	longMarkov := GeneratorConfig{
		Seed:          20261204,
		ScenarioID:    "markov-5040",
		TotalTicks:    5040,
		StartYear:     2025,
		InitialPrices: DefaultInitialPrices(),
		MarkovConfig:  &mCfg,
		ModelParams:   DefaultMarketModelParams(),
	}
	mg, err := NewGenerator(longMarkov)
	if err != nil {
		t.Fatalf("longMarkov NewGenerator error: %v", err)
	}
	mSnaps, err := mg.GenerateAll()
	if err != nil {
		t.Fatalf("longMarkov GenerateAll(5040) error: %v", err)
	}
	if len(mSnaps) != 5041 {
		t.Fatalf("len(mSnaps) = %d, want 5041", len(mSnaps))
	}
	for tk := 1; tk < len(mSnaps); tk++ {
		if mSnaps[tk].Regime() == RegimeWhipsaw {
			wantPulse := bpsStr("75")
			if ((mSnaps[tk].TicksInRegime()-1)/3)%2 == 1 {
				wantPulse = bpsStr("-75")
			}
			if !mSnaps[tk].CommonFactors().WhipsawPulse.Equal(wantPulse) {
				t.Fatalf("Markov WHIPSAW tick %d (dwell %d) pulse=%s, want %s",
					tk, mSnaps[tk].TicksInRegime(), mSnaps[tk].CommonFactors().WhipsawPulse, wantPulse)
			}
		}
		for _, a := range domain.DefaultUniverse() {
			mp, _ := mSnaps[tk].Price(a.ID)
			if !mp.Price.Amount.IsPositive() || !mp.Price.Amount.Equal(domain.RoundPrice(mp.Price.Amount)) {
				t.Fatalf("invalid price at tick %d for %s: %s", tk, a.ID, mp.Price.Amount)
			}
		}
	}
}

func TestGeneratorReplayAndSeedSensitivity(t *testing.T) {
	mCfg := DefaultMarkovRegimeConfig()
	makeCfg := func(seed uint64) GeneratorConfig {
		return GeneratorConfig{
			Seed:          seed,
			ScenarioID:    "replay-markov",
			TotalTicks:    domain.SimulationTotalTicks,
			StartYear:     DefaultStartYear,
			InitialPrices: DefaultInitialPrices(),
			MarkovConfig:  &mCfg,
			ModelParams:   DefaultMarketModelParams(),
		}
	}

	gA, _ := NewGenerator(makeCfg(20261204))
	gB, _ := NewGenerator(makeCfg(20261204))
	gOther, _ := NewGenerator(makeCfg(20261205))

	snapsA1, err := gA.GenerateAll()
	if err != nil {
		t.Fatalf("gA.GenerateAll #1 error: %v", err)
	}
	snapsA2, err := gA.GenerateAll() // repeated call on same generator must replay identically
	if err != nil {
		t.Fatalf("gA.GenerateAll #2 error: %v", err)
	}
	snapsB, err := gB.GenerateAll()
	if err != nil {
		t.Fatalf("gB.GenerateAll error: %v", err)
	}
	snapsOther, err := gOther.GenerateAll()
	if err != nil {
		t.Fatalf("gOther.GenerateAll error: %v", err)
	}

	for i := range snapsA1 {
		if !snapsA1[i].Equals(snapsB[i]) {
			t.Fatalf("same-seed replay mismatch at tick %d", i)
		}
		if !snapsA1[i].Equals(snapsA2[i]) {
			t.Fatalf("repeated GenerateAll mismatch at tick %d", i)
		}
	}

	endA := snapsA1[len(snapsA1)-1]
	endO := snapsOther[len(snapsOther)-1]
	for _, a := range domain.DefaultUniverse() {
		pA, _ := endA.Price(a.ID)
		pO, _ := endO.Price(a.ID)
		if !a.Tradable {
			if !pA.Price.Amount.Equal(pO.Price.Amount) {
				t.Fatal("CASH_INR diverged across seeds")
			}
			continue
		}
		if pA.Price.Amount.Equal(pO.Price.Amount) {
			t.Fatalf("seed sensitivity failed on %s: %s == %s", a.ID, pA.Price.Amount, pO.Price.Amount)
		}
	}
}

func TestGeneratorFailureAtomicityAndNilGuards(t *testing.T) {
	var nilGen *Generator
	if err := nilGen.Reset(); !errors.Is(err, ErrGeneratorUninitialized) {
		t.Fatalf("nilGen.Reset = %v, want ErrGeneratorUninitialized", err)
	}
	if _, err := nilGen.AdvanceTick(); !errors.Is(err, ErrGeneratorUninitialized) {
		t.Fatalf("nilGen.AdvanceTick = %v, want ErrGeneratorUninitialized", err)
	}
	if _, err := nilGen.GenerateAll(); !errors.Is(err, ErrGeneratorUninitialized) {
		t.Fatalf("nilGen.GenerateAll = %v, want ErrGeneratorUninitialized", err)
	}
	if err := nilGen.CurrentSnapshot().Validate(); !errors.Is(err, ErrSnapshotUninitialized) {
		t.Fatalf("nilGen.CurrentSnapshot().Validate = %v, want ErrSnapshotUninitialized", err)
	}
	if nilGen.CurrentTick() != 0 || strings.TrimSpace(nilGen.Config().ScenarioID) != "" {
		t.Fatal("nilGen accessors expected zero values")
	}

	// Build extreme-negative-drift stress fixture that passes Validate() (R_min = -0.69 > -0.90)
	// and compounds a 10.0000 INR asset below 0.00005 INR within ~15-30 ticks (§10 #4).
	base := DefaultMarketModelParams()
	stress := cloneModelMaps(base.common, base.assets)
	stress.common[RegimeCrash] = CommonFactorParams{
		SigmaMarket: BasisPointsFromInt(100),
		SigmaRate:   BasisPointsFromInt(0),
	}
	stress.assets[domain.AssetMidCapEquity][RegimeCrash] = AssetRegimeParams{
		Mu:         BasisPointsFromInt(-6000), // R_min = 10^-4 * (-6000 - 600 - 300) = -0.69 > -0.90
		BetaMarket: betaStr("1.00"),
		BetaRate:   betaStr("0.00"),
		SigmaIdio:  BasisPointsFromInt(50),
	}
	initPrices := DefaultInitialPrices()
	initPrices[domain.AssetMidCapEquity] = domain.NewINR(decimal.RequireFromString("10.0000"))

	cfg := GeneratorConfig{
		Seed:           20261204,
		ScenarioID:     "underflow-probe",
		TotalTicks:     40,
		StartYear:      DefaultStartYear,
		InitialPrices:  initPrices,
		RegimeSchedule: NewSingleRegimeScheduleNoErr(RegimeCrash, 40),
		ModelParams:    stress,
	}
	gen, err := NewGenerator(cfg)
	if err != nil {
		t.Fatalf("NewGenerator(underflow) error: %v", err)
	}

	// GenerateAll must fail closed cleanly and leave gen untouched at Tick 0.
	tick0Before := gen.CurrentSnapshot()
	if _, err := gen.GenerateAll(); !errors.Is(err, ErrGeneratedPriceNonPositive) {
		t.Fatalf("GenerateAll underflow error = %v, want ErrGeneratedPriceNonPositive", err)
	}
	if gen.CurrentTick() != 0 || !gen.CurrentSnapshot().Equals(tick0Before) {
		t.Fatal("failed GenerateAll mutated generator cursor or Tick 0 snapshot")
	}

	// Step AdvanceTick until ErrGeneratedPriceNonPositive; verify zero partial advancement on failing tick.
	var lastGood MarketSnapshot
	var lastTick int
	failed := false
	for tick := 1; tick <= 40; tick++ {
		lastGood = gen.CurrentSnapshot()
		lastTick = gen.CurrentTick()
		fStateBefore := gen.streams.Factors.State()
		iStateBefore := gen.streams.Idio.State()

		snap, err := gen.AdvanceTick()
		if err != nil {
			if !errors.Is(err, ErrGeneratedPriceNonPositive) {
				t.Fatalf("tick %d unexpected error = %v, want ErrGeneratedPriceNonPositive", tick, err)
			}
			if gen.CurrentTick() != lastTick || !gen.CurrentSnapshot().Equals(lastGood) {
				t.Fatalf("failed AdvanceTick mutated generator state: tick %d -> %d", lastTick, gen.CurrentTick())
			}
			if gen.streams.Factors.State() != fStateBefore || gen.streams.Idio.State() != iStateBefore {
				t.Fatal("failed AdvanceTick mutated generator PRNG streams")
			}
			failed = true
			break
		}
		if snap.Tick() != tick {
			t.Fatalf("unexpected snap tick %d", snap.Tick())
		}
	}
	if !failed {
		t.Fatal("expected deliberate negative-drift probe to fail closed with ErrGeneratedPriceNonPositive")
	}
}
