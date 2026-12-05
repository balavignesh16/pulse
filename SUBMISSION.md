# PULSE — Yubi Engineering Campus Challenge Submission

**Problem:** Problem 5 – Autonomous Portfolio Management System  
**Candidate:** Bala Vignesh R  
**College & Registration Number:** Vellore Institute of Technology, Chennai | 23BCE1802  
**GitHub Repository:** https://github.com/balavignesh16/pulse  
**Planned Release Tag:** `v1.0.0-submission` *(not yet created; recorded upon final release freeze)*

## 1. Problem Definition
PULSE models continuous, autonomous multi-asset portfolio management across **50 synthetic client accounts** over a **24-month (504 trading-tick)** simulated horizon across 8 `INR` instruments. It implements fail-closed compliance controls, exact decimal financial conservation (`Cash + Holdings`), idempotent concurrent execution, and an append-only hash-chained audit trail; reported simulations and tests satisfied the defined invariants (`INV-01`–`INV-04`/`INV-06` in run summaries; `INV-05`/`INV-07` in integration and invariant suites). *(This is a deterministic simulation platform, not live trading or real client data.)*

## 2. Solution Approach & Agents
PULSE is built as a **Modular Monolith (Go 1.24.5 + PostgreSQL 16.6)** so compliance verification, ledger settlement, and audit hashing commit atomically inside single ACID transactions:
- **Simulation Coordinator (`src/pkg/simulation`):** Orchestrates ticks `0..504` with a single-goroutine market advance, bounded worker pool for disjoint clients, tick barrier (`TX-C`), Tick-0 `initial_portfolios` persistence for partial-tick abort/resume recovery, and post-run `INV-01`–`INV-04`/`INV-06` verification.
- **Market Agent (`src/pkg/market`):** Emits immutable `MarketSnapshot`s per tick.
- **Portfolio Agent (`src/pkg/portfolio`):** Evaluates drift and generates two-phase `SELL`-before-`BUY` proposals with deterministic SHA-256 `ProposalID`/`IdempotencyKey`.
- **Risk Agent (`src/pkg/risk`):** Computes pre/post-trade exposure, rolling volatility (`RollingWindow=20`), drawdown, and risk flags.
- **Compliance Engine (`src/pkg/compliance`):** Decoupled from `portfolio`; enforces client bounds, restricted assets, and crash freezes, signing `APPROVED` legs with HMAC-SHA256 `ApprovalToken`s (`PULSE_COMPLIANCE_HMAC_KEY`).
- **Execution & Audit Engines (`src/pkg/execution`, `src/pkg/audit`):** Persists mixed/rejected batches via `TX-A` (`PersistEvaluatedBatch`) and settles approved legs atomically via `TX-B` (`ExecuteApprovedBatch`, `SELECT ... FOR UPDATE`), appending SHA-256 hash-chained `audit_events` serialized by `audit_chain_head FOR UPDATE`.

## 3. User Interface & Reproducibility
`src/pkg/server` exposes `/api/v1/health`, `/api/v1/runs`, `/api/v1/runs/{runId}/cancel`, `/api/v1/runs/{runId}/resume`, `/api/v1/runs/{runId}/clients`, `/api/v1/runs/{runId}/decisions`, `/api/v1/runs/{runId}/executions`, and `/api/v1/runs/{runId}/audit`, and serves the **React 19 + TypeScript + Vite** dashboard (`web/`) with Overview, Simulation Controls, Portfolio & Holdings, Risk Telemetry, Compliance Decisions, Execution Ledger, and Audit Trail views.

**Single Simulation Command (after `.env` setup & healthy PostgreSQL, PowerShell isolated project example):**
```powershell
docker compose -p pulse-submission-fresh --env-file "$env:TEMP\pulse-fresh.env" run --rm pulse -simulate -regime=full-cycle -ticks=504 -workers=6
```
Run `docker compose --env-file .env up --build -d` to launch the dashboard at `http://localhost:8080`.

## 4. Financial Math, Algorithms & Security
- **Zero-`float64` Math:** All production calculations use `shopspring/decimal` with Banker's half-even rounding (`RoundMoney=2dp`, `RoundPrice=4dp`, `RoundQuantity=6dp`, `RoundWeight=6dp`, `RoundMetric=8dp`) mapped 1:1 to PostgreSQL `NUMERIC`.
- **Deterministic Market:** `SplitMix64 + PCG32` domain-separated streams + discrete Irwin–Hall ($K=12$) shocks drive a 4-state semi-Markov/scheduled two-factor model over `252` sessions/year.
- **Fail-Closed Gate:** `ExecutionEngine` re-verifies HMAC tokens against locked `portfolios` rows and rejects missing/weak (`< 16`-byte) production keys.

## 5. Invariants, Concurrency & Verification
- **`INV-01`–`INV-04`:** Approved-only execution, zero post-trade breaches, global `UNIQUE(idempotency_key)`/`UNIQUE(proposal_id)`, and `ReconcileClientLedger` conservation ordered by `audit_events.event_seq`.
- **`INV-05`–`INV-07`:** Mid-TX rollback + `ErrCommitOutcomeIndeterminate` recovery (`INV-05` in integration tests), append-only hash-chained `audit_events` protected by `BEFORE UPDATE OR DELETE` triggers (`trg_audit_events_immutable`) and integrity/completeness checks (`INV-06`), plus `WorkerCount=1` vs `8` replay parity (`INV-07` in integration/invariant suites). Verified across `18` Go test packages (`0` skips with PostgreSQL), WSL `-race`, and Vitest.

## 6. Empirical Benchmarks (`12th Gen Intel i5-12500H`, `15.63 GiB RAM`, Go `1.24.5`, PostgreSQL `16.6`)
- **Owner-Run Fresh Verification (`pulse-submission-fresh`, `full-cycle`, `50 × 504`, `workers=6`):** `4` migrations verified, `50` clients/portfolios seeded, `status=COMPLETED`, `completed_tick=504`, `elapsed_ms=95552` (**`95.552s`** `< 180s`), `39,463` proposals, `2,483` approved/executed, `36,980` rejected, `0` execution failures, fees `INR 308,653.70`, `audit_head_seq=120,872`, `INV-01`–`INV-04` & all three `INV-06` checks `true`, `all_satisfied=true`, `violations=[]`.
- **Hydrogen & Flint `50 × 504` Measurements:** `full-cycle` (`workers=6`): `58.12s` sim / `60.34s` wall (Hydrogen) and `78.561s` wall (Flint). `ProfileMarkov` (`w=8`): `22.03s` (Hydrogen) / `29.28s` (Flint).
- **10× Scale (`500 × 504` `ProfileMarkov`, `w=8`):** Completed (`all_satisfied=true`, `10,650` executions) in **`207.08s`** (Hydrogen) / **`248.68s`** (Flint) — **exceeds `180s`** target.

## 7. Tradeoffs, Bottlenecks & Limitations
- **Bottlenecks:** `pprof` showed `56.14%` cumulative CPU in GC/allocation (`29.34%` in $O(T^2)$ `CalculatePeriodReturns`), plus single-row `audit_chain_head FOR UPDATE` + `synchronous_commit=on` (`12.65 ms` p50 execution latency).
- **Limitations:** Pre-fix legacy `simulation_runs` rows lacking `initial_portfolios` fall back to `seed.GenerateDefaultDataset()` (`T-13-F-04`); `500×504` exceeds `180s`; benchmark reporting uses `float64` strictly outside `src/`.

## 8. AI Assistance Disclosure
Built with **Antigravity (Gemini 4 Hydrogen)**, independently reviewed by **Flint** (read-only), and adjudicated by **ChatGPT**. Key real AI flaws caught and fixed:
1. `TASK-004` -> `TASK-004A`: `decimal.StringFixed` used half-away-from-zero instead of Banker's half-even rounding; fixed by routing all DB writes/reads through `domain.Round*`.
2. `TASK-013` Remediation: Resumed runs without caller `InitialPortfolios` reconciled against post-abort live balances, causing negative interim cash/`INV-04` mismatch; fixed by persisting Tick-0 `initial_portfolios` in `simulation_runs.summary_json` before execution.
