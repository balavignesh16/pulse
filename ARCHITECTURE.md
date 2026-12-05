# PULSE — System Architecture

> **Status:** Phase 1 Foundation (`TASK-002`) Implemented; Domain & Agent Engines (`TASK-003`–`TASK-010`) Pending.

---

## 1. High-Level Architectural Style

PULSE is designed as a **Modular Monolith in Go** backed by **PostgreSQL**, paired with a lightweight **React + TypeScript** inspection dashboard and packaged via **Docker / Docker Compose**.

### Implemented Go Package Layout (`TASK-002`)
- `go.mod` / `go.sum`: Root Go module (`module pulse`, pinned `go 1.24.5`, pinned `github.com/jackc/pgx/v5 v5.7.2`).
- `src/cmd/pulse/`: Application entrypoint (`main.go`) handling `-healthcheck`, config loading, `log/slog` setup, PostgreSQL readiness wait, HTTP server startup, and `SIGINT`/`SIGTERM` graceful shutdown.
- `src/pkg/config/`: Environment-driven configuration loader and validator (zero hardcoded credentials).
- `src/pkg/platform/logging/`: Structured `log/slog` logger factory (`json`/`text`).
- `src/pkg/platform/db/`: `pgxpool` connection & bounded-backoff PostgreSQL readiness probe.
- `src/pkg/server/`: HTTP foundation server exposing `/healthz` (liveness) and `/readyz` (PostgreSQL readiness).
- `src/pkg/{market,portfolio,risk,compliance,execution,audit,simulation}/`: Package boundary declarations (`doc.go`) reserved for Phases 1–3.
- `tests/smoke/`: Root-level automated smoke tests importing `src/pkg/...` packages directly.

### Why a Modular Monolith (Not Microservices)?
- **Strong Invariant Enforcement:** Compliance checks, balance updates, and audit writes occur within deterministic Go boundaries and single ACID PostgreSQL transactions—eliminating distributed consensus overhead, partial network failures, and saga drift.
- **Deterministic Simulation:** A single-process Go coordinator controls the simulated 24-month clock cleanly without clock skew or message-broker nondeterminism.
- **Performance:** In-process agent communication executes in nanoseconds/microseconds instead of serialized RPC hops, comfortably satisfying the `< 3 minute` end-to-end execution budget.
- **Clean Boundaries:** Each agent/engine lives in an isolated Go package with explicit interfaces so components cannot reach into each other's internal state or bypass the Compliance Engine.

---

## 2. Logical Components & Strict Boundaries

```text
+-------------------------------------------------------------------------+
|                       Simulation Coordinator / API                      |
+-------------------------------------------------------------------------+
     |               |               |                |              |
     v               v               v                v              v
+---------+    +-----------+    +---------+    +------------+   +---------+
| Market  |    | Portfolio |    |  Risk   |    | Compliance |   |Execution|
|  Agent  |    |   Agent   |    |  Agent  |    |   Engine   |   |  Engine |
+---------+    +-----------+    +---------+    +------------+   +---------+
     \               \               |                |              /
      \               \              v                v             /
       +---------------> +---------------------------------------+ <+
                         |        Audit Engine & PostgreSQL      |
                         +---------------------------------------+
```

| Component | Core Responsibility | Strict Boundary / What It Must NEVER Do |
| :--- | :--- | :--- |
| **Market Agent** | Produces deterministic `MarketSnapshot`s per tick (prices, regime metadata). | Must NOT inspect client portfolios or mutate account balances. |
| **Portfolio Agent** | Evaluates client target vs. current weights and proposes rebalancing orders (`TradeProposal`). | Must NOT execute trades, override risk limits, or approve its own proposals. |
| **Risk Agent** | Evaluates pre/post-trade volatility, drawdown, and concentration exposure (`RiskAssessment`). | Must NOT approve compliance exceptions or modify balances. |
| **Compliance Engine** | Independently validates every `TradeProposal` + `RiskAssessment` against the client's active policy and current state. Outputs `ComplianceDecision` (`APPROVED` with verification token/binding, or `REJECTED` with rule violations). | Must NOT generate trade proposals or skip rules; must **fail closed** on any ambiguity or error. |
| **Execution Engine** | Accepts **only** `TradeProposal` + valid `ComplianceDecision(APPROVED)`. Verifies approval binding, checks idempotency key, updates cash/holdings + costs atomically in PostgreSQL. | Must NEVER execute a trade without a verified Compliance approval; must NEVER allow partial updates or duplicate fills. |
| **Audit Engine** | Records immutable, ordered events for proposals, risk evaluations, compliance approvals/rejections, and executions/failures. | Must NOT silently drop or overwrite historical records. |
| **Coordinator** | Advances the 24-month simulated clock, dispatches 50 client accounts across a bounded worker pool, and enforces deterministic ordering. | Must NOT hardcode market outcomes or bypass agent stages. |

---

## 3. Agent Interaction & Trade Execution Flow

```mermaid
sequenceDiagram
    autonumber
    participant C as Coordinator
    participant M as Market Agent
    participant P as Portfolio Agent
    participant R as Risk Agent
    participant CE as Compliance Engine (Independent)
    participant E as Execution Engine
    participant A as Audit Engine / DB

    C->>M: Advance Tick(t)
    M-->>C: Immutable MarketSnapshot(t)
    loop For each of 50 Client Accounts (parallel across accounts, serial per account)
        C->>P: Evaluate(ClientState, Policy, MarketSnapshot)
        P-->>C: []TradeProposal (with IdempotencyKey)
        C->>A: Record Proposals
        alt No rebalance needed
            C-->>C: Record HOLD / No-Op
        else Trade(s) proposed
            C->>R: Assess(ClientState, Proposal, MarketSnapshot)
            R-->>C: RiskAssessment
            C->>CE: Validate(ClientState, Policy, Proposal, RiskAssessment, MarketSnapshot)
            CE->>A: Record ComplianceDecision
            alt REJECTED (or Error -> Fail Closed)
                CE-->>C: REJECTED (Violated Rule IDs)
                Note over E: Execution Engine is NEVER invoked
            else APPROVED
                CE-->>E: ApprovedTradeBundle (Proposal + ApprovalBinding)
                E->>A: BEGIN TX -> Check Idempotency -> Lock Account -> Verify Cash/Holdings -> Update Balances + Costs -> Insert Execution + Audit -> COMMIT
                E-->>C: ExecutionResult
            end
        end
    end
```

---

## 4. Data Flow & State Management

1. **Single Source of Truth:** PostgreSQL holds client profiles, versioned constraint policies, current cash & asset holdings, market snapshots, compliance decisions, execution ledger, and append-only audit events.
2. **Per-Account Serialization:** Multiple client accounts can be evaluated concurrently via a Go worker pool, **but** operations for a single `client_id` are strictly serialized (both in-coordinator and via PostgreSQL row locking / transaction isolation) so two trades for the same client cannot race on cash or exposure limits.
3. **Approval-to-Execution Binding:** A `ComplianceDecision` binds to a specific `proposal_id`, `client_id`, `policy_version`, `account_version` (or state snapshot), and `market_tick`. If account state changes before execution, the Execution Engine rejects the stale approval.
4. **Deterministic Replay:** Every run stores its `run_id`, `seed`, `market_regime`, and `policy_version`. Re-running with the same inputs produces identical trade proposals, decisions, and ending balances.

---

## 5. Failure-Handling Principles

1. **Fail-Closed Compliance:** If any dependency, rule lookup, or numerical check inside the Compliance Engine returns an error or unexpected value (`NaN`, negative price, missing policy), the decision defaults to **REJECT** and the error is logged to the Audit Engine.
2. **All-or-Nothing Execution Transactions:** Cash deduction/credit, asset quantity update, transaction fee deduction, execution record creation, and audit entry creation execute in a single PostgreSQL transaction. Any error triggers `ROLLBACK`.
3. **Idempotent Retry Safety:** Every trade execution carries a deterministic `idempotency_key` enforced by a PostgreSQL `UNIQUE` constraint. Retrying the same execution request never results in a second fill.
4. **Invariant Self-Check:** At the end of a simulation run (and via automated tests), a verification pass checks cash/position conservation, zero unapproved executions, and zero policy violations.

---

## 6. Architectural Trade-Offs & 10x Scalability Outlook

| Trade-Off | Chosen Path | Alternative | Why Chosen |
| :--- | :--- | :--- | :--- |
| **Process Topology** | Modular Monolith (Go) | Microservices + Kafka | Eliminates network latency, distributed transaction bugs, and operational bloat while keeping strict package boundaries. |
| **Numeric Precision** | Fixed-point / Decimal *(exact choice pending `DECISIONS.md`)* | Raw `float64` everywhere | Prevents cumulative rounding errors in ledger conservation checks. |
| **Database Locking** | PostgreSQL ACID + per-account serialization | In-memory-only state or Redis cache | Guarantees durability, auditability, and crash recovery without cache-coherency bugs. |
| **Portfolio Model** | Deterministic drift-band & risk-budget rebalancing | Black-box ML / convex solver with external libs | Transparent, explainable in technical defense, deterministic, and fast. |

### Anticipated Bottlenecks at 10x Scale (500 Clients or 10x Tick Frequency)
*(To be empirically validated in `TASK-012` for `SUBMISSION.md` Section 7)*:
1. **PostgreSQL Commit & Round-Trip Latency:** Issuing separate synchronous transactions per individual trade/audit event across 500 accounts x 500+ ticks could saturate DB I/O.
   - *Remediation:* Batch read-only market snapshots, pipeline non-conflicting audit inserts, or shard/partition execution workers by `client_id` with connection pooling (`pgxpool`).
2. **Rolling Risk History Queries:** Re-querying full historical valuation rows per client on every tick scales as $O(T^2)$.
   - *Remediation:* Maintain incremental rolling statistics (e.g., Welford variance / running peak NAV for drawdown) in state snapshots so per-tick risk evaluation stays $O(1)$.
