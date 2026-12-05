# PULSE — Independent TASK-005 Design Regression Review (Revision 8)

> **Reviewer:** Independent QA / verification agent
> **Date:** 2026-12-04
> **Task re-reviewed:** `TASK-005` — Synthetic Market Data Engine & Market Agent (Design Phase — **Revision 8**; regression re-review of the `T-05-F-01`–`T-05-F-05` resolutions)
> **Previous review:** `docs/reviews/TASK-005-REVIEW.md` (verdict: **PASS WITH FINDINGS**)
> **Documents under review:** `docs/design/TASK-005-DESIGN.md` (Revision 8), `DECISIONS.md` (`ADR-019` — Revision 8), `HANDOFF.md` / `ROADMAP.md` (persistence-ownership wording), `docs/reviews/TASK-005-REVIEW.md`
> **Scope:** Strictly read-only regression re-verification of the Revision 7 findings and of the previously verified mathematics after Revision 8 corrections.

---

## 1. Verdict & Summary

`TASK-005` Design **Revision 8** was independently re-reviewed against the five open findings from the Revision 7 independent design review (`T-05-F-01` … `T-05-F-05`), and the previously verified mathematical results were re-checked for accidental drift.

**Finding-by-finding resolution:**

| Finding | Section / Line (Rev 7 → Rev 8) | Independent verification | Resolution |
| :--- | :--- | :--- | :--- |
| `T-05-F-01` | §7.2:212 → §7.2:212 | Relapse statistic now explicit: `P(RECOVERY -> CRASH | exit from RECOVERY) = 40 / (10000 − 9650) = 40/350 = 11.43% (~11.4%)`. Independent recomputation: exit from `RECOVERY` = `1 − 0.965 = 0.035` (= 350 bps); conditional to `CRASH` = `40/350 = 0.1143 = 11.43%` ≈ `11.4%` ✓ | **RESOLVED** |
| `T-05-F-02` | §1:25 → §1:24–25 | Revision 8 now states `MarketPrice` carries no separate `Currency` field; `Validate()` enforces registered `AssetID` in the fixed `INR` `DefaultUniverse`, `Tick >= 0`, and `Price.ValidatePositive()` (currency `== CurrencyINR`, amount `> 0`). Code cross-check (`src/pkg/domain/assets.go`, `src/pkg/domain/money.go`) confirms this accurately | **RESOLVED** |
| `T-05-F-03` | §7.2:225/235/238 → clarified | Revision 8 now defines leaving `NORMAL` via the reachable direct exit set `A = {W, C}` (equivalent to `S \ {N}` because `P(NORMAL -> RECOVERY) == 0`); hitting values unchanged and consistent | **RESOLVED** |
| `T-05-F-04` | §9.1:309 → §9.1:309 | Revision 8 now specifies Euclidean integer **floor** division (`y = floor((tick − 1)/252)`, `s = (tick − 1) % 252`) and drop indices `dropIdx[h] = 1 + floor((h·(W_y − 1))/toDrop)` with explicit cross-language equivalence (`Go /` ≡ Python `//`), `W_y >= 260`, `toDrop >= 8` | **RESOLVED** |
| `T-05-F-05` | §1:34 / `HANDOFF.md`:81 / `ROADMAP.md`:98 | Design (`in-memory`, `TASK-010` owns persistence) and handoff/roadmap (`TASK-005` in-memory; persistence → `TASK-010` per `UD-009`) are now mutually consistent | **RESOLVED** |

**Regression checks re-run on Revision 8 text:** Markov dwell semantics, expected regime durations, stationary occupancies, `WHIPSAW` pulse moments, stationary growth/multiplier tables, hitting probabilities, and transition-matrix row sums were re-read and re-verified — **no previously verified mathematical result changed**.

**Independent conclusion:** All five Revision 7 findings are resolved in Revision 8; all re-checked mathematics hold. Overall verdict: **PASS WITH FINDINGS**.

---

## 2. Finding-by-Finding Resolution Detail

### Resolution of `T-05-F-01` — Relapse Statistic (Low) — **RESOLVED**

- **Rev 7 state:** §7.2:212 claimed recovery bounces have "`11.4%` exit relapse into `CRASH`" without an explicit conditioning event or denominator.
- **Rev 8 correction:** §7.2:212 now reads: *"…recovery bounces (~8.8%, mean 43.57 ticks, with conditional exit relapse probability `P(RECOVERY -> CRASH | exit from RECOVERY) = 40 / (10000 - 9650) = 40/350 = 11.43%` (~11.4%) per `T-05-F-01`)."*
- **Independent re-verification:** `RECOVERY` row of the matrix is `NORMAL 270 / WHIPSAW 40 / CRASH 40 / RECOVERY 9650`. Exit probability from `RECOVERY` = `1 − 0.965 = 0.035` (350 bps); conditional probability of exiting into `CRASH` = `40 / 350 = 0.1143 = 11.43%` ≈ `11.4%` ✓. Correction is **numerically exact**.

### Resolution of `T-05-F-02` — `MarketPrice` Currency Wording (Low) — **RESOLVED**

- **Rev 7 state:** §1:25 claimed `MarketPrice.Validate()` enforces `Currency == 'INR'`.
- **Rev 8 correction:** §1:24–25 now attributes domain validation to the `TASK-003` rules and clarifies that `MarketPrice` (`AssetID`, `Tick`, `Price Money` — no separate `Currency` field) enforces a registered `AssetID` in the fixed `INR` `DefaultUniverse`, `Tick >= 0`, and `Price.ValidatePositive()` (enforcing `Price.Currency == CurrencyINR` and `Price.Amount > 0`).
- **Independent re-verification:** Cross-checked against `src/pkg/domain/assets.go` (`MarketPrice{AssetID, Tick, Price}`; `Validate()` → `IsRegisteredAsset` + `Tick >= 0` + `Price.ValidatePositive()`) and `src/pkg/domain/money.go` (`Money.ValidatePositive()` → currency must be `CurrencyINR` + amount `> 0`). The Revision 8 wording is **accurate**.

### Resolution of `T-05-F-03` — Absorbing-Set Notation (Info) — **RESOLVED**

- **Rev 7 state:** §7.2:224–239 used `A = {W, C, R}` for "leaving `NORMAL`" and `A = {W, C}` for "entering W or C" with an inconsistency in exposition.
- **Rev 8 correction:** §7.2:225 now states `A` is "the forbidden regime set stopped upon transition from `c == 16`, or for leaving `NORMAL` explicitly the reachable direct exit set `A = {W, C}` since `P(NORMAL -> RECOVERY) == 0`"; §7.2:235 uses the same; §7.2:238 uses `A = {W, C}` with the equivalence noted.
- **Independent re-verification:** Consistent — since `NORMAL → RECOVERY` is forbidden, leaving `NORMAL` within the reachable chain is exactly a transition into `WHIPSAW` or `CRASH`; `P(leave NORMAL) = 1 − 0.9935^488 = 95.8512%` = `P(enter W or C) = 95.8512%` ✓.

### Resolution of `T-05-F-04` — Calendar Drop Formula (Info) — **RESOLVED**

- **Rev 7 state:** §9.1:309 gave drop expression without integer-division precision.
- **Rev 8 correction:** §9.1:309 now specifies Euclidean integer floor division `y = floor((tick − 1)/252)`, `s = (tick − 1) % 252`, `dropIdx[h] = 1 + floor((h·(W_y − 1))/toDrop)` for `h = 0..toDrop−1`, identical to Go non-negative `/` and Python `//`, with `W_y ≥ 260` and `toDrop ≥ 8`.
- **Independent re-verification:** For non-negative operands, Go integer division truncates toward zero ≡ floor, and Python `//` is floor; cross-language equivalence holds. `toDrop = W_y − 252 ≥ 8` is non-degenerate and consistent with weekday-count bounds. **Resolved.**

### Resolution of `T-05-F-05` — Persistence Ownership (Info) — **RESOLVED**

- **Rev 7 state:** Design §1:34 (in-memory) vs. `HANDOFF.md`:81 (store via `market_prices`) contradiction.
- **Rev 8 state:** Design §1:34 retains in-memory scope; `HANDOFF.md`:81 and `ROADMAP.md` (Phase 2, `TASK-005`:98) now state in-memory generation with persistence owned by `TASK-010` per `UD-009`.
- **Independent re-verification:** Design §1:34, `DECISIONS.md` ADR-019 decision 7, and `ROADMAP.md` TASK-005:98 are mutually consistent → **RESOLVED**.

---

## 3. Regression Checks (Revision 8 vs. Previously Verified Results)

All re-checked against the current Revision 8 text; all previously verified results **hold unchanged**:

1. **Markov dwell semantics** (§7.2:214–222): unchanged; `E[D_s] = MinDwellTicks + 1/(1 − p_ss) = 15 + 1/(1 − p_ss)` ✓.
2. **Expected regime durations & stationary occupancies** (§7.2:241–250): unchanged; `E[D_N]=168.8462`, `E[D_W]=28.3333`, `E[D_C]=18.4483`, `E[D_R]=43.5714`; occupancies `76.5926% / 10.2430% / 4.3360% / 8.8283%` ✓.
3. **WHIPSAW survival-weighted pulse** (§7.2:249–259): unchanged; `Σ P(D_W≥a)·J(a) = 108.587869484444`, `E[J|W] = 3.832513`, `E[J²|W] = 5625`, `Var = 5610.31` ✓.
4. **Stationary growth & multiplier tables** (§7.2:261–276): unchanged; `g` values, `E[g]`, and `exp(E[g]·10⁻⁴·T)` benchmarks ✓.
5. **Hitting probabilities & row sums** (§7.2:224–247): values unchanged; row sums all `10000` ✓.
6. **Fail-closed `R_min`** (§6:170–181): unchanged; worst case `EQ_MIDCAP`/`CRASH = −0.273900` ✓.

**No previously verified mathematical result was changed by Revision 8** — Revision 8 edits were documentation clarifications only.

---

## 4. New Findings (Revision 8 Regression Review)

| ID | Severity | Section / Line | Finding | Independent reasoning |
| :--- | :--- | :--- | :--- | :--- |
| `T-05-F-06` | Info | `docs/design/TASK-005-DESIGN.md` §7.2:239 | The reconciled-timing note still says "*Revision 7 enforces uniform `ticksInRegime = 0` reset on every transition…*" while the document itself is now **Revision 8**. | Content is arithmetically correct; only the version self-reference is stale. Recommended rewording to "the revised design / Revision 8". |

- `T-05-F-07` (Info, process): `AI_ASSISTANCE_LOG.md`, `CHANGELOG.md`, and `IMPLEMENTATION_STATUS.md` have not yet recorded the `TASK-005` Design Revision 8 corrections (`T-05-F-01`–`T-05-F-05` resolutions). Recommended logging before the implementation phase.

No new Critical or High findings were raised.

---

## 5. Explicit Boundary — Documentation Inspection vs. Tests Executed

- **Documentation inspection:** performed on `docs/design/TASK-005-DESIGN.md` (Revision 8), `DECISIONS.md` (`ADR-019` — Revision 8), `HANDOFF.md`, `ROADMAP.md`, and the prior review `docs/reviews/TASK-005-REVIEW.md`.
- **Independent mathematical recomputation:** performed (stationary chains, pulse sums, growth, hitting DP) — see prior review for exact reproductions.
- **Tests executed:** **NONE** in this regression review. No Go test suite was run and none is claimed for `TASK-005` (implementation phase is pending).

---

## 6. Conclusions

1. `T-05-F-01` … `T-05-F-05`: **ALL RESOLVED** in `TASK-005` Design **Revision 8**.
2. Regression re-checks of the previously verified mathematics: **PASS** (no drift).
3. New findings: `T-05-F-06` (Info, stale version reference, §7.2:239); `T-05-F-07` (Info, audit-log/CHANGELOG not yet updated).
4. Independent verdict for the **`TASK-005` Design — Revision 8 Regression Review**: **PASS WITH FINDINGS**.

---

## 7. Handoff

- Independent verdict for **`TASK-005` Design Regression Review — Revision 8`: **PASS WITH FINDINGS** — all five Revision 7 findings resolved; mathematics re-verified unchanged; one minor Info finding (`T-05-F-06`) and one process observation (`T-05-F-07`) remain open.
- Proceed to final sign-off / implementation phase per design Status ("REVISED DESIGN (ROUND 8) — Awaiting Final Sign-Off Before Implementation").
