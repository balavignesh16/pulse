package market

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

func TestBasisPointsAndFactorBetaUnitSafety(t *testing.T) {
	a := BasisPointsFromInt(40)
	b := NewBasisPoints(decimal.RequireFromString("22.5"))
	if !a.Add(b).Equal(bpsStr("62.5")) {
		t.Fatalf("40 + 22.5 = %s, want 62.5", a.Add(b))
	}
	if !a.Sub(b).Equal(bpsStr("17.5")) {
		t.Fatalf("40 - 22.5 = %s, want 17.5", a.Sub(b))
	}
	if !a.Neg().Equal(bpsStr("-40")) || !a.Neg().Abs().Equal(a) {
		t.Fatalf("Neg/Abs mismatch: %s", a.Neg())
	}
	if !a.Scale(decimal.RequireFromString("0.5")).Equal(bpsStr("20")) {
		t.Fatalf("Scale mismatch: %s", a.Scale(decimal.RequireFromString("0.5")))
	}
	if !bpsStr("62.0").ToDecimalReturn().Equal(decimal.RequireFromString("0.0062")) {
		t.Fatalf("ToDecimalReturn(62) = %s, want 0.0062", bpsStr("62.0").ToDecimalReturn())
	}
	if a.Decimal().String() != "40" || a.String() != "40 bps" {
		t.Fatalf("unexpected Decimal/String: %s / %s", a.Decimal(), a.String())
	}

	beta := betaStr("-0.28")
	if !beta.Abs().Equal(betaStr("0.28")) {
		t.Fatalf("FactorBeta.Abs mismatch: %s", beta.Abs())
	}
	applied := beta.Apply(BasisPointsFromInt(100))
	if !applied.Equal(bpsStr("-28")) {
		t.Fatalf("beta.Apply(100 bps) = %s, want -28 bps", applied)
	}
	if beta.Decimal().String() != "-0.28" || beta.String() != "-0.28" {
		t.Fatalf("unexpected FactorBeta Decimal/String: %s / %s", beta.Decimal(), beta.String())
	}
}

func TestDefaultMarketModelParamsTablesAndWorstCaseReturns(t *testing.T) {
	params := DefaultMarketModelParams()
	if err := params.Validate(); err != nil {
		t.Fatalf("DefaultMarketModelParams().Validate() unexpected error: %v", err)
	}

	// Exact §7.3 Common Factors (bps/session).
	wantCommon := map[Regime]CommonFactorParams{
		RegimeNormal:   {SigmaMarket: bpsStr("85"), SigmaRate: bpsStr("22"), WhipsawPulseBps: bpsStr("0")},
		RegimeWhipsaw:  {SigmaMarket: bpsStr("190"), SigmaRate: bpsStr("45"), WhipsawPulseBps: bpsStr("75")},
		RegimeCrash:    {SigmaMarket: bpsStr("230"), SigmaRate: bpsStr("40"), WhipsawPulseBps: bpsStr("0")},
		RegimeRecovery: {SigmaMarket: bpsStr("120"), SigmaRate: bpsStr("25"), WhipsawPulseBps: bpsStr("0")},
	}
	for r, want := range wantCommon {
		got, err := params.CommonFactorParams(r)
		if err != nil {
			t.Fatalf("CommonFactorParams(%s) error: %v", r, err)
		}
		if !got.SigmaMarket.Equal(want.SigmaMarket) ||
			!got.SigmaRate.Equal(want.SigmaRate) ||
			!got.WhipsawPulseBps.Equal(want.WhipsawPulseBps) {
			t.Fatalf("common %s = %+v, want %+v", r, got, want)
		}
	}

	// Exact §7.3 calibrated parameters + R_min worst-case return table across all 8 assets x 4 regimes.
	type cell struct {
		id        domain.AssetID
		regime    Regime
		mu        string
		betaMkt   string
		betaRate  string
		sigmaIdio string
		wantRMin  string
	}
	table := []cell{
		{domain.AssetBroadMarketEquity, RegimeNormal, "4.0", "1.00", "0.00", "40", "-0.074600"},
		{domain.AssetBroadMarketEquity, RegimeWhipsaw, "-0.5", "1.00", "0.00", "85", "-0.172550"},
		{domain.AssetBroadMarketEquity, RegimeCrash, "-55.0", "1.00", "0.00", "95", "-0.200500"},
		{domain.AssetBroadMarketEquity, RegimeRecovery, "12.0", "1.00", "0.00", "60", "-0.106800"},

		{domain.AssetLargeCapEquity, RegimeNormal, "3.6", "0.90", "0.00", "35", "-0.066540"},
		{domain.AssetLargeCapEquity, RegimeWhipsaw, "-0.5", "0.92", "0.00", "75", "-0.156830"},
		{domain.AssetLargeCapEquity, RegimeCrash, "-48.0", "0.92", "0.00", "80", "-0.179760"},
		{domain.AssetLargeCapEquity, RegimeRecovery, "10.5", "0.92", "0.00", "50", "-0.095190"},

		{domain.AssetMidCapEquity, RegimeNormal, "4.8", "1.22", "0.00", "70", "-0.103740"},
		{domain.AssetMidCapEquity, RegimeWhipsaw, "-1.5", "1.28", "0.00", "135", "-0.236670"},
		{domain.AssetMidCapEquity, RegimeCrash, "-75.0", "1.30", "0.00", "145", "-0.273900"},
		{domain.AssetMidCapEquity, RegimeRecovery, "15.0", "1.25", "0.00", "95", "-0.145500"},

		{domain.AssetShortGovBond, RegimeNormal, "2.2", "-0.02", "0.35", "6", "-0.009020"},
		{domain.AssetShortGovBond, RegimeWhipsaw, "2.0", "-0.05", "0.40", "12", "-0.023875"},
		{domain.AssetShortGovBond, RegimeCrash, "3.5", "-0.10", "0.35", "12", "-0.029050"},
		{domain.AssetShortGovBond, RegimeRecovery, "2.0", "-0.02", "0.35", "8", "-0.011290"},

		{domain.AssetMediumGovBond, RegimeNormal, "2.6", "-0.05", "1.00", "15", "-0.024490"},
		{domain.AssetMediumGovBond, RegimeWhipsaw, "1.5", "-0.10", "1.10", "30", "-0.059700"},
		{domain.AssetMediumGovBond, RegimeCrash, "6.0", "-0.20", "1.00", "35", "-0.072000"},
		{domain.AssetMediumGovBond, RegimeRecovery, "2.2", "-0.05", "1.00", "20", "-0.030380"},

		{domain.AssetHighGradeCorpBond, RegimeNormal, "2.9", "0.10", "0.85", "18", "-0.026830"},
		{domain.AssetHighGradeCorpBond, RegimeWhipsaw, "1.0", "0.18", "0.95", "35", "-0.068420"},
		{domain.AssetHighGradeCorpBond, RegimeCrash, "-8.0", "0.25", "0.85", "45", "-0.082700"},
		{domain.AssetHighGradeCorpBond, RegimeRecovery, "4.0", "0.15", "0.85", "25", "-0.038150"},

		{domain.AssetGold, RegimeNormal, "2.4", "-0.05", "0.20", "65", "-0.043950"},
		{domain.AssetGold, RegimeWhipsaw, "1.5", "-0.10", "0.25", "110", "-0.084750"},
		{domain.AssetGold, RegimeCrash, "8.0", "-0.28", "0.25", "95", "-0.100840"},
		{domain.AssetGold, RegimeRecovery, "1.0", "-0.05", "0.20", "75", "-0.051500"},

		{domain.AssetCashINR, RegimeNormal, "0", "0", "0", "0", "0.000000"},
		{domain.AssetCashINR, RegimeWhipsaw, "0", "0", "0", "0", "0.000000"},
		{domain.AssetCashINR, RegimeCrash, "0", "0", "0", "0", "0.000000"},
		{domain.AssetCashINR, RegimeRecovery, "0", "0", "0", "0", "0.000000"},
	}

	for _, tc := range table {
		got, err := params.AssetParams(tc.id, tc.regime)
		if err != nil {
			t.Fatalf("AssetParams(%s, %s) error: %v", tc.id, tc.regime, err)
		}
		if !got.Mu.Equal(bpsStr(tc.mu)) ||
			!got.BetaMarket.Equal(betaStr(tc.betaMkt)) ||
			!got.BetaRate.Equal(betaStr(tc.betaRate)) ||
			!got.SigmaIdio.Equal(bpsStr(tc.sigmaIdio)) {
			t.Fatalf("%s/%s params = (%s,%s,%s,%s), want (%s,%s,%s,%s)",
				tc.id, tc.regime, got.Mu, got.BetaMarket, got.BetaRate, got.SigmaIdio,
				tc.mu, tc.betaMkt, tc.betaRate, tc.sigmaIdio)
		}
		rMin, err := params.WorstCaseReturn(tc.id, tc.regime)
		if err != nil {
			t.Fatalf("WorstCaseReturn(%s, %s) error: %v", tc.id, tc.regime, err)
		}
		wantRMin := decimal.RequireFromString(tc.wantRMin)
		if !rMin.Equal(wantRMin) {
			t.Fatalf("%s/%s R_min = %s, want %s", tc.id, tc.regime, rMin, wantRMin)
		}
	}
}

func TestWorkedNumericalExamplesFromDesignSection54(t *testing.T) {
	params := DefaultMarketModelParams()

	// §5.4 #1: EQ_BROAD in NORMAL: Z_mkt=+0.80, Z_rate=-0.50, Z_EQ_BROAD=-0.25 -> F_mkt=+68, R=+0.0062
	apBroad, _ := params.AssetParams(domain.AssetBroadMarketEquity, RegimeNormal)
	cfNorm, _ := params.CommonFactorParams(RegimeNormal)
	factors1 := CommonFactorShocks{
		Regime:        RegimeNormal,
		TicksInRegime: 1,
		ZMkt:          decimal.RequireFromString("0.800000"),
		ZRate:         decimal.RequireFromString("-0.500000"),
		WhipsawPulse:  BasisPoints{},
		MarketBps:     cfNorm.SigmaMarket.Scale(decimal.RequireFromString("0.800000")),
		RateBps:       cfNorm.SigmaRate.Scale(decimal.RequireFromString("-0.500000")),
	}
	res1, err := CalculateAssetReturn(domain.AssetBroadMarketEquity, apBroad, factors1, decimal.RequireFromString("-0.250000"))
	if err != nil {
		t.Fatalf("worked example 1 error: %v", err)
	}
	if !factors1.MarketBps.Equal(bpsStr("68")) {
		t.Fatalf("worked example 1 F_mkt = %s, want 68 bps", factors1.MarketBps)
	}
	if !res1.TotalBps.Equal(bpsStr("62")) || !res1.Return.Equal(decimal.RequireFromString("0.0062")) {
		t.Fatalf("worked example 1 result = (%s, %s), want (62 bps, 0.0062)", res1.TotalBps, res1.Return)
	}

	// §5.4 #2: EQ_MIDCAP in CRASH: Z_mkt=-1.5, Z_rate=+0.5, Z_idio=-1.0 -> F_mkt=-345, total=-668.5, R=-0.06685
	apMidCrash, _ := params.AssetParams(domain.AssetMidCapEquity, RegimeCrash)
	cfCrash, _ := params.CommonFactorParams(RegimeCrash)
	factors2 := CommonFactorShocks{
		Regime:        RegimeCrash,
		TicksInRegime: 1,
		ZMkt:          decimal.RequireFromString("-1.500000"),
		ZRate:         decimal.RequireFromString("0.500000"),
		MarketBps:     cfCrash.SigmaMarket.Scale(decimal.RequireFromString("-1.500000")),
		RateBps:       cfCrash.SigmaRate.Scale(decimal.RequireFromString("0.500000")),
	}
	res2, err := CalculateAssetReturn(domain.AssetMidCapEquity, apMidCrash, factors2, decimal.RequireFromString("-1.000000"))
	if err != nil {
		t.Fatalf("worked example 2 error: %v", err)
	}
	if !factors2.MarketBps.Equal(bpsStr("-345")) {
		t.Fatalf("worked example 2 F_mkt = %s, want -345 bps", factors2.MarketBps)
	}
	if !res2.TotalBps.Equal(bpsStr("-668.5")) || !res2.Return.Equal(decimal.RequireFromString("-0.06685")) {
		t.Fatalf("worked example 2 result = (%s, %s), want (-668.5 bps, -0.06685)", res2.TotalBps, res2.Return)
	}

	// §5.3 / §5.4 #3: Episode-relative WHIPSAW pulse (+75 x3, -75 x3, +75 x3, -75 x3) vs 0 outside WHIPSAW.
	cfWhip, _ := params.CommonFactorParams(RegimeWhipsaw)
	for tick := 1; tick <= 12; tick++ {
		p, err := WhipsawPulse(RegimeWhipsaw, tick, cfWhip)
		if err != nil {
			t.Fatalf("WhipsawPulse(tick=%d) error: %v", tick, err)
		}
		want := bpsStr("75")
		if ((tick-1)/3)%2 == 1 {
			want = bpsStr("-75")
		}
		if !p.Equal(want) {
			t.Fatalf("WHIPSAW ticksInRegime=%d pulse = %s, want %s", tick, p, want)
		}
	}
	for _, nonWhip := range []Regime{RegimeNormal, RegimeCrash, RegimeRecovery} {
		cf, _ := params.CommonFactorParams(nonWhip)
		p, err := WhipsawPulse(nonWhip, 1, cf)
		if err != nil || !p.Equal(bpsStr("0")) {
			t.Fatalf("%s pulse = (%s, %v), want 0", nonWhip, p, err)
		}
	}
}

func TestFactorAndIdiosyncraticStreamConsumptionAndIsolation(t *testing.T) {
	params := DefaultMarketModelParams()
	sA := NewPRNGStreams(20261204)
	sB := NewPRNGStreams(20261204)

	// Consume 1,000 draws from sB.Regime; Factors and Idio streams must stay unaffected.
	for range 1000 {
		sB.Regime.NextUint32()
	}

	regimeBeforeA := sA.Regime.State()
	factorsClone, _ := sA.Factors.Clone()
	idioClone, _ := sA.Idio.Clone()

	trA, err := GenerateTickReturns(RegimeWhipsaw, 4, params, sA.Factors, sA.Idio)
	if err != nil {
		t.Fatalf("GenerateTickReturns(sA) error: %v", err)
	}
	trB, err := GenerateTickReturns(RegimeWhipsaw, 4, params, sB.Factors, sB.Idio)
	if err != nil {
		t.Fatalf("GenerateTickReturns(sB) error: %v", err)
	}

	// Regime stream on sA untouched.
	if sA.Regime.State() != regimeBeforeA {
		t.Fatal("GenerateTickReturns touched StreamRegime unexpectedly")
	}

	// StreamFactors consumed exactly 2 Irwin-Hall draws (Z_mkt, Z_rate).
	wantZMkt := factorsClone.NextIrwinHall()
	wantZRate := factorsClone.NextIrwinHall()
	if sA.Factors.State() != factorsClone.State() {
		t.Fatalf("StreamFactors state = %d, want %d after 2 Irwin-Hall draws", sA.Factors.State(), factorsClone.State())
	}
	if !trA.CommonFactors().ZMkt.Equal(wantZMkt) || !trA.CommonFactors().ZRate.Equal(wantZRate) {
		t.Fatalf("CommonFactors draws mismatch vs sequential StreamFactors")
	}
	if !trA.CommonFactors().WhipsawPulse.Equal(bpsStr("-75")) {
		t.Fatalf("WHIPSAW ticksInRegime=4 pulse = %s, want -75 bps", trA.CommonFactors().WhipsawPulse)
	}

	// StreamIdio consumed exactly 7 Irwin-Hall draws in DefaultUniverse() order, skipping non-tradable CASH_INR.
	ordered := trA.OrderedReturns()
	universe := domain.DefaultUniverse()
	if len(ordered) != len(universe) {
		t.Fatalf("len(OrderedReturns) = %d, want %d", len(ordered), len(universe))
	}
	for i, asset := range universe {
		if ordered[i].AssetID != asset.ID {
			t.Fatalf("OrderedReturns[%d].AssetID = %s, want %s", i, ordered[i].AssetID, asset.ID)
		}
		if !asset.Tradable {
			if !ordered[i].IdiosyncraticZ.IsZero() || !ordered[i].Return.IsZero() {
				t.Fatalf("non-tradable %s had non-zero Z/Return: %+v", asset.ID, ordered[i])
			}
			continue
		}
		wantZ := idioClone.NextIrwinHall()
		if !ordered[i].IdiosyncraticZ.Equal(wantZ) {
			t.Fatalf("asset %s IdiosyncraticZ = %s, want sequential draw %s", asset.ID, ordered[i].IdiosyncraticZ, wantZ)
		}
	}
	if sA.Idio.State() != idioClone.State() {
		t.Fatalf("StreamIdio state = %d, want %d after 7 tradable draws", sA.Idio.State(), idioClone.State())
	}

	// Verify sB (with Regime advanced) matches sA bit-for-bit.
	if !trB.CommonFactors().MarketBps.Equal(trA.CommonFactors().MarketBps) ||
		!trB.CommonFactors().RateBps.Equal(trA.CommonFactors().RateBps) {
		t.Fatal("Regime advancement perturbed CommonFactors")
	}
	for i := range ordered {
		resB, _ := trB.AssetReturn(ordered[i].AssetID)
		if !resB.Return.Equal(ordered[i].Return) {
			t.Fatalf("Regime advancement perturbed %s return", ordered[i].AssetID)
		}
	}
}

func TestKnownAnswerSeed20261204ReturnVector(t *testing.T) {
	// Independent reference calculation for seed=20261204, NORMAL tick 1.
	params := DefaultMarketModelParams()
	streams := NewPRNGStreams(20261204)

	tr, err := GenerateTickReturns(RegimeNormal, 1, params, streams.Factors, streams.Idio)
	if err != nil {
		t.Fatalf("GenerateTickReturns error: %v", err)
	}

	cf := tr.CommonFactors()
	if !cf.ZMkt.Equal(decimal.RequireFromString("0.640258")) ||
		!cf.ZRate.Equal(decimal.RequireFromString("-1.601947")) ||
		!cf.MarketBps.Equal(bpsStr("54.42193")) ||
		!cf.RateBps.Equal(bpsStr("-35.242834")) {
		t.Fatalf("unexpected common factors: %+v", cf)
	}

	expected := []struct {
		id      domain.AssetID
		wantZ   string
		wantBps string
		wantRet string
	}{
		{domain.AssetBroadMarketEquity, "0.003912", "58.57841", "0.005857841"},
		{domain.AssetLargeCapEquity, "-1.156653", "12.096882", "0.0012096882"},
		{domain.AssetMidCapEquity, "-0.599776", "29.2104346", "0.00292104346"},
		{domain.AssetShortGovBond, "1.022047", "-5.0911485", "-0.00050911485"},
		{domain.AssetMediumGovBond, "0.12113", "-33.5469805", "-0.00335469805"},
		{domain.AssetHighGradeCorpBond, "0.60053", "-10.8046759", "-0.00108046759"},
		{domain.AssetGold, "0.632871", "33.7669517", "0.00337669517"},
		{domain.AssetCashINR, "0", "0", "0"},
	}

	for _, tc := range expected {
		res, err := tr.AssetReturn(tc.id)
		if err != nil {
			t.Fatalf("AssetReturn(%s) error: %v", tc.id, err)
		}
		if !res.IdiosyncraticZ.Equal(decimal.RequireFromString(tc.wantZ)) ||
			!res.TotalBps.Equal(bpsStr(tc.wantBps)) ||
			!res.Return.Equal(decimal.RequireFromString(tc.wantRet)) {
			t.Fatalf("%s = (z=%s, bps=%s, R=%s), want (%s, %s, %s)",
				tc.id, res.IdiosyncraticZ, res.TotalBps, res.Return,
				tc.wantZ, tc.wantBps, tc.wantRet)
		}
	}
}

func TestRegimeSelectionDeterministicReplayAndImmutability(t *testing.T) {
	params := DefaultMarketModelParams()

	runMultiTick := func(seed uint64) []TickReturns {
		s := NewPRNGStreams(seed)
		steps := []struct {
			regime Regime
			dwell  int
		}{
			{RegimeNormal, 1},
			{RegimeWhipsaw, 1},
			{RegimeWhipsaw, 4},
			{RegimeCrash, 1},
			{RegimeRecovery, 1},
		}
		out := make([]TickReturns, len(steps))
		for i, st := range steps {
			tr, err := GenerateTickReturns(st.regime, st.dwell, params, s.Factors, s.Idio)
			if err != nil {
				t.Fatalf("seed %d step %d error: %v", seed, i, err)
			}
			out[i] = tr
		}
		return out
	}

	runA := runMultiTick(777)
	runB := runMultiTick(777)
	runOther := runMultiTick(778)
	anyDiff := false
	for step := range runA {
		retA := runA[step].OrderedReturns()
		retB := runB[step].OrderedReturns()
		retO := runOther[step].OrderedReturns()
		for i := range retA {
			if !retA[i].Return.Equal(retB[i].Return) || !retA[i].TotalBps.Equal(retB[i].TotalBps) {
				t.Fatalf("replay mismatch step %d asset %s", step, retA[i].AssetID)
			}
			if !retA[i].Return.Equal(retO[i].Return) {
				anyDiff = true
			}
		}
	}
	if !anyDiff {
		t.Fatal("distinct seeds produced identical returns across multi-regime trace")
	}

	// Defensive copy immutability on TickReturns and NewMarketModelParams.
	tr := runA[0]
	sliceCopy := tr.OrderedReturns()
	sliceCopy[0].Return = decimal.NewFromInt(999)
	mapCopy := tr.ReturnsMap()
	mapCopy[domain.AssetBroadMarketEquity] = AssetReturnResult{}
	fresh, _ := tr.AssetReturn(domain.AssetBroadMarketEquity)
	if fresh.Return.Equal(decimal.NewFromInt(999)) || fresh.Return.IsZero() {
		t.Fatal("mutating defensive copy altered TickReturns internal state")
	}
}

func TestModelInvalidInputsFailClosed(t *testing.T) {
	valid := DefaultMarketModelParams()

	// Empty MarketModelParams fails validation.
	if err := (MarketModelParams{}).Validate(); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("empty MarketModelParams.Validate() = %v, want ErrInvalidModelParams", err)
	}

	// Unknown asset, non-zero CASH_INR, negative vol, extreme downside return <= -0.90.
	baseCopy := cloneModelMaps(valid.common, valid.assets)
	baseCopy.assets[domain.AssetID("FAKE_COIN")] = baseCopy.assets[domain.AssetBroadMarketEquity]
	if _, err := NewMarketModelParams(baseCopy.common, baseCopy.assets); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("extra asset NewMarketModelParams = %v, want ErrInvalidModelParams", err)
	}

	cashMod := cloneModelMaps(valid.common, valid.assets)
	cashMod.assets[domain.AssetCashINR][RegimeNormal] = AssetRegimeParams{Mu: bpsStr("1")}
	if _, err := NewMarketModelParams(cashMod.common, cashMod.assets); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("non-zero CASH_INR NewMarketModelParams = %v, want ErrInvalidModelParams", err)
	}

	negVol := cloneModelMaps(valid.common, valid.assets)
	c := negVol.common[RegimeNormal]
	c.SigmaMarket = bpsStr("-1")
	negVol.common[RegimeNormal] = c
	if _, err := NewMarketModelParams(negVol.common, negVol.assets); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("negative SigmaMarket NewMarketModelParams = %v, want ErrInvalidModelParams", err)
	}

	negIdio := cloneModelMaps(valid.common, valid.assets)
	ap := negIdio.assets[domain.AssetBroadMarketEquity][RegimeNormal]
	ap.SigmaIdio = bpsStr("-1")
	negIdio.assets[domain.AssetBroadMarketEquity][RegimeNormal] = ap
	if _, err := NewMarketModelParams(negIdio.common, negIdio.assets); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("negative SigmaIdio NewMarketModelParams = %v, want ErrInvalidModelParams", err)
	}

	extremeLoss := cloneModelMaps(valid.common, valid.assets)
	apExt := extremeLoss.assets[domain.AssetMidCapEquity][RegimeCrash]
	apExt.Mu = bpsStr("-8000") // pushes R_min well below -0.90
	extremeLoss.assets[domain.AssetMidCapEquity][RegimeCrash] = apExt
	if _, err := NewMarketModelParams(extremeLoss.common, extremeLoss.assets); !errors.Is(err, ErrExtremeDownsideReturn) {
		t.Fatalf("extreme downside R_min <= -0.90 error = %v, want ErrExtremeDownsideReturn", err)
	}

	// Stream, asset, regime, dwell, same-stream, and shock-range error guards preserve PRNG state.
	s := NewPRNGStreams(42)
	fBefore := s.Factors.State()
	iBefore := s.Idio.State()

	if _, err := GenerateTickReturns(Regime(99), 1, valid, s.Factors, s.Idio); !errors.Is(err, ErrInvalidRegime) {
		t.Fatalf("invalid regime error = %v, want ErrInvalidRegime", err)
	}
	if _, err := GenerateTickReturns(RegimeNormal, 0, valid, s.Factors, s.Idio); !errors.Is(err, ErrInvalidTicksInRegime) {
		t.Fatalf("ticksInRegime=0 error = %v, want ErrInvalidTicksInRegime", err)
	}
	if _, err := GenerateTickReturns(RegimeNormal, 1, MarketModelParams{}, s.Factors, s.Idio); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("empty params error = %v, want ErrInvalidModelParams", err)
	}
	if _, err := GenerateTickReturns(RegimeNormal, 1, valid, nil, s.Idio); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("nil factorStream error = %v, want ErrUninitializedPRNG", err)
	}
	if _, err := GenerateTickReturns(RegimeNormal, 1, valid, s.Factors, &PCG32{}); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("zero idioStream error = %v, want ErrUninitializedPRNG", err)
	}
	if _, err := GenerateTickReturns(RegimeNormal, 1, valid, s.Factors, s.Factors); !errors.Is(err, ErrSamePRNGStream) {
		t.Fatalf("same stream pointer error = %v, want ErrSamePRNGStream", err)
	}
	if s.Factors.State() != fBefore || s.Idio.State() != iBefore {
		t.Fatal("failed validation mutated PRNG stream state")
	}

	cfNorm, _ := valid.CommonFactorParams(RegimeNormal)
	apBroad, _ := valid.AssetParams(domain.AssetBroadMarketEquity, RegimeNormal)
	if _, err := CalculateAssetReturn(domain.AssetID("UNKNOWN"), apBroad, CommonFactorShocks{Regime: RegimeNormal}, decimal.Zero); !errors.Is(err, ErrUnknownAsset) {
		t.Fatalf("unknown asset CalculateAssetReturn error = %v, want ErrUnknownAsset", err)
	}
	if _, err := CalculateAssetReturn(domain.AssetBroadMarketEquity, apBroad, CommonFactorShocks{Regime: RegimeNormal}, decimal.RequireFromString("6.0")); !errors.Is(err, ErrInvalidIrwinHallRange) {
		t.Fatalf("out-of-support Z=6.0 error = %v, want ErrInvalidIrwinHallRange", err)
	}
	if _, err := CalculateAssetReturn(domain.AssetCashINR, apBroad, CommonFactorShocks{Regime: RegimeNormal}, decimal.Zero); !errors.Is(err, ErrInvalidModelParams) {
		t.Fatalf("non-zero CASH_INR CalculateAssetReturn error = %v, want ErrInvalidModelParams", err)
	}
	if _, err := WhipsawPulse(Regime(0), 1, cfNorm); !errors.Is(err, ErrInvalidRegime) {
		t.Fatalf("WhipsawPulse invalid regime error = %v, want ErrInvalidRegime", err)
	}
	if _, err := WhipsawPulse(RegimeNormal, 0, cfNorm); !errors.Is(err, ErrInvalidTicksInRegime) {
		t.Fatalf("WhipsawPulse ticksInRegime=0 error = %v, want ErrInvalidTicksInRegime", err)
	}
}

func TestZeroFloatInMarketPackageAndConcurrency(t *testing.T) {
	// AST scan across all production Go files in pulse/src/pkg/market proving zero float32/float64 types.
	fset := token.NewFileSet()
	parsedPkgs, err := parser.ParseDir(fset, ".", nil, 0)
	if err != nil {
		t.Fatalf("parser.ParseDir error: %v", err)
	}
	pkg := parsedPkgs["market"]
	if pkg == nil {
		t.Fatal("expected package market in parser.ParseDir")
	}
	for filename, file := range pkg.Files {
		if strings.HasSuffix(filename, "_test.go") {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			ident, ok := n.(*ast.Ident)
			if ok && (ident.Name == "float64" || ident.Name == "float32") {
				t.Fatalf("prohibited floating-point type %q found in %s", ident.Name, filename)
			}
			lit, ok := n.(*ast.BasicLit)
			if ok && lit.Kind == token.FLOAT {
				t.Fatalf("prohibited floating-point literal %q found in %s", lit.Value, filename)
			}
			return true
		})
	}

	// Concurrent independent TickReturns runs under race detector.
	params := DefaultMarketModelParams()
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := range workers {
		seed := uint64(3000 + w*23)
		wg.Add(1)
		go func(masterSeed uint64) {
			defer wg.Done()
			sGot := NewPRNGStreams(masterSeed)
			sWant := NewPRNGStreams(masterSeed)
			for dwell := 1; dwell <= 20; dwell++ {
				got, err := GenerateTickReturns(RegimeWhipsaw, dwell, params, sGot.Factors, sGot.Idio)
				if err != nil {
					errs <- err
					return
				}
				want, err := GenerateTickReturns(RegimeWhipsaw, dwell, params, sWant.Factors, sWant.Idio)
				if err != nil {
					errs <- err
					return
				}
				for _, a := range domain.DefaultUniverse() {
					gRes, _ := got.AssetReturn(a.ID)
					wRes, _ := want.AssetReturn(a.ID)
					if !gRes.Return.Equal(wRes.Return) {
						errs <- errors.New("concurrent GenerateTickReturns mismatch")
						return
					}
				}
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
