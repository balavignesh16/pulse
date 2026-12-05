# PULSE — Agent Handoff

> **Read Order for Every New AI Agent:**
> 1. `PROJECT_CONTEXT.md`
> 2. `ROADMAP.md`
> 3. `IMPLEMENTATION_STATUS.md`
> 4. `HANDOFF.md` (this file)
> 5. `DECISIONS.md` and relevant `docs/*.md`

---

## 1. Current Development State

- **Phase:** **Phase 1 Complete** — `TASK-003` & `TASK-004`/`TASK-004A` remain **ACCEPTED** (`2026-12-04`). Phase 2 **`TASK-005` Design is Accepted & Frozen** (`docs/design/TASK-005-DESIGN.md` **Revision 9**, `ADR-019` **`Accepted — Design Only`**). **`TASK-005A`–`F`, `TASK-006`, `TASK-007`, `TASK-008`, `TASK-009`, `TASK-010`, `TASK-011`, `TASK-012`, `TASK-013`, and `TASK-014` (`Accepted — Flint PASS WITH FINDINGS`; ChatGPT Adjudication: ACCEPTED) are ACCEPTED**. `SUBMISSION.md` remains a draft; **no commit, tag, or push has occurred** (do not claim full production readiness).
- **Completed & Verified Work:**
  - Embedded ordered PostgreSQL schema migrations (`src/pkg/storage/migrations/00001_initial_schema.sql` preserved; `00002_enforce_registered_assets.sql` adds `chk_assets_registered_universe` across the 8 registered instruments).
  - Deterministic 50-client + 8-asset generator (`src/pkg/storage/seed/generator.go`).
  - PostgreSQL migrator, idempotent seeder with `ValidateSeedDataset`, and `SELECT ... FOR UPDATE` repository enforcing half-even rounding (`domain.RoundQuantity`, `domain.RoundPrice`, `domain.RoundMoney`, `domain.RoundWeight`, `domain.RoundMetric`) across writes and reads (`src/pkg/storage/postgres/`).
  - Fixed `TASK-002` findings `F-01` (`/readyz` 503 when DB configured but unreachable), `F-03` (`PULSE_DB_MAX_CONNS` overflow), and `F-08` (masking raw DB error details in `/readyz`).
  - Independent reviews: `docs/reviews/TASK-004-REVIEW.md` (`PASS WITH FINDINGS`) and `docs/reviews/TASK-004A-REVIEW.md` (`PASS WITH FINDINGS` confirming `M-01` & `M-02` resolved at code level).
  - **Live PostgreSQL integration tests (`tests/integration/storage_postgres_test.go`) — ALL 5 PASS:**
    - `TestPostgresMigrationsAndIdempotency` — **PASS**
    - `TestPostgresIdempotent50ClientSeeding` — **PASS**
    - `TestPostgresConstraintsForeignKeysAndPrecision` — **PASS**
    - `TestPostgresSameClientConcurrentLockingAndDifferentClientParallelism` — **PASS**
    - `TestPostgresRollbackAndContextCancellation` — **PASS**
  - **Full repository verification — ALL PASS:** `go test -count=1 -cover ./...`, `go vet ./...`, `go build ./...`, and `go mod verify`.
  - **`TASK-005A` Deterministic PRNG Foundation (`src/pkg/market/doc.go`, `prng.go`, `prng_test.go`) — ACCEPTED:** `splitmix64-pcg32-xsh-rr-v1` (`SplitMix64`, `PCG32` XSH-RR, `StreamRegime`/`StreamFactors`/`StreamIdio`, `TryNextUint32N`/`NextUint32N`, `T-05A-F-01`–`T-05A-F-04` resolved, `98.0%` coverage, WSL `-race` pass); accepted.
  - **`TASK-005B` Discrete Irwin–Hall $K=12$ Sampler (`src/pkg/market/doc.go`, `prng.go`, `prng_test.go`) — ACCEPTED:** `IrwinHallFromDraws`, `TryNextIrwinHall`, `NextIrwinHall` (12 sequential unbiased draws, support `[-5.999994, +5.999994]`, mean `0`, variance `0.999999999999`, excess kurtosis documented/tested, `99.2%` coverage, WSL `-race` pass, `T-05B-F-01` closed); accepted.
  - **`TASK-005C` Synthetic Trading Calendar + Four-State Markov Regime Engine (`src/pkg/market/calendar.go`, `calendar_test.go`, `regime.go`, `regime_test.go`, `doc.go`) — ACCEPTED:** **252 sessions/year**, **504 sessions over two years** in **IST** (`+05:30`), four-state Markov engine with **15-tick minimum dwell**, `94.4%` coverage, WSL `-race` pass, `T-05C-F-01` closed; accepted.
  - **`TASK-005D` Market Factors & Asset Return Generation (`src/pkg/market/model.go`, `model_test.go`, `doc.go`) — ACCEPTED:** Unit-safe `BasisPoints`/`FactorBeta`, **8 assets × 4 regimes** parameters + `R_min` verification, seed-`20261204` return vectors, `90.6%` coverage, WSL `-race` pass, `T-05D-F-01` closed; accepted.
  - **`TASK-005E` Price Engine & Immutable Market Snapshots (`src/pkg/market/snapshot.go`, `snapshot_test.go`, `doc.go`; zero new deps) — IMPLEMENTED AND ACCEPTED:** Tick `0` initial prices, 4dp half-even `RoundPrice` updates, fail-closed `ErrGeneratedPriceNonPositive`, constant `1.0000 INR` `CASH_INR`, immutable defensive-copied `MarketSnapshot`, `BuildInitialSnapshot`, and atomic `AdvanceSnapshot`. Independent Flint review: **`PASS WITH FINDINGS`**, **`T-05E-F-01`** (Info severity, documentation-record lag) as the only finding (remediated here), **`89.6%`** market coverage; formatting, vet, market tests, **WSL race test**, full Go tests (live `PULSE_TEST_DATABASE_URL` integration tests skipped when unset), build, and `go mod verify` passed (native Windows `-race` blocked by 32-bit `cc1.exe`, WSL `-race` passed).
  - **`TASK-005F` `Generator` Orchestration & `MarketAgent` (`src/pkg/market/generator.go`, `generator_test.go`, `agent.go`, `agent_test.go`, `doc.go`; zero new deps) — IMPLEMENTED AND ACCEPTED:** Deterministic `Generator`/`GeneratorConfig` (`0..504`) and stateful `MarketAgent` integrating calendar, PRNG streams, regime engine, factor/return generation, price engine, and immutable `MarketSnapshot`. Independent Flint review: **`PASS WITH FINDINGS`**, accepted by project owner; findings **`T-05F-F-01`** (Low, non-blocking: single shared `Generator` or `MarketAgent` instance is not synchronized for concurrent access; independent instances race-tested under WSL `-race`; same-instance concurrency not required by frozen design) and **`T-05F-F-02`** (Info, record lag closed here); **`89.8%`** market coverage; `gofmt`, `go vet ./...`, market tests, **WSL race test**, full Go tests (5 live `PULSE_TEST_DATABASE_URL` integration tests skipped when unset), `go build ./...`, and `go mod verify` passed (native Windows `-race` fails on 32-bit MinGW `gcc`/`cc1.exe`, WSL `-race` passed).
  - **`TASK-006` Portfolio Agent & Rebalancing Engine (`src/pkg/portfolio/`: `doc.go`, `config.go`, `state.go`, `valuation.go`, `rebalance.go`, `agent.go` + `_test.go` suites; zero new deps) — IMPLEMENTED AND ACCEPTED:** Validated `ClientConstraints`, `RebalancePolicy`, `ClientPortfolioConfig` (with suitability checks and deep clones), `NewInitialPortfolio` / `ClonePortfolio` / `ProjectPortfolioAfterProposals`, `EvaluateValuation` against immutable `MarketSnapshot`, zero-`float64` two-phase SELL-before-BUY `EvaluateRebalance`, and concurrency-safe `PortfolioAgent`. Independent Flint review: **`PASS WITH FINDINGS`**, accepted by project owner; **`T-06-F-01`** (Low, non-blocking — **NOT fixed**: `ProjectPortfolioAfterProposals` trusts supplied `Cost.GrossNotional` and `Cost.Fee` instead of independently re-deriving and validating them; actual `EvaluateRebalance` proposals are consistent; documented as defensive robustness limitation for future consideration) and **`T-06-F-02`** (Info, documentation lag closed here); **`84.8%`** portfolio coverage; `gofmt`, `go vet ./...`, portfolio tests, **WSL race test** (`go test -race -count=1 ./src/pkg/portfolio/...`), full Go tests (live `PULSE_TEST_DATABASE_URL` integration tests skipped when unset), `go build ./...`, and `go mod verify` passed (native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, WSL `-race` passed).
  - **`TASK-007` Risk Engine (`src/pkg/risk/`: `doc.go`, `types.go`, `metrics.go`, `agent.go`, `risk_test.go`, `regression_test.go`; zero new deps) — IMPLEMENTED / ACCEPTED — FLINT `PASS WITH FINDINGS`:** Stateless, concurrency-safe `RiskAgent` (`Assess`, `AssessBatch`, `AssessState`) computing zero-`float64` pre-trade and post-trade volatility (realized NAV and pro-forma snapshot-weighted), historical/rolling max drawdown and current drawdown, single-asset concentration, asset-class exposures, `IsRiskReducing` directionality, independently computed fees via `domain.CalculateTransactionCost`, and threshold breach `RiskFlag` annotations with fail-closed validation against stale/mismatched `MarketSnapshot`s. Independent Flint review: **`PASS WITH FINDINGS`**, accepted by project owner with zero blocking findings; **`T-07-F-01`** (Info, non-blocking, documentation lag) remediated by this documentation update; **`85.7%`** risk coverage; full Go tests, `go vet`, build, `go mod verify`, and **WSL race test** passed; live PostgreSQL integration tests (`tests/integration/storage_postgres_test.go`) were skipped because `PULSE_TEST_DATABASE_URL` was unset (native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, WSL `-race` passed).
  - **`TASK-008` Independent Compliance Engine (`src/pkg/compliance/`: `doc.go`, `policy.go`, `types.go`, `engine.go`, `engine_test.go`, `regression_test.go`; zero new deps) — IMPLEMENTED / ACCEPTED — FLINT `PASS WITH FINDINGS`:** Standalone `Engine` (`Evaluate`, `EvaluateBatch`, `VerifyApproval`) decoupled from `src/pkg/portfolio`, computing independent costs and post-trade weights, cross-checking `RiskAssessment`, enforcing all client constraints and crash/passive-drift rules, and signing verifiable HMAC-SHA256 `ApprovalToken` bindings. Independent Flint verification: **`80.0%`** compliance coverage, full Go tests, `go vet`, build, `go mod verify`, and **WSL race test** passed; PostgreSQL integration tests skipped because `PULSE_TEST_DATABASE_URL` was unset (native Windows `-race` blocked by 32-bit `gcc`/`cc1.exe`, WSL `-race` passed). Verdict **`PASS WITH FINDINGS`**, accepted by project owner: `T-08-F-01` (Medium, non-blocking partial `RiskAssessment` cross-validation limitation accepted), `T-08-F-02` (Low, non-blocking `EvaluateBatch` comment corrected with zero runtime change), `T-08-F-03` (Low, mixed-batch projection mismatch fails closed with `RuleRiskAssessmentMismatch`), `T-08-F-04` (regression verified 50 clients × 46 ticks, not full 504 ticks), `T-08-F-05` (Info, documentation lag closed here), and `T-08-F-06` (`NewDeterministicEngine` key is not a production secret; production requires strong managed key via `NewEngine`; execution idempotency remains `TASK-009`).
  - **`TASK-009` Atomic Execution Engine & Immutable Audit Engine (`00003_execution_audit_tables.sql`, `config.go`, `src/pkg/audit/`, `src/pkg/execution/`, `execution_audit_postgres_test.go`; zero new deps) — IMPLEMENTED / ACCEPTED — FLINT `PASS WITH FINDINGS`:** Additive PostgreSQL migration `00003`, `PULSE_COMPLIANCE_HMAC_KEY` config validation, `audit.Recorder` (serialized `audit_chain_head ... FOR UPDATE`, canonical JSONB hashing, explicit lifecycle stage + separate-TX failure events, `VerifyChainIntegrity`, `VerifyAuditCompleteness`), and `execution.Engine` (`Execute`, `ExecuteApprovedBatch`, `portfolios ... FOR UPDATE` -> `VerifyApproval` -> half-even atomic settlement -> `EXECUTION` audit, `ReconcileClientLedger`). Verified against live **PostgreSQL 16.6** (`PULSE_TEST_DATABASE_URL` set): **11/11** integration tests in `tests/integration/...` (`6` execution/audit + `5` storage), full Go tests, `go vet`, `go build`, `go mod verify`, and **WSL `-race`** (unit packages + all 11 live DB integration tests) passed with zero skips; combined audit/execution coverage = **`72.5%`** (standalone `audit` **`26.7%`**, `execution` **`12.1%`**, `config` **`73.2%`**). *(PostgreSQL integration tests skip when `PULSE_TEST_DATABASE_URL` is unset.)* Flint verdict **`PASS WITH FINDINGS`** (zero Critical/High; owner accepted): `T-09-F-01`–`T-09-F-13` documented open (Medium: `T-09-F-01` production HMAC key not wired, `T-09-F-02` rejected compliance decision persistence lifecycle gap, `T-09-F-03` batch reconciliation leg ordering; Low: `T-09-F-04`–`F-07`; Info: `T-09-F-08`–`F-13`), and `T-09-F-14` (Info documentation lag) closed here.
- **Deferred Findings (`L-01`–`L-04` — NOT Fixed):**
  - `L-01` (`Low`): Missing FK-supporting index on `client_restricted_assets.asset_id` (static 8-asset table; revisit in performance tuning if queried by `asset_id`).
  - `L-02` (`Low`): Seeder `pTag.RowsAffected() > 0` guard vs. backfill comment (`seed.go`; preserves existing portfolio targets intentionally).
  - `L-03` (`Low`): Deferred `tx.Rollback(ctx)` uses request context (behavior data-safe via `pgx/v5` connection teardown on cancel; harden during `TASK-009`).
  - `L-04` (`Low`): Dedicated unit tests inside `src/pkg/storage/migrations` and higher offline `storage/postgres` coverage (`15.1%` offline; full runtime behavior verified via live PostgreSQL integration tests).
- **Current Task:** **`TASK-014` Accepted — Flint `PASS WITH FINDINGS` (not `PASS`; ChatGPT Adjudication: ACCEPTED)**. **`TASK-003`–`TASK-014` are accepted** (`ADR-019` remains **`Accepted — Design Only`**). **No commit, tag, or push has occurred**; `SUBMISSION.md` remains a draft pending identity confirmation and final release freeze.
  - **Resolved Findings:** `T-14-F-D-01` (**Medium**, `.dockerignore` exclusions), `T-14-F-C-01` (**High**, removed fixed `container_name`s from `docker-compose.yml`), `T-14-F-C-02` (**Medium**, `PULSE_ENV=production` default in `docker-compose.yml` & `.env.example`). Residual non-blocking Info findings and limitations remain documented; do not claim full production readiness.
  - **Flint Independent Verification:** Verified fresh isolated Compose volume + `50 × 504` `full-cycle` simulation (`COMPLETED`, tick `504`, `all_satisfied=true`, `INV-01`–`INV-04` and `INV-06` satisfied, independent wall time **`78.561s`** `< 180s`; `INV-05`/`INV-07` verified by `TASK-010`/`TASK-011` test suites).
  - **Hydrogen Pre-Review Verification (`pulse_t14_fresh_20261205`):** Docker build (`5.06s` cached / `47.4s` uncached Node 24 stage), `HAS_PULSE_ENV_PROD=True`, `HAS_CONTAINER_NAME=False`, missing-secret fail-closed (`EXIT_NO_HMAC=1`, `EXIT_NO_PGPW=1`), `50×504` `full-cycle` (`58.12s` / `60.34s` wall), `UI_ROOT_STATUS=200`, `AUDIT_CHAIN_VERIFIED=True`, `COMPLETENESS=True`, full `go test -count=1 ./...` (`0` skips), `gofmt -l`, `go vet`, `go build`, `go mod verify`, and `web/` checks PASS.
  - **Dashboard, API & Resume Baseline Fix (`TASK-013`):** Added `/api/v1/{health,runs,runs/{id},runs/{id}/cancel,runs/{id}/resume,runs/{id}/clients,runs/{id}/clients/{cid},runs/{id}/decisions,runs/{id}/executions,runs/{id}/audit}` and optional `web/dist/` SPA serving in `src/pkg/server/api.go` + `src/cmd/pulse/main.go` (single-writer `simController`, zero HMAC secret exposure). Built React 19 + TypeScript + Vite dashboard (`web/`). Fixed abort/resume `INV-04` ledger corruption by persisting Tick-0 `initial_portfolios` in `simulation_runs.summary_json` inside `CreateSimulationRun`, preserving it in `FinishSimulationRun` on `ABORTED`/`FAILED`, and recovering it via `resolveResumeInitialPortfolios` during resumed-run reconciliation (`api.go` omits `summary` when `status != "COMPLETED"`).
  - **Verification:** Frontend `npm run typecheck`, `npm test` (`2/2`), `npm run build` PASS; `10/10` `TestAPISimulationStartCancelResumeAndReadEndpoints` (`63.311s`), `3/3` `TestSimulationCrashRegimeRejectionsCancellationAndResume` + `3/3` `TestSimulationDeterministicPartialTickMultiAbortAndRepeatedResume` (`50.704s`), full `go test -count=1 ./...` (`0` skips across all `18` test packages), WSL `-race` (`6` packages incl. `tests/integration` `175.747s`, `src/pkg/server` `7.826s`), `gofmt -l`, `go vet`, `go build`, `go mod verify` PASS.
  - **Flint `TASK-013` Findings (`T-13-F-01`–`T-13-F-08`, All Non-Blocking):** `T-13-F-04` (**Medium**, non-blocking, **NOT fixed**): legacy pre-fix `simulation_runs` rows lacking `initial_portfolios` in `summary_json` fall back to `seed.GenerateDefaultDataset()` when `cfg.InitialPortfolios` is nil. *(Per-ID descriptions/severities for the remaining IDs are not invented as `docs/reviews/TASK-013-REVIEW.md` is not present in `docs/reviews/`.)*
  - **Benchmark & 10× Scale Evidence (`docs/BENCHMARKS.md`, PostgreSQL 16.6, Zero Skips):**
    - Microbenchmarks: `MarketGeneration504Ticks` `30.34 ms`, `PortfolioEvaluateRebalance` `54.4 µs`, `RiskAssess` `130.7 µs`, `ComplianceEvaluate` `25.7 µs` (Windows sub-ms `p50_ns`/`p95_ns` `0` readings are timer-granularity artifacts, not zero latency), `ExecutionSingleTradePostgres` `13.08 ms` (`p50=12.65 ms`, `p95=15.37 ms`, `p99=24.59 ms`).
    - Baseline `50×504` (`ProfileMarkov`): Hydrogen `36.74s` (`w=1`), `25.16s` (`w=4`), `22.03s` (`w=8`) vs Flint `54.55s` (`w=1`), `28.53s` (`w=4`), `29.28s` (`w=8`); `ProfileFullCycle` (`w=8`): `102.87s`. Required `50×504` remains well below `180s`.
    - Full 10× Scale (`500×504`, `ProfileMarkov`, `w=8`): Hydrogen `207.08s` (`3m27.083s`) / Flint `248.68s` (`AllSatisfied == true`). **Both exceed `180s`; do not claim 10× meets `< 180s`.**
    - `pprof` hotspots (scratch-only profiles): `56.14%` cum CPU in GC/allocation (`runtime.gcDrain` `34.22%`, `mallocgc` `21.92%`), driven by `math/big.nat.make` (`51.01%`), `CalculatePeriodReturns` (`29.34%` cum), and `DefaultUniverse`/`DefaultUniverseMap` (`7.42%`); DB contention from `audit_chain_head FOR UPDATE` + `synchronous_commit=on`. Zero production optimizations implemented (`0` `src/` edits).
  - **Flint `TASK-012` Non-Blocking Findings (`T-12-F-01`–`T-12-F-12`; per-ID severity table not present in `docs/reviews/`):** Documented non-monotonic `w=8` scaling in Flint's run, `500×504 > 180s`, benchmark-reporting-only `float64` in `logFinancialAndDBSummary` (no financial `float64` in `src/`), unreliable Windows sub-ms `p50_ns`/`p95_ns` `0` readings, and scratch-only `pprof` profiles.
  - **Verification Evidence (PostgreSQL 16.6, Zero Skips):** Flint independently reviewed `TASK-011` (`PASS WITH FINDINGS; independently acceptable`, `INV-01`–`INV-07` demonstrated). Hydrogen's pre-review run on live PostgreSQL 16.6 (`0` skipped tests): `gofmt -l`, `go vet ./...`, `go build ./...`, `go mod verify`, `tests/adversarial` (`34.402s`), `tests/invariants` (`34.911s`; `50×504` `ProfileMarkov` `19.499s`), `tests/concurrency` (`6.247s`; `201` concurrent reader cycles), full `go test -count=1 ./...` (`18` test packages), and WSL `-race` (`10` packages, `0` skips) ALL PASS.
  - **Flint `TASK-011` Non-Blocking Findings (`T-11-F-01`–`T-11-F-15`):** All 15 findings carry non-blocking dispositions (individual per-ID severity table not present in `docs/reviews/`). Key documented limitations: (1) `INV-07` replay comparisons omit some valuation (`max_asset_drift`, `annual_volatility`, `volatility_available`, `current_drawdown`, `cumulative_return`), decision (`policy_id`, `policy_version`, `account_version`, `client_state_hash`, `policy_hash`), execution, and audit fields (do not claim complete bit-for-bit parity on omitted fields); (2) no dedicated cross-client token replay assertion was added; (3) `TestAdversarialSingleAssetBoundaryProbeDB` tests near-boundary (`safeQty` with `-20` margin vs `overQty` with `+2` margin), not the exact fee-adjusted threshold; (4) extreme-crash (`ProfileSharpCrash`) threshold-specific assertions have limitations; (5) `readerCycles > 0` is not explicitly asserted in `tests/concurrency/race_stress_test.go`; (6) PostgreSQL integration tests skip when `PULSE_TEST_DATABASE_URL` is unset.

---

## 2. Important Files Added/Updated in `TASK-004`

| File / Directory | Purpose |
| :--- | :--- |
| `go.mod`, `go.sum` | Added pinned `github.com/pressly/goose/v3 v3.25.0` (and `pgx/v5 v5.7.5`, `go 1.24.5` preserved). |
| `src/pkg/storage/migrations/` | `00001_initial_schema.sql` (preserved) + `00002_enforce_registered_assets.sql` (`chk_assets_registered_universe`) + `embed.go`. |
| `src/pkg/storage/seed/` | Deterministic 50-client, 8-asset generator (`generator.go`) + unit tests (`generator_test.go`, `93.9%` coverage). |
| `src/pkg/storage/postgres/` | `migrate.go` (`goose.NewProvider`), `seed.go` (`ValidateSeedDataset` + transactional `ON CONFLICT DO NOTHING`), `portfolio_repo.go` (`SELECT ... FOR UPDATE` + half-even write/read helpers), `migrate_test.go`, `portfolio_repo_test.go`. |
| `tests/integration/storage_postgres_test.go` | Real PostgreSQL tests for migrations, constraints, FKs, precision, same-client serialization, cross-client parallelism, and rollback/cancellation. |
| `src/pkg/server/server.go`, `src/cmd/pulse/main.go`, `src/pkg/config/config.go` | Fixed `F-01`, `F-03`, `F-08` and added `PULSE_AUTO_MIGRATE` / `PULSE_AUTO_SEED` startup flags. |
| `docker-compose.yml`, `.env.example` | Wired `PULSE_AUTO_MIGRATE` & `PULSE_AUTO_SEED`. |
| `DECISIONS.md`, `docs/DATABASE_DESIGN.md` | Added `ADR-015`–`ADR-018` (resolving `UD-004`) and finalized foundation DDL/precision mapping. |

---

## 3. Commands & Tests to Run

### Unit, Static & Race Verification (Runnable Without Docker)
```powershell
$env:GOTOOLCHAIN="local"
go mod verify
gofmt -l src tests
go vet ./...
go build ./...
go test -count=1 -cover ./...
```
Under WSL Ubuntu (64-bit GCC):
```bash
cd /mnt/d/pulse && GOTOOLCHAIN=local "$HOME"/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.24.5.linux-amd64/bin/go test -race -count=1 ./...
```

### Live PostgreSQL Verification (Requires Docker Desktop / PostgreSQL 16.6)
```powershell
Copy-Item .env.example .env
docker compose up -d postgres
$env:PULSE_TEST_DATABASE_URL="postgres://pulse:change_me_local_dev_only@localhost:5432/pulse?sslmode=disable"
$env:GOTOOLCHAIN="local"
go test -count=1 -v ./tests/integration/...
```

---

## 4. Next Recommended Task

1. When authorized, begin **`TASK-010`** (50-Client, 24-Month Multi-Agent Simulation Coordinator): wire production `PULSE_COMPLIANCE_HMAC_KEY` into `compliance.NewEngine` (`T-09-F-01`), persist `COMPLIANCE_DECISION(REJECTED)` + violated rules (`T-09-F-02`), address batch leg ordering in reconciliation if needed (`T-09-F-03`), add run-scoping (`simulation_runs`, `market_prices`, `portfolio_valuations` per `UD-009`), and keep `TASK-013` UI separate while preserving `ADR-019` (`Accepted — Design Only`).
2. Preserve `docs/design/TASK-005-DESIGN.md` Revision 9 design contracts, `docs/reviews/TASK-004-REVIEW.md`, `docs/reviews/TASK-004A-REVIEW.md`, `docs/reviews/TASK-005-REVIEW.md`, `docs/reviews/TASK-005-REVIEW-2.md`, and migrations `00001`–`00003` untouched.

---

## 5. Warnings & Guardrails for the Next AI Agent

1. **Never claim live PostgreSQL tests passed unless `PULSE_TEST_DATABASE_URL` was set and executed without skipping** (when unset, all PostgreSQL integration tests skip).
2. **Production HMAC key & `TASK-009` open findings (`T-09-F-01`–`T-09-F-13`):**
   - `T-09-F-01`: `PULSE_COMPLIANCE_HMAC_KEY` is validated in `config`, not yet wired into production engine construction — wire a strong managed key into `compliance.NewEngine` before deployment; **never** use `NewDeterministicEngine` as a production secret. System is **not** production-ready yet.
   - `T-09-F-02`: Coordinator (`TASK-010`) must explicitly persist `COMPLIANCE_DECISION(REJECTED)` events/rows with `ViolatedRules`; `execution.Engine` logs `EXECUTION_FAILURE` when invoked, not rejected compliance evaluations.
   - `T-09-F-03`: `ReconcileClientLedger` orders by `(account_version_before, executed_at, execution_id)`, which can reorder same-version batch legs relative to settlement; prefer ordering by `audit_events.event_seq` / explicit leg index.
   - Preserve the execution lock DAG (`portfolios FOR UPDATE` -> execution/position mutations -> `audit_chain_head FOR UPDATE`) and keep `T-09-F-04`–`T-09-F-13` limitations documented accurately until explicitly fixed.
3. **Compliance partial risk cross-check (`T-08-F-01`, `T-08-F-03`):** `T-08-F-01` partial `RiskAssessment` cross-validation is an accepted non-blocking limitation, and mixed-batch projection mismatches can fail closed with `RuleRiskAssessmentMismatch`.
4. **Do not assume `ProjectPortfolioAfterProposals` independently re-validates `Cost` (`T-06-F-01`, Low, NOT fixed):** It trusts caller-supplied `Cost.GrossNotional` and `Cost.Fee` (actual `EvaluateRebalance` outputs are consistent; `execution.Engine` independently derives settlement costs via `domain.CalculateTransactionCost`).
5. **Do not assume shared-instance concurrency on `Generator` or `MarketAgent` (`T-05F-F-01`):** A single shared instance is **not** synchronized (no internal mutex/locking exists); construct independent instances per goroutine or serialize externally.
6. **Preserve `SELECT ... FOR UPDATE` per-client serialization (`ADR-015`)** — never use `SKIP LOCKED` for portfolio state mutations.
7. **Preserve `NUMERIC` precision & `CASH_INR` separation (`ADR-017`)** — zero `FLOAT`/`REAL`, zero `float64` in financial math.
8. **Always update** `ROADMAP.md`, `REQUIREMENTS.md`, `IMPLEMENTATION_STATUS.md`, `CHANGELOG.md`, `AI_ASSISTANCE_LOG.md`, and `HANDOFF.md`.
