// Package portfolio implements the deterministic Portfolio Agent and rebalancing
// decision engine specified for TASK-006 (REQUIREMENTS.md FR-05, NFR-01/NFR-02;
// ARCHITECTURE.md §2–§3; DECISIONS.md ADR-001, ADR-003, ADR-005, ADR-009–ADR-014;
// docs/DOMAIN_MODEL.md §1.2–§1.11, §3).
//
// Implemented scope:
//   - config.go: Validated ClientConstraints, RebalancePolicy, and
//     ClientPortfolioConfig enforcing fixed DefaultUniverse membership, cash
//     separation, risk-tier suitability, and defensive deep cloning.
//   - state.go: Atomic, non-aliasing initial portfolio construction, deep cloning,
//     and read-only post-proposal state projection helpers.
//   - valuation.go: Canonical mark-to-market valuation, per-asset/category weights,
//     and allocation drift computed strictly against validated immutable
//     market.MarketSnapshot instances.
//   - rebalance.go: Deterministic, zero-float64 two-phase (SELL then BUY) drift-band
//     rebalancing and trade-intent generation using domain.CalculateTransactionCost,
//     minimum cash buffer protection, single-asset/equity cap guards, turnover limits,
//     cost-efficiency micro-trade filtering, and deterministic SHA-256-derived
//     ProposalID / IdempotencyKey generation.
//   - agent.go: Concurrency-safe, fail-closed PortfolioAgent exposing both
//     registered-client Evaluate and stateless EvaluateWithConfig entrypoints.
//
// Strict architectural boundaries enforced across this package:
//   - Zero float64 usage in financial calculations (shopspring/decimal only).
//   - Portfolio Agent proposes TradeProposals ONLY: it never executes trades,
//     mutates persisted account balances, overrides Risk/Compliance limits, or
//     approves its own proposals (Compliance Engine in TASK-008 is independent and
//     fail-closed; Execution Engine in TASK-009 owns atomic settlement).
//   - Package imports strictly limited to Go standard library, shopspring/decimal,
//     pulse/src/pkg/domain, and pulse/src/pkg/market.
package portfolio
