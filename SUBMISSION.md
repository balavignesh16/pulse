# PULSE — Yubi Engineering Campus Challenge Submission

**Submission Header:** Problem 5 – Autonomous Portfolio Management System  
**Candidate Name:** Bala  
**Institution & Roll Identifier:** `[CONFIRM: College Name | Roll Number]`  
**GitHub Repository Link:** https://github.com/balavignesh16/pulse  
**Target Commit Hash:** `[UPDATE WITH FINAL FROZEN COMMIT SHA]`

---

## 1. Problem Definition
Execute continuous, autonomous multi-asset portfolio management across **50 distinct client accounts** over a **24-month (504 trading-tick)** horizon with **zero compliance breaches**, **zero unsuitable trades**, exact financial conservation (`Cash + Holdings`), idempotent execution under concurrency, and an immutable audit trail.

## 2. Solution Approach with Use Case
PULSE models wealth management as a decoupled multi-agent pipeline orchestrated in Go with PostgreSQL as the single source of truth:
1. Seed 50 clients across 5 risk profiles (`CONSERVATIVE` to `AGGRESSIVE`) with individualized asset-class bounds, single-asset caps, restricted assets, cash floors, volatility/drawdown limits, and 8 registered `INR` instruments.
2. At each tick (`0..504`), `MarketAgent` emits an immutable `MarketSnapshot`.
3. Disjoint clients run concurrently in a bounded worker pool: `PortfolioAgent` proposes two-phase `SELL`-before-`BUY` rebalances, `RiskAgent` computes pre/post exposure/volatility/drawdown, and `ComplianceEngine` independently approves or rejects each leg.
4. Rejected decisions persist with rule codes (`TX-A`) without touching execution; approved legs settle atomically (`TX-B`) with `SELECT ... FOR UPDATE` row locking and hash-chained audit logging.
- **Key Trade-Off:** Chosen **Modular Monolith (Go + PostgreSQL)** over microservices/Kafka to enforce compliance verification, cash/position settlement, and audit hashing inside single ACID PostgreSQL transactions without distributed saga drift.

## 3. User Interface Design
Operational visibility is provided via structured JSON simulation summaries (`cmd/pulse -simulate`), `/healthz` & `/readyz` HTTP probes, and PostgreSQL telemetry tables (`simulation_runs`, `portfolio_valuations`, `audit_events`) rendered into trajectory/compliance visuals in `docs/assets/`. *(A React + TypeScript UI dashboard, `TASK-013`, remains a future P1 extension.)*

## 4. System Architecture & Technical Approach
- **Zero-`float64` Math:** All calculations use `shopspring/decimal` with Banker's half-even rounding (`ScaleMoney=2`, `ScalePrice=4`, `ScaleQuantity=6`, `ScaleWeight=6`, `ScaleMetric=8`) mapped 1:1 to PostgreSQL `NUMERIC` columns.
- **Deterministic Market Engine:** `SplitMix64 + PCG32` (`StreamRegime`, `StreamFactors`, `StreamIdio`) + discrete Irwin–Hall ($K=12$) shocks drive a 4-state Markov/scheduled two-factor model across `252` synthetic sessions/year.
- **Fail-Closed Compliance & HMAC Binding:** `ComplianceEngine` is decoupled from `portfolio` and signs `APPROVED` decisions with HMAC-SHA256 (`PULSE_COMPLIANCE_HMAC_KEY`), verified inside `ExecutionEngine` against live locked `portfolios` rows.

## 5. Invariants, Concurrency & Edge Conditions
- **`INV-01` Approved-Only Execution:** Every `executions` row links to an `APPROVED` decision and passes cryptographic token verification inside `TX-B`.
- **`INV-02` Zero Post-Trade Violations:** Restricted assets, equity ceilings, and cash floors are enforced on every settled tick.
- **`INV-03` Idempotency:** Global `UNIQUE(idempotency_key)` and `UNIQUE(proposal_id)` prevent double-fills across concurrent retries.
- **`INV-04` Financial Conservation:** `ReconcileClientLedger` verifies exact cash/position conservation ordered by `audit_events.event_seq`.
- **`INV-05` Atomicity & Recovery:** Mid-TX fault injection and `context.Cancel` roll back cleanly; interrupted runs resume from `last_completed_tick`.
- **`INV-06` & `INV-07` Audit & Replay:** SHA-256 `audit_events` chain + `BEFORE UPDATE OR DELETE` trigger (`trg_audit_events_immutable`), plus multi-worker vs. single-worker replay parity.

## 6. Empirical Benchmarks & Performance Metrics
- **Environment:** Go `1.24.5` (`GOTOOLCHAIN=local`), PostgreSQL `16.6-alpine3.21` (Docker on Windows host, `localhost:5433`), `50` seeded clients × `504` ticks (`full-cycle`), `WorkerCount=6`.
- **Measured Integration Run (`TestSimulationFull50Clients504TicksAndInvariantsUnder180s`):** **80.4s** (`80,406 ms` — under the 180s mandate).
- **Measured Full CLI Showcase (`RUN-SHOWCASE-50x504` including auto-migrate + auto-seed + `INV-01`–`INV-06`):** **152.4s** (`152,415 ms`), **39,463** proposals, **2,483** approved & settled executions, **36,980** rejected with persisted rule codes, **0** execution failures, **INR 308,653.70** fees, **120,872** hash-chained audit events, and **100% invariant pass**.

## 7. Trade-Off Analysis & Scalability Limits
- **Trade-Off:** Client-level ACID transactions (`TX-A`, `TX-B`) + batched `portfolio_valuations` (`TX-C` per tick) preserve `ADR-015` per-client parallelism while keeping `INV-05` atomicity.
- **10× Scale Bottleneck:** `audit_chain_head ... FOR UPDATE` serializes all concurrent writers onto a single global lock during `TX-A`/`TX-B` commits, dominating wall-clock latency at 500 clients (~10× throughput). **Remediation:** Shard `audit_chain_head` per `client_id` (or periodic Merkle-tree anchor commits) to eliminate global write serialization.

## 8. AI Assistance Audit Log (Mandatory)
- **Tools Used:** Antigravity AI Coding Assistant (Gemini 4 Hydrogen) and independent read-only review agent (Flint).
- **Genuine AI Flaw & Fix (`TASK-004` -> `TASK-004A`):** The AI initially assumed `shopspring/decimal.StringFixed(n)` preserved Banker's half-even rounding when formatting values for PostgreSQL `NUMERIC` columns. Independent review detected `StringFixed` actually delegates to half-away-from-zero `Round(n)` (`0.0000005` @ 6dp formatted to `0.000001` instead of `0.000000`). **Fix:** Routed all repository writes and reads explicitly through `domain.RoundQuantity`/`RoundPrice`/`RoundMoney`/`RoundWeight`/`RoundMetric` before `StringFixed`, verified with boundary regression tests.
