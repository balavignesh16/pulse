# PULSE — Project Context

> **Project Name:** PULSE (*Portfolio Utility, Limits, Suitability & Execution Engine*)
> **Challenge:** Yubi Engineering Campus Challenge — Problem 5: *Autonomous Portfolio Management System*
> **Current Phase:** Phase 1 — `TASK-002` Foundation Scaffolding Complete (Docker runtime & `-race` verification pending host Docker/64-bit C toolchain)
> **Working Target Deadline:** Sunday, December 6, 2026 at 5:00 PM IST *(confirm exact cutoff with campus coordinator)*

---

## 1. Executive Summary & Business Problem

PULSE is an autonomous multi-agent portfolio management and compliance enforcement platform engineered for **Problem 5** of the Yubi Engineering Campus Challenge:

> *"Engineer multi-agent systems to execute continuous asset management across 50 distinct client accounts over a simulated two-year horizon with zero compliance breaches or unsuitable trades."*

In real wealth-management platforms, managing dozens of heterogeneous client accounts simultaneously creates tension between:
1. **Portfolio optimization & rebalancing** (keeping client allocations aligned with target risk/return profiles as market prices move), and
2. **Strict suitability & compliance safety** (ensuring no trade ever violates an account's risk tolerance, asset-class bounds, exposure caps, restricted assets, or cash reserves—even under market stress, concurrent execution, or faulty proposals).

PULSE solves this by separating **trade proposal & risk analysis** from an **independent, non-bypassable Compliance Engine** and an **atomic, idempotent Execution Engine**, backed by an immutable **Audit Engine**.

---

## 2. Project Objectives

1. **Zero Compliance Breaches:** Guarantee that every executed trade passes independent suitability and policy validation against client-specific rules.
2. **50-Client, 24-Month Continuous Simulation:** Manage 50 distinct, non-identical client profiles continuously over a simulated two-year horizon.
3. **Financial & Concurrency Correctness:** Maintain exact conservation of cash and asset holdings, prevent duplicate executions, and ensure atomic transactions with zero partial state updates.
4. **Dynamic & Adversarial Generalization:** Avoid hardcoded lookup tables or overfitted rules. Validate against out-of-sample market regimes, crash scenarios, and adversarial proposals.
5. **Reproducible One-Command Execution:** Build and run end-to-end on sample evaluation data in **under 3 minutes** via a single command with strictly pinned dependencies.
6. **Technical Defense Readiness:** Ensure every design trade-off, mathematical formula, invariant proof, and 10x scalability bottleneck is well-documented and defensible.

---

## 3. Scope & Prioritization

### Must-Have (MVP for Submission)
- 50 distinct client profiles with heterogeneous objectives, risk tolerances, asset allocation bounds, exposure limits, and compliance rules.
- Synthetic market data generator covering a 24-month horizon (plus out-of-sample and stress/crash regimes).
- Modular multi-agent pipeline: Market, Portfolio, Risk, Compliance, Execution, and Audit components.
- Independent, fail-closed Compliance Engine that cannot be bypassed.
- PostgreSQL persistence with transactional consistency, idempotency, and full audit trail.
- Automated test suites: unit, integration, concurrency (`-race`), invariant verification, and adversarial/out-of-sample tests.
- Quantitative benchmark suite measuring latency, throughput, financial metrics (returns, volatility, Sharpe, max drawdown), and 10x scaling limits.
- Reproducible `Dockerfile` / Docker Compose + one-command execution (`make run` or `docker run`) finishing within 3 minutes.
- Compliant `README.md`, `SUBMISSION.md` (<= 800 words), `src/`, and `tests/`.

### Important Enhancements
- React + TypeScript dashboard to inspect the 50 client portfolios, asset allocations, risk metrics, compliance rejections, and audit logs.
- Multi-regime stress-testing CLI flags (e.g., crash, high-volatility, liquidity shock, seeded replay).
- Automated invariant report output at the end of simulation runs.

### Optional Features (Only if Critical Path is Safe)
- Interactive simulation playback controls in the React UI.
- Comparative strategy benchmarking (e.g., threshold-based vs. periodic rebalancing).
- Exportable CSV/JSON audit reports from the UI.

### Explicit Non-Goals (Scope Guardrails)
- **No unnecessary infrastructure:** Do NOT introduce Kafka, Kubernetes, Redis, service meshes, or external LLM APIs unless a genuine, documented architectural bottleneck demands it.
- **No black-box ML:** Do NOT use opaque neural networks or complex optimizers merely for appearance. Models must be transparent, deterministic, and mathematically defensible.
- **No jurisdiction-specific legal claims:** Do NOT claim compliance with real-world regulatory regimes (e.g., SEBI, SEC, FINRA) without explicitly establishing those requirements.

---

## 4. Technology Stack

| Layer | Technology | Rationale |
| :--- | :--- | :--- |
| **Core Engine & Backend** | **Go** | Strong static typing, built-in concurrency primitives, race detector (`-race`), single binary compilation, deterministic performance, and benchmark tooling (`testing.B`). |
| **Database** | **PostgreSQL** | ACID transactions, row-level locking, constraint enforcement, and relational audit integrity. |
| **Frontend** | **React + TypeScript** | Type-safe operational dashboard for inspecting portfolios, compliance decisions, and audit trails. |
| **Packaging & Runtime** | **Docker & Docker Compose** | Reproducible environment, pinned dependencies, and one-command end-to-end execution. |
| **Testing** | **Go `testing` suite** | Unit, integration, concurrency, adversarial, invariant, and benchmark tests under `tests/` and `src/`. |

---

## 5. Logical Agent & Engine Responsibilities

These are **logical responsibilities** within an initial **modular monolith**—not separate network microservices:

1. **Market Agent:** Ingests/generates simulated market prices and regime signals per simulation tick; exposes immutable market snapshots to downstream components.
2. **Portfolio Agent:** Evaluates current client holdings against target weights and client objectives; generates rebalancing/allocation `TradeProposal`s.
3. **Risk Agent:** Computes portfolio risk metrics (volatility, maximum drawdown, asset/concentration exposure) and attaches risk assessments/flags.
4. **Compliance Engine:** **Independently** validates every proposed trade against client-specific constraints, suitability rules, and exposure caps. Fail-closed: rejects any unauthorized, unsuitable, or unverifiable trade. **No agent may bypass it.**
5. **Execution Engine:** Executes **only** trades carrying a valid compliance approval token/record; updates balances atomically within PostgreSQL transactions; enforces idempotency to prevent duplicate executions.
6. **Audit Engine:** Persists an immutable, traceable log of every market tick context, proposal, risk assessment, compliance approval/rejection (with reason codes), and execution outcome.

---

## 6. Core Architectural Principles & System Invariants

PULSE distinguishes **hard system invariants** (must hold 100% of the time) from **empirical performance targets** (measured via benchmarks):

### Hard System Invariants
1. **Mandatory Compliance Gate:** Every executed trade must have a valid, matching Compliance Engine approval.
2. **Zero Constraint Violations:** No executed trade may violate an enforced client-specific restriction (allocation bounds, prohibited assets, risk ceiling, cash floor).
3. **Idempotency (No Double Execution):** Duplicate execution of the same proposal/idempotency key is strictly prevented.
4. **Financial Conservation:** Portfolio cash + asset holdings must remain mathematically consistent across all buys, sells, and transaction costs.
5. **Atomicity:** Failed transactions must roll back completely and never leave partial financial updates.
6. **Concurrency Safety:** Concurrent updates to the same account must not corrupt portfolio state or create race conditions.
7. **Full Traceability:** Every proposal, approval, rejection, and execution must be linked and auditable.
8. **Determinism:** Given identical market inputs, seed, client state, and policy version, the system must produce identical decisions.

### Empirical Performance Targets
- End-to-end 50-client, 24-month evaluation run completes in **< 3 minutes** (target: well under 30 seconds).
- Sub-millisecond per-trade compliance evaluation latency (to be measured and reported in `docs/BENCHMARKS.md`).

---

## 7. Official Yubi Evaluation Pillars & Submission Standards

Evaluation weights:
1. **Correctness & System Invariants — 35%**
2. **Software Engineering Rigor & Maintainability — 25%**
3. **Performance Optimization & Quantitative Depth — 20%**
4. **Technical Defense & Architectural Mastery — 20%**

Mandatory repository layout:
- `README.md` (architectural execution flow & single run command)
- `SUBMISSION.md` (max **800 words**, strictly following the 8-section Yubi template)
- `Dockerfile` (pinned dependencies, reproducible build)
- `src/` (modular source code)
- `tests/` (unit, edge-case, concurrency, adversarial, and invariant tests)

Mandatory process requirements:
- **AI Assistance Audit Log:** Document tools used and at least **one genuine AI-generated error**, its diagnosis, and fix in `AI_ASSISTANCE_LOG.md` and `SUBMISSION.md` Section 8.
- **Codebase Freeze:** Frozen Git commit SHA submitted prior to **Sunday 5:00 PM IST**; no post-deadline commits on the submitted branch.

---

## 8. Instructions for Future AI Coding Agents

Every AI coding agent working on PULSE **MUST** obey these rules:

1. Read `PROJECT_CONTEXT.md` before working.
2. Read `ROADMAP.md` and `IMPLEMENTATION_STATUS.md`.
3. Read `HANDOFF.md`.
4. Inspect actual source code and tests before assuming any functionality exists.
5. Never silently change architecture—document proposals/changes in `DECISIONS.md` and `ARCHITECTURE.md`.
6. Never overwrite another component's work without understanding its dependencies.
7. Do not duplicate existing functionality.
8. Run relevant tests before claiming completion.
9. Update all affected documentation after meaningful changes.
10. Update `HANDOFF.md` at the end of every task.
11. Record unresolved issues and technical debt in `IMPLEMENTATION_STATUS.md` and `HANDOFF.md`.
12. Explain architectural and implementation decisions clearly.
13. **Never fabricate test results, benchmarks, or AI audit failures.**
14. **Never mark an unverified feature as complete.**

### Handoff Report Standard
Every completed task must conclude with a handoff report covering:
- What was implemented and why.
- Files created or modified.
- Architecture decisions made.
- Exact commands executed.
- Tests run and their actual observed results.
- Known issues and remaining tasks.
- Recommended next task.

### Human Developer Communication Standard
The human developer is a Computer Science undergraduate experienced in **Go, concurrency, backend systems, and PostgreSQL**, but new to **financial engineering and portfolio management**. Therefore:
- Explain **what** we are building, **why** it is necessary, **how** it works, **important technical decisions**, **how to verify it**, and **what to understand for a technical interview**.
- Define financial terms clearly in plain engineering language; avoid unexplained jargon or huge dumps of unexplained code.
