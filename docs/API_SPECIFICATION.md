# PULSE — API Specification (Proposed Blueprint)

> **Status:** Proposed Design (Phase 0). Exact JSON schemas, route paths, and CLI flags will be finalized once `TASK-002` and `TASK-010`/`TASK-013` begin.

---

## 1. Interface Surfaces

PULSE exposes two primary interaction surfaces over the same Go core:
1. **CLI / Simulation Runner (`cmd/pulse` or `src/cmd/...`):** Primary entrypoint for one-command execution, seeded 50-client 24-month simulation, invariant self-verification, and benchmark runs.
2. **HTTP REST API (JSON):** Serves persisted simulation runs, 50-client portfolios, compliance rejections, and audit logs to the React + TypeScript dashboard (and optional API health/run triggers).

---

## 2. Design Principles

- **Zero Client-Side Authority:** The React UI is strictly an observability/inspection layer (and optional run trigger). It never evaluates compliance rules or mutates balances directly.
- **Deterministic Run Addressing:** Every simulation is identified by `run_id`, allowing repeatable inspection of portfolio curves and compliance events.
- **Pagination & Filtering:** Because 50 clients × 504 ticks can generate tens of thousands of audit/valuation records, list endpoints must support pagination (`limit`, `offset`) and filters (`client_id`, `tick`, `verdict`, `stage`).
- **Clear Error Contracts:** Consistent JSON error envelope (`code`, `message`, `details`) with appropriate HTTP status codes.

---

## 3. Proposed REST Endpoint Groups (Conceptual)

| Group | Proposed Endpoints | Purpose |
| :--- | :--- | :--- |
| **Health** | `GET /api/v1/health` | Liveness + PostgreSQL connectivity check. |
| **Runs** | `GET /api/v1/runs`<br>`GET /api/v1/runs/{runId}`<br>`POST /api/v1/runs` *(optional trigger)* | List simulation runs, inspect run summary & invariant verification status. |
| **Clients & Policies** | `GET /api/v1/runs/{runId}/clients`<br>`GET /api/v1/runs/{runId}/clients/{clientId}`<br>`GET /api/v1/clients/{clientId}/policy` | View all 50 clients, their risk profiles, constraint policies, current NAV, allocations, and drawdown. |
| **Portfolio Trajectory** | `GET /api/v1/runs/{runId}/clients/{clientId}/valuations`<br>`GET /api/v1/runs/{runId}/clients/{clientId}/holdings` | Time-series NAV/weights/drawdown for charts and current asset breakdown. |
| **Compliance & Trades** | `GET /api/v1/runs/{runId}/proposals`<br>`GET /api/v1/runs/{runId}/compliance`<br>`GET /api/v1/runs/{runId}/executions` | Inspect proposed trades, approved vs. rejected decisions (with violated rule IDs), and settled executions. |
| **Audit Trail** | `GET /api/v1/runs/{runId}/audit` | Filterable, chronological audit events across all agents. |
| **Metrics** | `GET /api/v1/runs/{runId}/metrics` | Aggregate performance, Sharpe, max drawdown, compliance rejection rate, and execution latency stats. |

---

## 4. Unresolved API Questions

1. **Simulation Trigger Model:** Should the one-command container entrypoint run the 50-client simulation automatically on startup and then serve the API/UI, or run as a CLI job separately from an API server mode? *(Recommendation: Support CLI mode `--mode=simulate` for fast <3m evaluation and `--mode=server` / combined entrypoint for Docker Compose.)*
2. **Real-Time Updates:** Does the UI need polling only (`GET /runs/{id}`) or Server-Sent Events (SSE) during live simulation runs? *(Polling is simpler and sufficient if a 24-month run finishes in a few seconds.)*
3. **CORS / Reverse Proxy:** In Docker Compose, will Nginx serve the React bundle and proxy `/api` to Go, or will Go serve the static compiled React `dist/` assets directly? *(Go serving static `dist/` or Nginx proxy—decide in `TASK-013`.)*
4. **Authentication:** Since this is a local/containerized challenge evaluation platform, is unauthenticated read access on localhost acceptable? *(Document explicitly.)*
