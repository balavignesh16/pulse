package market

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

var (
	// minInitialTradablePrice is the minimum allowed Tick 0 price for tradable assets (10.0000 INR, §6 #1).
	minInitialTradablePrice = decimal.New(10_0000, -4) // 10.0000

	// cashFixedAmount is the exact immutable price of CASH_INR (1.0000 INR, UD-008 / §8).
	cashFixedAmount = decimal.New(1_0000, -4) // 1.0000

	// oneReturnBase is integer 1 used in P_{t-1} * (1 + R_t).
	oneReturnBase = decimal.NewFromInt(1)

	// ErrGeneratedPriceNonPositive is returned fail-closed when a tradable asset's
	// rounded price at tick t >= 1 becomes <= 0.0000 INR (never silently clamped).
	ErrGeneratedPriceNonPositive = errors.New("market: generated tradable price is <= 0.0000 INR")

	// ErrInvalidInitialPrice is returned when Tick 0 price configuration violates universe or bound rules.
	ErrInvalidInitialPrice = errors.New("market: invalid initial price")

	// ErrInvalidPrice is returned when a MarketPrice or price update input violates 4dp positive INR rules.
	ErrInvalidPrice = errors.New("market: invalid asset price")

	// ErrCashPriceInvariant is returned when CASH_INR deviates from 1.0000 INR or non-zero return.
	ErrCashPriceInvariant = errors.New("market: CASH_INR must remain fixed at 1.0000 INR with zero return")

	// ErrInvalidSnapshot is returned when SnapshotInput or MarketSnapshot fields fail invariants.
	ErrInvalidSnapshot = errors.New("market: invalid market snapshot")

	// ErrSnapshotUninitialized is returned when inspecting an uninitialized zero-value MarketSnapshot.
	ErrSnapshotUninitialized = errors.New("market: snapshot is uninitialized")

	// ErrAssetPriceMissing is returned when querying a snapshot for an unknown or missing asset.
	ErrAssetPriceMissing = errors.New("market: asset price missing from snapshot")
)

func hasExactMaxScalePrice(amount decimal.Decimal) bool {
	return amount.Equal(domain.RoundPrice(amount))
}

// DefaultInitialPrices returns a fresh defensive map of the frozen Revision 9 §7.3
// Tick 0 prices (4dp INR) across all 8 domain.DefaultUniverse() instruments.
func DefaultInitialPrices() map[domain.AssetID]domain.Money {
	return map[domain.AssetID]domain.Money{
		domain.AssetBroadMarketEquity: domain.NewINR(decimal.New(100_0000, -4)),
		domain.AssetLargeCapEquity:    domain.NewINR(decimal.New(150_0000, -4)),
		domain.AssetMidCapEquity:      domain.NewINR(decimal.New(80_0000, -4)),
		domain.AssetShortGovBond:      domain.NewINR(decimal.New(100_0000, -4)),
		domain.AssetMediumGovBond:     domain.NewINR(decimal.New(100_0000, -4)),
		domain.AssetHighGradeCorpBond: domain.NewINR(decimal.New(100_0000, -4)),
		domain.AssetGold:              domain.NewINR(decimal.New(500_0000, -4)),
		domain.AssetCashINR:           domain.NewINR(cashFixedAmount),
	}
}

func validatePriceMapCommon(prices map[domain.AssetID]domain.Money, enforceTradableMin bool) (map[domain.AssetID]domain.Money, error) {
	universe := domain.DefaultUniverse()
	if len(prices) != len(universe) {
		return nil, fmt.Errorf("%w: expected %d universe assets, got %d", ErrInvalidInitialPrice, len(universe), len(prices))
	}
	for id := range prices {
		if !domain.IsRegisteredAsset(id) {
			return nil, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
		}
	}

	out := make(map[domain.AssetID]domain.Money, len(universe))
	for _, asset := range universe {
		m, ok := prices[asset.ID]
		if !ok {
			return nil, fmt.Errorf("%w: missing price for %s", ErrAssetPriceMissing, asset.ID)
		}
		if err := m.ValidatePositive(); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidPrice, asset.ID, err)
		}
		if !hasExactMaxScalePrice(m.Amount) {
			return nil, fmt.Errorf("%w: %s amount %s exceeds %d decimal places",
				ErrInvalidPrice, asset.ID, m.Amount.String(), domain.ScalePrice)
		}
		if !asset.Tradable {
			if !m.Amount.Equal(cashFixedAmount) {
				return nil, fmt.Errorf("%w: got %s %s", ErrCashPriceInvariant, m.Amount.String(), m.Currency)
			}
			out[asset.ID] = domain.NewINR(cashFixedAmount)
			continue
		}
		if enforceTradableMin && m.Amount.LessThan(minInitialTradablePrice) {
			return nil, fmt.Errorf("%w: tradable %s initial price %s < %s INR",
				ErrInvalidInitialPrice, asset.ID, m.Amount.String(), minInitialTradablePrice.String())
		}
		out[asset.ID] = domain.NewINR(domain.RoundPrice(m.Amount))
	}
	return out, nil
}

// ValidateInitialPrices enforces §6 #1 / §9.3 rules on Tick 0 prices:
// all 8 DefaultUniverse() assets present, positive INR, <= 4 decimal places,
// CASH_INR == 1.0000 INR, and all tradable assets >= 10.0000 INR.
// Returns a fresh defensive normalized map without mutating the caller's input.
func ValidateInitialPrices(prices map[domain.AssetID]domain.Money) (map[domain.AssetID]domain.Money, error) {
	return validatePriceMapCommon(prices, true)
}

// ApplyAssetReturn computes P_{i,t} = domain.RoundPrice(P_{i,t-1} * (1 + R_{i,t}))
// using exact decimal arithmetic and single half-to-even rounding at ScalePrice (4dp).
// CASH_INR remains invariant at 1.0000 INR (failing closed on non-zero return or non-1.0000 prev).
// Tradable assets fail closed with ErrGeneratedPriceNonPositive if rounded price <= 0.0000 INR.
func ApplyAssetReturn(prev domain.Money, id domain.AssetID, ret decimal.Decimal) (domain.Money, error) {
	asset, ok := domain.LookupAsset(id)
	if !ok {
		return domain.Money{}, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
	}
	if err := prev.ValidatePositive(); err != nil {
		return domain.Money{}, fmt.Errorf("%w: %s: %v", ErrInvalidPrice, id, err)
	}
	if !hasExactMaxScalePrice(prev.Amount) {
		return domain.Money{}, fmt.Errorf("%w: %s prev %s exceeds %d decimal places",
			ErrInvalidPrice, id, prev.Amount.String(), domain.ScalePrice)
	}

	if !asset.Tradable {
		if !prev.Amount.Equal(cashFixedAmount) || !ret.IsZero() {
			return domain.Money{}, fmt.Errorf("%w: prev=%s ret=%s", ErrCashPriceInvariant, prev.Amount.String(), ret.String())
		}
		return domain.NewINR(cashFixedAmount), nil
	}

	raw := prev.Amount.Mul(oneReturnBase.Add(ret))
	rounded := domain.RoundPrice(raw)
	if !rounded.IsPositive() {
		return domain.Money{}, fmt.Errorf("%w: asset=%s prev=%s return=%s raw=%s rounded=%s",
			ErrGeneratedPriceNonPositive, id, prev.Amount.String(), ret.String(), raw.String(), rounded.String())
	}
	return domain.NewINR(rounded), nil
}

// AdvancePrices atomically computes tick-t prices from prevPrices and returns across all 8 assets
// in canonical DefaultUniverse() order. If validation or any asset update fails, prevPrices is
// untouched and no partial map is returned.
func AdvancePrices(prevPrices map[domain.AssetID]domain.Money, returns TickReturns) (map[domain.AssetID]domain.Money, error) {
	cleanPrev, err := validatePriceMapCommon(prevPrices, false)
	if err != nil {
		return nil, err
	}
	if err := returns.factors.Regime.Validate(); err != nil {
		return nil, fmt.Errorf("%w: returns uninitialized or invalid regime: %v", ErrInvalidSnapshot, err)
	}
	if len(returns.byAsset) != len(domain.DefaultUniverse()) {
		return nil, fmt.Errorf("%w: incomplete TickReturns (%d assets)", ErrInvalidSnapshot, len(returns.byAsset))
	}

	next := make(map[domain.AssetID]domain.Money, len(cleanPrev))
	for _, asset := range domain.DefaultUniverse() {
		res, err := returns.AssetReturn(asset.ID)
		if err != nil {
			return nil, err
		}
		updated, err := ApplyAssetReturn(cleanPrev[asset.ID], asset.ID, res.Return)
		if err != nil {
			return nil, err
		}
		next[asset.ID] = updated
	}
	return next, nil
}

// SnapshotInput supplies all fields required to construct an immutable MarketSnapshot.
type SnapshotInput struct {
	Tick          int
	Timestamp     time.Time
	Regime        Regime
	TicksInRegime int
	Factors       CommonFactorShocks
	Prices        map[domain.AssetID]domain.MarketPrice
	Returns       map[domain.AssetID]AssetReturnResult
	Seed          uint64
	ScenarioID    string
	PRNGVersion   string
}

// MarketSnapshot is an immutable-by-interface record of market state at a single simulation tick.
// All reference fields are unexported and defensively cloned on construction and access.
type MarketSnapshot struct {
	tick          int
	timestamp     time.Time
	regime        Regime
	ticksInRegime int
	factors       CommonFactorShocks
	prices        map[domain.AssetID]domain.MarketPrice
	returns       map[domain.AssetID]AssetReturnResult
	seed          uint64
	scenarioID    string
	prngVersion   string
}

func defaultZeroReturnsForRegime(regime Regime) map[domain.AssetID]AssetReturnResult {
	universe := domain.DefaultUniverse()
	out := make(map[domain.AssetID]AssetReturnResult, len(universe))
	for _, asset := range universe {
		out[asset.ID] = AssetReturnResult{
			AssetID:        asset.ID,
			Regime:         regime,
			IdiosyncraticZ: decimal.Zero,
			TotalBps:       BasisPoints{},
			Return:         decimal.Zero,
		}
	}
	return out
}

func validateSnapshotCore(
	tick int,
	ts time.Time,
	regime Regime,
	ticksInRegime int,
	factors CommonFactorShocks,
	prices map[domain.AssetID]domain.MarketPrice,
	returns map[domain.AssetID]AssetReturnResult,
	scenarioID string,
	prngVersion string,
) (map[domain.AssetID]domain.MarketPrice, map[domain.AssetID]AssetReturnResult, error) {
	if tick < 0 {
		return nil, nil, fmt.Errorf("%w: got %d", ErrInvalidTick, tick)
	}
	if ts.IsZero() {
		return nil, nil, fmt.Errorf("%w: timestamp must not be zero", ErrInvalidSnapshot)
	}
	if err := regime.Validate(); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(scenarioID) == "" {
		return nil, nil, fmt.Errorf("%w: ScenarioID must not be blank", ErrInvalidSnapshot)
	}
	if strings.TrimSpace(prngVersion) == "" {
		return nil, nil, fmt.Errorf("%w: PRNGVersion must not be blank", ErrInvalidSnapshot)
	}

	if tick == 0 {
		if ticksInRegime != 0 {
			return nil, nil, fmt.Errorf("%w: Tick 0 must have TicksInRegime=0, got %d", ErrInvalidSnapshot, ticksInRegime)
		}
		if (factors.Regime != 0 && factors.Regime != regime) ||
			factors.TicksInRegime != 0 ||
			!factors.ZMkt.IsZero() || !factors.ZRate.IsZero() ||
			!factors.WhipsawPulse.amount.IsZero() ||
			!factors.MarketBps.amount.IsZero() || !factors.RateBps.amount.IsZero() {
			return nil, nil, fmt.Errorf("%w: Tick 0 must have zero common factors", ErrInvalidSnapshot)
		}
	} else {
		if ticksInRegime < 1 {
			return nil, nil, fmt.Errorf("%w: got %d for tick %d", ErrInvalidTicksInRegime, ticksInRegime, tick)
		}
		if factors.Regime != regime || factors.TicksInRegime != ticksInRegime {
			return nil, nil, fmt.Errorf("%w: factors (%s, dwell=%d) mismatch snapshot (%s, dwell=%d)",
				ErrInvalidSnapshot, factors.Regime, factors.TicksInRegime, regime, ticksInRegime)
		}
	}

	universe := domain.DefaultUniverse()
	if len(prices) != len(universe) {
		return nil, nil, fmt.Errorf("%w: expected %d prices, got %d", ErrInvalidSnapshot, len(universe), len(prices))
	}
	if len(returns) != len(universe) {
		return nil, nil, fmt.Errorf("%w: expected %d returns, got %d", ErrInvalidSnapshot, len(universe), len(returns))
	}

	for id := range prices {
		if !domain.IsRegisteredAsset(id) {
			return nil, nil, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
		}
	}
	for id := range returns {
		if !domain.IsRegisteredAsset(id) {
			return nil, nil, fmt.Errorf("%w: %q", ErrUnknownAsset, id)
		}
	}

	clonedPrices := make(map[domain.AssetID]domain.MarketPrice, len(universe))
	clonedReturns := make(map[domain.AssetID]AssetReturnResult, len(universe))
	for _, asset := range universe {
		mp, ok := prices[asset.ID]
		if !ok {
			return nil, nil, fmt.Errorf("%w: %s", ErrAssetPriceMissing, asset.ID)
		}
		if mp.AssetID != asset.ID {
			return nil, nil, fmt.Errorf("%w: map key %s != MarketPrice.AssetID %s", ErrInvalidSnapshot, asset.ID, mp.AssetID)
		}
		if mp.Tick != tick {
			return nil, nil, fmt.Errorf("%w: %s mp.Tick=%d != snapshot Tick=%d", ErrInvalidSnapshot, asset.ID, mp.Tick, tick)
		}
		if err := mp.Validate(); err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
		}
		if !hasExactMaxScalePrice(mp.Price.Amount) {
			return nil, nil, fmt.Errorf("%w: %s price %s exceeds 4 decimal places", ErrInvalidPrice, asset.ID, mp.Price.Amount.String())
		}
		if !asset.Tradable && !mp.Price.Amount.Equal(cashFixedAmount) {
			return nil, nil, fmt.Errorf("%w: %s price=%s", ErrCashPriceInvariant, asset.ID, mp.Price.Amount.String())
		}
		clonedPrices[asset.ID] = domain.MarketPrice{
			AssetID: mp.AssetID,
			Tick:    mp.Tick,
			Price:   domain.NewINR(domain.RoundPrice(mp.Price.Amount)),
		}

		ar, ok := returns[asset.ID]
		if !ok {
			return nil, nil, fmt.Errorf("%w: missing return for %s", ErrInvalidSnapshot, asset.ID)
		}
		if ar.AssetID != asset.ID {
			return nil, nil, fmt.Errorf("%w: return key %s != AssetID %s", ErrInvalidSnapshot, asset.ID, ar.AssetID)
		}
		if ar.Regime != regime {
			return nil, nil, fmt.Errorf("%w: %s return regime %s != snapshot regime %s", ErrInvalidSnapshot, asset.ID, ar.Regime, regime)
		}
		if tick == 0 && (!ar.IdiosyncraticZ.IsZero() || !ar.TotalBps.amount.IsZero() || !ar.Return.IsZero()) {
			return nil, nil, fmt.Errorf("%w: Tick 0 return for %s must be zero", ErrInvalidSnapshot, asset.ID)
		}
		if !asset.Tradable && (!ar.IdiosyncraticZ.IsZero() || !ar.TotalBps.amount.IsZero() || !ar.Return.IsZero()) {
			return nil, nil, fmt.Errorf("%w: %s return must be zero", ErrCashPriceInvariant, asset.ID)
		}
		clonedReturns[asset.ID] = ar
	}

	return clonedPrices, clonedReturns, nil
}

// NewMarketSnapshot validates input and constructs an immutable-by-interface MarketSnapshot
// with defensive map clones (Revision 9 §9.4).
func NewMarketSnapshot(input SnapshotInput) (MarketSnapshot, error) {
	returns := input.Returns
	if input.Tick == 0 && returns == nil {
		if err := input.Regime.Validate(); err != nil {
			return MarketSnapshot{}, err
		}
		returns = defaultZeroReturnsForRegime(input.Regime)
	}
	factors := input.Factors
	if input.Tick == 0 && factors.Regime == 0 {
		factors.Regime = input.Regime
	}

	cpPrices, cpReturns, err := validateSnapshotCore(
		input.Tick,
		input.Timestamp,
		input.Regime,
		input.TicksInRegime,
		factors,
		input.Prices,
		returns,
		input.ScenarioID,
		input.PRNGVersion,
	)
	if err != nil {
		return MarketSnapshot{}, err
	}

	return MarketSnapshot{
		tick:          input.Tick,
		timestamp:     input.Timestamp,
		regime:        input.Regime,
		ticksInRegime: input.TicksInRegime,
		factors:       factors,
		prices:        cpPrices,
		returns:       cpReturns,
		seed:          input.Seed,
		scenarioID:    input.ScenarioID,
		prngVersion:   input.PRNGVersion,
	}, nil
}

func (s MarketSnapshot) isZeroUninitialized() bool {
	return len(s.prices) == 0 && len(s.returns) == 0 && s.timestamp.IsZero() && s.scenarioID == "" && s.prngVersion == ""
}

// Validate verifies snapshot integrity, failing closed with ErrSnapshotUninitialized on zero values.
func (s MarketSnapshot) Validate() error {
	if s.isZeroUninitialized() {
		return ErrSnapshotUninitialized
	}
	_, _, err := validateSnapshotCore(
		s.tick,
		s.timestamp,
		s.regime,
		s.ticksInRegime,
		s.factors,
		s.prices,
		s.returns,
		s.scenarioID,
		s.prngVersion,
	)
	return err
}

func (s MarketSnapshot) Tick() int            { return s.tick }
func (s MarketSnapshot) Timestamp() time.Time { return s.timestamp }
func (s MarketSnapshot) Regime() Regime       { return s.regime }
func (s MarketSnapshot) TicksInRegime() int   { return s.ticksInRegime }
func (s MarketSnapshot) CommonFactors() CommonFactorShocks {
	return s.factors
}
func (s MarketSnapshot) Seed() uint64        { return s.seed }
func (s MarketSnapshot) ScenarioID() string  { return s.scenarioID }
func (s MarketSnapshot) PRNGVersion() string { return s.prngVersion }

// Price returns the domain.MarketPrice for registered asset id, or ErrSnapshotUninitialized / ErrAssetPriceMissing.
func (s MarketSnapshot) Price(id domain.AssetID) (domain.MarketPrice, error) {
	if s.isZeroUninitialized() || len(s.prices) == 0 {
		return domain.MarketPrice{}, ErrSnapshotUninitialized
	}
	mp, ok := s.prices[id]
	if !ok {
		return domain.MarketPrice{}, fmt.Errorf("%w: %q", ErrAssetPriceMissing, id)
	}
	return mp, nil
}

// PricesMap returns a fresh 8-entry map clone keyed by domain.AssetID.
func (s MarketSnapshot) PricesMap() map[domain.AssetID]domain.MarketPrice {
	out := make(map[domain.AssetID]domain.MarketPrice, len(s.prices))
	for k, v := range s.prices {
		out[k] = v
	}
	return out
}

// OrderedPrices returns a fresh slice clone in canonical domain.DefaultUniverse() order.
func (s MarketSnapshot) OrderedPrices() []domain.MarketPrice {
	if len(s.prices) == 0 {
		return []domain.MarketPrice{}
	}
	universe := domain.DefaultUniverse()
	out := make([]domain.MarketPrice, 0, len(universe))
	for _, asset := range universe {
		if mp, ok := s.prices[asset.ID]; ok {
			out = append(out, mp)
		}
	}
	return out
}

// AssetReturn returns the AssetReturnResult for registered asset id, or an error if missing/uninitialized.
func (s MarketSnapshot) AssetReturn(id domain.AssetID) (AssetReturnResult, error) {
	if len(s.returns) == 0 {
		return AssetReturnResult{}, ErrSnapshotUninitialized
	}
	ar, ok := s.returns[id]
	if !ok {
		return AssetReturnResult{}, fmt.Errorf("%w: %q", ErrAssetPriceMissing, id)
	}
	return ar, nil
}

// ReturnsMap returns a fresh 8-entry map clone of asset returns keyed by domain.AssetID.
func (s MarketSnapshot) ReturnsMap() map[domain.AssetID]AssetReturnResult {
	out := make(map[domain.AssetID]AssetReturnResult, len(s.returns))
	for k, v := range s.returns {
		out[k] = v
	}
	return out
}

// OrderedReturns returns a fresh slice clone of asset returns in canonical domain.DefaultUniverse() order.
func (s MarketSnapshot) OrderedReturns() []AssetReturnResult {
	if len(s.returns) == 0 {
		return []AssetReturnResult{}
	}
	universe := domain.DefaultUniverse()
	out := make([]AssetReturnResult, 0, len(universe))
	for _, asset := range universe {
		if ar, ok := s.returns[asset.ID]; ok {
			out = append(out, ar)
		}
	}
	return out
}

// Equals performs exact equality comparison across all snapshot metadata, factors, prices, and returns.
func (s MarketSnapshot) Equals(other MarketSnapshot) bool {
	if s.tick != other.tick ||
		!s.timestamp.Equal(other.timestamp) ||
		s.regime != other.regime ||
		s.ticksInRegime != other.ticksInRegime ||
		s.seed != other.seed ||
		s.scenarioID != other.scenarioID ||
		s.prngVersion != other.prngVersion ||
		len(s.prices) != len(other.prices) ||
		len(s.returns) != len(other.returns) {
		return false
	}
	if s.factors.Regime != other.factors.Regime ||
		s.factors.TicksInRegime != other.factors.TicksInRegime ||
		!s.factors.ZMkt.Equal(other.factors.ZMkt) ||
		!s.factors.ZRate.Equal(other.factors.ZRate) ||
		!s.factors.WhipsawPulse.Equal(other.factors.WhipsawPulse) ||
		!s.factors.MarketBps.Equal(other.factors.MarketBps) ||
		!s.factors.RateBps.Equal(other.factors.RateBps) {
		return false
	}
	for id, mpA := range s.prices {
		mpB, ok := other.prices[id]
		if !ok ||
			mpA.AssetID != mpB.AssetID ||
			mpA.Tick != mpB.Tick ||
			mpA.Price.Currency != mpB.Price.Currency ||
			!mpA.Price.Amount.Equal(mpB.Price.Amount) {
			return false
		}
	}
	for id, arA := range s.returns {
		arB, ok := other.returns[id]
		if !ok ||
			arA.AssetID != arB.AssetID ||
			arA.Regime != arB.Regime ||
			!arA.IdiosyncraticZ.Equal(arB.IdiosyncraticZ) ||
			!arA.TotalBps.Equal(arB.TotalBps) ||
			!arA.Return.Equal(arB.Return) {
			return false
		}
	}
	return true
}

// BuildInitialSnapshot validates Tick 0 prices and constructs the baseline Tick 0 snapshot
// with zero return updates, TicksInRegime == 0, and timestamp startYear-01-01 09:15 IST.
func BuildInitialSnapshot(
	seed uint64,
	scenarioID string,
	startYear int,
	initialRegime Regime,
	initialPrices map[domain.AssetID]domain.Money,
) (MarketSnapshot, error) {
	ts, err := TimestampForTick(startYear, 0)
	if err != nil {
		return MarketSnapshot{}, err
	}
	cleanPrices, err := ValidateInitialPrices(initialPrices)
	if err != nil {
		return MarketSnapshot{}, err
	}
	mpMap := make(map[domain.AssetID]domain.MarketPrice, len(cleanPrices))
	for id, money := range cleanPrices {
		mpMap[id] = domain.MarketPrice{
			AssetID: id,
			Tick:    0,
			Price:   money,
		}
	}
	return NewMarketSnapshot(SnapshotInput{
		Tick:          0,
		Timestamp:     ts,
		Regime:        initialRegime,
		TicksInRegime: 0,
		Factors:       CommonFactorShocks{Regime: initialRegime, TicksInRegime: 0},
		Prices:        mpMap,
		Returns:       defaultZeroReturnsForRegime(initialRegime),
		Seed:          seed,
		ScenarioID:    scenarioID,
		PRNGVersion:   PRNGAlgorithmVersion,
	})
}

// AdvanceSnapshot atomically advances market state from prev (at tick t-1) to tick t,
// verifying chronological monotonicity, dwell consistency, and positive 4dp prices.
// On any error (including ErrGeneratedPriceNonPositive), prev remains untouched.
func AdvanceSnapshot(
	prev MarketSnapshot,
	nextTimestamp time.Time,
	regimeTick RegimeTickState,
	tickReturns TickReturns,
) (MarketSnapshot, error) {
	if err := prev.Validate(); err != nil {
		return MarketSnapshot{}, err
	}
	if regimeTick.Tick != prev.tick+1 {
		return MarketSnapshot{}, fmt.Errorf("%w: expected tick %d, got %d", ErrInvalidTick, prev.tick+1, regimeTick.Tick)
	}
	if nextTimestamp.IsZero() || !nextTimestamp.After(prev.timestamp) {
		return MarketSnapshot{}, fmt.Errorf("%w: nextTimestamp %v must follow prev %v", ErrInvalidSnapshot, nextTimestamp, prev.timestamp)
	}
	if err := regimeTick.Regime.Validate(); err != nil {
		return MarketSnapshot{}, err
	}
	if tickReturns.factors.Regime != regimeTick.Regime || tickReturns.factors.TicksInRegime != regimeTick.TicksInRegime {
		return MarketSnapshot{}, fmt.Errorf("%w: tickReturns (%s, dwell=%d) mismatch regimeTick (%s, dwell=%d)",
			ErrInvalidSnapshot, tickReturns.factors.Regime, tickReturns.factors.TicksInRegime, regimeTick.Regime, regimeTick.TicksInRegime)
	}

	prevMoney := make(map[domain.AssetID]domain.Money, len(prev.prices))
	for id, mp := range prev.prices {
		prevMoney[id] = mp.Price
	}
	nextMoney, err := AdvancePrices(prevMoney, tickReturns)
	if err != nil {
		return MarketSnapshot{}, err
	}

	nextMP := make(map[domain.AssetID]domain.MarketPrice, len(nextMoney))
	for id, m := range nextMoney {
		nextMP[id] = domain.MarketPrice{
			AssetID: id,
			Tick:    regimeTick.Tick,
			Price:   m,
		}
	}

	return NewMarketSnapshot(SnapshotInput{
		Tick:          regimeTick.Tick,
		Timestamp:     nextTimestamp,
		Regime:        regimeTick.Regime,
		TicksInRegime: regimeTick.TicksInRegime,
		Factors:       tickReturns.CommonFactors(),
		Prices:        nextMP,
		Returns:       tickReturns.ReturnsMap(),
		Seed:          prev.seed,
		ScenarioID:    prev.scenarioID,
		PRNGVersion:   prev.prngVersion,
	})
}
