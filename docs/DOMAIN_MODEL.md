# PULSE — Financial Domain Model

> **Audience:** Designed for both AI coding agents and the human developer (CS/Go/PostgreSQL background, learning financial engineering concepts).
> **Status:** Core Types & Financial Math Accepted (`TASK-003`, 2026-12-04; re-reviewed in `docs/reviews/TASK-003-REVIEW-2.md` with `R-01`–`R-05` cleanup completed). Policy enforcement rules and agent algorithms remain in `TASK-005`–`TASK-008`.

---

## 1. Core Financial Concepts Explained Simply

### 1.1 Asset Classes: Equities, Bonds & Cash
A portfolio allocates a client's money across different types of assets with different risk/return profiles:
- **Equities (Stocks / Equity ETFs):** Ownership shares in companies. Higher expected long-term return, but higher short-term price swings (volatility) and larger drawdowns during market crashes.
- **Bonds (Fixed-Income / Bond Funds):** Loans to governments or corporations that pay steadier returns and fluctuate less than equities, acting as a stabilizer during equity downturns.
- **Cash (Money-Market / Cash Reserve):** Uninvested currency (plus optional minimal risk-free yield). Zero or near-zero price volatility, provides liquidity to pay fees, fund buys, and protect conservative clients.

### 1.2 Portfolio Valuation (Mark-to-Market)
At any simulation tick $t$, the total value (Net Asset Value, or **NAV**) of a client's portfolio is:

$$V_t = C_t + \sum_{i=1}^{N} q_{i,t} \cdot p_{i,t}$$

Where:
- $C_t$ = settled cash balance at tick $t$
- $q_{i,t}$ = quantity (units/shares) held of asset $i$
- $p_{i,t}$ = current market price of asset $i$ from `MarketSnapshot(t)`

### 1.3 Asset Weights & Exposure
- **Asset Weight ($w_{i,t}$):** The fraction of total portfolio value invested in asset $i$:
  $$w_{i,t} = \frac{q_{i,t} \cdot p_{i,t}}{V_t}, \quad w_{\text{cash},t} = \frac{C_t}{V_t}, \quad w_{\text{cash},t} + \sum_{i=1}^{N} w_{i,t} = 1$$
- **Asset-Class Exposure:** Sum of weights of all instruments belonging to an asset class (e.g., total Equity exposure = $\sum_{i \in \text{Equities}} w_i$).
- **Concentration Exposure:** Weight of any single instrument $w_i$ (e.g., capped at 25% so no single asset dominates portfolio risk).

### 1.4 Returns
- **Single-Period Simple Return ($r_t$):** Percentage change in portfolio value between tick $t-1$ and $t$ (assuming no external cash deposits/withdrawals during the simulation):
  $$r_t = \frac{V_t - V_{t-1}}{V_{t-1}}$$
- **Cumulative Return ($R_T$):** Total percentage growth from initial value $V_0$ to $V_T$:
  $$R_T = \frac{V_T - V_0}{V_0}$$
- **Annualized Return:** Scales cumulative return over $Y$ years (here $Y = 2$ for 24 months):
  $$R_{\text{ann}} = (1 + R_T)^{1/Y} - 1$$

### 1.5 Volatility (Risk)
Volatility ($\sigma$) measures how wildly returns bounce up and down over time.
- **Periodic Volatility:** Sample standard deviation of periodic returns $r_1, \dots, r_k$:
  $$\sigma_{\text{period}} = \sqrt{\frac{1}{k - 1} \sum_{t=1}^{k} (r_t - \bar{r})^2}$$
- **Annualized Volatility:** Scaled by $\sqrt{P}$, where $P$ is periods per year (e.g., $P = 252$ for daily trading ticks, $P = 52$ for weekly, $P = 12$ for monthly):
  $$\sigma_{\text{ann}} = \sigma_{\text{period}} \cdot \sqrt{P}$$

### 1.6 Sharpe Ratio (Risk-Adjusted Return)
Measures how much excess return a portfolio earns per unit of volatility:

$$\text{Sharpe} = \frac{R_{\text{ann}} - R_f}{\sigma_{\text{ann}}}$$

Where $R_f$ is the assumed annual risk-free rate (e.g., cash yield). Higher Sharpe means better return for the risk taken.

### 1.7 Maximum Drawdown (MDD)
Maximum Drawdown measures the worst peak-to-trough percentage drop a portfolio experienced—critical for evaluating downside risk:

$$\text{Peak}_t = \max_{0 \le s \le t} V_s, \quad \text{DD}_t = \frac{\text{Peak}_t - V_t}{\text{Peak}_t}, \quad \text{MDD}_T = \max_{0 \le t \le T} \text{DD}_t$$

*Example:* If a portfolio grows from \$100k to \$120k and then drops to \$96k, the drawdown is $(120 - 96) / 120 = 20\%$.

### 1.8 Risk Tolerance
A client's **Risk Tolerance** quantifies how much volatility and drawdown they can accept, mapped to concrete numerical limits in their policy:
- *Conservative:* Low equity cap (e.g., max 30% equity), high bond/cash floor, tight max volatility & drawdown threshold.
- *Balanced / Moderate:* Mid equity target (e.g., 40–60% equity), moderate concentration and drawdown limits.
- *Growth / Aggressive:* Higher equity cap (e.g., up to 80–90% equity), higher volatility ceiling, still bound by cash floor & concentration limits.

### 1.9 Portfolio Rebalancing & Drift
As market prices change, a client's actual weights $w_{i,t}$ drift away from their target weights $w_i^*$.
- **Drift:** $\Delta w_i = |w_{i,t} - w_i^*|$.
- **Drift-Band Rebalancing:** If any asset drifts beyond a tolerance band (e.g., $\pm 3\%$ or $\pm 5\%$), the Portfolio Agent proposes SELLs on overweight assets and BUYs on underweight assets to move back toward $w_i^*$—subject to Risk, Compliance, and transaction cost efficiency.

### 1.10 Investment Suitability & Client-Specific Constraints
**Suitability** means every asset and resulting portfolio state matches the client's profile, horizon, and explicit restrictions:
- **Asset-Class Min/Max Bounds:** e.g., `equity_weight in [min_eq, max_eq]`, `bond_weight in [min_bond, max_bond]`.
- **Minimum Cash Reserve:** e.g., `cash_weight >= min_cash_pct` (never spend cash below safety floor).
- **Single-Asset Concentration Limit:** e.g., `w_i <= max_single_asset_pct`.
- **Prohibited / Restricted Assets or Sectors:** e.g., ESG exclusion list or client ban on high-beta equity/junk bonds.
- **Risk Suitability:** Asset risk tier cannot exceed client's permitted risk tier; projected post-trade volatility/exposure cannot breach client's ceiling.
- **Turnover / Order Caps:** Prevents excessive churning or single oversized orders.

### 1.11 Transaction Costs
Real trades are not free. Every executed trade incurs a deterministic transaction cost:
- **Explicit Fee / Commission:** e.g., fixed basis points (`fee_bps`) of notional trade value $|q_{\text{trade}} \cdot p_i|$ (or fixed minimum + bps).
- **Slippage (Optional/Configurable):** Price impact proportional to trade size/volatility regime.
- **Financial Conservation Rule:**
  - On **BUY**: `cash_after = cash_before - (qty * price + fee)` (must keep `cash_after >= min_cash_reserve`).
  - On **SELL**: `cash_after = cash_before + (qty * price - fee)`.
  - Transaction costs reduce portfolio NAV directly; therefore Portfolio Agent should skip tiny rebalances where fee outweighs drift benefit.

---

## 2. Conceptual Domain Entities (Not Finalized Structs)

1. **`ClientProfile`:** Client ID, investment objective (`PRESERVATION`, `INCOME`, `BALANCED`, `GROWTH`), risk tolerance tier, time horizon.
2. **`ConstraintPolicy` (Versioned):** `policy_id`, `version`, `target_weights`, `min/max_class_weights`, `max_single_asset_weight`, `min_cash_ratio`, `max_volatility`, `max_drawdown_limit`, `prohibited_instruments`, `max_turnover_per_tick`.
3. **`Instrument`:** Ticker/ID, name, asset class (`EQUITY`, `BOND`, `CASH`), risk tier, sector/tag metadata.
4. **`MarketSnapshot`:** Simulation tick index, simulated timestamp, map of `instrument_id -> price`, regime tag (`NORMAL`, `HIGH_VOL`, `CRASH`, `RECOVERY`).
5. **`PortfolioState`:** `client_id`, `account_version`, `cash_balance`, `holdings` (`instrument_id -> quantity`), `peak_nav`, rolling return statistics.
6. **`TradeProposal`:** `proposal_id`, `idempotency_key`, `client_id`, `tick`, `instrument_id`, `side` (`BUY`/`SELL`), `quantity`, `reference_price`, `estimated_fee`, `rationale`.
7. **`RiskAssessment`:** `proposal_id`, pre-trade & post-trade projected weights, projected volatility, current drawdown, risk flags.
8. **`ComplianceDecision`:** `decision_id`, `proposal_id`, `policy_version`, `account_version`, `verdict` (`APPROVED`/`REJECTED`), `violated_rules[]`, `checked_at_tick`.
9. **`ExecutionRecord`:** `execution_id`, `proposal_id`, `decision_id`, `idempotency_key`, `executed_qty`, `executed_price`, `fee_charged`, `status` (`EXECUTED`/`FAILED_ROLLED_BACK`/`DUPLICATE_IGNORED`).
10. **`AuditEvent`:** Append-only record linking `run_id`, `tick`, `client_id`, `stage`, `entity_id`, `payload_json`, `created_at`.

---

## 3. Implemented Domain Conventions (`src/pkg/domain/`, `TASK-003` + Correction Pass)

1. **Numeric Engine (`ADR-009`, `R-01`):** All monetary amounts, prices, fractional quantities, weights, returns, volatility, drawdown, and fees use `github.com/shopspring/decimal` (`v1.6.0`). Square roots use deterministic Newton-Raphson iteration (`domain.DecimalSqrt`) in decimal arithmetic with deep guard precision (`>= 44` decimal places, scaling via `-approxExp + 32`) and `1e-36` tolerance—**zero `float64` in financial math**. Note (`R-01`): for adversarial inputs whose true square root lies within `~1e-44` of an exact 16dp tie, a `1 ulp` (`1e-16`) deviation at 16dp is a documented finite-guard limitation and does not affect 8dp volatility/return metrics.
2. **Rounding Policy:** `RoundHalfToEven` (Banker's Rounding via `decimal.RoundBank`):
   - `ScaleMoney = 2` (INR paisa, `0.01 INR`)
   - `ScalePrice = 4` (`0.0001 INR`)
   - `ScaleQuantity = 6` (`0.000001` units)
   - `ScaleWeight = 6` (`0.000001`, 1 bps = `0.0001`)
   - `ScaleMetric = 8` (`0.00000001`)
   - `IntermediateDivisionPrecision = 16`
3. **Canonical NAV vs. Position Display Rounding (`ADR-012`, `M-01`):**
   - `CalculatePortfolioValue` computes canonical NAV by retaining exact unrounded `q_i * p_i` (`CalculatePositionValueExact`), summing with settled cash, and rounding once at `ScaleMoney`.
   - `CalculatePositionValue` returns `RoundMoney(q_i * p_i)` as a display/single-position settlement value only. Because each rounded position can differ from its exact value by up to `±0.005 INR`, `Cash + sum(CalculatePositionValue)` can differ from canonical NAV (e.g., cash `10.00` + three `0.005` positions gives display sum `10.00` vs. canonical NAV `10.02`). Persistence and ledger reconciliation must use exact `q_i * p_i` (or `Cash + Holdings`) rather than summing 2dp display values.
4. **Weight-Sum Tolerance, Category Upper Bound & Cash Separation (`ADR-012`, `ADR-013`, `ADR-014`, `L-05`, `L-06`, `R-02`):**
   - Individual asset weights and `cashWeight` are rounded independently to `ScaleWeight` (6dp), so `w_cash + sum(w_i) = 1` holds within `weightSumTol = 0.0001` (1 bps).
   - Note (`R-02`): Because allocation sums are accepted in `[0.9999, 1.0001]`, `CalculateCategoryWeights` outputs lie in `[0, 1 + weightSumTol]` (up to `1.000100` if a single category holds a `1.0001` allocation), even though every individual weight is strictly in `[0, 1]`. Downstream compliance rules (`TASK-008`) must account for this 1-bps tolerance.
   - `Portfolio.Positions`, `TradeProposal`, and `CalculateCategoryWeights` `assetWeights` reject `CASH_INR` so settled cash in `Portfolio.Cash` / `cashWeight` is never double-counted.
   - `CalculateCategoryWeights` and `CalculatePortfolioDrift` fail closed on any individual weight outside `[0, 1]` or total outside `1 ± 0.0001`.
5. **Transaction Cost Settlement (`ADR-012`, `L-01`):**
   - Percentage fees (`RateBps` in `[0, 10000]`) are computed from **unrounded** `ExactNotional = quantity * unitPrice`, compared against `MinimumFee` (enforced at `ScaleMoney`), and rounded once to `ScaleMoney`. Trades whose rounded `GrossNotional` is `0.00 INR` fail closed with `ErrZeroSettlementNotional`.
6. **Returns, Volatility & Drawdown (`ADR-010`, `ADR-012`, `M-02`, `L-03`):**
   - 24 months = `504` daily trading ticks (`252` trading days/year), though variable `HorizonTicks > 0` and `Tick >= 0` are accepted to support shorter windows and 10x scale runs.
   - Simple returns reject `prevValue <= 0` or `currValue < 0`; `CalculateVolatility` rejects impossible simple returns `< -1` (while allowing positive returns `> 1`).
   - `CalculateMaxDrawdown` preserves exact input precision on `PeakValue` and `TroughValue` so `(PeakValue - TroughValue) / PeakValue` reproduces `MaxDrawdown`.
7. **Base Currency & Fixed 8-Instrument Universe (`ADR-011`, `ADR-014`, `R-05`):** Base currency `INR` (`CurrencyINR`) with strict currency-mismatch errors; fractional quantities permitted; `Position`, `MarketPrice`, `TradeProposal`, `AllocationWeights`, and `CalculateCategoryWeights` enforce membership in the fixed 8-instrument `DefaultUniverse`:
   - Equities (`EQUITY`): `EQ_BROAD` (Broad-Market Equity), `EQ_LARGECAP` (Large-Cap Equity), `EQ_MIDCAP` (Mid-Cap Equity)
   - Bonds (`BOND`): `BOND_GOV_SHORT` (Short-Duration Government Bond), `BOND_GOV_MED` (Medium-Duration Government Bond), `BOND_CORP_HG` (High-Grade Corporate Bond)
   - Gold (`GOLD`): `GOLD` (Gold)
   - Cash (`CASH`): `CASH_INR` (Cash, `Tradable: false`)

---

## 4. Explicit Assumptions & Limitations

1. **Synthetic Market Data:** Market prices and the 8 synthetic instruments are simulation abstractions, not real investment products.
2. **No External Cash Flows (Baseline):** Baseline 24-month simulation assumes closed accounts (no mid-simulation client deposits/withdrawals) so return and conservation math remain exact and unambiguous.
3. **No Short Selling or Leverage:** Long-only accounts (`quantity >= 0`, `cash >= 0`).
4. **No Tax or Dividend Complexity in MVP:** Total-return synthetic prices are modeled directly.
5. **No Jurisdiction-Specific Legal Claims:** PULSE enforces configurable mathematical and policy constraints; it does not claim legal compliance with SEBI, SEC, FINRA, or MiFID II regulations.

---

## 5. Remaining Financial-Domain Questions (`TASK-008`)

*(Items `UD-001`, `UD-002`, `UD-005`, and fractional quantities are now resolved via `ADR-009`–`ADR-011`.)*

1. **Drawdown Breach Policy (`TASK-008` Compliance Engine):** When a market crash pushes a portfolio past its `max_drawdown_limit` passively (without trading), confirm that Compliance should permit *risk-reducing* sells (e.g., Equity -> Bond/Cash) while blocking *risk-increasing* buys.
