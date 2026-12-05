# PULSE — Architectural & Technical Decisions

This log records key technology and architecture decisions made during project planning, along with **unresolved decisions** requiring review before Phase 1 implementation.

---

## 1. Accepted / Baseline Decisions

### `ADR-001`: Modular Monolith in Go over Distributed Microservices
- **Status:** Accepted (Baseline)
- **Context:** PULSE requires multiple specialized agents (Market, Portfolio, Risk, Compliance, Execution, Audit) managing 50 accounts over 24 simulated months within a 3-minute execution limit.
- **Decision:** Implement all agents as cleanly separated Go packages inside a single modular monolith binary rather than separate networked microservices.
- **Rationale:**
  - Guarantees deterministic tick synchronization without distributed clock drift.
  - Allows Compliance -> Execution -> Audit transitions to share strong compile-time interfaces and single-DB ACID transactions.
  - Minimizes container complexity and latency.
- **Alternatives Considered:** Separate Go services over gRPC or Kafka. Rejected as premature complexity violating project guardrails (no Kafka/Kubernetes without demonstrated need).
- **Consequences:** All inter-agent boundaries must be enforced via Go package visibility and interfaces rather than network hops; code reviews must guard against coupling `Portfolio` directly to `Execution`.

### `ADR-002`: PostgreSQL for Transactional State & Immutable Audit Log
- **Status:** Accepted (Baseline)
- **Context:** Need strict consistency across cash balances, asset holdings, idempotency enforcement, and audit trails.
- **Decision:** Use PostgreSQL as the sole persistent store; avoid adding Redis or Kafka.
- **Rationale:** ACID transactions and `UNIQUE` constraints natively enforce financial conservation and idempotency without split-brain state between a cache and a database.
- **Alternatives Considered:** SQLite (weaker concurrency testing realism), in-memory only (lacks transactional persistence proof), Postgres + Redis (redundant for 50 accounts).

### `ADR-003`: Independent, Fail-Closed Compliance Engine
- **Status:** Accepted (Baseline)
- **Context:** Yubi Pillar 1 (35%) evaluates zero compliance breaches and adversarial resilience.
- **Decision:** Compliance Engine is completely independent of Portfolio Agent and acts as a mandatory, fail-closed gate in front of Execution Engine.
- **Rationale:** Even if a buggy or adversarial Portfolio Agent emits an illegal or oversized trade, the Execution Engine will refuse to execute without a valid Compliance approval bound to the exact proposal and state.

### `ADR-004`: Deterministic Seeded Simulation & Multi-Regime Market Data
- **Status:** Accepted (Baseline)
- **Context:** Must demonstrate zero hardcoded/overfitted behavior and generalize across out-of-sample and stress scenarios.
- **Decision:** Drive synthetic market generation from explicit PRNG seeds and configurable regime parameters (normal, high-volatility, crash, recovery).
- **Rationale:** Enables exact deterministic replay for debugging/invariant verification while testing generalization across unseen seeds.

### `ADR-005`: Transparent, Rule-Based & Quantitative Models Over Black-Box ML
- **Status:** Accepted (Baseline)
- **Context:** Must explain mathematical formulation clearly in `SUBMISSION.md` and live technical defense.
- **Decision:** Use transparent quantitative models (target-weight drift rebalancing, rolling volatility, max drawdown, explicit transaction cost modeling) rather than opaque ML models.
- **Rationale:** Every approval, rejection, and rebalance weight is 100% interpretable, testable, and free of overfitting.

### `ADR-006`: React + TypeScript Inspection Dashboard
- **Status:** Accepted (Baseline, P1 Scope)
- **Context:** Project identity includes React + TypeScript frontend (`SUBMISSION.md` §3 also covers UI design where applicable).
- **Decision:** Build a clean, read-focused React + TypeScript dashboard consuming Go REST APIs. All compliance and execution logic remains strictly server-side in Go.
- **Rationale:** Prevents duplicate client-side validation logic while providing rich visual inspection of 50 accounts, compliance rejections, and audit history.

### `ADR-007`: Root `go.mod` with `src/cmd/` + `src/pkg/` and Root `tests/`
- **Status:** Accepted (`TASK-002`, resolves `UD-003`)
- **Context:** Yubi requires `src/` and `tests/` at the repository root. Placing Go packages under `src/internal/...` prevents sibling `tests/` packages from importing them due to Go's `internal` subtree visibility rule.
- **Decision:** Keep `go.mod` and `go.sum` at repository root (`module pulse`), place the entrypoint at `src/cmd/pulse`, place modular packages under `src/pkg/...`, and place integration/smoke/invariant/adversarial suites under `tests/...`.
- **Rationale:** Satisfies Yubi's `src/` + `tests/` repository schema while allowing external test suites to import and test `Compliance`, `Execution`, `Risk`, and `Portfolio` packages directly.
- **Alternatives Considered:** Putting all tests inside `src/` (violates Yubi `tests/` layout) or using `src/internal/` and testing only via black-box HTTP/CLI (prevents direct invariant & adversarial unit/harness calls).

### `ADR-008`: Minimal Pinned Toolchain & Container Stack (`TASK-002`)
- **Status:** Accepted (`TASK-002`)
- **Context:** Need strict dependency pinning and reproducible builds without premature dependencies.
- **Decision:** Pin `go 1.24.5` with `GOTOOLCHAIN=local` in `Makefile`, `github.com/jackc/pgx/v5 v5.7.2` (compatible with Go 1.24 without toolchain auto-upgrade), `golang:1.24.5-alpine3.21` builder, `alpine:3.21` non-root runtime, and `postgres:16.6-alpine3.21` database. Use standard library `log/slog`, `net/http`, and `os.LookupEnv` instead of external logging/config/router frameworks.
- **Rationale:** Zero dependency bloat, fast static builds, and full compatibility with Go 1.24.5.

### `ADR-009`: Arbitrary-Precision Decimal Arithmetic (`shopspring/decimal` v1.6.0) & Zero-`float64` Policy (`TASK-003`)
- **Status:** Accepted (`TASK-003`, resolves `UD-001`)
- **Context:** Financial balances, fractional quantities, returns, and weights must avoid binary floating-point representation errors across 50 clients × 504 ticks.
- **Decision:** Pin `github.com/shopspring/decimal v1.6.0` for all monetary balances, asset prices, fractional quantities, weights, returns, volatility, drawdown, and fees. Compute square roots via deterministic Newton-Raphson iteration (`domain.DecimalSqrt`) directly on `decimal.Decimal` instead of `math.Sqrt(float64)`. Round outputs deterministically via `RoundHalfToEven` (Banker's Rounding via `RoundBank`) at documented precision scales (`ScaleMoney=2`, `ScalePrice=4`, `ScaleQuantity=6`, `ScaleWeight=6`, `ScaleMetric=8`, intermediate division precision `16`).
- **Rationale:** Eliminates `float64` rounding drift and platform-dependent FP differences while supporting fractional unit quantities cleanly.
- **Alternatives Considered:** `int64` fixed-point micro-units (more manual scaling boilerplate for fractional units + weights).

### `ADR-010`: 24-Month Horizon as 504 Daily Trading Ticks & Sample Volatility Convention (`TASK-003`)
- **Status:** Accepted (`TASK-003`, resolves `UD-002`)
- **Context:** Need a concrete time discretization and volatility annualization convention for a 2-year simulation.
- **Decision:** Model 24 months as **504 daily trading ticks** (`252` trading days/year × 2 years). Compute periodic returns as simple daily returns $r_t = (V_t - V_{t-1}) / V_{t-1}$, daily volatility as sample standard deviation with Bessel's correction ($N - 1$ denominator), and annualized volatility as $\sigma_{\text{daily}} \cdot \sqrt{252}$.
- **Rationale:** Provides rich daily price trajectories for drawdown and volatility measurement while keeping 50 × 504 = 25,200 client-ticks very fast in Go.

### `ADR-011`: INR Base Currency, 8-Instrument Synthetic Universe & Fractional Quantities (`TASK-003`)
- **Status:** Accepted (`TASK-003`, resolves `UD-005`)
- **Context:** Need a fixed, well-defined asset catalog and currency baseline for deterministic portfolio modeling.
- **Decision:** Use `INR` as the single approved base currency (`domain.CurrencyINR`) with strict currency-mismatch rejection. Define 8 synthetic instruments (`EQ_BROAD`, `EQ_LARGECAP`, `EQ_MIDCAP`, `BOND_GOV_SHORT`, `BOND_GOV_MED`, `BOND_CORP_HG`, `GOLD`, `CASH_INR`) spanning categories `EQUITY`, `BOND`, `GOLD`, and `CASH`, permitting fractional quantities (`ScaleQuantity = 6`).
- **Rationale:** Covers core multi-asset allocation dynamics (growth equities, duration/credit bonds, gold hedge, cash buffer) without real-world regulatory or product claims.

### `ADR-012`: Canonical NAV, Fee Settlement, Drawdown Metadata & Weight-Sum Conventions (`TASK-003` Correction Pass)
- **Status:** Accepted (`TASK-003` Correction Pass; resolves `M-01`, `L-01`, `L-03`, `L-06`)
- **Context:** Independent `TASK-003` review identified subtle rounding discrepancies between per-position display values vs. NAV (`M-01`), fee double-rounding (`L-01`), rounded drawdown peak/trough metadata vs. 8dp MDD (`L-03`), and independently rounded weights summing to `0.999999` (`L-06`).
- **Decision:**
  1. **Canonical NAV (`M-01`):** Retain exact unrounded `q_i * p_i` (`CalculatePositionValueExact`) during NAV aggregation, sum with settled cash, and round once at `ScaleMoney` (2dp) in `CalculatePortfolioValue`. Individually rounded `CalculatePositionValue` outputs are display/single-position settlement representations only, not the source of truth for NAV reconciliation.
  2. **Single-Rounding Fee Settlement (`L-01`):** Compute percentage fee from unrounded `ExactNotional = quantity * unitPrice`, apply `MinimumFee` (validated at `ScaleMoney`), and round once to `ScaleMoney`. Reject trades whose rounded `GrossNotional` is zero (`ErrZeroSettlementNotional`).
  3. **Drawdown Metadata Precision (`L-03`):** Preserve unrounded input precision on `DrawdownResult.PeakValue` and `TroughValue` so `(PeakValue - TroughValue) / PeakValue` reproduces `MaxDrawdown`.
  4. **Weight-Sum Tolerance (`L-06`):** Round each weight independently to `ScaleWeight` (6dp) and validate total allocation sums within `weightSumTol = 0.0001` (1 bps), e.g., three equal `1/3` assets sum to `0.999999`.

### `ADR-013`: Fail-Closed Domain Bounds & Hardening Decisions (`TASK-003` Correction Pass)
- **Status:** Accepted (`TASK-003` Correction Pass; resolves `M-02`, `L-05`)
- **Context:** Exported domain primitives must fail closed on out-of-domain inputs without silent clamping or arbitrary magic limits.
- **Decision:**
  - **Valid by Design:** `NewMoney` and `Money.MulDecimal` permit negative amounts/factors for signed P&L/deltas (with explicit `NewNonNegativeMoney` and `MulNonNegativeDecimal` for balances/notionals); `Client.HorizonTicks > 0` and `Tick >= 0` remain un-capped to support variable windows and 10x scale tests (`TASK-012`); positive simple returns `> 1` remain valid.
  - **Invalid by Domain Definition (Fail Closed):** Reject weights outside `[0, 1]` and incomplete weight sums outside `1 +/- 0.0001` in `CalculateCategoryWeights` and `CalculatePortfolioDrift`; reject simple returns `< -1` in `CalculateVolatility`; reject empty allocations in `CalculateCategoryWeights`; reject `AssetCashINR` in `Portfolio.Positions`, `TradeProposal`, and `assetWeights` to prevent cash double-counting; cap `FeeSchedule.RateBps` at `10000` (100% notional) and require `MinimumFee` at `ScaleMoney` precision; remove unused `ScaleFeeRate`.

### `ADR-014`: Fixed-Universe Registration & Residual Precision Contracts (`TASK-003` Cleanup Pass)
- **Status:** Accepted (`TASK-003` Cleanup Pass; resolves `R-01`, `R-02`, `R-05`)
- **Context:** Re-review (`docs/reviews/TASK-003-REVIEW-2.md`) identified three low-severity contract clarifications: `DecimalSqrt` finite-guard behavior near `~1e-44` adversarial ties (`R-01`), category weights reaching `1.0001` at the 1-bps sum tolerance boundary (`R-02`), and open vs. fixed `DefaultUniverse` asset ID enforcement (`R-05`).
- **Decision:**
  1. **`R-01` (`DecimalSqrt` Guard Contract):** Keep `>= 44` guard digits (scaling with `-approxExp + 32`) and `1e-36` tolerance. Document explicitly that `DecimalSqrt` guarantees precision far beyond 8dp financial metrics and passes 518 practical/reference cases, while adversarial inputs within `~1e-44` of an exact 16dp tie may deviate by `1 ulp` (`1e-16`) at 16dp.
  2. **`R-02` (Category Tolerance Boundary):** Document that `CalculateCategoryWeights` outputs lie in `[0, 1 + weightSumTol]` (up to `1.000100` when an allocation sums to `1.0001`), even though every individual asset weight is strictly in `[0, 1]`. Downstream compliance checks must account for `weightSumTol` or normalize where strict `<= 1` is required.
  3. **`R-05` (Fixed-Universe Enforcement):** Enforce membership in the fixed 8-instrument `DefaultUniverse` (`IsRegisteredAsset` / `LookupAsset`) across `Position.Validate`, `MarketPrice.Validate`, `TradeProposal.Validate`, `AllocationWeights.Validate`, and `CalculateCategoryWeights` (also verifying `catalog[id].ID == id`), rejecting unregistered synthetic assets upfront.

### `ADR-015`: PostgreSQL Per-Client Serialization via `SELECT ... FOR UPDATE` (`TASK-004`, resolves `UD-004`)
- **Status:** Accepted (`TASK-004`)
- **Context:** Concurrent operations across 50 client accounts must allow different clients to proceed in parallel while strictly serializing updates to the same client portfolio.
- **Decision:** Use PostgreSQL `READ COMMITTED` transactions acquiring a row-level lock on the client's `portfolios` row via `SELECT ... FOR UPDATE` before reading balances, applying domain changes, and incrementing `account_version`. Do **not** use `SKIP LOCKED` for ordinary portfolio updates (`SKIP LOCKED` may only be considered later for independent worker-job claiming if justified).
- **Rationale:** Serializes conflicting updates on the same client at the database source of truth without distributed lock managers or `SERIALIZABLE` retry storms, while allowing disjoint client accounts to run concurrently without lock contention.

### `ADR-016`: Pinned `pressly/goose/v3` Migration Strategy & Trade-Offs (`TASK-004`)
- **Status:** Accepted (`TASK-004`)
- **Context:** Need ordered, versioned, transactional PostgreSQL migrations compatible with Go 1.24.5 without writing an ad-hoc custom migration engine.
- **Decision:** Pin `github.com/pressly/goose/v3 v3.25.0` using instance-scoped `goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), migrations.Files)` over `//go:embed *.sql` files (`src/pkg/storage/migrations/`).
- **Trade-Offs:** Adds `goose/v3` (and small helpers `mfridman/interpolate`, `sethvargo/go-retry`, `go.uber.org/multierr`, plus patching `pgx/v5` from `v5.7.2` to `v5.7.5`), while Go's package graph avoids compiling unused ClickHouse/MySQL/SQLite drivers. In return, PULSE gets battle-tested transactional SQL migrations, `goose_db_version` tracking, status/version inspection, and zero custom SQL splitter maintenance risk.

### `ADR-017`: PostgreSQL `NUMERIC` Precision Mapping & Normalized Schema (`TASK-004` + `TASK-004A`)
- **Status:** Accepted (`TASK-004`, amended in `TASK-004A` for `M-01` & `M-02`)
- **Context:** Database persistence must match `ADR-009` `shopspring/decimal` scales with zero `FLOAT`/`REAL` usage, enforce cash/position separation, preserve `RoundHalfToEven` across write/read boundaries, restrict `assets` to `domain.DefaultUniverse()`, and avoid JSON for core relational constraints.
- **Decision:** Map Go decimal scales directly to PostgreSQL `NUMERIC`: `NUMERIC(20, 2)` (`ScaleMoney=2`), `NUMERIC(24, 6)` (`ScaleQuantity=6`), `NUMERIC(7, 6)` (`ScaleWeight=6`), `NUMERIC(9, 8)` (`ScaleMetric=8`), and `NUMERIC(20, 4)` (`ScalePrice=4`). Model client asset exclusions via a normalized `client_restricted_assets` table with foreign keys to `clients` and `assets`, enforce `CHECK (asset_id <> 'CASH_INR')` on `positions` and `client_restricted_assets`, enforce `chk_assets_registered_universe` on `assets(asset_id)` via additive migration `00002_enforce_registered_assets.sql` (preserving `00001_initial_schema.sql`), verify canonical `DefaultUniverse` membership in `ValidateSeedDataset`, and pre-round every written/read value with `domain.RoundMoney`/`RoundPrice`/`RoundQuantity`/`RoundWeight`/`RoundMetric` before `StringFixed` formatting (`TASK-004A`). Seed idempotently using `ON CONFLICT DO NOTHING` inside a transaction.
- **Rationale:** Guarantees lossless half-even decimal persistence, DB- and repository-level fixed-universe integrity, and non-destructive repeatability across runs.

### `ADR-018`: `/readyz` Configured-But-Unreachable Semantics (`TASK-004`, fixes `TASK-002` `F-01`/`F-08`)
- **Status:** Accepted (`TASK-004`)
- **Context:** `TASK-002` review (`F-01`) showed `/readyz` returned `200 not_configured` when a database was configured (`PULSE_REQUIRE_DB=false`) but failed startup connection.
- **Decision:** Use `resolveReadiness` + `server.NewStaticReadiness("disconnected", err)` so `/readyz` returns `503 Service Unavailable` whenever a database is configured but unreachable, returning `200 not_configured` only when no DB configuration is present, while masking raw DB driver errors in HTTP payloads (`F-08`) and logging details server-side.

### `ADR-019`: Zero-`float64` Integer PRNG Market Factor Model & Immutable Snapshot Semantics (`TASK-005` Design — Revision 9, Frozen)
- **Status:** Accepted — Design Only (`TASK-005` Design Revision 9 approved and frozen following independent final review verdict `PASS` with zero open findings; **design acceptance only — NOT `TASK-005` implementation or test completion**)
- **Context:** `TASK-005` must generate deterministic daily prices over 24 months (**Tick `0`** initial price state + **Ticks `1`–`504`** = **504** return updates = **505** snapshots total; `252` synthetic trading sessions/year) across the exact 8 `DefaultUniverse()` INR instruments (`ADR-011`/`R-05`) and multiple regimes (`NORMAL`, `WHIPSAW`, `CRASH`, `RECOVERY`, plus out-of-sample seeds), while honoring `ADR-009` (zero `float64` in financial math) and `ADR-013` (`CASH_INR` separated from `Portfolio.Positions`).
- **Decision:**
  1. **Canonical Versioned Integer PRNG & Bounded Approximation:** Use canonical `splitmix64-pcg32-xsh-rr-v1` with fixed domain-separation salts (`StreamRegime`, `StreamFactors`, `StreamIdio`) where each stream maintains its own deterministic `PCG32` state for reproducible separation of draw sequences (not claiming mathematical collision-freedom), unbiased rejection-sampled `NextUint32N`, and a zero-`float64` discrete **Irwin-Hall ($K = 12, M = 10^6$)** bounded sampler (support `[-5.999994, +5.999994]`, variance `1 - 10^-12`, exact discrete excess kurtosis `-0.1000000000002` — explicitly documented as a bounded normal approximation, not a true Gaussian).
  2. **Deterministic Synthetic 252-Session Calendar:** Map Tick `0` to `StartYear-01-01 09:15 IST` (`time.FixedZone`, validating `1900 <= StartYear` and `StartYear + (TotalTicks - 1)/252 <= 9999`) and ticks `1..504` to exact `252` evenly spaced Mon–Fri sessions per simulated Gregorian year (`2025` and `2026`, leap-year safe, zero `time.Now()`), without claiming real NSE/BSE holiday parity.
  3. **Unit-Safe Two-Factor Model in Basis Points & Relative `WHIPSAW` Phase:** Wrap `BasisPoints` and `FactorBeta` in distinct Go types to enforce compile-time unit safety: `R(i,t) = 10^-4 * [mu(i,s,bps) + beta_mkt(i,s)*F_mkt(t,bps) + beta_rate(i,s)*F_rate(t,bps) + sigma_idio(i,s,bps)*Z(i,t)]`, with `WHIPSAW` alternating bias phased relative to entry into the current `WHIPSAW` episode (`(-1)^floor((ticksInRegime-1)/3) * 75 bps`). Model bonds as a simplified synthetic total-return process (not yield-curve/duration pricing). Round each tick price once via `domain.RoundPrice` (`ScalePrice = 4` dp).
  4. **Provable Positivity & Fail-Closed Rounding Guard:** Require 4dp tradable initial prices `>= 10.0000 INR` and constructor check `R_min(s) > -0.90`; if any extreme multi-tick path ever rounds via `RoundPrice` to `<= 0.0000 INR`, fail closed (`ErrGeneratedPriceNonPositive`) with **zero silent clamping**.
  5. **Reassessed Markov State Machine (`M-01`, `R3-01`, `R3-02`, `R4-01`, `R5-01`):** Integer `10,000 bps` row-sum transition matrix (`NORMAL 9935/45/20/0`, `WHIPSAW 600/9250/150/0`, `CRASH 100/300/7100/2500`, `RECOVERY 270/40/40/9650`, `MinDwellTicks = 15`). Every regime resets `ticksInRegime = 0` at entry and executes at least 16 ticks: the first 15 ticks are mandatory and do not sample a transition, after executing tick 16 the generator samples the transition for the next tick, and a self-transition continues the same regime with another transition sample after each subsequent tick (`E[D_s] = 15 + 1/(1 - p_ss)`), yielding stationary occupancy **`76.5926% NORMAL / 10.2430% WHIPSAW / 4.3360% CRASH / 8.8283% RECOVERY`**, conditional `WHIPSAW` pulse mean `+3.832513 bps/session` (`E[J^2|W] = 5625 bps^2`, `Var(J|W) = 5610.3118 bps^2`), second-order theoretical daily log growth **`+1.2773` / `+1.2565` / `+0.6760` / `+2.1894` / `+2.4976` / `+2.3292` / `+2.1059 bps/day`**, and exact 504-tick absorbing-DP hitting probabilities `95.8512%` (leave `NORMAL`), `87.7464%` (`WHIPSAW`), `69.9286%` (`CRASH`), and `95.8512%` (`WHIPSAW` or `CRASH`), while prohibiting direct `NORMAL/WHIPSAW -> RECOVERY` transitions and preserving `RECOVERY -> CRASH` relapse paths (`40 bps`).
  6. **Complete Standalone Generator/Agent/Snapshot Contracts (`M-02`):** Explicitly specify `GeneratorConfig`, `RegimeSchedule` contiguity validation, deterministic presets (`PresetNormalGrowth`, `PresetHighVolWhipsaw`, `PresetSharpCrash`, `PresetFullCycle`), immutable `MarketSnapshot` equality/defensive copying, and `MarketAgent` error contracts (`ErrHorizonComplete`, `ErrTickOutOfRange`).
  7. **Cash Baseline (`UD-008` Resolved) & In-Memory Scope (`UD-009` Deferred to `TASK-010`):** Keep `CASH_INR` at `1.0000 INR` (`0 bps` interest, `Portfolio.Cash` authoritative, exact `INV-04`); `TASK-005` runs purely in memory without PostgreSQL schema/persistence changes (`TASK-010` owns orchestration and future `run_id` migration `00003+`).
- **Rationale:** Guarantees consistent dwell-time math, positive long-run equity compounding under mixed-regime simulation, unambiguous implementation contracts, compile-time unit safety, cross-platform determinism, and fail-closed underflow protection.

---

## 2. Unresolved Decisions (Must Resolve Before Corresponding Phase 1/2 Tasks)

These questions remain open so packaging/submission assumptions are explicitly approved before completion:

1. **`UD-001` — Numeric Representation (`RESOLVED by ADR-009`).**
2. **`UD-002` — Simulation Time Granularity (`RESOLVED by ADR-010`).**
3. **`UD-003` — Go Module Layout (`RESOLVED by ADR-007`).**
4. **`UD-004` — PostgreSQL Concurrency Control Mechanism (`RESOLVED by ADR-015`).**
5. **`UD-005` — Asset Universe & Currency Baseline (`RESOLVED by ADR-011`).**
6. **`UD-006` — One-Command Execution Packaging (`TASK-002` / `TASK-014`):**
   - Foundation `Makefile` + `Dockerfile` + `docker-compose.yml` (now with `PULSE_AUTO_MIGRATE=true` and `PULSE_AUTO_SEED=true`) are scaffolded; final `TASK-014` one-command simulation + invariant verification mode (`make run` vs. `docker compose`) still needs confirmation.
7. **`UD-007` — Exact Campus Coordinator Cutoff & Submission Metadata (`TASK-014`):**
   - Confirm exact submission Sunday date/time (working target: Dec 6, 2026, 5:00 PM IST), candidate full name, roll number, college name, and GitHub repo URL for `SUBMISSION.md`.
8. **`UD-008` — `CASH_INR` Yield Accrual Policy (`RESOLVED by TASK-005 Design Review Round 1`):**
   - Baseline cash interest rate is **`0 bps`** (`Portfolio.Cash` authoritative, `CASH_INR` fixed at `1.0000 INR`, never a tradable position, exact `INV-04` cash conservation `Cash_t = Cash_0 - Buys + Sells - Fees`). Future cash interest requires an explicit cash ledger event rather than appreciating `CASH_INR` price.
9. **`UD-009` — Multi-Run `market_prices` Key Scoping (`DEFERRED to TASK-010`):**
   - `TASK-005` generates immutable snapshots strictly in memory with zero PostgreSQL schema/persistence changes. `TASK-010` owns run orchestration/persistence and will add `run_id` scoping via an additive migration (`00003+`) before supporting concurrent or multi-run historical persistence.
