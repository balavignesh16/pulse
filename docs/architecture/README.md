# PULSE — Architecture Artifacts (`docs/architecture/`)

This directory stores detailed architecture diagrams, component interface specifications, and sequence flows as PULSE evolves through Phases 1–5.

## Planned Contents
- System component & dependency boundary diagrams
- Multi-agent tick & trade execution sequence flows
- PostgreSQL transaction & locking diagrams
- 10x scalability bottleneck & remediation diagrams

---

## Initial High-Level Component Diagram (Phase 0 Blueprint)

```mermaid
flowchart LR
    Coord["Simulation Coordinator"] --> Market["Market Agent"]
    Market -->|"MarketSnapshot(t)"| Coord
    Coord --> Portfolio["Portfolio Agent"]
    Portfolio -->|"TradeProposal"| Coord
    Coord --> Risk["Risk Agent"]
    Risk -->|"RiskAssessment"| Coord
    Coord --> Compliance["Compliance Engine (Independent, Fail-Closed)"]
    Compliance -->|"APPROVED + Binding"| Exec["Execution Engine"]
    Compliance -->|"REJECTED (Violated Rules)"| Audit["Audit Engine / PostgreSQL"]
    Exec -->|"Atomic Cash/Holdings Update"| Audit
    Portfolio -.->|"Proposals"| Audit
    Risk -.->|"Assessments"| Audit
```

> **Core Structural Rule:** There is **no path** from `Portfolio Agent` or `Risk Agent` directly to `Execution Engine`. All trades must pass through `Compliance Engine`.
