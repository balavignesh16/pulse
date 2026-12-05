# PULSE — Database Design

> **Status:** Foundation Schema **Accepted** (`TASK-004` / `TASK-004A` / `TASK-004C`, 2026-12-04; migrations `00001_initial_schema.sql` and `00002_enforce_registered_assets.sql` verified against live PostgreSQL). Pipeline/audit tables (proposals, risk, compliance, executions, valuations, audit events) are planned for `TASK-008`–`TASK-010`.

---

## 1. Design Goals

1. **ACID Financial Consistency:** Cash balances, asset holdings, and future trade settlements commit or roll back atomically inside PostgreSQL transactions.
2. **Exact Decimal Persistence:** All monetary amounts, prices, fractional quantities, weights, and risk limits use PostgreSQL `NUMERIC` mapped 1:1 to `ADR-009` `shopspring/decimal` scales—never `FLOAT` or `REAL`.
3. **Referential Integrity & Normalized Restrictions:** Foreign keys (`ON DELETE RESTRICT`) and relational join tables (`client_restricted_assets`) enforce valid `DefaultUniverse` references without JSON blobs for core fields.
4. **Cash / Position Separation:** Cash lives strictly on `portfolios.cash_balance`; `positions` and `client_restricted_assets` enforce `CHECK (asset_id <> 'CASH_INR')`.
5. **Per-Client Serialization (`ADR-015`):** Concurrent operations on different clients execute in parallel; operations on the same client serialize via `SELECT ... FOR UPDATE` on `portfolios` inside a `READ COMMITTED` transaction (`SKIP LOCKED` is prohibited for portfolio updates).
6. **Non-Destructive Ordered Migrations (`ADR-016`):** Managed via pinned `github.com/pressly/goose/v3` (`v3.25.0`) using embedded SQL files (`goose.NewProvider` + `embed.FS`).

---

## 2. Go-to-PostgreSQL Precision Mapping

| Domain Field / Concept | Go Scale (`ADR-009`) | PostgreSQL Type | Notes |
| :--- | :--- | :--- | :--- |
| `portfolios.cash_balance` | `ScaleMoney = 2` | `NUMERIC(20, 2)` | Exact INR paisa (`0.01 INR`), `CHECK (cash_balance >= 0)` |
| `positions.quantity` | `ScaleQuantity = 6` | `NUMERIC(24, 6)` | Fractional units (`0.000001`), `CHECK (quantity >= 0)` |
| `target_allocations.target_weight` | `ScaleWeight = 6` | `NUMERIC(7, 6)` | `[0.000000, 1.000000]`; total `1 ± 0.0001` (`weightSumTol`) enforced in Go before commit |
| `clients.*_weight` bounds | `ScaleWeight = 6` | `NUMERIC(7, 6)` | `max_equity_weight`, `min_cash_weight`, `max_single_asset_weight` |
| `clients.max_drawdown_limit`, `max_annual_volatility` | `ScaleMetric = 8` | `NUMERIC(9, 8)` | Risk ratios at 8 decimal places |
| `market_prices.price` | `ScalePrice = 4` | `NUMERIC(20, 4)` | Synthetic INR unit prices (`CHECK (price > 0)`) |

---

## 3. Implemented Foundation Schema (`00001_initial_schema.sql`)

### 3.1 `clients`
- Primary key: `client_id VARCHAR(32)` (`CLIENT-001`..`CLIENT-050` in deterministic seed).
- Captures synthetic `name`, `objective` (`PRESERVATION|INCOME|BALANCED|GROWTH`), `risk_profile` (`CONSERVATIVE|MODERATE|BALANCED|GROWTH|AGGRESSIVE`), `base_currency = 'INR'`, `horizon_ticks > 0`, and validated risk/allocation limits.

### 3.2 `assets`
- Primary key: `asset_id VARCHAR(32)` matching the 8 instruments in `domain.DefaultUniverse()`.
- `00001_initial_schema.sql` enforces `category IN ('EQUITY', 'BOND', 'GOLD', 'CASH')`, `currency = 'INR'`, `risk_tier BETWEEN 1 AND 5`, and `CHECK ((asset_id = 'CASH_INR' AND category = 'CASH' AND tradable = FALSE) OR (asset_id <> 'CASH_INR' AND category <> 'CASH' AND tradable = TRUE))`.
- `00002_enforce_registered_assets.sql` adds `CONSTRAINT chk_assets_registered_universe CHECK (asset_id IN ('EQ_BROAD', 'EQ_LARGECAP', 'EQ_MIDCAP', 'BOND_GOV_SHORT', 'BOND_GOV_MED', 'BOND_CORP_HG', 'GOLD', 'CASH_INR'))` so unregistered instrument IDs cannot enter PostgreSQL directly, while `ValidateSeedDataset` (`src/pkg/storage/postgres/seed.go`) verifies canonical definitions via `domain.LookupAsset` and `domain.IsRegisteredAsset` before persistence.

### 3.3 `client_restricted_assets`
- Composite PK: `(client_id, asset_id)` with FKs to `clients` and `assets` (`ON DELETE RESTRICT`) and `CHECK (asset_id <> 'CASH_INR')`.

### 3.4 `portfolios`
- Primary key: `portfolio_id VARCHAR(48)` (`PORT-CLIENT-001`..`PORT-CLIENT-050`).
- Unique FK `client_id` -> `clients(client_id)`, `base_currency = 'INR'`, `cash_balance NUMERIC(20, 2) >= 0`, `account_version BIGINT >= 0`.

### 3.5 `positions`
- Composite PK: `(portfolio_id, asset_id)` with FKs to `portfolios` and `assets` (`ON DELETE RESTRICT`), `quantity NUMERIC(24, 6) >= 0`, `CHECK (asset_id <> 'CASH_INR')`, and index `idx_positions_asset_id`.
- Note on Canonical NAV (`ADR-012` / `M-01`): `positions` stores **quantities**, never rounded 2dp market values. Canonical NAV is always computed as `round(cash_balance + sum(quantity * price))`.

### 3.6 `target_allocations`
- Composite PK: `(portfolio_id, asset_id)` with FKs to `portfolios` and `assets` (`ON DELETE RESTRICT`), `target_weight NUMERIC(7, 6) CHECK (target_weight >= 0 AND target_weight <= 1)`, and index `idx_target_allocations_asset_id`.
- **Total-Weight Tolerance Note:** Individual row `CHECK` constraints bound weights to `[0, 1]`; total-weight sum `|sum - 1| <= 0.0001` (`weightSumTol = 1 bps`) is validated atomically in Go (`domain.AllocationWeights.Validate()`) prior to inserting or updating rows inside a transaction.

### 3.7 `market_prices`
- Composite PK: `(asset_id, tick)` with FK to `assets`, `tick >= 0`, `currency = 'INR'`, `price NUMERIC(20, 4) > 0`, and index `idx_market_prices_tick`.

---

## 4. Per-Client Locking, Half-Even Persistence & Idempotent Seeding

- **Idempotent Seeding (`src/pkg/storage/postgres/seed.go`):** `SeedDataset` runs `ValidateSeedDataset` (checking canonical `domain.DefaultUniverse()` definitions, `domain.IsRegisteredAsset` restrictions, and portfolio/allocation validation) and inserts the 8 `assets`, 50 `clients`, `client_restricted_assets`, `portfolios`, and `target_allocations` inside one transaction using `ON CONFLICT ... DO NOTHING` so repeated runs never duplicate rows or clobber live balances/versions.
- **Documented Half-Even Persistence (`ADR-009` / `TASK-004A` `M-01`):** Because `shopspring/decimal`'s `StringFixed` rounds half-away-from-zero, `portfolio_repo.go` and `seed.go` always route values through `domain.RoundMoney` (2dp), `domain.RoundPrice` (4dp), `domain.RoundQuantity` (6dp), `domain.RoundWeight` (6dp), and `domain.RoundMetric` (8dp) **before** calling `StringFixed` on writes and via `parseRoundedDecimal` / `parseMoney` on repository reads (also rejecting prices that round `<= 0` at 4dp).
- **Row Locking (`src/pkg/storage/postgres/portfolio_repo.go`):** `UpdateCashWithLock` executes:
  1. `BEGIN` (`READ COMMITTED`)
  2. `SELECT ... FROM portfolios WHERE client_id = $1 FOR UPDATE`
  3. Compute validated non-negative decimal balance at `ScaleMoney`
  4. `UPDATE portfolios SET cash_balance = $1, account_version = account_version + 1, updated_at = NOW()`
  5. `COMMIT` (or `ROLLBACK` on error or context cancellation).

---

## 5. Planned Pipeline Tables (`TASK-008`–`TASK-010`)

Future migrations (`00003+`) will add:
- `simulation_runs` (`run_id`, `seed`, `regime_profile`, `total_ticks`, `status`)
- `trade_proposals`, `risk_assessments`, `compliance_decisions`, `executions` (with `UNIQUE` `idempotency_key` and FK to approved `compliance_decision_id`), `portfolio_valuations`, and append-only `audit_events`.
- **Open Question for `TASK-005`/`TASK-009`:** Whether `market_prices` and `portfolios` should later add `run_id` scoping (via migration `00003+`) when multi-run history/UI comparison is introduced (`TASK-010` / `TASK-013`).
- **Deferred Low Findings from `TASK-004` Review *(NOT Fixed)*:** Adding an index on `client_restricted_assets.asset_id` (`L-01`), revisiting the seeder `RowsAffected() > 0` target-backfill guard (`L-02`), using a non-canceled context for deferred `tx.Rollback` (`L-03`), and adding dedicated tests under `src/pkg/storage/migrations` (`L-04`) are deferred to later Phase 2/3 hardening (`TASK-009`–`TASK-012`).
