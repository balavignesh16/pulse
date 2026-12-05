package simulation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/market"
	"pulse/src/pkg/portfolio"
	"pulse/src/pkg/risk"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

// Coordinator orchestrates deterministic 50-client, 24-month simulation runs across
// MarketAgent, PortfolioAgent, RiskAgent, ComplianceEngine, ExecutionEngine, and AuditRecorder.
type Coordinator struct {
	pool           *pgxpool.Pool
	simRepo        *postgres.SimulationRepository
	comp           *compliance.Engine
	keyFingerprint string
	audit          *audit.Recorder
	exec           *execution.Engine
	riskAgent      *risk.RiskAgent
}

// NewCoordinator constructs a simulation Coordinator with all required engines and a
// pre-initialized production Compliance Engine (never NewDeterministicEngine).
func NewCoordinator(
	pool *pgxpool.Pool,
	comp *compliance.Engine,
	keyFingerprint string,
	rec *audit.Recorder,
	exec *execution.Engine,
) (*Coordinator, error) {
	if pool == nil || comp == nil || rec == nil || exec == nil {
		return nil, fmt.Errorf("%w: pool, compliance engine, audit recorder, and execution engine are required", ErrCoordinatorUninitialized)
	}
	if len(strings.TrimSpace(keyFingerprint)) != 16 {
		return nil, fmt.Errorf("%w: 16-char compliance key fingerprint is required", ErrMissingComplianceHMACKey)
	}
	simRepo, err := postgres.NewSimulationRepository(pool)
	if err != nil {
		return nil, err
	}
	return &Coordinator{
		pool:           pool,
		simRepo:        simRepo,
		comp:           comp,
		keyFingerprint: keyFingerprint,
		audit:          rec,
		exec:           exec,
		riskAgent:      risk.NewRiskAgent(),
	}, nil
}

func (c *Coordinator) ensureReady() error {
	if c == nil || c.pool == nil || c.simRepo == nil || c.comp == nil || c.audit == nil || c.exec == nil || c.riskAgent == nil {
		return ErrCoordinatorUninitialized
	}
	return nil
}

type clientRuntimeState struct {
	loaded    postgres.LoadedClientState
	priorNAVs []domain.Money
}

// Run executes (or resumes) a complete simulation horizon [0..TotalTicks] across all
// PostgreSQL-loaded clients, persisting valuations, decisions, executions, and audit events,
// and verifying INV-01 through INV-06 before marking the run COMPLETED.
func (c *Coordinator) Run(ctx context.Context, cfg RunConfig) (SimulationSummary, error) {
	if ctx == nil {
		return SimulationSummary{}, ErrNilContext
	}
	if err := c.ensureReady(); err != nil {
		return SimulationSummary{}, err
	}
	if err := cfg.Validate(); err != nil {
		return SimulationSummary{}, err
	}

	startWall := time.Now()
	genCfg, err := cfg.toMarketGeneratorConfig()
	if err != nil {
		return SimulationSummary{}, err
	}
	mktAgent, err := market.NewMarketAgent(genCfg)
	if err != nil {
		return SimulationSummary{}, fmt.Errorf("init market agent: %w", err)
	}

	loadedClients, err := c.simRepo.LoadSimulationClients(ctx)
	if err != nil {
		return SimulationSummary{}, fmt.Errorf("load simulation clients: %w", err)
	}
	if len(loadedClients) == 0 {
		return SimulationSummary{}, fmt.Errorf("%w: zero seeded clients found in PostgreSQL", ErrInvalidRunConfig)
	}

	portConfigs := make([]portfolio.ClientPortfolioConfig, len(loadedClients))
	states := make([]clientRuntimeState, len(loadedClients))
	seenClients := make(map[string]struct{}, len(loadedClients))
	for i, lc := range loadedClients {
		if _, dup := seenClients[lc.Client.ID]; dup {
			return SimulationSummary{}, fmt.Errorf("%w: duplicate client_id %s in loaded clients", ErrInvalidRunConfig, lc.Client.ID)
		}
		seenClients[lc.Client.ID] = struct{}{}
		portConfigs[i] = lc.ClientConfig
		clonedPort, err := portfolio.ClonePortfolio(lc.Portfolio)
		if err != nil {
			return SimulationSummary{}, fmt.Errorf("clone portfolio %s: %w", lc.Client.ID, err)
		}
		lcCopy := lc
		lcCopy.Portfolio = clonedPort
		states[i] = clientRuntimeState{loaded: lcCopy}
	}
	portAgent, err := portfolio.NewPortfolioAgent(portConfigs...)
	if err != nil {
		return SimulationSummary{}, fmt.Errorf("init portfolio agent: %w", err)
	}

	startTick, completedAtStart, histSnaps, resolvedInitialPortfolios, err := c.prepareRunLifecycle(ctx, cfg, mktAgent, states)
	if err != nil {
		return SimulationSummary{}, err
	}

	effectiveProfile := string(cfg.RegimeProfile)
	if effectiveProfile == "" {
		effectiveProfile = string(ProfileFullCycle)
	}

	lastTick := startTick - 1
	for tick := startTick; tick <= cfg.TotalTicks; tick++ {
		if err := ctx.Err(); err != nil {
			return c.abortOrFailRun(ctx, cfg, effectiveProfile, lastTick, len(states), startWall, err)
		}

		var snap market.MarketSnapshot
		if tick == 0 {
			snap = mktAgent.CurrentSnapshot()
		} else {
			snap, err = mktAgent.AdvanceTick(ctx)
			if err != nil {
				return c.abortOrFailRun(ctx, cfg, effectiveProfile, lastTick, len(states), startWall, fmt.Errorf("market advance tick %d: %w", tick, err))
			}
		}
		histSnaps = append(histSnaps, snap)

		if err := c.simRepo.InsertRunMarketPrices(ctx, cfg.RunID, snap); err != nil {
			return c.abortOrFailRun(ctx, cfg, effectiveProfile, lastTick, len(states), startWall, err)
		}

		var skipClients map[string]bool
		if tick == startTick {
			skipClients = completedAtStart
		}

		tickValuations, err := c.runTickWorkers(ctx, cfg, tick, snap, histSnaps, portAgent, states, skipClients)
		if err != nil {
			return c.abortOrFailRun(ctx, cfg, effectiveProfile, lastTick, len(states), startWall, err)
		}

		if err := c.simRepo.FlushTickBarrier(ctx, cfg.RunID, tick, tickValuations); err != nil {
			return c.abortOrFailRun(ctx, cfg, effectiveProfile, lastTick, len(states), startWall, err)
		}
		lastTick = tick
	}

	invReport, clientSummaries, err := c.VerifyRunInvariants(ctx, cfg.RunID, loadedClients, resolvedInitialPortfolios)
	if err != nil {
		return c.abortOrFailRun(ctx, cfg, effectiveProfile, lastTick, len(states), startWall, err)
	}

	summary := buildSimulationSummary(cfg, effectiveProfile, lastTick, len(states), time.Since(startWall), clientSummaries, invReport)
	summaryBytes, err := json.Marshal(summary)
	if err != nil {
		return SimulationSummary{}, err
	}
	if err := c.simRepo.FinishSimulationRun(ctx, cfg.RunID, "COMPLETED", "", summaryBytes); err != nil {
		return SimulationSummary{}, fmt.Errorf("mark simulation COMPLETED: %w", err)
	}
	return summary, nil
}

type persistedInitialState struct {
	InitialPortfolios map[string]domain.Portfolio `json:"initial_portfolios,omitempty"`
}

func encodeInitialPortfoliosSummary(states []clientRuntimeState, overrides map[string]domain.Portfolio) (json.RawMessage, error) {
	initMap := make(map[string]domain.Portfolio, len(states))
	for _, st := range states {
		p := st.loaded.Portfolio
		if override, ok := overrides[st.loaded.Client.ID]; ok {
			p = override
		}
		initMap[st.loaded.Client.ID] = p
	}
	raw, err := json.Marshal(persistedInitialState{InitialPortfolios: initMap})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func resolveResumeInitialPortfolios(
	overrides map[string]domain.Portfolio,
	summaryJSON json.RawMessage,
) (map[string]domain.Portfolio, error) {
	if len(overrides) > 0 {
		return overrides, nil
	}
	if len(summaryJSON) > 0 {
		var parsed persistedInitialState
		if err := json.Unmarshal(summaryJSON, &parsed); err == nil && len(parsed.InitialPortfolios) > 0 {
			for cid, p := range parsed.InitialPortfolios {
				if p.Positions == nil {
					p.Positions = make(map[domain.AssetID]domain.Position)
					parsed.InitialPortfolios[cid] = p
				}
			}
			return parsed.InitialPortfolios, nil
		}
	}
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.Portfolio, len(ds.Clients))
	for _, cs := range ds.Clients {
		out[cs.Client.ID] = cs.InitialPortfolio
	}
	return out, nil
}

func (c *Coordinator) prepareRunLifecycle(
	ctx context.Context,
	cfg RunConfig,
	mktAgent *market.MarketAgent,
	states []clientRuntimeState,
) (int, map[string]bool, []market.MarketSnapshot, map[string]domain.Portfolio, error) {
	effectiveProfile := string(cfg.RegimeProfile)
	if effectiveProfile == "" {
		effectiveProfile = string(ProfileFullCycle)
	}

	if cfg.ResumeRunID == "" {
		active, err := c.simRepo.HasActiveRun(ctx)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		if active {
			return 0, nil, nil, nil, ErrActiveRunExists
		}
		if !cfg.AllowDirtyPortfolios {
			dirty, err := c.simRepo.HasDirtyPortfolioState(ctx)
			if err != nil {
				return 0, nil, nil, nil, err
			}
			if dirty {
				return 0, nil, nil, nil, ErrDirtyPortfolioState
			}
		}
		initSummary, err := encodeInitialPortfoliosSummary(states, cfg.InitialPortfolios)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		if err := c.simRepo.CreateSimulationRun(ctx, postgres.SimulationRunRecord{
			RunID:                    cfg.RunID,
			ScenarioID:               cfg.ScenarioID,
			Seed:                     cfg.Seed,
			RegimeProfile:            effectiveProfile,
			TotalTicks:               cfg.TotalTicks,
			StartYear:                cfg.StartYear,
			WorkerCount:              cfg.WorkerCount,
			ComplianceKeyFingerprint: c.keyFingerprint,
			SummaryJSON:              initSummary,
		}); err != nil {
			return 0, nil, nil, nil, err
		}
		return 0, nil, make([]market.MarketSnapshot, 0, cfg.TotalTicks+1), cfg.InitialPortfolios, nil
	}

	// Resume existing aborted/failed run.
	runRec, err := c.simRepo.GetSimulationRun(ctx, cfg.ResumeRunID)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	if runRec.Seed != cfg.Seed ||
		runRec.ScenarioID != cfg.ScenarioID ||
		runRec.TotalTicks != cfg.TotalTicks ||
		runRec.StartYear != cfg.StartYear ||
		runRec.ComplianceKeyFingerprint != c.keyFingerprint {
		return 0, nil, nil, nil, fmt.Errorf("%w: resume config/HMAC fingerprint mismatch against stored run %s", ErrInvalidRunConfig, cfg.ResumeRunID)
	}
	resolvedInit, err := resolveResumeInitialPortfolios(cfg.InitialPortfolios, runRec.SummaryJSON)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	if err := c.simRepo.ReopenSimulationRun(ctx, cfg.ResumeRunID, cfg.WorkerCount); err != nil {
		return 0, nil, nil, nil, err
	}

	histSnaps := make([]market.MarketSnapshot, 0, cfg.TotalTicks+1)
	for t := 0; t <= runRec.LastCompletedTick; t++ {
		var snap market.MarketSnapshot
		if t == 0 {
			snap = mktAgent.CurrentSnapshot()
		} else {
			snap, err = mktAgent.AdvanceTick(ctx)
			if err != nil {
				return 0, nil, nil, nil, err
			}
		}
		dbPrices, _, err := c.simRepo.GetRunMarketPricesAtTick(ctx, cfg.RunID, t)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		if len(dbPrices) != len(domain.DefaultUniverse()) {
			return 0, nil, nil, nil, fmt.Errorf("resume run %s missing market_prices at tick %d", cfg.RunID, t)
		}
		snapPrices := snap.PricesMap()
		for aid, smp := range snapPrices {
			if !dbPrices[aid].Price.Amount.Equal(smp.Price.Amount) {
				return 0, nil, nil, nil, fmt.Errorf("%w: market price mismatch at tick %d for %s during resume", postgres.ErrSimulationConflict, t, aid)
			}
		}
		histSnaps = append(histSnaps, snap)
	}

	startTick := runRec.LastCompletedTick + 1
	priorNAVsMap, completedAtTarget, err := c.simRepo.LoadPriorValuations(ctx, cfg.RunID, startTick)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	for i := range states {
		states[i].priorNAVs = priorNAVsMap[states[i].loaded.Client.ID]
	}
	return startTick, completedAtTarget, histSnaps, resolvedInit, nil
}

func (c *Coordinator) runTickWorkers(
	ctx context.Context,
	cfg RunConfig,
	tick int,
	snap market.MarketSnapshot,
	histSnaps []market.MarketSnapshot,
	portAgent *portfolio.PortfolioAgent,
	states []clientRuntimeState,
	skipClients map[string]bool,
) ([]postgres.PortfolioValuationRow, error) {
	workers := cfg.WorkerCount
	if workers > len(states) {
		workers = len(states)
	}

	jobs := make(chan int, len(states))
	for i := range states {
		jobs <- i
	}
	close(jobs)

	valuations := make([]postgres.PortfolioValuationRow, len(states))
	errs := make([]error, len(states))

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					errs[idx] = ctx.Err()
					continue
				}
				valRow, err := c.processClientTick(ctx, cfg, tick, snap, histSnaps, portAgent, &states[idx], skipClients[states[idx].loaded.Client.ID])
				valuations[idx] = valRow
				errs[idx] = err
			}
		}()
	}
	wg.Wait()

	for _, werr := range errs {
		if werr != nil {
			return nil, werr
		}
	}
	return valuations, nil
}

func (c *Coordinator) processClientTick(
	ctx context.Context,
	cfg RunConfig,
	tick int,
	snap market.MarketSnapshot,
	histSnaps []market.MarketSnapshot,
	portAgent *portfolio.PortfolioAgent,
	st *clientRuntimeState,
	alreadyValued bool,
) (postgres.PortfolioValuationRow, error) {
	cid := st.loaded.Client.ID
	if alreadyValued {
		_, livePort, err := c.simRepo.LoadClientPortfolio(ctx, cid)
		if err != nil {
			return postgres.PortfolioValuationRow{}, err
		}
		st.loaded.Portfolio = livePort
		valRow, nav, err := c.buildValuationRow(ctx, cfg, tick, snap, st)
		if err != nil {
			return postgres.PortfolioValuationRow{}, err
		}
		st.priorNAVs = append(st.priorNAVs, nav)
		return valRow, nil
	}

	evalRes, err := portAgent.Evaluate(ctx, st.loaded.Portfolio, snap)
	if err != nil {
		return postgres.PortfolioValuationRow{}, fmt.Errorf("portfolio evaluate %s@%d: %w", cid, tick, err)
	}

	if evalRes.Action == portfolio.ActionRebalance && len(evalRes.ProposedTrades) > 0 {
		proposals := evalRes.TradeProposals()
		// T-10-X-02a invariant: Coordinator enforces unique ClientIDs across workers and executes
		// at most one EvaluateBatch per (client_id, tick). Thus PriorTickGrossNotional starts at
		// 0 INR on every fresh tick (with EvaluateBatch accumulating intra-batch legs), and DB
		// lookup is required only on resume runs where prior partial-tick commits may exist.
		priorGross := domain.NewINR(decimal.Zero)
		if cfg.ResumeRunID != "" {
			priorGross, err = c.simRepo.SumExecutedGrossNotionalAtTick(ctx, cid, tick)
			if err != nil {
				return postgres.PortfolioValuationRow{}, err
			}
		}

		windowSnaps := histSnaps
		if cfg.RollingWindow >= 2 && len(histSnaps) > cfg.RollingWindow+1 {
			windowSnaps = histSnaps[len(histSnaps)-(cfg.RollingWindow+1):]
		}

		batchRisk, err := c.riskAgent.AssessBatch(ctx, risk.BatchAssessmentInput{
			Portfolio:           st.loaded.Portfolio,
			ClientConfig:        st.loaded.ClientConfig,
			Proposals:           proposals,
			Snapshot:            snap,
			PriorValuations:     st.priorNAVs,
			HistoricalSnapshots: windowSnaps,
			RollingWindow:       cfg.RollingWindow,
			DrawdownWindow:      cfg.DrawdownWindow,
		})
		if err != nil {
			return postgres.PortfolioValuationRow{}, fmt.Errorf("risk assess %s@%d: %w", cid, tick, err)
		}

		decisions, err := c.comp.EvaluateBatch(ctx, compliance.BatchCheckRequest{
			Portfolio:              st.loaded.Portfolio,
			Policy:                 st.loaded.Policy,
			Proposals:              proposals,
			RiskAssessments:        batchRisk.LegAssessments,
			Snapshot:               snap,
			PriorTickGrossNotional: priorGross,
		})
		if err != nil {
			return postgres.PortfolioValuationRow{}, fmt.Errorf("compliance evaluate %s@%d: %w", cid, tick, err)
		}

		assessmentIDs := make([]string, len(proposals))
		approvedLegs := make([]execution.ApprovedLeg, 0, len(proposals))
		hasRejected := false
		for i, p := range proposals {
			assessmentIDs[i] = "RISK-" + p.ProposalID
			if !decisions[i].IsApproved() {
				hasRejected = true
				continue
			}
			raCopy := batchRisk.LegAssessments[i]
			approvedLegs = append(approvedLegs, execution.ApprovedLeg{
				ExecutionID:    "EXEC-" + p.ProposalID,
				Proposal:       p,
				RiskAssessment: &raCopy,
				AssessmentID:   assessmentIDs[i],
				Decision:       decisions[i],
			})
		}

		// Justified Design Deviation (T-10-X-02):
		// - Mixed/rejected batches call TX-A (PersistEvaluatedBatch) so ALL proposals, risk
		//   assessments, and BOTH APPROVED and REJECTED decisions persist cleanly without sending
		//   rejected legs to execution.Engine, then TX-B settles only approved legs.
		// - All-approved batches skip separate TX-A and invoke ExecuteApprovedBatch directly so
		//   proposals, risk assessments, compliance decisions, executions, and all 4 audit stages
		//   commit/roll back together in ONE stronger atomic PostgreSQL transaction.
		if hasRejected {
			if err := c.simRepo.PersistEvaluatedBatch(ctx, cfg.RunID, proposals, assessmentIDs, batchRisk.LegAssessments, decisions, c.audit); err != nil {
				return postgres.PortfolioValuationRow{}, fmt.Errorf("TX-A persist %s@%d: %w", cid, tick, err)
			}
		}

		if len(approvedLegs) > 0 {
			batchReq := execution.BatchExecuteRequest{
				RunID:    cfg.RunID,
				Legs:     approvedLegs,
				Policy:   st.loaded.Policy,
				Snapshot: snap,
			}
			batchRes, err := c.executeBatchWithRecovery(ctx, batchReq)
			if err != nil {
				return postgres.PortfolioValuationRow{}, fmt.Errorf("TX-B execute %s@%d: %w", cid, tick, err)
			}
			applyCommittedBatchToPortfolio(&st.loaded.Portfolio, batchRes)
		}
	}

	valRow, nav, err := c.buildValuationRow(ctx, cfg, tick, snap, st)
	if err != nil {
		return postgres.PortfolioValuationRow{}, err
	}
	st.priorNAVs = append(st.priorNAVs, nav)
	return valRow, nil
}

func (c *Coordinator) executeBatchWithRecovery(ctx context.Context, req execution.BatchExecuteRequest) (execution.BatchExecutionResult, error) {
	res, err := c.exec.ExecuteApprovedBatch(ctx, req)
	if err == nil {
		return res, nil
	}
	// Deterministic business rejections fail immediately without retry; indeterminate
	// errors when ctx is still active trigger one idempotent DB reconciliation retry.
	if isDeterministicExecutionRejection(err) || ctx.Err() != nil {
		return execution.BatchExecutionResult{}, err
	}
	retryRes, retryErr := c.exec.ExecuteApprovedBatch(ctx, req)
	if retryErr == nil {
		return retryRes, nil
	}
	return execution.BatchExecutionResult{}, retryErr
}

func applyCommittedBatchToPortfolio(p *domain.Portfolio, res execution.BatchExecutionResult) {
	if p.AccountVersion >= res.AccountVersionAfter {
		return
	}
	p.Cash = res.CashAfter
	p.AccountVersion = res.AccountVersionAfter
	for _, rec := range res.Records {
		cur := p.Positions[rec.AssetID]
		var nextQty decimal.Decimal
		if rec.Side == domain.SideBuy {
			nextQty = domain.RoundQuantity(cur.Quantity.Add(rec.ExecutedQty))
		} else {
			nextQty = domain.RoundQuantity(cur.Quantity.Sub(rec.ExecutedQty))
		}
		if nextQty.IsZero() {
			delete(p.Positions, rec.AssetID)
		} else {
			p.Positions[rec.AssetID] = domain.Position{AssetID: rec.AssetID, Quantity: nextQty}
		}
	}
}

func isDeterministicExecutionRejection(err error) bool {
	return errors.Is(err, execution.ErrApprovalRequired) ||
		errors.Is(err, execution.ErrInvalidExecutionInput) ||
		errors.Is(err, execution.ErrIdempotencyConflict) ||
		errors.Is(err, execution.ErrInsufficientFunds) ||
		errors.Is(err, execution.ErrInsufficientPosition) ||
		errors.Is(err, compliance.ErrApprovalRejected) ||
		errors.Is(err, compliance.ErrInvalidApprovalToken) ||
		errors.Is(err, compliance.ErrStaleApproval)
}

func (c *Coordinator) buildValuationRow(
	ctx context.Context,
	cfg RunConfig,
	tick int,
	snap market.MarketSnapshot,
	st *clientRuntimeState,
) (postgres.PortfolioValuationRow, domain.Money, error) {
	val, err := portfolio.EvaluateValuation(st.loaded.Portfolio, st.loaded.ClientConfig, snap)
	if err != nil {
		return postgres.PortfolioValuationRow{}, domain.Money{}, err
	}
	metrics, _, err := c.riskAgent.AssessState(
		ctx,
		st.loaded.Portfolio,
		st.loaded.ClientConfig,
		snap,
		st.priorNAVs,
		cfg.RollingWindow,
		cfg.DrawdownWindow,
	)
	if err != nil {
		return postgres.PortfolioValuationRow{}, domain.Money{}, err
	}
	holdingsVal := domain.NewINR(domain.RoundMoney(val.NAV.Amount.Sub(val.Cash.Amount)))
	if holdingsVal.Amount.IsNegative() {
		holdingsVal = domain.NewINR(decimal.Zero)
	}
	return postgres.PortfolioValuationRow{
		RunID:               cfg.RunID,
		Tick:                tick,
		ClientID:            st.loaded.Client.ID,
		PortfolioID:         st.loaded.PortfolioID,
		AccountVersion:      st.loaded.Portfolio.AccountVersion,
		CashBalance:         val.Cash,
		HoldingsValue:       holdingsVal,
		NAV:                 val.NAV,
		CashWeight:          val.CashWeight,
		EquityWeight:        val.CategoryWeights[domain.CategoryEquity],
		BondWeight:          val.CategoryWeights[domain.CategoryBond],
		GoldWeight:          val.CategoryWeights[domain.CategoryGold],
		MaxAssetDrift:       val.Drift.MaxAbsDrift,
		AnnualVolatility:    metrics.Volatility.AnnualizedVolatility,
		VolatilityAvailable: metrics.VolatilityAvailable,
		CurrentDrawdown:     metrics.CurrentDrawdown,
		CumulativeReturn:    metrics.CumulativeReturn,
	}, val.NAV, nil
}

func (c *Coordinator) abortOrFailRun(
	ctx context.Context,
	cfg RunConfig,
	profile string,
	lastTick int,
	clientCount int,
	startWall time.Time,
	runErr error,
) (SimulationSummary, error) {
	status := "FAILED"
	if errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) || ctx.Err() != nil {
		status = "ABORTED"
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = c.simRepo.FinishSimulationRun(cleanupCtx, cfg.RunID, status, runErr.Error(), nil)

	return SimulationSummary{
		RunID:         cfg.RunID,
		ScenarioID:    cfg.ScenarioID,
		Seed:          cfg.Seed,
		RegimeProfile: profile,
		TotalTicks:    cfg.TotalTicks,
		CompletedTick: lastTick,
		WorkerCount:   cfg.WorkerCount,
		ClientCount:   clientCount,
		Status:        status,
		ElapsedMS:     time.Since(startWall).Milliseconds(),
	}, runErr
}

func buildSimulationSummary(
	cfg RunConfig,
	profile string,
	completedTick int,
	clientCount int,
	elapsed time.Duration,
	clients []ClientMetricSummary,
	inv InvariantReport,
) SimulationSummary {
	var totalProps, totalApp, totalRej, totalExec int
	totalFees := decimal.Zero
	for _, cs := range clients {
		totalProps += cs.ProposalCount
		totalApp += cs.ApprovedCount
		totalRej += cs.RejectedCount
		totalExec += cs.ExecutionCount
		totalFees = totalFees.Add(cs.TotalFeesCharged)
	}
	return SimulationSummary{
		RunID:           cfg.RunID,
		ScenarioID:      cfg.ScenarioID,
		Seed:            cfg.Seed,
		RegimeProfile:   profile,
		TotalTicks:      cfg.TotalTicks,
		CompletedTick:   completedTick,
		WorkerCount:     cfg.WorkerCount,
		ClientCount:     clientCount,
		Status:          "COMPLETED",
		ElapsedMS:       elapsed.Milliseconds(),
		TotalProposals:  totalProps,
		TotalApproved:   totalApp,
		TotalRejected:   totalRej,
		TotalExecutions: totalExec,
		TotalFeesINR:    domain.RoundMoney(totalFees).StringFixed(domain.ScaleMoney),
		Clients:         clients,
		Invariants:      inv,
	}
}
