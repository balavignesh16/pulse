# PULSE — Changelog

All notable project changes—both documentation/architecture and code—are recorded chronologically below.

---

## [2026-12-05] — Phase 5 (`TASK-014`): Multi-Stage Docker Packaging, Compose Hardening & Remediation

### Added / Accepted (`Flint PASS WITH FINDINGS`; ChatGPT Adjudication: ACCEPTED)
- **`TASK-014` — Packaging & Remediation (`.dockerignore`, `Dockerfile`, `docker-compose.yml`, `.env.example`, `Makefile`, `README.md`; Zero `src/`/`tests/`/Migration Edits) — Accepted (`Flint PASS WITH FINDINGS`):**
  - Added `node:24.11-alpine3.21` frontend build stage to `Dockerfile`, copying `/web/dist` into `/app/web/dist` alongside `CGO_ENABLED=0` Go `1.24.5` binary on non-root `alpine:3.21`.
  - Resolved Flint findings: `T-14-F-D-01` (**Medium**, `.dockerignore` exclusions), `T-14-F-C-01` (**High**, removed fixed `container_name`s from `docker-compose.yml`), and `T-14-F-C-02` (**Medium**, `PULSE_ENV=production` default in `docker-compose.yml` & `.env.example`). Residual non-blocking Info findings and limitations remain documented.
  - **Independent Verification:** Flint verified a fresh isolated Compose volume + `50 × 504` `full-cycle` simulation (`COMPLETED`, tick `504`, `all_satisfied=true`, `INV-01`–`INV-04` & `INV-06` satisfied, independent wall time **`78.561s`** `< 180s`; `INV-05`/`INV-07` verified by `TASK-010`/`TASK-011` suites). Hydrogen verified `pulse_t14_fresh_20261205` (`58.12s` / `60.34s` wall, `UI_ROOT_STATUS=200`, `AUDIT_CHAIN_VERIFIED=True`), missing-secret fail-closed, full `go test -count=1 ./...` (`0` skips), `gofmt -l`, `go vet`, `go build`, `go mod verify`, and `web` checks. *(Preserves `TASK-003`–`TASK-013` accepted, `ADR-019` `Accepted — Design Only`, `SUBMISSION.md` as draft, and no commit/tag/push yet.)*

---

## [2026-12-05] — Phase 5 (`TASK-013`): Go REST API, Resume Baseline Fix & React + TypeScript Portfolio Dashboard

### Added / Accepted (`Flint PASS WITH FINDINGS`; ChatGPT Adjudication: ACCEPTED)
- **`TASK-013` — Backend HTTP API, Abort/Resume Baseline Fix & React/TypeScript Console (`src/pkg/server/api.go`, `src/pkg/server/server.go`, `src/pkg/server/api_test.go`, `src/cmd/pulse/main.go`, `src/pkg/simulation/coordinator.go`, `src/pkg/storage/postgres/simulation_repo.go`, `tests/integration/simulation_coordinator_postgres_test.go`, `web/`) — Accepted (`Flint PASS WITH FINDINGS`):**
  - Added `/api/v1/{health,runs,runs/{id},runs/{id}/cancel,runs/{id}/resume,runs/{id}/clients,runs/{id}/clients/{cid},runs/{id}/decisions,runs/{id}/executions,runs/{id}/audit}` and `web/dist/` static SPA serving with single-writer `simController` locking and zero HMAC secret exposure.
  - Built React 19 + TypeScript + Vite console (`web/`) with Overview, Simulation Controls, Portfolio & Holdings, Risk Telemetry, Compliance Decisions, Execution Ledger, Immutable Audit Trail, custom accessible SVG charts, and Vitest/RTL tests (`web/src/App.test.tsx`).
  - **Resume Baseline Fix:** Persisted Tick-0 `initial_portfolios` in `simulation_runs.summary_json` inside `CreateSimulationRun` before execution, preserved `summary_json` in `FinishSimulationRun` on `ABORTED`/`FAILED`, and recovered it via `resolveResumeInitialPortfolios` during resumed-run reconciliation (`api.go` omits `summary` when `status != "COMPLETED"`).
  - **Verification:** `npm run typecheck`, `npm test` (`2/2`), `npm run build`, `10/10` `TestAPISimulationStartCancelResumeAndReadEndpoints` (`63.311s`), `3/3` + `3/3` deterministic integration cancel/resume (`50.704s`), full `go test -count=1 ./...` (`0` skips across `18` packages), WSL `-race` (`6` packages incl. `tests/integration` `175.747s`), `gofmt -l`, `go vet`, `go build`, and `go mod verify` all passed.
  - **Non-Blocking Findings (`T-13-F-01`–`T-13-F-08`):** `T-13-F-04` (**Medium**, non-blocking, **NOT fixed**) retains the legacy-run recovery limitation where pre-fix `simulation_runs` rows without `initial_portfolios` in `summary_json` fall back to `seed.GenerateDefaultDataset()`. *(Remaining finding descriptions/severities not invented as `docs/reviews/TASK-013-REVIEW.md` is absent. `TASK-003`–`TASK-012` remain accepted; `ADR-019` remains `Accepted — Design Only`; `TASK-014` has not started.)*

---

## [2026-12-05] — Phase 4 (`TASK-012`): Quantitative Benchmarks, Profiling & 10× Scale Assessment

### Added / Accepted (`Flint PASS WITH FINDINGS`)
- **`TASK-012` — Benchmarks & 10× Scale Profiling (`tests/benchmarks/micro_benchmarks_test.go`, `tests/benchmarks/e2e_scale_benchmarks_test.go`, `docs/BENCHMARKS.md`; Zero `src/` Edits) — Accepted (`Flint PASS WITH FINDINGS`):**
  - Added isolated `testing.B` microbenchmarks (`MarketGeneration504Ticks` `30.34 ms`, `PortfolioEvaluateRebalance` `54.4 µs`, `RiskAssess` `130.7 µs`, `ComplianceEvaluate` `25.7 µs`, `ExecutionSingleTradePostgres` `13.08 ms` / `p50=12.65 ms`, `p95=15.37 ms`, `p99=24.59 ms`).
  - Distinguished Hydrogen vs Flint measurements: required `50×504` `ProfileMarkov` remained `< 180s` (Hydrogen `36.74s`/`25.16s`/`22.03s` vs Flint `54.55s`/`28.53s`/`29.28s` for `w=1/4/8`; `ProfileFullCycle` `102.87s`); full `500×504` 10× scale completed with `AllSatisfied == true` in `207.08s` (Hydrogen) and `248.68s` (Flint) — both exceed `180s`.
  - Documented scratch-only `pprof` hotspots, PostgreSQL `pg_stat_user_tables` activity, quantitative financial metrics across all 5 risk tiers, and non-blocking Flint findings `T-12-F-01`–`T-12-F-12` (per-ID severity table not present in `docs/reviews/`): non-monotonic `w=8` scaling in Flint's run, `500×504 > 180s`, benchmark-reporting-only `float64` in `logFinancialAndDBSummary`, unreliable Windows sub-ms `p50_ns`/`p95_ns` `0` readings, scratch-only `pprof` artifacts, and zero production optimizations implemented.
  - Verified `gofmt -l`, `go vet ./...`, `go build ./...`, `go mod verify`, full `go test -count=1 ./...` (`0` skips), and WSL `-race`. *(Preserves `TASK-003`–`TASK-011` accepted, `ADR-019` `Accepted — Design Only`, and `TASK-013`–`TASK-014` not started.)*

---

## [2026-12-05] — Phase 4 (`TASK-011`): System-Wide Invariants, Concurrency & Adversarial Verification Suites

### Added / Accepted (`Flint PASS WITH FINDINGS`)
- **`TASK-011` — System-Wide Verification Harnesses (`tests/internal/pgtest/pgtest.go`, `tests/adversarial/rogue_and_policy_test.go`, `tests/adversarial/out_of_sample_crash_test.go`, `tests/invariants/system_invariants_test.go`, `tests/concurrency/race_stress_test.go`) — Accepted (`Flint PASS WITH FINDINGS`):**
  - Added isolated-schema PostgreSQL helper `pgtest` and live DB verification suites covering `INV-01`–`INV-07` (`50×504` `ProfileMarkov`, `WorkerCount=1` vs `8` replay parity across `5050` `portfolio_valuations` core fields / `240` `positions` / `808` `market_prices` / `240` `compliance_decisions` tick/client/verdict/violated_rules), `12`-worker concurrency under live `VerifyChainIntegrity` / `ListByRun` / `ReconcileClientLedger` readers, rogue proposal blocking, dynamic DB policy mutation (`FR-02`), near-boundary single-asset probe, and out-of-sample + `100`-tick `ProfileSharpCrash` stress.
  - **Independent Review & Verification (PostgreSQL 16.6, Zero Skipped Tests):** Flint independently reviewed and demonstrated `INV-01`–`INV-07` (`PASS WITH FINDINGS; independently acceptable`). Hydrogen's pre-review verification passed `gofmt -l`, `go vet ./...`, `go build ./...`, `go mod verify`, `tests/adversarial` (`34.402s`), `tests/invariants` (`34.911s`; `50×504` `19.499s`), `tests/concurrency` (`6.247s`; `201` reader cycles observed), full `go test -count=1 ./...` (`18` test packages), and WSL `-race` (`10` packages, `0` skips).
  - **Non-Blocking Findings (`T-11-F-01`–`T-11-F-15`; per-ID severity table not present in `docs/reviews/`):** Documented that `INV-07` comparisons omit some valuation/decision/execution/audit fields, no dedicated cross-client token replay assertion was added, the single-asset probe is near-boundary rather than exact fee-adjusted threshold, extreme-crash threshold-specific assertions have limitations, `readerCycles > 0` is not explicitly asserted, and PostgreSQL integration tests skip when `PULSE_TEST_DATABASE_URL` is unset. *(Preserves `TASK-003`–`TASK-010` accepted, `ADR-019` `Accepted — Design Only`, and `TASK-012`–`TASK-014` not started.)*

---

## [2026-12-05] — Phase 3 (`TASK-010`): 50-Client × 504-Tick Simulation Coordinator & `T-10-X-02` Remediation Pass

### Added / Accepted
- **`TASK-010` — Simulation Coordinator (`00004_simulation_run_tables.sql`, `simulation_repo.go`, `src/pkg/simulation/`, `src/cmd/pulse/`, `reconcile.go` `T-09-F-03`, `engine.go` `T-10-X-02b`):**
  - Added migration `00004_simulation_run_tables.sql` (`simulation_runs`, `portfolio_valuations`, `UD-009` `run_id` scoping on `market_prices` preserving legacy `run_id=''` compatibility, partial unique audit indexes, `-- +goose Down`).
  - Implemented `SimulationRepository`, `audit.RecordBatchInTx`, `simulation.Coordinator` (single-goroutine `MarketAgent`, bounded worker pool, `FlushTickBarrier`, `ResumeRunID`), `VerifyRunInvariants` (`INV-01`–`INV-04`, `INV-06`), `cmd/pulse -simulate` with `PULSE_COMPLIANCE_HMAC_KEY` (`T-09-F-01`), `PersistEvaluatedBatch` (`T-09-F-02`), and `event_seq` ledger ordering (`T-09-F-03`).
  - **Flint Independent Review (`PASS WITH FINDINGS`) & Narrow Remediation Pass:**
    - **`T-10-X-02` (JUSTIFIED DESIGN DEVIATION):** Mixed/rejected batches execute `TX-A` (`PersistEvaluatedBatch`) + `TX-B` (`ExecuteApprovedBatch`), whereas all-approved batches execute directly through `ExecuteApprovedBatch` (stronger single-TX atomicity across proposals, risk assessments, compliance decisions, executions, and all 4 audit stages); verified by `TestSimulationAllApprovedSingleTxAndMixedBatchAtomicityT10X02`.
    - **`T-10-X-02a` (FIXED / VERIFIED INVARIANT):** Enforced unique `ClientID`s in `Coordinator.Run`, guaranteeing `<= 1` batch per client per fresh tick (`PriorTickGrossNotional == 0 INR` on fresh ticks; `SumExecutedGrossNotionalAtTick` queried on `ResumeRunID != ""`).
    - **`T-10-X-02b` (FIXED):** `execution.Engine` wraps `tx.Commit` errors as `ErrCommitOutcomeIndeterminate` (`EXEC_COMMIT_INDETERMINATE`), records `RolledBack: false` and `OutcomeStatus: "INDETERMINATE"` in `ExecutionFailureAuditPayload`, `CheckRunINV06Parity` never treats `INDETERMINATE` as confirmed rollback without an `executions` row, and `TestExecutionCommitAckLossIndeterminateAndRetryRecoveryT10X02b` verifies post-commit ack loss + idempotent retry recovery.
  - **Verification (Live PostgreSQL 16.6, Zero Skipped Tests):** `gofmt -l`, `go vet ./...`, `go build ./...`, `go mod verify`, full Go suite (`tests/integration` `140.221s`), and WSL `-race` (`tests/integration` `165.638s`) all passed after final edits. *(Preserves `TASK-003`–`TASK-009` accepted, `ADR-019` `Accepted — Design Only`, `T-09-F-05` optional untouched, and `TASK-011`–`TASK-013` not started.)*

---

## [2026-12-05] — Phase 2 (`TASK-009`): Atomic Execution Engine, Immutable Audit Engine & Acceptance Closure (`T-09-F-01`–`T-09-F-14`)

### Added / Accepted (Documentation Closure — Zero Code/Test/Schema Changes)
- **`TASK-009` — Atomic Execution Engine & Immutable Audit Engine (`00003_execution_audit_tables.sql`, `config.go`, `src/pkg/audit/`, `src/pkg/execution/`, `tests/integration/execution_audit_postgres_test.go`; Zero New Dependencies) — Implemented / Accepted (`Flint PASS WITH FINDINGS`):**
  - Added migration `00003_execution_audit_tables.sql` (`trade_proposals`, `risk_assessments`, `compliance_decisions`, `executions` with `UNIQUE(idempotency_key)` & `UNIQUE(proposal_id)`, `audit_chain_head` seeded `'GLOBAL'`, immutable `audit_events` + `trg_audit_events_immutable` trigger, and `-- +goose Down`).
  - Added `ComplianceHMACKey` (`PULSE_COMPLIANCE_HMAC_KEY`) config validation (`>= 16` bytes when set; required when `PULSE_ENV=production`) in `src/pkg/config/config.go` and `config_test.go`.
  - Implemented `audit.Recorder` (`doc.go`, `types.go`, `recorder.go`, `audit_test.go`) with `audit_chain_head FOR UPDATE` chain serialization, sorted-key canonical JSONB hashing, explicit stage & separate-TX `EXECUTION_FAILURE` logging, `VerifyChainIntegrity`, and `VerifyAuditCompleteness`.
  - Implemented `execution.Engine` & `ReconcileClientLedger` (`doc.go`, `types.go`, `engine.go`, `reconcile.go`, `execution_test.go`) with strict lock ordering (`portfolios FOR UPDATE` before `audit_chain_head FOR UPDATE`), intra-TX `VerifyApproval`, atomic single/multi-leg settlement (`Execute`, `ExecuteApprovedBatch`), idempotency/conflict enforcement, and atomic rollback + post-rollback failure audit.
  - **Live PostgreSQL 16.6 (`postgres:16.6-alpine3.21`) & Full Suite Verification:** With `PULSE_TEST_DATABASE_URL` set, **11/11** tests in `tests/integration/...` (`6` new execution/audit + `5` storage tests), `gofmt -l`, `go vet ./...`, `go build ./...`, `go mod verify` (`all modules verified`), `go test -count=1 ./...`, and **WSL `-race`** (`audit`, `execution`, `config`, and all `11` live DB integration tests) passed with zero skips. Combined statement coverage across `src/pkg/audit` + `src/pkg/execution` = **`72.5%`**; standalone unit coverage: `audit` **`26.7%`**, `execution` **`12.1%`**, `config` **`73.2%`**. *(Explicit distinction: PostgreSQL integration tests skip when `PULSE_TEST_DATABASE_URL` is unset; native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, while WSL `-race` passed.)*
  - **Independent Flint Review & Owner Acceptance (`PASS WITH FINDINGS` — Zero Critical/High Findings; Unresolved Findings Preserved Open):**
    - **`T-09-F-01` (Medium, open — Not Fixed):** `PULSE_COMPLIANCE_HMAC_KEY` is validated in `config` but not yet wired into production engine construction; secure production key wiring into `compliance.NewEngine` is required before deployment (never use `NewDeterministicEngine` as a production secret).
    - **`T-09-F-02` (Medium, open — Not Fixed):** Rejected compliance decisions and their violated rules are not persisted as `COMPLIANCE_DECISION(REJECTED)` events by the execution path (`Execution` records `EXECUTION_FAILURE`; caller/coordinator `TASK-010` owns persisting rejected compliance decisions).
    - **`T-09-F-03` (Medium, open — Not Fixed):** `ReconcileClientLedger` orders by `(account_version_before, executed_at, execution_id)` rather than `audit_events.event_seq` / explicit leg index, which can replay same-version batch legs out of settlement order.
    - **`T-09-F-04` (Low, open):** SQL schema constraints on `executions` do not independently enforce `compliance_decisions.verdict = 'APPROVED'` or cross-column equality.
    - **`T-09-F-05` (Low, open):** `parseRoundedDecimal` uses `Round` rather than `RoundBank`; current `NUMERIC` text inputs are already scaled, though the helper differs from the half-even convention.
    - **`T-09-F-06` (Low, open):** Optional `RiskAssessment` persistence is not independently re-validated by execution.
    - **`T-09-F-07` (Low, open):** `ExecuteApprovedBatch` verifies later legs incrementally after preceding legs apply inside TX; rollback preserves atomicity.
    - **`T-09-F-08`–`T-09-F-13` (Info, open):** Global `audit_chain_head FOR UPDATE` lock-order DAG & serial chain throughput (`T-09-F-08`); trigger immutability vs. superuser/DDL boundary (`T-09-F-09`); non-deterministic `crypto/rand` default event/execution IDs when omitted (`T-09-F-10`); `VerifyAuditCompleteness` checks stage parity rather than hashes (`T-09-F-11`); `00003` `-- +goose Down` inspected statically without runtime `Up->Down->Up` integration run (`T-09-F-12`); post-commit crash acknowledgment/idempotent retry & `WithoutCancel` cleanup boundaries (`T-09-F-13`).
    - **`T-09-F-14` (Info, closed):** Documentation-record lag remediated by this update (`REQUIREMENTS.md` `FR-08` & `FR-09` updated consistently).
  - **Status Boundary Preserved:** `TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, `TASK-006`, `TASK-007`, `TASK-008`, and `TASK-009` are **accepted**; `ADR-019` remains **`Accepted — Design Only`**; **`TASK-010` Simulation Coordinator and `TASK-013` UI remain not started**; **do not claim production readiness**.

---

## [2026-12-05] — Phase 2 (`TASK-008`): Independent Compliance Engine & Acceptance Closure (`T-08-F-01`–`T-08-F-06`)

### Added / Accepted & Closure (`T-08-F-02` Comment Fix — No Runtime Behavior Changes)
- **`TASK-008` — Independent Compliance Engine (`src/pkg/compliance/`: `doc.go`, `policy.go`, `types.go`, `engine.go`, `engine_test.go`, `regression_test.go`; Zero New Dependencies) — Implemented / Accepted (`Flint PASS WITH FINDINGS`):**
  - Implemented standalone fail-closed `Engine` (`Evaluate`, `EvaluateBatch`, `VerifyApproval`) decoupled from `src/pkg/portfolio`, validating `Policy`, snapshot freshness, independent fees and post-trade weights, `RiskAssessment` cross-checks, client constraints, crash/passive-drift rules, and HMAC-SHA256 `ApprovalToken` bindings.
  - **Independent Verification:** Compliance package coverage **`80.0%`**; full Go tests, `go vet`, `go build`, `go mod verify`, and **WSL race test** passed; PostgreSQL integration tests (`tests/integration/storage_postgres_test.go`) were skipped because `PULSE_TEST_DATABASE_URL` was unset (native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, WSL `-race` passed).
  - **Independent Flint Review & Owner Acceptance:** Verdict **`PASS WITH FINDINGS`**, accepted by project owner with zero blocking findings:
    - **`T-08-F-01` (Medium, non-blocking):** Partial `RiskAssessment` cross-validation (hardening limitation accepted).
    - **`T-08-F-02` (Low, non-blocking):** Corrected inaccurate `EvaluateBatch` comment claiming an `AccountVersion+1` projection in `src/pkg/compliance/engine.go`; zero runtime change.
    - **`T-08-F-03` (Low):** Mixed-batch projection mismatch can fail closed with `RuleRiskAssessmentMismatch`.
    - **`T-08-F-04`:** Regression verified 50 clients × **46 ticks**, **not** the full 504-tick horizon.
    - **`T-08-F-05` (Info):** Documentation lag remediated by this update (`REQUIREMENTS.md` `FR-02` & `FR-07` updated to `Implemented`).
    - **`T-08-F-06`:** Deterministic engine key (`NewDeterministicEngine`) is not a production secret; production must use a securely managed strong key (`NewEngine`). Replay protection relies on state/policy/tick binding; execution-layer idempotency remains `TASK-009`.
  - **Status Boundary Preserved:** `TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, `TASK-006`, `TASK-007`, and `TASK-008` are **accepted**; `ADR-019` remains **`Accepted — Design Only`**; `TASK-009` Execution/Audit, `TASK-010` Simulation Coordinator, and `TASK-013` UI remain **not started**.

---

## [2026-12-05] — Phase 2 (`TASK-007`): Risk Engine & Acceptance Closure (`T-07-F-01`)

### Added / Accepted (Documentation Closure — No Code/Tests/Dependencies/Schemas Modified)
- **`TASK-007` — Risk Engine (`src/pkg/risk/`: `doc.go`, `types.go`, `metrics.go`, `agent.go`, `risk_test.go`, `regression_test.go`; Zero New Dependencies) — Implemented / Accepted (`Flint PASS WITH FINDINGS`):**
  - Implemented stateless, concurrency-safe `RiskAgent` (`AssessState`, `Assess`, `AssessBatch`) computing zero-`float64` pre-trade and projected post-trade exposure, single-asset concentration, asset-class weights, periodic and annualized volatility (`MethodRealizedNAV` and `MethodProFormaSnapshots` with `sqrt(252)`), historical/rolling `MaxDrawdown` and `CurrentDrawdown`, cumulative return, `IsRiskReducing` directionality, independent fee derivation via `domain.CalculateTransactionCost`, and threshold breach `RiskFlag` annotations with fail-closed validation against stale/mismatched `MarketSnapshot`s and reference prices.
  - **Independent Flint Verification:** Risk package coverage **`85.7%`** (`pulse/src/pkg/risk`); `go vet`, full Go tests, build, `go mod verify`, and **WSL race test** passed. Explicitly preserves that live PostgreSQL integration tests (`tests/integration/storage_postgres_test.go`) were skipped because `PULSE_TEST_DATABASE_URL` was unset (native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, while WSL `-race` passed).
  - **Independent Flint Review & Owner Acceptance:** Verdict **`PASS WITH FINDINGS`**, accepted by project owner with zero blocking findings; sole finding **`T-07-F-01`** (**Info, non-blocking, documentation lag**) remediated by this documentation update (`REQUIREMENTS.md` `FR-06` updated from `Planned` to `Implemented`).
  - **Status Boundary Preserved:** `TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, `TASK-006` (`T-06-F-01` limitation remains open/documented), and `TASK-007` are **accepted**; `ADR-019` remains **`Accepted — Design Only`**; `TASK-008` Compliance, `TASK-009` Execution/Audit, `TASK-010` Simulation Coordinator, and `TASK-013` UI remain **not started**.

---

## [2026-12-04] — Phase 2 (`TASK-006`): Portfolio Agent, Rebalancing Engine & Acceptance Closure (`T-06-F-01`, `T-06-F-02`)

### Added / Accepted (Documentation Closure — No Code/Schema/Design Changes)
- **`TASK-006` — Portfolio Agent & Rebalancing Engine (`src/pkg/portfolio/`: `doc.go`, `config.go`, `state.go`, `valuation.go`, `rebalance.go`, `agent.go` + `_test.go` suites; Zero New Dependencies) — Implemented and Accepted:**
  - Implemented `ClientConstraints`, `RebalancePolicy`, `ClientPortfolioConfig` (with suitability checks and defensive deep cloning), `NewInitialPortfolio` / `ClonePortfolio` / read-only `ProjectPortfolioAfterProposals`, `EvaluateValuation` against immutable `market.MarketSnapshot`, deterministic zero-`float64` two-phase (`SELL` before `BUY`) `EvaluateRebalance` incorporating `domain.CalculateTransactionCost`, cash-floor preservation, micro-trade cost-efficiency guards, turnover/cap headroom, deterministic SHA-256 `ProposalID`/`IdempotencyKey` generation, and concurrency-safe `PortfolioAgent`.
  - **Independent Verification:** Portfolio package coverage **`84.8%`** (`pulse/src/pkg/portfolio`); `gofmt`, `go vet ./...`, portfolio tests, **WSL race test** (`go test -race -count=1 ./src/pkg/portfolio/...`), full Go tests (`go test -count=1 ./...`), `go build ./...`, and `go mod verify` passed. Live PostgreSQL integration tests (`tests/integration/storage_postgres_test.go`) were skipped because `PULSE_TEST_DATABASE_URL` was unset; native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, while WSL `-race` passed.
  - **Independent Flint Review & Owner Acceptance:** Verdict **`PASS WITH FINDINGS`**, accepted by project owner:
    - **`T-06-F-01` (Low, non-blocking — Documented Limitation, Not Fixed):** `ProjectPortfolioAfterProposals` trusts supplied `Cost.GrossNotional` and `Cost.Fee` instead of independently re-deriving and validating them. Actual `EvaluateRebalance` proposals are consistent; recorded here as a defensive robustness limitation for future consideration.
    - **`T-06-F-02` (Info, non-blocking):** Documentation lag — remediated by this update (`REQUIREMENTS.md` `FR-05` also updated from `Planned` to `Implemented`).
  - **Status Boundary Preserved:** `TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, and `TASK-006` are **accepted**; `ADR-019` remains **`Accepted — Design Only`**; `TASK-007` onward (including Risk, Compliance, Execution/Audit, Simulation Coordinator, and UI) remain **not started**.

---

## [2026-12-04] — Phase 2 (`TASK-005F`): Generator Orchestration, `MarketAgent` & Acceptance Closure (`T-05F-F-01`, `T-05F-F-02`)

### Added / Accepted (Documentation Closure — No Code/Schema/Design Changes)
- **`TASK-005F` — Generator Orchestration and `MarketAgent` (`src/pkg/market/generator.go`, `generator_test.go`, `agent.go`, `agent_test.go`, `doc.go`; Zero New Dependencies) — Implemented and Accepted:**
  - Implemented `Generator`, `GeneratorConfig`, deterministic seed/scenario initialization, full-horizon generation across ticks `0..504`, and stateful `MarketAgent` integrating the accepted synthetic calendar, PRNG streams, four-state regime engine, factor/return generation, price engine, and immutable `MarketSnapshot`.
  - **Independent Verification:** Market package coverage **`89.8%`** (`pulse/src/pkg/market`); `gofmt`, `go vet ./...`, market tests (`go test -count=1 -v -cover ./src/pkg/market/...`), **WSL race test** (`go test -race -count=1 ./src/pkg/market/...`), full Go tests (`go test -count=1 ./...`), `go build ./...`, and `go mod verify` passed. Live PostgreSQL integration tests (`tests/integration/storage_postgres_test.go`) requiring `PULSE_TEST_DATABASE_URL` were skipped when unset; native Windows `-race` fails on 32-bit MinGW `gcc`/`cc1.exe`, while WSL `-race` passed.
  - **Independent Flint Review & Owner Acceptance:** Verdict **`PASS WITH FINDINGS`**, accepted by project owner; both findings closed by this update:
    - **`T-05F-F-01` (Low, non-blocking):** A single shared `Generator` or `MarketAgent` instance is **not** synchronized for concurrent access (no internal mutex/locking exists); callers must use separate independent instances across goroutines (independent instances are race-tested under WSL `-race`; same-instance concurrency is not required by the frozen design).
    - **`T-05F-F-02` (Info, non-blocking):** Project-record lag — remediated by this documentation update.
  - **Status Boundary Preserved:** `TASK-005A` through `TASK-005F` are **accepted**; `ADR-019` remains **`Accepted — Design Only`**; `TASK-006` onward, downstream agents, simulation coordinator, and UI remain **not started**.

---

## [2026-12-04] — Phase 2 (`TASK-005E`): Price Engine, Immutable Market Snapshots & Acceptance Closure (`T-05E-F-01`)

### Added / Updated (`src/pkg/market/`; Zero New Dependencies)
- `src/pkg/market/snapshot.go` & `src/pkg/market/snapshot_test.go`: Implemented Tick `0` initial price defaults/validation (`DefaultInitialPrices`, `ValidateInitialPrices`), single-rounding 4dp `domain.RoundPrice` updates (`ApplyAssetReturn`, atomic `AdvancePrices`), fail-closed `ErrGeneratedPriceNonPositive` (zero clamping), constant `1.0000 INR` `CASH_INR` invariant, immutable-by-interface `MarketSnapshot` (`NewMarketSnapshot`, defensive-copied accessors, `Validate`, `Equals`), `BuildInitialSnapshot`, and atomic `AdvanceSnapshot`.
- `src/pkg/market/doc.go`: Updated package overview for `TASK-005E` scope, keeping `TASK-005F` (`Generator` & `MarketAgent`) pending.

### Documentation Closure (`T-05E-F-01` Only — Zero Code/Test/Design Changes)
- `AI_ASSISTANCE_LOG.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `ROADMAP.md`: Recorded **`TASK-005E` Implemented and Accepted** following Flint's independent read-only review verdict **`PASS WITH FINDINGS`** (**`T-05E-F-01`**, Info severity, documentation-record lag as the sole finding, remediated by this update), **`89.6%`** independent market package test coverage, passing formatting/vet/market tests/WSL race test/full Go tests/build/module verification (noting live integration tests requiring `PULSE_TEST_DATABASE_URL` were skipped when unset and Windows native `-race` remains blocked by 32-bit `gcc`/`cc1.exe` while WSL `-race` passed), **`TASK-005A` through `TASK-005E` accepted**, **`ADR-019` remaining `Accepted — Design Only`**, and **`TASK-005F` (`Generator` orchestration and `MarketAgent`) and all downstream agents/UI remaining not started**.

---

## [2026-12-04] — Phase 2 (`TASK-005D`): Market Factors, Asset Return Generation & Closure (`T-05D-F-01`)

### Added / Updated (`src/pkg/market/`; Zero New Dependencies)
- `src/pkg/market/model.go` & `src/pkg/market/model_test.go`: Implemented unit-safe `BasisPoints` and `FactorBeta` wrappers, immutable `MarketModelParams` covering all **8 assets × 4 regimes** (`DefaultMarketModelParams`, `NewMarketModelParams`, `WorstCaseReturn` > `-0.90`), episode-relative `WhipsawPulse` (`±75 bps`), `GenerateCommonFactors` (`StreamFactors`), `GenerateIdiosyncraticShocks` (`StreamIdio` in canonical `DefaultUniverse()` order), `CalculateAssetReturn`, and immutable `TickReturns` (`GenerateTickReturns`) with zero `float32`/`float64` (AST-verified). Verified 8 assets × 4 regimes parameters/worst-case bounds, §5.4 worked numerical examples, independent **seed-`20261204`** return vectors, stream consumption/isolation, deterministic replay, immutability, **WSL race checks**, and **`90.6%`** package statement coverage (`pulse/src/pkg/market`).
- `src/pkg/market/doc.go`: Updated package documentation covering `TASK-005D` scope and pending `TASK-005E`+ components.

### Documentation Closure (`T-05D-F-01` Only — Zero Code/Test/Design Changes)
- `AI_ASSISTANCE_LOG.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `ROADMAP.md`: Recorded `TASK-005D` implementation, Flint independent review verdict **`PASS WITH FINDINGS`** (**zero Critical, High, or Medium findings**, **`T-05D-F-01`** sole Info finding resolved by this update), **`TASK-005A`, `B`, and `C` remaining accepted**, preserved **`ADR-019` (`Accepted — Design Only`)** and frozen design history, **`TASK-005D` awaiting final owner acceptance**, and **`TASK-005E` onward remaining unimplemented**.

---

## [2026-12-04] — Phase 2 (`TASK-005C`): Synthetic Trading Calendar, Four-State Markov Regime Engine & Closure (`T-05C-F-01`)

### Added / Updated (`src/pkg/market/`; Zero New Dependencies)
- `src/pkg/market/calendar.go` & `src/pkg/market/calendar_test.go`: Implemented deterministic synthetic trading calendar generating **252 sessions/year** and **504 sessions over two years** in **IST (`+05:30`, `09:15:00`)** with weekday-only chronological progression across common, leap (`2028`), and century (`2100`) years (`TimestampForTick`, `GenerateCalendar`; zero `time.Now()`, zero real NSE/BSE holiday parity claimed).
- `src/pkg/market/regime.go` & `src/pkg/market/regime_test.go`: Implemented four-state **`Regime`** (`NORMAL`, `WHIPSAW`, `CRASH`, `RECOVERY`), `RegimeSchedule` + presets (`PresetNormalGrowth`, `PresetHighVolWhipsaw`, `PresetSharpCrash`, `PresetFullCycle`, `NewSingleRegimeSchedule`), and the frozen **`10,000`-bps** four-state **Markov regime engine** enforcing **15-tick minimum dwell** (`MinDwellTicks = 15`), uniform post-tick-16 `StreamRegime` sampling, prohibited `NORMAL/WHIPSAW -> RECOVERY` transitions, and `RECOVERY -> CRASH` relapse (**`94.4%`** package statement coverage; full tests, `go build ./...`, `go vet ./...`, `go mod verify`, and WSL `-race` passed).
- `src/pkg/market/doc.go`: Updated package documentation covering `TASK-005C` calendar and regime implementation boundaries.

### Documentation Closure (`T-05C-F-01` Only — Zero Code/Test/Design Changes)
- `AI_ASSISTANCE_LOG.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `ROADMAP.md`: Recorded `TASK-005C` implementation, Flint independent review verdict **`PASS WITH FINDINGS`** (**zero Critical, High, or Medium findings**, Info finding **`T-05C-F-01`** resolved by this documentation update), **`TASK-005A` and `TASK-005B` remaining accepted**, preserved **`ADR-019` (`Accepted — Design Only`)** history, **`TASK-005D` onward not started**, and **`TASK-005C` awaiting final owner acceptance**.

---

## [2026-12-04] — Phase 2 (`TASK-005B`): Discrete Irwin–Hall $K=12$ Sampler & Documentation Closure (`T-05B-F-01`)

### Added / Updated (Existing `src/pkg/market/` Files Only; Zero New Dependencies)
- `src/pkg/market/prng.go`: Implemented the Revision 9 §4.2 discrete Irwin–Hall $K=12, M=10^6$ bounded sampler (`IrwinHallK = 12`, `IrwinHallM = 1_000_000`, `ErrInvalidIrwinHallDraw`, `IrwinHallFromDraws`, `(*PCG32).TryNextIrwinHall`, `(*PCG32).NextIrwinHall`) consuming **12** sequential unbiased bounded draws `u_k in [0, 999999]` via `TryNextUint32N(IrwinHallM)` with exact integer `sumHalfMicro` centering and zero-rounding `decimal.New(sumHalfMicro*5, -7)` normalization (zero `float64`; reuses already-pinned `github.com/shopspring/decimal v1.6.0`).
- `src/pkg/market/doc.go` & `src/pkg/market/prng_test.go`: Documented and tested exact discrete support `[-5.999994, +5.999994]`, exact mean `0`, exact variance `0.999999999999` (`1 - 10^-12`), exact discrete excess kurtosis `-(10^12 + 1)/(10*(10^12 - 1))` (analytically verified over all $10^6$ support points via `math/big` and distinguished from continuous Irwin–Hall and $\mathcal{N}(0,1)$), exact 12-draw consumption, modulo-bias/rejection checks, nil/invalid PRNG & draw guards, deterministic replay/seed sensitivity, and race-safe concurrency (**`99.2%`** package statement coverage; WSL `-race` pass).

### Documentation Closure (`T-05B-F-01` Only — Zero Code/Test Changes in Closure)
- `AI_ASSISTANCE_LOG.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `ROADMAP.md`: Recorded **`TASK-005A` accepted** (passed final regression review) alongside `TASK-005B` implementation and Flint independent review verdict **`PASS WITH FINDINGS`** (**zero Critical, High, or Medium findings**, **`T-05B-F-01`** Info finding resolved); noted **`TASK-005B` awaits final regression confirmation and project-owner acceptance**, **`ADR-019` (`Accepted — Design Only`)** history remains preserved, and **`TASK-005C` and later components remain unimplemented**.

---

## [2026-12-04] — Phase 2 (`TASK-005A`): Deterministic PRNG Foundation & Cleanup (`T-05A-F-01`–`T-05A-F-04`)

### Added
- `src/pkg/market/prng.go`: Canonical `splitmix64-pcg32-xsh-rr-v1` PRNG foundation (`SplitMix64`, `PCG32` XSH-RR with guaranteed odd increment, `StreamRegime`/`StreamFactors`/`StreamIdio` fixed `ADR-019` salts, `DeriveStreamSeeds`, `NewStreamPRNG`, `mustStreamPRNG` guard, `NewPRNGStreams`, `TryNextUint32`/`NextUint32`, and unbiased rejection-sampled `TryNextUint32N`/`NextUint32N` with zero `float64` and zero global state).
- `src/pkg/market/prng_test.go`: Automated unit and concurrency test suite covering SplitMix64/PCG32 known-answer vectors, odd-increment and nil/zero-value validation, stream determinism/distinction across salts, bounded range and rejection-sampling boundary cases, replay/seed sensitivity, `mustStreamPRNG` guard, and race-safe concurrent instances.

### Changed
- `src/pkg/market/doc.go`: Updated package overview for `TASK-005A` scope, zero-`float64` contract, zero global PRNG state, and import boundary (`stdlib` only in `TASK-005A`; design allows `stdlib` + `shopspring/decimal` + `pulse/src/pkg/domain`).
- `docs/design/TASK-005-DESIGN.md` (§3 & §4.1, `T-05A-F-02`, `T-05A-F-03`): Aligned §4.1 stream names with `StreamRegime`, `StreamFactors`, `StreamIdio` and clarified §3 to distinguish implemented `TASK-005A` PRNG foundation from the unimplemented Irwin–Hall $K=12$ sampler (`TASK-005B`) and pending components.
- `AI_ASSISTANCE_LOG.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `ROADMAP.md` (`T-05A-F-04`): Recorded `TASK-005A` completion, Hydrogen's initial (`97.0%` coverage, WSL `-race` pass, Windows `cc1.exe` `-race` limitation) and cleanup (`98.0%` coverage) verification, Flint's independent review outcome (`PASS WITH FINDINGS`, zero Critical/High/Medium findings, four Info findings `T-05A-F-01`–`T-05A-F-04` resolved), zero dependency changes, and zero `TASK-005B` work started — pending final regression review and project-owner approval.

---

## [2026-12-04] — Phase 2 (Design Approval & Freeze): `TASK-005` Design Revision 9 & `ADR-019` Accepted (Design Only)

### Documentation Sign-Off & Freeze (Zero Code, Test, Migration, or Dependency Changes)
- Project owner approved and froze `docs/design/TASK-005-DESIGN.md` **Revision 9** following the independent final review verdict **`PASS`** with **zero open findings** (preserving the Revision 7–9 review history in `docs/reviews/TASK-005-REVIEW.md` and `docs/reviews/TASK-005-REVIEW-2.md`).
- Updated `DECISIONS.md` **`ADR-019`** status from `Proposed` to **`Accepted — Design Only`**, explicitly recording that this accepts and freezes the `TASK-005` architectural/mathematical specification only and does **NOT** mark `TASK-005` implemented or test-complete.
- Updated `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, `ROADMAP.md`, and `AI_ASSISTANCE_LOG.md` to reflect `TASK-005` design Revision 9 acceptance/freeze (`TASK-005` implementation: **Not started**; `TASK-005` tests: **Not yet executed**; `TASK-004`/`TASK-004A` acceptance status unchanged).

---

## [2026-12-04] — Phase 2 (Design Only): `TASK-005` Design Revisions 1–9 & Independent Reviews (`F-06` & `F-07` Closure)

### Documentation Only (No Code, Test, Migration, or Dependency Changes)
- Drafted and iteratively refined `docs/design/TASK-005-DESIGN.md` (now **Revision 9**) and `DECISIONS.md` (`ADR-019`, Status: **`Proposed`**, resolving `UD-008` and deferring `UD-009` to `TASK-010`) specifying the canonical `splitmix64-pcg32-xsh-rr-v1` PRNG, discrete Irwin-Hall ($K = 12, M = 10^6$) bounded sampler, deterministic `252`-session calendar, unit-safe two-factor basis-point return model, reassessed semi-Markov transition matrix (`MinDwellTicks = 15`, uniform `ticksInRegime = 0` reset), conditional `WHIPSAW` pulse moments, absorbing-DP hitting probabilities, and in-memory `MarketSnapshot` / `MarketAgent` contracts.
- Resolved all five Revision 7 independent review findings (`docs/reviews/TASK-005-REVIEW.md`, verdict **`PASS WITH FINDINGS`**) in Revision 8: `T-05-F-01` (`P(RECOVERY -> CRASH | exit from RECOVERY) = 40/350 = 11.43%`), `T-05-F-02` (`MarketPrice` carries no separate `Currency` field; `Validate()` delegates to `IsRegisteredAsset`, `Tick >= 0`, `Price.ValidatePositive()`), `T-05-F-03` (reachable exit set `A = {W, C}` notation), `T-05-F-04` (Euclidean integer floor division `floor` ≡ Go `/` ≡ Python `//` for `252`-session calendar drops), and `T-05-F-05` (`TASK-005` in-memory vs. `TASK-010` persistence ownership aligned across `docs/design/TASK-005-DESIGN.md`, `HANDOFF.md`, and `ROADMAP.md`).
- Resolved the two observations from the Revision 8 regression review (`docs/reviews/TASK-005-REVIEW-2.md`, verdict **`PASS WITH FINDINGS`**) in Revision 9: removed stale revision self-references in `docs/design/TASK-005-DESIGN.md` (§7.2 timing/tail-path notes) and `DECISIONS.md` (`ADR-019` header) without changing any mathematical semantics (`T-05-F-06`), and recorded the `TASK-005` design/review history in `AI_ASSISTANCE_LOG.md`, `CHANGELOG.md`, and `IMPLEMENTATION_STATUS.md` (`T-05-F-07`).
- **Status Boundary:** **`TASK-005` is design-only.** Implementation has **NOT started**, `TASK-005` is **NOT accepted**, `ADR-019` remains **`Proposed`**, and **no `TASK-005` tests were executed or claimed**.

---

## [2026-12-04] — Phase 1: `TASK-004` Acceptance & Documentation Closure (`TASK-004C`)

### Documentation Closure (No Code/Test Changes)
- Accepted **`TASK-004`** (and **`TASK-004A`**) following passing execution of all 5 live PostgreSQL integration tests (`TestPostgresMigrationsAndIdempotency`, `TestPostgresIdempotent50ClientSeeding`, `TestPostgresConstraintsForeignKeysAndPrecision`, `TestPostgresSameClientConcurrentLockingAndDifferentClientParallelism`, `TestPostgresRollbackAndContextCancellation`) and full repository verification (`go test -count=1 -cover ./...`, `go vet ./...`, `go build ./...`, `go mod verify`).
- Recorded independent review outcomes (`docs/reviews/TASK-004-REVIEW.md` and `docs/reviews/TASK-004A-REVIEW.md`, both `PASS WITH FINDINGS`, preserving both review documents untouched), confirming Medium findings `M-01` and `M-02` are resolved and independently verified at the code level.
- Formally recorded Low findings **`L-01` through `L-04`** as **deferred (not fixed)** with severity (`Low`) and rationale across `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, `ROADMAP.md`, `AI_ASSISTANCE_LOG.md`, and `docs/DATABASE_DESIGN.md`.
- Marked `TASK-004` completed/accepted in `ROADMAP.md` and `IMPLEMENTATION_STATUS.md`, unblocking Phase 2 (`TASK-005`).

---

## [2026-12-04] — Phase 1: `TASK-004A` Independent Review Fixes (`M-01` & `M-02`)

### Added
- `src/pkg/storage/migrations/00002_enforce_registered_assets.sql`: Non-destructive additive migration enforcing `chk_assets_registered_universe` over the 8 canonical `domain.DefaultUniverse()` instrument IDs (keeping `00001_initial_schema.sql` untouched).
- `src/pkg/storage/postgres/portfolio_repo_test.go`: Unit regression suite verifying half-even ties/boundaries (`0.0000005`->`0.000000`, `1.23445`->`1.2344`, `0.00004` price rejection), read-back decimal scale enforcement, and fixed-universe checks (`ValidateSeedDataset`, `preparePositionWrite`, `prepareMarketPriceWrite`).
- `tests/integration/storage_postgres_test.go`: Added live-PostgreSQL `M-01` half-even quantity/price round-trip checks and `M-02` `chk_assets_registered_universe` rejection check (still pending live Postgres execution).

### Changed
- **`src/pkg/storage/postgres/portfolio_repo.go` (`M-01` & `M-02`):** Extracted `preparePositionWrite`, `prepareMarketPriceWrite`, half-even write formatters (`formatMoneyHalfEven`, `formatQuantityHalfEven`, `formatWeightHalfEven`, `formatMetricHalfEven`), and read helpers (`parseRoundedDecimal`, `parseMoney`) so `RoundQuantity`/`RoundPrice`/`RoundMoney`/`RoundWeight`/`RoundMetric` are always applied before `StringFixed` and on repository reads, rejecting prices rounding `<= 0` and unregistered/cash position writes.
- **`src/pkg/storage/postgres/seed.go` (`M-02` & `M-01`):** Added `ValidateSeedDataset` enforcing `domain.LookupAsset` canonical equality for assets and `domain.IsRegisteredAsset` (excluding `CASH_INR`) for restrictions, plus half-even write formatting via shared helpers.
- **`src/pkg/storage/postgres/migrate_test.go`:** Extended migration structural test to cover `00002_enforce_registered_assets.sql`.
- Updated `docs/DATABASE_DESIGN.md`, `DECISIONS.md` (`ADR-017`), `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `AI_ASSISTANCE_LOG.md` while keeping `TASK-004` open pending live PostgreSQL integration runs.

---

## [2026-12-04] — Phase 1: PostgreSQL Schema, Migrations & 50-Client Generator (`TASK-004`)

### Added
- Pinned `github.com/pressly/goose/v3 v3.25.0` in `go.mod` and `go.sum` (`ADR-016`, updating `pgx/v5` to `v5.7.5`).
- Embedded SQL schema migration `src/pkg/storage/migrations/00001_initial_schema.sql` (`clients`, `assets`, `client_restricted_assets`, `portfolios`, `positions`, `target_allocations`, `market_prices`) with strict `NUMERIC` scales, `CHECK` constraints, `ON DELETE RESTRICT` FKs, and indexes (`ADR-017`).
- Deterministic 50-client, 8-asset generator under `src/pkg/storage/seed/` (`generator.go`, `generator_test.go`).
- PostgreSQL migrator, idempotent seeder (`ON CONFLICT DO NOTHING`), and `SELECT ... FOR UPDATE` repository under `src/pkg/storage/postgres/` (`migrate.go`, `seed.go`, `portfolio_repo.go`, `migrate_test.go`).
- Real PostgreSQL integration test suite `tests/integration/storage_postgres_test.go` (migrations, idempotent seeding, constraints, decimal precision, same-client serialization, different-client parallelism, rollback/cancellation).
- Regression tests in `src/cmd/pulse/main_test.go`, `src/pkg/server/server_test.go`, and `src/pkg/config/config_test.go`.

### Changed
- Fixed `TASK-002` findings `F-01`/`F-08` in `src/pkg/server/server.go` and `src/cmd/pulse/main.go` (`/readyz` returns `503` when DB configured but unreachable, masking raw error strings) and `F-03` in `src/pkg/config/config.go` (`PULSE_DB_MAX_CONNS` `int32` overflow guard), plus added `PULSE_AUTO_MIGRATE` / `PULSE_AUTO_SEED` startup options in `config.go`, `main.go`, `docker-compose.yml`, and `.env.example`.
- Updated `DECISIONS.md` (`ADR-015`–`ADR-018`, resolving `UD-004`), `docs/DATABASE_DESIGN.md`, `ROADMAP.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `AI_ASSISTANCE_LOG.md`.

---

## [2026-12-04] — Phase 1: `TASK-003` Cleanup Pass & Acceptance

### Added
- `src/pkg/domain/assets.go`: `LookupAsset` and `IsRegisteredAsset` registry helpers (`ADR-014`, `R-05`).
- `src/pkg/domain/domain_test.go`: `TestCleanupPass_R01_R02_R03_R05` covering `R-01` adversarial tie behavior, `R-02` `1.000100` category boundary, `R-03` remaining error/success branches (`97.2%` domain statement coverage), and `R-05` unregistered asset rejections.
- `DECISIONS.md`: `ADR-014` (fixed 8-instrument `DefaultUniverse` enforcement, `DecimalSqrt` finite-guard contract, and `[0, 1 + weightSumTol]` category weight bound).

### Changed
- Enforced `DefaultUniverse` registration across `Position.Validate`, `MarketPrice.Validate`, `TradeProposal.Validate`, `AllocationWeights.Validate`, and `CalculateCategoryWeights` (plus `catalog[id].ID == id` check).
- Documented `R-01` (`DecimalSqrt` guard limitation) and `R-02` (category tolerance boundary) in `src/pkg/domain/rounding.go`, `src/pkg/domain/math.go`, and `docs/DOMAIN_MODEL.md`.
- Marked `TASK-003` **Accepted** in `IMPLEMENTATION_STATUS.md` and `HANDOFF.md`, unblocking `TASK-004`.
- Updated `.gitignore` to ignore `*.prof` and `\$prof`.

### Removed
- Deleted stray `$prof` coverage profile artifact (`R-04`).

---

## [2026-12-04] — Phase 1: `TASK-003` Correction Pass (Addressing DeepSeek Review Findings)

### Changed
- **`src/pkg/domain/math.go`:** Added `CalculatePositionValueExact` and `CombineWeightsWithCash`; documented canonical NAV convention (`M-01`) and 1-bps weight-sum tolerance (`L-06`); enforced `[0, 1]` and `1 ± 0.0001` weight bounds plus `r_t >= -1` volatility bounds (`M-02`); computed fees from unrounded `ExactNotional` with single rounding and `ErrZeroSettlementNotional` rejection (`L-01`); preserved unrounded `PeakValue`/`TroughValue` in `CalculateMaxDrawdown` (`L-03`).
- **`src/pkg/domain/rounding.go`:** Increased `DecimalSqrt` guard precision (`>= 44` dp, exponent-scaled) and tightened convergence to `1e-36` with oscillation-break stopping (`L-02`), fixing `DecimalSqrt(0.9999999999999999)`; removed unused `ScaleFeeRate` and added `MaxFeeRateBps = 10000` (`L-05`).
- **`src/pkg/domain/money.go` & `portfolio.go`:** Clarified signed `NewMoney`/`MulDecimal` vs. `NewNonNegativeMoney`/`MulNonNegativeDecimal`; rejected `AssetCashINR` in `Position`, `TradeProposal`, and `assetWeights` (`L-05`); enforced `RateBps in [0, 10000]` and `ScaleMoney` precision on `MinimumFee`.
- **`src/pkg/domain/domain_test.go` & `tests/unit/domain_worked_examples_test.go`:** Added `M-01` (`10.00 + 3×0.005 -> 10.02`), `M-02`, `L-01` (`50.001 @ 1bp`, `149.995 @ 1bp`, `0.005` rejection), `L-02` (`0.9999999999999999`), `L-03` (`80.000 -> 50.001`), `L-04` scale assertions & validation error paths, `L-05`, and `L-06` (`3 × 1/3 -> 0.999999`) regression tests.
- **`DECISIONS.md`, `docs/DOMAIN_MODEL.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, `AI_ASSISTANCE_LOG.md`:** Added `ADR-012` and `ADR-013` and updated status awaiting independent DeepSeek re-review.

### Reason
Resolve all Medium (`M-01`, `M-02`) and Low (`L-01`–`L-06`) findings from `docs/reviews/TASK-003-REVIEW.md` prior to PostgreSQL schema design in `TASK-004`.

---

## [2026-12-03] — Phase 1: Financial Mathematics and Domain Types (`TASK-003`)

### Added
- Pinned `github.com/shopspring/decimal v1.6.0` in `go.mod` and `go.sum` (`ADR-009`).
- Shared financial domain core under `src/pkg/domain/`:
  - `rounding.go` (`504` daily ticks / `252` trading days/year, `RoundHalfToEven` scale helpers, zero-`float64` Newton-Raphson `DecimalSqrt`).
  - `money.go` (`INR` `Currency` and `Money` with strict currency-mismatch guards).
  - `assets.go` (`AssetCategory`, `Asset`, 8-instrument synthetic INR `DefaultUniverse()`, `MarketPrice`).
  - `client.go` (`Client`, `InvestmentObjective`, `RiskProfile`, `AllocationWeights`, `PortfolioDriftResult`).
  - `portfolio.go` (`Position`, `Portfolio`, `TradeSide`, `FeeSchedule`, `TradeProposal`, `RiskMetrics`, `VolatilityResult`, `DrawdownResult`).
  - `math.go` (position/portfolio valuation, allocation & category weights, drift, simple & period returns, sample volatility, maximum drawdown, and transaction cost calculations with worked-example docstrings).
  - `domain_test.go` (table-driven unit and edge-case tests).
- Root unit verification in `tests/unit/domain_worked_examples_test.go`.

### Changed
- Updated `DECISIONS.md` (`ADR-009`, `ADR-010`, `ADR-011`; resolved `UD-001`, `UD-002`, `UD-005`), `docs/DOMAIN_MODEL.md`, `ROADMAP.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, and `AI_ASSISTANCE_LOG.md`.

### Reason
Establish a deterministic, zero-`float64`, currency-safe mathematical foundation for all downstream agents and invariant checks.

---

## [2026-12-03] — Phase 1: Repository Scaffolding, Build Configuration & Dependency Pinning (`TASK-002`)

### Added
- Go module initialization: `go.mod` (`module pulse`, `go 1.24.5`) and `go.sum` pinning `github.com/jackc/pgx/v5 v5.7.2`.
- Foundation packages under `src/`:
  - `src/cmd/pulse/main.go` (entrypoint, `-healthcheck`, DB readiness wait, HTTP server, graceful shutdown).
  - `src/pkg/config/` (`config.go`, `config_test.go`).
  - `src/pkg/platform/logging/` (`logger.go` using `log/slog`).
  - `src/pkg/platform/db/` (`db.go`, `db_test.go` using `pgxpool`).
  - `src/pkg/server/` (`server.go`, `server_test.go` exposing `/healthz` and `/readyz`).
  - Package boundary placeholders (`doc.go`) in `src/pkg/{market,portfolio,risk,compliance,execution,audit,simulation}/`.
- Root smoke test suite: `tests/smoke/foundation_test.go`.
- Containerization & environment scaffolding: `Dockerfile` (multi-stage pinned `golang:1.24.5-alpine3.21` -> non-root `alpine:3.21`), `.dockerignore`, `docker-compose.yml` (`postgres:16.6-alpine3.21` + persistent volume + healthcheck), `.env.example`, `.gitignore`.
- Cross-platform `Makefile` (`build`, `run`, `test`, `test-race`, `fmt`, `vet`, `verify`, `clean`, `docker-build`, `up`, `down`).

### Changed
- Adopted `src/pkg/...` instead of `src/internal/...` (`ADR-007`) so root `tests/` packages can import modular packages directly.
- Updated `PROJECT_CONTEXT.md`, `ARCHITECTURE.md`, `DECISIONS.md`, `IMPLEMENTATION_STATUS.md`, `ROADMAP.md`, `HANDOFF.md`, and `AI_ASSISTANCE_LOG.md`.

### Reason
Establish a reproducible, dependency-pinned Go + PostgreSQL runtime and build foundation prior to implementing financial domain types and multi-agent logic in `TASK-003`+.

---

## [2026-12-03] — Phase 0: Project Initialization (`TASK-001`)

### Added
- Root governance & engineering blueprint documents (`PROJECT_CONTEXT.md`, `ROADMAP.md`, `REQUIREMENTS.md`, `ARCHITECTURE.md`, `DECISIONS.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, `CHANGELOG.md`, `AI_ASSISTANCE_LOG.md`).
- Design & verification blueprints under `docs/` (`DOMAIN_MODEL.md`, `DATABASE_DESIGN.md`, `API_SPECIFICATION.md`, `TESTING_STRATEGY.md`, `BENCHMARKS.md`, `architecture/README.md`).
- Placeholder directory structure (`src/.gitkeep`, `tests/.gitkeep`).

### Preserved
- `VIT X Yubi Assignment .pdf` retained unmodified at repository root.
