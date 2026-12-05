package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/simulation"
	"pulse/src/pkg/storage/seed"
)

// APIConfig wires optional PostgreSQL-backed dashboard API and static UI serving.
type APIConfig struct {
	Pool              *pgxpool.Pool
	ComplianceHMACKey string
	StaticDir         string
}

type simController struct {
	pool              *pgxpool.Pool
	complianceHMACKey string

	mu           sync.Mutex
	activeRunID  string
	activeCancel context.CancelFunc
	wg           sync.WaitGroup
}

func newSimController(pool *pgxpool.Pool, hmacKey string) *simController {
	return &simController{
		pool:              pool,
		complianceHMACKey: hmacKey,
	}
}

func (sc *simController) simulationConfigured() bool {
	return sc != nil && sc.pool != nil && len(sc.complianceHMACKey) >= 16
}

func (sc *simController) getActiveRunID() string {
	if sc == nil {
		return ""
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.activeRunID
}

func (sc *simController) cancelActive(runID string) bool {
	if sc == nil {
		return false
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.activeRunID == "" || (runID != "" && sc.activeRunID != runID) {
		return false
	}
	if sc.activeCancel != nil {
		sc.activeCancel()
	}
	return true
}

func (sc *simController) shutdown() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	if sc.activeCancel != nil {
		sc.activeCancel()
	}
	sc.mu.Unlock()
	sc.wg.Wait()
}

func (s *Server) registerAPIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/health", s.handleAPIHealth)
	mux.HandleFunc("GET /api/v1/runs", s.handleListRuns)
	mux.HandleFunc("POST /api/v1/runs", s.handleStartRun)
	mux.HandleFunc("GET /api/v1/runs/{runId}", s.handleGetRun)
	mux.HandleFunc("POST /api/v1/runs/{runId}/cancel", s.handleCancelRun)
	mux.HandleFunc("POST /api/v1/runs/{runId}/resume", s.handleResumeRun)
	mux.HandleFunc("GET /api/v1/runs/{runId}/clients", s.handleListRunClients)
	mux.HandleFunc("GET /api/v1/runs/{runId}/clients/{clientId}", s.handleGetRunClient)
	mux.HandleFunc("GET /api/v1/runs/{runId}/decisions", s.handleListRunDecisions)
	mux.HandleFunc("GET /api/v1/runs/{runId}/executions", s.handleListRunExecutions)
	mux.HandleFunc("GET /api/v1/runs/{runId}/audit", s.handleListRunAudit)

	if s.staticDir != "" {
		mux.Handle("/", spaFileServer(s.staticDir))
	}
}

func spaFileServer(staticDir string) http.Handler {
	absDir, err := filepath.Abs(staticDir)
	if err != nil {
		absDir = staticDir
	}
	fs := http.FileServer(http.Dir(absDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeAPIError(w, http.StatusNotFound, "not_found", "API endpoint not found")
			return
		}
		cleanPath := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		target := filepath.Join(absDir, cleanPath)
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		indexFile := filepath.Join(absDir, "index.html")
		if _, err := os.Stat(indexFile); err == nil {
			http.ServeFile(w, r, indexFile)
			return
		}
		http.NotFound(w, r)
	})
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{
		"code":    code,
		"message": message,
	})
}

func (s *Server) requireDB(w http.ResponseWriter) *pgxpool.Pool {
	if s.api == nil || s.api.pool == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "database_unavailable", "PostgreSQL database is not connected")
		return nil
	}
	return s.api.pool
}

func parseLimitOffset(r *http.Request, defaultLimit int) (int, int) {
	limit := defaultLimit
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			if v < 1 {
				v = 1
			} else if v > 200 {
				v = 200
			}
			limit = v
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			offset = v
		}
	}
	return limit, offset
}

func (s *Server) handleAPIHealth(w http.ResponseWriter, r *http.Request) {
	dbState := "not_configured"
	if s.readiness != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		detail, err := s.readiness.Ready(ctx)
		if err != nil {
			dbState = "disconnected"
		} else {
			dbState = detail
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"service":               "pulse",
		"database":              dbState,
		"simulation_configured": s.api.simulationConfigured(),
		"active_run_id":         s.api.getActiveRunID(),
	})
}

type runSummaryDTO struct {
	RunID             string          `json:"run_id"`
	ScenarioID        string          `json:"scenario_id"`
	Seed              string          `json:"seed"`
	RegimeProfile     string          `json:"regime_profile"`
	TotalTicks        int             `json:"total_ticks"`
	StartYear         int             `json:"start_year"`
	WorkerCount       int             `json:"worker_count"`
	LastCompletedTick int             `json:"last_completed_tick"`
	Status            string          `json:"status"`
	ErrorMessage      string          `json:"error_message"`
	StartedAt         time.Time       `json:"started_at"`
	CompletedAt       *time.Time      `json:"completed_at,omitempty"`
	Summary           json.RawMessage `json:"summary,omitempty"`
	LiveCounts        *runCountsDTO   `json:"live_counts,omitempty"`
}

type runCountsDTO struct {
	Proposals         int    `json:"proposals"`
	Approved          int    `json:"approved"`
	Rejected          int    `json:"rejected"`
	Executions        int    `json:"executions"`
	ExecutionFailures int    `json:"execution_failures"`
	TotalFeesINR      string `json:"total_fees_inr"`
	ValuationRows     int    `json:"valuation_rows"`
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	rows, err := pool.Query(ctx, `
		SELECT run_id, scenario_id, seed::text, regime_profile, total_ticks, start_year,
		       worker_count, last_completed_tick, status, error_message, started_at, completed_at, summary_json
		FROM simulation_runs
		ORDER BY started_at DESC
		LIMIT 50
	`)
	if err != nil {
		s.logger.Error("list simulation_runs failed", "error", err.Error())
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to query simulation runs")
		return
	}
	defer rows.Close()

	runs := make([]runSummaryDTO, 0)
	for rows.Next() {
		var item runSummaryDTO
		if err := rows.Scan(
			&item.RunID, &item.ScenarioID, &item.Seed, &item.RegimeProfile,
			&item.TotalTicks, &item.StartYear, &item.WorkerCount, &item.LastCompletedTick,
			&item.Status, &item.ErrorMessage, &item.StartedAt, &item.CompletedAt, &item.Summary,
		); err != nil {
			s.logger.Error("scan simulation_runs failed", "error", err.Error())
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode simulation runs")
			return
		}
		if item.Status != "COMPLETED" {
			item.Summary = nil
		}
		runs = append(runs, item)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_rows_failed", "failed reading simulation runs")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"active_run_id": s.api.getActiveRunID(),
		"runs":          runs,
	})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	if runID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_run_id", "runId is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var item runSummaryDTO
	err := pool.QueryRow(ctx, `
		SELECT run_id, scenario_id, seed::text, regime_profile, total_ticks, start_year,
		       worker_count, last_completed_tick, status, error_message, started_at, completed_at, summary_json
		FROM simulation_runs
		WHERE run_id = $1
	`, runID).Scan(
		&item.RunID, &item.ScenarioID, &item.Seed, &item.RegimeProfile,
		&item.TotalTicks, &item.StartYear, &item.WorkerCount, &item.LastCompletedTick,
		&item.Status, &item.ErrorMessage, &item.StartedAt, &item.CompletedAt, &item.Summary,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, http.StatusNotFound, "run_not_found", fmt.Sprintf("simulation run %s not found", runID))
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to load simulation run")
		return
	}

	if item.Status != "COMPLETED" {
		item.Summary = nil
	}

	var counts runCountsDTO
	if err := pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM trade_proposals WHERE run_id = $1),
			(SELECT COUNT(*) FROM compliance_decisions WHERE run_id = $1 AND verdict = 'APPROVED'),
			(SELECT COUNT(*) FROM compliance_decisions WHERE run_id = $1 AND verdict = 'REJECTED'),
			(SELECT COUNT(*) FROM executions WHERE run_id = $1),
			(SELECT COUNT(*) FROM audit_events WHERE run_id = $1 AND stage = 'EXECUTION_FAILURE'),
			(SELECT COALESCE(SUM(fee_charged), 0)::numeric(20,2)::text FROM executions WHERE run_id = $1),
			(SELECT COUNT(*) FROM portfolio_valuations WHERE run_id = $1)
	`, runID).Scan(
		&counts.Proposals, &counts.Approved, &counts.Rejected,
		&counts.Executions, &counts.ExecutionFailures, &counts.TotalFeesINR, &counts.ValuationRows,
	); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to load live run counts")
		return
	}
	item.LiveCounts = &counts

	writeJSON(w, http.StatusOK, item)
}

type startRunRequest struct {
	RunID         string `json:"run_id"`
	ScenarioID    string `json:"scenario_id"`
	Seed          uint64 `json:"seed"`
	RegimeProfile string `json:"regime_profile"`
	TotalTicks    int    `json:"total_ticks"`
	WorkerCount   int    `json:"worker_count"`
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	if !s.api.simulationConfigured() {
		writeAPIError(w, http.StatusServiceUnavailable, "simulation_unavailable", "PostgreSQL and PULSE_COMPLIANCE_HMAC_KEY (>= 16 bytes) are required")
		return
	}

	var req startRunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "invalid request JSON payload")
		return
	}

	if strings.TrimSpace(req.ScenarioID) == "" {
		req.ScenarioID = "PULSE-50x504"
	}
	if req.Seed == 0 {
		req.Seed = seed.DefaultSeed
	}
	if strings.TrimSpace(req.RegimeProfile) == "" {
		req.RegimeProfile = string(simulation.ProfileFullCycle)
	}
	if req.TotalTicks <= 0 {
		req.TotalTicks = domain.SimulationTotalTicks
	}
	if req.TotalTicks > 5040 {
		writeAPIError(w, http.StatusBadRequest, "invalid_ticks", "total_ticks must be between 1 and 5040")
		return
	}
	if req.WorkerCount <= 0 {
		req.WorkerCount = 4
	}
	if req.WorkerCount > 32 {
		writeAPIError(w, http.StatusBadRequest, "invalid_workers", "worker_count must be between 1 and 32")
		return
	}
	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		runID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	}

	simCfg := simulation.DefaultRunConfig(runID, req.ScenarioID, req.Seed, simulation.RegimeProfile(req.RegimeProfile), req.WorkerCount)
	simCfg.TotalTicks = req.TotalTicks
	if err := simCfg.Validate(); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_run_config", err.Error())
		return
	}

	if err := s.launchSimulationAsync(r.Context(), simCfg); err != nil {
		if errors.Is(err, simulation.ErrActiveRunExists) {
			writeAPIError(w, http.StatusConflict, "active_run_exists", err.Error())
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "simulation_start_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"run_id": runID,
		"status": "RUNNING",
	})
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("runId"))
	if runID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_run_id", "runId is required")
		return
	}
	if !s.api.cancelActive(runID) {
		writeAPIError(w, http.StatusConflict, "run_not_active", fmt.Sprintf("run %s is not currently running in this server", runID))
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"run_id": runID,
		"status": "CANCELLING",
	})
}

func (s *Server) handleResumeRun(w http.ResponseWriter, r *http.Request) {
	if !s.api.simulationConfigured() {
		writeAPIError(w, http.StatusServiceUnavailable, "simulation_unavailable", "PostgreSQL and PULSE_COMPLIANCE_HMAC_KEY (>= 16 bytes) are required")
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	if runID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_run_id", "runId is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var scenarioID, seedText, profile, status string
	var totalTicks, startYear, workerCount int
	err := s.api.pool.QueryRow(ctx, `
		SELECT scenario_id, seed::text, regime_profile, total_ticks, start_year, worker_count, status
		FROM simulation_runs
		WHERE run_id = $1
	`, runID).Scan(&scenarioID, &seedText, &profile, &totalTicks, &startYear, &workerCount, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, http.StatusNotFound, "run_not_found", fmt.Sprintf("simulation run %s not found", runID))
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to inspect simulation run")
		return
	}
	if status != "ABORTED" && status != "FAILED" {
		writeAPIError(w, http.StatusConflict, "run_not_resumable", fmt.Sprintf("run %s has status %s; only ABORTED or FAILED runs can be resumed", runID, status))
		return
	}
	seedVal, err := strconv.ParseUint(seedText, 10, 64)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "invalid_seed", "stored run seed is invalid")
		return
	}

	simCfg := simulation.DefaultRunConfig(runID, scenarioID, seedVal, simulation.RegimeProfile(profile), workerCount)
	simCfg.TotalTicks = totalTicks
	simCfg.StartYear = startYear
	simCfg.ResumeRunID = runID

	if err := s.launchSimulationAsync(r.Context(), simCfg); err != nil {
		if errors.Is(err, simulation.ErrActiveRunExists) {
			writeAPIError(w, http.StatusConflict, "active_run_exists", err.Error())
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "simulation_resume_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"run_id": runID,
		"status": "RUNNING",
	})
}

func (s *Server) launchSimulationAsync(reqCtx context.Context, simCfg simulation.RunConfig) error {
	sc := s.api
	sc.mu.Lock()
	defer sc.mu.Unlock()

	if sc.activeRunID != "" {
		return fmt.Errorf("%w: %s is already active", simulation.ErrActiveRunExists, sc.activeRunID)
	}

	var existingRunning string
	err := sc.pool.QueryRow(reqCtx, `SELECT run_id FROM simulation_runs WHERE status = 'RUNNING' LIMIT 1`).Scan(&existingRunning)
	if err == nil && existingRunning != "" {
		return fmt.Errorf("%w: %s is marked RUNNING in database", simulation.ErrActiveRunExists, existingRunning)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	fp, err := simulation.ComputeKeyFingerprint([]byte(sc.complianceHMACKey))
	if err != nil {
		return err
	}
	compEng, err := compliance.NewEngine([]byte(sc.complianceHMACKey))
	if err != nil {
		return err
	}
	rec, err := audit.NewRecorder(sc.pool)
	if err != nil {
		return err
	}
	execEng, err := execution.NewEngine(sc.pool, compEng, rec)
	if err != nil {
		return err
	}
	coord, err := simulation.NewCoordinator(sc.pool, compEng, fp, rec, execEng)
	if err != nil {
		return err
	}

	runCtx, cancel := context.WithCancel(context.Background())
	sc.activeRunID = simCfg.RunID
	sc.activeCancel = cancel
	sc.wg.Add(1)

	go func() {
		defer sc.wg.Done()
		defer func() {
			cancel()
			sc.mu.Lock()
			if sc.activeRunID == simCfg.RunID {
				sc.activeRunID = ""
				sc.activeCancel = nil
			}
			sc.mu.Unlock()
		}()

		sum, runErr := coord.Run(runCtx, simCfg)
		if runErr != nil {
			s.logger.Warn("async simulation ended with non-completed status", "run_id", simCfg.RunID, "error", runErr.Error())
			return
		}
		s.logger.Info("async simulation completed", "run_id", sum.RunID, "elapsed_ms", sum.ElapsedMS, "executions", sum.TotalExecutions)
	}()

	return nil
}

type clientSummaryDTO struct {
	ClientID             string            `json:"client_id"`
	PortfolioID          string            `json:"portfolio_id"`
	Name                 string            `json:"name"`
	Objective            string            `json:"objective"`
	RiskProfile          string            `json:"risk_profile"`
	MaxEquityWeight      string            `json:"max_equity_weight"`
	MinCashWeight        string            `json:"min_cash_weight"`
	MaxSingleAssetWeight string            `json:"max_single_asset_weight"`
	MaxDrawdownLimit     string            `json:"max_drawdown_limit"`
	MaxAnnualVolatility  string            `json:"max_annual_volatility"`
	RestrictedAssets     []string          `json:"restricted_assets"`
	TargetAllocations    map[string]string `json:"target_allocations"`
	LatestTick           *int              `json:"latest_tick,omitempty"`
	AccountVersion       int64             `json:"account_version"`
	CashBalance          string            `json:"cash_balance"`
	HoldingsValue        string            `json:"holdings_value"`
	NAV                  string            `json:"nav"`
	CashWeight           string            `json:"cash_weight"`
	EquityWeight         string            `json:"equity_weight"`
	BondWeight           string            `json:"bond_weight"`
	GoldWeight           string            `json:"gold_weight"`
	MaxAssetDrift        string            `json:"max_asset_drift"`
	AnnualVolatility     string            `json:"annual_volatility"`
	VolatilityAvailable  bool              `json:"volatility_available"`
	CurrentDrawdown      string            `json:"current_drawdown"`
	CumulativeReturn     string            `json:"cumulative_return"`
	ProposalCount        int               `json:"proposal_count"`
	ApprovedCount        int               `json:"approved_count"`
	RejectedCount        int               `json:"rejected_count"`
	ExecutionCount       int               `json:"execution_count"`
	TotalFeesINR         string            `json:"total_fees_inr"`
}

func (s *Server) handleListRunClients(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	rows, err := pool.Query(ctx, `
		WITH latest_val AS (
			SELECT DISTINCT ON (client_id)
				client_id, tick, account_version, cash_balance, holdings_value, nav,
				cash_weight, equity_weight, bond_weight, gold_weight,
				max_asset_drift, annual_volatility, volatility_available, current_drawdown, cumulative_return
			FROM portfolio_valuations
			WHERE run_id = $1
			ORDER BY client_id, tick DESC
		),
		prop_stats AS (
			SELECT client_id, COUNT(*) AS proposal_count
			FROM trade_proposals WHERE run_id = $1 GROUP BY client_id
		),
		dec_stats AS (
			SELECT client_id,
			       COUNT(*) FILTER (WHERE verdict = 'APPROVED') AS approved_count,
			       COUNT(*) FILTER (WHERE verdict = 'REJECTED') AS rejected_count
			FROM compliance_decisions WHERE run_id = $1 GROUP BY client_id
		),
		exec_stats AS (
			SELECT client_id, COUNT(*) AS execution_count, COALESCE(SUM(fee_charged), 0) AS total_fees
			FROM executions WHERE run_id = $1 GROUP BY client_id
		)
		SELECT
			c.client_id, p.portfolio_id, c.name, c.objective, c.risk_profile,
			c.max_equity_weight::text, c.min_cash_weight::text, c.max_single_asset_weight::text,
			c.max_drawdown_limit::text, c.max_annual_volatility::text,
			lv.tick,
			COALESCE(lv.account_version, p.account_version),
			COALESCE(lv.cash_balance, p.cash_balance)::numeric(20,2)::text,
			COALESCE(lv.holdings_value, 0)::numeric(20,2)::text,
			COALESCE(lv.nav, p.cash_balance)::numeric(20,2)::text,
			COALESCE(lv.cash_weight, 1)::numeric(7,6)::text,
			COALESCE(lv.equity_weight, 0)::numeric(7,6)::text,
			COALESCE(lv.bond_weight, 0)::numeric(7,6)::text,
			COALESCE(lv.gold_weight, 0)::numeric(7,6)::text,
			COALESCE(lv.max_asset_drift, 0)::numeric(7,6)::text,
			COALESCE(lv.annual_volatility, 0)::numeric(9,8)::text,
			COALESCE(lv.volatility_available, FALSE),
			COALESCE(lv.current_drawdown, 0)::numeric(9,8)::text,
			COALESCE(lv.cumulative_return, 0)::numeric(12,8)::text,
			COALESCE(ps.proposal_count, 0),
			COALESCE(ds.approved_count, 0),
			COALESCE(ds.rejected_count, 0),
			COALESCE(es.execution_count, 0),
			COALESCE(es.total_fees, 0)::numeric(20,2)::text
		FROM clients c
		JOIN portfolios p ON p.client_id = c.client_id
		LEFT JOIN latest_val lv ON lv.client_id = c.client_id
		LEFT JOIN prop_stats ps ON ps.client_id = c.client_id
		LEFT JOIN dec_stats ds ON ds.client_id = c.client_id
		LEFT JOIN exec_stats es ON es.client_id = c.client_id
		ORDER BY c.client_id ASC
	`, runID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to load client summaries")
		return
	}
	defer rows.Close()

	clients := make([]clientSummaryDTO, 0, 50)
	byClient := make(map[string]int, 50)
	byPortfolio := make(map[string]int, 50)
	for rows.Next() {
		var c clientSummaryDTO
		c.RestrictedAssets = []string{}
		c.TargetAllocations = map[string]string{}
		if err := rows.Scan(
			&c.ClientID, &c.PortfolioID, &c.Name, &c.Objective, &c.RiskProfile,
			&c.MaxEquityWeight, &c.MinCashWeight, &c.MaxSingleAssetWeight,
			&c.MaxDrawdownLimit, &c.MaxAnnualVolatility,
			&c.LatestTick, &c.AccountVersion, &c.CashBalance, &c.HoldingsValue, &c.NAV,
			&c.CashWeight, &c.EquityWeight, &c.BondWeight, &c.GoldWeight,
			&c.MaxAssetDrift, &c.AnnualVolatility, &c.VolatilityAvailable,
			&c.CurrentDrawdown, &c.CumulativeReturn,
			&c.ProposalCount, &c.ApprovedCount, &c.RejectedCount, &c.ExecutionCount, &c.TotalFeesINR,
		); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode client summaries")
			return
		}
		byClient[c.ClientID] = len(clients)
		byPortfolio[c.PortfolioID] = len(clients)
		clients = append(clients, c)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_rows_failed", "failed reading client summaries")
		return
	}

	rRows, err := pool.Query(ctx, `SELECT client_id, asset_id FROM client_restricted_assets ORDER BY client_id, asset_id`)
	if err == nil {
		defer rRows.Close()
		for rRows.Next() {
			var cid, aid string
			if err := rRows.Scan(&cid, &aid); err == nil {
				if idx, ok := byClient[cid]; ok {
					clients[idx].RestrictedAssets = append(clients[idx].RestrictedAssets, aid)
				}
			}
		}
	}

	tRows, err := pool.Query(ctx, `SELECT portfolio_id, asset_id, target_weight::text FROM target_allocations ORDER BY portfolio_id, asset_id`)
	if err == nil {
		defer tRows.Close()
		for tRows.Next() {
			var pid, aid, wgt string
			if err := tRows.Scan(&pid, &aid, &wgt); err == nil {
				if idx, ok := byPortfolio[pid]; ok {
					clients[idx].TargetAllocations[aid] = wgt
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":  runID,
		"clients": clients,
	})
}

type holdingDTO struct {
	AssetID       string `json:"asset_id"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	Quantity      string `json:"quantity"`
	LatestPrice   string `json:"latest_price"`
	MarketValue   string `json:"market_value"`
	CurrentWeight string `json:"current_weight"`
	TargetWeight  string `json:"target_weight"`
}

type valuationPointDTO struct {
	Tick                int    `json:"tick"`
	AccountVersion      int64  `json:"account_version"`
	CashBalance         string `json:"cash_balance"`
	HoldingsValue       string `json:"holdings_value"`
	NAV                 string `json:"nav"`
	CashWeight          string `json:"cash_weight"`
	EquityWeight        string `json:"equity_weight"`
	BondWeight          string `json:"bond_weight"`
	GoldWeight          string `json:"gold_weight"`
	MaxAssetDrift       string `json:"max_asset_drift"`
	AnnualVolatility    string `json:"annual_volatility"`
	VolatilityAvailable bool   `json:"volatility_available"`
	CurrentDrawdown     string `json:"current_drawdown"`
	CumulativeReturn    string `json:"cumulative_return"`
}

func (s *Server) handleGetRunClient(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	clientID := strings.TrimSpace(r.PathValue("clientId"))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var profile struct {
		ClientID             string `json:"client_id"`
		PortfolioID          string `json:"portfolio_id"`
		Name                 string `json:"name"`
		Objective            string `json:"objective"`
		RiskProfile          string `json:"risk_profile"`
		MaxEquityWeight      string `json:"max_equity_weight"`
		MinCashWeight        string `json:"min_cash_weight"`
		MaxSingleAssetWeight string `json:"max_single_asset_weight"`
		MaxDrawdownLimit     string `json:"max_drawdown_limit"`
		MaxAnnualVolatility  string `json:"max_annual_volatility"`
		CashBalance          string `json:"cash_balance"`
		AccountVersion       int64  `json:"account_version"`
	}
	err := pool.QueryRow(ctx, `
		SELECT c.client_id, p.portfolio_id, c.name, c.objective, c.risk_profile,
		       c.max_equity_weight::text, c.min_cash_weight::text, c.max_single_asset_weight::text,
		       c.max_drawdown_limit::text, c.max_annual_volatility::text,
		       p.cash_balance::text, p.account_version
		FROM clients c
		JOIN portfolios p ON p.client_id = c.client_id
		WHERE c.client_id = $1
	`, clientID).Scan(
		&profile.ClientID, &profile.PortfolioID, &profile.Name, &profile.Objective, &profile.RiskProfile,
		&profile.MaxEquityWeight, &profile.MinCashWeight, &profile.MaxSingleAssetWeight,
		&profile.MaxDrawdownLimit, &profile.MaxAnnualVolatility,
		&profile.CashBalance, &profile.AccountVersion,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, http.StatusNotFound, "client_not_found", fmt.Sprintf("client %s not found", clientID))
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to load client")
		return
	}

	restricted := make([]string, 0)
	if rRows, err := pool.Query(ctx, `SELECT asset_id FROM client_restricted_assets WHERE client_id = $1 ORDER BY asset_id`, clientID); err == nil {
		defer rRows.Close()
		for rRows.Next() {
			var aid string
			if rRows.Scan(&aid) == nil {
				restricted = append(restricted, aid)
			}
		}
	}

	vRows, err := pool.Query(ctx, `
		SELECT tick, account_version, cash_balance::text, holdings_value::text, nav::text,
		       cash_weight::text, equity_weight::text, bond_weight::text, gold_weight::text,
		       max_asset_drift::text, annual_volatility::text, volatility_available,
		       current_drawdown::text, cumulative_return::text
		FROM portfolio_valuations
		WHERE run_id = $1 AND client_id = $2
		ORDER BY tick ASC
	`, runID, clientID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to load portfolio valuations")
		return
	}
	defer vRows.Close()
	valuations := make([]valuationPointDTO, 0)
	for vRows.Next() {
		var vp valuationPointDTO
		if err := vRows.Scan(
			&vp.Tick, &vp.AccountVersion, &vp.CashBalance, &vp.HoldingsValue, &vp.NAV,
			&vp.CashWeight, &vp.EquityWeight, &vp.BondWeight, &vp.GoldWeight,
			&vp.MaxAssetDrift, &vp.AnnualVolatility, &vp.VolatilityAvailable,
			&vp.CurrentDrawdown, &vp.CumulativeReturn,
		); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode valuations")
			return
		}
		valuations = append(valuations, vp)
	}

	hRows, err := pool.Query(ctx, `
		WITH latest_px AS (
			SELECT DISTINCT ON (asset_id) asset_id, price
			FROM market_prices
			WHERE run_id = $1
			ORDER BY asset_id, tick DESC
		),
		latest_nav AS (
			SELECT nav
			FROM portfolio_valuations
			WHERE run_id = $1 AND client_id = $2
			ORDER BY tick DESC
			LIMIT 1
		)
		SELECT
			a.asset_id, a.name, a.category,
			COALESCE(pos.quantity, 0)::numeric(24,6)::text,
			COALESCE(lp.price, 1)::numeric(20,4)::text,
			CASE
				WHEN a.asset_id = 'CASH_INR' THEN p.cash_balance::numeric(20,2)::text
				ELSE (COALESCE(pos.quantity, 0) * COALESCE(lp.price, 0))::numeric(20,2)::text
			END AS market_value,
			CASE
				WHEN COALESCE((SELECT nav FROM latest_nav), p.cash_balance) <= 0 THEN '0.000000'
				WHEN a.asset_id = 'CASH_INR' THEN (p.cash_balance / COALESCE((SELECT nav FROM latest_nav), p.cash_balance))::numeric(7,6)::text
				ELSE ((COALESCE(pos.quantity, 0) * COALESCE(lp.price, 0)) / COALESCE((SELECT nav FROM latest_nav), p.cash_balance))::numeric(7,6)::text
			END AS current_weight,
			COALESCE(ta.target_weight, 0)::numeric(7,6)::text
		FROM assets a
		CROSS JOIN portfolios p
		LEFT JOIN positions pos ON pos.portfolio_id = p.portfolio_id AND pos.asset_id = a.asset_id
		LEFT JOIN target_allocations ta ON ta.portfolio_id = p.portfolio_id AND ta.asset_id = a.asset_id
		LEFT JOIN latest_px lp ON lp.asset_id = a.asset_id
		WHERE p.client_id = $2
		ORDER BY a.category, a.asset_id
	`, runID, clientID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to load holdings")
		return
	}
	defer hRows.Close()
	holdings := make([]holdingDTO, 0, 8)
	for hRows.Next() {
		var h holdingDTO
		if err := hRows.Scan(
			&h.AssetID, &h.Name, &h.Category, &h.Quantity, &h.LatestPrice,
			&h.MarketValue, &h.CurrentWeight, &h.TargetWeight,
		); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode holdings")
			return
		}
		holdings = append(holdings, h)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":            runID,
		"profile":           profile,
		"restricted_assets": restricted,
		"holdings":          holdings,
		"valuations":        valuations,
	})
}

type decisionDTO struct {
	DecisionID        string          `json:"decision_id"`
	ProposalID        string          `json:"proposal_id"`
	Tick              int             `json:"tick"`
	ClientID          string          `json:"client_id"`
	AssetID           string          `json:"asset_id"`
	Side              string          `json:"side"`
	Quantity          string          `json:"quantity"`
	ReferencePrice    string          `json:"reference_price"`
	Verdict           string          `json:"verdict"`
	ViolatedRules     json.RawMessage `json:"violated_rules"`
	RiskFlags         json.RawMessage `json:"risk_flags"`
	PostNAV           string          `json:"post_nav"`
	PostDrawdown      string          `json:"post_current_drawdown"`
	PostAnnualVol     string          `json:"post_annual_volatility"`
	IsRiskReducing    bool            `json:"is_risk_reducing"`
	PostTradeBreached bool            `json:"post_trade_breached"`
	Rationale         string          `json:"rationale"`
	AccountVersion    int64           `json:"account_version"`
	CreatedAt         time.Time       `json:"created_at"`
}

func (s *Server) handleListRunDecisions(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	verdict := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("verdict")))
	if verdict != "" && verdict != "APPROVED" && verdict != "REJECTED" {
		writeAPIError(w, http.StatusBadRequest, "invalid_verdict", "verdict must be APPROVED or REJECTED")
		return
	}
	limit, offset := parseLimitOffset(r, 50)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var total, approvedCount, rejectedCount int
	if err := pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE verdict = 'APPROVED'),
			COUNT(*) FILTER (WHERE verdict = 'REJECTED')
		FROM compliance_decisions
		WHERE run_id = $1
		  AND ($2 = '' OR client_id = $2)
		  AND ($3 = '' OR verdict = $3)
	`, runID, clientID, verdict).Scan(&total, &approvedCount, &rejectedCount); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to count compliance decisions")
		return
	}

	rows, err := pool.Query(ctx, `
		SELECT
			cd.decision_id, cd.proposal_id, cd.checked_at_tick, cd.client_id,
			tp.asset_id, tp.side, tp.quantity::text, tp.reference_price::text,
			cd.verdict, cd.violated_rules_json,
			COALESCE(ra.flags_json, '[]'::jsonb),
			COALESCE(ra.post_nav, 0)::numeric(20,2)::text,
			COALESCE(ra.post_current_drawdown, 0)::numeric(9,8)::text,
			COALESCE(ra.post_annual_volatility, 0)::numeric(9,8)::text,
			COALESCE(ra.is_risk_reducing, FALSE),
			COALESCE(ra.post_trade_breached, FALSE),
			tp.rationale, cd.account_version, cd.created_at
		FROM compliance_decisions cd
		JOIN trade_proposals tp ON tp.proposal_id = cd.proposal_id
		LEFT JOIN risk_assessments ra ON ra.proposal_id = cd.proposal_id
		WHERE cd.run_id = $1
		  AND ($2 = '' OR cd.client_id = $2)
		  AND ($3 = '' OR cd.verdict = $3)
		ORDER BY cd.checked_at_tick DESC, cd.client_id ASC, cd.decision_id ASC
		LIMIT $4 OFFSET $5
	`, runID, clientID, verdict, limit, offset)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to query compliance decisions")
		return
	}
	defer rows.Close()

	items := make([]decisionDTO, 0)
	for rows.Next() {
		var d decisionDTO
		if err := rows.Scan(
			&d.DecisionID, &d.ProposalID, &d.Tick, &d.ClientID,
			&d.AssetID, &d.Side, &d.Quantity, &d.ReferencePrice,
			&d.Verdict, &d.ViolatedRules, &d.RiskFlags,
			&d.PostNAV, &d.PostDrawdown, &d.PostAnnualVol,
			&d.IsRiskReducing, &d.PostTradeBreached,
			&d.Rationale, &d.AccountVersion, &d.CreatedAt,
		); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode compliance decisions")
			return
		}
		items = append(items, d)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":         runID,
		"total":          total,
		"approved_count": approvedCount,
		"rejected_count": rejectedCount,
		"limit":          limit,
		"offset":         offset,
		"items":          items,
	})
}

type executionDTO struct {
	ExecutionID          string    `json:"execution_id"`
	ProposalID           string    `json:"proposal_id"`
	ComplianceDecisionID string    `json:"compliance_decision_id"`
	Tick                 int       `json:"tick"`
	ClientID             string    `json:"client_id"`
	AssetID              string    `json:"asset_id"`
	Side                 string    `json:"side"`
	ExecutedQty          string    `json:"executed_qty"`
	ExecutedPrice        string    `json:"executed_price"`
	GrossNotional        string    `json:"gross_notional"`
	FeeCharged           string    `json:"fee_charged"`
	CashBefore           string    `json:"cash_before"`
	CashAfter            string    `json:"cash_after"`
	AccountVersionBefore int64     `json:"account_version_before"`
	AccountVersionAfter  int64     `json:"account_version_after"`
	Status               string    `json:"status"`
	ExecutedAt           time.Time `json:"executed_at"`
}

func (s *Server) handleListRunExecutions(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	limit, offset := parseLimitOffset(r, 50)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var total int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM executions WHERE run_id = $1 AND ($2 = '' OR client_id = $2)
	`, runID, clientID).Scan(&total); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to count executions")
		return
	}

	rows, err := pool.Query(ctx, `
		SELECT execution_id, proposal_id, compliance_decision_id, tick, client_id,
		       asset_id, side, executed_qty::text, executed_price::text,
		       gross_notional::text, fee_charged::text, cash_before::text, cash_after::text,
		       account_version_before, account_version_after, status, executed_at
		FROM executions
		WHERE run_id = $1 AND ($2 = '' OR client_id = $2)
		ORDER BY tick DESC, executed_at DESC, execution_id ASC
		LIMIT $3 OFFSET $4
	`, runID, clientID, limit, offset)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to query executions")
		return
	}
	defer rows.Close()

	items := make([]executionDTO, 0)
	for rows.Next() {
		var e executionDTO
		if err := rows.Scan(
			&e.ExecutionID, &e.ProposalID, &e.ComplianceDecisionID, &e.Tick, &e.ClientID,
			&e.AssetID, &e.Side, &e.ExecutedQty, &e.ExecutedPrice,
			&e.GrossNotional, &e.FeeCharged, &e.CashBefore, &e.CashAfter,
			&e.AccountVersionBefore, &e.AccountVersionAfter, &e.Status, &e.ExecutedAt,
		); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode executions")
			return
		}
		items = append(items, e)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": runID,
		"total":  total,
		"limit":  limit,
		"offset": offset,
		"items":  items,
	})
}

type auditEventDTO struct {
	EventSeq      int64           `json:"event_seq"`
	EventID       string          `json:"event_id"`
	Tick          int             `json:"tick"`
	ClientID      string          `json:"client_id"`
	Stage         string          `json:"stage"`
	ProposalID    string          `json:"proposal_id"`
	DecisionID    string          `json:"decision_id"`
	ExecutionID   string          `json:"execution_id"`
	Payload       json.RawMessage `json:"payload"`
	PrevEventHash string          `json:"prev_event_hash"`
	EventHash     string          `json:"event_hash"`
	CreatedAt     time.Time       `json:"created_at"`
}

func (s *Server) handleListRunAudit(w http.ResponseWriter, r *http.Request) {
	pool := s.requireDB(w)
	if pool == nil {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	stage := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("stage")))
	limit, offset := parseLimitOffset(r, 50)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rec, err := audit.NewRecorder(pool)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "audit_init_failed", "failed to initialize audit recorder")
		return
	}
	chainRep, chainErr := rec.VerifyChainIntegrity(ctx)
	compRep, compErr := rec.VerifyAuditCompleteness(ctx, runID)

	var total int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM audit_events
		WHERE run_id = $1
		  AND ($2 = '' OR client_id = $2)
		  AND ($3 = '' OR stage = $3)
	`, runID, clientID, stage).Scan(&total); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to count audit events")
		return
	}

	rows, err := pool.Query(ctx, `
		SELECT event_seq, event_id, tick, client_id, stage,
		       proposal_id, decision_id, execution_id, payload_json,
		       prev_event_hash, event_hash, created_at
		FROM audit_events
		WHERE run_id = $1
		  AND ($2 = '' OR client_id = $2)
		  AND ($3 = '' OR stage = $3)
		ORDER BY event_seq DESC
		LIMIT $4 OFFSET $5
	`, runID, clientID, stage, limit, offset)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "db_query_failed", "failed to query audit events")
		return
	}
	defer rows.Close()

	items := make([]auditEventDTO, 0)
	for rows.Next() {
		var a auditEventDTO
		if err := rows.Scan(
			&a.EventSeq, &a.EventID, &a.Tick, &a.ClientID, &a.Stage,
			&a.ProposalID, &a.DecisionID, &a.ExecutionID, &a.Payload,
			&a.PrevEventHash, &a.EventHash, &a.CreatedAt,
		); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "db_scan_failed", "failed to decode audit events")
			return
		}
		items = append(items, a)
	}

	chainErrStr := ""
	if chainErr != nil {
		chainErrStr = chainErr.Error()
	}
	compErrStr := ""
	if compErr != nil {
		compErrStr = compErr.Error()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": runID,
		"total":  total,
		"limit":  limit,
		"offset": offset,
		"chain_verification": map[string]any{
			"verified":     chainErr == nil && chainRep.Verified,
			"total_events": chainRep.TotalEvents,
			"head_seq":     chainRep.HeadSeq,
			"head_hash":    chainRep.HeadHash,
			"error":        chainErrStr,
		},
		"completeness": map[string]any{
			"complete":        compErr == nil && compRep.Complete,
			"missing_entries": compRep.MissingEntries,
			"error":           compErrStr,
		},
		"items": items,
	})
}
