package market

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

const (
	// WhipsawPulseMagnitudeBps is the frozen +/- 75 bps alternating WHIPSAW market pulse (§5.3).
	WhipsawPulseMagnitudeBps int64 = 75

	// WhipsawPulseHalfPeriod is the number of consecutive WHIPSAW ticks per pulse sign block (§5.3).
	WhipsawPulseHalfPeriod = 3

	// MaxAbsIrwinHallUpper is the analytical |Z| <= 6 bound covering [-5.999994, +5.999994] (§6).
	MaxAbsIrwinHallUpper int64 = 6
)

var (
	// maxSingleTickDownsideLimit is the frozen -0.90 constructor threshold: R_min(s) must be strictly > -0.90 (§6).
	maxSingleTickDownsideLimit = decimal.New(-90, -2) // -0.90

	// irwinHallBoundMax is the exact support bound +5.999994 for discrete Irwin-Hall K=12, M=10^6 (§4.2).
	irwinHallBoundMax = decimal.New(5999994, -6)

	// ErrInvalidModelParams is returned when MarketModelParams or nested parameters fail validation.
	ErrInvalidModelParams = errors.New("market: invalid market model parameters")

	// ErrInvalidTicksInRegime is returned when ticksInRegime is < 1.
	ErrInvalidTicksInRegime = errors.New("market: ticksInRegime must be >= 1")

	// ErrUnknownAsset is returned when an asset ID is not in domain.DefaultUniverse().
	ErrUnknownAsset = errors.New("market: unregistered or unknown asset ID")

	// ErrExtremeDownsideReturn is returned when worst-case return R_min(s) <= -0.90.
	ErrExtremeDownsideReturn = errors.New("market: worst-case single-tick return R_min <= -0.90")

	// ErrInvalidIrwinHallRange is returned when a supplied Z shock falls outside [-5.999994, +5.999994].
	ErrInvalidIrwinHallRange = errors.New("market: Irwin-Hall shock out of [-5.999994, +5.999994] support")

	// ErrSamePRNGStream is returned if identical PCG32 pointers are passed for independent streams.
	ErrSamePRNGStream = errors.New("market: factorStream and idioStream must be distinct PRNG instances")
)

// BasisPoints wraps a finite decimal value expressed in basis points (1 bps = 10^-4).
// Wrapping prevents compile-time mixing of basis points with prices or dimensionless returns.
type BasisPoints struct {
	amount decimal.Decimal
}

// NewBasisPoints wraps d as BasisPoints (no scaling applied; e.g. 4.0 -> 4.0 bps).
func NewBasisPoints(d decimal.Decimal) BasisPoints {
	return BasisPoints{amount: d}
}

// BasisPointsFromInt wraps integer basis points as BasisPoints.
func BasisPointsFromInt(bps int64) BasisPoints {
	return BasisPoints{amount: decimal.NewFromInt(bps)}
}

// Decimal returns the raw basis-point numeric magnitude.
func (b BasisPoints) Decimal() decimal.Decimal {
	return b.amount
}

// Add returns b + other in basis points.
func (b BasisPoints) Add(other BasisPoints) BasisPoints {
	return BasisPoints{amount: b.amount.Add(other.amount)}
}

// Sub returns b - other in basis points.
func (b BasisPoints) Sub(other BasisPoints) BasisPoints {
	return BasisPoints{amount: b.amount.Sub(other.amount)}
}

// Neg returns -b in basis points.
func (b BasisPoints) Neg() BasisPoints {
	return BasisPoints{amount: b.amount.Neg()}
}

// Abs returns |b| in basis points.
func (b BasisPoints) Abs() BasisPoints {
	return BasisPoints{amount: b.amount.Abs()}
}

// Scale multiplies BasisPoints by a dimensionless factor (such as Irwin-Hall Z).
func (b BasisPoints) Scale(factor decimal.Decimal) BasisPoints {
	return BasisPoints{amount: b.amount.Mul(factor)}
}

// ToDecimalReturn converts basis points to a dimensionless simple return (amount * 10^-4).
func (b BasisPoints) ToDecimalReturn() decimal.Decimal {
	return b.amount.Shift(-4)
}

// Equal reports whether b and other represent the exact same basis-point value.
func (b BasisPoints) Equal(other BasisPoints) bool {
	return b.amount.Equal(other.amount)
}

// String formats BasisPoints for diagnostics.
func (b BasisPoints) String() string {
	return b.amount.String() + " bps"
}

// FactorBeta wraps a dimensionless factor loading (sensitivity).
// Exposes Apply so factor betas can only scale BasisPoints into BasisPoints.
type FactorBeta struct {
	value decimal.Decimal
}

// NewFactorBeta wraps d as a dimensionless FactorBeta.
func NewFactorBeta(d decimal.Decimal) FactorBeta {
	return FactorBeta{value: d}
}

// Decimal returns the dimensionless factor sensitivity value.
func (beta FactorBeta) Decimal() decimal.Decimal {
	return beta.value
}

// Apply multiplies shock (bps) by beta to produce factor contribution in BasisPoints.
func (beta FactorBeta) Apply(shock BasisPoints) BasisPoints {
	return BasisPoints{amount: beta.value.Mul(shock.amount)}
}

// Abs returns |beta| as a FactorBeta.
func (beta FactorBeta) Abs() FactorBeta {
	return FactorBeta{value: beta.value.Abs()}
}

// Equal reports whether beta and other are numerically equal.
func (beta FactorBeta) Equal(other FactorBeta) bool {
	return beta.value.Equal(other.value)
}

// String formats FactorBeta for diagnostics.
func (beta FactorBeta) String() string {
	return beta.value.String()
}

// CommonFactorParams holds regime-specific common market and rate factor volatilities
// and episode pulse magnitude in basis points per session (§7.3).
type CommonFactorParams struct {
	SigmaMarket     BasisPoints
	SigmaRate       BasisPoints
	WhipsawPulseBps BasisPoints
}

// Validate checks that common factor volatilities and pulse magnitude are non-negative.
func (c CommonFactorParams) Validate() error {
	if c.SigmaMarket.amount.IsNegative() {
		return fmt.Errorf("%w: negative SigmaMarket %s", ErrInvalidModelParams, c.SigmaMarket)
	}
	if c.SigmaRate.amount.IsNegative() {
		return fmt.Errorf("%w: negative SigmaRate %s", ErrInvalidModelParams, c.SigmaRate)
	}
	if c.WhipsawPulseBps.amount.IsNegative() {
		return fmt.Errorf("%w: negative WhipsawPulseBps %s", ErrInvalidModelParams, c.WhipsawPulseBps)
	}
	return nil
}

// AssetRegimeParams holds regime-specific drift, factor betas, and idiosyncratic vol (§7.3).
type AssetRegimeParams struct {
	Mu         BasisPoints
	BetaMarket FactorBeta
	BetaRate   FactorBeta
	SigmaIdio  BasisPoints
}

// Validate checks that idiosyncratic volatility is non-negative.
func (a AssetRegimeParams) Validate() error {
	if a.SigmaIdio.amount.IsNegative() {
		return fmt.Errorf("%w: negative SigmaIdio %s", ErrInvalidModelParams, a.SigmaIdio)
	}
	return nil
}

func (a AssetRegimeParams) isAllZero() bool {
	return a.Mu.amount.IsZero() &&
		a.BetaMarket.value.IsZero() &&
		a.BetaRate.value.IsZero() &&
		a.SigmaIdio.amount.IsZero()
}

// MarketModelParams stores immutable calibrated parameters across all 4 regimes
// and all 8 instruments in domain.DefaultUniverse().
type MarketModelParams struct {
	common map[Regime]CommonFactorParams
	assets map[domain.AssetID]map[Regime]AssetRegimeParams
}

func bpsStr(s string) BasisPoints {
	return NewBasisPoints(decimal.RequireFromString(s))
}

func betaStr(s string) FactorBeta {
	return NewFactorBeta(decimal.RequireFromString(s))
}

func cloneModelMaps(
	common map[Regime]CommonFactorParams,
	assets map[domain.AssetID]map[Regime]AssetRegimeParams,
) MarketModelParams {
	cCopy := make(map[Regime]CommonFactorParams, len(common))
	for r, cp := range common {
		cCopy[r] = cp
	}
	aCopy := make(map[domain.AssetID]map[Regime]AssetRegimeParams, len(assets))
	for id, byRegime := range assets {
		inner := make(map[Regime]AssetRegimeParams, len(byRegime))
		for r, ap := range byRegime {
			inner[r] = ap
		}
		aCopy[id] = inner
	}
	return MarketModelParams{common: cCopy, assets: aCopy}
}

// DefaultMarketModelParams returns the exact frozen Revision 9 §7.3 calibration table
// for all 4 regimes and all 8 domain.DefaultUniverse() instruments.
func DefaultMarketModelParams() MarketModelParams {
	common := map[Regime]CommonFactorParams{
		RegimeNormal: {
			SigmaMarket:     BasisPointsFromInt(85),
			SigmaRate:       BasisPointsFromInt(22),
			WhipsawPulseBps: BasisPointsFromInt(0),
		},
		RegimeWhipsaw: {
			SigmaMarket:     BasisPointsFromInt(190),
			SigmaRate:       BasisPointsFromInt(45),
			WhipsawPulseBps: BasisPointsFromInt(WhipsawPulseMagnitudeBps),
		},
		RegimeCrash: {
			SigmaMarket:     BasisPointsFromInt(230),
			SigmaRate:       BasisPointsFromInt(40),
			WhipsawPulseBps: BasisPointsFromInt(0),
		},
		RegimeRecovery: {
			SigmaMarket:     BasisPointsFromInt(120),
			SigmaRate:       BasisPointsFromInt(25),
			WhipsawPulseBps: BasisPointsFromInt(0),
		},
	}

	assets := map[domain.AssetID]map[Regime]AssetRegimeParams{
		domain.AssetBroadMarketEquity: {
			RegimeNormal:   {Mu: bpsStr("4.0"), BetaMarket: betaStr("1.00"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("40")},
			RegimeWhipsaw:  {Mu: bpsStr("-0.5"), BetaMarket: betaStr("1.00"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("85")},
			RegimeCrash:    {Mu: bpsStr("-55.0"), BetaMarket: betaStr("1.00"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("95")},
			RegimeRecovery: {Mu: bpsStr("12.0"), BetaMarket: betaStr("1.00"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("60")},
		},
		domain.AssetLargeCapEquity: {
			RegimeNormal:   {Mu: bpsStr("3.6"), BetaMarket: betaStr("0.90"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("35")},
			RegimeWhipsaw:  {Mu: bpsStr("-0.5"), BetaMarket: betaStr("0.92"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("75")},
			RegimeCrash:    {Mu: bpsStr("-48.0"), BetaMarket: betaStr("0.92"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("80")},
			RegimeRecovery: {Mu: bpsStr("10.5"), BetaMarket: betaStr("0.92"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("50")},
		},
		domain.AssetMidCapEquity: {
			RegimeNormal:   {Mu: bpsStr("4.8"), BetaMarket: betaStr("1.22"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("70")},
			RegimeWhipsaw:  {Mu: bpsStr("-1.5"), BetaMarket: betaStr("1.28"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("135")},
			RegimeCrash:    {Mu: bpsStr("-75.0"), BetaMarket: betaStr("1.30"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("145")},
			RegimeRecovery: {Mu: bpsStr("15.0"), BetaMarket: betaStr("1.25"), BetaRate: betaStr("0.00"), SigmaIdio: bpsStr("95")},
		},
		domain.AssetShortGovBond: {
			RegimeNormal:   {Mu: bpsStr("2.2"), BetaMarket: betaStr("-0.02"), BetaRate: betaStr("0.35"), SigmaIdio: bpsStr("6")},
			RegimeWhipsaw:  {Mu: bpsStr("2.0"), BetaMarket: betaStr("-0.05"), BetaRate: betaStr("0.40"), SigmaIdio: bpsStr("12")},
			RegimeCrash:    {Mu: bpsStr("3.5"), BetaMarket: betaStr("-0.10"), BetaRate: betaStr("0.35"), SigmaIdio: bpsStr("12")},
			RegimeRecovery: {Mu: bpsStr("2.0"), BetaMarket: betaStr("-0.02"), BetaRate: betaStr("0.35"), SigmaIdio: bpsStr("8")},
		},
		domain.AssetMediumGovBond: {
			RegimeNormal:   {Mu: bpsStr("2.6"), BetaMarket: betaStr("-0.05"), BetaRate: betaStr("1.00"), SigmaIdio: bpsStr("15")},
			RegimeWhipsaw:  {Mu: bpsStr("1.5"), BetaMarket: betaStr("-0.10"), BetaRate: betaStr("1.10"), SigmaIdio: bpsStr("30")},
			RegimeCrash:    {Mu: bpsStr("6.0"), BetaMarket: betaStr("-0.20"), BetaRate: betaStr("1.00"), SigmaIdio: bpsStr("35")},
			RegimeRecovery: {Mu: bpsStr("2.2"), BetaMarket: betaStr("-0.05"), BetaRate: betaStr("1.00"), SigmaIdio: bpsStr("20")},
		},
		domain.AssetHighGradeCorpBond: {
			RegimeNormal:   {Mu: bpsStr("2.9"), BetaMarket: betaStr("0.10"), BetaRate: betaStr("0.85"), SigmaIdio: bpsStr("18")},
			RegimeWhipsaw:  {Mu: bpsStr("1.0"), BetaMarket: betaStr("0.18"), BetaRate: betaStr("0.95"), SigmaIdio: bpsStr("35")},
			RegimeCrash:    {Mu: bpsStr("-8.0"), BetaMarket: betaStr("0.25"), BetaRate: betaStr("0.85"), SigmaIdio: bpsStr("45")},
			RegimeRecovery: {Mu: bpsStr("4.0"), BetaMarket: betaStr("0.15"), BetaRate: betaStr("0.85"), SigmaIdio: bpsStr("25")},
		},
		domain.AssetGold: {
			RegimeNormal:   {Mu: bpsStr("2.4"), BetaMarket: betaStr("-0.05"), BetaRate: betaStr("0.20"), SigmaIdio: bpsStr("65")},
			RegimeWhipsaw:  {Mu: bpsStr("1.5"), BetaMarket: betaStr("-0.10"), BetaRate: betaStr("0.25"), SigmaIdio: bpsStr("110")},
			RegimeCrash:    {Mu: bpsStr("8.0"), BetaMarket: betaStr("-0.28"), BetaRate: betaStr("0.25"), SigmaIdio: bpsStr("95")},
			RegimeRecovery: {Mu: bpsStr("1.0"), BetaMarket: betaStr("-0.05"), BetaRate: betaStr("0.20"), SigmaIdio: bpsStr("75")},
		},
		domain.AssetCashINR: {
			RegimeNormal:   {},
			RegimeWhipsaw:  {},
			RegimeCrash:    {},
			RegimeRecovery: {},
		},
	}

	return MarketModelParams{common: common, assets: assets}
}

// NewMarketModelParams defensively copies and validates a complete MarketModelParams calibration.
func NewMarketModelParams(
	common map[Regime]CommonFactorParams,
	assets map[domain.AssetID]map[Regime]AssetRegimeParams,
) (MarketModelParams, error) {
	cloned := cloneModelMaps(common, assets)
	if err := cloned.Validate(); err != nil {
		return MarketModelParams{}, err
	}
	return cloned, nil
}

// CommonFactorParams returns the calibrated common factor parameters for r.
func (m MarketModelParams) CommonFactorParams(r Regime) (CommonFactorParams, error) {
	if err := r.Validate(); err != nil {
		return CommonFactorParams{}, err
	}
	cp, ok := m.common[r]
	if !ok {
		return CommonFactorParams{}, fmt.Errorf("%w: missing common factor params for regime %s", ErrInvalidModelParams, r)
	}
	return cp, nil
}

// AssetParams returns the calibrated asset-regime parameters for registered asset id and regime r.
func (m MarketModelParams) AssetParams(id domain.AssetID, r Regime) (AssetRegimeParams, error) {
	if !domain.IsRegisteredAsset(id) {
		return AssetRegimeParams{}, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
	}
	if err := r.Validate(); err != nil {
		return AssetRegimeParams{}, err
	}
	byRegime, ok := m.assets[id]
	if !ok {
		return AssetRegimeParams{}, fmt.Errorf("%w: missing params for asset %s", ErrInvalidModelParams, id)
	}
	ap, ok := byRegime[r]
	if !ok {
		return AssetRegimeParams{}, fmt.Errorf("%w: missing params for asset %s in regime %s", ErrInvalidModelParams, id, r)
	}
	return ap, nil
}

// WorstCaseReturn computes the exact §6 #2 analytical single-tick worst-case return R_min(s)
// under |Z| <= 6 and maximum |J_max|.
func (m MarketModelParams) WorstCaseReturn(id domain.AssetID, r Regime) (decimal.Decimal, error) {
	cf, err := m.CommonFactorParams(r)
	if err != nil {
		return decimal.Zero, err
	}
	ap, err := m.AssetParams(id, r)
	if err != nil {
		return decimal.Zero, err
	}
	zBound := decimal.NewFromInt(MaxAbsIrwinHallUpper)
	maxMktAbs := cf.SigmaMarket.Scale(zBound).Add(cf.WhipsawPulseBps.Abs())
	maxRateAbs := cf.SigmaRate.Scale(zBound)
	maxIdioAbs := ap.SigmaIdio.Scale(zBound)

	minBps := ap.Mu.
		Sub(ap.BetaMarket.Abs().Apply(maxMktAbs)).
		Sub(ap.BetaRate.Abs().Apply(maxRateAbs)).
		Sub(maxIdioAbs)
	return minBps.ToDecimalReturn(), nil
}

// Validate enforces complete 4-regime x 8-asset coverage, non-negative volatilities,
// strict zero parameters for non-tradable CASH_INR (UD-008), and R_min(s) > -0.90 (§6 #2).
func (m MarketModelParams) Validate() error {
	if len(m.common) != len(canonicalRegimes) {
		return fmt.Errorf("%w: expected %d regimes in common params, got %d", ErrInvalidModelParams, len(canonicalRegimes), len(m.common))
	}
	for _, r := range canonicalRegimes {
		cp, err := m.CommonFactorParams(r)
		if err != nil {
			return err
		}
		if err := cp.Validate(); err != nil {
			return fmt.Errorf("regime %s: %w", r, err)
		}
	}

	universe := domain.DefaultUniverse()
	if len(m.assets) != len(universe) {
		return fmt.Errorf("%w: expected %d universe assets, got %d", ErrInvalidModelParams, len(universe), len(m.assets))
	}
	for id := range m.assets {
		if !domain.IsRegisteredAsset(id) {
			return fmt.Errorf("%w: %q", ErrUnknownAsset, id)
		}
	}

	for _, asset := range universe {
		byRegime, ok := m.assets[asset.ID]
		if !ok || len(byRegime) != len(canonicalRegimes) {
			return fmt.Errorf("%w: asset %s must define all %d regimes", ErrInvalidModelParams, asset.ID, len(canonicalRegimes))
		}
		for _, r := range canonicalRegimes {
			ap, err := m.AssetParams(asset.ID, r)
			if err != nil {
				return err
			}
			if err := ap.Validate(); err != nil {
				return fmt.Errorf("asset %s regime %s: %w", asset.ID, r, err)
			}
			if !asset.Tradable && !ap.isAllZero() {
				return fmt.Errorf("%w: non-tradable cash asset %s must have zero return parameters in %s",
					ErrInvalidModelParams, asset.ID, r)
			}
			rMin, err := m.WorstCaseReturn(asset.ID, r)
			if err != nil {
				return err
			}
			if !rMin.GreaterThan(maxSingleTickDownsideLimit) {
				return fmt.Errorf("%w: asset %s regime %s R_min=%s <= %s",
					ErrExtremeDownsideReturn, asset.ID, r, rMin.String(), maxSingleTickDownsideLimit.String())
			}
		}
	}
	return nil
}

// WhipsawPulse returns the episode-relative alternating WHIPSAW bias J_mkt(t, bps) (§5.3):
// (-1)^floor((ticksInRegime-1)/3) * common.WhipsawPulseBps when regime == WHIPSAW, else 0 bps.
func WhipsawPulse(regime Regime, ticksInRegime int, common CommonFactorParams) (BasisPoints, error) {
	if err := regime.Validate(); err != nil {
		return BasisPoints{}, err
	}
	if ticksInRegime < 1 {
		return BasisPoints{}, fmt.Errorf("%w: got %d", ErrInvalidTicksInRegime, ticksInRegime)
	}
	if err := common.Validate(); err != nil {
		return BasisPoints{}, err
	}
	if regime != RegimeWhipsaw || common.WhipsawPulseBps.amount.IsZero() {
		return BasisPoints{}, nil
	}
	block := (ticksInRegime - 1) / WhipsawPulseHalfPeriod
	if block%2 == 0 {
		return common.WhipsawPulseBps, nil
	}
	return common.WhipsawPulseBps.Neg(), nil
}

// CommonFactorShocks captures the immutable common market and interest-rate shocks for one session.
type CommonFactorShocks struct {
	Regime        Regime
	TicksInRegime int
	ZMkt          decimal.Decimal
	ZRate         decimal.Decimal
	WhipsawPulse  BasisPoints
	MarketBps     BasisPoints
	RateBps       BasisPoints
}

// GenerateCommonFactors draws Z_mkt then Z_rate sequentially from factorStream (StreamFactors)
// and computes F_mkt(t, bps) = sigma^mkt(s)*Z_mkt + J_mkt(t) and F_rate(t, bps) = sigma^rate(s)*Z_rate.
func GenerateCommonFactors(
	regime Regime,
	ticksInRegime int,
	params MarketModelParams,
	factorStream *PCG32,
) (CommonFactorShocks, error) {
	if err := factorStream.Validate(); err != nil {
		return CommonFactorShocks{}, err
	}
	if err := params.Validate(); err != nil {
		return CommonFactorShocks{}, err
	}
	cf, err := params.CommonFactorParams(regime)
	if err != nil {
		return CommonFactorShocks{}, err
	}
	pulse, err := WhipsawPulse(regime, ticksInRegime, cf)
	if err != nil {
		return CommonFactorShocks{}, err
	}

	zMkt, err := factorStream.TryNextIrwinHall()
	if err != nil {
		return CommonFactorShocks{}, err
	}
	zRate, err := factorStream.TryNextIrwinHall()
	if err != nil {
		return CommonFactorShocks{}, err
	}

	marketBps := cf.SigmaMarket.Scale(zMkt).Add(pulse)
	rateBps := cf.SigmaRate.Scale(zRate)

	return CommonFactorShocks{
		Regime:        regime,
		TicksInRegime: ticksInRegime,
		ZMkt:          zMkt,
		ZRate:         zRate,
		WhipsawPulse:  pulse,
		MarketBps:     marketBps,
		RateBps:       rateBps,
	}, nil
}

// GenerateIdiosyncraticShocks draws one Irwin-Hall K=12 shock per tradable asset in canonical
// domain.DefaultUniverse() order from idioStream (StreamIdio), returning 0 for non-tradable CASH_INR.
// Returns a fresh map on each invocation.
func GenerateIdiosyncraticShocks(idioStream *PCG32) (map[domain.AssetID]decimal.Decimal, error) {
	if err := idioStream.Validate(); err != nil {
		return nil, err
	}
	universe := domain.DefaultUniverse()
	shocks := make(map[domain.AssetID]decimal.Decimal, len(universe))
	for _, asset := range universe {
		if !asset.Tradable {
			shocks[asset.ID] = decimal.Zero
			continue
		}
		z, err := idioStream.TryNextIrwinHall()
		if err != nil {
			return nil, err
		}
		shocks[asset.ID] = z
	}
	return shocks, nil
}

func validateIrwinHallShock(z decimal.Decimal) error {
	if z.Abs().GreaterThan(irwinHallBoundMax) {
		return fmt.Errorf("%w: got %s", ErrInvalidIrwinHallRange, z.String())
	}
	return nil
}

// AssetReturnResult records a single asset's generated idiosyncratic shock, total return
// in basis points, and exact unrounded dimensionless simple return R_{i,t} = 10^-4 * TotalBps.
type AssetReturnResult struct {
	AssetID        domain.AssetID
	Regime         Regime
	IdiosyncraticZ decimal.Decimal
	TotalBps       BasisPoints
	Return         decimal.Decimal
}

// CalculateAssetReturn evaluates the frozen Revision 9 §5.1 two-factor return equation:
//
//	R(i,t) = 10^-4 * [mu(i,s) + beta_mkt(i,s)*F_mkt(t) + beta_rate(i,s)*F_rate(t) + sigma_idio(i,s)*Z(i,t)]
//
// without float64 arithmetic or intermediate rounding.
func CalculateAssetReturn(
	id domain.AssetID,
	params AssetRegimeParams,
	factors CommonFactorShocks,
	zIdio decimal.Decimal,
) (AssetReturnResult, error) {
	asset, ok := domain.LookupAsset(id)
	if !ok {
		return AssetReturnResult{}, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
	}
	if err := factors.Regime.Validate(); err != nil {
		return AssetReturnResult{}, err
	}
	if err := params.Validate(); err != nil {
		return AssetReturnResult{}, err
	}
	if err := validateIrwinHallShock(zIdio); err != nil {
		return AssetReturnResult{}, err
	}
	if !asset.Tradable {
		if !params.isAllZero() {
			return AssetReturnResult{}, fmt.Errorf("%w: non-tradable asset %s must have zero return parameters", ErrInvalidModelParams, id)
		}
		return AssetReturnResult{
			AssetID:        id,
			Regime:         factors.Regime,
			IdiosyncraticZ: decimal.Zero,
			TotalBps:       BasisPoints{},
			Return:         decimal.Zero,
		}, nil
	}

	mktTerm := params.BetaMarket.Apply(factors.MarketBps)
	rateTerm := params.BetaRate.Apply(factors.RateBps)
	idioTerm := params.SigmaIdio.Scale(zIdio)
	totalBps := params.Mu.Add(mktTerm).Add(rateTerm).Add(idioTerm)

	return AssetReturnResult{
		AssetID:        id,
		Regime:         factors.Regime,
		IdiosyncraticZ: zIdio,
		TotalBps:       totalBps,
		Return:         totalBps.ToDecimalReturn(),
	}, nil
}

// TickReturns is an immutable-by-interface container holding one session's common factors
// and all 8 registered asset return results in canonical DefaultUniverse() order.
type TickReturns struct {
	factors CommonFactorShocks
	ordered []AssetReturnResult
	byAsset map[domain.AssetID]AssetReturnResult
}

// CommonFactors returns the session's generated common market and interest-rate shocks.
func (tr TickReturns) CommonFactors() CommonFactorShocks {
	return tr.factors
}

// OrderedReturns returns a fresh defensive copy of the 8 asset returns in canonical DefaultUniverse() order.
func (tr TickReturns) OrderedReturns() []AssetReturnResult {
	out := make([]AssetReturnResult, len(tr.ordered))
	copy(out, tr.ordered)
	return out
}

// ReturnsMap returns a fresh defensive map copy keyed by domain.AssetID.
func (tr TickReturns) ReturnsMap() map[domain.AssetID]AssetReturnResult {
	out := make(map[domain.AssetID]AssetReturnResult, len(tr.byAsset))
	for k, v := range tr.byAsset {
		out[k] = v
	}
	return out
}

// AssetReturn looks up a single registered asset's return result for the session.
func (tr TickReturns) AssetReturn(id domain.AssetID) (AssetReturnResult, error) {
	if !domain.IsRegisteredAsset(id) {
		return AssetReturnResult{}, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
	}
	res, ok := tr.byAsset[id]
	if !ok {
		return AssetReturnResult{}, fmt.Errorf("%w: missing return for %s", ErrInvalidModelParams, id)
	}
	return res, nil
}

// GenerateTickReturns draws common factor shocks from factorStream (StreamFactors), draws
// idiosyncratic shocks in canonical DefaultUniverse() order from idioStream (StreamIdio),
// and evaluates returns for all 8 assets without advancing streams if validation fails.
func GenerateTickReturns(
	regime Regime,
	ticksInRegime int,
	params MarketModelParams,
	factorStream *PCG32,
	idioStream *PCG32,
) (TickReturns, error) {
	if err := factorStream.Validate(); err != nil {
		return TickReturns{}, err
	}
	if err := idioStream.Validate(); err != nil {
		return TickReturns{}, err
	}
	if factorStream == idioStream {
		return TickReturns{}, ErrSamePRNGStream
	}
	if err := params.Validate(); err != nil {
		return TickReturns{}, err
	}
	if err := regime.Validate(); err != nil {
		return TickReturns{}, err
	}
	if ticksInRegime < 1 {
		return TickReturns{}, fmt.Errorf("%w: got %d", ErrInvalidTicksInRegime, ticksInRegime)
	}

	factors, err := GenerateCommonFactors(regime, ticksInRegime, params, factorStream)
	if err != nil {
		return TickReturns{}, err
	}
	idioZ, err := GenerateIdiosyncraticShocks(idioStream)
	if err != nil {
		return TickReturns{}, err
	}

	universe := domain.DefaultUniverse()
	ordered := make([]AssetReturnResult, 0, len(universe))
	byAsset := make(map[domain.AssetID]AssetReturnResult, len(universe))
	for _, asset := range universe {
		ap, err := params.AssetParams(asset.ID, regime)
		if err != nil {
			return TickReturns{}, err
		}
		res, err := CalculateAssetReturn(asset.ID, ap, factors, idioZ[asset.ID])
		if err != nil {
			return TickReturns{}, err
		}
		ordered = append(ordered, res)
		byAsset[asset.ID] = res
	}

	return TickReturns{
		factors: factors,
		ordered: ordered,
		byAsset: byAsset,
	}, nil
}
