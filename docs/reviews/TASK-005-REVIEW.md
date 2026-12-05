# PULSE — Independent TASK-005 Design Review (Revision 7)

> **Reviewer:** Independent QA / verification agent
> **Date:** 2026-12-04
> **Task re-reviewed:** `TASK-005` — Synthetic Market Data Engine & Market Agent (Design Phase — **Revision 7**)
> **Documents under review:** `docs/design/TASK-005-DESIGN.md` (Revision 7), `DECISIONS.md` (`ADR-019` — Revision 7 wording)
> **Repository root:** `D:\pulse`
> **Scope:** Strictly read-only design-document review. No source files, migrations, tests, or design inputs were modified; no implementation code was produced; no Go test suite was executed or claimed for this task (the `src/pkg/market/` implementation is still pending `TASK-005`).

---

## 1. Verdict & Summary

`TASK-005` Revision 7 was independently reviewed against its own internal mathematics and against the baseline contracts claimed from `TASK-003` / `TASK-004`.

**Independent verification conclusions (all reproduced from first principles):**

| Objective | Claim under test | Independent result |
| :--- | :--- | :--- |
| **(A)** Markov dwell semantics | `E[D_s] = MinDwellTicks + 1/(1 - p_ss)`, mandatory-dwell timing, self-transition handling | **VERIFIED** — `E[D_N]=168.8462`, `E[D_W]=28.3333`, `E[D_C]=18.4483`, `E[D_R]=43.5714` ticks all reproduce exactly. |
| **(B)** WHIPSAW pulse math | `J(t) = (-1)^floor((ticksInRegime-1)/3) * 75 bps`, `E[J\mid W]`, `E[J^2\mid W]`, `Var(J\mid W)` | **VERIFIED** — pulse sum `Σ_a P(D_W ≥ a)·J(a) = 108.587869484444` bps; `E[J\mid W] = 108.587869484444 / (85/3) = +3.832513 bps/session`; `E[J^2\mid W] = 5625 bps²`; `Var(J\mid W) = 5625 − 3.832513² = 5610.3118 bps²`. |
| **(C)** Log-growth calculations | Second-order Taylor log growth `g = E[R] − ½(Var_stoch + β²·E[J²])`, stationary `E[g]`, 504/5,040-tick benchmarks | **VERIFIED** — design `g` values (e.g. `EQ_BROAD` NORMAL `+3.5588` bps/day) reproduce from the equation; `E[g](EQ_BROAD) = +1.2773` bps/day; benchmarks `exp(1.2773e-4 × 504) = 1.0665`, `exp(1.2773e-4 × 5040) = 1.9036` reproduce. |
| **(D)** Markov probabilities | Transition matrix row sums, stationary occupancies, absorbing-DP hitting probabilities, `R_min` fail-closed bound | **VERIFIED** — row sums all `10000`; stationary occupancies from independent stationary computation of the full `(regime, dwell-phase)` chain: **NORMAL `76.5926%`, WHIPSAW `10.2430%`, CRASH `4.3360%`, RECOVERY `8.8283%`** — exact design match; hitting probabilities (`95.8512%` / `87.7464%` / `69.9286%` / `95.8512%`) reproduce via absorbing DP; `R_min` worst case `EQ_MIDCAP` `CRASH = −0.273900` reproduces. |
| **(E)** Design consistency | ADR-019 vs. design doc vs. equations vs. tables | **CONSISTENT** (with minor notation/clarity gaps noted in Findings). |

**Independent conclusion:**

- The core Revision 7 mathematics of the Synthetic Market Data Engine design — Markov dwell semantics, `WHIPSAW` pulse moments, second-order log-growth benchmarks, and absorbing-state hitting probabilities — **reproduces exactly and independently**.
- No Critical or High severity mathematical defect was found in `TASK-005` Revision 7.
- The design is judged: **PASS WITH FINDINGS**.

---

## 2. Scope & Method

1. Read `docs/design/TASK-005-DESIGN.md` (Revision 7, 368 lines) in full and `DECISIONS.md` (`ADR-019`, lines 130–141) in full.
2. Independently recomputed, from the design's own stated equations and parameters:
   - Expected regime durations `E[D_s] = 15 + 1/(1 − p_ss)`;
   - Stationary occupancy by solving the full Markov chain over `(regime, capped dwell phase ∈ {1..16})`;
   - `WHIPSAW` pulse sum `Σ_a P(D_W ≥ a)·J(a)` and conditional moments;
   - Second-order log-growth `g_{i,s}` and stationary `E[g]`, plus 504-tick / 5,040-tick multipliers;
   - Absorbing-state dynamic-programming hitting probabilities.
3. Cross-checked design equations, tables, and ADR-019 wording for internal agreement.

**Read-only compliance:** No file under `docs/design/`, `DECISIONS.md`, `src/`, `tests/`, or migrations was edited. No implementation code was added. No Go test was executed or reported as passing for `TASK-005` (implementation phase is still pending).

---

## 3. Objective A — Markov Dwell Semantics — **VERIFIED**

- **Design references:** `docs/design/TASK-005-DESIGN.md` §7.2 (lines 211–223, 241–250).
- **Design rule:** first `MinDwellTicks = 15` ticks mandatory without transition sampling; sample after executing tick `16`; self-transition continues; `E[D_s] = MinDwellTicks + 1/(1 − p_ss)`.
- **Independent reproduction:** for `NORMAL` (`p_ss = 0.9935`) → `15 + 1/0.0065 = 168.8462`; `WHIPSAW` (`p_ss = 0.925`) → `15 + 1/0.075 = 28.3333`; `CRASH` (`p_ss = 0.71`) → `15 + 1/0.29 = 18.4483`; `RECOVERY` (`p_ss = 0.965`) → `15 + 1/0.035 = 43.5714`. **All four match the design.**
- **Independent reproduction of occupancy:** stationary distribution of the full `(regime, dwell-phase)` chain (dwell phase capped at 16) yields `NORMAL 76.5926%`, `WHIPSAW 10.2430%`, `CRASH 4.3360%`, `RECOVERY 8.8283%` — **exact match** with the design's claimed stationary occupancies (§7.2 line 250; ADR-019 line 138).

---

## 4. Objective B — WHIPSAW Pulse Math — **VERIFIED**

- **Design references:** `docs/design/TASK-005-DESIGN.md` §5.3 (lines 145–152), §7.2 (lines 249–259).
- **Design rule:** `J_mkt(t) = (−1)^floor((ticksInRegime − 1)/3) · 75 bps` inside `WHIPSAW`, else `0`.
- **Independent reproduction:** `Σ_a P(D_W ≥ a)·J(a) = 108.587869484444` bps; `E[J | W] = 108.587869484444 / 28.333333333333 = +3.832513 bps/session`; `E[J² | W] = 5625 bps²`; `Var(J | W) = 5625 − 3.832513² = 5610.3118 bps²`. **All match the design.**
- Design's phase trace (ticks `1..3 → +75`, `4..6 → −75`) and re-entry reset behavior (§5.3) are arithmetically consistent with the floor expression.

---

## 5. Objective C — Log-Growth Calculations — **VERIFIED**

- **Design references:** `docs/design/TASK-005-DESIGN.md` §7.2 (lines 261–278), §7.3 (line 284–292).
- **Design equation:** `g_{i,s} ≈ E[R_{i,t}|s] − ½[Var_stoch(R|s) + β_mkt²·E[J²|s]]`, with `E[R|s] = 10⁻⁴(μ + β_mkt·E[J|s])`.
- **Independent reproduction:** design's per-regime growth values reproduce (e.g. `EQ_BROAD` NORMAL: `E[R] = 4 bps`, `Var = 8.825e-5` → `g = 3.5588 bps/day`). Stationary `E[g]` values and theoretical 504-tick / 5,040-tick multipliers (`exp(E[g]·10⁻⁴·T)`) reproduce (e.g. `EQ_BROAD`: `E[g] = 1.2773` → `exp(0.06428) = 1.0665`; `exp(0.6438) = 1.9036`).
- **Independent reproduction of positivity:** `EQ_MIDCAP`/`CRASH` worst-case return `R_min = −0.273900` (design) reproduces from `R_min = 10⁻⁴[μ − |β_mkt|(6σ_mkt + |J_max|) − |β_rate|(6σ_rate) − 6σ_idio]`.

---

## 6. Objective D — Markov Probabilities — **VERIFIED**

- **Design references:** `docs/design/TASK-005-DESIGN.md` §7.2 (lines 224–239, 241–247).
- **Transition matrix:** integer bps rows sum to `10000` (`NORMAL 9935/45/20/0`, `WHIPSAW 600/9250/150/0`, `CRASH 100/300/7100/2500`, `RECOVERY 270/40/40/9650`) — **verified**.
- **Hitting probabilities:** independent absorbing-state DP over `D_t(s, c)` reproduces:
  - leave `NORMAL` ≥ once: `1 − 0.9935^488 = 95.8512%`;
  - enter `WHIPSAW`: `87.7464%`;
  - enter `CRASH`: `69.9286%`;
  - enter `WHIPSAW` **or** `CRASH`: `95.8512%`.
- **Fail-closed bound:** `R_min(s) > −0.90` constructor check; worst calibrated asset/regime is `EQ_MIDCAP`/`CRASH` at `−0.273900` — **verified**.

---

## 7. Objective E — Design Consistency — **CONSISTENT (with minor notes)**

- ADR-019 (`DECISIONS.md` lines 130–141) and `TASK-005-DESIGN.md` §7.2 agree on matrix, dwell, occupancies, pulse, log-growth, and hitting probabilities.
- Minor consistency/clarity observations (see Findings) do not affect the verified mathematics.

---

## 8. Findings

### `T-05-F-01` — Low — Undefined term: "`11.4%` exit relapse into `CRASH`" — `TASK-005-DESIGN.md` §7.2 (line 212)

- **Severity:** Low (documentation precision; arithmetic consistent).
- **Finding:** The design states recovery bounces have "`11.4%` exit relapse into `CRASH`" without defining the conditioning.
- **Independent check:** Interpreting relapse as conditional on a `RECOVERY` episode exit: `P(RECOVERY → CRASH | exit from RECOVERY) = 40 / (1 − 9650) = 40/35 = 11.43% ≈ 11.4%` — **reproduces**.
- **Recommended correction:** State the conditioning explicitly (e.g., "conditional relapse probability given a `RECOVERY` exit") or provide the unconditional episode-level derivation.

### `T-05-F-02` — Low — Design/code baseline mismatch: `MarketPrice.Validate()` currency enforcement — `TASK-005-DESIGN.md` §1 (line 25)

- **Severity:** Low (documentation precision; design intent vs. actual Go type).
- **Finding:** Design §1 claims `MarketPrice.Validate()` enforces "`Currency == 'INR'`", while the actual `src/pkg/domain/assets.go` `MarketPrice` type (`AssetID`, `Tick`, `Price`) carries no currency field; INR membership is enforced through registered-universe asset currency.
- **Recommended correction:** Reword to reference registered-asset currency enforcement to keep design text aligned with the verified `TASK-003` contract.

### `T-05-F-03` — Info — Absorbing-set notation for "leaving `NORMAL`" — `TASK-005-DESIGN.md` §7.2 (lines 224–239)

- **Severity:** Info (notation clarity; math correct).
- **Finding:** "`A = {W, C, R}`" for "leaving `NORMAL`" is used although `NORMAL → RECOVERY` is forbidden; the equivalent absorbing formulation is `A = {W, C}`.
- **Recommended correction:** Clarify the absorbing-set convention (all states except the current regime, or the explicit allowed exit set).

### `T-05-F-04` — Info — Calendar weekday-drop formula — `TASK-005-DESIGN.md` §9.1 (line 309)

- **Severity:** Info (notation precision).
- **Finding:** The uniform weekday drop expression `1 + ((h * (W_y − 1)) / toDrop)` relies on integer division without specifying rounding.
- **Recommended correction:** Specify the integer-division convention.

### `T-05-F-05` — Info — Persistence-ownership wording across design and handoff — `TASK-005-DESIGN.md` §1 (line 34) vs. `HANDOFF.md` (line 81)

- **Severity:** Info (cross-document consistency).
- **Finding:** Design Revision 7 states `TASK-005` generates snapshots strictly in memory and persistence belongs to `TASK-010`; the handoff's `TASK-005` scope line mentions storing via the `market_prices` repository.
- **Recommended correction:** Reconcile scope wording before implementation.

---

## 9. Findings Summary

| Finding ID | Severity | Section | Status |
| :--- | :--- | :--- | :--- |
| `T-05-F-01` | Low | `TASK-005-DESIGN.md` §7.2:212 | Open — clarification requested |
| `T-05-F-02` | Low | `TASK-005-DESIGN.md` §1:25 | Open — wording alignment recommended |
| `T-05-F-03` | Info | `TASK-005-DESIGN.md` §7.2:224-239 | Open — notation clarification |
| `T-05-F-04` | Info | `TASK-005-DESIGN.md` §9.1:309 | Open — integer-division precision |
| `T-05-F-05` | Info | `TASK-005-DESIGN.md` §1:34 / `HANDOFF.md`:81 | Open — scope reconciliation |

**No Critical or High findings; no mathematical defects.**

---

## 10. Conclusions

1. **Objective A (Markov dwell):** **VERIFIED** — design Revision 7 dwell semantics and `E[D_s]` values reproduce exactly.
2. **Objective B (WHIPSAW pulse):** **VERIFIED** — pulse moments (`E[J|W] = +3.832513`, `E[J²|W] = 5625`, `Var = 5610.3118`) reproduce exactly.
3. **Objective C (log-growth):** **VERIFIED** — second-order growth values, stationary `E[g]`, and tick benchmarks reproduce.
4. **Objective D (Markov probabilities):** **VERIFIED** — occupancies, hitting probabilities, matrix row sums, and `R_min` reproduce.
5. **Objective E (design consistency):** **CONSISTENT** — with minor precision/clarity findings (`T-05-F-01` … `T-05-F-05`).
6. Overall independent verdict for **`TASK-005` Design Revision 7: PASS WITH FINDINGS** — design mathematics accepted; low-severity documentation clarifications remain.

---

## 11. Required Corrections / Next Steps

1. Optionally resolve `T-05-F-01`–`T-05-F-05` during design approval (`CHATGPT` + project-owner) or before implementation (`TASK-005` implementation phase).
2. Proceed to `TASK-005` implementation design sign-off; no mathematical blockers.

---

## 12. Handoff

- Independent verdict for **`TASK-005` Design — Revision 7**: **PASS WITH FINDINGS**.
- Core Markov / pulse / log-growth / hitting-probability mathematics independently verified and consistent.
- Remaining open items are low-severity documentation clarifications only.
