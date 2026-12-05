# PULSE — Testing Strategy

> **Evaluation Weight:** Correctness & System Invariants account for **35%** of the Yubi evaluation score, plus **25%** for Software Engineering Rigor. Testing is a first-class engineering deliverable, not an afterthought.

---

## 1. Testing Pyramid & Directory Mapping

Per Yubi repository standards, automated tests live under `tests/` (and package-level unit tests may live alongside code in `src/` or be invoked cohesively from `tests/`). All tests must be runnable via a single standardized command (e.g., `make test` / `go test ./...`).

| Test Tier | Target Location | Scope & Goal |
| :--- | :--- | :--- |
| **1. Unit Tests** | `src/.../*_test.go` & `tests/unit/` | Exact financial math, market generator bounds, portfolio drift logic, risk metrics, individual compliance rules. |
| **2. Integration Tests** | `tests/integration/` | Real PostgreSQL transactions, migrations, 50-client seed integrity, Execution + Audit atomicity, rollback on injected DB fault. |
| **3. System Invariant Tests** | `tests/invariants/` | Full 50-client × 24-month simulation verification asserting zero breaches across every executed trade and every tick. |
| **4. Concurrency & Race Tests** | `tests/concurrency/` | `go test -race` stress tests: concurrent worker pool, parallel duplicate idempotency submission, concurrent conflicting trades on same account. |
| **5. Adversarial & Out-of-Sample Tests** | `tests/adversarial/` | Rogue Portfolio Agent proposals, boundary probes (1 bps over limit), flash crashes, high-volatility whipsaw, unseen random seeds. |
| **6. Determinism / Replay Tests** | `tests/invariants/` | Dual-run bit/value parity given identical seed, initial state, and policy version. |

---

## 2. Core System Invariants Under Automated Proof

Every invariant below must have an explicit automated test that **fails loudly** on any violation:

1. **`INV-01` Zero Unapproved Executions:**
   - Every row in `executions` has a corresponding `compliance_decisions` row with `verdict = 'APPROVED'` matching `proposal_id`, `client_id`, and `policy_version`.
2. **`INV-02` Zero Post-Trade Policy Violations:**
   - After every executed trade (and at every tick), no account violates its configured `ConstraintPolicy` (asset-class bounds, single-asset concentration, prohibited instruments, minimum cash reserve, risk tier).
   - *Note on passive market drift:* If market price movement alone temporarily pushes a weight outside bounds *without* a trade, Compliance must ensure any executed trade **never worsens** a passive breach and only approves compliant/risk-reducing corrective actions. (Exact passive-drift handling rule to be finalized in `TASK-008`.)
3. **`INV-03` Zero Duplicate Executions (Idempotency):**
   - Submitting the same `TradeProposal` / `idempotency_key` $N$ times sequentially or concurrently results in at most **1** settled execution.
4. **`INV-04` Financial Conservation:**
   - For every account from tick $0$ to $T$:
     $$\text{Cash}_t = \text{Cash}_0 - \sum \text{BuyNotional} + \sum \text{SellNotional} - \sum \text{Fees}$$
     $$\text{Qty}_{i,t} = \text{Qty}_{i,0} + \sum \text{BuyQty}_i - \sum \text{SellQty}_i$$
   - Zero negative cash, zero negative asset quantities.
5. **`INV-05` Transaction Atomicity:**
   - Injecting a failure mid-execution (e.g., audit write error or constraint check error) leaves cash, holdings, and execution ledger completely unchanged.
6. **`INV-06` Audit Completeness:**
   - Every `TradeProposal` maps to either a `ComplianceDecision(REJECTED)` (with non-empty violated rule IDs and zero `ExecutionRecord`) or `ComplianceDecision(APPROVED)` + `ExecutionRecord`.
7. **`INV-07` Deterministic Replay:**
   - Two independent simulation runs with identical `(seed, regime, policy_set)` produce identical final NAVs, cash, holdings, and decision counts across all 50 clients.

---

## 3. Adversarial & Out-of-Sample Scenarios (`TASK-011`)

To satisfy Yubi's *Dynamic & Adversarial Generalization* mandate:
- **Rogue Proposal Generator:** Inject proposals trying to buy prohibited assets, exceed single-asset limits by `1 bps`, spend cash below `min_cash_ratio`, submit negative/zero quantities, or pass a forged/stale `compliance_decision_id` directly to Execution Engine.
- **Boundary Probing:** Test exact limit equality (`weight == max_weight`) vs. `max_weight + 1 bps`.
- **Market Crash (-40% Equity Shock) & Correlation Spike:** Verify Risk Agent flags drawdown, Compliance blocks risk-increasing equity buys, and allows risk-reducing shifts to bonds/cash.
- **Out-of-Sample Randomized Seeds:** Run across multiple unseen seeds (not used during development tuning) and verify zero invariant failures.

---

## 4. Integrity Rules for Test Execution

- Tests must run against **real PostgreSQL** for integration/invariant suites (no mocking away SQL transactions when proving ACID/idempotency).
- Never skip failing tests, relax tolerance assertions to hide rounding bugs, or claim tests passed without running them after the final edit.

---

## 5. Unresolved Testing Questions & Status

1. **Test Database Lifecycle *(Resolved for `TASK-004` Integration Suite)*:** `tests/integration/storage_postgres_test.go` connects to PostgreSQL via `PULSE_TEST_DATABASE_URL` (supporting Docker Compose PostgreSQL 16.6 or a local PostgreSQL test instance) and executed cleanly across all 5 Phase 1 integration tests (`TASK-004` accepted 2026-12-04).
2. **Minimum Out-of-Sample Seed Count:** How many distinct out-of-sample seeds should run in the standard automated suite while keeping total runtime comfortably under 3 minutes? *(e.g., 1 canonical sample seed + 3–5 stress/out-of-sample seeds in verification suite.)*
