// Package compliance implements the independent, non-bypassable, fail-closed
// Compliance Engine specified for TASK-008 (REQUIREMENTS.md FR-02, FR-07, NFR-07;
// ARCHITECTURE.md §2–§5; DECISIONS.md ADR-003, ADR-009, ADR-012–ADR-014;
// docs/TESTING_STRATEGY.md INV-01, INV-02, INV-06).
//
// Implemented scope:
//   - policy.go: Standalone Policy definition decoupled from Portfolio Agent,
//     canonical SHA-256 PolicyHash and ClientStateHash computation, suitability
//     and scale validation.
//   - types.go: Verdict (APPROVED / REJECTED), structured RuleCode violations,
//     HMAC-SHA256 ApprovalToken binding, ComplianceDecision, CheckRequest, and
//     fail-closed sentinel errors.
//   - engine.go: Concurrency-safe, fail-closed Engine exposing Evaluate,
//     EvaluateBatch, and VerifyApproval. Independently re-derives transaction
//     costs and post-trade weights, cross-verifies RiskAssessment, enforces all
//     client constraints and passive-drift / crash drawdown guardrails, and issues
//     verifiable HMAC-SHA256 approval bindings.
//
// Strict architectural boundaries enforced across this package:
//   - Zero float64 usage in financial or policy calculations.
//   - Completely decoupled from pulse/src/pkg/portfolio (does not inspect
//     PortfolioAgent internals or depend on rebalancing proposal logic).
//   - Never executes trades, modifies balances, or persists database state
//     (Execution and Audit Engines belong to TASK-009).
//   - Fail-closed: any nil pointer, context cancellation, stale/missing policy,
//     invalid/stale MarketSnapshot, malformed TradeProposal, tampered RiskAssessment,
//     or constraint violation results in VerdictRejected.
package compliance
