// Package risk implements the pre-trade and post-trade Portfolio Risk Engine
// specified for TASK-007 (REQUIREMENTS.md FR-06; ARCHITECTURE.md §2–§3, §6;
// DECISIONS.md ADR-005, ADR-009, ADR-010, ADR-012–ADR-014;
// docs/DOMAIN_MODEL.md §1.2–§1.8).
//
// Implemented scope:
//   - types.go: RiskAssessment, StateRiskMetrics, ExposureSnapshot, RiskFlag,
//     AssessmentInput, BatchAssessmentInput/BatchRiskAssessment, and fail-closed errors.
//   - metrics.go: Deterministic zero-float64 calculations for mark-to-market
//     exposure, single-asset concentration, asset-class weights, periodic and
//     annualized volatility (realized NAV returns and pro-forma snapshot-weighted
//     returns using sqrt(252)), peak-to-trough max drawdown, current drawdown,
//     cumulative return, and client-threshold breach flagging.
//   - agent.go: Stateless, concurrency-safe RiskAgent exposing Assess, AssessBatch,
//     and AssessState with fail-closed validation against immutable MarketSnapshots
//     and portfolio fee/state invariants.
//
// Strict architectural boundaries enforced across this package:
//   - Zero float64 usage in financial or statistical calculations (shopspring/decimal only).
//   - Risk Agent evaluates metrics and flags risk-threshold breaches ONLY: it never
//     approves Compliance exceptions, overrides Compliance Engine, executes trades,
//     or mutates portfolio cash or holdings.
//   - Package imports strictly limited to Go standard library, shopspring/decimal,
//     pulse/src/pkg/domain, pulse/src/pkg/market, and pulse/src/pkg/portfolio.
package risk
