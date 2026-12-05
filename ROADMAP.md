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

### `TASK-010`: 50-Client, 24-Month Multi-Agent Simulation Coordinator
- **Priority:** P0
- **Dependencies:** `TASK-005`, `TASK-006`, `TASK-007`, `TASK-008`, `TASK-009`
- **Scope:**
  - Implement simulation coordinator executing continuous ticks across all 50 client accounts for 24 simulated months, including persisting generated `market_prices` snapshots (and additive `run_id` migration `00003+` per `UD-009` before concurrent/multi-run historical persistence).
  - Support safe concurrent worker pool execution across accounts while preserving strict per-account serialization and deterministic outcome ordering.
  - Emit structured run summary (total trades proposed, approved, rejected, executed, invariant check pass/fail, financial metrics).
- **Completion Criteria:**
  - End-to-end 50-client, 24-month run completes cleanly on PostgreSQL with zero compliance breaches and deterministic replay parity.

---

## Phase 4 — Verification, Adversarial Hardening & Benchmarks

### `TASK-011`: Invariant, Concurrency & Adversarial Test Suite
- **Priority:** P0
- **Dependencies:** `TASK-010`
- **Scope:**
  - Populate `tests/` with automated verification suites:
    - Full-horizon invariant assertions (0 unapproved trades, 0 constraint breaches, exact financial conservation, 0 duplicate executions).
    - Concurrency stress tests under `go test -race` (simultaneous updates, duplicate proposal replay).
    - Adversarial tests (rogue Portfolio Agent submitting prohibited/oversized/negative/bypass proposals, flash crashes, out-of-sample seeds).
- **Completion Criteria:**
  - All unit, integration, `-race`, invariant, and adversarial suites pass 100% without skipped or relaxed assertions.

### `TASK-012`: Quantitative Benchmarks & 10x Scalability Profiling
- **Priority:** P0
- **Dependencies:** `TASK-010`
- **Scope:**
  - Run Go benchmarks (`go test -bench=.`) and end-to-end timing runs.
  - Record latency percentiles (p50, p95, p99), throughput, financial metrics (returns, volatility, Sharpe ratio, max drawdown), and 10x load test (500 clients or 10x ticks) to identify concrete bottlenecks.
  - Document observed measurements in `docs/BENCHMARKS.md`.
- **Completion Criteria:**
  - End-to-end sample evaluation completes well within 3 minutes.
  - Real, unfabricated benchmark metrics recorded with full environment metadata.

---

## Phase 5 — Frontend Dashboard, Packaging & Final Submission

### `TASK-013`: React + TypeScript Monitoring & Audit Dashboard
- **Priority:** P1 (Important — keep lean if deadline tight)
- **Dependencies:** `TASK-010`
- **Scope:**
  - Add read-only HTTP API endpoints in Go for client summaries, portfolio trajectories, compliance rejections, and audit logs.
  - Build clean React + TypeScript UI (pinned `package-lock.json`) displaying all 50 accounts, allocation vs. constraints, risk metrics, and audit trail.
- **Completion Criteria:**
  - `npm run build` succeeds in Docker; UI accurately reflects PostgreSQL simulation state without client-side compliance logic.

### `TASK-014`: One-Command Execution, `README.md`, `SUBMISSION.md` & Commit Freeze
- **Priority:** P0
- **Dependencies:** `TASK-011`, `TASK-012` (and `TASK-013` if included)
- **Scope:**
  - Finalize `README.md` with clear architecture diagram and single one-command execution routine (`make run` / `docker compose up` / `docker run`).
  - Draft `SUBMISSION.md` strictly <= **800 words** conforming to all 8 Yubi sections, populated only with verified metrics and real `AI_ASSISTANCE_LOG.md` findings.
  - Verify clean clone + one-command run on sample data finishes in < 3 minutes and passes all invariant tests.
  - Tag/record final frozen Git commit SHA prior to **Sunday 5:00 PM IST**.
- **Completion Criteria:**
  - Fresh-clone one-command verification passes end-to-end in < 3 minutes.
  - `SUBMISSION.md` verified <= 800 words with candidate details and target commit SHA.
