# PULSE — Independent TASK-004 Code and Database Review

> **Reviewer:** Independent QA / verification agent
> **Date:** 2026-12-04
> **Task reviewed:** `TASK-004` — PostgreSQL Schema, Migrations & 50-Client Generator
> **Repository root:** `D:\pulse`
> **Original task context:** `ROADMAP.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, `DECISIONS.md`, `docs/DATABASE_DESIGN.md`, `ADR-015`–`ADR-018`
> **Prior task:** `TASK-003` (accepted via `docs/reviews/TASK-003-REVIEW-2.md`)
> **Verdict:** **PASS WITH FINDINGS (conditional acceptance — NOT ACCEPTED)**

---

## 1. Verdict & Summary

`TASK-004` implemented the Phase 1 PostgreSQL foundation: embedded goose migration, idempotent transactional seeder, `SELECT ... FOR UPDATE` repository, deterministic 50-client generator, and the `TASK-002` readiness/config fixes (`F-01`, `F-03`, `F-08`).

**Independent finding: NO new Critical or High severity code defect was confirmed by static review.** The schema structure, constraint wiring, precision type mapping, migration lifecycle logic, locking pattern, and readiness semantics all match their documented contracts, and all runnable verification commands pass.

**However, two Medium severity findings were independently confirmed, and live PostgreSQL runtime verification is still outstanding.**

### Finding status at a glance

| ID | Area | Severity | Independent status |
| :--- | :--- | :--- | :--- |
| `B-01` | Live PostgreSQL runtime verification | High (acceptance blocker) | **BLOCKED** — all 5 integration tests skipped (Docker/PostgreSQL unavailable) |
| `M-01` | NUMERIC write-path rounding policy | Medium | **CONFIRMED** — repository writes positions/prices via half-away-from-zero instead of documented half-even |
| `M-02` | Registered asset-universe enforcement | Medium | **CONFIRMED** — seeder/DB write path does not enforce `DefaultUniverse` membership |
| `L-01` | Missing FK-supporting index | Low | Open |
| `L-02` | Seeder target-insert guard vs. comment | Low | Open |
| `L-03` | Deferred rollback context handling | Low | Open (behavior safe) |
| `L-04` | Missing runtime/test coverage for migration & precision paths | Low | Open |

**Conditional verdict:** The implementation **passes the static review with findings** but is **NOT ACCEPTED** until `M-01` and `M-02` are corrected and the PostgreSQL integration suite is executed against a live database.

### TASK-002 findings (`F-01`, `F-03`, `F-08`) — independently verified as resolved

- `F-01` (`/readyz` 503 when DB configured but unreachable): implemented in `src/cmd/pulse/main.go:36-50`, `src/pkg/server/server.go:97-124`; regression tests `src/cmd/pulse/main_test.go:36-56` and `src/pkg/server/server_test.go:53-89` pass.
- `F-03` (`PULSE_DB_MAX_CONNS` int32 overflow): `src/pkg/config/config.go:88-95` validates `[1, math.MaxInt32]`.
- `F-08` (error masking): `/readyz` returns `"database unavailable"` with detail only (no driver error), logs server-side (src/pkg/server/server.go:111-117).

---

## 2. Scope & Method

The review independently read and inspected:

- `PROJECT_CONTEXT.md`, `ROADMAP.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`, `DECISIONS.md`, `docs/DATABASE_DESIGN.md`, `ADR-015`–`ADR-018`.
- `src/pkg/storage/migrations/00001_initial_schema.sql`, `src/pkg/storage/migrations/embed.go`.
- `src/pkg/storage/postgres/migrate.go`, `seed.go`, `portfolio_repo.go`, `migrate_test.go`.
- `src/pkg/storage/seed/generator.go`, `generator_test.go`.
- `src/pkg/domain/rounding.go`, `assets.go`, `portfolio.go`, `client.go`, `money.go`, `math.go`.
- `src/pkg/config/config.go`, `src/pkg/server/server.go`, `src/pkg/platform/db/db.go`, `src/cmd/pulse/main.go`.
- `tests/integration/storage_postgres_test.go`, `tests/smoke/*`, `tests/unit/*`.
- `go.mod`, `go.sum` (`goose/v3 v3.25.0`, `pgx/v5 v5.7.5`, `shopspring/decimal v1.6.0`, `go 1.24.5`).

Method: direct source read, independent decimal probes (temporary Go program, removed afterward), cross-reference of docs vs. code, and execution of the supported verification commands.

No production code, tests, or existing documentation were modified. No issue was fixed silently; all findings above are open.

---

## 3. Finding-by-Finding Verification

### 3.1 Schema Review — PASS (with two Medium confirmations below)

The seven-table DDL (`src/pkg/storage/migrations/00001_initial_schema.sql`) contains all required tables with correct shapes:

| Table | Lines | Notes |
| :--- | :--- | :--- |
| `clients` | 4–18 | PK `client_id`; CHECKs for objective, risk profile, `base_currency='INR'`, `horizon_ticks > 0`; limit CHECKs (`max_equity_weight`, `min_cash_weight`, `max_single_asset_weight`, `max_drawdown_limit`, `max_annual_volatility`). |
| `assets` | 20–32 | PK `asset_id`; category/currency/risk-tier CHECKs; `CASH_INR` consistency CHECK; **no fixed-universe ID list (finding `M-02`)**. |
| `client_restricted_assets` | 34–41 | Composite PK `(client_id, asset_id)`; FKs `ON DELETE RESTRICT`; `CHECK (asset_id <> 'CASH_INR')`. |
| `portfolios` | 43–51 | PK `portfolio_id`; **UNIQUE** `client_id` + FK `ON DELETE RESTRICT`; `cash_balance NUMERIC(20,2) >= 0`; `account_version BIGINT >= 0`. |
| `positions` | 53–60 | Composite PK; FKs `ON DELETE RESTRICT`; `quantity NUMERIC(24,6) >= 0`; `CHECK (asset_id <> 'CASH_INR')`; index `idx_positions_asset_id` (line 62). |
| `target_allocations` | 64–73 | Composite PK; FKs; `target_weight NUMERIC(7,6) IN [0,1]`; index `idx_target_allocations_asset_id` (line 73). |
| `market_prices` | 75–84 | PK `(asset_id, tick)`; `tick >= 0`; `currency='INR'`; `price NUMERIC(20,4) > 0`; index `idx_market_prices_tick` (line 84). |

Cash/position separation: enforced by design — cash lives only on `portfolios.cash_balance` (`00001...:47`) and positions cannot reference `CASH_INR` (`00001...:59`). The deterministic generator seeds initial portfolios with cash only and empty positions (`src/pkg/storage/seed/generator.go:319-325`).

Precision mapping confirmed correct:

| Go contract | Scale | SQL type | Status |
| :--- | :--- | :--- | :--- |
| `Money` | 2 | `NUMERIC(20,2)` (`00001:47`) | OK |
| `Position.Quantity` | 6 | `NUMERIC(24,6)` (`00001:56`) | OK |
| `AllocationWeights` | 6 | `NUMERIC(7,6)` (`00001:67`) | OK |
| `RiskMetrics` | 8 | `NUMERIC(9,8)` (`00001:14`, `00001:15`) | OK |
| `MarketPrice.Price` | 4 | `NUMERIC(20,4)` (`00001:79`) | OK |

All use `NUMERIC` (never `FLOAT`/`REAL`) — verified by token test `src/pkg/storage/postgres/migrate_test.go:51-54`.

**Confirmed Medium — `M-01`: Write-path rounding deviates from the documented half-even policy.**
- `src/pkg/domain/rounding.go:17-23` documents: all rounding uses `RoundHalfToEven (Banker's Rounding via RoundBank)`; scales at lines 24-37; helpers at 52-85.
- `src/pkg/storage/postgres/portfolio_repo.go:90-104` applies `domain.RoundMoney` (half-even) for cash and then `StringFixed(2)` — conformant for cash because the value is already at 2dp.
- `src/pkg/storage/postgres/portfolio_repo.go:181` writes positions with `pos.Quantity.StringFixed(domain.ScaleQuantity)` — **no `RoundQuantity`**, so shopspring's `StringFixed` → `Round` (half **away from zero**) is used.
- `src/pkg/storage/postgres/portfolio_repo.go:235` writes prices with `mp.Price.Amount.StringFixed(domain.ScalePrice)` — **no `RoundPrice`**, same half-away-from-zero behavior.
- Independent probe (temporary Go program, since removed): quantity `0.0000005` @6dp → `StringFixed(6) = "0.000001"`, `RoundBank(6) = "0.000000"`; price `1.23445` @4dp → `StringFixed(4) = "1.2345"`, `RoundBank(4) = "1.2344"`; quantity `0.1234565` @6dp → `StringFixed = "0.123457"`, `RoundBank = "0.123456".` Sub-scale values are therefore **silently rounded** with the wrong tie-breaking mode instead of the documented half-even rule.

**Impact:** Positions and market prices persisted by `UpdateCashWithLock`-adjacent write paths use half-away-from-zero rounding; the domain contract and `docs/DATABASE_DESIGN.md:10` require half-to-even. Potential drift between persisted quantities/prices and subsequent domain computations that use `RoundQuantity`/`RoundPrice`.

**Recommendation:** Use `domain.RoundQuantity(pos.Quantity)` / `domain.RoundPrice(mp.Price.Amount)` before formatting for persistence; add half-even tie regression tests (the existing precision integration tests only used exact-scale values).

### 3.2 Migration Review — PASS

- Exact pinning: `go.mod` lines 6-8 — `github.com/pressly/goose/v3 v3.25.0`, `github.com/jackc/pgx/v5 v5.7.5`, `github.com/shopspring/decimal v1.6.0`, `go 1.24.5`.
- Embedded discovery: `src/pkg/storage/migrations/embed.go:7` (`//go:embed *.sql`); migrator uses `goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), migrations.Files)` (`src/pkg/storage/postgres/migrate.go:29`).
- Lifecycle: `OpenDBFromPool` sets `SetMaxIdleConns(0)` and does **not** close the pool (verified against `pgx/v5 v5.7.5` source, `stdlib/sql.go:217-226`); `Migrator.Close` closes only the `database/sql` wrapper.
- Version tracking & transactions: goose provider wraps migration in a transaction (`goose/migration.go:322-340`); migration file is marked `-- +goose StatementBegin/End` with no `NO TRANSACTION`, so each migration is transactional; PostgreSQL DDL is transactional, so failure rolls back cleanly.
- Repeated runs: `Up` is a no-op when no pending migrations (`goose/provider.go:235-244`); safe.
- No destructive reset: `Up` never calls `Down`; only pending up-migrations applied.
- Error handling: wrapped with context (`migrate.go:53-57, 65-69`).

### 3.3 Generator and Seeder Review — PASS with Low findings

- Exactly 50 distinct clients (`CLIENT-001`..`CLIENT-050`) with distinct portfolios; all eight assets from `domain.DefaultUniverse()`; all four objectives (`PRESERVATION`, `INCOME`, `BALANCED`, `GROWTH`); all five risk profiles; deterministic `DefaultSeed = 20261204` (`src/pkg/storage/seed/generator.go:12-17, 52-56, 61-80`).
- Independent probe of the full dataset: seed `20261204`, 8 assets, 50 clients, deterministic across runs; all target sums equal to `1` exactly; equity cap, single-asset cap, cash floor, risk-tier restrictions all valid; no cash positions; cash range `1,050,000.00..10,000,000.00`.
- Idempotency: single transaction, `ON CONFLICT DO NOTHING` for assets/clients/restrictions/portfolios/allocations (`src/pkg/storage/postgres/seed.go:34-145`); only fresh portfolios get target allocations; commit at end.
- Confirmed Low — `L-02`: `seed.go:124-125` comment says inserts happen "if this portfolio was freshly created **(or missing targets)**", but the guard at `seed.go:126` (`pTag.RowsAffected() > 0`) means pre-existing portfolios never receive missing target rows — although `ON CONFLICT DO NOTHING` would have made the guard redundant.

### 3.4 Concurrency Review — PASS (code level), runtime unverified

`src/pkg/storage/postgres/portfolio_repo.go:56-130`:

1. `BEGIN` with `pgx.ReadCommitted` (`portfolio_repo.go:68`).
2. `SELECT ... WHERE client_id = $1 FOR UPDATE` inside that transaction (`portfolio_repo.go:76-79`, `lockPortfolioRow` at `316-347`).
3. `ctx.Err()` checked after lock acquisition (`81-83`).
4. Callback computes signed delta; `nextCash := domain.RoundMoney(...)` (`90`), non-negative check (`91-93`).
5. `UPDATE ... SET cash_balance = $1, account_version = account_version + 1 ... RETURNING ...` (`97-114`), cash written via `StringFixed(2)` (`104`) — conformant for cash.
6. `COMMIT` with deferred rollback (`72-74`, `126-128`).

This matches `ADR-015`: lock by `portfolios.client_id` (UNIQUE, so exactly one row), lock held until commit/rollback, same-client serialization, different-client independence.

Confirmed Low — `L-03`: deferred `tx.Rollback(ctx)` uses the request context; per `pgx/v5 v5.7.5` (`tx.go:205-222`, `pool.go:703-705`) context cancellation does not auto-roll-back a transaction, and a canceled-context rollback attempt fails before issuing `ROLLBACK`, after which pgx tears down the connection (server-side abort). Behavior is data-safe, but an uncanceled rollback context would be more robust.

**Not runtime-verified:** the live locking suite (`tests/integration/storage_postgres_test.go:275-365`) was skipped, so PostgreSQL row-locking semantics are not yet independently executed.

### 3.5 Readiness and Configuration — PASS

- `/healthz` (liveness, always 200 while serving) vs `/readyz` (readiness, DB-gated): `src/pkg/server/server.go:47-49, 90-124`; distinct handlers confirmed.
- Configured-but-unreachable DB → `/readyz` 503 with static readiness: `src/cmd/pulse/main.go:39-50`, `src/pkg/server/server.go:29-31`; tests pass (`src/cmd/pulse/main_test.go:36-56`, `src/pkg/server/server_test.go:53-89`).
- Error masking: `error: "database unavailable"` only; details logged server-side (`server.go:111-117`).
- Config bounds validated: `src/pkg/config/config.go:92-95, 121-132`.
- Auto flags: `PULSE_AUTO_MIGRATE` / `PULSE_AUTO_SEED` require DB config; startup only migrates/seeds after successful connect; exits on failure (`src/cmd/pulse/main.go:91-117`).

### 3.6 Actual Commands Executed and Results

All run from `D:\pulse` with `$env:GOTOOLCHAIN="local"`.

| Command | Environment | Result |
| :--- | :--- | :--- |
| `gofmt -l src tests` | Windows host | clean, exit 0 |
| `go mod verify` | Windows host | `all modules verified`, exit 0 |
| `go vet ./...` | Windows host | clean, exit 0 |
| `go build ./...` | Windows host | clean, exit 0 |
| `go test -count=1 ./...` | Windows host | all test-bearing packages pass, exit 0 |
| `go test -count=1 -cover ./...` | Windows host | exit 0; coverage: `cmd/pulse` 5.6%, `config` 71.8%, `domain` 97.2%, `platform/db` 81.8%, `server` 68.6%, `storage/postgres` **2.7%**, `storage/seed` 93.9%, `logging` 0.0% |
| `go test -race -count=1 ./...` | WSL Ubuntu (Go 1.24.5 linux/amd64, GCC 13.3.0) | **pass**, exit 0 |
| `go test -race -count=1 ./...` | Windows host (GCC 4.7.2 32-bit MinGW) | **fail to build**: `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in` — environment limitation |
| `go version` / `gcc --version` | Windows host / WSL Ubuntu | host `go1.24.5 windows/amd64`, GCC 4.7.2; WSL `go1.24.5 linux/amd64`, GCC 13.3.0 |

### 3.7 New Findings Summary

- **`M-01` (Medium, CONFIRMED):** Write-path rounding mode mismatch / silent sub-scale rounding for positions and market prices. Evidence: `src/pkg/storage/postgres/portfolio_repo.go:181,235` vs `src/pkg/domain/rounding.go:17-23,59-67,81-85`.
- **`M-02` (Medium, CONFIRMED):** Asset-universe bypass path via seeder (`src/pkg/storage/postgres/seed.go:44-47` → `src/pkg/domain/assets.go:55-72` has no `IsRegisteredAsset` check) while DB DDL (`src/pkg/storage/migrations/00001_initial_schema.sql:20-32`) allows arbitrary instrument IDs; docs claim the PK matches `DefaultUniverse` (`docs/DATABASE_DESIGN.md:38-39`).
- **`B-01` (High, BLOCKER):** Live PostgreSQL integration suite skipped — see Section 6.
- **`L-01` (Low):** No index on `client_restricted_assets.asset_id` (indexes exist for positions, target_allocations, market_prices but not restrictions; `00001:34-41`).
- **`L-02` (Low):** Seeder `pTag.RowsAffected() > 0` guard does not implement the documented "(or missing targets)" backfill intent (`seed.go:124-139`).
- **`L-03` (Low):** Deferred rollback uses request context; hardened context handling recommended (`repo:72-74`, `seed:38-40`; pgx `tx.go:209-222`).
- **`L-04` (Low):** Test coverage gaps — `src/pkg/storage/migrations` has no test files; `src/pkg/storage/postgres` statement coverage is **2.7%** without a live DB; integration precision tests use only exact-scale values; no universe-bypass test.

---

## 4. Required Corrections Before Acceptance

1. **Correct `M-01`:** route position and market-price persistence through `domain.RoundQuantity` / `domain.RoundPrice` (half-even) before `StringFixed`; add half-even tie regression tests.
2. **Correct `M-02`:** enforce registered-asset membership in the seeding/write path (`IsRegisteredAsset`) and/or add a database-level approved-asset constraint; add regression coverage.
3. **Resolve `B-01`:** start Docker Desktop / PostgreSQL, set `PULSE_TEST_DATABASE_URL`, and run `go test -count=1 -v ./tests/integration/...` — all five integration tests must pass before acceptance.
4. **Optional Low corrections:** add `idx_client_restricted_assets_asset_id`; align seeder guard with `ON CONFLICT DO NOTHING` semantics; use context without cancellation for deferred rollback; close migration/test gaps.

No corrections were applied during this review.

---

## 5. Commands Actually Executed and Results

(All commands from `D:\pulse`; Windows commands used `$env:GOTOOLCHAIN="local"`.)

- `gofmt -l src tests` → no output (clean, exit 0).
- `go mod verify` → `all modules verified` (exit 0).
- `go vet ./...` → clean (exit 0).
- `go build ./...` → clean (exit 0).
- `go test -count=1 ./...` → all test-bearing packages pass (exit 0).
- `go test -count=1 -cover ./...` → exit 0 (coverage numbers in Section 3.6).
- `go test -race -count=1 ./...` → pass under WSL Ubuntu (Go 1.24.5 linux/amd64, GCC 13.3.0); failed under Windows host (32-bit MinGW) — environment limitation.
- Temporary decimal probe (`StringFixed` vs `RoundBank`) → removed before final checks.

---

## 6. Tests Skipped Because PostgreSQL Was Unavailable

`go test -count=1 -v ./tests/integration/...` executed 5 tests; **all were skipped**:

```
PULSE_TEST_DATABASE_URL not set; skipping live PostgreSQL integration test
```

Skipped tests (all in `tests/integration/storage_postgres_test.go`):

1. `TestPostgresMigrationsAndIdempotency` (line 101) — skipped at line 102.
2. `TestPostgresIdempotent50ClientSeeding` (line 144) — skipped at line 145.
3. `TestPostgresConstraintsForeignKeysAndPrecision` (line 194) — skipped at line 195.
4. `TestPostgresSameClientConcurrentLockingAndDifferentClientParallelism` (line 275) — skipped at line 276.
5. `TestPostgresRollbackAndContextCancellation` (line 367) — skipped at line 368.

**Limitation:** Docker Desktop daemon is not running in this environment (service `Stopped`; start attempt failed with `Cannot open com.docker.service service on computer '.'`), `docker info` cannot connect, no local PostgreSQL server/psql exists, and `PULSE_TEST_DATABASE_URL` is unset. Therefore migration execution, idempotency, constraints, precision round-trip, concurrency, and rollback behavior were **not** runtime-verified. These results must be reported as skipped, not passed.

---

## 7. Technical Interview Explanation (condensed)

- **Why did the rounding finding matter?** The domain requires half-even for all monetary/price/quantity/metric rounding; the repository wrote positions and prices through shopspring's `StringFixed`, which rounds half-away-from-zero, and silently rounded sub-scale inputs. Cash was conformant because it passed through `RoundMoney` before formatting. Exact ties (e.g., `1.23445` at 4dp) therefore persisted differently from domain behavior.
- **Why is the asset-universe gap Medium?** The DDL and `Asset.Validate` did not enforce membership in the fixed 8-instrument `DefaultUniverse`; seeding and schema allowed structurally valid but unregistered instruments, while the repository-level write paths did check universe membership — an inconsistency between layers.

---

## 8. Handoff to ChatGPT and the Project Owner

**Verdict: PASS WITH FINDINGS (conditional acceptance).**

- No new Critical or High code defect was found in the static review.
- **Medium findings requiring correction before acceptance:** `M-01` (write-path rounding policy) and `M-02` (asset-universe enforcement bypass).
- **Blocking verification item:** live PostgreSQL integration suite (`B-01`) has not run; must pass before `TASK-004` can be accepted.
- All executable checks pass: `gofmt`, `go mod verify`, `go vet`, `go build`, `go test -count=1 ./...`, coverage, and the WSL `-race` suite.
- Low findings (`L-01`–`L-04`) are open but non-blocking.

**Next steps for the project owner / Hydrogen:**

1. Implement `M-01` and `M-02` corrections with regression tests.
2. Start Docker Desktop + PostgreSQL and run the integration suite with `PULSE_TEST_DATABASE_URL` set.
3. Re-run the required verification commands after corrections.

**Do not start `TASK-005` yet** — `TASK-004` is pending live PostgreSQL verification and the Medium corrections above.

---

## 9. Command Results Detail (final state)

- Final `git status --short` confirms the review deliverable `docs/reviews/TASK-004-REVIEW.md` is the only file added by this review; no production code, tests, or existing documentation were modified.
- No temporary probe artifacts remain in the repository (`tmp_review4_probe` was removed).
