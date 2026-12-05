# PULSE — Autonomous Multi-Agent Portfolio Management System

> **Yubi Engineering Campus Challenge — Problem Statement 5:**
> *Execute continuous asset management across 50 distinct client accounts over a simulated two-year horizon (504 trading ticks) with zero compliance breaches, zero unsuitable trades, exact decimal financial conservation, and an immutable audit trail.*

![PULSE Architecture](docs/assets/architecture-pipeline.png)

---

## 1. Key Engineering Guarantees

- **Zero Floating-Point Drift (`INV-04`, `ADR-009`):** All prices, quantities, weights, fees, NAVs, volatility, and drawdowns use exact fixed-point decimal arithmetic (`shopspring/decimal` v1.6.0, Banker's half-even rounding) mapped 1:1 to PostgreSQL `NUMERIC` columns—zero `float64` in financial math.
- **Independent, Fail-Closed Compliance Gate (`INV-01`, `INV-02`):** `src/pkg/compliance` is decoupled from `src/pkg/portfolio` and `src/pkg/execution`. Every trade requires an HMAC-SHA256 `ApprovalToken` bound to `(ProposalID, PolicyVersion, PolicyHash, AccountVersion, ClientStateHash, Tick, EstimatedFee)` (`PULSE_COMPLIANCE_HMAC_KEY`), re-verified inside the settlement transaction against locked PostgreSQL portfolio rows.
- **Atomic Settlement & Idempotency (`INV-03`, `INV-05`):** Per-client `SELECT ... FOR UPDATE` row locking (`ADR-015`) ensures disjoint clients execute concurrently in a bounded worker pool while conflicting same-client updates serialize cleanly. Global `UNIQUE(idempotency_key)` and `UNIQUE(proposal_id)` constraints prevent duplicate fills across retries.
- **Immutable Hash-Chained Audit Ledger (`INV-06`):** `audit_events` stores canonical sorted-key JSONB payloads linked by length-prefixed SHA-256 hashes serialized via `audit_chain_head FOR UPDATE`, guarded by PostgreSQL `BEFORE UPDATE OR DELETE` immutability triggers (`trg_audit_events_immutable`).
- **Deterministic Replay (`INV-07`):** Integer `SplitMix64 + PCG32` (`splitmix64-pcg32-xsh-rr-v1`) domain-separated PRNG streams + bounded Irwin–Hall ($K=12$) shocks drive a 4-state Markov/scheduled market across `252` synthetic trading sessions/year (`504` ticks).

---

## 2. Visual Showcase (Real Live PostgreSQL 16.6 `50 × 504` Run)

### Live CLI Execution Output (`RUN-SHOWCASE-50x504`)
![CLI Simulation Terminal Output](docs/assets/cli-simulation-terminal.png)

### 50-Client Portfolio Trajectories & Drawdowns Across Regimes
![Portfolio Trajectories](docs/assets/portfolio-trajectories.png)

### Compliance Gate Enforcement & Ending Risk-Tier Profile
![Compliance and Risk Metrics](docs/assets/compliance-risk-metrics.png)

---

## 3. Reproducible Execution (`< 3 Minutes`)

### Prerequisites
- Go `1.24.5` (`GOTOOLCHAIN=local`)
- Node `24.x` (`npm ci` for local frontend dev/tests; bundled automatically in Docker)
- Docker Desktop (or PostgreSQL `16.6`)

### Setup Local Environment (`.env`)
Copy the template and supply **your own** unique `POSTGRES_PASSWORD` and `PULSE_COMPLIANCE_HMAC_KEY` (`>= 16` bytes). Never pass `.env.example` directly to `docker compose` and never commit `.env`:

```bash
cp .env.example .env
# Edit .env to set POSTGRES_PASSWORD and PULSE_COMPLIANCE_HMAC_KEY (>= 16 bytes)
```

### Flow A — One-Command CLI Simulation (`50 Clients × 504 Ticks`)
On a fresh volume (`docker compose --env-file .env down -v` when resetting), `postgres` starts healthy, `pulse` applies embedded migrations `00001`–`00004`, seeds 50 clients + 8 INR instruments, executes ticks `0..504`, verifies `INV-01`–`INV-06`, and emits JSON telemetry (`status: "COMPLETED"`, `all_satisfied: true`, `< 180s`):

```bash
docker compose --env-file .env up -d postgres --wait
docker compose --env-file .env run --rm pulse -simulate -regime=full-cycle -ticks=504 -workers=6
```

*(Note: Fresh `-simulate` runs enforce Tick-0 isolation and fail closed with `ErrDirtyPortfolioState` if run again against an already-mutated volume; use `-resume-run-id=<RUN_ID>` to resume an `ABORTED` run or `docker compose --env-file .env down -v` to reset a disposable local volume.)*

### Flow B — Full-Stack React + TypeScript Dashboard (`http://localhost:8080`)
Build and start both PostgreSQL and the PULSE HTTP API + React Operations Console:

```bash
docker compose --env-file .env up --build -d
```

Verify:
- Dashboard UI: open `http://localhost:8080/` (serves bundled `web/dist/index.html`)
- API health & capabilities: `curl http://localhost:8080/api/v1/health` (`"database":"connected"`, `"simulation_configured":true`)
- Simulation runs: `curl http://localhost:8080/api/v1/runs`
- From the UI, you can start, monitor, cancel (`ABORTED`), and resume simulations and inspect all 50 client portfolios, risk telemetry, compliance decisions, executions, and the verified SHA-256 audit chain.

---

## 4. Architectural Execution Flow

1. **Startup & Seeding:** `cmd/pulse` validates `PULSE_COMPLIANCE_HMAC_KEY`, applies embedded `goose` migrations (`00001`–`00004`), and idempotently seeds 8 registered INR instruments (`EQ_BROAD`, `EQ_LARGECAP`, `EQ_MIDCAP`, `BOND_GOV_SHORT`, `BOND_GOV_MED`, `BOND_CORP_HG`, `GOLD`, `CASH_INR`) and 50 distinct clients (`CLIENT-001`..`CLIENT-050`) across 5 risk profiles.
2. **Market Tick (`Coordinator` single goroutine):** Advances `MarketAgent` (`0..504`), produces an immutable `MarketSnapshot`, and persists `market_prices` scoped by `run_id`.
3. **Per-Client Pipeline (Bounded Worker Pool, 1 Worker/Client/Tick):**
   - `PortfolioAgent.Evaluate` computes drift and two-phase `SELL`-before-`BUY` proposals with deterministic SHA-256 `ProposalID` & `IdempotencyKey`.
   - `RiskAgent.AssessBatch` evaluates pre/post exposure, rolling volatility (`RollingWindow=20`), and full-horizon drawdown.
   - `ComplianceEngine.EvaluateBatch` independently validates all constraints (`MinCashWeight`, `MaxEquityWeight`, `MaxSingleAssetWeight`, `RestrictedAssets`, drawdown/volatility/turnover ceilings) and signs `ApprovalToken`s only for `APPROVED` legs.
   - **TX-A (`PersistEvaluatedBatch`):** When rejections occur, persists all proposals, risk assessments, and both `APPROVED` & `REJECTED` decisions (with `ViolatedRules`) + `audit_events` before filtering approved legs. Rejected proposals **never** enter `ExecutionEngine`.
   - **TX-B (`ExecuteApprovedBatch`):** Locks `portfolios FOR UPDATE`, verifies `ApprovalToken` against live DB state, settles cash/positions atomically, bumps `account_version`, and appends `EXECUTION` audit events via `RecordBatchInTx`.
4. **Tick Barrier (`TX-C`) & Post-Run Verification:** Flushes 50 `portfolio_valuations` rows per tick, advances `last_completed_tick` (supporting `ABORTED` partial-tick resume), then verifies `ReconcileClientLedger` (`INV-01`, `INV-03`, `INV-04`), `VerifyChainIntegrity` + `VerifyAuditCompleteness` + SQL parity (`INV-06`), and `INV-02`.

---

## 5. Automated Test & Verification Commands

```powershell
# Static checks & unit tests
$env:GOTOOLCHAIN="local"
go mod verify
gofmt -l src tests
go vet ./...
go build ./...
```

```powershell
# Full PostgreSQL 16.6 Go test suite (0 skipped tests)
$env:PULSE_TEST_DATABASE_URL="postgres://<POSTGRES_USER>:<POSTGRES_PASSWORD>@127.0.0.1:5433/<POSTGRES_DB>?sslmode=disable"
go test -count=1 ./...
```

```bash
# Race detector under Linux / WSL (with live PostgreSQL)
WSLENV=PULSE_TEST_DATABASE_URL wsl go test -race -count=1 ./src/pkg/... ./tests/smoke/... ./tests/concurrency/... ./tests/integration/...
```

```bash
# Frontend TypeScript check, Vitest suite & Vite production build
cd web && npm ci && npm run typecheck && npm test && npm run build
```

---

## 6. Repository Structure

```text
pulse/
├── README.md                  # Architecture, execution flows, screenshots & run commands
├── SUBMISSION.md              # Yubi technical write-up (<= 800 words)
├── Dockerfile                 # Multi-stage Node 24 + Go 1.24.5 -> Alpine 3.21 build
├── docker-compose.yml         # PostgreSQL 16.6 + PULSE service stack (requires .env secrets)
├── Makefile                   # build, run, simulate, simulate-docker, web-test, web-build, up, down
├── docs/                      # Architecture, domain, DB, benchmark specs & visual assets
├── web/                       # React 19 + TypeScript + Vite dashboard & Vitest suite
├── src/
│   ├── cmd/pulse/             # CLI entrypoint (-simulate, -healthcheck, HTTP API + SPA server)
│   └── pkg/
│       ├── audit/             # Hash-chained immutable audit ledger & verifiers
│       ├── compliance/        # Independent fail-closed policy & HMAC token engine
│       ├── config/            # Environment validation (including PULSE_COMPLIANCE_HMAC_KEY)
│       ├── domain/            # Zero-float64 financial math & 8-asset fixed universe
│       ├── execution/         # Atomic ACID settlement & ledger reconciliation
│       ├── market/            # Deterministic SplitMix64/PCG32 + Irwin-Hall + Markov engine
│       ├── platform/          # pgxpool DB connector & slog JSON/text logger
│       ├── portfolio/         # Rebalancing engine, valuation & drift logic
│       ├── risk/              # Pre/post-trade risk metrics & breach flags
│       ├── server/            # /healthz, /readyz, /api/v1/* & static SPA server
│       ├── simulation/        # 50x504 coordinator, worker pool, recovery & INV verifier
│       └── storage/           # Embedded goose SQL migrations (00001-00004), seeder & repos
└── tests/
    ├── unit/                  # Worked-example financial math tests
    ├── smoke/                 # Foundation package smoke tests
    ├── integration/           # Live PostgreSQL 16.6 ACID, race, replay & 50x504 tests
    ├── invariants/            # System-wide INV-01..INV-07 & 50x504 Markov suite
    ├── concurrency/           # Multi-worker + live audit/reconcile reader race stress
    ├── adversarial/           # Rogue proposals, dynamic DB policy & crash/OOS stress
    └── benchmarks/            # Isolated Go microbenchmarks & 50/500-client profiling
```
