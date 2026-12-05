# PULSE — `TASK-005` Design Specification (Revision 9): Synthetic Market Data Engine & Market Agent

> **Task:** `TASK-005` — Synthetic Market Data Engine & Market Agent (Design Phase — Revision 9; resolves `T-05-F-01`–`T-05-F-07`)
> **Status:** **ACCEPTED & FROZEN DESIGN (Revision 9)** — Independent Final Review `PASS` (Zero Open Findings); Design Approved Only (Implementation Not Started)
> **Author:** Hydrogen (Implementation Agent)
> **Date:** 2026-12-04
> **Prerequisites Accepted:** `TASK-003` (Financial Math & Domain Core), `TASK-004` / `TASK-004A` / `TASK-004C` (PostgreSQL Schema, Migrations `00001`–`00002`, 50-Client Generator)

---

## 1. Inspected Codebase & Baseline Consistency with `TASK-003` & `TASK-004`

This design preserves 100% compatibility with all verified types, schemas, and domain rules established in `TASK-003` and `TASK-004`:

- **Fixed 8-Instrument Universe & IDs (`src/pkg/domain/assets.go`, `ADR-011`, `ADR-014`):**
  1. `EQ_BROAD` (`AssetBroadMarketEquity`, Category `EQUITY`, `INR`, RiskTier `3`, `Tradable: true`)
  2. `EQ_LARGECAP` (`AssetLargeCapEquity`, Category `EQUITY`, `INR`, RiskTier `3`, `Tradable: true`)
  3. `EQ_MIDCAP` (`AssetMidCapEquity`, Category `EQUITY`, `INR`, RiskTier `4`, `Tradable: true`)
  4. `BOND_GOV_SHORT` (`AssetShortGovBond`, Category `BOND`, `INR`, RiskTier `1`, `Tradable: true`)
  5. `BOND_GOV_MED` (`AssetMediumGovBond`, Category `BOND`, `INR`, RiskTier `2`, `Tradable: true`)
  6. `BOND_CORP_HG` (`AssetHighGradeCorpBond`, Category `BOND`, `INR`, RiskTier `2`, `Tradable: true`)
  7. `GOLD` (`AssetGold`, Category `GOLD`, `INR`, RiskTier `3`, `Tradable: true`)
  8. `CASH_INR` (`AssetCashINR`, Category `CASH`, `INR`, RiskTier `1`, `Tradable: false`)
- **Domain Validation Rules (`TASK-003`, `T-05-F-02`):**
  - `MarketPrice` (`AssetID`, `Tick`, `Price Money` — no separate `Currency` field on `MarketPrice`): `MarketPrice.Validate()` enforces a non-empty registered `AssetID` belonging to the fixed `INR` `DefaultUniverse` (`IsRegisteredAsset`), `Tick >= 0`, and `Price.ValidatePositive()` (enforcing `Price.Currency == CurrencyINR` and `Price.Amount > 0`).
  - `Position.Validate()` and `TradeProposal.Validate()` enforce registered tradable non-cash assets and **reject `CASH_INR`**.
  - `CalculatePortfolioValue` computes canonical NAV as `RoundMoney(p.Cash.Amount + sum_i (q_i * p_i))` using exact unrounded products (`CalculatePositionValueExact`) before single `ScaleMoney` (2dp) `RoundHalfToEven`.
- **Precision & Rounding (`src/pkg/domain/rounding.go`, `ADR-009`, `ADR-010`):**
  - Zero `float64` in financial calculations, price paths, shocks, or returns (`shopspring/decimal v1.6.0` only).
  - Canonical scales: `ScaleMoney = 2`, `ScalePrice = 4` (`RoundPrice` via `RoundBank` / `RoundHalfToEven`), `ScaleQuantity = 6`, `ScaleWeight = 6`, `ScaleMetric = 8`.
  - Simulation constants (`ADR-010`): `SimulationMonths = 24`, `TradingDaysPerYear = 252`, `SimulationTotalTicks = 504`.
- **Persistence Boundary (`TASK-004` / `M-05`):**
  - `src/pkg/storage/migrations/00001_initial_schema.sql` and `00002_enforce_registered_assets.sql` define `market_prices(asset_id, tick, currency, price, recorded_at)` with composite PK `(asset_id, tick)`, `price NUMERIC(20, 4) CHECK (price > 0)`, and `chk_assets_registered_universe`.
  - **`TASK-005` generates immutable snapshots strictly in memory.** It makes **zero changes** to PostgreSQL migrations, schema, or `src/pkg/storage/postgres/`. Simulation-run orchestration and DB persistence belong to `TASK-010` (and multi-run concurrency/history requires a `run_id` additive migration `00003+`; see `UD-009`).

---

## 2. Frozen Simulation Tick Semantics (`M-03`)

| Concept | Frozen Definition (`ADR-010` + `M-03`) | Count | Notes |
| :--- | :--- | :---: | :--- |
| **Tick `0`** | Initial market price state ($P_{i,0}$) | 1 snapshot | Baseline prices on `StartYear-01-01 09:15 IST`; **zero return generated on tick `0`**. |
| **Update Ticks** | Ticks `1` through `504` (`t = 1..504`) | 504 ticks | **252 return updates/year × 2 years**; each tick `t` applies $R_{i,t}$ to $P_{i,t-1}$. |
| **Total Snapshots** | Tick `0` plus Ticks `1..504` | **505 snapshots** | Returned by `Generator.GenerateAll()` (`len == TotalTicks + 1`). |
| **Return Observations** | Daily returns $R_{i,1}, \dots, R_{i,504}$ | **504 observations** | Used by sample volatility (`N-1 = 503`) and cumulative return metrics (`TASK-007`, `TASK-012`). |
| **Annualization** | Trading sessions per simulated year | **252 sessions/year** | Annualized vol = $\sigma_{\text{daily}} \cdot \sqrt{252}$; 24 months = $2 \times 252 = 504$ updates. |

---

## 3. Proposed Package & File Structure (`src/pkg/market/`)

```text
src/pkg/market/
├── doc.go         # [Implemented in TASK-005A] Package overview, unit contracts, isolation rules
├── prng.go        # [PRNG Foundation Implemented in TASK-005A] SplitMix64 + PCG32 (XSH-RR) + domain-separated streams; [Pending TASK-005B] Discrete Irwin-Hall (K=12) sampler specified in §4.2 (NOT yet implemented)
├── prng_test.go   # [Implemented in TASK-005A] Deterministic PRNG, rejection-sampling, stream-distinction, and race-safety unit tests
├── calendar.go    # [Pending] Deterministic synthetic 252-session/year calendar (zero time.Now, leap-year safe)
├── regime.go      # [Pending] Regime enum, deterministic RegimeSchedule, MarkovRegimeConfig state machine, presets
├── model.go       # [Pending] Compile-time BasisPoints & FactorBeta types, 2-factor params, R_min proofs
├── snapshot.go    # [Pending] Immutable-by-interface MarketSnapshot, fail-closed constructor, defensive copies
├── generator.go   # [Pending] Pure deterministic GeneratorConfig, NewGenerator, GenerateAll (0..TotalTicks)
└── agent.go       # [Pending] Stateful tick-stepping MarketAgent cursor for Coordinator (zero client-state access)
```

*(Implementation Progress Boundary: Only the `TASK-005A` PRNG foundation — `SplitMix64`, `PCG32`, `StreamRegime`/`StreamFactors`/`StreamIdio`, and `NextUint32N` — is implemented. The discrete Irwin-Hall $K=12$ sampler specified in §4.2 belongs to `TASK-005B` and is **not yet implemented**, and all downstream calendar, regime, factor-model, snapshot, generator, and `MarketAgent` components remain **pending**.)*

**Import Isolation Invariant:** `src/pkg/market` imports **only** Go stdlib (`context`, `errors`, `fmt`, `math/bits`, `strings`, `time`), `github.com/shopspring/decimal`, and `pulse/src/pkg/domain`.

---

## 4. Deterministic Integer PRNG Strategy & Exact Discrete Analysis (`R2-04`, `R2-06`)

### 4.1 Canonical `SplitMix64` Seed Derivation & `PCG32` (`XSH-RR`) Specification (`prng.go`)
- **Explicit Version Constant:** `const PRNGAlgorithmVersion = "splitmix64-pcg32-xsh-rr-v1"`.
- **Canonical `SplitMix64` Mixing Function (`mixSplitMix64(state *uint64) uint64`):**
  1. `*state += 0x9E3779B97F4A7C15`
  2. `z := *state`
  3. `z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9`
  4. `z = (z ^ (z >> 27)) * 0x94D049BB133111EB`
  5. `return z ^ (z >> 31)`
- **Stream Separation & Deterministic Seeding (`R2-06`):**
  The generator maintains three separate `PCG32` streams (`StreamRegime` for Markov regime transitions, `StreamFactors` for common factor shocks, and `StreamIdio` for idiosyncratic shocks) using fixed domain-separation salts:
  - `StreamRegime` (`1`, salt `0x243F6A8885A308D3`) — Markov regime transitions only
  - `StreamFactors` (`2`, salt `0x13198A2E03707344`) — `Z_mkt` then `Z_rate` per tick
  - `StreamIdio` (`3`, salt `0xA4093822299F31D0`) — asset idiosyncratic shocks in canonical `DefaultUniverse()` order per tick
  Each stream has its own deterministic `PCG32` state (`(state, inc)`), providing reproducible separation of random draw sequences so switching regimes or changing Markov steps does not perturb factor or idiosyncratic draw sequences.
  For each `(masterSeed, streamSalt)`:
  1. Mix `masterSeed` once via `mixed := mixSplitMix64(&tmp)` (`tmp = masterSeed`) and initialize `smState := mixed ^ streamSalt`.
  2. Derive two deterministic 64-bit seed inputs: `initState := mixSplitMix64(&smState)` and `initSeq := mixSplitMix64(&smState)`.
  *(Note: Using fixed domain-separation salts and 64-bit `SplitMix64` mixing separates stream sequences deterministically in practice, but is not mathematically guaranteed never to collide across all possible `(masterSeed, streamSalt)` combinations and makes no cryptographic uniqueness claim.)*
- **Canonical O'Neill `PCG32` (`XSH-RR`, 64-bit state / 32-bit output) Algorithm:**
  - **Initialization:**
    ```go
    p.state = 0
    p.inc = (initSeq << 1) | 1 // always odd -> full 2^64 period
    p.NextUint32()             // advance state once
    p.state += initState
    p.NextUint32()             // mix initial state
    ```
  - **Step & Output (`NextUint32() uint32`):**
    ```go
    oldstate := p.state
    p.state = oldstate*6364136223846793005 + p.inc // canonical LCG multiplier
    xorshifted := uint32(((oldstate >> 18) ^ oldstate) >> 27)
    rot := uint32(oldstate >> 59)
    return bits.RotateLeft32(xorshifted, -int(rot)) // identical to (x>>rot)|(x<<((-rot)&31))
    ```
- **Unbiased Bounded Integer Sampling (`NextUint32N(bound uint32) uint32`):**
  Rejects biased top remainder values using canonical `threshold := (-bound) % bound`, looping `r := p.NextUint32()` until `r >= threshold` and returning `r % bound`. Zero modulo bias and zero floating-point arithmetic.

### 4.2 Discrete Irwin-Hall ($K = 12$) Sampler — Exact Moments & Limitation Disclosure (`R2-04 #3 & #4`)
For each draw $Z$, draw $K = 12$ sequential pseudo-random discrete uniform integers $u_k \in \{0, 1, \dots, M - 1\}$ with $M = 10^6$ via `NextUint32N(1_000_000)`. Treating those draws as centered uniform variables under ideal independence:
$$U_k = \frac{2u_k + 1 - M}{2M}, \qquad Z = \sum_{k=1}^{12} U_k = \left(\sum_{k=1}^{12} (2u_k + 1 - 10^6)\right) \cdot 5 \times 10^{-7}$$

Implemented purely via `int64` summation followed by `decimal.New(sumHalfMicro*5, -7)` (exact finite decimal; zero rounding).

**Exact Analytical Properties for Discrete $M = 10^6, K = 12$ (Independently Verified):**
1. **Exact Mean:** By symmetry around $0$, $\mathbb{E}[Z] = 0$.
2. **Exact Support:** Minimum $-5.999994$; maximum $+5.999994$. Every realization is an exact multiple of $10^{-6}$ strictly inside $[-5.999994, +5.999994] \subset [-6, +6]$.
3. **Exact Discrete Variance:** $\mu_2(U_k) = \frac{M^2 - 1}{12 M^2} \implies \text{Var}(Z) = 1 - 10^{-12} = 0.999999999999$.
4. **Exact Discrete Excess Kurtosis vs. Continuous `-0.10`:**
   $\gamma_2(U_k) = -\frac{6(M^2 + 1)}{5(M^2 - 1)} \implies \gamma_2(Z) = -\frac{M^2 + 1}{10(M^2 - 1)} = -\frac{10^{12} + 1}{10(10^{12} - 1)} = -0.100000000000200\dots$ (continuous `-0.10` is accurate to 12 decimal places).
5. **Bounded Approximation Disclosure:** `Z` is a bounded, symmetric, mildly platykurtic approximation ($\gamma_2 \approx -0.10$, zero probability outside $\pm 5.999994$), **not** a true unbounded Gaussian $\mathcal{N}(0, 1)$.

---

## 5. Mathematical & Financial Model with Explicit Units (`M-01`)

### 5.1 Unit System & Return Equation
$$R_{i,t} = 10^{-4} \times \Big[ \mu(i, s, \text{bps}) + \beta^{\text{mkt}}(i, s) \times F_{\text{mkt}}(t, \text{bps}) + \beta^{\text{rate}}(i, s) \times F_{\text{rate}}(t, \text{bps}) + \sigma_{\text{idio}}(i, s, \text{bps}) \times Z_{i,t} \Big]$$

| Term | Description | Unit | Go Type |
| :--- | :--- | :--- | :--- |
| $\mu(i, s, \text{bps})$ | Daily expected return drift in regime $s$ | **`bps / session`** (`1 bps = 10^-4`) | `BasisPoints` |
| $\sigma^{\text{mkt}}(s, \text{bps}),\; \sigma^{\text{rate}}(s, \text{bps})$ | Common factor daily volatilities | **`bps / session`** | `BasisPoints` |
| $J_{\text{mkt}}(t, \text{bps})$ | Episode-relative `WHIPSAW` alternating bias (`L-01`) | **`bps / session`** | `BasisPoints` |
| $F_{\text{mkt}}(t, \text{bps}),\; F_{\text{rate}}(t, \text{bps})$ | Common factor shocks ($\sigma \cdot Z + J$) | **`bps / session`** | `BasisPoints` |
| $\beta^{\text{mkt}}(i, s),\; \beta^{\text{rate}}(i, s)$ | Factor sensitivities | **dimensionless** (`ScalePrice = 4` dp) | `FactorBeta` |
| $\sigma_{\text{idio}}(i, s, \text{bps})$ | Idiosyncratic daily shock scale | **`bps / session`** | `BasisPoints` |
| $Z_{\text{mkt},t},\; Z_{\text{rate},t},\; Z_{i,t}$ | Discrete Irwin-Hall ($K=12$) draws | **dimensionless** (`[-5.999994, +5.999994]`) | `decimal.Decimal` |
| $R_{i,t}$ | Simple daily return (`10^-4 * totalBps`) | **dimensionless return** (`0.01 = +1%`) | `decimal.Decimal` (unrounded intermediate) |
| $P_{i,t}$ | End-of-tick unit price | **`INR / unit`** | `domain.Money`, rounded once via `domain.RoundPrice` (`ScalePrice = 4`) |

### 5.2 Compile-Time Protection Against Unit Mixing & Conversion Boundaries
- `BasisPoints` and `FactorBeta` wrap unexported `decimal.Decimal` fields (`model.go`). `BasisPoints` exposes `Add`, `Sub`, `Scale(decimal.Decimal) BasisPoints`, and `ToDecimalReturn() decimal.Decimal` (`amount.Shift(-4)`). `FactorBeta` exposes only `Apply(BasisPoints) BasisPoints`. Adding/multiplying bps directly into a price or decimal return fails at **Go compile time**.
- All arithmetic inside the bracket and `Shift(-4)` preserves exact finite decimal precision. Price rounding happens once at tick end: $P_{i,t} = \text{RoundPrice}(P_{i,t-1} \cdot (1 + R_{i,t}))$, matching PostgreSQL `NUMERIC(20, 4)` bit-for-bit.

### 5.3 Episode-Relative `WHIPSAW` Pulse Phase (`L-01`)
Let $\text{ticksInRegime} \ge 1$ be the 1-based count of consecutive update ticks executed inside the current regime episode (`1, 2, 3, ...`). Define the deterministic `WHIPSAW` market pulse **relative to entry into the current `WHIPSAW` episode**:
$$J_{\text{mkt}}(t, \text{bps}) = \begin{cases} (-1)^{\lfloor (\text{ticksInRegime} - 1) / 3 \rfloor} \cdot 75\text{ bps}, & \text{if } \text{Regime}(t) = \text{WHIPSAW} \\ 0\text{ bps}, & \text{otherwise} \end{cases}$$

- **Exact Phase Trace Upon Entering `WHIPSAW` (Scheduled or Markov):**
  - `ticksInRegime = 1, 2, 3` $\implies \lfloor (1..3 - 1)/3 \rfloor = 0 \implies J_{\text{mkt}} = +75\text{ bps}$ (three full positive-bias sessions).
  - `ticksInRegime = 4, 5, 6` $\implies \lfloor (4..6 - 1)/3 \rfloor = 1 \implies J_{\text{mkt}} = -75\text{ bps}$ (three full negative-bias sessions).
- **Re-Entry Behavior:** Whenever the market leaves `WHIPSAW` (into `NORMAL` or `CRASH`) and later re-enters `WHIPSAW`, `ticksInRegime` resets to `0` at transition and increments to `1` on the first `WHIPSAW` update tick, so every new `WHIPSAW` episode starts cleanly at phase `0` (`+75, +75, +75, -75, -75, -75, ...`) independent of the global tick index `t`. *(Even in a `RegimeSchedule` where two adjacent `RegimeSegment` entries share `WHIPSAW`, segment/regime continuity preserves episode counting unless `Regime` changed.)*

### 5.4 Worked Numerical Examples (Verified Hand Arithmetic)
1. **`EQ_BROAD` in `NORMAL` (Tick `1`):**
   - $P_{0} = 100.0000\text{ INR}$, $\mu = +4.0\text{ bps}$, $\beta^{\text{mkt}} = 1.00$, $\beta^{\text{rate}} = 0.00$, $\sigma^{\text{mkt}} = 85\text{ bps}$, $\sigma_{\text{idio}} = 40\text{ bps}$, $J_{\text{mkt}} = 0$.
   - Draws: $Z_{\text{mkt},1} = +0.800000$, $Z_{\text{rate},1} = -0.500000$, $Z_{\text{EQ\_BROAD},1} = -0.250000$.
   - Shocks (`bps`): $F_{\text{mkt}} = +68.000000\text{ bps}$, $\varepsilon = -10.000000\text{ bps} \implies \text{total} = +62.000000\text{ bps} \implies R = +0.0062000000$.
   - $100.0000 \times 1.0062 = 100.6200\text{ INR} \implies \text{RoundPrice} = \mathbf{100.6200\text{ INR}}$.
2. **`EQ_MIDCAP` in `CRASH` (Half-Even Tie Boundary):**
   - $P_{t-1} = 51.0000\text{ INR}$, $\mu = -75.0\text{ bps}$, $\beta^{\text{mkt}} = 1.30$, $\beta^{\text{rate}} = 0.00$, $\sigma^{\text{mkt}} = 230\text{ bps}$, $\sigma_{\text{idio}} = 145\text{ bps}$, $J_{\text{mkt}} = 0$.
   - Draws: $Z_{\text{mkt},t} = -1.500000$, $Z_{\text{rate},t} = +0.500000$, $Z_{\text{EQ\_MIDCAP},t} = -1.000000$.
   - Shocks (`bps`): $F_{\text{mkt}} = -345.000000\text{ bps}$, $\beta^{\text{mkt}} F_{\text{mkt}} = -448.500000\text{ bps}$, $\varepsilon = -145.000000\text{ bps} \implies \text{total} = -668.500000\text{ bps} \implies R = -0.0668500000$.
   - Raw price: $51.0000 \times 0.93315 = 47.59065\text{ INR}$. Under `RoundHalfToEven` (`domain.RoundPrice`), `47.59065` rounds **to even digit `6`** $\implies$ **`47.5906 INR`**.
3. **`EQ_BROAD` in `WHIPSAW` Phase Transition (`ticksInRegime = 3 -> 4`, Relative Phase Example):**
   - On the 3rd tick inside `WHIPSAW`, `ticksInRegime = 3` $\implies \lfloor 2/3 \rfloor = 0 \implies J_{\text{mkt}} = +75\text{ bps}$. On the 4th tick inside `WHIPSAW`, `ticksInRegime = 4` $\implies \lfloor 3/3 \rfloor = 1 \implies J_{\text{mkt}} = -75\text{ bps}$ — identically whether `WHIPSAW` started at Tick `1`, Tick `127` (`PresetHighVolWhipsaw`), or Tick `214` (Markov entry).

---

## 6. Proof & Fail-Closed Guarantee of Price Positivity (`M-02`, `R2-04 #6`)

1. **Valid Initial Price Bounds (`Tick 0`):** `CASH_INR == 1.0000 INR`; every tradable asset initial price $P_{i,0}$ is in `INR`, exact 4dp, and **`P_{i,0} >= 10.0000 INR`** (`MinInitialTradablePrice`).
2. **Exact Single-Tick Worst-Case Return Formula (`|Z| <= 6` upper bound on `[-5.999994, +5.999994]`):**
   $$R_{i,\min}(s) = 10^{-4} \cdot \left[\mu(i,s,\text{bps}) - |\beta^{\text{mkt}}(i,s)|(6\sigma^{\text{mkt}}(s,\text{bps}) + |J^{\max}_{\text{mkt}}(s,\text{bps})|) - |\beta^{\text{rate}}(i,s)|(6\sigma^{\text{rate}}(s,\text{bps})) - 6\sigma_{\text{idio}}(i,s,\text{bps})\right]$$
   `GeneratorConfig.Validate()` rejects any calibration with $R_{i,\min}(s) \le -0.90$ (worst calibrated asset/regime is `EQ_MIDCAP` `CRASH`: `R_min = -0.273900`).
3. **504-Tick & 5,040-Tick Multi-Tick Rounding Floor & Tail Risk (`M-01 #7`):**
   Any raw positive product `<= 0.00005 INR` rounds under half-even `RoundPrice` to **`0.0000 INR`** (`<= 0`).
   - Under realistic scheduled horizons (`PresetSharpCrash` bounded 65-tick crash) or the revised stationary Markov calibration (§7.2, positive equity expected log growth), typical paths stay far above `0.00005 INR`.
   - On extreme left-tail multi-crash trajectories or deliberate prolonged extreme-negative-drift stress configs (`§10 #3`), a price could theoretically decay toward `0.00005 INR`.
   - **Fail-Closed Rule (Zero Silent Clamping):** At every tick $t \ge 1$, `rounded := domain.RoundPrice(prev * (1 + R))`. If `!rounded.IsPositive()` (`<= 0.0000 INR`), the generator **MUST FAIL CLOSED** with `ErrGeneratedPriceNonPositive` (never silently clamp `0.0000` to `0.0001`).

---

## 7. Calibration Tables, Correlation Derivations & Reassessed Markov State Machine

### 7.1 Theoretical Correlations vs. Regime-Specific Empirical Thresholds (`R2-01`, `R2-05`)
For regime $s$, using the exact variance and covariance equations (excluding deterministic `WHIPSAW` pulse $J_{\text{mkt}}$ from pure stochastic correlation; $\sigma_Z^2 = 1 - 10^{-12}$ cancels identically in $\rho_{i,j \mid s}$):

$$\text{Var}_{\text{stoch}}(R_{i,t} \mid s) = 10^{-8}\!\left[\left(\beta^{\text{mkt}}_{i,s}\sigma^{\text{mkt}}_s\right)^2 + \left(\beta^{\text{rate}}_{i,s}\sigma^{\text{rate}}_s\right)^2 + \left(\sigma^{\text{idio}}_{i,s}\right)^2\right]\sigma_Z^2$$

$$\text{Cov}(R_{i,t}, R_{j,t} \mid s) = 10^{-8}\!\left[\beta^{\text{mkt}}_{i,s}\beta^{\text{mkt}}_{j,s}(\sigma^{\text{mkt}}_s)^2 + \beta^{\text{rate}}_{i,s}\beta^{\text{rate}}_{j,s}(\sigma^{\text{rate}}_s)^2\right]\sigma_Z^2, \qquad \rho_{i,j \mid s} = \frac{\text{Cov}(R_{i,t}, R_{j,t} \mid s)}{\sqrt{\text{Var}_{\text{stoch}}(R_{i,t} \mid s)\cdot \text{Var}_{\text{stoch}}(R_{j,t} \mid s)}}$$

- **Regime-Specific Pooled Count (`n_s`):** $n_s = \sum_{k=1}^{S} |\{t \in \{1,\dots,T_k\} : \text{Regime}_k(t) = s\}|$ is the exact observation count in regime $s$, distinct from total multi-regime ticks (`S × 504 = 10,080`). Empirical correlation tests use **deterministic single-regime `RegimeSchedule`s** only (`PresetNormalGrowth`: `504` × `S = 20` seeds $\implies n_{\text{NORMAL}} = 10{,}080$; dedicated `100`-tick `CRASH` fixture × `S = 40` seeds $\implies n_{\text{CRASH}} = 4{,}000$), never mixing with `MarkovRegimeConfig`.

| Asset Pair | Exact Theoretical $\rho_{\text{NORMAL}}$ | Exact Theoretical $\rho_{\text{CRASH}}$ | `NORMAL` Fixture ($n_{\text{NORMAL}} = 10{,}080$, $\text{SE}$ / Provisional Tol.*) | `CRASH` Fixture ($n_{\text{CRASH}} = 4{,}000$, $\text{SE}$ / Provisional Tol.*) | Economic Behavior |
| :--- | :---: | :---: | :--- | :--- | :--- |
| `EQ_BROAD` vs `EQ_LARGECAP` | **`+0.8228`** | **`+0.8645`** | `SE=0.0032`; Tol: `±0.05` | `SE=0.0040`; Tol: `±0.05` | High equity co-movement tightening further in `CRASH` |
| `EQ_BROAD` vs `EQ_MIDCAP` | **`+0.7499`** | **`+0.8316`** | `SE=0.0044`; Tol: `±0.05` | `SE=0.0049`; Tol: `±0.05` | Mid-caps move strongly with broad market in crises |
| `BOND_GOV_SHORT` vs `BOND_GOV_MED` | **`+0.6611`** | **`+0.7808`** | `SE=0.0056`; Tol: `±0.06` | `SE=0.0062`; Tol: `±0.06` | Shared rate factor aligns government bonds |
| `EQ_BROAD` vs `BOND_GOV_MED` | **`-0.1426`** | **`-0.6048`** | `SE=0.0098`; Tol: `±0.06` | `SE=0.0100`; Tol: `±0.06` | Flight-to-safety: sovereign bonds hedge equity drops |
| `EQ_BROAD` vs `BOND_CORP_HG` | **`+0.2816`** | **`+0.6598`** | `SE=0.0092`; Tol: `±0.06` | `SE=0.0089`; Tol: `±0.06` | Corporate credit spreads correlate with equity stress |
| `EQ_BROAD` vs `GOLD` | **`-0.0589`** | **`-0.5167`** | `SE=0.0099`; Tol: `±0.06` | `SE=0.0116`; Tol: `±0.07` | `GOLD` shifts from diversifier to strong crisis hedge |

*\*Provisional engineering acceptance thresholds (`±0.05`–`±0.07`) exceed $4 \times \text{SE}_s$ under those deterministic pooled fixtures with slack for finite-sample fluctuation and 4dp `RoundPrice` quantization.*

### 7.2 Reassessed Markov Regime State Machine & Stationary Log-Growth Analysis (`M-01`, `R2-03`)

#### Why Revision 2 Needed Recalibration (`M-01`)
Under the Revision 2 matrix (`MinDwellTicks = 15`), semi-Markov steady-state occupancies were **`NORMAL` 39.25%, `WHIPSAW` 29.78%, `CRASH` 18.53%, `RECOVERY` 12.44%**. Because `CRASH` carries `-55` to `-75 bps/day` equity drift and high variance drag, spending nearly 19% of ticks in `CRASH` drove long-run equity log growth strongly negative (`EQ_BROAD: -8.87 bps/day`, `EQ_MIDCAP: -13.41 bps/day` including full `WHIPSAW` pulse variance). Over `5,040` ticks, `EQ_MIDCAP` median multiplier was `0.0012` (`80 -> ~0.096 INR` — still above `0.00005 INR`, though leaving tight headroom against adverse left-tail paths).

#### Intended Statistical Behavior of Default 504-Tick Simulation & Exact Hitting Probabilities (`R3-01`, `R3-02`)
For out-of-sample 24-month (`504`-tick) runs (`MarkovRegimeConfig` starting from `NORMAL`), the simulation models **predominantly normal expansion (~76.6% stationary time)** punctuated by **multi-week high-volatility whipsaw episodes (~10.2%)**, **acute periodic crash shocks (~4.3%, mean 18.45 ticks)**, and **meaningful post-crash recovery bounces (~8.8%, mean 43.57 ticks, with conditional exit relapse probability `P(RECOVERY -> CRASH | exit from RECOVERY) = 40 / (10000 - 9650) = 40/350 = 11.43%` (~11.4%) per `T-05-F-01`)**.

- **Transition Timing Rule (`E[D_s] = MinDwellTicks + 1/(1 - p_ss)`, `R3-01`):**
  - At **Tick `0`** (baseline snapshot, zero return updates) and whenever switching to a new regime at the end of a tick, initialize `ticksInRegime = 0`.
  - **Each regime executes at least 16 ticks. The first 15 ticks are mandatory and do not sample a transition. After executing tick 16, the generator samples the transition for the next tick. A self-transition continues the same regime, with another transition sample after each subsequent tick.**
  - On every update tick **`t >= 1`**:
    1. Increment `ticksInRegime++` first (so the 1st..15th update ticks execute with `ticksInRegime = 1..15`, and the 16th executes with `ticksInRegime = 16`), and run tick `t` under `regime`.
    2. **Mandatory dwell (`ticksInRegime <= MinDwellTicks = 15`):** For ticks `1..15`, do **not** sample from `StreamRegime`; keep `regime` unchanged for tick `t + 1`.
    3. **Post-dwell transition sampling (`ticksInRegime > MinDwellTicks`, i.e., `ticksInRegime >= 16`):** After executing tick 16 (and after each subsequent tick if continuing via self-transition), draw `u := StreamRegime.NextUint32N(10000)` to select `nextRegime` for tick `t + 1`. If `nextRegime != regime`, switch `regime = nextRegime` and reset `ticksInRegime = 0`; if `nextRegime == regime` (self-transition), continue `regime` with another transition sample after each subsequent tick.
  - Because the first 15 ticks are mandatory without sampling and the 16th tick begins a 1-based geometric exit phase $G \sim \text{Geometric}_1(1 - p_{ss})$ with $\mathbb{E}[G] = \frac{1}{1 - p_{ss}}$, the exact expected regime duration is:
    $$\mathbb{E}[D_s] = \text{MinDwellTicks} + \frac{1}{1 - p_{ss}} = 15 + \frac{1}{1 - p_{ss}}$$

- **Regime Transition Intent & Exact Absorbing-State DP Hitting Probabilities (`R3-02`, `R4-01`, `T-05-F-03`):**
  Let $D_t(s, c)$ denote the probability that at return update tick $t \in \{1, \dots, 504\}$ the chain is in regime $s \in \{\text{N}, \text{W}, \text{C}, \text{R}\}$ with capped episode tick counter $c = \min(\text{ticksInRegime}, 16) \in \{1, \dots, 16\}$ and has **never** entered absorbing target set $A \subseteq \{\text{N}, \text{W}, \text{C}, \text{R}\}$ during ticks $1 \dots t$ (where $A$ specifies the forbidden regime set stopped upon transition from `c == 16`, or for leaving `NORMAL` explicitly the reachable direct exit set `A = {W, C}` since `P(NORMAL -> RECOVERY) == 0` forbids `NORMAL -> RECOVERY`):
  - **Initialization (`t = 1`):** $D_1(\text{NORMAL}, 1) = 1.0$, and $D_1(s, c) = 0$ otherwise (Tick `0` initializes `NORMAL`, `ticksInRegime = 0`; ticks `1..15` are mandatory without sampling, and after executing tick `16`, the generator samples the transition for tick `17`).
  - **Recurrence (`t = 1 \dots 503`, evaluating post-tick transitions after ticks `16..503` for `t + 1`; no transition after tick `504`):**
    1. **Mandatory dwell (`1 <= c <= 15`):** $D_{t+1}(s, c + 1) \mathrel{+}= D_t(s, c)$ (no transition sampling).
    2. **Post-dwell sampling (`c == 16`, i.e., `ticksInRegime >= 16`):** After executing tick `t` (tick 16+ of the episode), for each next regime $s'$ with transition probability $p_{s,s'}$:
       - If $s' \in A$: probability mass $D_t(s, 16) \cdot p_{s,s'}$ is **removed** (absorbed into the hit event).
       - If $s' \notin A$ and $s' == s$: $D_{t+1}(s, 16) \mathrel{+}= D_t(s, 16) \cdot p_{s,s}$ (self-transition continues `s` with another transition sample after `t + 1`).
       - If $s' \notin A$ and $s' \ne s$: $D_{t+1}(s', 1) \mathrel{+}= D_t(s, 16) \cdot p_{s,s'}$ (switches `ticksInRegime = 0`, becoming `c = 1` on `t + 1`, so `s'` likewise executes at least 16 ticks with its first 15 mandatory and sampling after its tick 16).
  - **Event Probability at Horizon End (`t = 504`):** $P(\text{hit } A \text{ in ticks } 1\dots 504) = 1 - \sum_{s, c} D_{504}(s, c)$.
  Under this uniform rule (`E[D_s] = 15 + 1/(1 - p_ss)` for both `NORMAL` and subsequently entered regimes; `488` sampling steps after Ticks `16..503`):
  1. **Leaving `NORMAL` at least once (reachable direct exit set $A = \{\text{W}, \text{C}\}$; equivalent to $S \setminus \{\text{N}\}$ because `P(NORMAL -> RECOVERY) == 0`):** $1 - 0.9935^{488} = \mathbf{95.8512\%}$ (`4.1488%` stay `NORMAL` for all 504 ticks).
  2. **Entering `WHIPSAW` at least once ($A = \{\text{W}\}$):** **`87.7464%`**.
  3. **Entering `CRASH` at least once ($A = \{\text{C}\}$):** **`69.9286%`** (~70% of 2-year runs experience an acute `CRASH`).
  4. **Entering either `WHIPSAW` or `CRASH` at least once ($A = \{\text{W}, \text{C}\}$):** **`95.8512%`** (identical to leaving `NORMAL` because `P(NORMAL -> RECOVERY) == 0`).
  *(Reconciled Timing Sensitivity Note (`R4-01`): In an asymmetric variant where initial `NORMAL` runs at least 16 ticks before Tick 17 while switched regimes initialize `ticksInRegime = 1` on entry day and sample after executing their 15th tick (`E[D_subseq] = 14 + 1/(1 - p_ss)`), `WHIPSAW` and `CRASH` exit 1 tick earlier on average, giving `87.8855%` and `70.1799%` respectively (`95.8512%` unchanged). The current design enforces uniform `ticksInRegime = 0` reset on every transition so `87.7464%` and `69.9286%` match `E[D_s] = 15 + 1/(1 - p_ss)` across every regime.)*

#### Revised Default `4 × 4` Transition Matrix (`bps/step` when `ticksInRegime > MinDwellTicks = 15`)
| From \ To | `NORMAL` | `WHIPSAW` | `CRASH` | `RECOVERY` | Row Sum (`bps`) | Expected Duration $\mathbb{E}[D_s]$ (`ticks`) | Jump-Chain $\pi_{\text{jump}}$ | Stationary Occupancy |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **`NORMAL`** | `9935` | `45` | `20` | **`0` *(forbidden)*** | `10000` | **`168.8462`** | `0.362089` | **`76.5926%`** |
| **`WHIPSAW`** | `600` | `9250` | `150` | **`0` *(forbidden)*** | `10000` | **`28.3333`** | `0.288569` | **`10.2430%`** |
| **`CRASH`** | `100` | `300` | `7100` | **`2500`** | `10000` | **`18.4483`** | `0.187610` | **`4.3360%`** |
| **`RECOVERY`** | `270` | `40` | **`40` *(relapse)*** | `9650` | `10000` | **`43.5714`** | `0.161732` | **`8.8283%`** |

#### Stationary Conditional `WHIPSAW` Pulse Moments (`R5-01`)
Recall from §5.3 and §7.2 that inside a `WHIPSAW` episode of age $a \ge 1$ (`ticksInRegime`), the alternating pulse is $J(a) = (-1)^{\lfloor (a-1)/3 \rfloor}\cdot 75\text{ bps}$. Each `WHIPSAW` episode executes at least 16 ticks (the first 15 ticks are mandatory without sampling, and after executing tick 16 the generator samples the transition for tick 17 with self-transition $p_{WW} = 0.925$), so $P(D_W \ge a) = 1$ for $a = 1 \dots 16$ and $P(D_W \ge a) = 0.925^{a - 16}$ for $a \ge 16$, giving episode duration $D_W = 15 + \text{Geometric}_1(0.075)$ with $\mathbb{E}[D_W] = 15 + \frac{1}{0.075} = \frac{85}{3} = 28.333333333333\text{ ticks}$.

Because executing at least 16 ticks before the first possible regime exit (`16 mod 6 = 4`) is not a multiple of the 6-tick pulse period and episodes may terminate after any sampled tick (`>= 16`), the stationary renewal-age average $\mathbb{E}[J \mid \text{WHIPSAW}]$ is **non-zero**:
- **First 15 ticks ($a = 1 \dots 15$):** Cycles $a = 1..12$ (`+75`×3, `-75`×3, `+75`×3, `-75`×3) sum to `0`; ticks $a = 13, 14, 15$ each contribute `+75 bps`, summing to **`+225 bps`**.
- **Geometric tail ($a = 16 + k$, $k \ge 0$, aligned in 3-tick blocks $b \ge 0$):** At $k = 0,1,2$ ($a = 16,17,18$), $\lfloor (a-1)/3 \rfloor = 5$ (odd) gives `-75 bps`; subsequent 3-tick blocks alternate sign with factor $(-p_{WW}^3)^b$:
  $$\sum_{a=1}^{\infty} P(D_W \ge a)\, J(a) = 225 - 75\,(1 + p_{WW} + p_{WW}^2) \sum_{b=0}^{\infty} (-p_{WW}^3)^b = 225 - 75 \cdot \frac{1 + p_{WW} + p_{WW}^2}{1 + p_{WW}^3} = +108.587869484444\text{ bps}$$
- **Pulse Mean:** $\mathbb{E}[J \mid \text{WHIPSAW}] = \frac{108.587869484444}{28.333333333333} = \mathbf{+3.832513\text{ bps/session}}$ (`+3.832513040627 bps`).
- **Pulse Second Moment:** Since $J(a)^2 = (\pm 75)^2 = 5{,}625\text{ bps}^2$ for all $a \ge 1$, $\mathbb{E}[J^2 \mid \text{WHIPSAW}] = \mathbf{5{,}625.0000\text{ bps}^2}$ (`0.00005625` dimensionless).
- **Pulse Variance:** $\text{Var}(J \mid \text{WHIPSAW}) = \mathbb{E}[J^2 \mid W] - (\mathbb{E}[J \mid W])^2 = 5{,}625 - 14.688156 = \mathbf{5{,}610.311844\text{ bps}^2}$.
- **Stochastic Factor Variance:** $\text{Var}_{\text{stoch}}(R_{i,t} \mid W) = 10^{-8}\!\left[(\beta^{\text{mkt}}_{i,W}\sigma^{\text{mkt}}_W)^2 + (\beta^{\text{rate}}_{i,W}\sigma^{\text{rate}}_W)^2 + (\sigma_{\text{idio},i,W})^2\right]\sigma_Z^2$ (strictly independent of deterministic $J(a)$).

#### Expected Daily Log Growth & Second-Order Theoretical Stationary Benchmarks (`M-01`, `R3-01`, `R5-01`)
Using the second-order Taylor approximation $\ln(1 + R) \approx R - \tfrac{1}{2}R^2$ conditioned on regime $s$ ($J \equiv 0$ outside `WHIPSAW`):
$$g_{i,s} \approx \underbrace{10^{-4}\!\left(\mu_{i,s} + \beta^{\text{mkt}}_{i,s}\mathbb{E}[J \mid s]\right)}_{\mathbb{E}[R_{i,t} \mid s]} - \frac{1}{2}\Big[\underbrace{\text{Var}_{\text{stoch}}(R_{i,t} \mid s)}_{\text{stochastic factor + idio var.}} + 10^{-8}\left(\beta^{\text{mkt}}_{i,s}\right)^2\underbrace{\mathbb{E}[J^2 \mid s]}_{\text{pulse 2nd moment}}\Big]$$
*Why this avoids double-counting the pulse:* Because $\mathbb{E}[J^2 \mid W] = \text{Var}(J \mid W) + (\mathbb{E}[J \mid W])^2$, including $(\beta^{\text{mkt}}_{i,W})^2 \mathbb{E}[J^2 \mid W]$ once in the second-order term captures **both** the pulse variance and the squared pulse-mean term $(\beta^{\text{mkt}}\mathbb{E}[J])^2$ (we never add $\text{Var}(J)$ on top of $\mathbb{E}[J^2]$). *(Note: this standard geometric approximation drops only the $O(10^{-8}\mu_{i,s}^2 + 2\cdot 10^{-8}\mu_{i,s}\beta\mathbb{E}[J])$ drift-squared terms, whose stationary impact across all 7 assets is $\le 0.014\text{ bps/day}$.)*

Weighted by the full-precision stationary occupancies above, each benchmark multiplier is computed from unrounded inputs via $\text{multiplier}(T) = \exp(\mathbb{E}[g]\cdot 10^{-4} \cdot T)$. **These values are second-order theoretical stationary benchmarks only, not empirical simulation outcomes:**

| Asset ID | $g_{\text{NORMAL}}$ (`bps/d`) | $g_{\text{WHIPSAW}}$ (`bps/d`) | $g_{\text{CRASH}}$ (`bps/d`) | $g_{\text{RECOVERY}}$ (`bps/d`) | Full-Prec. Stationary $\mathbb{E}[g]$ (`bps/d`) | **Theoretical 504-Tick Benchmark** | **Theoretical 5,040-Tick Benchmark** |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **`EQ_BROAD`** | `+3.5588` | **`+0.8850`** | `-58.0963` | `+11.1000` | **`+1.2773`** | **`1.0665`** (+6.65%) | **`1.9036`** (+90.36%) |
| **`EQ_LARGECAP`** | `+3.2461` | **`+0.9789`** | `-50.5588` | `+9.7656` | **`+1.2565`** | **`1.0654`** (+6.54%) | **`1.8837`** (+88.37%) |
| **`EQ_MIDCAP`** | `+4.0174` | **`-0.9237`** | `-80.5213` | `+13.4238` | **`+0.6760`** | **`1.0347`** (+3.47%) | **`1.4060`** (+40.60%) |
| **`BOND_GOV_SHORT`** | `+2.1995` | **`+1.7798`** | `+3.4565` | `+1.9927` | **`+2.1894`** | **`1.1167`** (+11.67%) | **`3.0145`** (+201.45%) |
| **`BOND_GOV_MED`** | `+2.5637` | **`+0.9284`** | `+5.7530` | `+2.1470` | **`+2.4976`** | **`1.1341`** (+13.41%) | **`3.5212`** (+252.12%) |
| **`BOND_CORP_HG`** | `+2.8627` | **`+1.4696`** | `-8.3243` | `+3.9300` | **`+2.3292`** | **`1.1246`** (+12.46%) | **`3.2346`** (+223.46%) |
| **`GOLD`** | `+2.1869` | **`+0.4846`** | `+7.3364` | `+0.7156` | **`+2.1059`** | **`1.1120`** (+11.20%) | **`2.8904`** (+189.04%) |

*(Tail-path note: Under the current design, the second-order theoretical 5,040-tick benchmark `1.4060` maps `EQ_MIDCAP` `80.0000 INR` to `~INR 112.48`; under Revision 2's `-13.41 bps/day` matrix, `0.0012 × 80.0000` gave `~INR 0.096`, still above `INR 0.00005`. Extreme left-tail crash realizations remain governed fail-closed by `ErrGeneratedPriceNonPositive` with zero clamping.)*

### 7.3 Calibrated Parameter Tables, Annualized Vols & Worst-Case Bounds
- **Initial Base Prices (`Tick 0`, `INR`, `ScalePrice = 4`):** `EQ_BROAD: 100.0000`, `EQ_LARGECAP: 150.0000`, `EQ_MIDCAP: 80.0000`, `BOND_GOV_SHORT: 100.0000`, `BOND_GOV_MED: 100.0000`, `BOND_CORP_HG: 100.0000`, `GOLD: 500.0000`, `CASH_INR: 1.0000` (`Tradable: false`).
- **Common Factors (`bps/session`):** `NORMAL` (`85`, `22`, `J=0`), `WHIPSAW` (`190`, `45`, `|J_max|=75`), `CRASH` (`230`, `40`, `J=0`), `RECOVERY` (`120`, `25`, `J=0`).

| Asset ID | Regime | $\mu$ (`bps`) | $\beta^{\text{mkt}}$ | $\beta^{\text{rate}}$ | $\sigma_{\text{idio}}$ (`bps`) | Exact Stoch. Daily Vol (`bps`) | Exact Ann. Vol ($\sqrt{252}$) | Exact Worst-Case Return $R_{\min}$ ($|Z|=6$) |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **`EQ_BROAD`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+4.0` / `-0.5` / `-55.0` / `+12.0` | `1.00` (all) | `0.00` (all) | `40` / `85` / `95` / `60` | `93.94` / `208.15` / `248.85` / `134.16` | `14.91%` / `33.04%`*(35.12%)* / `39.50%` / `21.30%` | `-0.074600` / `-0.172550` / `-0.200500` / `-0.106800` |
| **`EQ_LARGECAP`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+3.6` / `-0.5` / `-48.0` / `+10.5` | `0.90` / `0.92` / `0.92` / `0.92` | `0.00` (all) | `35` / `75` / `80` / `50` | `84.13` / `190.21` / `226.22` / `121.19` | `13.35%` / `30.19%`*(32.12%)* / `35.91%` / `19.24%` | `-0.066540` / `-0.156830` / `-0.179760` / `-0.095190` |
| **`EQ_MIDCAP`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+4.8` / `-1.5` / `-75.0` / `+15.0` | `1.22` / `1.28` / `1.30` / `1.25` | `0.00` (all) | `70` / `135` / `145` / `95` | `125.11` / `278.16` / `332.30` / `177.55` | `19.86%` / `44.16%`*(46.71%)* / `52.75%` / `28.19%` | `-0.103740` / `-0.236670` / `-0.273900` / `-0.145500` |
| **`BOND_GOV_SHORT`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+2.2` / `+2.0` / `+3.5` / `+2.0` | `-0.02` / `-0.05` / `-0.10` / `-0.02` | `0.35` / `0.40` / `0.35` / `0.35` | `6` / `12` / `12` / `8` | `9.91` / `23.63` / `29.48` / `12.10` | `1.57%` / `3.75%`*(3.80%)* / `4.68%` / `1.92%` | `-0.009020` / `-0.023875` / `-0.029050` / `-0.011290` |
| **`BOND_GOV_MED`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+2.6` / `+1.5` / `+6.0` / `+2.2` | `-0.05` / `-0.10` / `-0.20` / `-0.05` | `1.00` / `1.10` / `1.00` / `1.00` | `15` / `30` / `35` / `20` | `26.96` / `60.92` / `70.29` / `32.57` | `4.28%` / `9.67%`*(9.74%)* / `11.16%` / `5.17%` | `-0.024490` / `-0.059700` / `-0.072000` / `-0.030380` |
| **`BOND_CORP_HG`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+2.9` / `+1.0` / `-8.0` / `+4.0` | `+0.10` / `+0.18` / `+0.25` / `+0.15` | `0.85` / `0.95` / `0.85` / `0.85` | `18` / `35` / `45` / `25` | `27.31` / `64.98` / `80.54` / `37.42` | `4.34%` / `10.32%`*(10.54%)* / `12.79%` / `5.94%` | `-0.026830` / `-0.068420` / `-0.082700` / `-0.038150` |
| **`GOLD`** | `NORMAL` / `WHIPSAW` / `CRASH` / `RECOVERY` | `+2.4` / `+1.5` / `+8.0` / `+1.0` | `-0.05` / `-0.10` / `-0.28` / `-0.05` | `0.20` / `0.25` / `0.25` / `0.20` | `65` / `110` / `95` / `75` | `65.29` / `112.19` / `115.21` / `75.41` | `10.36%` / `17.81%`*(17.85%)* / `18.29%` / `11.97%` | `-0.043950` / `-0.084750` / `-0.100840` / `-0.051500` |

*(8th asset **`CASH_INR`**: `0 bps`, `0.00%` vol, `R_min = 0.000000`, constant `1.0000 INR`.)*

---

## 8. Cash Treatment (`UD-008` Resolved) & Bond Scope

- **`UD-008` Resolved (`M-04`):** Cash interest rate = **`0 bps`**; `Portfolio.Cash` is authoritative; `CASH_INR` stays fixed at `1.0000 INR` (`Tradable: false`); `INV-04` conservation remains `Cash_t = Cash_0 - Buys + Sells - Fees`. Future cash yield requires explicit cash ledger credits, never `CASH_INR` price changes.
- **Bond Scope:** Simplified synthetic total-return process, explicitly not yield-curve, coupon, convexity, or duration pricing.

---

## 9. Complete Standalone Interface, Schedule & Calendar Contracts (`M-02`, `R2-02`)

### 9.1 Deterministic Synthetic 252-Session Calendar (`calendar.go`)
- **Fixed Numeric IST Zone:** `time.FixedZone("IST", 5*3600+30*60)` (`09:15:00+05:30`; zero OS `tzdata` lookup, zero `time.Now()`). Does not claim real NSE/BSE holiday parity.
- **`TimestampForTick(startYear int, tick int) (time.Time, error)` (`T-05-F-04`):** Rejects `startYear < 1900 || startYear > 9999`, `tick < 0`, or `startYear + (tick - 1)/252 > 9999` (for `tick >= 1`). Tick `0` maps to `startYear-01-01 09:15 IST`. For `tick >= 1`, using Euclidean integer **floor** division `y = floor((tick - 1) / 252)`, `s = (tick - 1) % 252`, `year = startYear + y`: enumerates all Mon–Fri weekdays in Gregorian `year` (excluding `Jan 1` when `y == 0` so Tick `0 < Tick 1`), and uniformly drops `toDrop = W_y - 252` weekdays at exact floor-division indices `dropIdx[h] = 1 + floor((h * (W_y - 1)) / toDrop)` for `h = 0..toDrop-1` (identical to Go non-negative integer `/` and Python `//`, with `W_y >= 260` and `toDrop >= 8`), returning session `s`. Guaranteed exact `252` sessions/year across common, leap (`2028`), and century (`2100`) years.

### 9.2 `RegimeSchedule` & Deterministic Presets (`regime.go`)
```go
type RegimeSegment struct {
    StartTick int    // inclusive, >= 1
    EndTick   int    // inclusive, >= StartTick
    Regime    Regime // NORMAL | WHIPSAW | CRASH | RECOVERY
}
type RegimeSchedule []RegimeSegment
```
- **`(RegimeSchedule).Validate(totalTicks int) error`:** Rejects `totalTicks <= 0`, empty slices, `segments[0].StartTick != 1`, `segments[len-1].EndTick != totalTicks`, invalid `Regime`, `StartTick > EndTick`, and any gap or overlap (`segments[k].StartTick != segments[k-1].EndTick + 1`). `RegimeAt(0)` returns `segments[0].Regime` (baseline state on Tick `0` with zero return applied).
- **Standard 504-Tick Stress Presets (Validated Contiguous Schedules Over `1..504`):**
  1. **`PresetNormalGrowth()`:** `[1..504] NORMAL` (2-year steady expansion).
  2. **`PresetHighVolWhipsaw()`:** `[1..126] NORMAL`, `[127..378] WHIPSAW` (252 ticks high-vol oscillation), `[379..504] NORMAL`.
  3. **`PresetSharpCrash()`:** `[1..160] NORMAL`, `[161..225] CRASH` (65 ticks acute drawdown, ~`-30%` to `-40%` expected broad/mid-cap drop), `[226..350] RECOVERY` (125 ticks rebound), `[351..504] NORMAL`.
  4. **`PresetFullCycle()`:** `[1..100] NORMAL`, `[101..190] WHIPSAW` (90 ticks), `[191..255] CRASH` (65 ticks), `[256..375] RECOVERY` (120 ticks), `[376..504] NORMAL`.
- Plus configurable `NewSingleRegimeSchedule(regime Regime, totalTicks int)` helper used by deterministic correlation fixtures and multi-year stress tests (e.g., `100`-tick pure `CRASH` and `5,040`-tick `WHIPSAW`/`NORMAL`/`PresetFullCycle`-repeated schedules).

### 9.3 `GeneratorConfig` & `Generator` (`generator.go`)
```go
type GeneratorConfig struct {
    Seed           uint64
    ScenarioID     string
    TotalTicks     int                           // default: domain.SimulationTotalTicks (504); must be > 0
    StartYear      int                           // default: 2025; must satisfy 1900 <= StartYear and StartYear + (TotalTicks - 1)/252 <= 9999
    InitialPrices  map[domain.AssetID]domain.Money // default: DefaultInitialPrices(); all 8 keys, 4dp INR, tradable >= 10.0000
    RegimeSchedule RegimeSchedule                // mutually exclusive with MarkovConfig; exactly one must be non-empty/non-nil
    MarkovConfig   *MarkovRegimeConfig           // validated 4x4 10000-bps matrix + MinDwellTicks >= 1
    ModelParams    MarketModelParams             // default: DefaultMarketModelParams(); validated R_min(s) > -0.90
}
```
- `DefaultGeneratorConfig(seed uint64, scenarioID string, schedule RegimeSchedule) GeneratorConfig` populates approved defaults (`TotalTicks: 504`, `StartYear: 2025`, `InitialPrices: DefaultInitialPrices()`, `ModelParams: DefaultMarketModelParams()`).
- `(GeneratorConfig).Validate() error` rejects blank `ScenarioID`, `TotalTicks <= 0`, out-of-range `StartYear`, missing/invalid `InitialPrices` (`tradable < 10.0000 INR` or `CASH_INR != 1.0000 INR` or `> 4` dp), invalid `RegimeSchedule`/`MarkovConfig` (or both/neither provided), and any `ModelParams` violating `R_min(s) > -0.90`.
- `NewGenerator(cfg GeneratorConfig) (*Generator, error)` validates `cfg`, seeds the 3 `PCG32` streams (`StreamRegime`, `StreamFactors`, `StreamIdio`), and builds Tick `0` `MarketSnapshot`. `GenerateAll() ([]MarketSnapshot, error)` produces `TotalTicks + 1` snapshots (`0..TotalTicks`) cleanly. `NewMarketAgent(cfg)` wraps `NewGenerator(cfg)` directly so generator and agent share exact configuration validation and state transitions.

### 9.4 `MarketSnapshot` (`snapshot.go`) & `MarketAgent` (`agent.go`)
- **`MarketSnapshot` (Immutable-by-Interface):** Unexported fields (`tick`, `timestamp`, `regime`, `prices`, `seed`, `scenarioID`, `prngVersion`).
  - `NewMarketSnapshot(SnapshotInput) (MarketSnapshot, error)`: fails closed on `Tick < 0`, `Timestamp.IsZero()`, `!Regime.Validate()`, blank `ScenarioID`/`PRNGVersion`, `len(Prices) != 8`, missing/unregistered/key-mismatched `AssetID`, `mp.Tick != Tick`, failing `mp.Validate()`, non-4dp price, or `CASH_INR != 1.0000 INR`; defensively clones input map.
  - Accessors: `Tick()`, `Timestamp()`, `Regime()`, `Seed()`, `ScenarioID()`, `PRNGVersion()`, `Price(id) (domain.MarketPrice, error)` (errors with `ErrSnapshotUninitialized` on zero-value or `ErrAssetPriceMissing` on unknown/missing asset), `PricesMap()` (fresh 8-entry map clone), `OrderedPrices()` (fresh 8-element canonical slice clone), `Validate() error`, and `Equals(other MarketSnapshot) bool` (exact comparison of `tick`, `timestamp.Equal`, `regime`, `seed`, `scenarioID`, `prngVersion`, and all 8 `prices` via `Amount.Equal` & `Currency`).
- **`MarketAgent`:**
  - `ErrHorizonComplete` (`currentTick >= TotalTicks`), `ErrTickOutOfRange` (`tick < 0 || tick > currentTick`).
  - `NewMarketAgent(cfg GeneratorConfig) (*MarketAgent, error)` (initializes at Tick `0`).
  - `CurrentSnapshot() MarketSnapshot`, `AdvanceTick(ctx context.Context) (MarketSnapshot, error)` (checks `ctx.Err()` first, returns `ErrHorizonComplete` past `TotalTicks`, generates Tick `currentTick+1` cleanly failing closed on `ErrGeneratedPriceNonPositive`), `SnapshotAt(tick int) (MarketSnapshot, error)` (enforces `0 <= tick <= currentTick`), `Reset() error` (resets cursor, streams, and history to Tick `0`).

---

## 10. Revised Testing Plan & Acceptance Criteria

1. **Deterministic Replay & Seed Sensitivity:** Identical `(Seed, Config)` $\implies$ `snapA.Equals(snapB)` across all 505 snapshots (`0..504`, 504 returns); distinct seeds diverge meaningfully on all 7 tradable assets (`CASH_INR == 1.0000 INR`).
2. **`PCG32` / `SplitMix64` / Irwin-Hall Sampler:** Canonical `PCG32` reference vector test + unbiased `NextUint32N` + empirical 50,000-draw Irwin-Hall $K=12$ sanity check (mean `~0`, var `~1`, excess kurtosis `~ -0.10`).
3. **Unit Safety, Worked Examples & `WHIPSAW` Phase (`L-01`):** Static/compile-time `BasisPoints` boundary; Worked Examples 1 (`100.6200`) & 2 (`47.59065 -> 47.5906` half-even); `WHIPSAW` phase reset test proving `+75` × 3 then `-75` × 3 both on initial entry (`PresetHighVolWhipsaw` tick 127) and upon Markov re-entry after leaving `WHIPSAW`.
4. **Long-Horizon & Fail-Closed Positivity Tests (`M-01 #6`, `M-02`):**
   - **504-tick & 5,040-tick deterministic stress positivity:** Evaluate explicit deterministic schedules (`PresetNormalGrowth`, `PresetHighVolWhipsaw`, and `5,040`-tick `PresetFullCycle`-repeated schedules) proving all prices stay strictly `>= 0.0001 INR` and `Equal(RoundPrice(...))`.
   - **5,040-tick probabilistic Markov stress:** Separate suite evaluating multiple seeds under revised `MarkovRegimeConfig` verifying positive long-run portfolio survival and valid snapshots.
   - **Deliberate underflow probe:** Extreme continuous negative-drift fixture pushed past `0.00005 INR` proving fail-closed `ErrGeneratedPriceNonPositive` (zero silent clamping).
5. **Synthetic 252-Session Calendar:** Exact `252` sessions/year (`2025` Jan 2..Dec 31, `2026` Jan 1..Dec 31), `Tick 0 < Tick 1`, year-boundary monotonicity, `2028` leap-year handling, and invalid `StartYear` rejection.
6. **Markov State Machine & Positive Equity Log Growth (`M-01`):** Prohibited `NORMAL/WHIPSAW -> RECOVERY`, row-sum `!= 10000` rejection, `MinDwellTicks` enforcement, self-transitions, `RECOVERY -> CRASH` relapse, and multi-seed empirical Markov occupancy/growth verification.
7. **Regime-Specific Empirical Correlation Fixtures (`R2-05`):** Pure `NORMAL` schedule (`504 × 20 = 10,080` obs) and pure `CRASH` schedule (`100 × 40 = 4,000` obs) within §7.1 provisional thresholds (`±0.05`–`±0.07`, $> 4 \times \text{SE}_s$); `WHIPSAW` > `NORMAL` vol & `PresetSharpCrash` MDD `>= 15%`.
8. **Snapshot Immutability, Config/Agent Validation & Isolation:** Input/output mutation tests on `PricesMap()`/`OrderedPrices()`; `GeneratorConfig.Validate`, `RegimeSchedule.Validate` gap/overlap rejection, `ErrHorizonComplete`, `ErrTickOutOfRange`, `ctx.Err()`; zero `float64` scan; import isolation check (`go list`).
