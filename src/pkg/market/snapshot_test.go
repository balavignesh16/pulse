package market

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

func TestDefaultInitialPricesAndValidation(t *testing.T) {
	prices := DefaultInitialPrices()
	want := map[domain.AssetID]string{
		domain.AssetBroadMarketEquity: "100.0000",
		domain.AssetLargeCapEquity:    "150.0000",
		domain.AssetMidCapEquity:      "80.0000",
		domain.AssetShortGovBond:      "100.0000",
		domain.AssetMediumGovBond:     "100.0000",
		domain.AssetHighGradeCorpBond: "100.0000",
		domain.AssetGold:              "500.0000",
		domain.AssetCashINR:           "1.0000",
	}
	if len(prices) != len(want) {
		t.Fatalf("len(DefaultInitialPrices()) = %d, want %d", len(prices), len(want))
	}
	for id, wantStr := range want {
		m, ok := prices[id]
		if !ok {
			t.Fatalf("missing default initial price for %s", id)
		}
		if m.Currency != domain.CurrencyINR || !m.Amount.Equal(decimal.RequireFromString(wantStr)) {
			t.Fatalf("%s initial price = %s %s, want %s INR", id, m.Amount, m.Currency, wantStr)
		}
	}

	validated, err := ValidateInitialPrices(prices)
	if err != nil {
		t.Fatalf("ValidateInitialPrices(DefaultInitialPrices()) error: %v", err)
	}
	// Defensive copy guarantee: mutating validated map must not affect a fresh DefaultInitialPrices() call.
	validated[domain.AssetBroadMarketEquity] = domain.NewINR(decimal.NewFromInt(999))
	if fresh := DefaultInitialPrices()[domain.AssetBroadMarketEquity]; !fresh.Amount.Equal(decimal.NewFromInt(100)) {
		t.Fatal("mutated DefaultInitialPrices underlying map")
	}

	// Failure modes.
	missing := DefaultInitialPrices()
	delete(missing, domain.AssetGold)
	if _, err := ValidateInitialPrices(missing); !errors.Is(err, ErrInvalidInitialPrice) {
		t.Fatalf("missing key error = %v, want ErrInvalidInitialPrice", err)
	}

	extra := DefaultInitialPrices()
	extra[domain.AssetID("UNREGISTERED")] = domain.NewINR(decimal.NewFromInt(50))
	if _, err := ValidateInitialPrices(extra); !errors.Is(err, ErrInvalidInitialPrice) {
		t.Fatalf("extra key error = %v, want ErrInvalidInitialPrice", err)
	}

	wrongKey := DefaultInitialPrices()
	delete(wrongKey, domain.AssetGold)
	wrongKey[domain.AssetID("FAKE")] = domain.NewINR(decimal.NewFromInt(500))
	if _, err := ValidateInitialPrices(wrongKey); !errors.Is(err, ErrUnknownAsset) {
		t.Fatalf("unregistered asset key error = %v, want ErrUnknownAsset", err)
	}

	lowTradable := DefaultInitialPrices()
	lowTradable[domain.AssetMidCapEquity] = domain.NewINR(decimal.RequireFromString("9.9999"))
	if _, err := ValidateInitialPrices(lowTradable); !errors.Is(err, ErrInvalidInitialPrice) {
		t.Fatalf("tradable < 10.0000 error = %v, want ErrInvalidInitialPrice", err)
	}

	badScale := DefaultInitialPrices()
	badScale[domain.AssetBroadMarketEquity] = domain.NewINR(decimal.RequireFromString("100.12345"))
	if _, err := ValidateInitialPrices(badScale); !errors.Is(err, ErrInvalidPrice) {
		t.Fatalf("5dp price error = %v, want ErrInvalidPrice", err)
	}

	badCurrency := DefaultInitialPrices()
	badCurrency[domain.AssetBroadMarketEquity] = domain.Money{Amount: decimal.NewFromInt(100), Currency: domain.Currency("USD")}
	if _, err := ValidateInitialPrices(badCurrency); !errors.Is(err, ErrInvalidPrice) {
		t.Fatalf("USD price error = %v, want ErrInvalidPrice", err)
	}

	badCash := DefaultInitialPrices()
	badCash[domain.AssetCashINR] = domain.NewINR(decimal.RequireFromString("1.0001"))
	if _, err := ValidateInitialPrices(badCash); !errors.Is(err, ErrCashPriceInvariant) {
		t.Fatalf("CASH_INR != 1.0000 error = %v, want ErrCashPriceInvariant", err)
	}
}

func TestPriceUpdatesWorkedExamplesAndHalfEvenRounding(t *testing.T) {
	// §5.4 #1: EQ_BROAD 100.0000 INR * (1 + 0.0062) = 100.6200 INR.
	p1, err := ApplyAssetReturn(
		domain.NewINR(decimal.RequireFromString("100.0000")),
		domain.AssetBroadMarketEquity,
		decimal.RequireFromString("0.0062"),
	)
	if err != nil || !p1.Amount.Equal(decimal.RequireFromString("100.6200")) {
		t.Fatalf("§5.4 #1 ApplyAssetReturn = (%s, %v), want (100.6200, nil)", p1.Amount, err)
	}

	// §5.4 #2: EQ_MIDCAP 51.0000 INR * (1 - 0.06685) = 47.59065 -> half-to-even -> 47.5906 INR.
	p2, err := ApplyAssetReturn(
		domain.NewINR(decimal.RequireFromString("51.0000")),
		domain.AssetMidCapEquity,
		decimal.RequireFromString("-0.06685"),
	)
	if err != nil || !p2.Amount.Equal(decimal.RequireFromString("47.5906")) {
		t.Fatalf("§5.4 #2 half-even tie (to even 6) = (%s, %v), want (47.5906, nil)", p2.Amount, err)
	}

	// Half-to-even tie rounding up from odd digit 7 -> even digit 8:
	// 50.0000 * (1 - 0.066185) = 50.0000 * 0.933815 = 46.69075 -> 46.6908 INR.
	p3, err := ApplyAssetReturn(
		domain.NewINR(decimal.RequireFromString("50.0000")),
		domain.AssetMidCapEquity,
		decimal.RequireFromString("-0.066185"),
	)
	if err != nil || !p3.Amount.Equal(decimal.RequireFromString("46.6908")) {
		t.Fatalf("half-even tie (7 -> 8) = (%s, %v), want (46.6908, nil)", p3.Amount, err)
	}
}

func TestGeneratedPriceNonPositiveFailClosed(t *testing.T) {
	// Exact half-even underflow tie: 1.0000 * (1 - 0.99995) = 0.00005 -> rounds to 0.0000 (even 0) -> FAIL CLOSED.
	if _, err := ApplyAssetReturn(
		domain.NewINR(decimal.RequireFromString("1.0000")),
		domain.AssetMidCapEquity,
		decimal.RequireFromString("-0.99995"),
	); !errors.Is(err, ErrGeneratedPriceNonPositive) {
		t.Fatalf("raw 0.00005 underflow error = %v, want ErrGeneratedPriceNonPositive", err)
	}

	// Slightly above half-even underflow: 1.0000 * (1 - 0.999949) = 0.000051 -> rounds to 0.0001 INR (valid).
	minValid, err := ApplyAssetReturn(
		domain.NewINR(decimal.RequireFromString("1.0000")),
		domain.AssetMidCapEquity,
		decimal.RequireFromString("-0.999949"),
	)
	if err != nil || !minValid.Amount.Equal(decimal.RequireFromString("0.0001")) {
		t.Fatalf("raw 0.000051 = (%s, %v), want (0.0001, nil)", minValid.Amount, err)
	}

	// Strict negative outcome (return <= -1): fails closed with zero clamping.
	if _, err := ApplyAssetReturn(
		domain.NewINR(decimal.RequireFromString("10.0000")),
		domain.AssetBroadMarketEquity,
		decimal.RequireFromString("-1.25"),
	); !errors.Is(err, ErrGeneratedPriceNonPositive) {
		t.Fatalf("negative price error = %v, want ErrGeneratedPriceNonPositive", err)
	}
}

func TestCashInvariantPreserved(t *testing.T) {
	cash, err := ApplyAssetReturn(domain.NewINR(cashFixedAmount), domain.AssetCashINR, decimal.Zero)
	if err != nil || cash.Currency != domain.CurrencyINR || !cash.Amount.Equal(decimal.RequireFromString("1.0000")) {
		t.Fatalf("CASH_INR ApplyAssetReturn = (%+v, %v), want (1.0000 INR, nil)", cash, err)
	}

	if _, err := ApplyAssetReturn(domain.NewINR(cashFixedAmount), domain.AssetCashINR, decimal.RequireFromString("0.0001")); !errors.Is(err, ErrCashPriceInvariant) {
		t.Fatalf("CASH_INR non-zero return error = %v, want ErrCashPriceInvariant", err)
	}
	if _, err := ApplyAssetReturn(domain.NewINR(decimal.RequireFromString("1.0001")), domain.AssetCashINR, decimal.Zero); !errors.Is(err, ErrCashPriceInvariant) {
		t.Fatalf("CASH_INR non-1.0000 prev error = %v, want ErrCashPriceInvariant", err)
	}
}

func TestMultiTickCompoundingAndSeed20261204(t *testing.T) {
	const masterSeed uint64 = 20261204
	const scenarioID = "seed-20261204-multi-tick"
	const horizon = 10

	params := DefaultMarketModelParams()
	cal, err := GenerateCalendar(DefaultStartYear, horizon)
	if err != nil {
		t.Fatalf("GenerateCalendar error: %v", err)
	}
	streams := NewPRNGStreams(masterSeed)
	regimeTrace, err := GenerateRegimeSeries(DefaultMarkovRegimeConfig(), horizon, streams.Regime)
	if err != nil {
		t.Fatalf("GenerateRegimeSeries error: %v", err)
	}

	cur, err := BuildInitialSnapshot(masterSeed, scenarioID, DefaultStartYear, regimeTrace[0].Regime, DefaultInitialPrices())
	if err != nil {
		t.Fatalf("BuildInitialSnapshot error: %v", err)
	}

	for tIdx := 1; tIdx <= horizon; tIdx++ {
		regState := regimeTrace[tIdx-1]
		tr, err := GenerateTickReturns(regState.Regime, regState.TicksInRegime, params, streams.Factors, streams.Idio)
		if err != nil {
			t.Fatalf("GenerateTickReturns tick %d error: %v", tIdx, err)
		}
		nextSnap, err := AdvanceSnapshot(cur, cal[tIdx], regState, tr)
		if err != nil {
			t.Fatalf("AdvanceSnapshot tick %d error: %v", tIdx, err)
		}
		if err := nextSnap.Validate(); err != nil {
			t.Fatalf("tick %d snapshot Validate() failed: %v", tIdx, err)
		}

		// Known-answer verification on Tick 1 from independent seed-20261204 calculation:
		// EQ_BROAD: 100.0000 * 1.005857841 = 100.5857841 -> 100.5858
		// EQ_MIDCAP: 80.0000 * 1.00292104346 = 80.2336834768 -> 80.2337
		if tIdx == 1 {
			pBroad, _ := nextSnap.Price(domain.AssetBroadMarketEquity)
			pMid, _ := nextSnap.Price(domain.AssetMidCapEquity)
			if !pBroad.Price.Amount.Equal(decimal.RequireFromString("100.5858")) {
				t.Fatalf("tick 1 EQ_BROAD price = %s, want 100.5858", pBroad.Price.Amount)
			}
			if !pMid.Price.Amount.Equal(decimal.RequireFromString("80.2337")) {
				t.Fatalf("tick 1 EQ_MIDCAP price = %s, want 80.2337", pMid.Price.Amount)
			}
		}

		pCash, err := nextSnap.Price(domain.AssetCashINR)
		if err != nil || !pCash.Price.Amount.Equal(decimal.RequireFromString("1.0000")) {
			t.Fatalf("tick %d CASH_INR = (%+v, %v), want 1.0000", tIdx, pCash, err)
		}
		cur = nextSnap
	}

	// Verify subsequent ticks allow positive prices < 10.0000 INR (>= 0.0001 INR) cleanly.
	belowTen := DefaultInitialPrices()
	belowTen[domain.AssetMidCapEquity] = domain.NewINR(decimal.RequireFromString("7.2610"))
	streamsSub := NewPRNGStreams(42)
	trSub, _ := GenerateTickReturns(RegimeNormal, 1, params, streamsSub.Factors, streamsSub.Idio)
	if _, err := AdvancePrices(belowTen, trSub); err != nil {
		t.Fatalf("AdvancePrices with post-crash sub-10.0000 tradable price failed: %v", err)
	}
}

func TestSnapshotImmutabilityAndDefensiveCopies(t *testing.T) {
	ts0, _ := TimestampForTick(DefaultStartYear, 0)
	initMap := DefaultInitialPrices()
	mpInput := make(map[domain.AssetID]domain.MarketPrice, len(initMap))
	for id, m := range initMap {
		mpInput[id] = domain.MarketPrice{AssetID: id, Tick: 0, Price: m}
	}
	retInput := defaultZeroReturnsForRegime(RegimeNormal)

	snap, err := NewMarketSnapshot(SnapshotInput{
		Tick:        0,
		Timestamp:   ts0,
		Regime:      RegimeNormal,
		Prices:      mpInput,
		Returns:     retInput,
		Seed:        20261204,
		ScenarioID:  "defensive-test",
		PRNGVersion: PRNGAlgorithmVersion,
	})
	if err != nil {
		t.Fatalf("NewMarketSnapshot error: %v", err)
	}

	// 1. Mutate caller input maps after construction.
	mpInput[domain.AssetBroadMarketEquity] = domain.MarketPrice{
		AssetID: domain.AssetBroadMarketEquity,
		Tick:    0,
		Price:   domain.NewINR(decimal.NewFromInt(99999)),
	}
	retInput[domain.AssetBroadMarketEquity] = AssetReturnResult{
		AssetID: domain.AssetBroadMarketEquity,
		Regime:  RegimeNormal,
		Return:  decimal.NewFromInt(1),
	}

	// 2. Mutate returned maps and slices from accessors.
	pMap := snap.PricesMap()
	pMap[domain.AssetBroadMarketEquity] = domain.MarketPrice{}
	pSlice := snap.OrderedPrices()
	pSlice[0].Price = domain.NewINR(decimal.NewFromInt(1))

	rMap := snap.ReturnsMap()
	rMap[domain.AssetBroadMarketEquity] = AssetReturnResult{Return: decimal.NewFromInt(5)}
	rSlice := snap.OrderedReturns()
	rSlice[0].Return = decimal.NewFromInt(5)

	// Snapshot state must remain untouched.
	gotP, err := snap.Price(domain.AssetBroadMarketEquity)
	if err != nil || !gotP.Price.Amount.Equal(decimal.RequireFromString("100.0000")) {
		t.Fatalf("snapshot price mutated via defensive copy leak: (%+v, %v)", gotP, err)
	}
	gotR, err := snap.AssetReturn(domain.AssetBroadMarketEquity)
	if err != nil || !gotR.Return.IsZero() {
		t.Fatalf("snapshot return mutated via defensive copy leak: (%+v, %v)", gotR, err)
	}

	// Canonical ordering preserved in OrderedPrices() and OrderedReturns().
	universe := domain.DefaultUniverse()
	freshPrices := snap.OrderedPrices()
	freshReturns := snap.OrderedReturns()
	for i, asset := range universe {
		if freshPrices[i].AssetID != asset.ID || freshReturns[i].AssetID != asset.ID {
			t.Fatalf("ordering mismatch at %d: price=%s return=%s want=%s",
				i, freshPrices[i].AssetID, freshReturns[i].AssetID, asset.ID)
		}
	}
}

func TestSnapshotConsistencyAndEquality(t *testing.T) {
	var zeroSnap MarketSnapshot
	if err := zeroSnap.Validate(); !errors.Is(err, ErrSnapshotUninitialized) {
		t.Fatalf("zeroSnap.Validate() = %v, want ErrSnapshotUninitialized", err)
	}
	if _, err := zeroSnap.Price(domain.AssetBroadMarketEquity); !errors.Is(err, ErrSnapshotUninitialized) {
		t.Fatalf("zeroSnap.Price() = %v, want ErrSnapshotUninitialized", err)
	}
	if _, err := zeroSnap.AssetReturn(domain.AssetBroadMarketEquity); !errors.Is(err, ErrSnapshotUninitialized) {
		t.Fatalf("zeroSnap.AssetReturn() = %v, want ErrSnapshotUninitialized", err)
	}
	if len(zeroSnap.OrderedPrices()) != 0 || len(zeroSnap.OrderedReturns()) != 0 {
		t.Fatal("zeroSnap OrderedPrices/OrderedReturns should be empty")
	}

	snapA, err := BuildInitialSnapshot(20261204, "eq-test", DefaultStartYear, RegimeNormal, DefaultInitialPrices())
	if err != nil {
		t.Fatalf("BuildInitialSnapshot A error: %v", err)
	}
	snapB, err := BuildInitialSnapshot(20261204, "eq-test", DefaultStartYear, RegimeNormal, DefaultInitialPrices())
	if err != nil {
		t.Fatalf("BuildInitialSnapshot B error: %v", err)
	}
	if !snapA.Equals(snapB) {
		t.Fatal("identical BuildInitialSnapshot runs failed Equals")
	}
	if snapA.Tick() != 0 || snapA.Regime() != RegimeNormal || snapA.TicksInRegime() != 0 ||
		snapA.Seed() != 20261204 || snapA.ScenarioID() != "eq-test" || snapA.PRNGVersion() != PRNGAlgorithmVersion {
		t.Fatalf("unexpected snapshot accessors: %+v", snapA)
	}
	ts0, _ := TimestampForTick(DefaultStartYear, 0)
	if !snapA.Timestamp().Equal(ts0) {
		t.Fatalf("Timestamp = %v, want %v", snapA.Timestamp(), ts0)
	}

	// Inequality checks across differing metadata/prices/returns.
	diffSeed, _ := BuildInitialSnapshot(20261205, "eq-test", DefaultStartYear, RegimeNormal, DefaultInitialPrices())
	if snapA.Equals(diffSeed) {
		t.Fatal("snapshots with differing seeds must not be equal")
	}
	diffScenario, _ := BuildInitialSnapshot(20261204, "other", DefaultStartYear, RegimeNormal, DefaultInitialPrices())
	if snapA.Equals(diffScenario) {
		t.Fatal("snapshots with differing scenarioID must not be equal")
	}
	diffRegime, _ := BuildInitialSnapshot(20261204, "eq-test", DefaultStartYear, RegimeWhipsaw, DefaultInitialPrices())
	if snapA.Equals(diffRegime) {
		t.Fatal("snapshots with differing regime must not be equal")
	}
	altPrices := DefaultInitialPrices()
	altPrices[domain.AssetBroadMarketEquity] = domain.NewINR(decimal.RequireFromString("101.0000"))
	diffPrice, _ := BuildInitialSnapshot(20261204, "eq-test", DefaultStartYear, RegimeNormal, altPrices)
	if snapA.Equals(diffPrice) {
		t.Fatal("snapshots with differing asset prices must not be equal")
	}
	if _, err := snapA.Price(domain.AssetID("NOPE")); !errors.Is(err, ErrAssetPriceMissing) {
		t.Fatalf("unknown asset Price() error = %v, want ErrAssetPriceMissing", err)
	}
}

func TestSnapshotInvalidInputsFailClosed(t *testing.T) {
	ts0, _ := TimestampForTick(DefaultStartYear, 0)
	ts1, _ := TimestampForTick(DefaultStartYear, 1)

	makeValidInput := func() SnapshotInput {
		mp := make(map[domain.AssetID]domain.MarketPrice, 8)
		for id, m := range DefaultInitialPrices() {
			mp[id] = domain.MarketPrice{AssetID: id, Tick: 0, Price: m}
		}
		return SnapshotInput{
			Tick:        0,
			Timestamp:   ts0,
			Regime:      RegimeNormal,
			Prices:      mp,
			Returns:     defaultZeroReturnsForRegime(RegimeNormal),
			Seed:        1,
			ScenarioID:  "s",
			PRNGVersion: PRNGAlgorithmVersion,
		}
	}

	assertErr := func(name string, mutate func(*SnapshotInput), want error) {
		t.Helper()
		in := makeValidInput()
		mutate(&in)
		if _, err := NewMarketSnapshot(in); !errors.Is(err, want) {
			t.Fatalf("%s error = %v, want %v", name, err, want)
		}
	}

	assertErr("negative_tick", func(i *SnapshotInput) { i.Tick = -1 }, ErrInvalidTick)
	assertErr("zero_timestamp", func(i *SnapshotInput) { i.Timestamp = time.Time{} }, ErrInvalidSnapshot)
	assertErr("invalid_regime", func(i *SnapshotInput) { i.Regime = Regime(0) }, ErrInvalidRegime)
	assertErr("tick0_nonzero_dwell", func(i *SnapshotInput) { i.TicksInRegime = 1 }, ErrInvalidSnapshot)
	assertErr("blank_scenario", func(i *SnapshotInput) { i.ScenarioID = "  " }, ErrInvalidSnapshot)
	assertErr("blank_prng_ver", func(i *SnapshotInput) { i.PRNGVersion = "" }, ErrInvalidSnapshot)
	assertErr("missing_price", func(i *SnapshotInput) { delete(i.Prices, domain.AssetGold) }, ErrInvalidSnapshot)
	assertErr("unregistered_price", func(i *SnapshotInput) {
		delete(i.Prices, domain.AssetGold)
		i.Prices[domain.AssetID("BAD")] = domain.MarketPrice{AssetID: domain.AssetID("BAD"), Tick: 0, Price: domain.NewINR(decimal.NewFromInt(10))}
	}, ErrUnknownAsset)
	assertErr("key_mismatch", func(i *SnapshotInput) {
		i.Prices[domain.AssetGold] = domain.MarketPrice{AssetID: domain.AssetBroadMarketEquity, Tick: 0, Price: domain.NewINR(decimal.NewFromInt(500))}
	}, ErrInvalidSnapshot)
	assertErr("mp_tick_mismatch", func(i *SnapshotInput) {
		mp := i.Prices[domain.AssetGold]
		mp.Tick = 1
		i.Prices[domain.AssetGold] = mp
	}, ErrInvalidSnapshot)
	assertErr("non_4dp_price", func(i *SnapshotInput) {
		mp := i.Prices[domain.AssetGold]
		mp.Price = domain.NewINR(decimal.RequireFromString("500.00001"))
		i.Prices[domain.AssetGold] = mp
	}, ErrInvalidPrice)
	assertErr("cash_not_1", func(i *SnapshotInput) {
		mp := i.Prices[domain.AssetCashINR]
		mp.Price = domain.NewINR(decimal.RequireFromString("1.0001"))
		i.Prices[domain.AssetCashINR] = mp
	}, ErrCashPriceInvariant)

	// AdvanceSnapshot invalid checks.
	snap0, _ := BuildInitialSnapshot(1, "s", DefaultStartYear, RegimeNormal, DefaultInitialPrices())
	st := NewPRNGStreams(1)
	tr, _ := GenerateTickReturns(RegimeNormal, 1, DefaultMarketModelParams(), st.Factors, st.Idio)
	if _, err := AdvanceSnapshot(MarketSnapshot{}, ts1, RegimeTickState{Tick: 1, Regime: RegimeNormal, TicksInRegime: 1}, tr); !errors.Is(err, ErrSnapshotUninitialized) {
		t.Fatalf("AdvanceSnapshot uninitialized prev = %v, want ErrSnapshotUninitialized", err)
	}
	if _, err := AdvanceSnapshot(snap0, ts0, RegimeTickState{Tick: 1, Regime: RegimeNormal, TicksInRegime: 1}, tr); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("AdvanceSnapshot non-monotonic timestamp = %v, want ErrInvalidSnapshot", err)
	}
	if _, err := AdvanceSnapshot(snap0, ts1, RegimeTickState{Tick: 2, Regime: RegimeNormal, TicksInRegime: 1}, tr); !errors.Is(err, ErrInvalidTick) {
		t.Fatalf("AdvanceSnapshot wrong tick = %v, want ErrInvalidTick", err)
	}
	if _, err := AdvanceSnapshot(snap0, ts1, RegimeTickState{Tick: 1, Regime: RegimeCrash, TicksInRegime: 1}, tr); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("AdvanceSnapshot mismatched regimeTick = %v, want ErrInvalidSnapshot", err)
	}
}

func TestSnapshotDeterministicReplayAndSeedSensitivity(t *testing.T) {
	runHorizon := func(seed uint64, ticks int) []MarketSnapshot {
		params := DefaultMarketModelParams()
		cal, _ := GenerateCalendar(DefaultStartYear, ticks)
		streams := NewPRNGStreams(seed)
		regSeries, _ := GenerateRegimeSeries(DefaultMarkovRegimeConfig(), ticks, streams.Regime)

		out := make([]MarketSnapshot, 0, ticks+1)
		cur, err := BuildInitialSnapshot(seed, "replay", DefaultStartYear, regSeries[0].Regime, DefaultInitialPrices())
		if err != nil {
			t.Fatalf("BuildInitialSnapshot seed=%d error: %v", seed, err)
		}
		out = append(out, cur)
		for tick := 1; tick <= ticks; tick++ {
			rs := regSeries[tick-1]
			tr, err := GenerateTickReturns(rs.Regime, rs.TicksInRegime, params, streams.Factors, streams.Idio)
			if err != nil {
				t.Fatalf("seed=%d tick=%d returns error: %v", seed, tick, err)
			}
			cur, err = AdvanceSnapshot(cur, cal[tick], rs, tr)
			if err != nil {
				t.Fatalf("seed=%d tick=%d advance error: %v", seed, tick, err)
			}
			out = append(out, cur)
		}
		return out
	}

	r1 := runHorizon(20261204, 20)
	r2 := runHorizon(20261204, 20)
	rOther := runHorizon(20261205, 20)

	for i := range r1 {
		if !r1[i].Equals(r2[i]) {
			t.Fatalf("replay mismatch at tick %d", i)
		}
	}
	last1 := r1[len(r1)-1]
	lastOther := rOther[len(rOther)-1]
	for _, asset := range domain.DefaultUniverse() {
		p1, _ := last1.Price(asset.ID)
		pO, _ := lastOther.Price(asset.ID)
		if !asset.Tradable {
			if !p1.Price.Amount.Equal(pO.Price.Amount) || !p1.Price.Amount.Equal(decimal.RequireFromString("1.0000")) {
				t.Fatalf("CASH_INR diverged across seeds: %s vs %s", p1.Price.Amount, pO.Price.Amount)
			}
			continue
		}
		if p1.Price.Amount.Equal(pO.Price.Amount) {
			t.Fatalf("tradable %s unexpectedly identical across seeds at tick 20: %s", asset.ID, p1.Price.Amount)
		}
	}
}

func TestAdvancePricesAndAdvanceSnapshotAtomicity(t *testing.T) {
	// Construct initial prices where GOLD is 1.0000 in prevPrices (valid post-Tick-0 price map)
	// and crafting TickReturns so EQ_BROAD..BOND_CORP_HG succeed while GOLD fails with R = -0.99995.
	prevPrices := map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(decimal.RequireFromString("100.0000")),
		domain.AssetLargeCapEquity:    domain.NewINR(decimal.RequireFromString("150.0000")),
		domain.AssetMidCapEquity:      domain.NewINR(decimal.RequireFromString("80.0000")),
		domain.AssetShortGovBond:      domain.NewINR(decimal.RequireFromString("100.0000")),
		domain.AssetMediumGovBond:     domain.NewINR(decimal.RequireFromString("100.0000")),
		domain.AssetHighGradeCorpBond: domain.NewINR(decimal.RequireFromString("100.0000")),
		domain.AssetGold:              domain.NewINR(decimal.RequireFromString("1.0000")),
		domain.AssetCashINR:           domain.NewINR(decimal.RequireFromString("1.0000")),
	}
	prevSnapshotBefore := make(map[domain.AssetID]domain.Money, len(prevPrices))
	for k, v := range prevPrices {
		prevSnapshotBefore[k] = v
	}

	// Build a valid TickReturns, then inject fatal underflow return for GOLD (last tradable asset in DefaultUniverse).
	streams := NewPRNGStreams(20261204)
	goodTR, err := GenerateTickReturns(RegimeCrash, 1, DefaultMarketModelParams(), streams.Factors, streams.Idio)
	if err != nil {
		t.Fatalf("GenerateTickReturns error: %v", err)
	}
	goodTR.byAsset[domain.AssetGold] = AssetReturnResult{
		AssetID: domain.AssetGold,
		Regime:  RegimeCrash,
		Return:  decimal.RequireFromString("-0.99995"), // 1.0000 * 0.00005 = 0.00005 -> rounds to 0.0000
	}

	nextPrices, err := AdvancePrices(prevPrices, goodTR)
	if !errors.Is(err, ErrGeneratedPriceNonPositive) {
		t.Fatalf("AdvancePrices error = %v, want ErrGeneratedPriceNonPositive", err)
	}
	if nextPrices != nil {
		t.Fatal("AdvancePrices returned non-nil map on error")
	}
	// Atomicity check 1: caller's prevPrices map must remain 100% untouched.
	for id, wantM := range prevSnapshotBefore {
		if !prevPrices[id].Amount.Equal(wantM.Amount) {
			t.Fatalf("prevPrices[%s] mutated on failed update: got %s, want %s", id, prevPrices[id].Amount, wantM.Amount)
		}
	}

	// Atomicity check 2: AdvanceSnapshot on a valid Tick 0 snapshot (with tiny GOLD tick-0? Use NewMarketSnapshot with 1.0000 GOLD at tick 1)
	ts1, _ := TimestampForTick(DefaultStartYear, 1)
	ts2, _ := TimestampForTick(DefaultStartYear, 2)
	mp1 := make(map[domain.AssetID]domain.MarketPrice, 8)
	for id, m := range prevPrices {
		mp1[id] = domain.MarketPrice{AssetID: id, Tick: 1, Price: m}
	}
	snap1, err := NewMarketSnapshot(SnapshotInput{
		Tick:          1,
		Timestamp:     ts1,
		Regime:        RegimeCrash,
		TicksInRegime: 1,
		Factors:       CommonFactorShocks{Regime: RegimeCrash, TicksInRegime: 1},
		Prices:        mp1,
		Returns:       defaultZeroReturnsForRegime(RegimeCrash),
		Seed:          1,
		ScenarioID:    "atomicity",
		PRNGVersion:   PRNGAlgorithmVersion,
	})
	if err != nil {
		t.Fatalf("NewMarketSnapshot tick 1 error: %v", err)
	}
	snap1Copy, _ := NewMarketSnapshot(SnapshotInput{
		Tick:          1,
		Timestamp:     ts1,
		Regime:        RegimeCrash,
		TicksInRegime: 1,
		Factors:       CommonFactorShocks{Regime: RegimeCrash, TicksInRegime: 1},
		Prices:        mp1,
		Returns:       defaultZeroReturnsForRegime(RegimeCrash),
		Seed:          1,
		ScenarioID:    "atomicity",
		PRNGVersion:   PRNGAlgorithmVersion,
	})
	if _, err := AdvanceSnapshot(snap1, ts2, RegimeTickState{Tick: 2, Regime: RegimeCrash, TicksInRegime: 1}, goodTR); !errors.Is(err, ErrGeneratedPriceNonPositive) {
		t.Fatalf("AdvanceSnapshot failing underflow error = %v, want ErrGeneratedPriceNonPositive", err)
	}
	if !snap1.Equals(snap1Copy) {
		t.Fatal("failed AdvanceSnapshot modified previous snapshot")
	}
}

func TestSnapshotConcurrentIndependentProgression(t *testing.T) {
	const workers = 12
	const ticks = 30
	params := DefaultMarketModelParams()
	cal, _ := GenerateCalendar(DefaultStartYear, ticks)

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := range workers {
		seed := uint64(8000 + w*31)
		wg.Add(1)
		go func(masterSeed uint64) {
			defer wg.Done()
			run := func() MarketSnapshot {
				st := NewPRNGStreams(masterSeed)
				rs, _ := GenerateRegimeSeries(DefaultMarkovRegimeConfig(), ticks, st.Regime)
				cur, _ := BuildInitialSnapshot(masterSeed, "concurrent", DefaultStartYear, rs[0].Regime, DefaultInitialPrices())
				for tk := 1; tk <= ticks; tk++ {
					tr, _ := GenerateTickReturns(rs[tk-1].Regime, rs[tk-1].TicksInRegime, params, st.Factors, st.Idio)
					cur, _ = AdvanceSnapshot(cur, cal[tk], rs[tk-1], tr)
				}
				return cur
			}
			a := run()
			b := run()
			if !a.Equals(b) {
				errs <- errors.New("concurrent snapshot progression mismatch")
			}
		}(seed)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent worker error: %v", err)
		}
	}
}
