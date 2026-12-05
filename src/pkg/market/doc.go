// Package market implements the deterministic synthetic market data engine
// specified in docs/design/TASK-005-DESIGN.md (Revision 9, ADR-019).
//
// Implemented scope:
//   - TASK-005A & TASK-005B (prng.go): SplitMix64, PCG32 (XSH-RR), fixed
//     domain-separation salts (StreamRegime, StreamFactors, StreamIdio),
//     unbiased NextUint32N, and discrete Irwin-Hall (K = 12, M = 10^6) bounded
//     sampler (mean 0, support [-5.999994, +5.999994], variance 1 - 10^-12,
//     excess kurtosis -(10^12 + 1) / (10 * (10^12 - 1)); approximation distinct
//     from continuous Irwin-Hall and unbounded N(0, 1)).
//   - TASK-005C Part A (calendar.go): Deterministic synthetic 252-session/year
//     IST (+05:30) calendar over simulated Gregorian years (zero time.Now, zero
//     OS tzdata lookups; does not claim real NSE/BSE holiday parity).
//   - TASK-005C Part B (regime.go): Four-state Regime definitions, contiguous
//     RegimeSchedule + stress presets, and frozen 4x4 10,000-bps Markov regime
//     engine enforcing MinDwellTicks = 15, uniform post-16-tick sampling, no
//     direct NORMAL/WHIPSAW -> RECOVERY transitions, and RECOVERY -> CRASH relapse.
//   - TASK-005D (model.go): Unit-safe BasisPoints & FactorBeta types, frozen 8-asset
//     x 4-regime parameter calibration, episode-relative WHIPSAW pulse, common
//     market/rate factor generation (StreamFactors), idiosyncratic Irwin-Hall K=12
//     shocks in DefaultUniverse order (StreamIdio), worst-case R_min validation,
//     and exact zero-float64 two-factor return calculation.
//   - TASK-005E (snapshot.go): Initial price defaults/validation, exact RoundPrice
//     (4dp half-to-even) single-rounding price updates, fail-closed
//     ErrGeneratedPriceNonPositive enforcement (zero clamping), constant 1.0000 INR
//     CASH_INR invariant, and immutable-by-interface MarketSnapshot with defensive
//     copies and atomic single-tick transition helpers.
//   - TASK-005F (generator.go, agent.go): GeneratorConfig validation, deterministic
//     Generator orchestrating Tick 0..TotalTicks snapshots (GenerateAll / AdvanceTick /
//     Reset), and stateful MarketAgent cursor enforcing horizon bounds, context
//     cancellation, history lookup, and atomic single-tick advancement.
//
// Downstream agents (Portfolio, Risk, Compliance, Execution, Audit, Coordinator)
// and UI remain outside this package and unimplemented.
//
// Architectural boundaries enforced across this package:
//   - Zero float64 usage in financial or stochastic calculations.
//   - Zero global mutable PRNG state (all streams are explicit, caller-owned instances).
//   - Package imports strictly limited to Go standard library, shopspring/decimal,
//     and pulse/src/pkg/domain.
package market
