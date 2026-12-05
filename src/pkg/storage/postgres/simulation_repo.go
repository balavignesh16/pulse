package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
)

var (
	// ErrSimulationRunNotFound indicates no simulation_runs row exists for run_id.
	ErrSimulationRunNotFound = errors.New("simulation run not found")

	// ErrSimulationConflict indicates an active run, duplicate run_id, or conflicting persisted state.
	ErrSimulationConflict = errors.New("simulation run conflict")
)

// LoadedClientState bundles a client's PostgreSQL-loaded identity, constraints, policy, and portfolio.
type LoadedClientState struct {
	Client       domain.Client
	PortfolioID  string
	Portfolio    domain.Portfolio
	ClientConfig portfolio.ClientPortfolioConfig
	Policy       compliance.Policy
}

// SimulationRunRecord maps to the simulation_runs table.
type SimulationRunRecord struct {
	RunID                    string
	ScenarioID               string
	Seed                     uint64
	RegimeProfile            string
	TotalTicks               int
	StartYear                int
	WorkerCount              int
	ComplianceKeyFingerprint string
	LastCompletedTick        int
	Status                   string
	SummaryJSON              json.RawMessage
	ErrorMessage             string
	StartedAt                time.Time
	CompletedAt              *time.Time
}

// PortfolioValuationRow captures one tick's persisted valuation and risk summary for a client.
type PortfolioValuationRow struct {
	RunID               string
	Tick                int
	ClientID            string
	PortfolioID         string
	AccountVersion      int64
	CashBalance         domain.Money
	HoldingsValue       domain.Money
	NAV                 domain.Money
	CashWeight          decimal.Decimal
	EquityWeight        decimal.Decimal
	BondWeight          decimal.Decimal
	GoldWeight          decimal.Decimal
	MaxAssetDrift       decimal.Decimal
	AnnualVolatility    decimal.Decimal
	VolatilityAvailable bool
	CurrentDrawdown     decimal.Decimal
	CumulativeReturn    decimal.Decimal
}

// INV06OutcomeReport summarizes end-of-run INV-06 decision/execution parity from PostgreSQL.
type INV06OutcomeReport struct {
	ProposalCount         int
	ApprovedDecisionCount int
	RejectedDecisionCount int
	ExecutionCount        int
	OrphanedApprovedCount int
	RejectedWithExecCount int
	ProposalsMissingDec   int
	RejectedMissingRules  int
	Satisfied             bool
}

// SimulationRepository provides transactional PostgreSQL access for TASK-010 simulation runs,
// client/policy loading, run-scoped market prices, valuations, and TX-A decision/audit persistence.
type SimulationRepository struct {
	pool *pgxpool.Pool
}

// NewSimulationRepository constructs a SimulationRepository backed by pool.
func NewSimulationRepository(pool *pgxpool.Pool) (*SimulationRepository, error) {
	if pool == nil {
		return nil, errors.New("postgres pool must not be nil")
	}
	return &SimulationRepository{pool: pool}, nil
}

func (r *SimulationRepository) ensureReady(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context must not be nil")
	}
	if r == nil || r.pool == nil {
		return errors.New("simulation repository is not initialized")
	}
	return nil
}

// LoadSimulationClients reads all clients, restrictions, portfolios, positions, and target
// allocations from PostgreSQL in deterministic client_id order.
func (r *SimulationRepository) LoadSimulationClients(ctx context.Context) ([]LoadedClientState, error) {
	if err := r.ensureReady(ctx); err != nil {
		return nil, err
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin load clients tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	restrictions, err := loadAllRestrictions(ctx, tx)
	if err != nil {
		return nil, err
	}
	positionsByPort, err := loadAllPositions(ctx, tx)
	if err != nil {
		return nil, err
	}
	targetsByPort, err := loadAllTargets(ctx, tx)
	if err != nil {
		return nil, err
	}

	const q = `
		SELECT c.client_id, c.name, c.objective, c.risk_profile, c.base_currency, c.horizon_ticks,
		       c.max_equity_weight::text, c.min_cash_weight::text, c.max_single_asset_weight::text,
		       c.max_drawdown_limit::text, c.max_annual_volatility::text,
		       p.portfolio_id, p.cash_balance::text, p.account_version
		FROM clients c
		JOIN portfolios p ON p.client_id = c.client_id
		ORDER BY c.client_id ASC`
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("query simulation clients: %w", err)
	}
	defer rows.Close()

	rebalPol := portfolio.DefaultRebalancePolicy()
	out := make([]LoadedClientState, 0, 50)

	for rows.Next() {
		var (
			cid, name, objStr, rpStr, curStr string
			horizon                          int
			maxEqStr, minCashStr, maxSingStr string
			maxDDStr, maxVolStr              string
			portID, cashStr                  string
			accVer                           int64
		)
		if err := rows.Scan(
			&cid, &name, &objStr, &rpStr, &curStr, &horizon,
			&maxEqStr, &minCashStr, &maxSingStr, &maxDDStr, &maxVolStr,
			&portID, &cashStr, &accVer,
		); err != nil {
			return nil, fmt.Errorf("scan simulation client: %w", err)
		}

		maxEq, err := parseRoundedDecimal(maxEqStr, domain.RoundWeight)
		if err != nil {
			return nil, err
		}
		minCash, err := parseRoundedDecimal(minCashStr, domain.RoundWeight)
		if err != nil {
			return nil, err
		}
		maxSing, err := parseRoundedDecimal(maxSingStr, domain.RoundWeight)
		if err != nil {
			return nil, err
		}
		maxDD, err := parseRoundedDecimal(maxDDStr, domain.RoundMetric)
		if err != nil {
			return nil, err
		}
		maxVol, err := parseRoundedDecimal(maxVolStr, domain.RoundMetric)
		if err != nil {
			return nil, err
		}
		cashMoney, err := parseMoney(cashStr, curStr, domain.RoundMoney)
		if err != nil {
			return nil, err
		}

		client := domain.Client{
			ID:           cid,
			Name:         name,
			Objective:    domain.InvestmentObjective(objStr),
			RiskProfile:  domain.RiskProfile(rpStr),
			BaseCurrency: domain.Currency(curStr),
			HorizonTicks: horizon,
		}
		if err := client.Validate(); err != nil {
			return nil, fmt.Errorf("client %s invalid: %w", cid, err)
		}

		posMap := positionsByPort[portID]
		if posMap == nil {
			posMap = make(map[domain.AssetID]domain.Position)
		}
		port := domain.Portfolio{
			ClientID:       cid,
			BaseCurrency:   client.BaseCurrency,
			Cash:           cashMoney,
			Positions:      posMap,
			AccountVersion: accVer,
		}
		if err := port.Validate(); err != nil {
			return nil, fmt.Errorf("portfolio %s invalid: %w", portID, err)
		}

		targets := targetsByPort[portID]
		if err := targets.Validate(); err != nil {
			return nil, fmt.Errorf("targets %s invalid: %w", portID, err)
		}

		restr := restrictions[cid]
		if restr == nil {
			restr = make(map[domain.AssetID]string)
		}
		cfg := portfolio.ClientPortfolioConfig{
			Client:      client,
			PortfolioID: portID,
			Constraints: portfolio.NewClientConstraints(
				maxEq, minCash, maxSing, maxDD, maxVol, restr,
			),
			TargetAllocations: targets,
			RebalancePolicy:   rebalPol,
		}
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("client config %s invalid: %w", cid, err)
		}

		pol := compliance.NewPolicy(
			"POL-"+cid, 1, client,
			maxEq, minCash, maxSing, maxDD, maxVol,
			rebalPol.FeeSchedule, restr,
		)
		if err := pol.Validate(); err != nil {
			return nil, fmt.Errorf("policy %s invalid: %w", cid, err)
		}

		out = append(out, LoadedClientState{
			Client:       client,
			PortfolioID:  portID,
			Portfolio:    port,
			ClientConfig: cfg,
			Policy:       pol,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit load clients tx: %w", err)
	}
	return out, nil
}

// LoadClientPortfolio reads the authoritative committed portfolio & positions for clientID.
func (r *SimulationRepository) LoadClientPortfolio(ctx context.Context, clientID string) (string, domain.Portfolio, error) {
	if err := r.ensureReady(ctx); err != nil {
		return "", domain.Portfolio{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return "", domain.Portfolio{}, err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	var portID, curStr, cashStr string
	var accVer int64
	err = tx.QueryRow(ctx,
		`SELECT portfolio_id, base_currency, cash_balance::text, account_version FROM portfolios WHERE client_id = $1`,
		clientID,
	).Scan(&portID, &curStr, &cashStr, &accVer)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.Portfolio{}, ErrPortfolioNotFound
	}
	if err != nil {
		return "", domain.Portfolio{}, fmt.Errorf("load portfolio %s: %w", clientID, err)
	}
	cashMoney, err := parseMoney(cashStr, curStr, domain.RoundMoney)
	if err != nil {
		return "", domain.Portfolio{}, err
	}

	posRows, err := tx.Query(ctx, `SELECT asset_id, quantity::text FROM positions WHERE portfolio_id = $1`, portID)
	if err != nil {
		return "", domain.Portfolio{}, err
	}
	defer posRows.Close()
	positions := make(map[domain.AssetID]domain.Position)
	for posRows.Next() {
		var aidStr, qtyStr string
		if err := posRows.Scan(&aidStr, &qtyStr); err != nil {
			return "", domain.Portfolio{}, err
		}
		qty, err := parseRoundedDecimal(qtyStr, domain.RoundQuantity)
		if err != nil {
			return "", domain.Portfolio{}, err
		}
		if !qty.IsZero() {
			aid := domain.AssetID(aidStr)
			positions[aid] = domain.Position{AssetID: aid, Quantity: qty}
		}
	}
	if err := posRows.Err(); err != nil {
		return "", domain.Portfolio{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", domain.Portfolio{}, err
	}

	return portID, domain.Portfolio{
		ClientID:       clientID,
		BaseCurrency:   domain.Currency(curStr),
		Cash:           cashMoney,
		Positions:      positions,
		AccountVersion: accVer,
	}, nil
}

// HasActiveRun reports whether any simulation_runs record is currently in RUNNING status.
func (r *SimulationRepository) HasActiveRun(ctx context.Context) (bool, error) {
	if err := r.ensureReady(ctx); err != nil {
		return false, err
	}
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM simulation_runs WHERE status = 'RUNNING')`).Scan(&exists)
	return exists, err
}

// HasDirtyPortfolioState reports whether any portfolio already has account_version > 0 or held positions.
func (r *SimulationRepository) HasDirtyPortfolioState(ctx context.Context) (bool, error) {
	if err := r.ensureReady(ctx); err != nil {
		return false, err
	}
	var dirty bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM portfolios WHERE account_version > 0)
		    OR EXISTS (SELECT 1 FROM positions WHERE quantity > 0)`).Scan(&dirty)
	return dirty, err
}

// CreateSimulationRun inserts a new RUNNING simulation_runs row.
func (r *SimulationRepository) CreateSimulationRun(ctx context.Context, run SimulationRunRecord) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO simulation_runs (
			run_id, scenario_id, seed, regime_profile, total_ticks,
			start_year, worker_count, compliance_key_fingerprint, last_completed_tick, status, summary_json
		)
		VALUES ($1, $2, $3::numeric, $4, $5, $6, $7, $8, -1, 'RUNNING', COALESCE(NULLIF($9, '')::jsonb, '{}'::jsonb))`,
		run.RunID,
		run.ScenarioID,
		fmt.Sprintf("%d", run.Seed),
		run.RegimeProfile,
		run.TotalTicks,
		run.StartYear,
		run.WorkerCount,
		run.ComplianceKeyFingerprint,
		string(run.SummaryJSON),
	)
	if err != nil {
		return fmt.Errorf("%w: create simulation run %s: %v", ErrSimulationConflict, run.RunID, err)
	}
	return nil
}

// GetSimulationRun fetches a persisted simulation_runs record by run_id.
func (r *SimulationRepository) GetSimulationRun(ctx context.Context, runID string) (SimulationRunRecord, error) {
	if err := r.ensureReady(ctx); err != nil {
		return SimulationRunRecord{}, err
	}
	var (
		rec     SimulationRunRecord
		seedStr string
		sumStr  string
	)
	err := r.pool.QueryRow(ctx, `
		SELECT run_id, scenario_id, seed::text, regime_profile, total_ticks,
		       start_year, worker_count, compliance_key_fingerprint, last_completed_tick,
		       status, summary_json::text, error_message, started_at, completed_at
		FROM simulation_runs
		WHERE run_id = $1`,
		runID,
	).Scan(
		&rec.RunID, &rec.ScenarioID, &seedStr, &rec.RegimeProfile, &rec.TotalTicks,
		&rec.StartYear, &rec.WorkerCount, &rec.ComplianceKeyFingerprint, &rec.LastCompletedTick,
		&rec.Status, &sumStr, &rec.ErrorMessage, &rec.StartedAt, &rec.CompletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SimulationRunRecord{}, ErrSimulationRunNotFound
	}
	if err != nil {
		return SimulationRunRecord{}, fmt.Errorf("get simulation run %s: %w", runID, err)
	}
	seedDec, err := decimal.NewFromString(strings.TrimSpace(seedStr))
	if err != nil || !seedDec.IsInteger() || seedDec.IsNegative() {
		return SimulationRunRecord{}, fmt.Errorf("invalid persisted seed %q", seedStr)
	}
	var seedU64 uint64
	if _, err := fmt.Sscanf(seedDec.String(), "%d", &seedU64); err != nil {
		return SimulationRunRecord{}, fmt.Errorf("parse uint64 seed %q: %w", seedStr, err)
	}
	rec.Seed = seedU64
	rec.SummaryJSON = json.RawMessage(sumStr)
	return rec, nil
}

// ReopenSimulationRun marks an aborted/failed run as RUNNING again for resume.
func (r *SimulationRepository) ReopenSimulationRun(ctx context.Context, runID string, workerCount int) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE simulation_runs
		SET status = 'RUNNING',
		    worker_count = $2,
		    error_message = '',
		    completed_at = NULL
		WHERE run_id = $1 AND status IN ('ABORTED', 'FAILED', 'RUNNING')`,
		runID, workerCount,
	)
	if err != nil {
		return fmt.Errorf("reopen simulation run %s: %w", runID, err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: run %s cannot be reopened", ErrSimulationConflict, runID)
	}
	return nil
}

// UpdateRunProgressTick advances last_completed_tick monotonically after a tick barrier commits.
func (r *SimulationRepository) UpdateRunProgressTick(ctx context.Context, runID string, lastTick int) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE simulation_runs
		SET last_completed_tick = GREATEST(last_completed_tick, $2)
		WHERE run_id = $1`,
		runID, lastTick,
	)
	return err
}

// FinishSimulationRun sets terminal status ('COMPLETED', 'FAILED', or 'ABORTED'), summary, and timestamp.
// When summaryJSON is empty, any existing summary_json (such as Tick-0 initial_portfolios for resume) is preserved.
func (r *SimulationRepository) FinishSimulationRun(ctx context.Context, runID, status, errMsg string, summaryJSON []byte) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	summaryArg := string(summaryJSON)
	_, err := r.pool.Exec(ctx, `
		UPDATE simulation_runs
		SET status = $2,
		    error_message = $3,
		    summary_json = CASE WHEN $4 = '' THEN summary_json ELSE $4::jsonb END,
		    completed_at = NOW()
		WHERE run_id = $1`,
		runID, status, errMsg, summaryArg,
	)
	return err
}

// InsertRunMarketPrices persists all 8 instrument prices for (runID, tick) idempotently in one TX
// and verifies exact price parity if already persisted (for safe deterministic resume).
func (r *SimulationRepository) InsertRunMarketPrices(ctx context.Context, runID string, snap market.MarketSnapshot) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(runID) == "" {
		return errors.New("run_id must not be empty for run-scoped market prices")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	prices := snap.PricesMap()
	regime := string(snap.Regime())
	if regime == "" {
		regime = string(market.RegimeNormal)
	}

	batch := &pgx.Batch{}
	for _, asset := range domain.DefaultUniverse() {
		mp, ok := prices[asset.ID]
		if !ok {
			return fmt.Errorf("snapshot tick %d missing price for %s", snap.Tick(), asset.ID)
		}
		formatted, err := prepareMarketPriceWrite(mp)
		if err != nil {
			return err
		}
		batch.Queue(`
			INSERT INTO market_prices (run_id, asset_id, tick, currency, price, regime)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (run_id, asset_id, tick) DO NOTHING`,
			runID, string(mp.AssetID), mp.Tick, string(mp.Price.Currency), formatted, regime,
		)
	}
	br := tx.SendBatch(ctx, batch)
	for range domain.DefaultUniverse() {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return fmt.Errorf("insert run market prices tick %d: %w", snap.Tick(), err)
		}
	}
	if err := br.Close(); err != nil {
		return err
	}

	// Verify existing rows match snap prices in case of resume replay.
	existingRows, err := tx.Query(ctx,
		`SELECT asset_id, price::text FROM market_prices WHERE run_id = $1 AND tick = $2`,
		runID, snap.Tick(),
	)
	if err != nil {
		return err
	}
	defer existingRows.Close()
	count := 0
	for existingRows.Next() {
		var aidStr, pxStr string
		if err := existingRows.Scan(&aidStr, &pxStr); err != nil {
			return err
		}
		dbPx, err := parseRoundedDecimal(pxStr, domain.RoundPrice)
		if err != nil {
			return err
		}
		if !dbPx.Equal(domain.RoundPrice(prices[domain.AssetID(aidStr)].Price.Amount)) {
			return fmt.Errorf("%w: persisted market_prices mismatch for %s@%d", ErrSimulationConflict, aidStr, snap.Tick())
		}
		count++
	}
	if err := existingRows.Err(); err != nil {
		return err
	}
	if count != len(domain.DefaultUniverse()) {
		return fmt.Errorf("expected %d market prices at tick %d, found %d", len(domain.DefaultUniverse()), snap.Tick(), count)
	}

	return tx.Commit(ctx)
}

// GetRunMarketPricesAtTick loads run-scoped market prices for (runID, tick).
func (r *SimulationRepository) GetRunMarketPricesAtTick(ctx context.Context, runID string, tick int) (map[domain.AssetID]domain.MarketPrice, string, error) {
	if err := r.ensureReady(ctx); err != nil {
		return nil, "", err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT asset_id, tick, currency, price::text, regime
		FROM market_prices
		WHERE run_id = $1 AND tick = $2`,
		runID, tick,
	)
	if err != nil {
		return nil, "", fmt.Errorf("query run market prices %s@%d: %w", runID, tick, err)
	}
	defer rows.Close()

	out := make(map[domain.AssetID]domain.MarketPrice)
	var regime string
	for rows.Next() {
		var aidStr, curStr, pxStr, rowRegime string
		var rowTick int
		if err := rows.Scan(&aidStr, &rowTick, &curStr, &pxStr, &rowRegime); err != nil {
			return nil, "", err
		}
		m, err := parseMoney(pxStr, curStr, domain.RoundPrice)
		if err != nil {
			return nil, "", err
		}
		id := domain.AssetID(aidStr)
		out[id] = domain.MarketPrice{AssetID: id, Tick: rowTick, Price: m}
		regime = rowRegime
	}
	return out, regime, rows.Err()
}

// InsertPortfolioValuations flushes a tick's client valuation snapshots in a single batched TX.
func (r *SimulationRepository) InsertPortfolioValuations(ctx context.Context, rows []PortfolioValuationRow) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	batch := &pgx.Batch{}
	for _, v := range rows {
		batch.Queue(`
			INSERT INTO portfolio_valuations (
				run_id, tick, client_id, portfolio_id, account_version,
				cash_balance, holdings_value, nav,
				cash_weight, equity_weight, bond_weight, gold_weight,
				max_asset_drift, annual_volatility, volatility_available,
				current_drawdown, cumulative_return
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			ON CONFLICT (run_id, tick, client_id) DO NOTHING`,
			v.RunID, v.Tick, v.ClientID, v.PortfolioID, v.AccountVersion,
			formatMoneyHalfEven(v.CashBalance.Amount),
			formatMoneyHalfEven(v.HoldingsValue.Amount),
			formatMoneyHalfEven(v.NAV.Amount),
			formatWeightHalfEven(v.CashWeight),
			formatWeightHalfEven(v.EquityWeight),
			formatWeightHalfEven(v.BondWeight),
			formatWeightHalfEven(v.GoldWeight),
			formatWeightHalfEven(v.MaxAssetDrift),
			formatMetricHalfEven(v.AnnualVolatility),
			v.VolatilityAvailable,
			formatMetricHalfEven(v.CurrentDrawdown),
			formatMetricHalfEven(v.CumulativeReturn),
		)
	}
	br := tx.SendBatch(ctx, batch)
	for range rows {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return fmt.Errorf("insert portfolio valuations: %w", err)
		}
	}
	if err := br.Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// LoadPriorValuations loads historical NAVs for ticks < targetTick and reports which clients
// already committed a portfolio_valuations row at targetTick (for partial-tick resume).
func (r *SimulationRepository) LoadPriorValuations(ctx context.Context, runID string, targetTick int) (map[string][]domain.Money, map[string]bool, error) {
	if err := r.ensureReady(ctx); err != nil {
		return nil, nil, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT tick, client_id, nav::text
		FROM portfolio_valuations
		WHERE run_id = $1 AND tick <= $2
		ORDER BY client_id ASC, tick ASC`,
		runID, targetTick,
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	prior := make(map[string][]domain.Money)
	completedAtTarget := make(map[string]bool)
	for rows.Next() {
		var tick int
		var cid, navStr string
		if err := rows.Scan(&tick, &cid, &navStr); err != nil {
			return nil, nil, err
		}
		m, err := parseMoney(navStr, string(domain.CurrencyINR), domain.RoundMoney)
		if err != nil {
			return nil, nil, err
		}
		if tick < targetTick {
			prior[cid] = append(prior[cid], m)
		} else if tick == targetTick {
			completedAtTarget[cid] = true
		}
	}
	return prior, completedAtTarget, rows.Err()
}

// SumExecutedGrossNotionalAtTick returns the cumulative settled gross notional for (clientID, tick).
func (r *SimulationRepository) SumExecutedGrossNotionalAtTick(ctx context.Context, clientID string, tick int) (domain.Money, error) {
	if err := r.ensureReady(ctx); err != nil {
		return domain.Money{}, err
	}
	var sumStr string
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(gross_notional), 0)::text
		FROM executions
		WHERE client_id = $1 AND tick = $2`,
		clientID, tick,
	).Scan(&sumStr)
	if err != nil {
		return domain.Money{}, fmt.Errorf("sum tick gross notional %s@%d: %w", clientID, tick, err)
	}
	return parseMoney(sumStr, string(domain.CurrencyINR), domain.RoundMoney)
}

// PersistEvaluatedBatch executes TX-A: atomically persists all proposals, risk assessments,
// and compliance decisions (both APPROVED and REJECTED with ViolatedRules) along with their
// immutable PROPOSAL, RISK_ASSESSMENT, and COMPLIANCE_DECISION audit events.
//
// Idempotent across retries: pre-existing matching rows do not duplicate audit events.
func (r *SimulationRepository) PersistEvaluatedBatch(
	ctx context.Context,
	runID string,
	proposals []domain.TradeProposal,
	assessmentIDs []string,
	assessments []risk.RiskAssessment,
	decisions []compliance.ComplianceDecision,
	rec *audit.Recorder,
) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	if rec == nil {
		return errors.New("audit recorder must not be nil")
	}
	if len(proposals) == 0 {
		return nil
	}
	if len(proposals) != len(assessmentIDs) || len(proposals) != len(assessments) || len(proposals) != len(decisions) {
		return errors.New("proposals, assessmentIDs, assessments, and decisions lengths must match")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin TX-A persist evaluated batch: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	auditInputs := make([]audit.AuditInput, 0, len(proposals)*3)
	for i := range proposals {
		p := proposals[i]
		aid := assessmentIDs[i]
		ra := assessments[i]
		dec := decisions[i]

		insertedProp, err := insertProposalIdempotentTx(ctx, tx, runID, p)
		if err != nil {
			return err
		}
		if insertedProp {
			auditInputs = append(auditInputs, audit.AuditInput{
				RunID:      runID,
				Tick:       p.Tick,
				ClientID:   p.ClientID,
				Stage:      audit.StageProposal,
				ProposalID: p.ProposalID,
				Payload:    audit.NewProposalAuditPayload(p),
			})
		}

		insertedRisk, err := insertRiskAssessmentIdempotentTx(ctx, tx, runID, aid, ra)
		if err != nil {
			return err
		}
		if insertedRisk {
			auditInputs = append(auditInputs, audit.AuditInput{
				RunID:      runID,
				Tick:       ra.Tick,
				ClientID:   ra.ClientID,
				Stage:      audit.StageRiskAssessment,
				ProposalID: ra.ProposalID,
				Payload:    audit.NewRiskAssessmentAuditPayload(aid, ra),
			})
		}

		insertedDec, err := insertComplianceDecisionIdempotentTx(ctx, tx, runID, dec)
		if err != nil {
			return err
		}
		if insertedDec {
			auditInputs = append(auditInputs, audit.AuditInput{
				RunID:      runID,
				Tick:       dec.CheckedAtTick,
				ClientID:   dec.ClientID,
				Stage:      audit.StageComplianceDecision,
				ProposalID: dec.ProposalID,
				DecisionID: dec.DecisionID,
				Payload:    audit.NewComplianceDecisionAuditPayload(dec),
			})
		}
	}

	if len(auditInputs) > 0 {
		if _, err := rec.RecordBatchInTx(ctx, tx, auditInputs); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// FlushTickBarrier persists all client valuations for tick and advances last_completed_tick
// in a single atomic PostgreSQL transaction.
func (r *SimulationRepository) FlushTickBarrier(ctx context.Context, runID string, tick int, rows []PortfolioValuationRow) error {
	if err := r.ensureReady(ctx); err != nil {
		return err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	if len(rows) > 0 {
		batch := &pgx.Batch{}
		for _, v := range rows {
			batch.Queue(`
				INSERT INTO portfolio_valuations (
					run_id, tick, client_id, portfolio_id, account_version,
					cash_balance, holdings_value, nav,
					cash_weight, equity_weight, bond_weight, gold_weight,
					max_asset_drift, annual_volatility, volatility_available,
					current_drawdown, cumulative_return
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
				ON CONFLICT (run_id, tick, client_id) DO NOTHING`,
				v.RunID, v.Tick, v.ClientID, v.PortfolioID, v.AccountVersion,
				formatMoneyHalfEven(v.CashBalance.Amount),
				formatMoneyHalfEven(v.HoldingsValue.Amount),
				formatMoneyHalfEven(v.NAV.Amount),
				formatWeightHalfEven(v.CashWeight),
				formatWeightHalfEven(v.EquityWeight),
				formatWeightHalfEven(v.BondWeight),
				formatWeightHalfEven(v.GoldWeight),
				formatWeightHalfEven(v.MaxAssetDrift),
				formatMetricHalfEven(v.AnnualVolatility),
				v.VolatilityAvailable,
				formatMetricHalfEven(v.CurrentDrawdown),
				formatMetricHalfEven(v.CumulativeReturn),
			)
		}
		br := tx.SendBatch(ctx, batch)
		for range rows {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return fmt.Errorf("flush tick valuations %s@%d: %w", runID, tick, err)
			}
		}
		if err := br.Close(); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE simulation_runs
		SET last_completed_tick = GREATEST(last_completed_tick, $2)
		WHERE run_id = $1`,
		runID, tick,
	); err != nil {
		return fmt.Errorf("update run progress tick %d: %w", tick, err)
	}

	return tx.Commit(ctx)
}

// CheckRunINV06Parity verifies end-of-run INV-06 SQL outcome completeness for runID.
func (r *SimulationRepository) CheckRunINV06Parity(ctx context.Context, runID string) (INV06OutcomeReport, error) {
	if err := r.ensureReady(ctx); err != nil {
		return INV06OutcomeReport{}, err
	}
	var rep INV06OutcomeReport
	err := r.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM trade_proposals WHERE run_id = $1),
			(SELECT COUNT(*) FROM compliance_decisions WHERE run_id = $1 AND verdict = 'APPROVED'),
			(SELECT COUNT(*) FROM compliance_decisions WHERE run_id = $1 AND verdict = 'REJECTED'),
			(SELECT COUNT(*) FROM executions WHERE run_id = $1),
			(SELECT COUNT(*) FROM compliance_decisions cd
			 WHERE cd.run_id = $1 AND cd.verdict = 'APPROVED'
			   AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.compliance_decision_id = cd.decision_id)
			   AND NOT EXISTS (
			       SELECT 1 FROM audit_events ae
			       WHERE ae.decision_id = cd.decision_id
			         AND ae.stage = 'EXECUTION_FAILURE'
			         AND (ae.payload_json->>'outcome_status') IS DISTINCT FROM 'INDETERMINATE'
			   )),
			(SELECT COUNT(*) FROM compliance_decisions cd
			 JOIN executions e ON e.compliance_decision_id = cd.decision_id
			 WHERE cd.run_id = $1 AND cd.verdict = 'REJECTED'),
			(SELECT COUNT(*) FROM trade_proposals tp
			 WHERE tp.run_id = $1
			   AND NOT EXISTS (SELECT 1 FROM compliance_decisions cd WHERE cd.proposal_id = tp.proposal_id)),
			(SELECT COUNT(*) FROM compliance_decisions cd
			 WHERE cd.run_id = $1 AND cd.verdict = 'REJECTED' AND jsonb_array_length(cd.violated_rules_json) = 0)`,
		runID,
	).Scan(
		&rep.ProposalCount,
		&rep.ApprovedDecisionCount,
		&rep.RejectedDecisionCount,
		&rep.ExecutionCount,
		&rep.OrphanedApprovedCount,
		&rep.RejectedWithExecCount,
		&rep.ProposalsMissingDec,
		&rep.RejectedMissingRules,
	)
	if err != nil {
		return INV06OutcomeReport{}, fmt.Errorf("check INV-06 parity for %s: %w", runID, err)
	}
	rep.Satisfied = rep.OrphanedApprovedCount == 0 &&
		rep.RejectedWithExecCount == 0 &&
		rep.ProposalsMissingDec == 0 &&
		rep.RejectedMissingRules == 0
	return rep, nil
}

func insertProposalIdempotentTx(ctx context.Context, tx pgx.Tx, runID string, p domain.TradeProposal) (bool, error) {
	var insertedID string
	err := tx.QueryRow(ctx, `
		INSERT INTO trade_proposals (
			proposal_id, idempotency_key, run_id, client_id, tick,
			asset_id, side, quantity, currency, reference_price, rationale
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT DO NOTHING
		RETURNING proposal_id`,
		p.ProposalID, p.IdempotencyKey, runID, p.ClientID, p.Tick,
		string(p.AssetID), string(p.Side),
		formatQuantityHalfEven(p.Quantity),
		string(p.ReferencePrice.Currency),
		domain.RoundPrice(p.ReferencePrice.Amount).StringFixed(domain.ScalePrice),
		p.Rationale,
	).Scan(&insertedID)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("TX-A insert proposal %s: %w", p.ProposalID, err)
	}
	var exID, exKey, exCli, exAst, exSide string
	var exTick int
	if err := tx.QueryRow(ctx,
		`SELECT proposal_id, idempotency_key, client_id, tick, asset_id, side FROM trade_proposals WHERE proposal_id = $1 OR idempotency_key = $2 LIMIT 1`,
		p.ProposalID, p.IdempotencyKey,
	).Scan(&exID, &exKey, &exCli, &exTick, &exAst, &exSide); err != nil {
		return false, fmt.Errorf("TX-A verify proposal %s: %w", p.ProposalID, err)
	}
	if exID != p.ProposalID || exKey != p.IdempotencyKey || exCli != p.ClientID || exTick != p.Tick || exAst != string(p.AssetID) || exSide != string(p.Side) {
		return false, fmt.Errorf("%w: trade_proposals conflict on %s", ErrSimulationConflict, p.ProposalID)
	}
	return false, nil
}

func insertRiskAssessmentIdempotentTx(ctx context.Context, tx pgx.Tx, runID, aid string, ra risk.RiskAssessment) (bool, error) {
	flagsRaw, err := json.Marshal(ra.PostTradeFlags)
	if err != nil {
		return false, err
	}
	var insertedID string
	err = tx.QueryRow(ctx, `
		INSERT INTO risk_assessments (
			assessment_id, proposal_id, run_id, client_id, tick, account_version,
			pre_nav, post_nav, pre_cash_weight, post_cash_weight,
			post_max_single_asset_weight, post_equity_weight,
			post_current_drawdown, post_annual_volatility,
			volatility_available, is_risk_reducing, post_trade_breached, flags_json
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18::jsonb)
		ON CONFLICT (assessment_id) DO NOTHING
		RETURNING assessment_id`,
		aid, ra.ProposalID, runID, ra.ClientID, ra.Tick, ra.AccountVersion,
		formatMoneyHalfEven(ra.PreTrade.Exposure.NAV.Amount),
		formatMoneyHalfEven(ra.PostTrade.Exposure.NAV.Amount),
		formatWeightHalfEven(ra.PreTrade.Exposure.CashWeight),
		formatWeightHalfEven(ra.PostTrade.Exposure.CashWeight),
		formatWeightHalfEven(ra.PostTrade.Exposure.MaxSingleAssetWeight),
		formatWeightHalfEven(ra.PostTrade.Exposure.EquityWeight),
		formatMetricHalfEven(ra.PostTrade.CurrentDrawdown),
		formatMetricHalfEven(ra.PostTrade.Volatility.AnnualizedVolatility),
		ra.PostTrade.VolatilityAvailable,
		ra.IsRiskReducing,
		ra.PostTradeBreached,
		string(flagsRaw),
	).Scan(&insertedID)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return false, fmt.Errorf("TX-A insert risk assessment %s: %w", aid, err)
}

func insertComplianceDecisionIdempotentTx(ctx context.Context, tx pgx.Tx, runID string, d compliance.ComplianceDecision) (bool, error) {
	violated := make([]audit.ComplianceViolationPayload, 0, len(d.ViolatedRules))
	for _, v := range d.ViolatedRules {
		violated = append(violated, audit.ComplianceViolationPayload{
			RuleCode: string(v.RuleCode),
			AssetID:  string(v.AssetID),
			Limit:    v.Limit,
			Actual:   v.Actual,
			Message:  v.Message,
		})
	}
	violatedJSON, err := json.Marshal(violated)
	if err != nil {
		return false, err
	}
	sig := ""
	if d.ApprovalToken != nil {
		sig = d.ApprovalToken.Signature
	}

	var insertedID string
	err = tx.QueryRow(ctx, `
		INSERT INTO compliance_decisions (
			decision_id, proposal_id, idempotency_key, run_id, client_id,
			policy_id, policy_version, account_version, checked_at_tick,
			verdict, client_state_hash, policy_hash, violated_rules_json, token_signature
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb, $14)
		ON CONFLICT (decision_id) DO NOTHING
		RETURNING decision_id`,
		d.DecisionID, d.ProposalID, d.IdempotencyKey, runID, d.ClientID,
		d.PolicyID, d.PolicyVersion, d.AccountVersion, d.CheckedAtTick,
		string(d.Verdict), d.ClientStateHash, d.PolicyHash, string(violatedJSON), sig,
	).Scan(&insertedID)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("TX-A insert compliance decision %s: %w", d.DecisionID, err)
	}

	var exProp, exCli, exVerdict, exSig string
	if err := tx.QueryRow(ctx,
		`SELECT proposal_id, client_id, verdict, token_signature FROM compliance_decisions WHERE decision_id = $1`,
		d.DecisionID,
	).Scan(&exProp, &exCli, &exVerdict, &exSig); err != nil {
		return false, fmt.Errorf("TX-A verify compliance decision %s: %w", d.DecisionID, err)
	}
	if exProp != d.ProposalID || exCli != d.ClientID || exVerdict != string(d.Verdict) || exSig != sig {
		return false, fmt.Errorf("%w: compliance_decisions conflict on %s", ErrSimulationConflict, d.DecisionID)
	}
	return false, nil
}

func loadAllRestrictions(ctx context.Context, tx pgx.Tx) (map[string]map[domain.AssetID]string, error) {
	rows, err := tx.Query(ctx, `SELECT client_id, asset_id, reason FROM client_restricted_assets`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]map[domain.AssetID]string)
	for rows.Next() {
		var cid, aid, reason string
		if err := rows.Scan(&cid, &aid, &reason); err != nil {
			return nil, err
		}
		if out[cid] == nil {
			out[cid] = make(map[domain.AssetID]string)
		}
		out[cid][domain.AssetID(aid)] = reason
	}
	return out, rows.Err()
}

func loadAllPositions(ctx context.Context, tx pgx.Tx) (map[string]map[domain.AssetID]domain.Position, error) {
	rows, err := tx.Query(ctx, `SELECT portfolio_id, asset_id, quantity::text FROM positions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]map[domain.AssetID]domain.Position)
	for rows.Next() {
		var pid, aidStr, qtyStr string
		if err := rows.Scan(&pid, &aidStr, &qtyStr); err != nil {
			return nil, err
		}
		qty, err := parseRoundedDecimal(qtyStr, domain.RoundQuantity)
		if err != nil {
			return nil, err
		}
		if qty.IsZero() {
			continue
		}
		if out[pid] == nil {
			out[pid] = make(map[domain.AssetID]domain.Position)
		}
		aid := domain.AssetID(aidStr)
		out[pid][aid] = domain.Position{AssetID: aid, Quantity: qty}
	}
	return out, rows.Err()
}

func loadAllTargets(ctx context.Context, tx pgx.Tx) (map[string]domain.AllocationWeights, error) {
	rows, err := tx.Query(ctx, `SELECT portfolio_id, asset_id, target_weight::text FROM target_allocations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]domain.AllocationWeights)
	for rows.Next() {
		var pid, aidStr, wStr string
		if err := rows.Scan(&pid, &aidStr, &wStr); err != nil {
			return nil, err
		}
		w, err := parseRoundedDecimal(wStr, domain.RoundWeight)
		if err != nil {
			return nil, err
		}
		if out[pid] == nil {
			out[pid] = make(domain.AllocationWeights)
		}
		out[pid][domain.AssetID(aidStr)] = w
	}
	return out, rows.Err()
}
