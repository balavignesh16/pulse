# PULSE — Independent TASK-003 Re-Review After Corrections

> **Reviewer:** Independent QA / verification agent
> **Date:** 2026-12-04
> **Task reviewed:** `TASK-003` — Financial Mathematics and Domain Types (Correction Pass)
> **Repository root:** `D:\pulse`
> **Original review:** `docs/reviews/TASK-003-REVIEW.md` (PASS WITH FINDINGS)
> **Verdict:** **PASS WITH FINDINGS (low-severity residual only)**

---

## 1. Verdict & Summary

The correction pass resolves **both original Medium findings (`M-01`, `M-02`)** and all six Low findings in substance. No new Critical or High severity defect was found. The remaining items are Low severity: one adversarial `DecimalSqrt` 1-ulp precision limit, one tolerance-boundary documentation nuance, residual error-path test gaps, and repository housekeeping. None of them blocks `TASK-004`.

This meets the stated PASS gate:

- All original Medium findings are resolved.
- No newly discovered Critical or High severity defect.
- All executable checks pass, including the WSL race suite.
- Domain coverage is independently confirmed at **93.7%**.
- No production code, test, or existing documentation was modified by this review.
- Only this review file was added.

### Finding status at a glance

| ID | Original severity | Claimed resolution | Independent status |
| :--- | :--- | :--- | :--- |
| `M-01` | Medium | Canonical NAV + exact position valuation | **RESOLVED** |
| `M-02` | Medium | Fail-closed weight/return bounds | **RESOLVED** |
| `L-01` | Low | Single-rounding fee from exact notional | **RESOLVED** |
| `L-02` | Low | Deep-guard `DecimalSqrt` near-tie fix | **RESOLVED for reported case; residual 1-ulp limit** |
| `L-03` | Low | Full-precision drawdown peak/trough | **RESOLVED** |
| `L-04` | Low | Coverage / scale assertions | **SUBSTANTIALLY RESOLVED (93.7%); residual test gaps** |
| `L-05` | Low | Domain/API hardening | **RESOLVED** (RiskMetrics deferred to TASK-007) |
| `L-06` | Low | Documented 1-bps weight tolerance | **RESOLVED; tolerance-boundary note** |

### Commands actually run

- `gofmt -l src tests` — clean (exit 0)
- `go mod verify` — `all modules verified` (exit 0)
- `go vet ./...` — clean (exit 0)
- `go build ./...` — clean (exit 0)
- `go test -count=1 ./...` — all test-bearing packages pass (exit 0)
- `go test -count=1 -cover ./...` — domain **93.7%** (exit 0)
- `go test -count=1 -v ./src/pkg/domain` — all 12 test functions/subtests pass
- `go test -race -count=1 ./...` — **passes under WSL Ubuntu** with Go 1.24.5 and GCC 13.3.0 (exit 0)
- Windows host `-race` — fails to build with `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in` (32-bit MinGW GCC 4.7.2); environment limitation, not a code defect

---

## 2. Scope & Method

Read and inspected:

- `docs/reviews/TASK-003-REVIEW.md` (original findings)
- `PROJECT_CONTEXT.md`, `IMPLEMENTATION_STATUS.md`, `HANDOFF.md`
- `DECISIONS.md` (`ADR-009`, `ADR-010`, `ADR-011`, `ADR-012`, `ADR-013`)
- `docs/DOMAIN_MODEL.md`, `docs/TESTING_STRATEGY.md`
- Every source and test file under `src/pkg/domain/`
- `tests/unit/domain_worked_examples_test.go`
- `go.mod`, `go.sum`

Method:

1. Read the current implementation directly; did not rely on the correction report.
2. Recomputed every corrected formula independently with Python `decimal` at 240–300 digits where needed.
3. Ran a temporary Go probe outside the production/test tree for boundary and regression cases; removed it before the final check.
4. Fuzzed `DecimalSqrt` against Python `Decimal` at 16-decimal half-even rounding.
5. Ran format, module, vet, build, test, coverage, and race checks.
6. Separated mathematical defects, software/design defects, missing tests, and environment limitations.

No production code, test, or existing documentation was changed. The temporary probe directory was deleted, and the only new repository file is this review.

---

## 3. Finding-by-Finding Verification

### 3.1 `M-01` — NAV reconciliation — **RESOLVED**

**Implementation**

- `src/pkg/domain/math.go:32-46` — `CalculatePositionValueExact` returns the unrounded product `pos.Quantity * price.Price.Amount`, tagged with the price currency. It validates the position, the price, and the asset-ID match. It performs no rounding.
- `src/pkg/domain/math.go:62-68` — `CalculatePositionValue` delegates to the exact function and applies `Money.Round()` only for display/single-position settlement.
- `src/pkg/domain/math.go:83-112` — `CalculatePortfolioValue` starts from settled cash (`math.go:87`), adds every **unrounded** exact position value (`math.go:102-107`), and rounds once at the canonical boundary (`math.go:108-111`).
- `src/pkg/domain/domain_test.go:294-382` — the `M-01` regression test asserts canonical NAV, exact-sum reconciliation, and the deliberately divergent display sum.

**Independent calculation and probe**

Cash `10.00` INR plus three positions of `0.005` units at `1.00` INR each:

| Quantity | Exact position value | Display value (`RoundMoney`) |
| :--- | ---: | ---: |
| `0.005` | `0.005` | `0.00` |
| `0.005` | `0.005` | `0.00` |
| `0.005` | `0.005` | `0.00` |

- Exact sum: `10.00 + 0.015 = 10.015`.
- Canonical NAV: `RoundHalfToEven(10.015, 2) = 10.02` INR. **Observed: `10.02`.**
- Exact-sum reconciliation: `RoundMoney(10.015) = 10.02`, equal to canonical NAV. **Observed: equal.**
- Display sum: `10.00 + 0.00 + 0.00 + 0.00 = 10.00` INR. **Observed: `10.00`.**
- Zero-quantity position with no price: skipped, no error. **Observed: NAV `10.00`, no error.**

**Documentation**

- `docs/DOMAIN_MODEL.md:117-119` explicitly distinguishes canonical NAV (exact `q_i * p_i`, rounded once) from `CalculatePositionValue` display/settlement values, and warns that persistence/reconciliation must not sum 2dp display values.
- `DECISIONS.md:83-90` (`ADR-012` item 1) records the canonical NAV decision.
- Doc comments at `math.go:50-54`, `math.go:72-82`, and `math.go:116-132` state the convention and the independence of the two rounding locations.

**Conclusion:** The original medium finding is resolved. The canonical NAV is now mathematically well-defined, documented, and regression-tested. The display sum differing by `0.02` INR is intentional and explicitly documented.

---

### 3.2 `M-02` — Weight and return validation — **RESOLVED**

**Implementation and independent probes**

| Check | Code | Probe input | Observed |
| :--- | :--- | :--- | :--- |
| Individual asset weight `> 1` | `math.go:246-248`; `client.go:117-119` | `{EQ_BROAD: 2.0}`, cash `0.5` | Rejected: `weight ... must be in [0, 1]` |
| Cash weight `> 1` | `math.go:230-232` | cash `1.5` | Rejected: `cash weight ... must be in [0, 1]` |
| Negative cash weight | `math.go:230-232` | cash `-0.1` | Rejected |
| Negative asset weight | `math.go:246-248` | `{EQ_BROAD: -0.1}`, cash `1.1` | Rejected |
| Total sum outside tolerance | `math.go:260-262`; `client.go:122-124` | total `0.99989` | Rejected |
| Lower tolerance boundary | `math.go:260-262` | total `0.9999` | Accepted |
| Upper tolerance boundary | `math.go:260-262` | total `1.0001` | Accepted |
| Individual weight `1.00005` with total inside tolerance | `math.go:246-248` | `{EQ_BROAD: 1.00005}` | Rejected (the tolerance cannot hide an individual `>1` weight) |
| Drift actual weight `> 1` | `math.go:289-294` | actual `1.5` | Rejected |
| Drift actual negative | `math.go:289-294` | actual `-0.1` | Rejected |
| Drift actual incomplete | `math.go:289-294` | actual sum `0.5` | Rejected |
| Drift actual empty | `client.go:109-111` via `math.go:292` | empty map | Rejected |
| Volatility simple return `< -1` | `math.go:431-436` | `[-2.0, 0.5]` | Rejected |
| Volatility return `-1.000001` | `math.go:431-436` | `[-1.000001, 0.1]` | Rejected |
| Volatility boundary `-1` | `math.go:431-436` | `[-1, 1.5]` | Accepted |
| Positive return `> 1` | `math.go:431-436` | `[0.1, 1.5]` | Accepted; annualized `15.71496102` |
| Non-positive annualization | `math.go:426-428` | `periodsPerYear = 0` | Rejected |
| `CombineWeightsWithCash` bounds | `math.go:187-200` | cash `1.2`; weight `1.2`; `CASH_INR` key | Rejected |
| `CombineWeightsWithCash` total | `math.go:204-206` | `{EQ_BROAD:0.4}`, cash `0.4` | Rejected |

The validators now fail closed on out-of-domain inputs while still allowing positive returns above `1`, which is correct for long-only accounts with large gains (`docs/DOMAIN_MODEL.md:128`; `DECISIONS.md:96`).

**Documentation**

- `DECISIONS.md:92-97` (`ADR-013`) records the fail-closed bounds and the intentional exceptions (signed `Money`, variable horizons/ticks, positive returns `>1`).
- `docs/DOMAIN_MODEL.md:120-123` and `126-129` document the weight and return bounds.

**Tests**

- `src/pkg/domain/domain_test.go:384-518` covers category-weight and drift rejection cases.
- `src/pkg/domain/domain_test.go:520-599` covers volatility rejection, the `-1` boundary, positive returns `>1`, and non-positive annualization.

**Conclusion:** The original medium finding is resolved. All related public helpers (`AllocationWeights.Validate`, `CombineWeightsWithCash`, `CalculateCategoryWeights`, `CalculatePortfolioDrift`, `CalculateVolatility`) enforce consistent bounds.

---

### 3.3 `L-01` — Transaction costs — **RESOLVED**

**Implementation**

`src/pkg/domain/math.go:564-596`:

- `exactNotional := quantity.Mul(unitPrice.Amount)` at `math.go:578` — unrounded.
- `grossRounded := RoundMoney(exactNotional)` at `math.go:579` — settlement/reporting value only.
- Zero-settlement guard at `math.go:580-582` returns `ErrZeroSettlementNotional`.
- Percentage fee uses `exactNotional.Mul(rateFraction)` at `math.go:584-585` — **not** the rounded gross.
- Minimum fee is applied before the final rounding at `math.go:586-588`.
- Exactly one final fee rounding at `math.go:589` via `RoundFee`.

`src/pkg/domain/portfolio.go:88-107` bounds `RateBps` to `[0, 10000]` and requires `MinimumFee` to be non-negative at `ScaleMoney` precision. `src/pkg/domain/rounding.go:35-36` defines `MaxFeeRateBps = 10000`.

**Independent calculations and probe**

| Case | Exact notional | Gross (rounded) | Expected fee (half-even) | Observed fee |
| :--- | ---: | ---: | ---: | ---: |
| `50.001 @ 1 bp` | `50.001` | `50.00` | `0.0050001 → 0.01` | `0.01` |
| `149.995 @ 1 bp` | `149.995` | `150.00` | `0.0149995 → 0.01` | `0.01` |
| `0.005 @ 10 bps`, min `15.00` | `0.005` | `0.00` | reject | `ErrZeroSettlementNotional` |
| `0.006 @ 10 bps`, min `15.00` | `0.006` | `0.01` | `15.00` (minimum) | `15.00` |
| `15 × 1000 @ 10 bps`, min `15.00` | `15000` | `15000.00` | `15.00` (tie with minimum) | `15.00` |
| `0.5 × 1000 @ 10 bps`, min `15.00` | `500` | `500.00` | `15.00` (minimum) | `15.00` |
| `10 × 5000 @ 10 bps`, min `15.00` | `50000` | `50000.00` | `50.00` | `50.00` |
| `0.015 @ 10000 bps` | `0.015` | `0.02` | `0.02` | `0.02` |
| `0.025 @ 10000 bps` | `0.025` | `0.02` | `0.02` | `0.02` |

The `50.001 @ 1 bp` and `149.995 @ 1 bp` cases specifically prove the old double-rounding defect is gone: the percentage fee is computed from the exact notional, not from the rounded gross.

**Validation**

| Condition | Observed |
| :--- | :--- |
| `RateBps = 10000` | Accepted |
| `RateBps = 10001` | Rejected |
| `RateBps = -1` | Rejected |
| `MinimumFee = 15.005` | Rejected (not at `ScaleMoney`) |
| `MinimumFee = 15.01` | Accepted |
| Zero quantity / negative price | Rejected |

**Tests:** `src/pkg/domain/domain_test.go:724-799` covers the large order, minimum-fee tie, minimum floor, both double-rounding cases, sub-paisa rejection, invalid schedules, zero quantity, and negative price.

**Conclusion:** The original low finding is resolved. The fee is based on the exact notional and rounded once; sub-paisa settlements fail closed; the minimum fee is applied before the final rounding and is itself constrained to `ScaleMoney`.

---

### 3.4 `L-02` — `DecimalSqrt` — **RESOLVED for the reported case; residual low-severity limit**

**Implementation**

`src/pkg/domain/rounding.go:100-146`:

- Zero, one, and negative inputs are handled explicitly (`rounding.go:101-109`).
- Magnitude-aware initial guess (`rounding.go:111-117`).
- At least 44 guard decimal places, scaled for tiny values (`rounding.go:119-125`).
- Convergence tolerance `1e-36 * |x|`, plus a stabilized-ULP break after 8 iterations (`rounding.go:127-144`).
- Final result rounded to `IntermediateDivisionPrecision` (16) via `RoundBank` (`rounding.go:145`).

**Independent reference checks**

| Input | Correct 16dp half-even | Observed |
| :--- | :--- | :--- |
| `0` | `0.0000000000000000` | `0.0000000000000000` |
| `-0` | `0.0000000000000000` | `0.0000000000000000` |
| `-0.01` | error | `ErrNegativeSquareRoot` |
| `0.25` | `0.5000000000000000` | `0.5000000000000000` |
| `6.25` | `2.5000000000000000` | `2.5000000000000000` |
| `2` | `1.4142135623730950` | `1.4142135623730950` |
| `3` | `1.7320508075688773` | `1.7320508075688773` |
| `252` | `15.8745078663875435` | `15.8745078663875435` |
| `1e-30` | `0.0000000000000010` | `0.0000000000000010` |
| `1e30` | `1000000000000000.0000000000000000` | `1000000000000000.0000000000000000` |
| `0.9999999999999999` | `0.9999999999999999` | `0.9999999999999999` |
| `1.0000000000000001` | `1.0000000000000000` | `1.0000000000000000` |
| `123456789.123456789` | `11111.1110661111109694` | `11111.1110661111109694` |

**Fuzz comparison**

- **518 practical/reference cases** (deterministic edges, 400 random values across exponents `-45..45`, and 100 near-perfect-square values) compared against Python `Decimal.sqrt()` at 240–300 digits, quantized to 16dp half-even: **0 mismatches**.
- **48 adversarial tie cases** (six 16dp ties × eight deltas at `±1e-45 … ±1e-70`): **16 mismatches**, all 1 ulp at 16dp.

Representative residual case:

- Input: `(0.12345678901234555 − 1e-45)²`.
- True root: `0.123456789012345549999...`.
- Correct 16dp half-even: `0.1234567890123455`.
- Observed: `0.1234567890123456`.

This occurs when the true root is on the opposite side of an exact 16dp half-even tie from the tie value itself, and the offset is below the ~44-digit guard resolution. The 44-digit guard was chosen to fix the originally reported `0.9999999999999999` case, and it does. The practical `sqrt(252)` and volatility square roots are exactly correct.

**Convergence and error behavior**

- Negative input returns `ErrNegativeSquareRoot`; zero and negative zero return `0`.
- The maximum iteration count is 128, with two clean break conditions. No probe failed to converge.
- The function has no explicit non-convergence sentinel. For positive decimals, Newton-Raphson doubles correct digits per iteration; 128 iterations is far beyond what 44 guard digits require. The missing sentinel is a design observation, not a demonstrated defect.
- The stabilized-ULP branch (`rounding.go:140-141`) and the non-positive-initial-guess branch (`rounding.go:115-117`) are not covered by the checked-in tests. The non-positive guess branch is effectively unreachable for `decimal.New(1, exponent)`; the ULP branch is exercised by broad fuzzing but not by the test suite.

**Severity and impact:** Low. The error is `1e-16` absolute at the square-root level; annualized volatility is printed at 8dp, so the visible financial result is unaffected. No medium/high defect.

**Recommendation:** Either (a) document that `DecimalSqrt` is accurate to 16dp for inputs within the 44-digit guard precision and is not guaranteed to be correctly rounded for arbitrary higher-precision near-tie inputs, or (b) raise guard precision to 60–80 digits / use a correctly-rounded square root if strict 16dp correctness for arbitrary inputs is a hard contract. Add the adversarial tie cases to the suite or as a documented limitation. This is not a TASK-004 blocker.

---

### 3.5 `L-03` — Drawdown metadata — **RESOLVED**

**Implementation**

- `src/pkg/domain/math.go:501-505` stores `bestPeak`, `bestTrough`, and their indices.
- `src/pkg/domain/math.go:524-528` updates them only when a strictly larger drawdown is found.
- `src/pkg/domain/math.go:532-538` returns the **unrounded** peak/trough `Money` values; only `MaxDrawdown` is rounded to 8dp.
- `src/pkg/domain/portfolio.go:181-189` documents `PeakValue`/`TroughValue` as full-precision values matching the exact calculation.

**Independent probe and recomputation**

| Sequence (INR) | MaxDrawdown | Peak / Trough (indices) | Recompute `(P−T)/P` rounded 8dp |
| :--- | ---: | :--- | ---: |
| `[80.000, 50.001]` | `0.37498750` | `80.000` / `50.001` (0,1) | `0.37498750` |
| `[100, 80, 120, 60]` | `0.50000000` | `120` / `60` (2,3) | `0.50000000` |
| `[100, 100, 50]` | `0.50000000` | `100` / `50` (0,2) | `0.50000000` |
| `[100, 50, 100, 50]` | `0.50000000` | `100` / `50` (0,1) — first maximum retained | `0.50000000` |
| `[100, 90, 95, 85, 105, 100]` | `0.15000000` | `100` / `85` (0,3) | `0.15000000` |
| `[100, 0, 50]` | `1.00000000` | `100` / `0` (0,1) | `1.00000000` |
| `[0.01, 0.005, 0.01, 0.002]` | `0.80000000` | `0.01` / `0.002` (0,3) | `0.80000000` |
| `[100]` | `0.00000000` | `100` / `100` (0,0) | `0.00000000` |
| `[100, 105, 112]` | `0.00000000` | `100` / `100` (0,0) | `0.00000000` |
| `[100, 50, 100, 60]` | `0.50000000` | `100` / `50` (0,1) — later equal maximum retained first | `0.50000000` |

The original metadata-rounding mismatch is gone: the `80.000` / `50.001` case now returns the exact inputs, so recomputing the metric reproduces `0.37498750` rather than `0.37500000`.

**Tests:** `src/pkg/domain/domain_test.go:601-722` includes the worked 20% case, the high-precision `80.000`/`50.001` case, recovery/deeper second drawdown, zero trough, monotonic growth, single point, empty series, and the recompute invariant.

**Conclusion:** Resolved. One semantic note: ties keep the **first** maximum drawdown, which is a defensible convention and is consistent across indices and metadata.

---

### 3.6 `L-04` — Coverage and tests — **SUBSTANTIALLY RESOLVED; residual gaps**

**Coverage independently confirmed**

`go test -count=1 -cover ./...` reports **`pulse/src/pkg/domain 93.7%`** — matching the claimed 93.7%. Function-level coverage from `go tool cover -func`:

| Function | Coverage |
| :--- | ---: |
| `CalculatePositionValueExact` | 71.4% |
| `CalculatePositionValue` | 100.0% |
| `CalculatePortfolioValue` | 77.8% |
| `CalculateAllocationWeights` | 75.0% |
| `CombineWeightsWithCash` | 93.3% |
| `CalculateCategoryWeights` | 95.7% |
| `CalculatePortfolioDrift` | 100.0% |
| `CalculateSimpleReturn` | 100.0% |
| `CalculatePortfolioReturn` | 100.0% |
| `CalculatePeriodReturns` | 100.0% |
| `CalculateVolatility` | 92.0% |
| `CalculateMaxDrawdown` | 100.0% |
| `CalculateTransactionCost` | 94.4% |
| `DecimalSqrt` | 92.6% |
| `Money.NewMoney` | 100.0% |
| `Money.NewNonNegativeMoney` | 83.3% |
| `Money.MulDecimal` | 66.7% |
| `Money.MulNonNegativeDecimal` | 80.0% |
| `Money.Equal` | 100.0% |
| `Money.IsZero` | 100.0% |
| `Position.Validate` | 100.0% |
| `Portfolio.Validate` | 100.0% |
| `FeeSchedule.Validate` | 100.0% |

No public function is at 0% coverage. The lowest are `Money.MulDecimal` (66.7%), `CalculatePositionValueExact` (71.4%), `CalculateAllocationWeights` (75.0%), and `CalculatePortfolioValue` (77.8%).

**Assertion quality**

- `src/pkg/domain/domain_test.go:14-22` defines `assertScaleAndValue`, which checks both the decimal exponent (`got.Exponent() < -scale` fails) and the exact `StringFixed(scale)` value. This is a real scale assertion, not merely numeric equality.
- Rounding tests (`domain_test.go:24-45`) cover all six public rounding helpers and both tie directions.
- `DecimalSqrt` (`domain_test.go:47-92`) checks exponent bound and numeric equality across zero, negative zero, negative, perfect squares, near-one, tiny, large, and `sqrt(252)`.
- M-01, M-02, L-01, L-03, L-05, and L-06 regressions are table-driven and assert exact values/indices.
- `tests/unit/domain_worked_examples_test.go:14-89` verifies the 8-instrument INR scenario, category weights, drift against self, and deterministic repeat.

**Remaining untested error paths (from the coverage profile)**

| File:line | Branch not covered |
| :--- | :--- |
| `src/pkg/domain/math.go:33-35` | `CalculatePositionValueExact`: invalid position |
| `src/pkg/domain/math.go:36-38` | `CalculatePositionValueExact`: invalid price |
| `src/pkg/domain/math.go:84-86` | `CalculatePortfolioValue`: invalid portfolio |
| `src/pkg/domain/math.go:89-90` | `CalculatePortfolioValue`: zero-quantity skip |
| `src/pkg/domain/math.go:99-101` | `CalculatePortfolioValue`: price currency mismatch |
| `src/pkg/domain/math.go:103-105` | `CalculatePortfolioValue`: exact valuation error path |
| `src/pkg/domain/math.go:134-136` | `CalculateAllocationWeights`: invalid portfolio |
| `src/pkg/domain/math.go:141-143` | `CalculateAllocationWeights`: zero-quantity skip |
| `src/pkg/domain/math.go:146-148` | `CalculateAllocationWeights`: missing price |
| `src/pkg/domain/math.go:149-151` | `CalculateAllocationWeights`: price-key mismatch |
| `src/pkg/domain/math.go:152-154` | `CalculateAllocationWeights`: price currency mismatch |
| `src/pkg/domain/math.go:156-158` | `CalculateAllocationWeights`: exact valuation error path |
| `src/pkg/domain/math.go:192-194` | `CombineWeightsWithCash`: empty asset ID |
| `src/pkg/domain/math.go:253-255` | `CalculateCategoryWeights`: invalid catalog category |
| `src/pkg/domain/math.go:450-452`, `454-456` | `CalculateVolatility`: `DecimalSqrt` error wrapping (effectively unreachable for non-negative variance) |
| `src/pkg/domain/math.go:574-576` | `CalculateTransactionCost`: unit-price/fee currency mismatch |
| `src/pkg/domain/money.go:38-40` | `EnsureSameCurrency`: invalid first currency |
| `src/pkg/domain/money.go:44-46` | `EnsureSameCurrency`: valid but different currencies (unreachable with INR-only validation) |
| `src/pkg/domain/money.go:84` | `NewNonNegativeMoney`: success return |
| `src/pkg/domain/money.go:101` | `INRFromString`: success return |
| `src/pkg/domain/money.go:180-182` | `MulDecimal`: invalid currency |
| `src/pkg/domain/money.go:197-200` | `MulNonNegativeDecimal`: success return |
| `src/pkg/domain/rounding.go:115-117` | `DecimalSqrt`: non-positive initial guess (effectively unreachable) |
| `src/pkg/domain/rounding.go:140-141` | `DecimalSqrt`: stabilized-ULP break |

**Assessment:** The coverage improvement from 78.9% to 93.7% is real, and the tests now assert scale and exact values. The remaining gaps are error-path and edge-case tests, not missing public functions. This is a **Low** residual test-rigor item, not a blocker.

---

### 3.7 `L-05` — Domain/API hardening — **RESOLVED**

| Original gap | Current implementation | Decision documented | Independent probe |
| :--- | :--- | :--- | :--- |
| `NewMoney` accepts negatives | `money.go:62-73` keeps `NewMoney` signed by design; `money.go:75-85` adds `NewNonNegativeMoney` | `money.go:50-56`, `62-64`; `DECISIONS.md:96` | `NewMoney(-50.25)` succeeds; `NewNonNegativeMoney(-1)` rejected |
| `MulDecimal` accepts negative factors | `money.go:176-187` keeps signed scaling; `money.go:189-201` adds `MulNonNegativeDecimal` | `money.go:176-178`; `DECISIONS.md:96` | `MulDecimal(-2) = -200`; `MulNonNegativeDecimal(-0.5)` rejected |
| Non-negative helpers | `money.go:75-85`, `109-129` (`ValidateNonNegative`, `ValidatePositive`) | Doc comments | Zero/negative rejected by `ValidatePositive` |
| Client horizon unbounded | `client.go:97-99` requires `> 0`; variable horizons intentionally allowed | `client.go` doc; `ADR-013:96`; `DOMAIN_MODEL.md:127` | `0`/`-1` rejected; `1`, `504`, `1,000,000` accepted |
| Market/proposal ticks unbounded | `assets.go:112-114`, `portfolio.go:141-143` require `>= 0`; variable ticks intentionally allowed | `portfolio.go:117`; `ADR-013:96`; `DOMAIN_MODEL.md:127` | Tick `-1` rejected; `0` and `1,000,000` accepted |
| Fee rate unbounded | `rounding.go:35-36` `MaxFeeRateBps = 10000`; `portfolio.go:97-99` enforces `[0, 10000]` | `ADR-013:97` | `10000` accepted; `10001` and `-1` rejected |
| Minimum fee >2dp | `portfolio.go:100-105` requires `MinimumFee.Amount == RoundMoney(MinimumFee.Amount)` | `ADR-013:97` | `15.005` rejected; `15.01` accepted |
| Empty category input | `math.go:227-229` rejects `len(assetWeights)==0 && cashWeight==0` | `ADR-013:97` | Error observed |
| `CASH_INR` double-counting | `portfolio.go:23-25` rejects in `Position`; `math.go:242-245` rejects in `assetWeights`; `portfolio.go:147-149` rejects in `TradeProposal` | `ADR-013:97`; `DOMAIN_MODEL.md:122` | `Position{CASH_INR}` rejected; `assetWeights{CASH_INR}` rejected |
| `ScaleFeeRate` unused | Removed; repository search finds no `ScaleFeeRate` | `ADR-013:97`; `HANDOFF.md:25` | No references remain |
| `RiskMetrics` unpopulated | Still defined at `portfolio.go:162-170`, explicitly deferred to TASK-007 (`portfolio.go:163`) | `HANDOFF.md`/roadmap | Expected; not a TASK-003 defect |

**Conclusion:** Every original `L-05` item is either implemented and documented or intentionally deferred to its planned task. The restrictions are intentional, consistent, and fail closed.

---

### 3.8 `L-06` — Weight rounding — **RESOLVED; tolerance-boundary note**

**Implementation**

- `src/pkg/domain/math.go:167-173` computes each weight at 16-digit division precision and rounds each independently to `ScaleWeight` (6dp).
- `src/pkg/domain/rounding.go:49` defines `weightSumTol = 0.0001` (1 bps).
- `src/pkg/domain/client.go:122-124` validates `|sum − 1| <= 0.0001`.
- `docs/DOMAIN_MODEL.md:120-123` and `DECISIONS.md:83-90` (`ADR-012` item 4) document the independent-rounding convention and the 1-bps tolerance.

**Independent probe**

Three equal assets, zero cash:

- `1/3 = 0.333333...`; each weight rounded to `0.333333`.
- Sum: `0.999999`.
- `CombineWeightsWithCash` accepts the result.
- `AllocationWeights.Validate` accepts the result (deviation `0.000001`, well inside `0.0001`).

Boundary probes:

| Input | Result |
| :--- | :--- |
| Total `0.9999` | Accepted |
| Total `0.99989` | Rejected |
| Total `1.0001` | Accepted |
| Total `1.00011` | Rejected |
| Single weight `1.00005` (total inside tolerance) | Rejected |
| Drift actual single `0.9999` | Accepted |
| Drift actual single `1.0001` | Rejected (individual weight `>1`) |

The tolerance does **not** conceal an individual invalid weight: `1.00005` is rejected even though its distance from `1` is within `0.0001`, because individual weights are bounded to `[0,1]` first. The tolerance only absorbs sub-1-bps rounding drift in the sum.

**Residual boundary note:** A complete allocation that sums to exactly `1.0001` is accepted. If all of it is in one category, `CalculateCategoryWeights` returns a category weight of `1.0001` (e.g., `{EQ_BROAD:0.5001, EQ_LARGECAP:0.5000}`, cash `0` → `EQUITY = 1.0001`). This is consistent with the documented symmetric tolerance, but downstream code that assumes category weights are strictly `<= 1` should be aware of it. See `R-02`.

**Conclusion:** Resolved. The documented convention is accurate, the test covers the three-equal-asset case, and the tolerance is not hiding invalid individual weights.

---

## 4. New / Residual Findings

### `R-01` — `DecimalSqrt` residual adversarial 16dp tie misround — **Low**

**Evidence:** `src/pkg/domain/rounding.go:119-145`. The 44-digit guard fixes the reported `0.9999999999999999` case and passes 518 practical/reference cases, but 16 of 48 adversarial cases whose true root is within roughly `1e-44` of a 16dp half-even tie misround by 1 ulp. Representative: `DecimalSqrt((0.12345678901234555 − 1e-45)²)` returns `0.1234567890123456`; the correctly rounded value is `0.1234567890123455`.

**Impact:** 1 ulp at 16dp; no visible effect on 8dp volatility, drawdown, or returns. **Not a TASK-004 blocker.**

**Recommendation:** Document the guard-digit limitation, or raise guard precision to 60–80 digits / use a correctly-rounded sqrt if arbitrary high-precision inputs must be correctly rounded at 16dp. Add the adversarial tie cases to the test suite or to the documented limitations.

### `R-02` — Category weights can reach `1.0001` at the tolerance boundary — **Low**

**Evidence:** `src/pkg/domain/math.go:260-266` accepts `|total − 1| <= 0.0001` and returns the summed category weights rounded to 6dp. Probe: `{EQ_BROAD: 0.5001, EQ_LARGECAP: 0.5000}`, cash `0` → `EQUITY = 1.0001`, no error. Individual weights `>1` are still rejected (`1.00005` single weight errors).

**Impact:** This is a direct consequence of the documented symmetric 1-bps tolerance, not a hidden individual-weight violation. It could surprise a downstream compliance check that assumes asset-class exposure is strictly `<= 1`. **Not a TASK-004 blocker.**

**Recommendation:** Document that category weights are within `[0, 1 + weightSumTol]`, or normalize/clamp the reported category weights if strict `<=1` is required. Add a boundary test.

### `R-03` — Residual error-path test gaps — **Low (test rigor)**

**Evidence:** Coverage is 93.7%, but the uncovered branches listed in Section 3.6 remain: valuation/allocation error paths, `CombineWeightsWithCash` empty asset ID, invalid catalog category, transaction-cost currency mismatch, several `Money` success/error branches, and the `DecimalSqrt` stabilized-ULP branch. The 8-asset worked example does not exercise those paths.

**Impact:** A future refactor could break an untested error path without failing the suite. **Not a TASK-004 blocker.**

**Recommendation:** Add the table-driven cases in Section 3.6. Prioritize currency-mismatch paths, `CombineWeightsWithCash` empty ID, invalid catalog category, transaction-cost currency mismatch, and `NewNonNegativeMoney`/`MulNonNegativeDecimal` success cases.

### `R-04` — Stray `$prof` coverage-profile artifact — **Housekeeping**

**Evidence:** `D:\pulse\$prof` is an untracked 13,724-byte file starting with `mode: set` and containing `pulse/src/pkg/domain/...` coverage lines. It was present before this re-review began. It is not referenced by the code or docs.

**Impact:** Repository noise; could be accidentally committed. **Not a code defect.**

**Recommendation:** Delete `$prof` or add it to `.gitignore` before the next commit. This review did not delete it, to avoid modifying pre-existing workspace artifacts.

### `R-05` — Portfolio/universe validation inconsistency — **Low (design observation)**

**Evidence:** `src/pkg/domain/portfolio.go:43-68` validates position structure, currency, cash, account version, and `CASH_INR`, but does not check membership in `DefaultUniverse`. Probe: a portfolio with `AssetID("NOT_IN_UNIVERSE")`, quantity `1`, validates successfully. `CalculateCategoryWeights` (`math.go:249-252`) does reject an asset not in the supplied catalog, so validation is stricter there.

**Impact:** If `Portfolio` is meant to be restricted to the approved 8-instrument universe, an unknown asset can enter valuation/weights until a catalog-aware function rejects it. If `Portfolio` is intentionally generic to support custom catalogs (the `catalog` parameter suggests this), the behavior is acceptable but should be documented. **Not a TASK-004 blocker.**

**Recommendation:** Decide explicitly: enforce `DefaultUniverse` membership in `Portfolio.Validate`/`Position.Validate`, or document that `AssetID` is open and catalog validation is the caller's responsibility. Also consider checking `catalog[assetID].ID == assetID` in `CalculateCategoryWeights` if malformed catalogs are a concern.

---

## 5. Commands Actually Run and Results

All commands were run from `D:\pulse` unless noted. Windows commands used `$env:GOTOOLCHAIN="local"`.

| Command | Environment | Result |
| :--- | :--- | :--- |
| `gofmt -l src tests` | Windows host | No output (exit 0) |
| `go mod verify` | Windows host | `all modules verified` (exit 0) |
| `go vet ./...` | Windows host | No output (exit 0) |
| `go build ./...` | Windows host | No output (exit 0) |
| `go test -count=1 ./...` | Windows host | All test-bearing packages pass (exit 0) |
| `go test -count=1 -cover ./...` | Windows host | Domain **93.7%**, config 70.8%, platform/db 81.8%, server 66.7% (exit 0) |
| `go test -count=1 -coverprofile=<temp> ./src/pkg/domain` + `go tool cover -func` | Windows host | Total 93.7%; function table in Section 3.6 |
| `go test -count=1 -v ./src/pkg/domain` | Windows host | All 12 test functions and their subtests pass, including `TestPositionAndPortfolioValuation_M01Regression`, `TestAllocationWeightsCategoryWeightsAndDrift_M02_L06`, `TestReturnsAndVolatility_M02Regression`, `TestCalculateMaxDrawdown_L03Regression`, and `TestCalculateTransactionCost_L01AndL05Regression` |
| `go test -race -count=1 ./...` | Windows host, GCC 4.7.2 | **Build failed**: `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in` — environment limitation |
| `go test -race -count=1 ./...` | WSL Ubuntu, Go 1.24.5 linux/amd64, GCC 13.3.0 | All test-bearing packages pass (exit 0) |
| `go version` / `gcc --version` | Windows host | `go1.24.5 windows/amd64`; GCC 4.7.2 (32-bit mingw32) |
| `wsl ... go version` / `gcc --version` | WSL Ubuntu | `go1.24.5 linux/amd64`; GCC 13.3.0 |
| Temporary Go probe (`M-01`, `M-02`, `L-01`, `L-02`, `L-03`, `L-05`, `L-06`) | Windows host | Results in Sections 3.1–3.8; probe directory removed before final check |
| Python `Decimal` reference (`prec=240..300`) | Windows host | 518 practical `DecimalSqrt` cases: 0 mismatches; 48 adversarial tie cases: 16 mismatches (1 ulp) |
| `git status --short` | Windows host | No production/test/docs file changed by this review; only the new review file will be added; `$prof` was pre-existing |

**Note on the host race test:** The failure is a toolchain/environment limitation (32-bit MinGW cannot build the 64-bit race runtime), not a domain or test defect. The WSL run is the authoritative race result for this review.

---

## 6. Remaining Work Before `TASK-004`

**Blocking:** None. Both original Medium findings are resolved, and there is no new Critical/High defect.

**Recommended before or alongside `TASK-004`:**

1. **Persist the canonical NAV convention.** Use exact `q_i * p_i` (or `Cash + Holdings`) for NAV/ledger reconciliation, not the sum of 2dp `CalculatePositionValue` display values (`ADR-012` item 1; `DOMAIN_MODEL.md:117-119`).
2. **Persist fee settlement correctly.** Store/expose `ExactNotional` for fee calculation and `GrossNotional` as the rounded settlement/reporting value; compute fees from exact notional and round once (`ADR-012` item 2; `DOMAIN_MODEL.md:124-125`).
3. **Decide the `DecimalSqrt` contract.** Either document the 44-digit guard limitation for adversarial high-precision ties, or raise guard precision / use a correctly-rounded sqrt if strict 16dp correctness is required. Add the adversarial cases to the test suite (`R-01`).
4. **Document the weight/category tolerance.** State that category weights can reach `1.0001` at the tolerance boundary, or normalize/clamp if downstream compliance requires strict `<=1` (`R-02`).
5. **Close the residual test gaps** listed in Section 3.6, especially currency-mismatch and validation error paths (`R-03`).
6. **Remove the stray `$prof` artifact** or ignore it before committing (`R-04`).
7. **Decide universe-membership validation** for `Portfolio`/`Position` (`R-05`).

**Do not start `TASK-004` as part of this review.** No production code, test, or existing documentation was modified.

---

## 7. Technical Interview Explanation

### Why did M-01 matter, and how was it fixed?

A position value is `q × p`. If you round each position to paisa and then sum, each position can contribute up to half a paisa of rounding error; if you sum exact products and round once, the total is more accurate but can differ from the sum of rounded display values. The correction makes the canonical NAV the exact sum plus cash, rounded once, and explicitly labels `CalculatePositionValue` as a display/settlement value. The regression is cash `10.00` + three positions worth `0.005` each: canonical NAV `10.02`, display sum `10.00`. The important engineering decision is to choose one convention, document it, and use it consistently in persistence and audit.

### Why fail closed on weights `>1` and returns `<-1`?

`w_i` is a fraction of NAV; a long-only, unlevered portfolio cannot have a negative weight or a weight above `1`. A simple return on a non-negative NAV cannot be below `-1` (total loss). Accepting `2.0` or `-2.0` produces plausible-looking but impossible metrics that could silently pass into compliance or risk decisions. The correction validates individual weights, the total (within 1 bps), and the `r >= -1` bound, while keeping positive returns `>1` valid for genuine large gains.

### Why compute the fee from the exact notional?

If you round the notional to paisa first and then compute `notional × rate`, you round twice. Exact `50.001` at `1 bp` has a fee of `0.0050001 → 0.01`; rounding the notional to `50.00` first gives `0.005 → 0.00` under half-even. The correction uses `ExactNotional` for the percentage fee, applies the minimum fee before the single final `RoundFee`, and rejects trades whose rounded gross is `0.00` so a positive trade cannot settle as a zero-value fill.

### What does `DecimalSqrt` do, and why is there still a 1-ulp edge?

It uses Newton-Raphson (`x_{n+1} = (x_n + S/x_n)/2`) entirely in decimal arithmetic with at least 44 guard digits, then rounds to 16dp half-even. That is more than enough for `sqrt(252)`, volatility, and all practical values; 518 reference cases matched exactly. For an input whose true root is within ~`1e-44` of an exact 16dp tie, the finite guard precision can land on the tie itself and half-even the wrong way. The fix for the reported `0.9999999999999999` case is correct; the remaining issue is a theoretical precision limit, not a financial-math error, and it cannot affect 8dp metrics. Strict arbitrary-precision correct rounding would require more guard digits or a dedicated correctly-rounded algorithm.

### How is maximum drawdown computed, and why keep full-precision peak/trough?

Keep a running peak and, for each new value, compute `(peak − value)/peak`; retain the largest. That is `O(n)` time and `O(1)` extra space, and it naturally handles recovery and later higher peaks. The metric is rounded to 8dp, but the peak/trough metadata must stay at the input precision; otherwise `(PeakValue − TroughValue)/PeakValue` can differ from the reported metric (the original `80.000`/`50.001` example: exact `0.37498750` vs. `0.37500000` from 2dp metadata).

### Why sample volatility with `N−1` and annualize with `sqrt(252)`?

`N−1` (Bessel's correction) gives an unbiased sample variance estimate. Under an IID assumption, variance scales linearly with time, so standard deviation scales with the square root of time. With daily returns and 252 trading days per year, annualized volatility is `daily volatility × sqrt(252)`. This is a convention, not a law; it assumes independent, identically distributed returns and no autocorrelation.

### What do the weight-sum tolerance and independent rounding mean?

Each weight is rounded independently to 6dp, so three equal `1/3` weights become `0.333333` each and sum to `0.999999`, not exactly `1`. The validator accepts `|sum − 1| <= 0.0001` (1 bps). The tolerance absorbs rounding drift; it does not allow an individual weight above `1` (that is checked first). The residual nuance is that a total at the upper tolerance can make a category weight `1.0001`, so consumers should not assume strict `<=1` without normalizing.

### How do you verify financial math independently?

Use exact decimal arithmetic in a second tool (Python `decimal` or hand calculation), compare intermediate values not just final outputs, test worked examples plus boundary/rounding ties, zero/negative inputs, currency mismatches, multi-position cases, and fuzz the square root across magnitudes. Do not trust comments or the implementation's own expected values. Assert decimal scale, not only numeric equality, when the contract specifies decimal places. Separate formula errors from rounding conventions, validation gaps, test gaps, and environment limitations.

---

## 8. Handoff to ChatGPT and the Project Owner

**Verdict: PASS WITH FINDINGS (low-severity residual only).**

- **`M-01` and `M-02` are independently resolved.** The canonical NAV is exact-sum-plus-cash rounded once; display position values are explicitly non-authoritative. Weights are bounded to `[0,1]`, totals to `1 ± 0.0001`, and volatility rejects returns below `-1` while allowing positive returns above `1`.
- **`L-01`, `L-03`, `L-05`, and `L-06` are resolved.** Fees use exact notional and round once; drawdown peak/trough preserve full precision; hardening decisions are implemented and documented; the 1-bps weight tolerance is documented and does not hide individual weights above `1`.
- **`L-02` is resolved for the reported case.** `DecimalSqrt(0.9999999999999999) = 0.9999999999999999`, `sqrt(252)` is exact to 16dp, and 518 practical/reference cases match. A residual 1-ulp limit remains for adversarial inputs within ~`1e-44` of a 16dp tie; it does not affect 8dp financial metrics.
- **`L-04` is substantially resolved.** Domain coverage is independently confirmed at **93.7%** (up from 78.9%), with real scale assertions. Some error-path tests remain.
- **All executable checks pass:** `gofmt`, `go mod verify`, `go vet`, `go build`, `go test -count=1 ./...`, coverage, and the WSL `-race` suite. The Windows host race detector remains unavailable because the installed GCC is 32-bit; WSL Ubuntu with Go 1.24.5 and GCC 13.3.0 passes.
- **No production code, test, or existing documentation was modified by this review.** Only `docs/reviews/TASK-003-REVIEW-2.md` was added. Temporary probes were deleted.
- **`TASK-004` is not blocked.** Start it only after the canonical NAV/exact-notional persistence semantics are reflected in the schema (`ADR-012`). The optional follow-ups are `R-01` (document/raise `DecimalSqrt` guard precision), `R-02` (document the category tolerance), `R-03` (add the remaining error-path tests), `R-04` (remove `$prof`), and `R-05` (decide universe membership validation).
