# PULSE — Independent TASK-004A Re-Review (Fixes for `M-01` & `M-02`)

> **Reviewer:** Independent QA / verification agent
> **Date:** 2026-12-04
> **Task re-reviewed:** `TASK-004A` — Independent Review Fixes for `TASK-004` Findings `M-01` & `M-02`
> **Repository root:** `D:\pulse`
> **Prior review:** `docs/reviews/TASK-004-REVIEW.md` (verdict: **PASS WITH FINDINGS**, conditional)
> **Verdict:** **PASS WITH FINDINGS (conditional acceptance of the fixes; TASK-004 remains OPEN)**

---

## 1. Verdict & Summary

`TASK-004A` was intended to resolve the two Medium findings from the `TASK-004` independent review:

- **`M-01`** — write/read persistence rounding used half-away-from-zero via `StringFixed` instead of the documented half-even policy.
- **`M-02`** — registered asset-universe enforcement gap (seed/DB write paths).

**Independent re-review conclusion:**

- **`M-01` is RESOLVED at the code level** — all persisted writes and reads now route through the half-even domain rounders before formatting/parsing, and market prices that round to zero are rejected. Regression unit tests were added and **pass**.
- **`M-02` is RESOLVED at the code level** — an additive Goose migration (`00002`) enforces the registered-universe CHECK, the seeder validates canonical assets via `ValidateSeedDataset`, and repository write helpers validate universe membership. Regression unit tests were added and **pass**.
- **No new Critical or High severity defect** was found in the `TASK-004A` changes.
- TASK-004A itself is judged **PASS WITH FINDINGS**: the fixes are implemented and unit-verified, but **live PostgreSQL runtime behavior is still unverified** because all five integration tests were skipped (no Docker/PostgreSQL available). Per instructions, the live suite must not be treated as passing.

TASK-004 **remains not accepted** until the live PostgreSQL integration suite executes successfully.

---

## 2. Re-Review of `M-01` — Half-Even Rounding — **RESOLVED (code-level)**

### Evidence inspected

- `src/pkg/storage/postgres/portfolio_repo.go`
  - Cash write: `UpdateCashWithLock` computes `nextCash := domain.RoundMoney(...)` and writes via `formatMoneyHalfEven` → `domain.RoundMoney(d).StringFixed(ScaleMoney)` (`:90`, `:104`).
  - Position write: `UpsertPosition` uses `preparePositionWrite` → `formatQuantityHalfEven` → `domain.RoundQuantity(d).StringFixed(ScaleQuantity)` (`:168-189`, `:354-359`, `:376-378`).
  - Price write: `InsertMarketPrice` uses `prepareMarketPriceWrite` → `domain.RoundPrice` + reject if rounded value is not positive (`:226-245`, `:361-370`).
  - Reads: `GetPositions` parses via `parseRoundedDecimal(qtyStr, domain.RoundQuantity)` (`:192-224`, `:213`); `GetMarketPricesAtTick` parses via `parseMoney(priceStr, curStr, domain.RoundPrice)` (`:249-282`, `:271`); `GetTargetAllocations` parses via `parseRoundedDecimal(weightStr, domain.RoundWeight)` and re-validates (`:284-319`, `:306`); cash reads via `parseMoney(cashStr, currencyStr, domain.RoundMoney)` (`:133-166`, `:159`; lock/read `:345`).
- `src/pkg/storage/postgres/seed.go`
  - Cash/weights/metrics/allocations formatted via half-even helpers before insert (`:113-117`, `:144`, `:160`).
- `src/pkg/domain/rounding.go` — half-even helpers (`RoundMoney` `:54-56`, `RoundPrice` `:59-61`, `RoundQuantity` `:65-67`, `RoundWeight` `:71-73`, `RoundMetric` `:77-79`).
- `src/pkg/storage/postgres/portfolio_repo_test.go` — new regression tests.
- `tests/integration/storage_postgres_test.go` — new `M-01` half-even round-trip cases.

### Verification performed

- All storage write paths now apply a half-even `Round*` before `StringFixed`; no write path formats a raw decimal.
- Price values that round to `<= 0` at 4dp are rejected (`prepareMarketPriceWrite` `:366-368`).
- Unit tests added and executed:
  - `TestPreparePositionWriteHalfEvenRounding` — ties to even at 6dp (`0.0000005 → 0.000000`, `0.0000015 → 0.000002`), below/above ties, non-zero even/odd tie parity — **PASS**.
  - `TestPrepareMarketPriceWriteHalfEvenRounding` — ties at 4dp (`1.23445 → 1.2344`, `1.23455 → 1.2346`), below/above ties, reject rounds-to-zero — **PASS**.
  - `TestParseRoundedDecimalEnforcesScaleAndHalfEven` — read-path rounding/enforcement for quantity, price, cash — **PASS**.

### Conclusion for `M-01`

**RESOLVED** from the perspective of the implementation diff: the half-even write/read policy is now consistently applied and regression-tested. Remaining limitation: the new integration round-trip tests (`tests/integration/storage_postgres_test.go:274-331`) are **skipped**, so live-database round-trip behavior is unverified.

---

## 3. Re-Review of `M-02` — Registered Asset Universe — **RESOLVED (code-level)**

### Evidence inspected

- New migration: `src/pkg/storage/migrations/00002_enforce_registered_assets.sql` (`:1-26`)
  - Goose Up: `ALTER TABLE assets ADD CONSTRAINT chk_assets_registered_universe CHECK (asset_id IN ('EQ_BROAD', 'EQ_LARGECAP', 'EQ_MIDCAP', 'BOND_GOV_SHORT', 'BOND_GOV_MED', 'BOND_CORP_HG', 'GOLD', 'CASH_INR'));`
  - Goose Down: `ALTER TABLE assets DROP CONSTRAINT IF EXISTS chk_assets_registered_universe;`
- `src/pkg/storage/migrations/00001_initial_schema.sql` — **unchanged** (no `chk_assets_registered_universe`; verified by read and structural test).
- `src/pkg/storage/postgres/seed.go:25-61` — `ValidateSeedDataset` enforces `asset.Validate()` plus canonical `DefaultUniverse` equality via `domain.LookupAsset` (`asset != canonical`), plus client/portfolio/allocation validation and restricted-asset registration checks.
- `src/pkg/storage/postgres/seed.go:71-73` — `SeedDataset` invokes `ValidateSeedDataset` before opening the transaction.
- `src/pkg/storage/postgres/portfolio_repo.go` — `preparePositionWrite` → `pos.Validate()` (universe/tradable/`CASH_INR` rules); `prepareMarketPriceWrite` → `mp.Validate()` (universe).
- `src/pkg/storage/postgres/migrate_test.go:56-78` — migration structure test extended for `00002` tokens.
- `src/pkg/storage/postgres/portfolio_repo_test.go:172-286` — `TestRegisteredUniverseEnforcement` with subtests.

### Verification performed

- Unit tests added and executed — all **PASS**:
  - default dataset validates; unregistered asset rejected; tampered canonical asset (e.g., `CASH_INR` tradable) rejected; unregistered restriction rejected.
  - positions accept the 7 tradable assets and reject cash/unregistered; market prices accept all 8 registered and reject unregistered.

### Conclusion for `M-02`

**RESOLVED** from the perspective of the implementation diff: the DB-level CHECK plus seeder validation plus repository write validation close the bypass identified in `TASK-004-REVIEW.md` (`M-02`). The live-DB CHECK execution (integration test inserting `UNREGISTERED_ETF`) is **skipped**, so runtime enforcement is unverified.

---

## 4. Findings

| ID | Severity | Source | Status |
| :--- | :--- | :--- | :--- |
| `B-01` | High (acceptance blocker) | `TASK-004` review | **Still open** — live PostgreSQL suite skipped; TASK-004 not accepted |
| `M-01` | Medium | `TASK-004` | **RESOLVED** (code-level, tests added & passing) |
| `M-02` | Medium | `TASK-004` | **RESOLVED** (code-level, migration + validation + tests added & passing) |
| `L-01` | Low | `TASK-004` review | Unaddressed by `TASK-004A` — missing `client_restricted_assets.asset_id` index (`migrations/00001:34-41`) |
| `L-02` | Low | `TASK-004` review | Unaddressed by `TASK-004A` — seeder `RowsAffected` guard vs. comment (`seed.go:152-167`) |
| `L-03` | Low | `TASK-004` review | Unaddressed by `TASK-004A` — deferred rollback context handling (`portfolio_repo.go:72-74`, `seed.go:79-81`) |
| `L-04` | Low | `TASK-004` review | Partially advanced — `storage/postgres` statement coverage improved to **15.1%**; migrations package still has no dedicated tests |

No new Critical or High defects were found during this re-review.

---

## 5. Exact Commands Executed and Results

All from `D:\pulse`, Windows host, `$env:GOTOOLCHAIN="local"` unless noted.

| Command | Environment | Result |
| :--- | :--- | :--- |
| `gofmt -l src tests` | Windows host | clean, exit 0 |
| `go mod verify` | Windows host | `all modules verified`, exit 0 |
| `go vet ./...` | Windows host | clean, exit 0 |
| `go build ./...` | Windows host | clean, exit 0 |
| `go test -count=1 ./...` | Windows host | all pass, exit 0 |
| `go test -count=1 -cover ./...` | Windows host | pass; `storage/postgres` now **15.1%**, `storage/seed` 93.9%, domain 97.2%, server 68.6%, config 71.8%, platform/db 81.8%, cmd/pulse 5.6%, logging 0.0% |
| `go test -race -count=1 ./...` | WSL Ubuntu (Go 1.24.5 linux/amd64, GCC 13.3.0) | **pass**, exit 0 |
| `go test -count=1 -v ./src/pkg/storage/postgres` | Windows host | pass; includes new `M-01`/`M-02` unit tests — all pass |

### Live PostgreSQL integration tests — current status

`go test -count=1 -v ./tests/integration/...` → all 5 tests **SKIPPED** (`PULSE_TEST_DATABASE_URL not set`); Docker/PostgreSQL unavailable. No live run occurred.

---

## 6. Unverified Behavior

- Live PostgreSQL execution of migration `00002` (`chk_assets_registered_universe` creation) and the integration CHECK-rejection test.
- Live PostgreSQL half-even round-trip through `UpsertPosition`/`InsertMarketPrice`/`GetPositions`/`GetMarketPricesAtTick`.
- Live transactional behavior of the new migration on a real server.

---

## 7. Conclusions

1. **`M-01`: RESOLVED** — code-level fix verified by source inspection and passing unit tests; integration round-trip pending live DB.
2. **`M-02`: RESOLVED (code-level)** — migration + seeder + repo enforcement implemented and unit-tested green.
3. TASK-004A introduced **no new Critical or High defects**.
4. TASK-004 acceptance remains gated on live PostgreSQL execution (B-01).

---

## 8. Required Corrections / Next Steps

1. Start Docker Desktop / PostgreSQL; run `go test -count=1 -v ./tests/integration/...` with `PULSE_TEST_DATABASE_URL` set.
2. If live tests pass, TASK-004 may be accepted; TASK-004A's two Medium findings will be closed.
3. Optionally address residual Low findings (`L-01`–`L-04`) before TASK-005.

---

## 9. Handoff

- Independent verdict for `TASK-004A`: **PASS WITH FINDINGS** — fixes for `M-01` and `M-02` verified in code and covered by passing unit tests; no new Critical/High defects.
- TASK-004 **remains OPEN** pending live PostgreSQL integration execution.
- Do not start `TASK-005`.
