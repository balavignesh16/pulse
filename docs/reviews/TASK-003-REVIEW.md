# PULSE — Independent TASK-003 Review

> **Reviewer:** Independent QA / verification agent
> **Date:** 2026-12-04
> **Task reviewed:** `TASK-003` — Financial Mathematics and Domain Types
> **Repository root:** `D:\pulse`
> **Verdict:** **PASS WITH FINDINGS**

---

## 1. Verdict & Summary

`TASK-003` is mathematically sound for the required formulas. Position and portfolio valuation, asset and category weights, drift, simple/period/cumulative returns, sample volatility, `sqrt(252)` annualization, maximum drawdown, transaction costs, and `DecimalSqrt` all produce the independently calculated expected values for the worked examples and for additional boundary probes.

All executable Go checks pass:

- `gofmt -l src tests` — clean
- `go mod verify` — all modules verified
- `go vet ./...` — clean
- `go build ./...` — clean
- `go test -count=1 ./...` — all test-bearing packages pass
- `go test -race -count=1 ./...` — passes under WSL Ubuntu with Go 1.24.5 and 64-bit GCC 13.3.0

There are **no critical or high-severity findings**. Two medium findings and six low findings should be resolved or explicitly accepted before the domain layer is frozen into PostgreSQL persistence and consumed by the Risk/Compliance engines:

1. **M-01 (Medium):** `CalculatePortfolioValue` rounds the total once, while `CalculatePositionValue` rounds each position; the two results can disagree by paise. A portfolio ledger that sums rounded position values will not tie to NAV.
2. **M-02 (Medium):** `CalculateCategoryWeights` and `CalculatePortfolioDrift` accept weights above `1`, and `CalculateVolatility` accepts impossible simple returns below `-1`. These are out-of-domain inputs that should fail closed.
3. **L-01 (Low):** Transaction fees are computed from the **rounded** gross notional, causing 1-paisa double-rounding errors, and a positive sub-paisa trade can report gross notional `0.00` while charging the minimum fee.
4. **L-02 (Low):** `DecimalSqrt` is not correctly rounded to its documented 16 decimal places for one adversarial near-tie input.
5. **L-03 (Low):** Drawdown `PeakValue`/`TroughValue` are rounded to 2dp while `MaxDrawdown` is computed from unrounded values, so recomputing MDD from the reported metadata can differ.
6. **L-04 (Low):** Test coverage is 78.9% and several error paths and scale assertions are missing.
7. **L-05 (Low):** Minor validation/API hardening gaps (`NewMoney` accepts negatives, unbounded horizon/ticks/fee rate, empty category input, unused `ScaleFeeRate`, etc.).
8. **L-06 (Low):** Independently rounded weights can sum to `0.999999` rather than exactly `1`, despite the domain-model equation stating an exact sum.

No implementation file, test file, or existing document was modified. Only this review file was added.

---

## 2. Scope & Method

Reviewed:

- `PROJECT_CONTEXT.md`
- `IMPLEMENTATION_STATUS.md`
- `HANDOFF.md`
- `DECISIONS.md` (especially `ADR-009`, `ADR-010`, `ADR-011`)
- `docs/DOMAIN_MODEL.md`
- `docs/TESTING_STRATEGY.md`
- `go.mod`, `go.sum`
- Every source and test file under `src/pkg/domain/`
- Root-level `tests/unit/domain_worked_examples_test.go`
- `src/cmd/pulse`, `src/pkg/config`, `src/pkg/platform/db`, `src/pkg/server`, `tests/smoke` only to the extent needed to run the full repository suite

Method:

1. Read the implementation rather than trusting the handoff claims.
2. Recompute every required formula independently with Python `decimal` at 60–120 digits, plus manual financial arithmetic.
3. Probe boundary and invalid inputs with a temporary Go program (outside production/test files, deleted afterward).
4. Fuzz `DecimalSqrt` against Python `Decimal` over 278 random decimals spanning many magnitudes.
5. Run the required format, module, vet, build, test, coverage, and race commands.
6. Separate mathematical defects, software/design defects, missing tests, and environment limitations.

No production code, test, or existing documentation was changed. The temporary probe directory was removed before the final command run.

---

## 3. Files Reviewed

| File | Purpose |
| :--- | :--- |
| `src/pkg/domain/rounding.go` | Horizon constants, scale constants, `RoundHalfToEven` helpers, `DecimalSqrt` |
| `src/pkg/domain/money.go` | `Currency` (`INR`), `Money`, currency-safe arithmetic |
| `src/pkg/domain/assets.go` | `AssetCategory`, `AssetID`, `Asset`, `DefaultUniverse`, `MarketPrice` |
| `src/pkg/domain/client.go` | `InvestmentObjective`, `RiskProfile`, `Client`, `AllocationWeights`, drift result types |
| `src/pkg/domain/portfolio.go` | `Position`, `Portfolio`, `TradeSide`, `FeeSchedule`, `TradeProposal`, risk/drawdown result types |
| `src/pkg/domain/math.go` | All required financial calculations |
| `src/pkg/domain/domain_test.go` | Package-level unit and edge-case tests |
| `tests/unit/domain_worked_examples_test.go` | Root-suite 8-instrument INR worked scenario |
| `docs/DOMAIN_MODEL.md` | Formula and convention specification |
| `DECISIONS.md` | `ADR-009` decimal/rounding, `ADR-010` horizon/volatility, `ADR-011` universe/currency |
| `docs/TESTING_STRATEGY.md` | Test tiers and invariant expectations |

---

## 4. Toolchain & Test Verification

### 4.1 Format, module, vet, build — PASS

Run from `D:\pulse` with `GOTOOLCHAIN=local`:

- `gofmt -l src tests` produced no output (exit 0).
- `go mod verify` printed `all modules verified` (exit 0).
- `go vet ./...` produced no output (exit 0).
- `go build ./...` produced no output (exit 0).

`go.mod` pins `go 1.24.5`, `github.com/jackc/pgx/v5 v5.7.2`, and `github.com/shopspring/decimal v1.6.0`. This matches `ADR-009` and the handoff.

### 4.2 Uncached tests — PASS

`go test -count=1 ./...` exited 0:

```text
pulse/src/cmd/pulse            [no test files]
pulse/src/pkg/audit            [no test files]
pulse/src/pkg/compliance       [no test files]
pulse/src/pkg/config           ok
pulse/src/pkg/domain           ok
pulse/src/pkg/execution        [no test files]
pulse/src/pkg/market           [no test files]
pulse/src/pkg/platform/db      ok
pulse/src/pkg/platform/logging [no test files]
pulse/src/pkg/portfolio        [no test files]
pulse/src/pkg/risk             [no test files]
pulse/src/pkg/server           ok
pulse/src/pkg/simulation       [no test files]
pulse/tests/smoke              ok
pulse/tests/unit               ok
```

### 4.3 Race tests — PASS under WSL

The Windows host `gcc` is GCC 4.7.2 targeting 32-bit `mingw32`, so the race detector cannot build on the Windows host. Per the project's established workaround, the race suite was run under WSL Ubuntu:

```text
Go:  go1.24.5 linux/amd64
GCC: gcc (Ubuntu 13.3.0-6ubuntu2~24.04.1) 13.3.0
```

Command:

```bash
cd /mnt/d/pulse
GOTOOLCHAIN=local "$HOME"/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.24.5.linux-amd64/bin/go test -race -count=1 ./...
```

All test-bearing packages passed under the race detector (exit 0), including `pulse/src/pkg/domain` and `pulse/tests/unit`. WSL downloaded the already-pinned `shopspring/decimal v1.6.0` into its module cache; no version changed.

### 4.4 Coverage — 78.9% for the domain package

`go test -count=1 -cover ./...` passed. Domain coverage is **78.9% of statements**. Function-level results from `go tool cover -func`:

| Function | Coverage |
| :--- | ---: |
| `CalculatePositionValue` | 62.5% |
| `CalculatePortfolioValue` | 76.5% |
| `CalculateAllocationWeights` | 75.0% |
| `CalculateCategoryWeights` | 73.3% |
| `CalculatePortfolioDrift` | 90.9% |
| `CalculateSimpleReturn` | 100.0% |
| `CalculatePortfolioReturn` | 100.0% |
| `CalculatePeriodReturns` | 88.9% |
| `CalculateVolatility` | 91.3% |
| `CalculateMaxDrawdown` | 100.0% |
| `CalculateTransactionCost` | 86.7% |
| `DecimalSqrt` | 95.7% |
| `Money.NewMoney` | 0.0% |
| `Money.MulDecimal` | 0.0% |
| `Money.Equal` | 0.0% |
| `Money.IsZero` | 0.0% |
| `Position.Validate` | 60.0% |
| `Portfolio.Validate` | 62.5% |
| `FeeSchedule.Validate` | 60.0% |

Other repository packages: `config` 70.8%, `platform/db` 81.8%, `server` 66.7%; packages with no business logic remain at 0% or have no test files. Coverage is evidence of execution, not proof of mathematical correctness.

### 4.5 Zero `float64` — PASS

A repository search for `float32`, `float64`, `math.Sqrt`, and `math.Pow` found only two comment references:

- `src/pkg/domain/rounding.go:84` — comment: “without converting to float64”
- `src/pkg/domain/math.go:309` — comment: “zero-float64 Newton-Raphson square roots”

There is no `float64` in financial arithmetic. All money, prices, quantities, weights, returns, volatility, drawdown, fees, and square roots use `shopspring/decimal`.

---

## 5. Independent Mathematical Verification

All expected values below were calculated independently, not copied from implementation comments or tests. Python `decimal` was used at 60–120 digits where relevant.

### 5.1 Position and portfolio valuation — PASS

| Case | Independent calculation | Observed | Result |
| :--- | :--- | :--- | :--- |
| Position value | `12.5 × 100.25 = 1253.125`; half-even to 2dp → `1253.12` | `1253.12` | PASS |
| Portfolio NAV | cash `20000` + `10 × 5000` + `25 × 1200` = `100000.00` | `100000.00` | PASS |
| 8-asset NAV | `20000 + 15000 + 10000 + 15000 + 10000 + 10000 + 10000 + 10000` = `100000.00` | `100000.00` | PASS |
| Missing price | Held non-zero position without price must error | `ErrMissingMarketPrice` | PASS |
| Zero-quantity position | Skipped; needs no price | Skipped | PASS |
| Currency mismatch | Non-INR price rejected | `ErrInvalidCurrency` (`USD`) | PASS |
| Price-map key mismatch | Key vs `MarketPrice.AssetID` rejected | Error | PASS |
| Zero/negative price | Rejected | Error | PASS |

The 8-asset worked scenario in `tests/unit/domain_worked_examples_test.go:13-68` is arithmetically correct: equity `45000/100000 = 0.45`, bond `35000/100000 = 0.35`, gold `10000/100000 = 0.10`, cash `10000/100000 = 0.10`.

### 5.2 Asset weights, category weights, and drift — PASS (with precision notes)

| Case | Independent calculation | Observed | Result |
| :--- | :--- | :--- | :--- |
| Asset weights | `35000/100000 = 0.35`, `15000/100000 = 0.15`, `30000/100000 = 0.30`, cash `20000/100000 = 0.20` | Same | PASS |
| Category weights | Equity `0.35 + 0.15 = 0.50`, bond `0.30`, gold `0`, cash `0.20` | Same | PASS |
| Drift | Actual `0.65/0.35` vs target `0.60/0.40` → signed `+0.05/-0.05`, max `0.05`, total `0.10` | Same | PASS |
| Missing actual key | Missing actual weight treated as `0`; target `0.40` → signed `-0.40` | Same | PASS |
| Missing target key | Extra actual weight treated against target `0`; `0.10` → signed `+0.10` | Same | PASS |
| Zero total NAV | All cash/positions zero → division-by-zero guard | `ErrZeroPortfolioValue` | PASS |
| Three equal assets | Each `1/3` rounded to 6dp → `0.333333`; sum `0.999999` | `0.999999` | PRECISION NOTE (L-06) |

The weights and drift formulas are correct. The only precision observation is that independent per-weight rounding does not guarantee an exact sum of `1.000000`; it is within the documented 1-bps validation tolerance.

### 5.3 Returns — PASS

| Case | Independent calculation | Observed | Result |
| :--- | :--- | :--- | :--- |
| Simple return | `(105000 − 100000)/100000 = 0.05` | `0.05` | PASS |
| Total loss | `(0 − 100000)/100000 = −1` | `−1` | PASS |
| Repeating decimal | `(4 − 3)/3 = 0.333333...` → 8dp `0.33333333` | `0.33333333` | PASS |
| Period returns | `[100, 110, 99]` → `+0.10`, `−0.10` | `[0.1, −0.1]` | PASS |
| Zero previous | `prev = 0` → division guard | `ErrZeroPreviousValue` | PASS |
| Negative current | `curr = −1` → rejected | Error | PASS |
| Currency mismatch | INR vs USD → rejected | Error | PASS |
| One valuation point | `len < 2` → `ErrInsufficientObservations` | Error | PASS |

The no-external-cash-flow assumption is explicitly documented in `docs/DOMAIN_MODEL.md:129`. These functions are simple holding-period returns, not time-weighted returns; that is correct for the baseline closed-account simulation.

### 5.4 Sample and annualized volatility — PASS

Formula used by the implementation:

```text
mean = (1/N) Σ r_t
σ_period = sqrt( (1/(N−1)) Σ (r_t − mean)^2 )
σ_annual = σ_period × sqrt(252)
```

Independently calculated and observed:

| Return series | Mean | Periodic volatility | Annualized volatility | Result |
| :--- | ---: | ---: | ---: | :--- |
| `[0.01, −0.01, 0.01, −0.01]` | `0` | `0.01154701` | `0.18330303` | PASS |
| `[0.01, 0.02, 0.03]` | `0.02` | `0.01000000` | `0.15874508` | PASS |
| `[0.001, 0.002, −0.001]` | `0.00066667` | `0.00152753` | `0.02424871` | PASS |
| `[0.10, −0.05, 0.02, 0.03, −0.01]` | `0.018` | `0.05540758` | `0.87956808` | PASS |
| Two observations `[0.01, 0.02]` | `0.015` | `0.00707107` | `0.11224972` | PASS |
| Constant `[0.02, 0.02, 0.02]` | `0.02` | `0` | `0` | PASS |

The first case is exactly `0.02/√3 = 0.0115470053837925...`, annualized as `0.02×√84 = 0.183303027798...`; both round to the observed values. The sample `N−1` denominator and `sqrt(252)` convention match `ADR-010` and `docs/DOMAIN_MODEL.md:117`.

### 5.5 Maximum drawdown — PASS

Formula: running peak, `DD_t = (Peak_t − V_t)/Peak_t`, maximum over the ordered series.

| Sequence | Independent expected | Observed | Result |
| :--- | :--- | :--- | :--- |
| `[100000, 120000, 96000, 110000]` | `(120000 − 96000)/120000 = 0.20`, peak idx 1, trough idx 2 | `0.20`, 1, 2 | PASS |
| `[100, 80, 120, 60]` | `0.50`, peak idx 2, trough idx 3 | `0.50`, 2, 3 | PASS |
| `[100, 100, 50]` | `0.50`, peak idx 0, trough idx 2 | `0.50`, 0, 2 | PASS |
| `[100, 50, 100, 50]` | first max `0.50`, peak idx 0, trough idx 1 | `0.50`, 0, 1 | PASS |
| `[100, 90, 95, 85, 105, 100]` | `(100 − 85)/100 = 0.15`; later `(105 − 100)/105 ≈ 0.0476`; max `0.15` | `0.15`, 0, 3 | PASS |
| `[100, 0, 50]` | `1.00`, peak idx 0, trough idx 1 | `1.00`, 0, 1 | PASS |
| `[0.01, 0.005, 0.01, 0.002]` | `(0.01 − 0.002)/0.01 = 0.80`, peak idx 0, trough idx 3 | `0.80`, 0, 3 | PASS |
| Single point | `0`, indices 0/0 | Same | PASS |
| Monotonic growth | `0`, indices 0/0 | Same | PASS |
| Empty series | `ErrInsufficientObservations` | Error | PASS |
| Zero/negative initial | Rejected | Error | PASS |
| Mixed currency / negative later value | Rejected | Error | PASS |

One reporting inconsistency was found for inputs with more than 2 decimal places: `PeakValue` and `TroughValue` are rounded to 2dp while `MaxDrawdown` is computed from full-precision values. See **L-03**.

### 5.6 Transaction costs — PASS for examples, precision finding on rounding

Formula: `GrossNotional = round(q × p)`, `PercentFee = round(GrossNotional × RateBps/10000)`, `Fee = max(PercentFee, MinimumFee)`.

| Case | Independent expected | Observed | Result |
| :--- | :--- | :--- | :--- |
| `q=10`, `p=5000.00`, `10 bps`, min `15.00` | gross `50000.00`, fee `50.00` | `50000`, `50` | PASS |
| `q=0.5`, `p=1000.00`, `10 bps`, min `15.00` | gross `500.00`, percent `0.50` → min `15.00` | `500`, `15` | PASS |
| `q=10`, `p=5000.00`, `0 bps`, min `0` | gross `50000.00`, fee `0` | `50000`, `0` | PASS |
| `q=0.5`, `p=1000.00`, `0 bps`, min `15.00` | gross `500.00`, fee `15.00` | `500`, `15` | PASS |
| Zero/negative quantity | Rejected | Error | PASS |
| Zero/negative unit price | Rejected | Error | PASS |
| Negative rate / negative min fee | Rejected | Error | PASS |
| Invalid fee currency | Rejected | Error | PASS |

Precision finding, independently confirmed:

- Exact notional `50.001` INR at `1 bp`: exact fee `0.0050001` → half-even `0.01` INR. The implementation rounds notional to `50.00`, then fee `0.005` → half-even `0.00` INR.
- Exact notional `149.995` INR at `1 bp`: exact fee `0.0149995` → `0.01` INR; implementation rounds notional to `150.00`, then fee `0.015` → `0.02` INR.
- `q=1`, `p=0.005` INR: gross rounds to `0.00`, but the minimum fee is `15.00` INR, so reported gross notional is zero for a positive trade.

The implementation matches its documented formula, so this is a **precision/specification defect**, not a deviation from the code comment. See **L-01**.

### 5.7 `DecimalSqrt` — PASS for practical values; adversarial tie finding

Independently compared against Python `Decimal.sqrt()` at 16 decimal places:

| Input | Expected 16dp half-even | Observed | Result |
| :--- | :--- | :--- | :--- |
| `2` | `1.4142135623730950` | `1.414213562373095` (trailing zero trimmed) | PASS |
| `3` | `1.7320508075688773` | `1.7320508075688773` | PASS |
| `252` | `15.8745078663875435` | `15.8745078663875435` | PASS |
| `0.0001` | `0.01` | `0.01` | PASS |
| `0.000000000001` | `0.000001` | `0.000001` | PASS |
| `1000000000000` | `1000000` | `1000000` | PASS |
| `123456789.123456789` | `11111.1110661111109694` | `11111.1110661111109694` | PASS |
| `0.25` | `0.5` | `0.5` | PASS |
| `1.21` | `1.1` | `1.1` | PASS |
| `1e-30` | `0.000000000000001` | `0.000000000000001` | PASS |
| `1e30` | `1000000000000000` | `1000000000000000` | PASS |
| `0.9999999999999999` | `0.9999999999999999` | `1` | **FAIL (L-02)** |

The practical annualization value `sqrt(252)` is exactly correct, as are the volatility square roots. A fuzz run of 278 random positive decimals across many magnitudes produced **0 mismatches** against Python at 16dp. The one failure is an adversarial value within `~1e-33` of a 16dp rounding tie; the 20-digit intermediate precision lands on the tie, and half-even rounds up. The error is 1 ulp at 16dp and has no practical effect on 8dp volatility, but the exported function's stated 16dp contract is not absolute. See **L-02**.

### 5.8 Invalid and boundary inputs

| Probe | Observed behavior | Assessment |
| :--- | :--- | :--- |
| `CalculateCategoryWeights({EQ_BROAD: 2.0}, cash=0.5)` | Returns `EQUITY=2`, `CASH=0.5`, no error | **Finding M-02** |
| `CalculatePortfolioDrift(actual={EQ_BROAD: 1.5}, target={EQ_BROAD: 1.0})` | Returns `MaxAbsDrift=0.5`, no error | **Finding M-02** |
| `CalculateVolatility([−2.0, 0.5], 252)` | Returns mean `−0.75`, annualized `28.0624304`, no error | **Finding M-02** |
| `CalculateCategoryWeights(nil, 0, catalog)` | Returns all-zero categories, no error | Low validation gap (L-05) |
| Negative asset/cash weights | Rejected | PASS |
| Missing catalog entry / invalid category | Rejected | PASS |
| Negative actual drift weight | Rejected | PASS |
| Negative portfolio cash | Rejected | PASS |
| Negative position quantity | Rejected | PASS |
| Invalid risk tier / currency / name | Rejected | PASS |
| Client with 1,000,000-tick horizon | Accepted | Low validation gap (L-05) |
| `NewMoney(-5, INR)` | Accepted; negative Money created | Low validation gap (L-05) |
| `Money.MulDecimal(-2)` | Accepted; negative Money created | Low validation gap (L-05) |
| `Money.Sub` producing negative amount | Accepted; negative Money | Documented behavior, not a defect |
| `DecimalSqrt(-0.01)` | `ErrNegativeSquareRoot` | PASS |
| `DecimalSqrt(-0)` | Returns `0`, no error | PASS |

---

## 6. Findings

### Classification Summary

| ID | Severity | Category | Summary |
| :--- | :--- | :--- | :--- |
| M-01 | Medium | Mathematical/design | NAV rounds once; per-position values round individually; results can disagree |
| M-02 | Medium | Software/validation | Weights >1 and returns <−1 are accepted instead of failing closed |
| L-01 | Low | Mathematical precision | Fee computed from rounded gross; 1-paisa double rounding and zero gross possible |
| L-02 | Low | Mathematical precision | `DecimalSqrt` 16dp near-tie misround |
| L-03 | Low | Mathematical/reporting | Drawdown metadata rounded to 2dp while MDD uses full precision |
| L-04 | Low | Test rigor | Coverage/scale/error-path gaps |
| L-05 | Low | Software/API | Minor validation and constructor hardening gaps |
| L-06 | Low | Mathematical representation | Independently rounded weights may sum to `0.999999`, not exactly `1` |

### Critical

None.

### High

None.

### Medium

#### M-01 — Portfolio NAV and per-position valuation use different rounding conventions

**Evidence**

- `src/pkg/domain/math.go:39-43` — `CalculatePositionValue` computes `q × p` and rounds the product to `ScaleMoney` (2dp) immediately.
- `src/pkg/domain/math.go:60-83` — `CalculatePortfolioValue` starts with cash, adds **unrounded** `q × p` products (`math.go:78`), and rounds only the final total (`math.go:80-83`).
- Probe: cash `10.00` INR plus three positions each worth `0.005` INR (e.g., quantity `0.005`, price `1.00`):
  - `CalculatePortfolioValue` = `10.02` INR (`10.015` half-even to 2dp).
  - `cash + Σ CalculatePositionValue` = `10.00` INR (each `0.005` half-even to `0.00`).
  - Difference: `0.02` INR.

**Impact**

The NAV convention (sum exact products, round once) is mathematically more accurate than summing rounded components, but the API gives consumers no reconciliation rule or adjustment line. If TASK-004 persists per-position market values at 2dp and TASK-009/audit sums them against NAV, the books will not tie. The hard invariant `INV-04` in `docs/TESTING_STRATEGY.md:33-37` is about cash and holdings, but the same reconciliation discipline will be expected for NAV reporting. With up to 8 assets, the discrepancy can reach roughly 4 paise per NAV; the principle matters more than the absolute amount.

**Recommendation**

Before TASK-004 finalizes schema and persistence semantics, choose and document one convention:

1. Store unrounded position values and derive NAV from them; or
2. Compute NAV as `cash + Σ round(q × p)` and expose the rounding difference; or
3. Add an explicit `RoundingAdjustment` field to the NAV/ledger result.

Add a regression test using fractional quantities that forces a per-position rounding boundary, and assert the chosen invariant (NAV equals the reconciled sum). Do not silently change the current convention without documenting the trade-off.

#### M-02 — Out-of-domain weights and impossible returns are accepted

**Evidence**

- `src/pkg/domain/math.go:159-180` — `CalculateCategoryWeights` rejects negative cash/asset weights, missing catalog entries, and invalid categories, but does **not** reject weights greater than `1`.
  - Probe: `assetWeights={EQ_BROAD: 2.0}`, `cashWeight=0.5` returns `EQUITY=2`, `CASH=0.5` with no error.
- `src/pkg/domain/math.go:211-216` — `CalculatePortfolioDrift` rejects negative actual weights but does not cap them at `1`.
  - Probe: `actual={EQ_BROAD: 1.5}`, `target={EQ_BROAD: 1.0}` returns `MaxAbsDrift=0.5` with no error.
- `src/pkg/domain/math.go:332-338` — `CalculateVolatility` validates only `len(returns) >= 2` and `periodsPerYear > 0`; it does not require `r_t >= −1`.
  - Probe: returns `[−2.0, 0.5]` produce mean `−0.75`, periodic volatility `1.76776695`, annualized `28.0624304` with no error. A simple return on a non-negative NAV cannot be below `−1`.

**Impact**

These functions are exported domain primitives intended for the Risk, Portfolio, and Compliance engines. A malformed or adversarial input can produce plausible-looking weights/volatility instead of an error, undermining the fail-closed design principle in `PROJECT_CONTEXT.md:94-102`. The current documentation lists narrower invalid-input behavior, so this is partly a specification gap as well as an implementation gap.

**Recommendation**

- Reject any asset weight, cash weight, or actual drift weight outside `[0,1]`.
- Reject simple returns below `−1` in `CalculateVolatility` (or document that callers must validate and add an explicit checked wrapper).
- Consider requiring target/actual weight sums to be within the documented tolerance where the metric depends on a complete allocation.
- Update the doc comments and add table-driven tests for each bound.

### Low

#### L-01 — Transaction fee computed from rounded gross notional (double rounding)

**Evidence**

`src/pkg/domain/math.go:473-479`:

```go
gross := RoundMoney(quantity.Mul(unitPrice.Amount))
rateFraction := schedule.RateBps.DivRound(bpsDivisor, IntermediateDivisionPrecision)
fee := RoundFee(gross.Mul(rateFraction))
```

Independent examples:

| Exact notional | Rate | Exact fee (half-even) | Fee on rounded notional | Result |
| ---: | ---: | ---: | ---: | :--- |
| `50.001` | `1 bp` | `0.01` | `0.00` | 1-paisa undercharge |
| `149.995` | `1 bp` | `0.01` | `0.02` | 1-paisa overcharge |
| `0.005` | `10 bps` | `0.000005 → 0.00` | gross `0.00`; min `15.00` | gross notional zero for positive trade |

**Impact**

The implementation is consistent with the documented formula (`GrossNotional = round(q×p)`, then fee), but it rounds twice. For normal fee rates (at or below 10000 bps), the absolute error is at most one paisa per trade; rates above 100% would amplify it. The minimum fee usually dominates tiny trades. The more serious edge is that `GrossNotional` can be `0.00` while the fee is `15.00`; if TASK-009 uses `GrossNotional` for cash settlement, conservation against `quantity × unitPrice` can be off by a sub-paisa amount. The Portfolio Agent is expected to skip trades whose fee exceeds the drift benefit (`docs/DOMAIN_MODEL.md:88`), but this function does not flag them.

**Recommendation**

Compute the percentage fee from the **exact** `quantity × unitPrice`, then round once. Round gross notional only for reporting, or document that it is the settlement notional. Reject or explicitly flag `gross == 0` with positive quantity and `fee > gross`. Consider enforcing a sane `RateBps` upper bound. Add boundary tests for `50.001 @ 1 bp`, `149.995 @ 1 bp`, and sub-paisa notionals.

#### L-02 — `DecimalSqrt` 16dp near-tie misround

**Evidence**

`src/pkg/domain/rounding.go:113-129` uses `divPrec = IntermediateDivisionPrecision + 4 = 20` and a relative convergence tolerance of `1e-18`.

Probe:

- `DecimalSqrt(0.9999999999999999)` returns `1`.
- True value: `0.999999999999999949999999999999999999875...`.
- Half-even to 16dp: `0.9999999999999999`.

The 20-digit intermediate representation lands on the exact tie `0.99999999999999995000`, so half-even rounds up to `1`. The true value is just below the tie and should round down.

**Impact**

One ulp at 16dp; annualized-volatility impact is around `1e-15`, far below the 8dp output scale. No practical financial effect. It is still a deviation from the function's precision contract and could surprise a caller using `DecimalSqrt` directly near a tie.

**Recommendation**

Increase guard precision (e.g., 24–30 decimal places), tighten the stopping criterion with guard digits, and add near-tie tests. Do not change the practical annualization/volatility results.

#### L-03 — Drawdown metadata is rounded while the metric is not

**Evidence**

- `src/pkg/domain/math.go:424` computes drawdown from full-precision values.
- `src/pkg/domain/math.go:435` rounds `MaxDrawdown` to 8dp.
- `src/pkg/domain/math.go:436-437` rounds `PeakValue` and `TroughValue` to 2dp via `Money.Round()`.

Probe: peak `80.000`, trough `50.001`:

- Exact MDD: `(80.000 − 50.001)/80.000 = 0.37498750`.
- Reported peak/trough: `80.00`, `50.00`.
- Recomputing from reported values: `(80.00 − 50.00)/80.00 = 0.37500000`.

**Impact**

Consumers using `PeakValue`/`TroughValue` to display or reconstruct MDD can get a different 8dp metric. Normal NAV values are already 2dp, so this affects only inputs with more precision. It is a reporting-consistency issue, not a wrong historical maximum.

**Recommendation**

Keep peak/trough at full precision, or report both full-precision and display-rounded values. Alternatively, document that `PeakValue`/`TroughValue` are display-only and `MaxDrawdown` is authoritative. Add a test with >2dp values.

#### L-04 — Test coverage and assertion-strength gaps

**Evidence**

- Total domain statement coverage: **78.9%**.
- Low-coverage functions: `CalculatePositionValue` 62.5%, `CalculatePortfolioValue` 76.5%, `CalculateAllocationWeights` 75.0%, `CalculateCategoryWeights` 73.3%, `Money.NewMoney` 0%, `Money.MulDecimal` 0%, `Money.Equal` 0%, `Money.IsZero` 0%, `Position.Validate` 60.0%, `Portfolio.Validate` 62.5%, `FeeSchedule.Validate` 60.0%.
- `TestRoundingHalfToEvenPolicy` (`src/pkg/domain/domain_test.go:14-36`) uses `decimal.Equal`, which compares numeric value and ignores scale. A regression that returns the same number at 16dp instead of the documented 2/4/6/8dp would still pass.
- The tests do not exercise the reconciliation, double-rounding, out-of-domain-weight, impossible-return, near-tie, or metadata-rounding cases in this review.

**Impact**

The suite proves the happy paths and several guards, but it would not catch the findings above or a future rounding-scale regression. This is a test-rigor gap, not a demonstrated production defect.

**Recommendation**

Add the cases in Section 7. For contract-critical rounding helpers, assert `StringFixed(scale)` or `Exponent()` in addition to numeric equality. Add a domain-level invariant test for the chosen NAV/position reconciliation convention.

#### L-05 — Minor validation/API hardening gaps

| Gap | Evidence | Impact | Recommendation |
| :--- | :--- | :--- | :--- |
| `NewMoney` accepts negative amounts | `src/pkg/domain/money.go:59-67` | A negative Money can be constructed without `ValidateNonNegative` | Reject negative amounts or rename/document as raw constructor; add test |
| `Money.MulDecimal` accepts negative factors | `src/pkg/domain/money.go:159-167` | Scaling by `-2` creates negative Money | Require non-negative factor or document; add test |
| Client horizon unbounded | `src/pkg/domain/client.go:97-99` only checks `> 0` | A 1,000,000-tick horizon is accepted | Reject `> SimulationTotalTicks` or document variable horizons |
| MarketPrice/TradeProposal tick unbounded | `src/pkg/domain/assets.go:112-114`, `src/pkg/domain/portfolio.go:132-134` | Ticks beyond 504 are accepted | Add `<= SimulationTotalTicks` if the simulation is fixed |
| Fee rate unbounded | `src/pkg/domain/portfolio.go:92-99` only rejects negative | `RateBps > 10000` charges more than notional | Enforce a policy upper bound or document |
| Minimum fee >2dp can round below the configured floor | `src/pkg/domain/math.go:476` | `15.005` becomes `15.00` | Require `ScaleMoney` min fee or round up for a fee floor |
| Empty category input returns zeros | `src/pkg/domain/math.go:154-185` | Empty allocation silently yields zero categories | Return an error or document |
| `CASH_INR` position double-counting | `src/pkg/domain/portfolio.go:39-64`, `src/pkg/domain/math.go:162-180` | A cash position plus `cashWeight` could double-count cash in category weights | Reject `CASH_INR` in positions or exclude it explicitly |
| `ScaleFeeRate` unused | `src/pkg/domain/rounding.go:30` | Dead/misleading constant | Remove or use it |
| `RiskMetrics` unpopulated | `src/pkg/domain/portfolio.go:150-157` | Defined but no constructor/function yet | Populate in TASK-007 |

These are hardening items; none produces a wrong result for the documented happy-path inputs.

#### L-06 — Independently rounded weights do not sum exactly to `1`

**Evidence**

`src/pkg/domain/math.go:135-140` rounds each asset weight and the cash weight independently to 6dp. Probe: three equal assets, zero cash:

- Each `1/3` → `0.333333`.
- Sum = `0.999999`, not `1.000000`.

`docs/DOMAIN_MODEL.md:28` states `w_cash + Σ w_i = 1`. `AllocationWeights.Validate` allows a 1-bps tolerance (`src/pkg/domain/client.go:122-124`), so `0.999999` is accepted, and with the 8-asset universe the worst-case deviation is small.

**Impact**

A consumer that expects an exact sum of 1 (for display, compliance equality, or downstream renormalization) sees `0.999999` or `1.000001`. It is within the documented tolerance but not exactly the equation.

**Recommendation**

Either document explicitly that weights sum to 1 within 1 bps, or assign the rounding residual to the largest/cash weight so the reported set sums exactly to `1.000000` at `ScaleWeight`. Add a test for the 3-equal-asset case.

---

## 7. Missing Tests

The existing suite covers the main happy paths and several guards, but the following cases should be added. This list is intentionally specific so it can be turned into table-driven tests.

### 7.1 Rounding and `DecimalSqrt`

- Exact scale assertions for `RoundMoney`, `RoundPrice`, `RoundQuantity`, `RoundWeight`, `RoundMetric`, `RoundFee` using `StringFixed(scale)` or `Exponent()`, not only `Equal`.
- `DecimalSqrt` perfect squares (`4`, `9`, `0.25`, `6.25`), large values (`1e12`, `1e30`), tiny values (`1e-12`, `1e-30`), and near-tie values (`0.9999999999999999`).
- `DecimalSqrt` negative input and negative zero.
- Convergence/guard-digit behavior around 16dp ties.
- `DecimalSqrt` maximum iteration behavior is not directly observable; at least assert practical accuracy.

### 7.2 Valuation

- `CalculatePositionValue` with asset-ID mismatch, invalid/zero price, zero quantity, negative quantity, and invalid currency.
- `CalculatePortfolioValue` with multi-position fractional quantities that force per-position rounding boundaries (the M-01 case).
- Cash-only portfolio with no positions.
- Empty positions map.
- Missing price for a non-zero position vs. zero-quantity position.
- Price-map key mismatch, invalid price currency, zero/negative price.
- Portfolio with negative cash, invalid base currency, position-key mismatch, negative account version.

### 7.3 Weights, category weights, and drift

- Three equal assets: sum `0.999999` (L-06).
- One asset + zero cash: weight `1.000000`.
- Cash-only: cash weight `1.000000`, no asset weights.
- Zero total NAV: `ErrZeroPortfolioValue`.
- Zero-quantity position with and without a price.
- Missing price, price-key mismatch, currency mismatch in `CalculateAllocationWeights`.
- Weight rounding ties.
- `CalculateCategoryWeights` missing catalog, invalid category, negative asset weight, negative cash weight, weight `>1`, cash weight `>1`, empty inputs, `CASH_INR` double-counting.
- `CalculatePortfolioDrift` invalid target (empty, sum != 1, negative, `>1`), negative actual, actual `>1`, missing keys on both sides, multiple simultaneous drifts, cash handling.

### 7.4 Returns

- `CalculateSimpleReturn` with negative previous value, zero/negative current value, currency mismatch, rounding `1/3`, huge/tiny values.
- `CalculatePortfolioReturn` currency mismatch and zero/negative inputs (delegation is tested indirectly, but the cumulative API should have its own cases).
- `CalculatePeriodReturns` with length 0/1, currency mismatch at any point, zero intermediate value, and non-trivial rounding.
- Explicitly document/test the no-external-cash-flow assumption.

### 7.5 Volatility

- Length 0 and 1.
- Zero variance (constant returns).
- Non-zero mean cases.
- Impossible returns `< −1` (M-02).
- Negative/zero `periodsPerYear`.
- Very small and very large variance.
- Two-observation case.
- Scale assertion for 8dp outputs.
- Annualization with a non-252 period (e.g., 12) to prove the parameter is used.

### 7.6 Maximum drawdown

- Empty and single-point series.
- Monotonic growth.
- Equal peaks and repeated drawdowns.
- Recovery followed by a new higher peak.
- Zero trough (`−100%`).
- Multiple drawdowns where the later one is smaller/larger.
- Inputs with >2dp values (metadata rounding, L-03).
- Currency mismatch, negative values, zero/negative initial value.
- Peak/trough index correctness when equal values occur.

### 7.7 Transaction costs

- Exact minimum-fee tie (`percent fee == min fee`).
- Fee rounding ties (`0.005`, `0.015`, `0.025`).
- Rate `0`, min `0`; rate `0`, min positive; min `0`, rate positive.
- Negative rate, negative min fee, invalid currency.
- Zero/negative quantity, zero/negative price.
- Gross notional rounding to zero for a positive trade.
- Double-rounding examples (`50.001 @ 1 bp`, `149.995 @ 1 bp`).
- `RateBps > 10000` policy behavior.
- Minimum fee with >2dp.

### 7.8 Money and domain types

- `NewMoney` negative amount and invalid currency.
- `Money.Add`/`Sub` currency mismatch; `Sub` negative result.
- `Money.MulDecimal` negative factor; `ValidateNonNegative`; `ValidatePositive`; `Equal` mismatch; `IsZero`.
- `Asset.Validate` invalid ID/name/category/currency/risk tier outside `[1,5]`.
- `Client.Validate` empty ID/name, invalid objective/risk/currency, zero/negative horizon.
- `Position.Validate` empty asset ID, negative quantity.
- `Portfolio.Validate` key mismatch, invalid base currency, negative account version, negative cash.
- `AllocationWeights.Validate` empty, negative, `>1`, sum at tolerance boundaries (`0.9999`, `0.9998`, `1.0001`).
- `MarketPrice.Validate` empty ID, negative tick, zero price, invalid currency.
- `TradeProposal.Validate` every field: empty proposal ID, empty idempotency key, empty client, negative tick, empty asset, invalid side, zero/negative quantity, zero/negative/invalid reference price.
- `FeeSchedule.Validate` negative rate, negative min fee, invalid currency, rate upper bound.

### 7.9 Invariant tests to add before persistence

- Chosen NAV vs. per-position reconciliation invariant (M-01).
- Weights sum within the documented tolerance (or exact after residual assignment).
- Drift signed sum and total absolute drift for complete allocations.
- Fee/gross-notional settlement invariant for TASK-009.
- Deterministic repeat of all domain calculations with map-order variation.

---

## 8. Commands Executed and Results

All commands were run from `D:\pulse` unless noted.

| Command | Environment | Result |
| :--- | :--- | :--- |
| `go version` | Windows host | `go version go1.24.5 windows/amd64` |
| `go env CC CGO_ENABLED GOOS GOARCH GOTOOLCHAIN` | Windows host | `gcc`, `1`, `windows`, `amd64`, `auto` |
| `gcc --version` | Windows host | GCC 4.7.2 (32-bit `mingw32`) |
| `gofmt -l src tests` | Windows, `GOTOOLCHAIN=local` | No output (exit 0) |
| `go mod verify` | Windows, `GOTOOLCHAIN=local` | `all modules verified` (exit 0) |
| `go vet ./...` | Windows, `GOTOOLCHAIN=local` | No output (exit 0) |
| `go build ./...` | Windows, `GOTOOLCHAIN=local` | No output (exit 0) |
| `go test -count=1 ./...` | Windows, `GOTOOLCHAIN=local` | All test-bearing packages passed (exit 0) |
| `go test -count=1 -cover ./...` | Windows, `GOTOOLCHAIN=local` | Passed; domain 78.9%, config 70.8%, db 81.8%, server 66.7% |
| `go test -count=1 -coverprofile=<temp> ./src/pkg/domain` + `go tool cover -func` | Windows, `GOTOOLCHAIN=local` | Domain 78.9%; function table in Section 4.4 |
| `go test -race -count=1 ./src/pkg/domain` | Windows, `GOTOOLCHAIN=local`, GCC 4.7.2 | **Build failed**: `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in` (exit 1) — environment limitation |
| `wsl -d Ubuntu -- bash -lc 'cd /mnt/d/pulse && GOTOOLCHAIN=local "$HOME"/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.24.5.linux-amd64/bin/go test -race -count=1 ./...'` | WSL Ubuntu, Go 1.24.5 linux/amd64, GCC 13.3.0 | All test-bearing packages passed under `-race` (exit 0) |
| `wsl ... go version; gcc --version` | WSL Ubuntu | `go1.24.5 linux/amd64`; GCC 13.3.0 |
| `git status --short` | Windows | All files untracked; repository has no commits. No pre-existing file was modified by this review. |

Additional independent probes were run from a temporary `tmp_probe` directory and deleted before the final command run. They were not part of the repository and did not modify production code or tests.

---

## 9. Environment Limitations

1. **Windows race detector unavailable.** The Windows host `gcc` is GCC 4.7.2 targeting 32-bit `mingw32`; `go test -race` cannot build there. This is an environment limitation, not a code defect. The race suite passed under WSL Ubuntu with Go 1.24.5 and 64-bit GCC 13.3.0.
2. **No Docker/PostgreSQL runtime checks performed.** TASK-003 is a pure domain package; no SQL schema, migrations, or database engine exists yet. Docker/Postgres behavior was not needed for this review and was not claimed. Those checks remain for TASK-004 and later.
3. **No Git commit history.** `git status` shows every file untracked and `git log` has no commits. Historical audit of committed contents is therefore impossible. This is a process/freeze risk for TASK-014, not a TASK-003 code defect.
4. **No other environment blockers.** The full Windows test suite, coverage, vet, build, and WSL race suite were executable.

---

## 10. Required Changes Before TASK-004

TASK-003 is complete enough to start TASK-004, but the following should be decided or fixed before NAV/fee persistence and derived values are frozen.

### Must decide before TASK-004 schema/migrations

1. **M-01 — NAV/position rounding convention.** Decide whether NAV or per-position value is authoritative, whether unrounded or 2dp position values are stored, and how the rounding difference is represented. Add the corresponding invariant test. Without this, TASK-004's NAV and position-value columns will encode an ambiguous convention.
2. **L-01 — Transaction cost/notional settlement semantics.** Decide whether `GrossNotional` is the settlement notional or a display value, and compute the percentage fee from the exact `quantity × price` before rounding once. Add boundary tests. This affects TASK-004 fee/execution columns and TASK-009 cash conservation.

### Before TASK-006/007/008 consume the metrics

3. **M-02 — Reject weights outside `[0,1]` and simple returns below `−1`.** The Portfolio/Risk/Compliance agents should receive errors, not plausible-looking invalid metrics. Update doc comments and tests.
4. **L-06 — Document or eliminate weight-sum rounding drift.** Either explicitly document “sum = 1 within 1 bps” or assign the residual so the reported set sums to exactly `1.000000`.
5. **L-04 — Add the missing boundary/error tests**, especially the M-01, M-02, L-01, L-03, and L-06 cases. Add exact-scale assertions for the rounding contract.

### Optional hardening before final freeze

6. **L-02 — Improve `DecimalSqrt` guard precision** and add near-tie tests; practical volatility results are already correct.
7. **L-03 — Make drawdown peak/trough reporting consistent** with the 8dp MDD, or document that they are display-only.
8. **L-05 — Tighten minor validation/APIs** (`NewMoney`, `MulDecimal`, horizon/ticks, fee-rate bound, empty category input, `CASH_INR` positions, unused `ScaleFeeRate`).

No TASK-004 work was started as part of this review.

---

## 11. Positive Observations

- All required TASK-003 functions are present and correctly named; no required formula is missing.
- The financial formulas are correct, including the less obvious `N−1` sample volatility and `sqrt(252)` annualization.
- Money and currency handling is disciplined: only INR is accepted, mismatches are rejected, and no `float64` is used in financial arithmetic.
- `DecimalSqrt` is deterministic and accurate for all practical values (`sqrt(252)`, volatility square roots) and passed a 278-case fuzz comparison against Python `Decimal`.
- Validation covers the important happy-path hazards: negative cash/quantities, zero previous value, missing prices, zero total NAV, negative fees/rates, invalid currencies, and invalid asset categories.
- The domain code is cleanly separated by concern (`money.go`, `assets.go`, `client.go`, `portfolio.go`, `rounding.go`, `math.go`), which will make TASK-004/TASK-005 integration straightforward.
- Tests are table-driven, cover all happy-path calculations and several error guards, and include an end-to-end 8-instrument worked scenario from the root `tests/` tree.
- The implementation and docs agree on the 8-instrument universe, 504-tick horizon, 2/4/6/8 decimal scales, and half-to-even policy.
- The repository remains buildable and all tests pass uncached; the WSL race suite passes.

---

## 12. Technical Interview Explanation

### Why decimal instead of `float64`?

Binary floating point cannot represent most decimal fractions exactly. `0.1 + 0.2` is not exactly `0.3` in `float64`. Across 50 clients × 504 ticks × many trades, those tiny representation errors can become visible paise differences and break deterministic replay. `shopspring/decimal` stores an arbitrary-precision coefficient and base-10 exponent, so `0.01` is exact. The cost is slower arithmetic and more allocation, which is acceptable for this simulation size.

### Why banker's rounding?

Half-to-even avoids the systematic upward bias of “round half up.” Over many positions and ticks, always rounding `0.005` up adds a small positive bias. Half-to-even sends ties to the nearest even digit, so the expected bias is closer to zero. The scale constants (`2` for paisa, `4` for prices, `6` for quantities/weights, `8` for metrics) define exactly where rounding happens.

### How is a position valued, and why does rounding location matter?

A position value is `quantity × price`, then rounded to paisa. A portfolio NAV is cash plus all position values. If you round each position and then sum, each position can lose or gain up to half a paisa. If you sum exact products and round once, the total is more accurate, but it may differ from the sum of the individually rounded position values. Both are defensible; the important engineering decision is to pick one, document it, and make every ledger/report use the same convention. That is M-01.

### What is an asset weight, and what is drift?

A weight is the fraction of NAV in one asset: `w_i = q_i p_i / NAV`. Cash has its own weight. Weights sum to 1 (within rounding tolerance). Drift is `actual weight − target weight`; positive means overweight, negative means underweight. The Portfolio Agent uses drift bands to decide when to rebalance. The implementation computes signed and absolute drift, plus the maximum and total absolute drift, which are useful for threshold checks.

### What is a simple return, and what assumption does it make?

`r_t = (V_t − V_{t−1}) / V_{t−1}`. It measures the percentage change in portfolio value between two observations. This is only a pure investment return if there are no external deposits or withdrawals; the baseline simulation assumes closed accounts, as documented. If deposits/withdrawals are added later, a time-weighted return or cash-flow-adjusted return is needed.

### Why sample volatility with `N−1`, and why `sqrt(252)`?

We estimate volatility from a sample of returns, so Bessel's correction (`N−1`) gives an unbiased variance estimate. Variance scales linearly with time under an IID assumption, so standard deviation scales with the square root of time. With daily returns and 252 trading days per year, annualized volatility is `daily volatility × sqrt(252)`. This is a convention, not a law; it assumes independent, identically distributed returns and no autocorrelation.

### How does the one-pass maximum drawdown algorithm work?

Keep a running peak. For each new value:

- If it is a new high, update the peak.
- Otherwise, compute `(peak − value)/peak` and keep the largest drawdown seen.
- Record the peak/trough indices when a new maximum drawdown is found.

This is `O(n)` time and `O(1)` extra space. It correctly handles recovery and later higher peaks because the running peak resets on new highs. The implementation's formula is standard.

### How are transaction costs modeled?

The gross notional is `quantity × price`. The percentage fee is `notional × rate_bps / 10000`, subject to a minimum fee. The subtlety is rounding: if you round the notional to paisa first, then compute the fee, you round twice. For example, exact notional `50.001` at `1 bp` has an exact fee of `0.0050001` → `0.01`, but rounding the notional to `50.00` first gives `0.005` → `0.00` under half-even. Computing the fee from the exact notional and rounding once is the cleaner financial convention. That is L-01.

### How does `DecimalSqrt` work without `float64`?

Newton-Raphson iteration:

```text
x_{n+1} = (x_n + S/x_n) / 2
```

Starting from a magnitude-aware positive guess, each iteration roughly doubles the number of correct digits. The implementation divides at 20 decimal places and returns 16. For `sqrt(252)` and volatility variances this is more than enough. The one adversarial near-tie (`0.9999999999999999`) shows why guard digits matter when the true value is extremely close to a rounding boundary. Increasing intermediate precision is the standard fix.

### How do you verify financial math independently?

Use exact decimal arithmetic in a second tool (Python's `decimal`, or hand calculation) and compare intermediate values, not just final outputs. Test worked examples, boundary values, rounding ties, zero/negative inputs, currency mismatches, and multi-position cases. Do not trust comments or the implementation's own expected values. Fuzz square roots and rounding functions across magnitudes. Assert scale, not only numeric equality, when the contract specifies decimal places.

### What are the main limitations to mention in an interview?

- No external cash flows in the baseline; simple returns are not time-weighted.
- Volatility assumes IID returns and uses a fixed 252-day annualization.
- Long-only, no leverage, INR-only.
- Rounding conventions must be consistent across valuation, fees, and persistence.
- The domain layer computes; it does not yet enforce portfolio policy or execute trades. Compliance, execution, and audit are later tasks.

---

## 13. Handoff Summary for the Human Project Owner

**Verdict: PASS WITH FINDINGS.** TASK-003 is mathematically correct for the required formulas and all executable checks pass, including the WSL race suite. It is suitable as the basis for TASK-004, but do not freeze NAV/fee persistence semantics until the medium findings are decided.

**What passed independently:**

- All required domain functions exist: position/portfolio valuation, asset/category weights, drift, simple/portfolio/period returns, sample volatility, `sqrt(252)` annualization, maximum drawdown, transaction costs, and `DecimalSqrt`.
- Independent worked examples match: `1253.12` position value, `100000.00` NAV, `0.35/0.15/0.30/0.20` weights, `+0.05/−0.05` drift, `0.05` simple return, `0.01154701/0.18330303` volatility, `0.20` drawdown, `50000/50` transaction cost.
- `gofmt`, `go mod verify`, `go vet`, `go build`, and `go test -count=1 ./...` all pass on Windows with `GOTOOLCHAIN=local`.
- `go test -race -count=1 ./...` passes under WSL Ubuntu with Go 1.24.5 and GCC 13.3.0.
- No `float64` exists in financial arithmetic.

**What is not verified:**

- Docker/PostgreSQL runtime behavior is not applicable to TASK-003 and was not claimed. It remains for TASK-004+.
- The Windows race detector cannot build with the host's 32-bit GCC; WSL was used instead.
- The repository still has no Git commits, so historical commit contents cannot be audited.

**Main findings to address next:**

1. **M-01 (Medium):** Decide and test the NAV vs. per-position rounding convention before TASK-004 persistence.
2. **M-02 (Medium):** Reject weights outside `[0,1]` and impossible simple returns below `−1` before the Risk/Compliance agents consume these metrics.
3. **L-01 (Low):** Compute transaction fees from the exact notional before rounding, and handle zero-gross/min-fee edge cases.
4. **L-04/L-06 (Low):** Add the missing boundary tests and decide whether weights should sum exactly to `1` or only within 1 bps.

**Then proceed:**

- Start **TASK-004: PostgreSQL Schema, Migrations & 50-Client Generator** only after the M-01/L-01 persistence semantics are agreed.
- Add the Section 7 tests as part of TASK-011; add the finding-specific tests now so regressions are caught early.
- Do not start TASK-004 as part of this review; no production code, tests, or existing documentation were modified.
