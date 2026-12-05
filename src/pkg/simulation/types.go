package simulation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
)

var (
	// ErrNilContext is returned when a nil context.Context is supplied.
	ErrNilContext = errors.New("simulation: context must not be nil")

	// ErrCoordinatorUninitialized is returned when operating on an uninitialized Coordinator.
	ErrCoordinatorUninitialized = errors.New("simulation: coordinator is uninitialized")

	// ErrInvalidRunConfig is returned when RunConfig fails validation.
	ErrInvalidRunConfig = errors.New("simulation: invalid run configuration")

	// ErrActiveRunExists is returned when starting a fresh run while another run is RUNNING.
	ErrActiveRunExists = errors.New("simulation: another simulation run is currently active")

	// ErrDirtyPortfolioState is returned when starting a fresh Tick-0 run on non-initial portfolios.
	ErrDirtyPortfolioState = errors.New("simulation: portfolios have non-zero account_version or existing positions")

	// ErrMissingComplianceHMACKey is returned fail-closed when ComplianceHMACKey is missing or too short.
	ErrMissingComplianceHMACKey = errors.New("simulation: compliance HMAC key (>= 16 bytes) is required")

	// ErrInvariantViolation is returned when post-run INV-01..INV-06 checks detect any breach.
	ErrInvariantViolation = errors.New("simulation: post-run invariant verification failed")
)

// RegimeProfile identifies the named regime configuration persisted in simulation_runs.
type RegimeProfile string

const (
	ProfileFullCycle    RegimeProfile = "full-cycle"
	ProfileNormalGrowth RegimeProfile = "normal"
	ProfileHighVol      RegimeProfile = "whipsaw"
	ProfileSharpCrash   RegimeProfile = "crash"
	ProfileMarkov       RegimeProfile = "markov"
)

// RunConfig configures one deterministic simulation or resume execution.
type RunConfig struct {
	RunID                string
	ScenarioID           string
	Seed                 uint64
	RegimeProfile        RegimeProfile
	TotalTicks           int
	StartYear            int
	WorkerCount          int
	RollingWindow        int
	DrawdownWindow       int
	RegimeSchedule       market.RegimeSchedule
	MarkovConfig         *market.MarkovRegimeConfig
	ResumeRunID          string
	AllowDirtyPortfolios bool
	InitialPortfolios    map[string]domain.Portfolio // Optional override for resume/custom tests
}

// DefaultRunConfig builds a standard 504-tick, 2025 start-year configuration.
func DefaultRunConfig(runID, scenarioID string, seed uint64, profile RegimeProfile, workers int) RunConfig {
	if workers <= 0 {
		workers = 4
	}
	return RunConfig{
		RunID:          runID,
		ScenarioID:     scenarioID,
		Seed:           seed,
		RegimeProfile:  profile,
		TotalTicks:     domain.SimulationTotalTicks,
		StartYear:      market.DefaultStartYear,
		WorkerCount:    workers,
		RollingWindow:  20,
		DrawdownWindow: 0,
	}
}

// Validate checks RunConfig parameters and builds the effective GeneratorConfig.
func (c RunConfig) Validate() error {
	if strings.TrimSpace(c.RunID) == "" {
		return fmt.Errorf("%w: RunID must not be empty", ErrInvalidRunConfig)
	}
	if strings.TrimSpace(c.ScenarioID) == "" {
		return fmt.Errorf("%w: ScenarioID must not be empty", ErrInvalidRunConfig)
	}
	if c.TotalTicks <= 0 {
		return fmt.Errorf("%w: TotalTicks must be > 0, got %d", ErrInvalidRunConfig, c.TotalTicks)
	}
	if c.WorkerCount <= 0 {
		return fmt.Errorf("%w: WorkerCount must be > 0, got %d", ErrInvalidRunConfig, c.WorkerCount)
	}
	if c.RollingWindow != 0 && c.RollingWindow < 2 {
		return fmt.Errorf("%w: RollingWindow must be 0 or >= 2, got %d", ErrInvalidRunConfig, c.RollingWindow)
	}
	if c.DrawdownWindow < 0 {
		return fmt.Errorf("%w: DrawdownWindow must be >= 0, got %d", ErrInvalidRunConfig, c.DrawdownWindow)
	}
	if c.ResumeRunID != "" && c.ResumeRunID != c.RunID {
		return fmt.Errorf("%w: ResumeRunID (%s) must equal RunID (%s)", ErrInvalidRunConfig, c.ResumeRunID, c.RunID)
	}
	_, err := c.toMarketGeneratorConfig()
	return err
}

func (c RunConfig) toMarketGeneratorConfig() (market.GeneratorConfig, error) {
	if c.RegimeSchedule != nil || c.MarkovConfig != nil {
		genCfg := market.DefaultGeneratorConfig(c.Seed, c.ScenarioID, c.RegimeSchedule)
		genCfg.TotalTicks = c.TotalTicks
		genCfg.StartYear = c.StartYear
		if c.MarkovConfig != nil {
			genCfg.RegimeSchedule = nil
			m := *c.MarkovConfig
			genCfg.MarkovConfig = &m
		}
		return genCfg, genCfg.Validate()
	}

	switch c.RegimeProfile {
	case ProfileFullCycle, "":
		sched := scaleOrDefaultSchedule(c.TotalTicks, market.PresetFullCycle)
		genCfg := market.DefaultGeneratorConfig(c.Seed, c.ScenarioID, sched)
		genCfg.TotalTicks = c.TotalTicks
		genCfg.StartYear = c.StartYear
		return genCfg, genCfg.Validate()
	case ProfileNormalGrowth:
		sched, err := market.NewSingleRegimeSchedule(market.RegimeNormal, c.TotalTicks)
		if err != nil {
			return market.GeneratorConfig{}, err
		}
		genCfg := market.DefaultGeneratorConfig(c.Seed, c.ScenarioID, sched)
		genCfg.TotalTicks = c.TotalTicks
		genCfg.StartYear = c.StartYear
		return genCfg, genCfg.Validate()
	case ProfileHighVol:
		sched, err := market.NewSingleRegimeSchedule(market.RegimeWhipsaw, c.TotalTicks)
		if err != nil {
			return market.GeneratorConfig{}, err
		}
		genCfg := market.DefaultGeneratorConfig(c.Seed, c.ScenarioID, sched)
		genCfg.TotalTicks = c.TotalTicks
		genCfg.StartYear = c.StartYear
		return genCfg, genCfg.Validate()
	case ProfileSharpCrash:
		sched, err := market.NewSingleRegimeSchedule(market.RegimeCrash, c.TotalTicks)
		if err != nil {
			return market.GeneratorConfig{}, err
		}
		genCfg := market.DefaultGeneratorConfig(c.Seed, c.ScenarioID, sched)
		genCfg.TotalTicks = c.TotalTicks
		genCfg.StartYear = c.StartYear
		return genCfg, genCfg.Validate()
	case ProfileMarkov:
		m := market.DefaultMarkovRegimeConfig()
		genCfg := market.DefaultGeneratorConfig(c.Seed, c.ScenarioID, nil)
		genCfg.TotalTicks = c.TotalTicks
		genCfg.StartYear = c.StartYear
		genCfg.MarkovConfig = &m
		return genCfg, genCfg.Validate()
	default:
		return market.GeneratorConfig{}, fmt.Errorf("%w: unknown RegimeProfile %q", ErrInvalidRunConfig, c.RegimeProfile)
	}
}

func scaleOrDefaultSchedule(totalTicks int, fn func() market.RegimeSchedule) market.RegimeSchedule {
	if totalTicks == domain.SimulationTotalTicks {
		return fn()
	}
	sched, _ := market.NewSingleRegimeSchedule(market.RegimeNormal, totalTicks)
	if totalTicks >= 4 {
		q1 := totalTicks / 4
		q2 := totalTicks / 2
		q3 := (3 * totalTicks) / 4
		custom := market.RegimeSchedule{
			{StartTick: 1, EndTick: q1, Regime: market.RegimeNormal},
			{StartTick: q1 + 1, EndTick: q2, Regime: market.RegimeWhipsaw},
			{StartTick: q2 + 1, EndTick: q3, Regime: market.RegimeCrash},
			{StartTick: q3 + 1, EndTick: totalTicks, Regime: market.RegimeRecovery},
		}
		if err := custom.Validate(totalTicks); err == nil {
			return custom
		}
	}
	return sched
}

// ComputeKeyFingerprint returns a non-reversible 16-char hex SHA-256 fingerprint of rawKey.
func ComputeKeyFingerprint(rawKey []byte) (string, error) {
	if len(rawKey) < 16 {
		return "", ErrMissingComplianceHMACKey
	}
	sum := sha256.Sum256(rawKey)
	return hex.EncodeToString(sum[:8]), nil
}

// ClientMetricSummary captures ending valuation and lifecycle counts for one client.
type ClientMetricSummary struct {
	ClientID         string          `json:"client_id"`
	RiskProfile      string          `json:"risk_profile"`
	AccountVersion   int64           `json:"account_version"`
	InitialNAV       decimal.Decimal `json:"initial_nav"`
	FinalNAV         decimal.Decimal `json:"final_nav"`
	FinalCash        decimal.Decimal `json:"final_cash"`
	CumulativeReturn decimal.Decimal `json:"cumulative_return"`
	AnnualVolatility decimal.Decimal `json:"annual_volatility"`
	MaxDrawdown      decimal.Decimal `json:"max_drawdown"`
	ProposalCount    int             `json:"proposal_count"`
	ApprovedCount    int             `json:"approved_count"`
	RejectedCount    int             `json:"rejected_count"`
	ExecutionCount   int             `json:"execution_count"`
	TotalFeesCharged decimal.Decimal `json:"total_fees_charged"`
}

// InvariantReport captures post-run verification of INV-01 through INV-06.
type InvariantReport struct {
	INV01ApprovedOnly          bool     `json:"inv01_approved_only"`
	INV02ZeroPostTradeBreaches bool     `json:"inv02_zero_post_trade_breaches"`
	INV03UniqueIdempotency     bool     `json:"inv03_unique_idempotency"`
	INV04LedgerConservation    bool     `json:"inv04_ledger_conservation"`
	INV06AuditChainVerified    bool     `json:"inv06_audit_chain_verified"`
	INV06AuditComplete         bool     `json:"inv06_audit_complete"`
	INV06OutcomeParity         bool     `json:"inv06_outcome_parity"`
	AuditHeadSeq               int64    `json:"audit_head_seq"`
	AuditHeadHash              string   `json:"audit_head_hash"`
	Violations                 []string `json:"violations"`
	AllSatisfied               bool     `json:"all_satisfied"`
}

// SimulationSummary is emitted at run completion and stored in simulation_runs.summary_json.
type SimulationSummary struct {
	RunID                 string                `json:"run_id"`
	ScenarioID            string                `json:"scenario_id"`
	Seed                  uint64                `json:"seed"`
	RegimeProfile         string                `json:"regime_profile"`
	TotalTicks            int                   `json:"total_ticks"`
	CompletedTick         int                   `json:"completed_tick"`
	WorkerCount           int                   `json:"worker_count"`
	ClientCount           int                   `json:"client_count"`
	Status                string                `json:"status"`
	ElapsedMS             int64                 `json:"elapsed_ms"`
	TotalProposals        int                   `json:"total_proposals"`
	TotalApproved         int                   `json:"total_approved"`
	TotalRejected         int                   `json:"total_rejected"`
	TotalExecutions       int                   `json:"total_executions"`
	TotalExecutionFailure int                   `json:"total_execution_failures"`
	TotalFeesINR          string                `json:"total_fees_inr"`
	Clients               []ClientMetricSummary `json:"clients"`
	Invariants            InvariantReport       `json:"invariants"`
}
