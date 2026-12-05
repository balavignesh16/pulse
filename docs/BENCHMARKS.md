# PULSE — Quantitative Benchmarks & Performance Plan

> **Evaluation Weight:** Performance Optimization & Quantitative Depth account for **20%** of the Yubi score, and `SUBMISSION.md` Section 6 requires empirical benchmarks with explicit environment parameters and baseline data assumptions.
> **Strict Rule:** All metrics in this file are **targets and measurement methodology** until `TASK-012` executes real benchmarks. Never record fabricated numbers.

---

## 1. Guaranteed Invariants vs. Empirical Targets

- **System Invariants** (0 breaches, exact conservation, 0 double-fills) are **binary guarantees**: they must hold 100% of the time under every workload.
- **Benchmarks** are **empirical measurements** collected under documented hardware, dataset, and database configurations.

---

## 2. Engineering Performance Benchmarks (`testing.B` & End-to-End Timing)

| Benchmark Metric | What Is Measured | Target / Mandate |
| :--- | :--- | :--- |
| **End-to-End Sample Run Time** | Clean DB seed + 50 clients × 24 months + invariant verification | **Hard Mandate: < 180s (3 min)**<br>Target: `< 30s` |
| **Compliance Check Latency** | Per-proposal validation latency (`p50`, `p95`, `p99`) | Target: `< 1 ms` in-process |
| **Execution Tx Latency** | Single approved trade settlement + audit commit in PostgreSQL (`p50`, `p95`, `p99`) | Measure & optimize connection pooling / query count |
| **Simulation Throughput** | Client-ticks processed per second & trades evaluated per second | Measure sequential vs. worker-pool speedup |
| **10x Scale Stress Test** | 500 clients (10x accounts) OR 10x tick frequency | Identify exact CPU, memory, and PostgreSQL lock/commit bottlenecks for `SUBMISSION.md` §7 |

---

## 3. Quantitative Financial Metrics

Collected across all 50 client accounts over the 24-month horizon (and across market regimes):

1. **Portfolio Return:** Mean/median/distribution of cumulative and annualized returns grouped by client risk tier (`Conservative`, `Balanced`, `Growth`).
2. **Annualized Volatility ($\sigma_{\text{ann}}$):** Verify realized portfolio volatility respects client risk profiles (Conservative < Balanced < Growth).
3. **Sharpe Ratio:** Risk-adjusted return $(R_{\text{ann}} - R_f) / \sigma_{\text{ann}}$ with explicitly stated risk-free rate $R_f$.
4. **Maximum Drawdown (MDD):** Worst peak-to-trough decline per account vs. benchmark buy-and-hold or unmanaged drift baseline.
5. **Allocation Tracking Drift:** Average and max absolute deviation from target weights $\max_i |w_{i,t} - w_i^*|$.
6. **Compliance & Execution Efficiency:** Proposal approval vs. rejection counts (and breakdown by violated rule), turnover rate, and total transaction cost drag (`bps` of initial NAV).

---

## 4. Environment & Baseline Recording Protocol

Every benchmark table added to `docs/BENCHMARKS.md` and `SUBMISSION.md` in `TASK-012` **must** record:
- **Hardware & OS:** CPU model/cores, RAM, OS/Docker resource limits.
- **Software Versions:** Go version, PostgreSQL version, commit SHA.
- **Workload Parameters:** Number of clients (50 vs. 500), ticks per 24 months, number of instruments, PRNG seed, market regime profile, transaction fee (`bps`), worker pool size.
- **Exact Command Executed:** Reproducible `go test -bench=...` or CLI command.

---

## 5. Observed Benchmark Results

> *No benchmarks executed yet (Phase 0).* Results will be populated here in `TASK-012`.

---

## 6. Unresolved Benchmark Questions

1. **Baseline Comparison Strategy:** Should we compare PULSE's managed portfolios against an unmanaged "buy-and-hold initial target without rebalancing" baseline or a "naive rebalance without risk/cost thresholds" baseline to quantify rebalancing/risk-management value? *(Recommendation: Compare against unmanaged drift baseline on the same market seed!)*
2. **Risk-Free Rate ($R_f$) Assumption:** What constant annual risk-free rate (e.g., `2%` or `4%` matching cash yield) should be assumed in Sharpe ratio calculations?
