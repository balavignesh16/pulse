# PULSE — Implementation Status

> **Last Updated:** 2026-12-05
> **Current Phase:** Phase 1 Complete (`TASK-004` & `TASK-004A` **Accepted**); Phase 2 **`TASK-005` Design Accepted & Frozen** (`ADR-019` **`Accepted — Design Only`**); **`TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, `TASK-006`, `TASK-007`, `TASK-008`, and `TASK-009` Accepted** (`TASK-009` **Implemented / Accepted — Flint `PASS WITH FINDINGS`**, **`72.5%`** combined audit/execution coverage with live PostgreSQL 16.6; `T-09-F-14` closed, `T-09-F-01`–`T-09-F-13` documented open); **`TASK-010` Simulation Coordinator and `TASK-013` UI remain not started**
> **Business/Agent Logic Implemented:** Domain core (`TASK-003`) + PostgreSQL foundation/migrations/seeder/repo (`TASK-004`/`TASK-004A`) + Market Engine (`TASK-005A`–`F`, `89.8%` coverage) + Portfolio Agent (`TASK-006`, `84.8%` coverage) + Risk Engine (`TASK-007`, `85.7%` coverage) + Independent Compliance Engine (`TASK-008`, `80.0%` coverage) + Atomic Execution & Immutable Audit Engine (`TASK-009`, `00003_execution_audit_tables.sql`, `src/pkg/config/config.go`, `src/pkg/audit/`, `src/pkg/execution/`, `tests/integration/execution_audit_postgres_test.go`; **`72.5%`** combined audit/execution coverage; standalone `audit` `26.7%`, `execution` `12.1%`, `config` `73.2%`). **`TASK-010` Simulation Coordinator and `TASK-013` UI remain not started.**

---

## 1. Completed / Implemented Tasks

| Task ID | Title | Status | Verified By | Date |
| :--- | :--- | :--- | :--- | :--- |
| `TASK-001` | Project Initialization, Master Documentation & Development Blueprint | Completed | File inspection of root governance docs, `docs/` blueprints, and preserved `VIT X Yubi Assignment .pdf` | 2026-12-03 |
| `TASK-002` | Repository Scaffolding, Build Configuration & Dependency Pinning | Implemented (`F-01`, `F-03`, `F-08` fixed in `TASK-004`; Docker daemon checks pending) | `go mod verify`, `make fmt`, `make vet`, `make build`, `make test`, `docker compose --env-file .env.example config` | 2026-12-03 |
| `TASK-003` | Financial Mathematics and Domain Types (+ Correction & Cleanup Passes) | **Accepted** | Independent DeepSeek re-review (`docs/reviews/TASK-003-REVIEW-2.md`) + `R-01`–`R-05` cleanup pass (`97.2%` domain coverage, WSL `-race` pass) | 2026-12-04 |
| `TASK-004` | PostgreSQL Schema, Migrations & 50-Client Generator | **Accepted** | Live PostgreSQL integration suite (all 5 tests PASS) + full repo checks (`go test -count=1 -cover ./...`, `go vet ./...`, `go build ./...`, `go mod verify`) + independent reviews (`docs/reviews/TASK-004-REVIEW.md`, `docs/reviews/TASK-004A-REVIEW.md`) | 2026-12-04 |
| `TASK-004A` | Resolve `TASK-004-REVIEW.md` Findings `M-01` & `M-02` | **Accepted** | `M-01` & `M-02` verified at code level (`docs/reviews/TASK-004A-REVIEW.md`: `PASS WITH FINDINGS`) + all 5 live PostgreSQL integration tests & full repo suite PASS | 2026-12-04 |
| `TASK-005A` | Deterministic PRNG Foundation (`src/pkg/market/doc.go`, `prng.go`, `prng_test.go`) | **Accepted** | Independent final regression review PASS after `T-05A-F-01`–`T-05A-F-04` cleanup (`98.0%` coverage, WSL `-race` PASS) | 2026-12-04 |
| `TASK-005B` | Discrete Irwin–Hall $K=12$ Sampler (`src/pkg/market/doc.go`, `prng.go`, `prng_test.go`) | **Accepted** | Independent Flint review `PASS WITH FINDINGS` (`T-05B-F-01` closed; zero Critical/High/Medium findings; `99.2%` coverage, WSL `-race` PASS) & project-owner acceptance | 2026-12-04 |
| `TASK-005C` | Synthetic Trading Calendar + Four-State Markov Regime Engine (`src/pkg/market/calendar.go`, `regime.go`) | **Accepted** | Independent Flint review `PASS WITH FINDINGS` (`T-05C-F-01` closed; zero Critical/High/Medium findings; `94.4%` coverage, WSL `-race` PASS) & project-owner acceptance | 2026-12-04 |
| `TASK-005D` | Market Factors and Asset Return Generation (`src/pkg/market/model.go`, `model_test.go`) | **Accepted** | Independent Flint review `PASS WITH FINDINGS` (`T-05D-F-01` closed; zero Critical/High/Medium findings; `90.6%` coverage, WSL `-race` PASS) & project-owner acceptance | 2026-12-04 |
| `TASK-005E` | Price Engine and Immutable Market Snapshots (`src/pkg/market/snapshot.go`, `snapshot_test.go`, `doc.go`) | **Implemented and Accepted** | Independent Flint review **`PASS WITH FINDINGS`** (`T-05E-F-01` Info documentation-record lag closed here; **`89.6%`** coverage; formatting, vet, market tests, WSL `-race`, full Go tests, build, `go mod verify` PASS) & project-owner acceptance | 2026-12-04 |
| `TASK-005F` | `Generator` Orchestration and `MarketAgent` (`src/pkg/market/generator.go`, `generator_test.go`, `agent.go`, `agent_test.go`, `doc.go`) | **Implemented and Accepted** | Independent Flint review **`PASS WITH FINDINGS`** (`T-05F-F-01` Low non-blocking shared-instance concurrency unsynchronized, independent instances race-tested; `T-05F-F-02` Info record lag closed here; **`89.8%`** coverage; `gofmt`, vet, market tests, WSL `-race`, full Go tests, build, `go mod verify` PASS) & project-owner acceptance | 2026-12-04 |
| `TASK-006` | Portfolio Agent & Rebalancing Engine (`src/pkg/portfolio/`: `doc.go`, `config.go`, `state.go`, `valuation.go`, `rebalance.go`, `agent.go`) | **Implemented and Accepted** | Independent Flint review **`PASS WITH FINDINGS`** (`T-06-F-01` Low non-blocking limitation documented, not fixed; `T-06-F-02` Info documentation lag closed here; **`84.8%`** portfolio coverage; `gofmt`, vet, portfolio tests, WSL `-race`, full Go tests, build, `go mod verify` PASS) & project-owner acceptance | 2026-12-04 |
| `TASK-007` | Risk Engine (`src/pkg/risk/`: `doc.go`, `types.go`, `metrics.go`, `agent.go`, `risk_test.go`, `regression_test.go`) | **Implemented / Accepted — Flint `PASS WITH FINDINGS`** | Independent Flint review **`PASS WITH FINDINGS`** (`T-07-F-01` Info non-blocking documentation lag closed here; zero blocking findings; **`85.7%`** risk coverage; `gofmt`, `go vet`, risk tests, WSL `-race`, full Go tests, `go build`, `go mod verify` PASS; live DB tests skipped with `PULSE_TEST_DATABASE_URL` unset) & project-owner acceptance | 2026-12-05 |
| `TASK-008` | Independent Compliance Engine (`src/pkg/compliance/`: `doc.go`, `policy.go`, `types.go`, `engine.go`, `engine_test.go`, `regression_test.go`) | **Implemented / Accepted — Flint `PASS WITH FINDINGS`** | Independent Flint review **`PASS WITH FINDINGS`** (`T-08-F-01` Medium non-blocking partial RiskAssessment cross-validation limitation accepted; `T-08-F-02` Low comment corrected; `T-08-F-03`/`F-04`/`F-06` documented; `T-08-F-05` Info closed; **`80.0%`** compliance coverage; full Go tests, `go vet`, build, `go mod verify`, WSL `-race` PASS; live DB tests skipped with `PULSE_TEST_DATABASE_URL` unset) & project-owner acceptance | 2026-12-05 |
| `TASK-009` | Atomic Execution Engine & Immutable Audit Engine (`00003_execution_audit_tables.sql`, `config.go`, `src/pkg/audit/`, `src/pkg/execution/`, `execution_audit_postgres_test.go`) | **Implemented / Accepted — Flint `PASS WITH FINDINGS`** | Live PostgreSQL 16.6 (`11/11` integration tests PASS with `PULSE_TEST_DATABASE_URL` set) + full Go tests, `go vet`, `go build`, `go mod verify`, WSL `-race` (`audit`, `execution`, `config`, and all `11` live DB integration tests) PASS; **`72.5%`** combined audit/execution coverage (`audit` `26.7%`, `execution` `12.1%`, `config` `73.2%`); Flint **`PASS WITH FINDINGS`** (`T-09-F-14` Info closed; `T-09-F-01`–`F-13` documented open, zero Critical/High) & owner acceptance | 2026-12-05 |

---

## 2. In-Progress Tasks

- *None.* **`TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, `TASK-006`, `TASK-007`, `TASK-008`, and `TASK-009` are accepted**; `ADR-019` remains **`Accepted — Design Only`** (not full implementation acceptance). **`TASK-010` Simulation Coordinator and `TASK-013` UI remain not started.**

---

## 3. Pending Tasks

| Task ID | Title | Priority | Dependencies |
| :--- | :--- | :--- | :--- |
| `TASK-010` | 50-Client, 24-Month Multi-Agent Simulation Coordinator | P0 | `TASK-005`..`TASK-009` |
| `TASK-011` | Invariant, Concurrency & Adversarial Test Suite | P0 | `TASK-010` |
| `TASK-012` | Quantitative Benchmarks & 10x Scalability Profiling | P0 | `TASK-010` |
| `TASK-013` | React + TypeScript Monitoring & Audit Dashboard | P1 | `TASK-010` |
| `TASK-014` | One-Command Execution, `README.md`, `SUBMISSION.md` & Commit Freeze | P0 | `TASK-011`, `TASK-012` |

---

## 4. Blocked Tasks

- *None.*

---

## 5. Implemented vs. Verified Functionality

### Verified Against Live PostgreSQL & Full Repository Suite (2026-12-04)
- **Live PostgreSQL Integration Suite (`tests/integration/storage_postgres_test.go`):**
  - `TestPostgresMigrationsAndIdempotency` — **PASS**
  - `TestPostgresIdempotent50ClientSeeding` — **PASS**
  - `TestPostgresConstraintsForeignKeysAndPrecision` — **PASS** (including `M-01` half-even round-trips & `M-02` `chk_assets_registered_universe` rejection)
  - `TestPostgresSameClientConcurrentLockingAndDifferentClientParallelism` — **PASS**
  - `TestPostgresRollbackAndContextCancellation` — **PASS**
- **Full Repository Checks:** `go test -count=1 -cover ./...` (**PASS**), `go vet ./...` (**PASS**), `go build ./...` (**PASS**), `go mod verify` (**PASS**).
- **Independent Reviews:** `docs/reviews/TASK-004-REVIEW.md` (`PASS WITH FINDINGS`) and `docs/reviews/TASK-004A-REVIEW.md` (`PASS WITH FINDINGS`; confirmed `M-01` and `M-02` resolved at code level with regression unit tests).
- **Go Module & Pinned Dependencies:** `go.mod` (`go 1.24.5`, `pgx/v5 v5.7.5`, `shopspring/decimal v1.6.0`, `pressly/goose/v3 v3.25.0`) and `go.sum` verified via `go mod verify`.
- **Financial Domain Core (`src/pkg/domain` — `97.2%` coverage & `tests/unit`):** Accepted (`TASK-003`).
- **Deterministic 50-Client Generator (`src/pkg/storage/seed` — `93.9%` coverage):** Verified 50 distinct clients, 8 registered assets, exact `1.000000` target weights, restricted-asset consistency, cash/position separation, and deterministic repeatability across runs.
- **Migration SQL Structure & Nil Guards (`src/pkg/storage/postgres/migrate_test.go`):** Verified embedded `00001_initial_schema.sql` and `00002_enforce_registered_assets.sql` (`chk_assets_registered_universe` over all 8 registered assets) use `NUMERIC` (zero `FLOAT`/`REAL`), include `-- +goose Up`/`Down`, enforce `asset_id <> 'CASH_INR'`, and reject nil pools.
- **Half-Even Persistence & Universe Enforcement (`src/pkg/storage/postgres/portfolio_repo_test.go`):** Verified `preparePositionWrite`, `prepareMarketPriceWrite`, `parseRoundedDecimal`, `parseMoney`, and `ValidateSeedDataset` apply `domain.RoundQuantity`/`domain.RoundPrice`/`domain.RoundMoney` half-even ties (`0.0000005`->`0.000000`, `1.23445`->`1.2344`) and reject unregistered or tampered assets.
- **`F-01` / `F-03` / `F-08` Readiness & Config Fixes:** Verified `/readyz` returns `503` (`"database unavailable"`) when DB is configured but unreachable while `/healthz` returns `200`; verified `PULSE_DB_MAX_CONNS` `int32` overflow rejection and `PULSE_AUTO_MIGRATE`/`PULSE_AUTO_SEED` validation.
- **Compose Syntax:** `docker compose --env-file .env.example config` parsed cleanly with `PULSE_AUTO_MIGRATE` and `PULSE_AUTO_SEED`.

### Approved & Frozen Design Artifacts + `TASK-005A`–`TASK-008` Status
- **`TASK-005` design:** **Accepted, Revision 9** (`docs/design/TASK-005-DESIGN.md` frozen; `DECISIONS.md` `ADR-019` remains **`Accepted — Design Only`** — design acceptance only, NOT full `TASK-005` implementation acceptance; preserved Revision 7–9 review history in `docs/reviews/TASK-005-REVIEW.md` and `docs/reviews/TASK-005-REVIEW-2.md`).
- **`TASK-005A` through `TASK-005E` (`src/pkg/market/`):** **Accepted** (`TASK-005A` `98.0%`, `TASK-005B` `99.2%`, `TASK-005C` `94.4%`, `TASK-005D` `90.6%`, `TASK-005E` `89.6%`; `T-05A-F-01`–`T-05E-F-01` closed).
- **`TASK-005F` `Generator` orchestration and `MarketAgent` (`src/pkg/market/generator.go`, `generator_test.go`, `agent.go`, `agent_test.go`, `doc.go`; zero new dependencies):** **Implemented and Accepted** by project owner.
  - **Independent verification:** Market package statement coverage **`89.8%`** (`pulse/src/pkg/market`); formatting (`gofmt`), `go vet ./...`, market tests (`go test -count=1 -v -cover ./src/pkg/market/...`), **WSL race test** (`go test -race -count=1 ./src/pkg/market/...`), full Go tests (`go test -count=1 ./...`), `go build ./...`, and `go mod verify` passed (preserving that 5 live PostgreSQL integration tests in `tests/integration/storage_postgres_test.go` requiring `PULSE_TEST_DATABASE_URL` were skipped when unset, and native Windows host `-race` fails on 32-bit MinGW `gcc`/`cc1.exe` while WSL `-race` passed).
  - **Independent Flint review (`TASK-005F`):** Verdict **`PASS WITH FINDINGS`**, accepted by project owner, with two non-blocking findings resolved/recorded here:
    - **`T-05F-F-01` (Low, non-blocking):** A single shared `Generator` or `MarketAgent` instance is **not** safe for concurrent access (no synchronization exists). Independent instances are race-tested under WSL `-race`; the frozen design does not require same-instance concurrency.
    - **`T-05F-F-02` (Info, non-blocking):** Project-record lag — remediated by this documentation update.
- **`TASK-006` Portfolio Agent & Rebalancing Engine (`src/pkg/portfolio/`: `doc.go`, `config.go`, `state.go`, `valuation.go`, `rebalance.go`, `agent.go` + `_test.go` suites; zero new dependencies):** **Implemented and Accepted** by project owner.
  - **Independent verification:** Portfolio package statement coverage **`84.8%`** (`pulse/src/pkg/portfolio`); `gofmt`, `go vet ./...`, portfolio tests, **WSL race test** (`go test -race -count=1 ./src/pkg/portfolio/...`), full Go tests (`go test -count=1 ./...`), `go build ./...`, and `go mod verify` passed (preserving that live PostgreSQL integration tests in `tests/integration/storage_postgres_test.go` were skipped because `PULSE_TEST_DATABASE_URL` was unset, and native Windows host `-race` fails on 32-bit MinGW `gcc`/`cc1.exe` while WSL `-race` passed).
  - **Independent Flint review (`TASK-006`):** Verdict **`PASS WITH FINDINGS`**, accepted by project owner:
    - **`T-06-F-01` (Low, non-blocking — Documented Limitation, Not Fixed):** `ProjectPortfolioAfterProposals` trusts supplied `Cost.GrossNotional` and `Cost.Fee` instead of independently re-deriving and validating them. Actual `EvaluateRebalance` proposals are consistent; recorded as a defensive robustness limitation for future consideration.
    - **`T-06-F-02` (Info, non-blocking):** Documentation lag — remediated by this documentation update.
- **`TASK-007` Risk Engine (`src/pkg/risk/`: `doc.go`, `types.go`, `metrics.go`, `agent.go`, `risk_test.go`, `regression_test.go`; zero new dependencies):** **Implemented / Accepted — Flint `PASS WITH FINDINGS`**.
  - **Independent verification:** Risk package statement coverage **`85.7%`** (`pulse/src/pkg/risk`); `gofmt`, `go vet ./...`, risk tests, **WSL race test** (`go test -race -count=1 ./src/pkg/risk/...`), full Go tests (`go test -count=1 ./...`), `go build ./...`, and `go mod verify` passed (preserving that live PostgreSQL integration tests in `tests/integration/storage_postgres_test.go` were skipped because `PULSE_TEST_DATABASE_URL` was unset, and native Windows host `-race` fails on 32-bit MinGW `gcc`/`cc1.exe` while WSL `-race` passed).
  - **Independent Flint review (`TASK-007`):** Verdict **`PASS WITH FINDINGS`**, accepted by project owner with zero blocking findings:
    - **`T-07-F-01` (Info, non-blocking):** Documentation lag — remediated by this documentation update (`REQUIREMENTS.md` `FR-06` also updated from `Planned` to `Implemented`).
- **`TASK-008` Independent Compliance Engine (`src/pkg/compliance/`: `doc.go`, `policy.go`, `types.go`, `engine.go`, `engine_test.go`, `regression_test.go`; zero new dependencies):** **Implemented / Accepted — Flint `PASS WITH FINDINGS`**.
  - **Independent verification:** Compliance package coverage **`80.0%`** (`pulse/src/pkg/compliance`); full Go tests (`go test -count=1 ./...`), `go vet ./...`, `go build ./...`, `go mod verify`, and **WSL race test** (`go test -race -count=1 ./src/pkg/compliance/...`) passed (preserving that live PostgreSQL integration tests in `tests/integration/storage_postgres_test.go` were skipped because `PULSE_TEST_DATABASE_URL` was unset, and native Windows `-race` fails on 32-bit MinGW `gcc`/`cc1.exe` while WSL `-race` passed).
  - **Independent Flint review (`TASK-008`):** Verdict **`PASS WITH FINDINGS`**, accepted by project owner with zero blocking findings:
    - **`T-08-F-01` (Medium, non-blocking — Accepted Limitation, Not Changed):** Partial `RiskAssessment` cross-validation (verifies identity/tick/version, `FeeCost`, pre/post `NAV`, post `CashWeight`, and post `AssetWeights`, without independent recomputation of volatility/drawdown metrics).
    - **`T-08-F-02` (Low, non-blocking — Remediated):** Inaccurate `EvaluateBatch` comment claiming an `AccountVersion+1` projection corrected in `src/pkg/compliance/engine.go` with zero runtime change.
    - **`T-08-F-03` (Low):** Mixed-batch projection mismatches can fail closed with `RuleRiskAssessmentMismatch`.
    - **`T-08-F-04`:** Regression verified 50 clients × **46 ticks** (`0..45`), **not** the full 504-tick horizon.
    - **`T-08-F-05` (Info):** Documentation lag remediated by this update (`REQUIREMENTS.md` `FR-02` and `FR-07` updated to `Implemented`).
    - **`T-08-F-06`:** Deterministic engine key (`NewDeterministicEngine`) is not a production secret; production must use a securely managed strong key (`NewEngine`). Replay protection relies on state/policy/tick binding; execution-layer idempotency remains `TASK-009`.
- **`TASK-009` Atomic Execution Engine & Immutable Audit Engine (`src/pkg/storage/migrations/00003_execution_audit_tables.sql`, `src/pkg/config/config.go`, `src/pkg/audit/`, `src/pkg/execution/`, `tests/integration/execution_audit_postgres_test.go`; zero new deps) — Implemented / Accepted — Flint `PASS WITH FINDINGS`:**
  - **Live PostgreSQL 16.6 (`postgres:16.6-alpine3.21`) Verification (with `PULSE_TEST_DATABASE_URL` set):** All **11** integration tests in `tests/integration/...` (`6` new `execution_audit_postgres_test.go` tests + `5` `storage_postgres_test.go` tests) passed with zero skips, alongside `gofmt -l`, `go vet ./...`, `go build ./...`, `go mod verify` (`all modules verified`), `go test -count=1 ./...`, and **WSL `-race`** (`audit`, `execution`, `config`, and all `11` live PostgreSQL integration tests in `tests/integration`). *(Note: PostgreSQL integration tests skip when `PULSE_TEST_DATABASE_URL` is unset — only runs with it set exercise live PostgreSQL; native Windows `-race` fails on 32-bit `gcc`/`cc1.exe`, while WSL `-race` passed.)*
  - **Coverage:** Combined statement coverage across `src/pkg/audit` + `src/pkg/execution` (with live PostgreSQL integration tests) = **`72.5%`**; standalone package unit coverage: `audit` **`26.7%`**, `execution` **`12.1%`**, `config` **`73.2%`**.
  - **Independent Flint Review (`PASS WITH FINDINGS` — Zero Critical/High Findings, Owner Accepted):**
    - `T-09-F-01` (Medium, open — Not Fixed): `PULSE_COMPLIANCE_HMAC_KEY` validated in `config` (`>= 16` bytes; required in `production`) but not yet wired into production engine construction; secure key wiring is required before deployment (never use `NewDeterministicEngine` as a production secret).
    - `T-09-F-02` (Medium, open — Not Fixed): Rejected compliance decisions & violated rules are not persisted as `COMPLIANCE_DECISION(REJECTED)` events by the execution path (`Execution` logs `EXECUTION_FAILURE`; caller/coordinator `TASK-010` owns persisting compliance rejections).
    - `T-09-F-03` (Medium, open — Not Fixed): `ReconcileClientLedger` replays same-version batch legs ordered by `(account_version_before, executed_at, execution_id)` rather than `audit_events.event_seq` or an explicit leg index, which can diverge from actual intra-batch settlement order.
    - `T-09-F-04` (Low, open): SQL schema CHECK/FK constraints on `executions` do not independently enforce `compliance_decisions.verdict = 'APPROVED'` or cross-column equality.
    - `T-09-F-05` (Low, open): `parseRoundedDecimal` uses `Round` rather than `RoundBank` (DB `NUMERIC` inputs are already scaled on write, though the helper diverges from half-even convention).
    - `T-09-F-06` (Low, open): Optional `RiskAssessment` persistence is not independently re-validated by execution.
    - `T-09-F-07` (Low, open): Later batch legs in `ExecuteApprovedBatch` are verified incrementally after preceding legs modify in-TX state (atomic rollback preserves consistency).
    - `T-09-F-08`–`T-09-F-13` (Info, open): Global `audit_chain_head FOR UPDATE` lock-order DAG & serial throughput boundary (`T-09-F-08`); trigger immutability vs. superuser/DDL boundary (`T-09-F-09`); non-deterministic `crypto/rand` default event/execution IDs when caller IDs omitted (`T-09-F-10`); `VerifyAuditCompleteness` checks stage parity rather than hashes (`T-09-F-11`); `00003` `-- +goose Down` not runtime-tested in live integration suite (`T-09-F-12`); post-commit crash recovery via idempotent retry & `WithoutCancel` cleanup boundaries (`T-09-F-13`).
    - `T-09-F-14` (Info, remediated here): Documentation-record lag closed by this update (`FR-08` & `FR-09` updated consistently in `REQUIREMENTS.md`).
- **`TASK-010` onward and downstream components:** **`TASK-010` Simulation Coordinator and `TASK-013` UI remain not started.** Not production-ready (`T-09-F-01` production key wiring & coordinator orchestration pending).

### Pending Future Verification
- **`Dockerfile` image build & full-stack `docker compose up` runtime verification (`TASK-014`):** Multi-stage app container build and end-to-end Compose launch deferred to packaging (`TASK-014`).

---

## 6. Deferred & Documented Review Findings (`L-01`–`L-04`, `T-05F-F-01`, `T-06-F-01`, `T-08-F-01`/`F-03`/`F-04`/`F-06`, `T-09-F-01`–`F-13`) & Environment Notes

### Documented Non-Blocking Open Limitations (`TASK-009`, `T-09-F-01`–`T-09-F-13`) *(NOT Fixed)*
- **`T-09-F-01` (Medium, open):** `PULSE_COMPLIANCE_HMAC_KEY` is validated in `config`, not yet wired into production `compliance.Engine` construction (production wiring required prior to deployment; never use `NewDeterministicEngine` as a production secret).
- **`T-09-F-02` (Medium, open):** Rejected compliance decisions and violated rules are not persisted as `COMPLIANCE_DECISION(REJECTED)` events by `execution.Engine`; coordinator (`TASK-010`) owns compliance rejection persistence.
- **`T-09-F-03` (Medium, open):** `ReconcileClientLedger` orders by `(account_version_before, executed_at, execution_id)` rather than `audit_events.event_seq` / explicit leg index, which can replay same-version batch legs out of settlement order.
- **`T-09-F-04`–`T-09-F-07` (Low, open):** SQL constraints on `executions` do not independently enforce `verdict = 'APPROVED'` or cross-column equality (`T-09-F-04`); `parseRoundedDecimal` uses `Round` rather than `RoundBank` (`T-09-F-05`); optional `RiskAssessment` persistence is not re-validated by execution (`T-09-F-06`); `ExecuteApprovedBatch` verifies later legs incrementally inside TX with atomic rollback preserving consistency (`T-09-F-07`).
- **`T-09-F-08`–`T-09-F-13` (Info, open):** Global `audit_chain_head FOR UPDATE` lock DAG & serial throughput (`T-09-F-08`); trigger immutability vs. superuser/DDL boundary (`T-09-F-09`); `crypto/rand` default event/execution IDs when omitted (`T-09-F-10`); `VerifyAuditCompleteness` stage parity vs. `VerifyChainIntegrity` hash verification (`T-09-F-11`); `00003` `-- +goose Down` inspected statically without runtime `Up->Down->Up` integration run (`T-09-F-12`); post-commit retry & `WithoutCancel` cleanup boundaries (`T-09-F-13`). (`T-09-F-14` Info documentation lag closed.)

### Documented Non-Blocking Limitations (`TASK-008`, `T-08-F-01`, `T-08-F-03`, `T-08-F-04`, `T-08-F-06`)
- **`T-08-F-01` (Medium, non-blocking — Accepted Limitation, Not Changed):** Compliance cross-validates `RiskAssessment` identity/tick/version, `FeeCost`, pre/post `NAV`, and post weights rather than fully recomputing volatility/drawdown metrics; accepted hardening limitation for future consideration.
- **`T-08-F-03` (Low):** Mixed-batch projection mismatches in `EvaluateBatch` can fail closed with `RuleRiskAssessmentMismatch`.
- **`T-08-F-04`:** `TestRegression50SeededClientsPipelineReplayAndRace` exercised 50 clients × **46 ticks**, **not** the full 504-tick horizon.
- **`T-08-F-06`:** `NewDeterministicEngine` derives a deterministic HMAC key intended only for tests/replay, not production secrets; production must inject a securely managed strong key via `NewEngine`. Replay protection relies on state/policy/tick binding; execution-layer idempotency enforcement remains `TASK-009`.

### Documented Non-Blocking Defensive Limitation (`TASK-006`, `T-06-F-01`) *(NOT Fixed)*
- **`T-06-F-01` (Low, non-blocking — Cost validation in `ProjectPortfolioAfterProposals`):** `ProjectPortfolioAfterProposals` trusts caller-supplied `Cost.GrossNotional` and `Cost.Fee` instead of independently re-deriving and validating them against `Quantity`, `ReferencePrice`, and fee schedule parameters. Actual `EvaluateRebalance` proposals are consistent; recorded here as a defensive robustness limitation for future consideration.

### Documented Non-Blocking Concurrency Scope (`TASK-005F`, `T-05F-F-01`) *(NOT Synchronized)*
- **`T-05F-F-01` (Low, non-blocking — Shared-instance concurrency on `Generator` / `MarketAgent`):** A single shared `Generator` or `MarketAgent` instance is **not** safe for concurrent access (no internal mutex/locking exists). Independent instances are race-tested under WSL `-race`, and the frozen `TASK-005` design does not require same-instance concurrency; callers must not assume shared-instance thread safety.

### Deferred Findings from `TASK-004` / `TASK-004A` Independent Reviews *(NOT Fixed)*
- **`L-01` (Low — Missing FK-supporting index on `client_restricted_assets.asset_id`):** Deferred. `assets` holds 8 fixed instruments that are never deleted at runtime (`ON DELETE RESTRICT`); query workload profiling in `TASK-010`/`TASK-012` will confirm if an index is needed later.
- **`L-02` (Low — Seeder `pTag.RowsAffected() > 0` guard vs. target backfill comment in `seed.go`):** Deferred. Newly seeded accounts insert all target weights inside the same transaction, and intentionally skipping existing portfolios guarantees live target weights are never unexpectedly altered (`ON CONFLICT DO NOTHING` also guards inserts).
- **`L-03` (Low — Deferred `tx.Rollback(ctx)` uses request context in `portfolio_repo.go` & `seed.go`):** Deferred. Behavior is verified data-safe (`pgx/v5` closes the connection on failed/canceled rollback so PostgreSQL aborts the uncommitted transaction), and rollback context hardening (`context.WithoutCancel`) is slated for execution-engine cleanup (`TASK-009`).
- **`L-04` (Low — No test files inside `src/pkg/storage/migrations` and `15.1%` offline statement coverage in `src/pkg/storage/postgres`):** Deferred. Both migrations (`00001`, `00002`) and full repository precision/locking paths are runtime-verified by the 5 passing live PostgreSQL integration tests in `tests/integration/storage_postgres_test.go`.

### Environment Notes
1. **Host `-race` Toolchain Mismatch:** Windows host `gcc` targets 32-bit `mingw32`. Use WSL Ubuntu (`go test -race -count=1 ./...`) for race detection.
2. **No Git Commits Yet:** Working tree has no commits yet (`TASK-014` requires frozen commit SHA prior to deadline).
3. **Pending Submission Docs:** `README.md` and `SUBMISSION.md` are pending (`TASK-014`).
