# PULSE — Development Roadmap

> **Working Target Cutoff:** Sunday, December 6, 2026 at 5:00 PM IST *(confirm exact date/time with campus coordinator)*
> **Project Start:** December 3, 2026 (Phase 0)
> **Strategy:** Prioritize a rock-solid, invariant-verified, reproducible MVP before important enhancements or optional UI polish.

---

## Priority Legend

- **P0 (Must-Have):** Required for Yubi Problem 5 correctness, invariants, reproducibility, or submission schema.
- **P1 (Important):** Substantially strengthens evaluation pillars (UI visibility, advanced stress regimes, diagnostic reporting).
- **P2 (Optional):** Nice-to-have polish only if P0 and P1 are verified and deadline buffer remains.

---

## Critical Path to Submission

```text
TASK-001 (Phase 0: Docs & Blueprint)
   └─► TASK-002 (Scaffolding, Go Module, Docker & Pinned Deps)
          ├─► TASK-003 (Financial Math & Domain Core)
          │      ├─► TASK-005 (Market Data Generator & Market Agent)
          │      ├─► TASK-006 (Portfolio Agent)
          │      ├─► TASK-007 (Risk Agent)
          │      └─► TASK-008 (Independent Compliance Engine)
          └─► TASK-004 (PostgreSQL Schema, Migrations & 50-Client Seed)
                 └─► TASK-009 (Atomic Execution Engine & Audit Engine)
                        └─► TASK-010 (50-Client, 24-Month Simulation Coordinator)
                               ├─► TASK-011 (Invariant, Concurrency & Adversarial Tests)
                               ├─► TASK-012 (Benchmarks & 10x Scale Analysis)
                               └─► TASK-013 (React + TS Dashboard [P1])
                                      └─► TASK-014 (One-Command Run, SUBMISSION.md, Final Freeze)
```

---

## Phase 0 — Project Initialization & Blueprint

### `TASK-001`: Project Initialization, Master Documentation & Blueprint
- **Priority:** P0
- **Dependencies:** None
- **Scope:** Inspect existing workspace, preserve `VIT X Yubi Assignment .pdf`, create directory structure (`docs/`, `docs/architecture/`, `src/`, `tests/`), and author all governance and blueprint documents.
- **Completion Criteria:**
  - All 9 root documentation files exist and are internally consistent.
  - `docs/` contains all 5 design blueprints and `docs/architecture/`.
  - Unresolved technical/domain questions and assumptions are explicitly listed for human review.
  - A fresh AI agent can read the docs and immediately understand the system and `TASK-002`.

---

## Phase 1 — Foundation, Reproducible Build & Domain Core

### `TASK-002`: Repository Scaffolding, Build Configuration & Dependency Pinning *(Implemented; Docker runtime & `-race` verification pending host Docker/64-bit C toolchain)*
- **Priority:** P0
- **Dependencies:** `TASK-001` + resolution of repo Go module placement (`ADR-007` — resolved).
- **Scope:**
  - Initialize Go module (`go.mod` / `go.sum`) with pinned Go version and minimal dependencies (`go 1.24.5`, `pgx/v5 v5.7.2`).
  - Create reproducible `Dockerfile` (`golang:1.24.5-alpine3.21` + `alpine:3.21` non-root) and `docker-compose.yml` (`postgres:16.6-alpine3.21`).
  - Create cross-platform `Makefile` supporting `build`, `run`, `test`, `test-race`, `fmt`, `vet`, `clean`.
  - Verify Go build, vet, unit/smoke tests, and Compose config syntax; run `docker build` / `docker compose up` / `make test-race` once Docker Desktop / 64-bit C compiler is available.
- **Completion Criteria:**
  - `go mod verify`, `go build ./...`, `go vet ./...`, and `make test` pass cleanly *(Verified 2026-12-03)*.
  - `docker compose build` & `go test -race ./...` succeed *(Pending Docker daemon startup & 64-bit `gcc`/Linux container)*.

### `TASK-003`: Financial Domain Core & Precision Arithmetic *(Accepted 2026-12-04)*
- **Priority:** P0
- **Dependencies:** `TASK-002`, `ADR-009` (`shopspring/decimal` v1.6.0), `ADR-010` (504 daily ticks), `ADR-011` (INR + 8 synthetic instruments), `ADR-012`–`ADR-014`.
- **Scope:**
  - Implemented core domain types under `src/pkg/domain/` (`Currency`, `Money`, `Asset`, `AssetCategory`, `MarketPrice`, `Client`, `InvestmentObjective`, `RiskProfile`, `AllocationWeights`, `Position`, `Portfolio`, `TradeSide`, `TradeProposal`, `FeeSchedule`, `RiskMetrics`) enforcing fixed `DefaultUniverse` registration.
  - Implemented deterministic, zero-`float64` financial math helpers (canonical NAV vs. display valuation, weights, drift, returns, Newton-Raphson `DecimalSqrt`, sample volatility, max drawdown, single-rounding transaction costs, and Banker's Rounding policy).
- **Completion Criteria:**
  - Zero `float64` usage in financial calculations *(Verified 2026-12-04)*.
  - Independent re-review (`docs/reviews/TASK-003-REVIEW-2.md`) + `R-01`–`R-05` cleanup pass completed (`97.2%` domain coverage, WSL `-race` pass) *(Verified 2026-12-04)*.

### `TASK-004`: PostgreSQL Schema, Migrations & 50-Client Generator *(Accepted 2026-12-04; includes `TASK-004A` & `TASK-004C`)*
- **Priority:** P0
- **Dependencies:** `TASK-002`, `TASK-003` (accepted), `ADR-015`–`ADR-018` (`UD-004` resolved).
- **Scope:**
  - Implemented ordered embedded PostgreSQL migrations (`src/pkg/storage/migrations/00001_initial_schema.sql` and `00002_enforce_registered_assets.sql`) via pinned `pressly/goose/v3 v3.25.0` for `clients`, `assets`, `client_restricted_assets`, `portfolios`, `positions`, `target_allocations`, and `market_prices`.
  - Implemented deterministic, idempotent 8-asset + 50-client generator (`src/pkg/storage/seed/`) and PostgreSQL repository/locking foundation (`SELECT ... FOR UPDATE`, half-even write/read rounding, fixed-universe enforcement in `src/pkg/storage/postgres/`).
  - Fixed `TASK-002` finding `F-01`/`F-08` (`/readyz` 503 when DB configured but unreachable) and `F-03` (`PULSE_DB_MAX_CONNS` `int32` overflow).
  - Resolved independent review Medium findings `M-01` & `M-02` in `TASK-004A` (`docs/reviews/TASK-004A-REVIEW.md`); residual Low findings `L-01`–`L-04` are formally recorded as deferred.
- **Completion Criteria:**
  - Full repository checks (`go test -count=1 -cover ./...`, `go vet ./...`, `go build ./...`, `go mod verify`) pass *(Verified 2026-12-04)*.
  - Live PostgreSQL integration suite (`tests/integration/storage_postgres_test.go`: all 5 tests including migrations, 50-client seeding, constraints/precision, concurrent locking, and rollback) passes against PostgreSQL *(Verified 2026-12-04)*.

---

## Phase 2 — Multi-Agent Engines & Compliance Core

### `TASK-005`: Synthetic Market Data Engine & Market Agent *(Design Accepted & Frozen — Revision 9 / `ADR-019` `Accepted — Design Only`; `TASK-005A`–`TASK-005F` Accepted)*
- **Priority:** P0
- **Dependencies:** `TASK-003` (accepted), `TASK-004` (accepted), `ADR-019` (`Accepted — Design Only`, Revision 9 approved following independent final review `PASS` with zero open findings)
- **Sub-task Breakdown & Scope:**
  - **`TASK-005A` (PRNG Foundation — Accepted):** `src/pkg/market/doc.go`, `prng.go`, `prng_test.go` (`SplitMix64`, `PCG32` XSH-RR, `StreamRegime`/`StreamFactors`/`StreamIdio` fixed `ADR-019` salts, unbiased `NextUint32N`; `T-05A-F-01`–`T-05A-F-04` resolved; `98.0%` coverage; WSL `-race` pass).
  - **`TASK-005B` (Discrete Irwin–Hall $K=12$ Sampler — Accepted):** `IrwinHallFromDraws`, `TryNextIrwinHall`, `NextIrwinHall` in existing `src/pkg/market/` files, zero new dependencies, `12` sequential unbiased draws, support `[-5.999994, +5.999994]`, mean `0`, variance `0.999999999999`, excess kurtosis analytically verified (`99.2%` coverage, WSL `-race` pass, `T-05B-F-01` closed).
  - **`TASK-005C` (Synthetic Trading Calendar + Market Regime Engine — Accepted):** `calendar.go`, `calendar_test.go`, `regime.go`, `regime_test.go`, `doc.go` — **252 sessions/year**, **504 over two years** in **IST**, four-state **Markov engine** with **15-tick minimum dwell**, and `RegimeSchedule` presets (`94.4%` coverage, WSL `-race` pass, `T-05C-F-01` closed).
  - **`TASK-005D` (Market Factors & Asset Return Generation — Accepted):** `model.go`, `model_test.go`, `doc.go` — unit-safe `BasisPoints`/`FactorBeta`, **8 assets × 4 regimes** parameter verification, seed-`20261204` return vectors, `StreamFactors`/`StreamIdio` consumption, deterministic replay, AST zero-float check, WSL `-race` pass, **`90.6%`** coverage (`T-05D-F-01` closed).
  - **`TASK-005E` (Price Engine & Immutable Market Snapshots — Implemented and Accepted):** `snapshot.go`, `snapshot_test.go`, `doc.go` (zero new dependencies) — Tick `0` initial prices, 4dp half-even `RoundPrice` updates, fail-closed `ErrGeneratedPriceNonPositive` (zero clamping), constant `1.0000 INR` `CASH_INR`, immutable defensive-copied `MarketSnapshot`, `BuildInitialSnapshot`, and atomic `AdvanceSnapshot`; **`89.6%`** independent market coverage; formatting, vet, market tests, **WSL race test**, full Go tests (live `PULSE_TEST_DATABASE_URL` integration tests skipped when unset; Windows native `-race` blocked by 32-bit `cc1.exe`), build, and `go mod verify` passed; Flint verdict **`PASS WITH FINDINGS`**, **`T-05E-F-01`** (Info documentation-record lag) sole finding resolved here.
  - **`TASK-005F` (`Generator` Orchestration & `MarketAgent` — Implemented and Accepted):** `generator.go`, `generator_test.go`, `agent.go`, `agent_test.go`, `doc.go` (zero new dependencies) — deterministic `Generator`/`GeneratorConfig` (`0..504`) and stateful `MarketAgent` integrating calendar, PRNG streams, four-state regime engine, factor/return generation, price engine, and immutable `MarketSnapshot`; **`89.8%`** independent market coverage; `gofmt`, `go vet ./...`, market tests, **WSL race test**, full Go tests (5 live `PULSE_TEST_DATABASE_URL` integration tests skipped when unset; native Windows `-race` fails on 32-bit MinGW `gcc`/`cc1.exe`, WSL `-race` passed), `go build ./...`, and `go mod verify` passed; Flint verdict **`PASS WITH FINDINGS`**, accepted by project owner; **`T-05F-F-01`** (Low, non-blocking: single shared `Generator` or `MarketAgent` instance is not synchronized for concurrent access; independent instances race-tested under WSL `-race`; same-instance concurrency not required by frozen design) and **`T-05F-F-02`** (Info, record lag closed here).
  - **`TASK-007` Onward & Downstream Components — Deferred Scope Note:** Compliance (`TASK-008`), Execution/Audit (`TASK-009`), Simulation Coordinator (`TASK-010`), and UI (`TASK-013`) remain **not started** (PostgreSQL `market_prices` persistence remains owned by `TASK-010` per `UD-009`).
- **Completion Criteria:**
  - Same seed produces identical price series.
  - Out-of-sample and crash scenarios verified via unit tests (no negative/NaN/Inf prices).

### `TASK-006`: Portfolio Agent & Rebalancing Engine *(Implemented and Accepted — `84.8%` coverage)*
- **Priority:** P0
- **Dependencies:** `TASK-003` (accepted), `TASK-005A`–`F` (accepted)
- **Scope (`src/pkg/portfolio/`: `doc.go`, `config.go`, `state.go`, `valuation.go`, `rebalance.go`, `agent.go` + unit & 50-client regression suites; zero new dependencies):**
  - Implemented `ClientConstraints`, `RebalancePolicy`, `ClientPortfolioConfig` (deep clones, risk-tier & restricted-asset suitability), `NewInitialPortfolio` / `ClonePortfolio` / `ProjectPortfolioAfterProposals`, `EvaluateValuation` against immutable `MarketSnapshot`, deterministic zero-`float64` two-phase SELL-before-BUY `EvaluateRebalance` incorporating `domain.CalculateTransactionCost` and micro-trade cost-efficiency guards, and concurrency-safe `PortfolioAgent`.
  - **Verification & Flint Review (`PASS WITH FINDINGS`):** Portfolio package coverage **`84.8%`**; `gofmt`, `go vet ./...`, portfolio tests, **WSL race test**, full Go tests (live `PULSE_TEST_DATABASE_URL` integration tests skipped when unset), `go build ./...`, and `go mod verify` passed. Accepted by project owner with **`T-06-F-01`** (Low, non-blocking — **NOT fixed**: `ProjectPortfolioAfterProposals` trusts supplied `Cost.GrossNotional` and `Cost.Fee` instead of independently re-deriving/validating them; actual `EvaluateRebalance` proposals are consistent; documented as defensive robustness limitation for future consideration) and **`T-06-F-02`** (Info, documentation lag closed here).
- **Completion Criteria:**
  - Unit tests confirm deterministic proposal generation and accurate target-drift calculations across varied client objectives.

### `TASK-007`: Risk Engine *(Implemented / Accepted — Flint `PASS WITH FINDINGS`, `85.7%` coverage)*
- **Priority:** P0
- **Dependencies:** `TASK-003` (accepted), `TASK-005A`–`F` (accepted), `TASK-006` (accepted)
- **Scope (`src/pkg/risk/`: `doc.go`, `types.go`, `metrics.go`, `agent.go`, `risk_test.go`, `regression_test.go`; zero new dependencies):**
  - Implemented stateless, concurrency-safe `RiskAgent` (`Assess`, `AssessBatch`, `AssessState`) evaluating zero-`float64` pre-trade and projected post-trade periodic/annualized volatility (realized NAV returns and pro-forma snapshot-weighted returns using `sqrt(252)`), historical/rolling max drawdown and current drawdown, cumulative return, single-asset concentration, asset-class exposures, `IsRiskReducing` directionality, independently computed fees via `domain.CalculateTransactionCost`, and structured threshold breach `RiskFlag` annotations with fail-closed validation against stale/mismatched `MarketSnapshot`s and reference prices.
  - **Verification & Independent Flint Review (`PASS WITH FINDINGS`):** Risk package coverage **`85.7%`**; `gofmt`, `go vet ./...`, risk tests, **WSL race test**, full Go tests (live PostgreSQL integration tests skipped because `PULSE_TEST_DATABASE_URL` was unset; native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, WSL `-race` passed), `go build ./...`, and `go mod verify` passed. Accepted by project owner with zero blocking findings and sole finding **`T-07-F-01`** (Info, non-blocking, documentation lag) remediated by this update.
  - **Remaining Gate:** **`TASK-009` Execution/Audit, `TASK-010` Simulation Coordinator, and `TASK-013` UI remain not started.**
- **Completion Criteria:**
  - Unit tests verify drawdown, volatility, and post-trade projected exposure calculations against hand-computed reference values.

### `TASK-008`: Independent Compliance Engine (Non-Bypassable Gate) *(Implemented / Accepted — Flint `PASS WITH FINDINGS`, `80.0%` coverage)*
- **Priority:** P0
- **Dependencies:** `TASK-003` (accepted), `TASK-007` (accepted)
- **Scope (`src/pkg/compliance/`: `doc.go`, `policy.go`, `types.go`, `engine.go`, `engine_test.go`, `regression_test.go`; zero new dependencies):**
  - Implemented standalone `Engine` (`Evaluate`, `EvaluateBatch`, `VerifyApproval`) decoupled from `src/pkg/portfolio`, independently computing transaction costs and post-trade weights, cross-checking `RiskAssessment`, enforcing all client suitability/restricted-asset/risk-tier/cash/concentration/category/volatility/drawdown/order-size/turnover constraints, and issuing verifiable HMAC-SHA256 `ApprovalToken` state/policy/tick bindings.
  - **Verification & Independent Flint Review (`PASS WITH FINDINGS`):** Compliance package coverage **`80.0%`**; full Go tests, `go vet`, build, `go mod verify`, and **WSL race test** passed (PostgreSQL integration tests skipped because `PULSE_TEST_DATABASE_URL` was unset; native Windows `-race` blocked by 32-bit `gcc`/`cc1.exe`, WSL `-race` passed). Accepted by project owner with findings:
    - **`T-08-F-01` (Medium, non-blocking — Documented Limitation, Accepted):** Partial `RiskAssessment` cross-validation (verifies identity/tick/version, `FeeCost`, pre/post `NAV`, and post weights rather than full recomputation of volatility/drawdown metrics); hardening limitation accepted.
    - **`T-08-F-02` (Low, non-blocking — Remediated):** Corrected inaccurate `EvaluateBatch` comment claiming an `AccountVersion+1` projection in `src/pkg/compliance/engine.go` with no runtime change.
    - **`T-08-F-03` (Low):** Mixed-batch projection mismatches can fail closed with `RuleRiskAssessmentMismatch`.
    - **`T-08-F-04`:** Regression test verified 50 clients × **46 ticks** (`0..45`), **not** the full 504-tick horizon.
    - **`T-08-F-05` (Info, remediated):** Documentation lag resolved by this update (`FR-02` and `FR-07` updated to `Implemented`).
    - **`T-08-F-06`:** `NewDeterministicEngine` key is not a production secret; production requires a securely managed strong key (`NewEngine`). Replay protection relies on state/policy/tick binding; execution-layer idempotency remains in `TASK-009`.
  - **Remaining Gate:** **`TASK-009` Execution/Audit, `TASK-010` Simulation Coordinator, and `TASK-013` UI remain not started.**
- **Completion Criteria:**
  - Exhaustive unit and adversarial tests proving boundary conditions (exact limit pass vs. 1-bps breach reject, prohibited instrument reject, stale/corrupt proposal reject).

### `TASK-009`: Atomic Execution Engine & Immutable Audit Engine *(Implemented / Accepted — Flint `PASS WITH FINDINGS`, `72.5%` combined audit/execution coverage)*
- **Priority:** P0
- **Dependencies:** `TASK-004`/`TASK-004A` (accepted), `TASK-008` (accepted)
- **Scope (`src/pkg/storage/migrations/00003_execution_audit_tables.sql`, `src/pkg/config/config.go`, `src/pkg/audit/`, `src/pkg/execution/`, `tests/integration/execution_audit_postgres_test.go`; zero new external dependencies):**
  - Implemented additive PostgreSQL migration `00003_execution_audit_tables.sql` (`trade_proposals`, `risk_assessments`, `compliance_decisions`, `executions` with global `UNIQUE(idempotency_key)` & `UNIQUE(proposal_id)`, `audit_chain_head` seeded `'GLOBAL'`, and append-only `audit_events` guarded by `trg_audit_events_immutable` `BEFORE UPDATE OR DELETE`, plus `-- +goose Down`).
  - Added `ComplianceHMACKey` (`PULSE_COMPLIANCE_HMAC_KEY`) config validation (`>= 16` bytes when set; required when `PULSE_ENV=production`).
  - Implemented `audit.Recorder` (`src/pkg/audit/`) serializing global hash-chain appends via `audit_chain_head ... FOR UPDATE`, canonical sorted-key JSON serialization, length-prefixed SHA-256 chain hashing, explicit stage/failure logging (`RecordProposal`, `RecordRiskAssessment`, `RecordComplianceDecision`, `RecordExecutionInTx`, separate-TX `RecordExecutionFailure`), `ListBy*` queries, `VerifyChainIntegrity`, and `VerifyAuditCompleteness`.
  - Implemented `execution.Engine` & `ReconcileClientLedger` (`src/pkg/execution/`) acquiring per-client `portfolios ... FOR UPDATE` locks prior to `audit_chain_head`, re-verifying HMAC `ApprovalToken`s via `compliance.Engine.VerifyApproval` inside the settlement TX, settling single legs and atomic multi-leg batches (`Execute`, `ExecuteApprovedBatch`), enforcing idempotent retries vs. `ErrIdempotencyConflict`, and rolling back failed/cancelled TXs (`context.WithoutCancel(ctx)` cleanup + separate-TX `EXECUTION_FAILURE`).
  - **Verification & Independent Flint Review (`PASS WITH FINDINGS` — Recommended Acceptance, Zero Critical/High Findings):**
    - **Live PostgreSQL 16.6 (`postgres:16.6-alpine3.21`) & Full Suite:** With `PULSE_TEST_DATABASE_URL` set against PostgreSQL on `127.0.0.1:5433`, **11/11** integration tests in `tests/integration/...` (`6` new execution/audit tests + `5` storage tests), full Go tests (`go test -count=1 ./...`), `go vet ./...`, `go build ./...`, `go mod verify`, and **WSL race tests** (`wsl go test -race -count=1` on `audit`, `execution`, `config`, and all `11` live PostgreSQL tests in `tests/integration`) passed with zero skips. *(Note: when `PULSE_TEST_DATABASE_URL` is unset, live PostgreSQL integration tests skip and do not verify DB paths; native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, while WSL `-race` passed.)*
    - **Coverage:** Combined statement coverage across `src/pkg/audit` + `src/pkg/execution` (with live PostgreSQL integration tests) = **`72.5%`**; standalone package unit coverage: `audit` **`26.7%`**, `execution` **`12.1%`**, `config` **`73.2%`**.
    - **Accepted Findings (`T-09-F-01`–`T-09-F-14` — Unresolved Findings Documented Open, Not Fixed):**
      - `T-09-F-01` (Medium, open): `PULSE_COMPLIANCE_HMAC_KEY` is validated in `config` but not yet wired into production engine construction (`NewEngine` wiring required before deployment; never use `NewDeterministicEngine` as a production secret).
      - `T-09-F-02` (Medium, open): Rejected compliance decisions and violated rules are not persisted as `COMPLIANCE_DECISION(REJECTED)` events by the execution path (`EXECUTION_FAILURE` is recorded when execution rejects; caller/coordinator `TASK-010` owns rejected compliance decision persistence).
      - `T-09-F-03` (Medium, open): `ReconcileClientLedger` orders by `account_version_before, executed_at, execution_id`; same-version batch legs can replay out of settlement order (recommend ordering by `audit_events.event_seq` / explicit leg index).
      - `T-09-F-04` (Low, open): SQL constraints on `executions` do not independently enforce `compliance_decisions.verdict = 'APPROVED'` or cross-column equality.
      - `T-09-F-05` (Low, open): `parseRoundedDecimal` uses `Round` instead of `RoundBank` (DB `NUMERIC` inputs are already scaled on write, though the helper differs from half-even convention).
      - `T-09-F-06` (Low, open): Optional `RiskAssessment` persistence is not independently re-validated by execution.
      - `T-09-F-07` (Low, open): `ExecuteApprovedBatch` verifies later legs incrementally against prior legs applied inside TX (atomic rollback preserved on failure).
      - `T-09-F-08`–`T-09-F-13` (Info, open): Global `audit_chain_head FOR UPDATE` serial throughput & lock-order DAG (`T-09-F-08`); trigger immutability vs. superuser/DDL boundary (`T-09-F-09`); non-deterministic `crypto/rand` default event/execution IDs when caller IDs omitted (`T-09-F-10`); `VerifyAuditCompleteness` checks stage parity rather than hash verification (`VerifyChainIntegrity` checks hashes, `T-09-F-11`); `00003` `-- +goose Down` inspected statically without runtime `Up->Down->Up` integration run (`T-09-F-12`); post-commit crash recovery via idempotent retry & `WithoutCancel` cleanup boundaries (`T-09-F-13`).
      - `T-09-F-14` (Info, closed): Documentation-record lag remediated by this closure.
  - **Remaining Gate:** **`TASK-010` Simulation Coordinator and `TASK-013` UI remain not started.** Do not claim production readiness.
- **Completion Criteria:**
  - Integration tests prove: unapproved/forged/stale trades cannot execute, duplicate idempotency keys never double-fill, simulated pre-commit DB errors & cancellations roll back completely with zero partial state, and ledger reconciliation/audit immutability hold *(Verified 2026-12-05 against PostgreSQL 16.6)*.

---

## Phase 3 — End-to-End Orchestration & Concurrency

### `TASK-010`: 50-Client, 24-Month Multi-Agent Simulation Coordinator *(Accepted — Flint `PASS WITH FINDINGS`; `T-10-X-02`/`02a`/`02b` Remediation Complete)*
- **Priority:** P0
- **Dependencies:** `TASK-005`, `TASK-006`, `TASK-007`, `TASK-008`, `TASK-009` (all accepted)
- **Scope (`00004_simulation_run_tables.sql`, `simulation_repo.go`, `src/pkg/simulation/`, `src/cmd/pulse/`, `reconcile.go` `T-09-F-03`, `engine.go` `T-10-X-02b`):**
  - Implemented `00004` (`simulation_runs`, `portfolio_valuations`, `UD-009` `run_id` scoping on `market_prices` preserving legacy `run_id=''` compatibility), `Coordinator` (single-goroutine `MarketAgent`, bounded worker pool, `FlushTickBarrier`, `ResumeRunID`), `VerifyRunInvariants` (`INV-01`–`INV-04`, `INV-06`), `cmd/pulse -simulate` with `PULSE_COMPLIANCE_HMAC_KEY` (`T-09-F-01`), `PersistEvaluatedBatch` (`T-09-F-02`), and `event_seq` reconciliation ordering (`T-09-F-03`).
  - **Flint Review (`PASS WITH FINDINGS`, `88.6s` `50×504`, `67.4%` combined coverage) & Remediation Pass:** `T-10-X-02` (**JUSTIFIED DESIGN DEVIATION** — all-approved single-TX settlement vs mixed-batch `TX-A`+`TX-B`, regression-tested), `T-10-X-02a` (**FIXED / VERIFIED INVARIANT** — unique `ClientID` enforcement guarantees `<=1` fresh batch/client/tick), `T-10-X-02b` (**FIXED** — `ErrCommitOutcomeIndeterminate`, `RolledBack: false`/`OutcomeStatus: "INDETERMINATE"`, `CheckRunINV06Parity` safeguard, ack-loss + retry regression test). Accepted by project owner.
- **Completion Criteria:**
  - End-to-end 50-client, 24-month run completes cleanly on PostgreSQL (`< 180s`) with zero compliance breaches, `INV-01`–`INV-07` verified, and deterministic replay parity *(Accepted)*.

---

## Phase 4 — Verification, Adversarial Hardening & Benchmarks

### `TASK-011`: Invariant, Concurrency & Adversarial Test Suite *(Accepted — Flint `PASS WITH FINDINGS`)*
- **Priority:** P0
- **Dependencies:** `TASK-010` (accepted)
- **Scope (`tests/internal/pgtest/`, `tests/adversarial/`, `tests/invariants/`, `tests/concurrency/`):**
  - Implemented system-wide live PostgreSQL 16.6 verification suites:
    - `tests/invariants/system_invariants_test.go`: `INV-07` replay parity (`WorkerCount=1` vs `8` across `5050` `portfolio_valuations` core balance/weight/version fields, `240` `positions`, `808` `market_prices`, and `240` `compliance_decisions` tick/client/verdict/violated_rules) and full `50×504` `ProfileMarkov` horizon (`INV-01`–`INV-06`, `VerifyChainIntegrity`, `VerifyAuditCompleteness`).
    - `tests/concurrency/race_stress_test.go`: `12`-worker `Coordinator.Run` concurrently with `VerifyChainIntegrity`, `ListByRun`, and `ReconcileClientLedger` (`0` errors, `0` races under WSL `-race`).
    - `tests/adversarial/rogue_and_policy_test.go` & `out_of_sample_crash_test.go`: end-to-end rogue proposal blocking, dynamic DB policy mutation (`FR-02`), near-boundary single-asset probe, and out-of-sample seeds + `100`-tick `ProfileSharpCrash` (`INV-01`–`INV-06` satisfied).
  - **Flint Independent Review (`PASS WITH FINDINGS; independently acceptable`):** `INV-01`–`INV-07` independently reviewed and demonstrated. Findings `T-11-F-01`–`T-11-F-15` are all non-blocking (per-ID severity table not present in `docs/reviews/`; key limitations documented: `INV-07` omits some valuation/decision/execution/audit fields, no dedicated cross-client token replay assertion, single-asset probe is near-boundary rather than exact fee-adjusted threshold, extreme-crash lacks threshold-specific assertions, `readerCycles > 0` not asserted, and DB tests skip when `PULSE_TEST_DATABASE_URL` is unset).
- **Completion Criteria:**
  - All unit, integration, `-race`, invariant, concurrency, and adversarial suites pass 100% against live PostgreSQL 16.6 with **0 skipped tests** *(Accepted — Flint `PASS WITH FINDINGS`)*.

### `TASK-012`: Quantitative Benchmarks & 10x Scalability Profiling *(Accepted — Flint `PASS WITH FINDINGS`)*
- **Priority:** P0
- **Dependencies:** `TASK-010` (accepted)
- **Scope (`tests/benchmarks/micro_benchmarks_test.go`, `tests/benchmarks/e2e_scale_benchmarks_test.go`, `docs/BENCHMARKS.md`):**
  - Added reproducible Go `testing.B` microbenchmarks (`MarketGeneration504Ticks` `30.34 ms`, `PortfolioEvaluateRebalance` `54.4 µs`, `RiskAssess` `130.7 µs`, `ComplianceEvaluate` `25.7 µs`, `ExecutionSingleTradePostgres` `13.08 ms` / `p50=12.65 ms`, `p95=15.37 ms`, `p99=24.59 ms`).
  - Measured `50 × 504` baseline (`ProfileMarkov`: Hydrogen `36.74s`/`25.16s`/`22.03s` vs Flint `54.55s`/`28.53s`/`29.28s` for `w=1/4/8`; `ProfileFullCycle`: `102.87s` @ `w=8` — all `< 180s`) and full `10×` scale (`500 × 504` `ProfileMarkov` @ `w=8`: Hydrogen `207.08s` / Flint `248.68s`, both `> 180s`, `AllSatisfied == true`).
  - Captured scratch-only CPU/memory `pprof` profiles (`56.14%` cum CPU in GC/allocation; `29.34%` cum `alloc_space` in `CalculatePeriodReturns`; `7.42%` in `DefaultUniverse`/`DefaultUniverseMap`) and PostgreSQL `pg_stat_user_tables` activity (`audit_chain_head FOR UPDATE` + `synchronous_commit=on`). Zero production optimizations implemented (`0` `src/` edits).
  - **Flint Independent Review (`PASS WITH FINDINGS; independently acceptable`):** Findings `T-12-F-01`–`T-12-F-12` all non-blocking (per-ID severity table not present in `docs/reviews/`): `500×504` exceeds `180s`; worker scaling is non-monotonic at `w=8` in Flint's run; `float64` usage is strictly limited to benchmark reporting; Windows sub-ms `p50_ns`/`p95_ns` `0` readings are timer-granularity artifacts; `pprof` artifacts are scratch-only.
- **Completion Criteria:**
  - Required `50 × 504` sample evaluation completes well within 3 minutes (`22.03s–54.55s` Markov / `102.87s` FullCycle) *(Accepted — Flint `PASS WITH FINDINGS`)*.
  - Real, unfabricated benchmark metrics recorded with full environment metadata in `docs/BENCHMARKS.md` *(Accepted — Flint `PASS WITH FINDINGS`)*.

---

## Phase 5 — Frontend Dashboard, Packaging & Final Submission

### `TASK-013`: React + TypeScript Monitoring & Audit Dashboard *(Accepted — Flint `PASS WITH FINDINGS`; ChatGPT Adjudication: ACCEPTED)*
- **Priority:** P1 (Important — keep lean if deadline tight)
- **Dependencies:** `TASK-010` (accepted)
- **Scope (`src/pkg/server/api.go`, `src/pkg/server/server.go`, `src/pkg/server/api_test.go`, `src/cmd/pulse/main.go`, `src/pkg/simulation/coordinator.go`, `src/pkg/storage/postgres/simulation_repo.go`, `web/`):**
  - Added REST API endpoints on `src/pkg/server/` (`/api/v1/health`, `/api/v1/runs`, `POST /api/v1/runs`, `POST /api/v1/runs/{runId}/cancel`, `POST /api/v1/runs/{runId}/resume`, `/api/v1/runs/{runId}/clients`, `/api/v1/runs/{runId}/clients/{clientId}`, `/api/v1/runs/{runId}/decisions`, `/api/v1/runs/{runId}/executions`, `/api/v1/runs/{runId}/audit` with `VerifyChainIntegrity` + `VerifyAuditCompleteness`) and static `web/dist/` SPA serving, with single-writer `simController` locking and zero HMAC secret exposure.
  - Built React 19 + TypeScript + Vite dashboard (`web/src/`: `SimulationControls`, `OverviewPanel`, `PortfolioView`, `RiskView`, `ComplianceView`, `ExecutionView`, `AuditView`, custom accessible SVG `NavTrajectoryChart`, `DrawdownAndVolChart`, `AllocationBars`) + Vitest / React Testing Library tests (`web/src/App.test.tsx`).
  - **Abort/Resume `INV-04` Root Cause & Verified Fix:** `CreateSimulationRun` now persists Tick-0 `initial_portfolios` in `simulation_runs.summary_json` before execution; `FinishSimulationRun` preserves `summary_json` on `ABORTED`/`FAILED`; `resolveResumeInitialPortfolios` supplies that baseline to `VerifyRunInvariants` -> `ReconcileClientLedger` on resume (`api.go` omits `summary` when `status != "COMPLETED"`).
  - **Flint Independent Review (`PASS WITH FINDINGS`) & ChatGPT Adjudication (`ACCEPTED`):** Findings `T-13-F-01`–`T-13-F-08` all non-blocking (`T-13-F-04` **Medium**: legacy pre-fix `simulation_runs` rows without `initial_portfolios` in `summary_json` fall back to `seed.GenerateDefaultDataset()` — not fixed; remaining finding descriptions/severities not invented as `docs/reviews/TASK-013-REVIEW.md` is not in `docs/reviews/`).
- **Completion Criteria:**
  - `npm run typecheck`, `npm test` (`2/2`), `npm run build` (`web/dist/`), `10/10` server cancel/resume (`63.311s`), `3/3` + `3/3` deterministic integration cancel/resume (`50.704s`), full `go test -count=1 ./...` (`0` skips), WSL `-race` (`6` packages incl. `tests/integration` `175.747s`), `gofmt -l`, `go vet`, `go build`, and `go mod verify` PASS *(Accepted — Flint `PASS WITH FINDINGS`)*.

### `TASK-014`: One-Command Execution, `README.md`, `SUBMISSION.md` & Commit Freeze *(Accepted — Flint `PASS WITH FINDINGS`; ChatGPT Adjudication: ACCEPTED)*
- **Priority:** P0
- **Dependencies:** `TASK-011`, `TASK-012`, `TASK-013` (all accepted)
- **Scope (`.dockerignore`, `Dockerfile`, `docker-compose.yml`, `.env.example`, `Makefile`, `README.md`):**
  - Multi-stage `Dockerfile` (`node:24.11-alpine3.21` `npm ci && npm run build` + `golang:1.24.5-alpine3.21` `CGO_ENABLED=0` -> `alpine:3.21` non-root `USER pulse`, `WORKDIR /app`, `/app/web/dist`).
  - **Resolved Findings:** `T-14-F-D-01` (**Medium**, `.dockerignore` exclusions), `T-14-F-C-01` (**High**, removed fixed `container_name`s in `docker-compose.yml` for isolated concurrent projects), `T-14-F-C-02` (**Medium**, `PULSE_ENV=production` default in `docker-compose.yml` & `.env.example`).
  - **Independent Flint Review (`PASS WITH FINDINGS` — not `PASS`) & ChatGPT Adjudication (`ACCEPTED`):** Flint independently verified a fresh isolated Compose volume and `50 × 504` `full-cycle` simulation (`COMPLETED`, tick `504`, `all_satisfied=true`, `INV-01`–`INV-04` and `INV-06` satisfied, independent wall time **`78.561s`** `< 180s`; `INV-05`/`INV-07` covered by `TASK-010`/`TASK-011` test suites). Hydrogen's pre-review run (`pulse_t14_fresh_20261205`) recorded `58.12s` simulation / `60.34s` wall time, `UI_ROOT_STATUS=200`, `AUDIT_CHAIN_VERIFIED=True`, `COMPLETENESS=True`, missing-secret fail-closed, full `go test -count=1 ./...` (`0` skips), and `web` checks PASS.
  - **Residual Limitations:** Residual non-blocking Info findings remain; `SUBMISSION.md` remains a **draft** pending user identity confirmation and final freeze; **no commit, tag, or push has occurred**; do not claim full production readiness (`T-09-F-01`, `T-13-F-04` remain documented).
