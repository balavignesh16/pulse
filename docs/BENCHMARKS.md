# PULSE — Quantitative Benchmarks & Performance Analysis

> **Status:** `TASK-012` **Accepted — Flint `PASS WITH FINDINGS; independently acceptable`**.
> **Strict Rule:** Every number below is an empirical measurement from live execution on the documented hardware/PostgreSQL 16.6 environment, with Hydrogen's initial runs and Flint's independent reproductions distinguished explicitly. No fabricated or extrapolated 10× claims.

---

## 1. Environment & Workload Metadata

- **CPU:** `12th Gen Intel(R) Core(TM) i5-12500H` (12 cores / 16 logical processors)
- **RAM:** `15.63 GiB`
- **OS:** Windows (`amd64`), with WSL2 Ubuntu (`linux/amd64`) for `-race` verification
- **Go Version:** `go1.24.5 windows/amd64` / `go1.24.5 linux/amd64`
- **PostgreSQL Version & Config:** `PostgreSQL 16.6 on x86_64-pc-linux-musl` (`postgres:16.6-alpine3.21` Docker container on `127.0.0.1:5433`), `max_connections = 100`, `shared_buffers = 128MB`, `synchronous_commit = on`, `work_mem = 4MB`
- **Pool Size:** `pgxpool` `MaxConns = 16` (50-client benchmarks), `MaxConns = 24` (500-client benchmarks), `MaxConns = 8` (single-trade DB microbenchmark)
- **Workload Parameters:** `8` registered INR instruments, `50` baseline clients (`500` clients for 10× scale), `504` trading ticks (`24` months, `252` sessions/year), `seed = 20261204` (`seed.DefaultSeed`), `15 bps` transaction fee (`min 25 INR`), exact `shopspring/decimal` half-even arithmetic (`0` financial `float64`).

---

## 2. Component Microbenchmarks (`testing.B`)

Command:
```powershell
$env:PULSE_TEST_DATABASE_URL = "postgres://pulse:change_me_local_dev_only@127.0.0.1:5433/pulse?sslmode=disable"
go test -run=^$ -bench="Benchmark(MarketGeneration504Ticks|PortfolioEvaluateRebalance|RiskAssess|ComplianceEvaluate)" -benchmem ./tests/benchmarks/...
go test -run=^$ -bench="BenchmarkExecutionSingleTradePostgres" -benchtime=50x -benchmem ./tests/benchmarks/...
```

| Benchmark | Iterations | Latency (`ns/op` / `ms`) | Percentiles | Memory / Allocs |
| :--- | ---: | ---: | :--- | :--- |
| `BenchmarkMarketGeneration504Ticks-16` | `34` | `30,339,074 ns/op` (`30.34 ms` for 504 ticks, `~60.2 µs/tick`) | — | `32,195,402 B/op`, `711,158 allocs/op` |
| `BenchmarkPortfolioEvaluateRebalance-16` | `22,365` | `54,361 ns/op` (`54.4 µs/op`) | — | `50,037 B/op`, `1,031 allocs/op` |
| `BenchmarkRiskAssess-16` | `10,000` | `130,676 ns/op` (`130.7 µs/op`) | — | `121,917 B/op`, `1,698 allocs/op` |
| `BenchmarkComplianceEvaluate-16` | `50,955` | `25,734 ns/op` (`25.7 µs/op`) | Sub-ms mean (`25.7 µs`); **Windows `time.Since` granularity (~`0.5–1 ms`) makes `p50_ns`/`p95_ns` `0` readings unreliable — never interpret `0` as zero latency** | `22,679 B/op`, `383 allocs/op` |
| `BenchmarkExecutionSingleTradePostgres-16` | `50` | `13,075,644 ns/op` (`13.08 ms/op`) | `p50 = 12,645 µs`, `p95 = 15,373 µs`, `p99 = 24,589 µs` | `80,514 B/op`, `1,407 allocs/op` |

---

## 3. Baseline 50 × 504 End-to-End Benchmarks (`ProfileMarkov` & `ProfileFullCycle`)

Commands:
```powershell
go test -run=^$ -bench="BenchmarkSimulationBaseline50x504" -benchtime=1x -benchmem `
  -cpuprofile="scratch/cpu_50x504.prof" -memprofile="scratch/mem_50x504.prof" ./tests/benchmarks/...
go test -v -run=^$ -bench="BenchmarkSimulationFinancialAndDBProfile50x504" -benchtime=1x ./tests/benchmarks/...
```

| Workload | Workers | Hydrogen Wall Time | Flint Independent Wall Time | Client-Ticks/s (Hydrogen) | Total Allocated / Op (Hydrogen) |
| :--- | ---: | ---: | ---: | ---: | :--- |
| `50 × 504` (`ProfileMarkov`) | `1` | `36.74 s` | `54.55 s` | `687.2` (`108.5` prop/s, `28.98` exec/s) | `8,945,511,368 B` (`8.95 GB`), `245,703,428 allocs` |
| `50 × 504` (`ProfileMarkov`) | `4` | `25.16 s` | `28.53 s` | `1,004` (`158.5` prop/s, `42.33` exec/s) | `8,948,070,128 B` (`8.95 GB`), `245,750,282 allocs` |
| `50 × 504` (`ProfileMarkov`) | `8` | `22.03 s` | `29.28 s` | `1,146` (`181.0` prop/s, `48.34` exec/s) | `8,946,906,600 B` (`8.95 GB`), `245,758,882 allocs` |
| `50 × 504` (`ProfileFullCycle`) | `8` | `102.87 s` | — | `~245.5` (`39,463` prop, `2,483` exec, `36,980` rej) | — |

- Both `ProfileMarkov` (`22.03 s`–`54.55 s`) and `ProfileFullCycle` (`102.87 s`) complete well below the **180s** hard mandate for the required `50 × 504` workload.
- **Worker-Scaling Note:** Hydrogen measured `1.67×` at `workers=8` vs `workers=1` (`36.74 s` -> `22.03 s`), whereas Flint's independent run measured `54.55 s` (`w=1`) -> `28.53 s` (`w=4`, `1.91×`) -> `29.28 s` (`w=8`, slight regression vs `w=4` due to `audit_chain_head` lock/OS scheduling contention). Do not claim monotonic `1.67×` scaling at `w=8`.

---

## 4. 10× Scale Assessment (`500` Clients × `50`, `100`, and Full `504` Ticks)

Commands:
```powershell
go test -run=^$ -bench="BenchmarkSimulationScale500Clients" -benchtime=1x -benchmem ./tests/benchmarks/...
go test -v -run=^$ -bench="BenchmarkSimulationScale500x504Full" -benchtime=1x -benchmem -timeout 8m ./tests/benchmarks/...
```

| Workload | Clients × Ticks | Client-Ticks | Workers | Wall Time | Client-Ticks/s | Proposals / Executions | Total Allocated / Op |
| :--- | ---: | ---: | ---: | ---: | ---: | :--- | :--- |
| `BenchmarkSimulationScale500Clients` | `500 × 50` | `25,500` | `8` | `31.73 s` | `803.6` | `75.63` prop/s, `75.63` exec/s | `3.46 GB`, `68.32M allocs` |
| `BenchmarkSimulationScale500Clients` | `500 × 100` | `50,500` | `8` | `37.34 s` | `1,352` | `64.27` prop/s, `64.27` exec/s | `7.26 GB`, `158.09M allocs` |
| `BenchmarkSimulationScale500x504Full` | `500 × 504` | `252,500` | `8` | **`207.08 s`** (Hydrogen) / **`248.68 s`** (Flint) | `1,219` (Hydrogen) | `39,870` proposals (`192.5/s`), `10,650` execs (`51.43/s`), `29,220` rejections, `2,877,357.50 INR` fees | `88.93 GB`, `2.449B allocs` |

- **10× Scaling Behavior:** The full `500 × 504` (`252,500` client-ticks) `ProfileMarkov` run completed cleanly with `AllSatisfied == true` in **`207.08 s`** (Hydrogen) and **`248.68 s`** (Flint), with zero deadlocks or transaction failures and exact `10×` deterministic proposal/execution/fee counts. **Both runs exceed `180 s`; the 10× workload does NOT meet the `< 180 s` baseline threshold** (only the required `50 × 504` workload meets `< 180 s`).

---

## 5. CPU, Memory & PostgreSQL Bottleneck Analysis (`pprof` + `pg_stat_user_tables`)

### Measured `pprof` Hotspots (`cpu_50x504.prof` / `mem_50x504.prof` across 3 `50×504` runs)
1. **Garbage Collection & Heap Allocation (`56.14%` cum CPU):** `runtime.gcDrain` accounts for **`26.49s` cum (`34.22%`)** and `runtime.mallocgc` **`16.97s` cum (`21.92%`)** out of `77.42s` sampled CPU.
2. **`O(T^2)` Period Return Recomputation (`29.34%` cum alloc_space):** `pulse/src/pkg/domain.CalculatePeriodReturns` accounts for **`7.32 GB` cum (`29.34%`)** across the 3 runs (`~2.44 GB` per `50×504` run), driven by `math/big.nat.make` (`12.73 GB`, `51.01%` flat) and `decimal.Decimal.quoRem` (`7.81 GB` cum, `31.28%`). On every tick `t`, `buildValuationRow` passes the full `[0..t-1]` `priorNAVs` slice into `AssessState`, recomputing all prior returns before taking the trailing `RollingWindow=20` slice.
3. **Per-Call Universe Allocation (`7.42%` cum alloc_space):** `domain.DefaultUniverse` (`1.09 GB`, `4.37%`) and `domain.DefaultUniverseMap` (`0.76 GB` cum, `3.05%`) allocate fresh slices/maps on every `EvaluateValuation` (`3.71 GB` cum, `14.87%`) and `validateSnapshotCore` call.
4. **PostgreSQL Serialization & Synchronous Commit (`12.65 ms` p50 per execution):**
   - `ProfileFullCycle` (`102.87s`) spends `~4×` longer than `ProfileMarkov` (`25.71s`) because its `CRASH`+`WHIPSAW` phases generate `36,980` rejected proposals (vs `2,922` in `ProfileMarkov`).
   - Measured `pg_stat_user_tables`: `ProfileFullCycle` executed **`120,455` `audit_events` inserts** and **`12,072` `audit_chain_head` updates** (`SELECT ... FOR UPDATE` single-row lock) vs **`12,702` `audit_events` inserts** and **`3,747` `audit_chain_head` updates** in `ProfileMarkov`.
   - Each transaction pays `synchronous_commit = on` fsync latency (`12.65 ms` p50).

### Smallest Justified Optimizations (Recommended, Not Applied to Preserve Frozen `TASK-003`–`TASK-011`)
- **Zero production optimizations were implemented in `TASK-012`** (`0` `src/` edits), because the required `50 × 504` baseline (`22.03s–54.55s` Markov / `102.87s` FullCycle) already meets the `< 180s` mandate, and modifying `src/pkg/domain` or `src/pkg/risk` would alter accepted `TASK-003`/`TASK-007` packages.
- If future scale requires `< 60s` at `500 × 504`, the two smallest zero-behavior-change optimizations proven by `pprof` are:
  1. Slice `priorNAVs` to `RollingWindow + 1` in `AssessState` when `DrawdownWindow == 0` / incremental peak tracking, eliminating `O(T^2)` `CalculatePeriodReturns` divisions (`~29%` alloc reduction).
  2. Cache a read-only `DefaultUniverse` map/lookup instead of allocating on every call (`~7.4%` alloc reduction).

---

## 7. Flint Review Findings & Limitations (`T-12-F-01`–`T-12-F-12`, All Non-Blocking)

- **Verdict:** **`PASS WITH FINDINGS; independently acceptable`** (`T-12-F-01`–`T-12-F-12` all non-blocking; per-ID severity table not present in `docs/reviews/`).
- **Documented Limitations & Clarifications:**
  - `500 × 504` (`207.08s` Hydrogen / `248.68s` Flint) exceeds `180s`; only `50 × 504` meets `< 180s`.
  - Worker-count scaling is non-monotonic in Flint's reproduction (`54.55s` @ `w=1`, `28.53s` @ `w=4`, `29.28s` @ `w=8`), contradicting a blanket `1.67×` at `w=8` claim.
  - `logFinancialAndDBSummary` in `tests/benchmarks/e2e_scale_benchmarks_test.go` uses `Float64()`/`math.Pow` strictly for post-run aggregate benchmark reporting (Sharpe/annualized return); production financial math in `src/` remains 100% `shopspring/decimal`.
  - Windows timer granularity (~`0.5–1 ms`) makes sub-millisecond `ComplianceEvaluate` `p50_ns`/`p95_ns` `0` readings unreliable (never interpret `0` as zero latency).
  - `pprof` profiles (`cpu_50x504.prof`, `mem_50x504.prof`) were written to scratch artifacts rather than committed to git.

---

## 6. Quantitative Financial Metrics (`50 × 504`, `seed = 20261204`, $R_f = 4.00\%$)

| Profile | Risk Tier (`n=10` each) | Mean Cum. Return | Mean Ann. Return | Mean Ann. Vol | Sharpe ($R_f=4\%$) | Mean Max Drawdown |
| :--- | :--- | ---: | ---: | ---: | ---: | ---: |
| `ProfileFullCycle` | `CONSERVATIVE` | `+6.43%` | `+3.16%` | `1.84%` | `-0.45` | `2.75%` |
| `ProfileFullCycle` | `MODERATE` | `-8.28%` | `-4.23%` | `3.94%` | `-2.09` | `16.69%` |
| `ProfileFullCycle` | `BALANCED` | `-17.68%` | `-9.27%` | `6.12%` | `-2.17` | `27.41%` |
| `ProfileFullCycle` | `GROWTH` | `-28.12%` | `-15.22%` | `8.52%` | `-2.26` | `40.00%` |
| `ProfileFullCycle` | `AGGRESSIVE` | `-37.26%` | `-20.79%` | `11.31%` | `-2.19` | `49.28%` |
| `ProfileMarkov` | `CONSERVATIVE` | `+9.32%` | `+4.56%` | `1.88%` | `+0.30` | `2.04%` |
| `ProfileMarkov` | `MODERATE` | `+0.14%` | `+0.07%` | `4.07%` | `-0.97` | `8.39%` |
| `ProfileMarkov` | `BALANCED` | `-6.33%` | `-3.22%` | `6.54%` | `-1.10` | `16.05%` |
| `ProfileMarkov` | `GROWTH` | `-13.78%` | `-7.14%` | `10.07%` | `-1.11` | `27.31%` |
| `ProfileMarkov` | `AGGRESSIVE` | `-20.95%` | `-11.09%` | `13.04%` | `-1.16` | `36.38%` |

- **Monotonicity Verified:** Realized annualized volatility and maximum drawdown increase strictly from `CONSERVATIVE` (`1.84%–1.88%` vol, `2.04%–2.75%` MDD) through `AGGRESSIVE` (`11.31%–13.04%` vol, `36.38%–49.28%` MDD) in both profiles.
- **Cost Drag:** Total fees = `308,653.70 INR` (`11.36 bps` of initial NAV) in `ProfileFullCycle` and `287,735.75 INR` (`10.59 bps` of initial NAV) in `ProfileMarkov`.
