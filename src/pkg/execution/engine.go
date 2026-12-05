package execution

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	"pulse/src/pkg/risk"
)

// BeforeCommitHook is an optional hook invoked immediately before PostgreSQL TX commit
// after all financial mutations and audit appends have been written in TX.
// Intended strictly for deterministic mid-transaction fault-injection testing (INV-05).
type BeforeCommitHook func(ctx context.Context) error

// EngineOption customizes Engine construction.
type EngineOption func(*Engine)

// WithBeforeCommitHook attaches a fault-injection hook invoked inside the transaction
// immediately prior to Commit. Passing nil leaves normal production behavior unchanged.
func WithBeforeCommitHook(hook BeforeCommitHook) EngineOption {
	return func(e *Engine) {
		e.beforeCommitHook = hook
	}
}

// CommitWrapper wraps tx.Commit for deterministic post-commit acknowledgement-loss testing.
type CommitWrapper func(ctx context.Context, commitFn func(context.Context) error) error

// WithCommitWrapper attaches a test commit wrapper around tx.Commit.
func WithCommitWrapper(wrapper CommitWrapper) EngineOption {
	return func(e *Engine) {
		e.commitWrapper = wrapper
	}
}

// Engine performs fail-closed, idempotent, atomic PostgreSQL trade settlement
// paired with transactional immutable hash-chained audit logging.
type Engine struct {
	pool             *pgxpool.Pool
	comp             *compliance.Engine
	audit            *audit.Recorder
	beforeCommitHook BeforeCommitHook
	commitWrapper    CommitWrapper
}

// NewEngine constructs an execution Engine with all required dependencies.
// It fails closed if pool, compliance engine, or audit recorder is nil.
// Callers must pass a compliance.Engine initialized with the configured HMAC secret.
func NewEngine(pool *pgxpool.Pool, comp *compliance.Engine, rec *audit.Recorder, opts ...EngineOption) (*Engine, error) {
	if pool == nil || comp == nil || rec == nil {
		return nil, fmt.Errorf("%w: pool, compliance engine, and audit recorder are required", ErrEngineUninitialized)
	}
	e := &Engine{
		pool:  pool,
		comp:  comp,
		audit: rec,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	return e, nil
}

func (e *Engine) ensureReady(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if e == nil || e.pool == nil || e.comp == nil || e.audit == nil {
		return ErrEngineUninitialized
	}
	return nil
}

// Execute validates approval, locks the client's portfolio row FOR UPDATE, settles a
// single approved proposal atomically with an immutable EXECUTION audit event, and
// guarantees idempotent retries return StatusDuplicateIgnored without double settlement.
//
// On any rejection or runtime error after financial/proposal validation, the transaction
// rolls back atomically and an EXECUTION_FAILURE audit record is appended in a separate tx.
func (e *Engine) Execute(ctx context.Context, req ExecuteRequest) (ExecutionResult, error) {
	if err := e.ensureReady(ctx); err != nil {
		return ExecutionResult{}, err
	}
	if err := req.Validate(); err != nil {
		failErr := fmt.Errorf("%w: %v", ErrInvalidExecutionInput, err)
		return ExecutionResult{}, e.recordFailureIfAuditable(ctx, req.RunID, req.Proposal, req.Decision.DecisionID, "EXEC_INVALID_INPUT", failErr)
	}
	if !req.Decision.IsApproved() {
		failErr := fmt.Errorf("%w: verdict=%s", ErrApprovalRequired, req.Decision.Verdict)
		return ExecutionResult{}, e.recordFailureIfAuditable(ctx, req.RunID, req.Proposal, req.Decision.DecisionID, "EXEC_APPROVAL_REQUIRED", failErr)
	}

	res, err := e.executeTx(ctx, req)
	if err != nil {
		return ExecutionResult{}, e.recordFailureIfAuditable(ctx, req.RunID, req.Proposal, req.Decision.DecisionID, classifyErrorCode(err), err)
	}
	return res, nil
}

func (e *Engine) executeTx(ctx context.Context, req ExecuteRequest) (ExecutionResult, error) {
	tx, err := e.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return ExecutionResult{}, fmt.Errorf("execution: begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	portfolioID, livePortfolio, err := lockLivePortfolioForUpdate(ctx, tx, req.Proposal.ClientID)
	if err != nil {
		return ExecutionResult{}, err
	}

	if existing, auditSeq, auditHash, found, err := checkIdempotentExecution(ctx, tx, req.Proposal, req.Decision, req.Policy); err != nil {
		return ExecutionResult{}, err
	} else if found {
		if err := tx.Commit(ctx); err != nil {
			return ExecutionResult{}, fmt.Errorf("execution: commit idempotent lookup: %w", err)
		}
		return ExecutionResult{
			Status:     StatusDuplicateIgnored,
			Record:     existing,
			AuditSeq:   auditSeq,
			AuditHash:  auditHash,
			ExecutedAt: existing.ExecutedAt,
		}, nil
	}

	if err := checkProposalNotSettledWithDifferentKey(ctx, tx, req.Proposal.ProposalID, req.Proposal.IdempotencyKey); err != nil {
		return ExecutionResult{}, err
	}

	if err := e.comp.VerifyApproval(req.Decision, req.Proposal, livePortfolio, req.Policy, req.Snapshot); err != nil {
		return ExecutionResult{}, err
	}

	leg := ApprovedLeg{
		ExecutionID:    req.ExecutionID,
		Proposal:       req.Proposal,
		RiskAssessment: req.RiskAssessment,
		AssessmentID:   req.AssessmentID,
		Decision:       req.Decision,
	}
	accountVersionBefore := livePortfolio.AccountVersion
	settled, nextPortfolio, auditEvt, err := e.settleLegInTx(ctx, tx, req.RunID, portfolioID, livePortfolio, accountVersionBefore, leg, req.Policy, req.Snapshot)
	if err != nil {
		return ExecutionResult{}, err
	}

	if err := persistPortfolioState(ctx, tx, portfolioID, nextPortfolio.Cash, accountVersionBefore+1); err != nil {
		return ExecutionResult{}, err
	}

	if e.beforeCommitHook != nil {
		if err := e.beforeCommitHook(ctx); err != nil {
			return ExecutionResult{}, fmt.Errorf("%w: %v", ErrInjectedFailure, err)
		}
	}

	if err := e.commitTransaction(ctx, tx); err != nil {
		return ExecutionResult{}, err
	}

	return ExecutionResult{
		Status:     StatusExecuted,
		Record:     settled,
		AuditSeq:   auditEvt.EventSeq,
		AuditHash:  auditEvt.EventHash,
		ExecutedAt: settled.ExecutedAt,
	}, nil
}

// ExecuteApprovedBatch atomically verifies and settles an ordered sequence of approved legs
// (for example, SELL then BUY within one tick) inside a single PostgreSQL transaction,
// incrementing account_version once at commit.
func (e *Engine) ExecuteApprovedBatch(ctx context.Context, req BatchExecuteRequest) (BatchExecutionResult, error) {
	if err := e.ensureReady(ctx); err != nil {
		return BatchExecutionResult{}, err
	}
	if err := req.Validate(); err != nil {
		failErr := fmt.Errorf("%w: %v", ErrInvalidExecutionInput, err)
		if len(req.Legs) > 0 {
			return BatchExecutionResult{}, e.recordFailureIfAuditable(ctx, req.RunID, req.Legs[0].Proposal, req.Legs[0].Decision.DecisionID, "EXEC_INVALID_BATCH", failErr)
		}
		return BatchExecutionResult{}, failErr
	}
	for _, leg := range req.Legs {
		if !leg.Decision.IsApproved() {
			failErr := fmt.Errorf("%w: proposal=%s verdict=%s", ErrApprovalRequired, leg.Proposal.ProposalID, leg.Decision.Verdict)
			return BatchExecutionResult{}, e.recordFailureIfAuditable(ctx, req.RunID, leg.Proposal, leg.Decision.DecisionID, "EXEC_APPROVAL_REQUIRED", failErr)
		}
	}

	res, err := e.executeBatchTx(ctx, req)
	if err != nil {
		return BatchExecutionResult{}, e.recordFailureIfAuditable(ctx, req.RunID, req.Legs[0].Proposal, req.Legs[0].Decision.DecisionID, classifyErrorCode(err), err)
	}
	return res, nil
}

func (e *Engine) executeBatchTx(ctx context.Context, req BatchExecuteRequest) (BatchExecutionResult, error) {
	tx, err := e.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return BatchExecutionResult{}, fmt.Errorf("execution: begin batch tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	portfolioID, livePortfolio, err := lockLivePortfolioForUpdate(ctx, tx, req.Policy.ClientID)
	if err != nil {
		return BatchExecutionResult{}, err
	}

	// Check idempotency across all legs before verifying/settling.
	existingRecords := make([]ExecutionRecord, 0, len(req.Legs))
	for _, leg := range req.Legs {
		rec, _, _, found, err := checkIdempotentExecution(ctx, tx, leg.Proposal, leg.Decision, req.Policy)
		if err != nil {
			return BatchExecutionResult{}, err
		}
		if found {
			existingRecords = append(existingRecords, rec)
		}
	}
	if len(existingRecords) == len(req.Legs) {
		if err := tx.Commit(ctx); err != nil {
			return BatchExecutionResult{}, fmt.Errorf("execution: commit idempotent batch lookup: %w", err)
		}
		first := existingRecords[0]
		last := existingRecords[len(existingRecords)-1]
		return BatchExecutionResult{
			Status:               StatusDuplicateIgnored,
			Records:              existingRecords,
			AccountVersionBefore: first.AccountVersionBefore,
			AccountVersionAfter:  last.AccountVersionAfter,
			CashBefore:           first.CashBefore,
			CashAfter:            last.CashAfter,
		}, nil
	}
	if len(existingRecords) > 0 {
		return BatchExecutionResult{}, fmt.Errorf("%w: batch partially matches already executed idempotency keys (%d of %d)", ErrIdempotencyConflict, len(existingRecords), len(req.Legs))
	}

	accountVersionBefore := livePortfolio.AccountVersion
	cashBefore := livePortfolio.Cash
	workingPortfolio := livePortfolio
	records := make([]ExecutionRecord, 0, len(req.Legs))

	for _, leg := range req.Legs {
		if err := checkProposalNotSettledWithDifferentKey(ctx, tx, leg.Proposal.ProposalID, leg.Proposal.IdempotencyKey); err != nil {
			return BatchExecutionResult{}, err
		}
		if err := e.comp.VerifyApproval(leg.Decision, leg.Proposal, workingPortfolio, req.Policy, req.Snapshot); err != nil {
			return BatchExecutionResult{}, err
		}
		settled, nextPortfolio, _, err := e.settleLegInTx(ctx, tx, req.RunID, portfolioID, workingPortfolio, accountVersionBefore, leg, req.Policy, req.Snapshot)
		if err != nil {
			return BatchExecutionResult{}, err
		}
		// Preserve AccountVersion within the batch so subsequent legs verify against the
		// projected state produced by EvaluateBatch (T-08-F-03), bumping account_version once at commit.
		nextPortfolio.AccountVersion = accountVersionBefore
		workingPortfolio = nextPortfolio
		records = append(records, settled)
	}

	if err := persistPortfolioState(ctx, tx, portfolioID, workingPortfolio.Cash, accountVersionBefore+1); err != nil {
		return BatchExecutionResult{}, err
	}

	if e.beforeCommitHook != nil {
		if err := e.beforeCommitHook(ctx); err != nil {
			return BatchExecutionResult{}, fmt.Errorf("%w: %v", ErrInjectedFailure, err)
		}
	}

	if err := e.commitTransaction(ctx, tx); err != nil {
		return BatchExecutionResult{}, err
	}

	return BatchExecutionResult{
		Status:               StatusExecuted,
		Records:              records,
		AccountVersionBefore: accountVersionBefore,
		AccountVersionAfter:  accountVersionBefore + 1,
		CashBefore:           cashBefore,
		CashAfter:            workingPortfolio.Cash,
	}, nil
}

func (e *Engine) settleLegInTx(
	ctx context.Context,
	tx pgx.Tx,
	runID string,
	portfolioID string,
	workingPortfolio domain.Portfolio,
	accountVersionBefore int64,
	leg ApprovedLeg,
	policy compliance.Policy,
	snap market.MarketSnapshot,
) (ExecutionRecord, domain.Portfolio, audit.AuditEvent, error) {
	qty := domain.RoundQuantity(leg.Proposal.Quantity)
	if !qty.Equal(leg.Proposal.Quantity) || !qty.IsPositive() {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: quantity %s violates positive %d-dp scale", ErrInvalidExecutionInput, leg.Proposal.Quantity.String(), domain.ScaleQuantity)
	}

	mktPrice, err := snap.Price(leg.Proposal.AssetID)
	if err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: snapshot price lookup: %v", ErrInvalidExecutionInput, err)
	}
	cost, err := domain.CalculateTransactionCost(qty, mktPrice.Price, policy.FeeSchedule)
	if err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: cost calculation: %v", ErrInvalidExecutionInput, err)
	}

	nextPortfolio := clonePortfolio(workingPortfolio)
	cashBefore := nextPortfolio.Cash
	var cashAfter domain.Money

	switch leg.Proposal.Side {
	case domain.SideBuy:
		totalDebit := cost.GrossNotional.Amount.Add(cost.Fee.Amount)
		if cashBefore.Amount.LessThan(totalDebit) {
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: cash=%s required=%s", ErrInsufficientFunds, cashBefore.Amount.StringFixed(domain.ScaleMoney), totalDebit.StringFixed(domain.ScaleMoney))
		}
		cashAfter = domain.NewINR(domain.RoundMoney(cashBefore.Amount.Sub(totalDebit)))
		existingPos := nextPortfolio.Positions[leg.Proposal.AssetID]
		newQty := domain.RoundQuantity(existingPos.Quantity.Add(qty))
		nextPortfolio.Positions[leg.Proposal.AssetID] = domain.Position{
			AssetID:  leg.Proposal.AssetID,
			Quantity: newQty,
		}
	case domain.SideSell:
		existingPos, ok := nextPortfolio.Positions[leg.Proposal.AssetID]
		if !ok || existingPos.Quantity.LessThan(qty) {
			held := decimal.Zero
			if ok {
				held = existingPos.Quantity
			}
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: asset=%s held=%s sell=%s", ErrInsufficientPosition, leg.Proposal.AssetID, held.StringFixed(domain.ScaleQuantity), qty.StringFixed(domain.ScaleQuantity))
		}
		netCredit := cost.GrossNotional.Amount.Sub(cost.Fee.Amount)
		cashAfterAmt := domain.RoundMoney(cashBefore.Amount.Add(netCredit))
		if cashAfterAmt.IsNegative() {
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: net sell proceeds would yield negative cash balance %s", ErrInsufficientFunds, cashAfterAmt.StringFixed(domain.ScaleMoney))
		}
		cashAfter = domain.NewINR(cashAfterAmt)
		newQty := domain.RoundQuantity(existingPos.Quantity.Sub(qty))
		if newQty.IsZero() {
			delete(nextPortfolio.Positions, leg.Proposal.AssetID)
		} else {
			nextPortfolio.Positions[leg.Proposal.AssetID] = domain.Position{
				AssetID:  leg.Proposal.AssetID,
				Quantity: newQty,
			}
		}
	default:
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("%w: unsupported side %q", ErrInvalidExecutionInput, leg.Proposal.Side)
	}
	nextPortfolio.Cash = cashAfter

	insertedProposal, err := ensureProposalInTx(ctx, tx, runID, leg.Proposal)
	if err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
	}
	if insertedProposal {
		if _, err := e.audit.RecordProposalInTx(ctx, tx, runID, leg.Proposal); err != nil {
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
		}
	}

	if leg.RiskAssessment != nil {
		insertedRisk, err := ensureRiskAssessmentInTx(ctx, tx, runID, leg.AssessmentID, *leg.RiskAssessment)
		if err != nil {
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
		}
		if insertedRisk {
			if _, err := e.audit.RecordRiskAssessmentInTx(ctx, tx, runID, leg.AssessmentID, *leg.RiskAssessment); err != nil {
				return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
			}
		}
	}

	insertedDecision, err := ensureComplianceDecisionInTx(ctx, tx, runID, leg.Decision)
	if err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
	}
	if insertedDecision {
		if _, err := e.audit.RecordComplianceDecisionInTx(ctx, tx, runID, leg.Decision); err != nil {
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
		}
	}

	execID := strings.TrimSpace(leg.ExecutionID)
	if execID == "" {
		execID, err = generateExecutionID()
		if err != nil {
			return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, fmt.Errorf("execution: generate execution id: %w", err)
		}
	}

	record := ExecutionRecord{
		ExecutionID:          execID,
		ProposalID:           leg.Proposal.ProposalID,
		ComplianceDecisionID: leg.Decision.DecisionID,
		IdempotencyKey:       leg.Proposal.IdempotencyKey,
		RunID:                runID,
		ClientID:             leg.Proposal.ClientID,
		PortfolioID:          portfolioID,
		Tick:                 leg.Proposal.Tick,
		AssetID:              leg.Proposal.AssetID,
		Side:                 leg.Proposal.Side,
		ExecutedQty:          qty,
		Currency:             domain.CurrencyINR,
		ExecutedPrice:        domain.NewINR(domain.RoundPrice(mktPrice.Price.Amount)),
		GrossNotional:        domain.NewINR(domain.RoundMoney(cost.GrossNotional.Amount)),
		FeeCharged:           domain.NewINR(domain.RoundMoney(cost.Fee.Amount)),
		CashBefore:           domain.NewINR(domain.RoundMoney(cashBefore.Amount)),
		CashAfter:            domain.NewINR(domain.RoundMoney(cashAfter.Amount)),
		AccountVersionBefore: accountVersionBefore,
		AccountVersionAfter:  accountVersionBefore + 1,
		Status:               string(StatusExecuted),
	}

	if err := insertExecutionRow(ctx, tx, &record); err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
	}
	if err := upsertPositionRow(ctx, tx, portfolioID, leg.Proposal.AssetID, nextPortfolio.Positions[leg.Proposal.AssetID].Quantity); err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
	}

	auditPayload := audit.ExecutionAuditPayload{
		ExecutionID:          record.ExecutionID,
		ProposalID:           record.ProposalID,
		ComplianceDecisionID: record.ComplianceDecisionID,
		IdempotencyKey:       record.IdempotencyKey,
		ClientID:             record.ClientID,
		PortfolioID:          record.PortfolioID,
		Tick:                 record.Tick,
		AssetID:              string(record.AssetID),
		Side:                 string(record.Side),
		ExecutedQty:          record.ExecutedQty.StringFixed(domain.ScaleQuantity),
		Currency:             string(record.Currency),
		ExecutedPrice:        record.ExecutedPrice.Amount.StringFixed(domain.ScalePrice),
		GrossNotional:        record.GrossNotional.Amount.StringFixed(domain.ScaleMoney),
		FeeCharged:           record.FeeCharged.Amount.StringFixed(domain.ScaleMoney),
		CashBefore:           record.CashBefore.Amount.StringFixed(domain.ScaleMoney),
		CashAfter:            record.CashAfter.Amount.StringFixed(domain.ScaleMoney),
		AccountVersionBefore: record.AccountVersionBefore,
		AccountVersionAfter:  record.AccountVersionAfter,
		Status:               record.Status,
	}
	auditEvt, err := e.audit.RecordExecutionInTx(ctx, tx, runID, auditPayload)
	if err != nil {
		return ExecutionRecord{}, domain.Portfolio{}, audit.AuditEvent{}, err
	}

	return record, nextPortfolio, auditEvt, nil
}

func lockLivePortfolioForUpdate(ctx context.Context, tx pgx.Tx, clientID string) (string, domain.Portfolio, error) {
	var (
		portfolioID    string
		baseCurrency   string
		cashRaw        string
		accountVersion int64
	)
	const lockSQL = `
		SELECT portfolio_id, base_currency, cash_balance::text, account_version
		FROM portfolios
		WHERE client_id = $1
		FOR UPDATE`
	err := tx.QueryRow(ctx, lockSQL, clientID).Scan(&portfolioID, &baseCurrency, &cashRaw, &accountVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.Portfolio{}, fmt.Errorf("%w: client_id=%s", ErrPortfolioNotFound, clientID)
	}
	if err != nil {
		return "", domain.Portfolio{}, fmt.Errorf("execution: lock portfolio %s: %w", clientID, err)
	}

	cashDec, err := parseRoundedDecimal(cashRaw, domain.ScaleMoney)
	if err != nil {
		return "", domain.Portfolio{}, fmt.Errorf("execution: parse portfolio cash: %w", err)
	}

	const posSQL = `
		SELECT asset_id, quantity::text
		FROM positions
		WHERE portfolio_id = $1
		ORDER BY asset_id ASC`
	rows, err := tx.Query(ctx, posSQL, portfolioID)
	if err != nil {
		return "", domain.Portfolio{}, fmt.Errorf("execution: load positions for %s: %w", portfolioID, err)
	}
	defer rows.Close()

	positions := make(map[domain.AssetID]domain.Position)
	for rows.Next() {
		var assetRaw, qtyRaw string
		if err := rows.Scan(&assetRaw, &qtyRaw); err != nil {
			return "", domain.Portfolio{}, fmt.Errorf("execution: scan position: %w", err)
		}
		qtyDec, err := parseRoundedDecimal(qtyRaw, domain.ScaleQuantity)
		if err != nil {
			return "", domain.Portfolio{}, fmt.Errorf("execution: parse quantity %s: %w", assetRaw, err)
		}
		if qtyDec.IsZero() {
			continue
		}
		aid := domain.AssetID(assetRaw)
		positions[aid] = domain.Position{
			AssetID:  aid,
			Quantity: qtyDec,
		}
	}
	if err := rows.Err(); err != nil {
		return "", domain.Portfolio{}, fmt.Errorf("execution: iterate positions: %w", err)
	}

	p := domain.Portfolio{
		ClientID:       clientID,
		BaseCurrency:   domain.Currency(baseCurrency),
		Cash:           domain.Money{Amount: cashDec, Currency: domain.Currency(baseCurrency)},
		Positions:      positions,
		AccountVersion: accountVersion,
	}
	return portfolioID, p, nil
}

func checkIdempotentExecution(
	ctx context.Context,
	tx pgx.Tx,
	proposal domain.TradeProposal,
	decision compliance.ComplianceDecision,
	policy compliance.Policy,
) (ExecutionRecord, int64, string, bool, error) {
	const q = `
		SELECT e.execution_id, e.proposal_id, e.compliance_decision_id, e.idempotency_key,
		       e.run_id, e.client_id, e.portfolio_id, e.tick, e.asset_id, e.side,
		       e.executed_qty::text, e.currency, e.executed_price::text,
		       e.gross_notional::text, e.fee_charged::text,
		       e.cash_before::text, e.cash_after::text,
		       e.account_version_before, e.account_version_after, e.status, e.executed_at,
		       cd.policy_id, cd.policy_version, cd.token_signature,
		       tp.reference_price::text,
		       COALESCE(ae.event_seq, 0), COALESCE(ae.event_hash, '')
		FROM executions e
		JOIN compliance_decisions cd ON cd.decision_id = e.compliance_decision_id
		JOIN trade_proposals tp ON tp.proposal_id = e.proposal_id
		LEFT JOIN audit_events ae ON ae.execution_id = e.execution_id AND ae.stage = 'EXECUTION'
		WHERE e.idempotency_key = $1`

	var (
		rec             ExecutionRecord
		assetRaw        string
		sideRaw         string
		qtyRaw          string
		curRaw          string
		priceRaw        string
		grossRaw        string
		feeRaw          string
		cashBeforeRaw   string
		cashAfterRaw    string
		storedPolicyID  string
		storedPolicyVer int64
		storedSig       string
		storedRefRaw    string
		auditSeq        int64
		auditHash       string
	)
	err := tx.QueryRow(ctx, q, proposal.IdempotencyKey).Scan(
		&rec.ExecutionID, &rec.ProposalID, &rec.ComplianceDecisionID, &rec.IdempotencyKey,
		&rec.RunID, &rec.ClientID, &rec.PortfolioID, &rec.Tick, &assetRaw, &sideRaw,
		&qtyRaw, &curRaw, &priceRaw, &grossRaw, &feeRaw,
		&cashBeforeRaw, &cashAfterRaw,
		&rec.AccountVersionBefore, &rec.AccountVersionAfter, &rec.Status, &rec.ExecutedAt,
		&storedPolicyID, &storedPolicyVer, &storedSig, &storedRefRaw,
		&auditSeq, &auditHash,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExecutionRecord{}, 0, "", false, nil
	}
	if err != nil {
		return ExecutionRecord{}, 0, "", false, fmt.Errorf("execution: query idempotent execution: %w", err)
	}

	var parseErr error
	if rec.ExecutedQty, parseErr = parseRoundedDecimal(qtyRaw, domain.ScaleQuantity); parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}
	if rec.ExecutedPrice, parseErr = parseMoneyText(priceRaw, curRaw, domain.ScalePrice); parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}
	if rec.GrossNotional, parseErr = parseMoneyText(grossRaw, curRaw, domain.ScaleMoney); parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}
	if rec.FeeCharged, parseErr = parseMoneyText(feeRaw, curRaw, domain.ScaleMoney); parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}
	if rec.CashBefore, parseErr = parseMoneyText(cashBeforeRaw, curRaw, domain.ScaleMoney); parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}
	if rec.CashAfter, parseErr = parseMoneyText(cashAfterRaw, curRaw, domain.ScaleMoney); parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}
	storedRefPrice, parseErr := parseRoundedDecimal(storedRefRaw, domain.ScalePrice)
	if parseErr != nil {
		return ExecutionRecord{}, 0, "", false, parseErr
	}

	rec.AssetID = domain.AssetID(assetRaw)
	rec.Side = domain.TradeSide(sideRaw)
	rec.Currency = domain.Currency(curRaw)
	rec.ExecutedAt = rec.ExecutedAt.UTC()

	reqQty := domain.RoundQuantity(proposal.Quantity)
	reqRef := domain.RoundPrice(proposal.ReferencePrice.Amount)
	if rec.ProposalID != proposal.ProposalID ||
		rec.ComplianceDecisionID != decision.DecisionID ||
		rec.ClientID != proposal.ClientID ||
		rec.Tick != proposal.Tick ||
		rec.AssetID != proposal.AssetID ||
		rec.Side != proposal.Side ||
		!rec.ExecutedQty.Equal(reqQty) ||
		!storedRefPrice.Equal(reqRef) ||
		storedPolicyID != policy.PolicyID ||
		storedPolicyVer != policy.Version ||
		decision.ApprovalToken == nil ||
		storedSig != decision.ApprovalToken.Signature {
		return ExecutionRecord{}, 0, "", false, fmt.Errorf(
			"%w: idempotency_key %s already committed with different parameters",
			ErrIdempotencyConflict,
			proposal.IdempotencyKey,
		)
	}

	return rec, auditSeq, auditHash, true, nil
}

func checkProposalNotSettledWithDifferentKey(ctx context.Context, tx pgx.Tx, proposalID, idempotencyKey string) error {
	var existingKey string
	err := tx.QueryRow(ctx, `SELECT idempotency_key FROM executions WHERE proposal_id = $1`, proposalID).Scan(&existingKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("execution: check proposal uniqueness: %w", err)
	}
	if existingKey != idempotencyKey {
		return fmt.Errorf("%w: proposal_id %s already executed with idempotency_key %s", ErrIdempotencyConflict, proposalID, existingKey)
	}
	return nil
}

func ensureProposalInTx(ctx context.Context, tx pgx.Tx, runID string, p domain.TradeProposal) (bool, error) {
	qtyStr := domain.RoundQuantity(p.Quantity).StringFixed(domain.ScaleQuantity)
	refStr := domain.RoundPrice(p.ReferencePrice.Amount).StringFixed(domain.ScalePrice)

	var insertedID string
	const insertSQL = `
		INSERT INTO trade_proposals (
			proposal_id, idempotency_key, run_id, client_id, tick,
			asset_id, side, quantity, currency, reference_price, rationale
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT DO NOTHING
		RETURNING proposal_id`
	err := tx.QueryRow(ctx, insertSQL,
		p.ProposalID, p.IdempotencyKey, runID, p.ClientID, p.Tick,
		string(p.AssetID), string(p.Side), qtyStr, string(p.ReferencePrice.Currency), refStr, p.Rationale,
	).Scan(&insertedID)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("execution: insert trade proposal: %w", err)
	}

	// Conflict occurred on either proposal_id or idempotency_key; verify exact equivalence.
	var (
		existingID   string
		existingKey  string
		existingCli  string
		existingTick int
		existingAst  string
		existingSide string
		existingQty  string
		existingRef  string
	)
	const lookupSQL = `
		SELECT proposal_id, idempotency_key, client_id, tick, asset_id, side, quantity::text, reference_price::text
		FROM trade_proposals
		WHERE proposal_id = $1 OR idempotency_key = $2
		LIMIT 1`
	if err := tx.QueryRow(ctx, lookupSQL, p.ProposalID, p.IdempotencyKey).Scan(
		&existingID, &existingKey, &existingCli, &existingTick, &existingAst, &existingSide, &existingQty, &existingRef,
	); err != nil {
		return false, fmt.Errorf("execution: verify existing trade proposal: %w", err)
	}

	eqQty, err := parseRoundedDecimal(existingQty, domain.ScaleQuantity)
	if err != nil {
		return false, err
	}
	eqRef, err := parseRoundedDecimal(existingRef, domain.ScalePrice)
	if err != nil {
		return false, err
	}
	if existingID != p.ProposalID ||
		existingKey != p.IdempotencyKey ||
		existingCli != p.ClientID ||
		existingTick != p.Tick ||
		existingAst != string(p.AssetID) ||
		existingSide != string(p.Side) ||
		!eqQty.Equal(domain.RoundQuantity(p.Quantity)) ||
		!eqRef.Equal(domain.RoundPrice(p.ReferencePrice.Amount)) {
		return false, fmt.Errorf("%w: trade_proposals conflict on proposal_id=%s idempotency_key=%s", ErrIdempotencyConflict, p.ProposalID, p.IdempotencyKey)
	}
	return false, nil
}

func ensureRiskAssessmentInTx(ctx context.Context, tx pgx.Tx, runID, assessmentID string, ra risk.RiskAssessment) (bool, error) {
	flagsRaw, err := json.Marshal(ra.PostTradeFlags)
	if err != nil {
		return false, fmt.Errorf("execution: marshal risk flags: %w", err)
	}
	var insertedID string
	const insertSQL = `
		INSERT INTO risk_assessments (
			assessment_id, proposal_id, run_id, client_id, tick, account_version,
			pre_nav, post_nav, pre_cash_weight, post_cash_weight,
			post_max_single_asset_weight, post_equity_weight,
			post_current_drawdown, post_annual_volatility,
			volatility_available, is_risk_reducing, post_trade_breached, flags_json
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18::jsonb)
		ON CONFLICT (assessment_id) DO NOTHING
		RETURNING assessment_id`
	err = tx.QueryRow(ctx, insertSQL,
		assessmentID,
		ra.ProposalID,
		runID,
		ra.ClientID,
		ra.Tick,
		ra.AccountVersion,
		domain.RoundMoney(ra.PreTrade.Exposure.NAV.Amount).StringFixed(domain.ScaleMoney),
		domain.RoundMoney(ra.PostTrade.Exposure.NAV.Amount).StringFixed(domain.ScaleMoney),
		domain.RoundWeight(ra.PreTrade.Exposure.CashWeight).StringFixed(domain.ScaleWeight),
		domain.RoundWeight(ra.PostTrade.Exposure.CashWeight).StringFixed(domain.ScaleWeight),
		domain.RoundWeight(ra.PostTrade.Exposure.MaxSingleAssetWeight).StringFixed(domain.ScaleWeight),
		domain.RoundWeight(ra.PostTrade.Exposure.EquityWeight).StringFixed(domain.ScaleWeight),
		domain.RoundMetric(ra.PostTrade.CurrentDrawdown).StringFixed(domain.ScaleMetric),
		domain.RoundMetric(ra.PostTrade.Volatility.AnnualizedVolatility).StringFixed(domain.ScaleMetric),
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
	return false, fmt.Errorf("execution: insert risk assessment: %w", err)
}

func ensureComplianceDecisionInTx(ctx context.Context, tx pgx.Tx, runID string, d compliance.ComplianceDecision) (bool, error) {
	sig := ""
	if d.ApprovalToken != nil {
		sig = d.ApprovalToken.Signature
	}
	var insertedID string
	const insertSQL = `
		INSERT INTO compliance_decisions (
			decision_id, proposal_id, idempotency_key, run_id, client_id,
			policy_id, policy_version, account_version, checked_at_tick,
			verdict, client_state_hash, policy_hash, violated_rules_json, token_signature
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, '[]'::jsonb, $13)
		ON CONFLICT (decision_id) DO NOTHING
		RETURNING decision_id`
	err := tx.QueryRow(ctx, insertSQL,
		d.DecisionID, d.ProposalID, d.IdempotencyKey, runID, d.ClientID,
		d.PolicyID, d.PolicyVersion, d.AccountVersion, d.CheckedAtTick,
		string(d.Verdict), d.ClientStateHash, d.PolicyHash, sig,
	).Scan(&insertedID)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("execution: insert compliance decision: %w", err)
	}

	var exProp, exKey, exCli, exSig, exVerdict string
	err = tx.QueryRow(ctx,
		`SELECT proposal_id, idempotency_key, client_id, verdict, token_signature FROM compliance_decisions WHERE decision_id = $1`,
		d.DecisionID,
	).Scan(&exProp, &exKey, &exCli, &exVerdict, &exSig)
	if err != nil {
		return false, fmt.Errorf("execution: verify existing compliance decision: %w", err)
	}
	if exProp != d.ProposalID || exKey != d.IdempotencyKey || exCli != d.ClientID || exVerdict != string(d.Verdict) || exSig != sig {
		return false, fmt.Errorf("%w: decision_id %s conflicts with stored decision", ErrIdempotencyConflict, d.DecisionID)
	}
	return false, nil
}

func insertExecutionRow(ctx context.Context, tx pgx.Tx, rec *ExecutionRecord) error {
	var executedAt time.Time
	const sqlInsert = `
		INSERT INTO executions (
			execution_id, proposal_id, compliance_decision_id, idempotency_key, run_id,
			client_id, portfolio_id, tick, asset_id, side,
			executed_qty, currency, executed_price, gross_notional, fee_charged,
			cash_before, cash_after, account_version_before, account_version_after, status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		RETURNING executed_at`
	if err := tx.QueryRow(ctx, sqlInsert,
		rec.ExecutionID, rec.ProposalID, rec.ComplianceDecisionID, rec.IdempotencyKey, rec.RunID,
		rec.ClientID, rec.PortfolioID, rec.Tick, string(rec.AssetID), string(rec.Side),
		rec.ExecutedQty.StringFixed(domain.ScaleQuantity),
		string(rec.Currency),
		rec.ExecutedPrice.Amount.StringFixed(domain.ScalePrice),
		rec.GrossNotional.Amount.StringFixed(domain.ScaleMoney),
		rec.FeeCharged.Amount.StringFixed(domain.ScaleMoney),
		rec.CashBefore.Amount.StringFixed(domain.ScaleMoney),
		rec.CashAfter.Amount.StringFixed(domain.ScaleMoney),
		rec.AccountVersionBefore,
		rec.AccountVersionAfter,
		rec.Status,
	).Scan(&executedAt); err != nil {
		return fmt.Errorf("execution: insert execution row: %w", err)
	}
	rec.ExecutedAt = executedAt.UTC()
	return nil
}

func persistPortfolioState(ctx context.Context, tx pgx.Tx, portfolioID string, cash domain.Money, newVersion int64) error {
	const updateSQL = `
		UPDATE portfolios
		SET cash_balance = $2,
		    account_version = $3,
		    updated_at = NOW()
		WHERE portfolio_id = $1`
	tag, err := tx.Exec(ctx, updateSQL, portfolioID, domain.RoundMoney(cash.Amount).StringFixed(domain.ScaleMoney), newVersion)
	if err != nil {
		return fmt.Errorf("execution: update portfolio cash and version: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: expected 1 portfolio row updated, got %d", ErrPortfolioNotFound, tag.RowsAffected())
	}
	return nil
}

func upsertPositionRow(ctx context.Context, tx pgx.Tx, portfolioID string, assetID domain.AssetID, qty decimal.Decimal) error {
	rounded := domain.RoundQuantity(qty)
	if rounded.IsZero() {
		_, err := tx.Exec(ctx, `DELETE FROM positions WHERE portfolio_id = $1 AND asset_id = $2`, portfolioID, string(assetID))
		if err != nil {
			return fmt.Errorf("execution: delete zeroed position %s: %w", assetID, err)
		}
		return nil
	}
	const upsertSQL = `
		INSERT INTO positions (portfolio_id, asset_id, quantity, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (portfolio_id, asset_id)
		DO UPDATE SET quantity = EXCLUDED.quantity, updated_at = NOW()`
	if _, err := tx.Exec(ctx, upsertSQL, portfolioID, string(assetID), rounded.StringFixed(domain.ScaleQuantity)); err != nil {
		return fmt.Errorf("execution: upsert position %s: %w", assetID, err)
	}
	return nil
}

func (e *Engine) commitTransaction(ctx context.Context, tx pgx.Tx) error {
	var err error
	if e.commitWrapper != nil {
		err = e.commitWrapper(ctx, tx.Commit)
	} else {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCommitOutcomeIndeterminate, err)
	}
	return nil
}

func (e *Engine) recordFailureIfAuditable(
	ctx context.Context,
	runID string,
	proposal domain.TradeProposal,
	decisionID string,
	errorCode string,
	execErr error,
) error {
	if strings.TrimSpace(runID) == "" ||
		strings.TrimSpace(proposal.ClientID) == "" ||
		strings.TrimSpace(proposal.ProposalID) == "" ||
		proposal.Tick < 0 {
		return execErr
	}
	isIndeterminate := errors.Is(execErr, ErrCommitOutcomeIndeterminate)
	outcomeStatus := "ROLLED_BACK"
	if isIndeterminate {
		outcomeStatus = "INDETERMINATE"
	}
	payload := audit.ExecutionFailureAuditPayload{
		ProposalID:     proposal.ProposalID,
		DecisionID:     decisionID,
		IdempotencyKey: proposal.IdempotencyKey,
		ClientID:       proposal.ClientID,
		Tick:           proposal.Tick,
		AssetID:        string(proposal.AssetID),
		Side:           string(proposal.Side),
		ErrorCode:      errorCode,
		ErrorMessage:   execErr.Error(),
		RolledBack:     !isIndeterminate,
		OutcomeStatus:  outcomeStatus,
	}
	// Separate transaction after execution error; WithoutCancel guarantees an audit
	// failure record persists even when context cancellation occurred.
	if _, auditErr := e.audit.RecordExecutionFailure(context.WithoutCancel(ctx), runID, payload); auditErr != nil {
		return fmt.Errorf("%w (separate-tx failure audit error: %v)", execErr, auditErr)
	}
	return execErr
}

func classifyErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrCommitOutcomeIndeterminate):
		return "EXEC_COMMIT_INDETERMINATE"
	case errors.Is(err, ErrApprovalRequired):
		return "EXEC_APPROVAL_REQUIRED"
	case errors.Is(err, compliance.ErrApprovalRejected):
		return "EXEC_COMPLIANCE_REJECTED"
	case errors.Is(err, compliance.ErrInvalidApprovalToken):
		return "EXEC_INVALID_APPROVAL_TOKEN"
	case errors.Is(err, compliance.ErrStaleApproval):
		return "EXEC_STALE_APPROVAL"
	case errors.Is(err, compliance.ErrInvalidRequest):
		return "EXEC_INVALID_COMPLIANCE_REQUEST"
	case errors.Is(err, ErrIdempotencyConflict):
		return "EXEC_IDEMPOTENCY_CONFLICT"
	case errors.Is(err, ErrInsufficientFunds):
		return "EXEC_INSUFFICIENT_FUNDS"
	case errors.Is(err, ErrInsufficientPosition):
		return "EXEC_INSUFFICIENT_POSITION"
	case errors.Is(err, ErrInjectedFailure):
		return "EXEC_INJECTED_FAILURE"
	case errors.Is(err, ErrPortfolioNotFound):
		return "EXEC_PORTFOLIO_NOT_FOUND"
	case errors.Is(err, context.Canceled):
		return "EXEC_CONTEXT_CANCELED"
	case errors.Is(err, context.DeadlineExceeded):
		return "EXEC_CONTEXT_DEADLINE_EXCEEDED"
	default:
		return "EXEC_RUNTIME_FAILURE"
	}
}

func clonePortfolio(p domain.Portfolio) domain.Portfolio {
	cp := p
	cp.Positions = make(map[domain.AssetID]domain.Position, len(p.Positions))
	for k, v := range p.Positions {
		cp.Positions[k] = v
	}
	return cp
}

func parseRoundedDecimal(raw string, scale int32) (decimal.Decimal, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return decimal.Zero, fmt.Errorf("invalid numeric value %q: %w", raw, err)
	}
	return d.Round(scale), nil
}

func parseMoneyText(raw, cur string, scale int32) (domain.Money, error) {
	amt, err := parseRoundedDecimal(raw, scale)
	if err != nil {
		return domain.Money{}, err
	}
	c := domain.Currency(strings.TrimSpace(cur))
	if err := c.Validate(); err != nil {
		return domain.Money{}, err
	}
	return domain.Money{Amount: amt, Currency: c}, nil
}

func generateExecutionID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "exec-" + hex.EncodeToString(raw[:]), nil
}
