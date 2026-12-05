# PULSE — Requirements & Traceability

This document defines the functional, non-functional, and official Yubi Campus Challenge requirements for PULSE, along with acceptance criteria and traceability to planned verification suites.

> **Status Note:** See Section 4 (`Requirements Traceability Matrix`) for per-requirement status (`TASK-003`, `TASK-004`/`TASK-004A`, `TASK-005A`–`F`, `TASK-006`, `TASK-007`, `TASK-008`, and `TASK-009` **Accepted**; `ADR-019` **`Accepted — Design Only`**; `TASK-010`, `TASK-013` **Not Started**).

---

## 1. Functional Requirements

| ID | Requirement | Priority | Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **FR-01** | **50 Distinct Client Accounts:** System shall support and manage at least 50 independent client accounts concurrently. | P0 | Database/seed creates 50 distinct client profiles with unique IDs, initial balances, objectives, and individualized constraint policies. |
| **FR-02** | **Client-Specific Constraints & Suitability:** Each client shall have configurable risk tolerance, target weights, min/max asset-class allocation bounds, single-asset exposure limits, restricted instruments, and minimum cash reserve. | P0 | Modifying a client's policy changes Compliance Engine validation behavior without recompiling or altering hardcoded logic. |
| **FR-03** | **Simulated 24-Month Horizon:** System shall execute continuous portfolio management over a simulated 2-year (24-month) horizon. | P0 | Simulation engine advances deterministically across all configured ticks spanning 24 months for all 50 accounts. |
| **FR-04** | **Market Data Processing (Market Agent):** Market Agent shall generate/ingest multi-asset prices across regimes (normal, volatile, crash, out-of-sample) and expose immutable snapshots. | P0 | Market snapshots contain valid positive prices for every tradable instrument at every tick; deterministic per seed. |
| **FR-05** | **Portfolio Evaluation & Proposals (Portfolio Agent):** Portfolio Agent shall compute portfolio valuation/drift and generate rebalancing trade proposals incorporating transaction costs. | P0 | Proposals specify client ID, instrument, side (BUY/SELL), quantity, price reference, rationale, and idempotency key. |
| **FR-06** | **Risk Assessment (Risk Agent):** Risk Agent shall compute portfolio volatility, max drawdown, and projected post-trade exposure for proposed trades. | P0 | Risk metrics match mathematical reference formulas within fixed-point tolerance and flag breaches of risk ceilings. |
| **FR-07** | **Independent Compliance Enforcement (Compliance Engine):** Every proposed trade shall be validated by an independent, non-bypassable Compliance Engine before execution. | P0 | Zero trades execute without a valid Compliance approval; any constraint violation or missing input produces deterministic rejection with reason codes. |
| **FR-08** | **Atomic & Idempotent Execution (Execution Engine):** Execution Engine shall execute only approved trades, deduct transaction costs, update cash/holdings atomically, and reject duplicate executions. | P0 | Submitting an already-executed idempotency key is a safe no-op/reject; simulated DB failure rolls back cash and holdings together. |
| **FR-09** | **Immutable Audit Trail (Audit Engine):** All proposals, risk assessments, compliance decisions (approvals & rejections), and executions shall be persisted with timestamps/ticks and policy versions. | P0 | Every execution links to its proposal, risk check, and compliance approval; every rejection preserves its violated rule ID. |
| **FR-10** | **Out-of-Sample & Adversarial Handling:** System shall generalize across unseen market seeds, extreme price shocks, and rogue/malformed trade proposals without breaching constraints. | P0 | Zero compliance breaches across randomized out-of-sample seeds and adversarial proposal injection tests. |
| **FR-11** | **Operational Visibility (UI / Reporting):** System shall surface portfolio trajectories, holdings, compliance rejections, and audit logs via CLI summary and/or React+TS dashboard. | P1 | Summary report lists per-run stats and invariant pass/fail; UI (when built) displays live/persisted data from Go API. |

---

## 2. Non-Functional Requirements

| ID | Requirement | Priority | Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **NFR-01** | **Correctness & Financial Precision:** Financial quantities, cash balances, and prices must avoid cumulative floating-point ledger drift. | P0 | Cash + holdings conservation identity holds identically across all 50 accounts over 24 months. |
| **NFR-02** | **Determinism & Reproducibility:** Identical seed, market data, initial state, and policy version must yield identical decisions and final portfolio states. | P0 | Two independent runs with identical inputs produce identical decision logs and final valuations. |
| **NFR-03** | **Concurrency Safety:** Concurrent processing across accounts or duplicate concurrent requests must have zero data races or state corruption. | P0 | `go test -race ./...` passes across concurrency stress suites with zero race warnings. |
| **NFR-04** | **End-to-End Runtime Bound:** Complete build/run on sample evaluation data must finish within **3 minutes**. | P0 | Timed one-command execution from clean state completes in `< 180s` (target `< 30s`). |
| **NFR-05** | **Strict Dependency Pinning:** All Go, Docker, PostgreSQL, and Node dependencies must be pinned for deterministic container builds. | P0 | `go.sum`, pinned Docker base image versions, and lockfiles (`package-lock.json` if UI included) build offline/reproducibly. |
| **NFR-06** | **Minimal, Justified Architecture:** Modular Go monolith + PostgreSQL + React/TS without Kafka, Kubernetes, Redis, or external LLM runtime dependencies. | P0 | `docker-compose.yml` and `go.mod` contain zero unjustified infrastructure dependencies. |
| **NFR-07** | **Fail-Closed Safety:** Any internal error, timeout, or ambiguous state inside Compliance or Execution must abort/reject the trade rather than permitting it. | P0 | Fault-injection tests confirm failed compliance lookups result in rejection, never approval. |

---

## 3. Official Yubi Submission Requirements

| ID | Requirement | Source | Verification Method |
| :--- | :--- | :--- | :--- |
| **YUBI-01** | Repository conforms to `README.md`, `SUBMISSION.md`, `Dockerfile`, `src/`, `tests/`. | Assignment PDF p.2 | Directory structure check before freeze. |
| **YUBI-02** | `SUBMISSION.md` strictly `<= 800 words` matching all 8 required sections + header. | Assignment PDF p.3 | Word count check (`wc -w`) and manual schema audit. |
| **YUBI-03** | One-command execution routine documented in `README.md` completes sample run within 3 minutes. | Assignment PDF p.2 | Fresh-clone timed execution test. |
| **YUBI-04** | Automated test suites empirically prove core system invariants. | Assignment PDF p.2 | Automated CI/local execution of `tests/` suite. |
| **YUBI-05** | No hardcoded lookup tables or overfitted rules; dynamic & adversarial generalization demonstrated. | Assignment PDF p.2 | Out-of-sample and adversarial test suite pass. |
| **YUBI-06** | Mandatory AI Assistance Audit Log documenting tools used and >= 1 genuine AI flaw + fix. | Assignment PDF p.3 | Verified non-fabricated entry in `AI_ASSISTANCE_LOG.md` and `SUBMISSION.md` §8. |
| **YUBI-07** | Frozen Git commit SHA generated and submitted before Sunday 5:00 PM IST. | Assignment PDF p.1–2 | Git commit timestamp check + coordinator submission. |

---

## 4. Requirements Traceability Matrix

| Req ID | Owning Component(s) | Design Doc Reference | Planned Verification Target | Current Status |
| :--- | :--- | :--- | :--- | :--- |
| FR-01 | Domain Core, DB Seeder | `docs/DOMAIN_MODEL.md`, `docs/DATABASE_DESIGN.md` | Seed verification + 50-account concurrent simulation | Implemented (`TASK-004`, `TASK-010`, `TASK-011` Accepted — Flint `PASS WITH FINDINGS`) |
| FR-02 | Domain Core, DB Seeder, Compliance | `docs/DOMAIN_MODEL.md`, `docs/DATABASE_DESIGN.md` | Seed verification + constraint unit tests | Implemented (`TASK-004`, `TASK-008`, `TASK-011` Accepted; Dynamic DB Policy Mutation Verified) |
| FR-03, FR-04 | Market Agent, Coordinator | `ARCHITECTURE.md`, `docs/DOMAIN_MODEL.md` | Market determinism & regime tests | Implemented (`TASK-005`, `TASK-010`, `TASK-011` Accepted) |
| FR-05 | Portfolio Agent | `ARCHITECTURE.md`, `docs/DOMAIN_MODEL.md` | Rebalancing & cost-threshold unit tests | Implemented (`TASK-006` Accepted) |
| FR-06 | Risk Agent | `ARCHITECTURE.md`, `docs/DOMAIN_MODEL.md` | Volatility, drawdown, exposure unit tests | Implemented (`TASK-007` Accepted) |
| FR-07 | Compliance Engine | `ARCHITECTURE.md` | Boundary, fail-closed & adversarial tests | Implemented (`TASK-008`, `TASK-011` Accepted; near-boundary & rogue bypass verified, `T-11-F-01`–`F-15` non-blocking) |
| NFR-07 | Compliance Engine, Execution Engine | `ARCHITECTURE.md` | Fault-injection & system fail-closed tests | Implemented (`TASK-008`, `TASK-009`, `TASK-010`, `TASK-011` Accepted) |
| FR-08, NFR-01 | Execution Engine, PostgreSQL | `docs/DATABASE_DESIGN.md` | Idempotency, rollback & conservation tests | Implemented (`TASK-009`, `TASK-010`, `TASK-011` Accepted; `INV-01`–`INV-06` full-horizon verified) |
| FR-09 | Audit Engine | `docs/DATABASE_DESIGN.md` | Audit completeness invariant query | Implemented (`TASK-009`, `TASK-010`, `TASK-011` Accepted; live chain & completeness verified) |
| FR-10, YUBI-05 | All Engines + Test Harness | `docs/TESTING_STRATEGY.md` | Out-of-sample & rogue-agent test suite | Implemented (`TASK-011` Accepted — Flint `PASS WITH FINDINGS`; `T-11-F-01`–`F-15` non-blocking) |
| FR-11 | Go API + React/TS UI | `docs/API_SPECIFICATION.md` | API integration + UI build check | Implemented (`TASK-013` Accepted — Flint `PASS WITH FINDINGS`; `T-13-F-01`–`F-08` non-blocking, `T-13-F-04` Medium legacy-run fallback retained) |
| NFR-02 | Simulation Coordinator | `ARCHITECTURE.md` | Seeded replay parity test | Implemented (`TASK-010`, `TASK-011` Accepted; `INV-07` compared fields verified, omitted fields documented) |
| NFR-03 | Coordinator, Execution Engine | `ARCHITECTURE.md` | `go test -race` concurrency suite | Implemented (`TASK-009`, `TASK-010`, `TASK-011` Accepted; 12-worker WSL `-race` stress verified, `readerCycles > 0` not asserted) |
| NFR-04, YUBI-03 | Build, Docker, Coordinator | `docs/BENCHMARKS.md` | Timed fresh-clone one-command run | Implemented (`TASK-012` Accepted; `TASK-014` Accepted — Flint `PASS WITH FINDINGS`, `78.561s` independent / `60.34s` Hydrogen `< 180s`) |
| NFR-05, YUBI-01 | Repo, Dockerfile, Lockfiles | `DECISIONS.md` | Clean container build verification | Implemented (`TASK-014` Accepted — Flint `PASS WITH FINDINGS`; `T-14-F-D-01`, `T-14-F-C-01`, `T-14-F-C-02` resolved) |
| YUBI-02, YUBI-06, YUBI-07 | Docs & Git Governance | `AI_ASSISTANCE_LOG.md` | Pre-submission audit checklist | Partially Implemented (`TASK-014` packaging accepted; `SUBMISSION.md` remains draft; no commit, tag, or push has occurred) |
