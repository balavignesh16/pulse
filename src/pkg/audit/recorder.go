package audit

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/risk"
)

// Recorder appends and verifies immutable hash-chained audit records backed by PostgreSQL.
type Recorder struct {
	pool *pgxpool.Pool
}

// NewRecorder constructs an audit Recorder bound to pool.
func NewRecorder(pool *pgxpool.Pool) (*Recorder, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: nil pgxpool", ErrRecorderUninitialized)
	}
	return &Recorder{pool: pool}, nil
}

func (r *Recorder) ensureReady(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if r == nil || r.pool == nil {
		return ErrRecorderUninitialized
	}
	return nil
}

// RecordInTx appends an immutable audit event within caller's PostgreSQL transaction tx.
// It serializes global hash-chain updates via SELECT ... FOR UPDATE on audit_chain_head.
//
// Lock ordering note: callers holding financial row locks (such as portfolios FOR UPDATE)
// must acquire financial locks before calling RecordInTx to preserve the global lock DAG.
func (r *Recorder) RecordInTx(ctx context.Context, tx pgx.Tx, in AuditInput) (AuditEvent, error) {
	if ctx == nil {
		return AuditEvent{}, ErrNilContext
	}
	if r == nil || tx == nil {
		return AuditEvent{}, ErrRecorderUninitialized
	}
	if err := in.Validate(); err != nil {
		return AuditEvent{}, fmt.Errorf("%w: %v", ErrInvalidAuditInput, err)
	}

	eventID := strings.TrimSpace(in.EventID)
	if eventID == "" {
		var err error
		eventID, err = generateAuditID()
		if err != nil {
			return AuditEvent{}, fmt.Errorf("audit: generate event id: %w", err)
		}
	}

	canonicalPayload, err := CanonicalPayloadJSON(in.Payload)
	if err != nil {
		return AuditEvent{}, fmt.Errorf("%w: canonicalize payload: %v", ErrInvalidAuditInput, err)
	}

	var lastSeq int64
	var prevHash string
	const lockHeadSQL = `
		SELECT last_seq, last_event_hash
		FROM audit_chain_head
		WHERE scope_id = $1
		FOR UPDATE`
	if err := tx.QueryRow(ctx, lockHeadSQL, ChainScopeGlobal).Scan(&lastSeq, &prevHash); err != nil {
		return AuditEvent{}, fmt.Errorf("audit: lock chain head: %w", err)
	}

	nextSeq := lastSeq + 1
	eventHash := ComputeEventHash(
		nextSeq,
		eventID,
		in.RunID,
		in.Tick,
		in.ClientID,
		in.Stage,
		in.ProposalID,
		in.DecisionID,
		in.ExecutionID,
		canonicalPayload,
		prevHash,
	)

	var createdAt time.Time
	const insertEventSQL = `
		INSERT INTO audit_events (
			event_seq, event_id, run_id, tick, client_id, stage,
			proposal_id, decision_id, execution_id,
			payload_json, prev_event_hash, event_hash
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11, $12)
		RETURNING created_at`
	if err := tx.QueryRow(ctx, insertEventSQL,
		nextSeq,
		eventID,
		in.RunID,
		in.Tick,
		in.ClientID,
		string(in.Stage),
		in.ProposalID,
		in.DecisionID,
		in.ExecutionID,
		canonicalPayload,
		prevHash,
		eventHash,
	).Scan(&createdAt); err != nil {
		return AuditEvent{}, fmt.Errorf("audit: insert audit event: %w", err)
	}

	const updateHeadSQL = `
		UPDATE audit_chain_head
		SET last_seq = $2,
		    last_event_hash = $3,
		    updated_at = NOW()
		WHERE scope_id = $1`
	if _, err := tx.Exec(ctx, updateHeadSQL, ChainScopeGlobal, nextSeq, eventHash); err != nil {
		return AuditEvent{}, fmt.Errorf("audit: update chain head: %w", err)
	}

	return AuditEvent{
		EventSeq:      nextSeq,
		EventID:       eventID,
		RunID:         in.RunID,
		Tick:          in.Tick,
		ClientID:      in.ClientID,
		Stage:         in.Stage,
		ProposalID:    in.ProposalID,
		DecisionID:    in.DecisionID,
		ExecutionID:   in.ExecutionID,
		PayloadJSON:   json.RawMessage(canonicalPayload),
		PrevEventHash: prevHash,
		EventHash:     eventHash,
		CreatedAt:     createdAt.UTC(),
	}, nil
}

// RecordBatchInTx appends multiple immutable audit events in order within tx,
// locking audit_chain_head FOR UPDATE once and flushing inserts in one pgx.Batch.
func (r *Recorder) RecordBatchInTx(ctx context.Context, tx pgx.Tx, inputs []AuditInput) ([]AuditEvent, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if r == nil || tx == nil {
		return nil, ErrRecorderUninitialized
	}
	if len(inputs) == 0 {
		return nil, nil
	}

	type prepared struct {
		in               AuditInput
		eventID          string
		canonicalPayload string
	}
	prep := make([]prepared, len(inputs))
	for i, in := range inputs {
		if err := in.Validate(); err != nil {
			return nil, fmt.Errorf("%w: item %d: %v", ErrInvalidAuditInput, i, err)
		}
		eid := strings.TrimSpace(in.EventID)
		if eid == "" {
			var err error
			eid, err = generateAuditID()
			if err != nil {
				return nil, fmt.Errorf("audit: generate event id: %w", err)
			}
		}
		canon, err := CanonicalPayloadJSON(in.Payload)
		if err != nil {
			return nil, fmt.Errorf("%w: item %d canonicalize payload: %v", ErrInvalidAuditInput, i, err)
		}
		prep[i] = prepared{in: in, eventID: eid, canonicalPayload: canon}
	}

	var lastSeq int64
	var prevHash string
	if err := tx.QueryRow(ctx, `SELECT last_seq, last_event_hash FROM audit_chain_head WHERE scope_id = $1 FOR UPDATE`, ChainScopeGlobal).Scan(&lastSeq, &prevHash); err != nil {
		return nil, fmt.Errorf("audit: lock chain head: %w", err)
	}

	out := make([]AuditEvent, len(prep))
	batch := &pgx.Batch{}
	const insertSQL = `
		INSERT INTO audit_events (
			event_seq, event_id, run_id, tick, client_id, stage,
			proposal_id, decision_id, execution_id,
			payload_json, prev_event_hash, event_hash
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11, $12)`

	for i, p := range prep {
		nextSeq := lastSeq + 1
		evHash := ComputeEventHash(
			nextSeq, p.eventID, p.in.RunID, p.in.Tick, p.in.ClientID, p.in.Stage,
			p.in.ProposalID, p.in.DecisionID, p.in.ExecutionID, p.canonicalPayload, prevHash,
		)
		batch.Queue(insertSQL,
			nextSeq, p.eventID, p.in.RunID, p.in.Tick, p.in.ClientID, string(p.in.Stage),
			p.in.ProposalID, p.in.DecisionID, p.in.ExecutionID,
			p.canonicalPayload, prevHash, evHash,
		)
		out[i] = AuditEvent{
			EventSeq:      nextSeq,
			EventID:       p.eventID,
			RunID:         p.in.RunID,
			Tick:          p.in.Tick,
			ClientID:      p.in.ClientID,
			Stage:         p.in.Stage,
			ProposalID:    p.in.ProposalID,
			DecisionID:    p.in.DecisionID,
			ExecutionID:   p.in.ExecutionID,
			PayloadJSON:   json.RawMessage(p.canonicalPayload),
			PrevEventHash: prevHash,
			EventHash:     evHash,
		}
		lastSeq = nextSeq
		prevHash = evHash
	}

	br := tx.SendBatch(ctx, batch)
	for range prep {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return nil, fmt.Errorf("audit: batch insert audit events: %w", err)
		}
	}
	if err := br.Close(); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE audit_chain_head
		SET last_seq = $2,
		    last_event_hash = $3,
		    updated_at = NOW()
		WHERE scope_id = $1`,
		ChainScopeGlobal, lastSeq, prevHash,
	); err != nil {
		return nil, fmt.Errorf("audit: update chain head: %w", err)
	}
	return out, nil
}

func (r *Recorder) appendWithNewTx(ctx context.Context, in AuditInput) (AuditEvent, error) {
	if err := r.ensureReady(ctx); err != nil {
		return AuditEvent{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return AuditEvent{}, fmt.Errorf("audit: begin transaction: %w", err)
	}
	defer func() {
		// Use a non-cancelled context strictly for rollback cleanup on error/panic.
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	evt, err := r.RecordInTx(ctx, tx, in)
	if err != nil {
		return AuditEvent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AuditEvent{}, fmt.Errorf("audit: commit transaction: %w", err)
	}
	return evt, nil
}

// RecordProposalInTx records a StageProposal audit event inside tx.
func (r *Recorder) RecordProposalInTx(ctx context.Context, tx pgx.Tx, runID string, p domain.TradeProposal) (AuditEvent, error) {
	if err := p.Validate(); err != nil {
		return AuditEvent{}, fmt.Errorf("%w: %v", ErrInvalidAuditInput, err)
	}
	return r.RecordInTx(ctx, tx, AuditInput{
		RunID:      runID,
		Tick:       p.Tick,
		ClientID:   p.ClientID,
		Stage:      StageProposal,
		ProposalID: p.ProposalID,
		Payload:    NewProposalAuditPayload(p),
	})
}

// RecordProposal appends a StageProposal audit event in its own transaction.
func (r *Recorder) RecordProposal(ctx context.Context, runID string, p domain.TradeProposal) (AuditEvent, error) {
	if err := p.Validate(); err != nil {
		return AuditEvent{}, fmt.Errorf("%w: %v", ErrInvalidAuditInput, err)
	}
	return r.appendWithNewTx(ctx, AuditInput{
		RunID:      runID,
		Tick:       p.Tick,
		ClientID:   p.ClientID,
		Stage:      StageProposal,
		ProposalID: p.ProposalID,
		Payload:    NewProposalAuditPayload(p),
	})
}

// RecordRiskAssessmentInTx records a StageRiskAssessment audit event inside tx.
func (r *Recorder) RecordRiskAssessmentInTx(ctx context.Context, tx pgx.Tx, runID, assessmentID string, a risk.RiskAssessment) (AuditEvent, error) {
	if strings.TrimSpace(assessmentID) == "" {
		return AuditEvent{}, fmt.Errorf("%w: assessment_id must not be empty", ErrInvalidAuditInput)
	}
	return r.RecordInTx(ctx, tx, AuditInput{
		RunID:      runID,
		Tick:       a.Tick,
		ClientID:   a.ClientID,
		Stage:      StageRiskAssessment,
		ProposalID: a.ProposalID,
		Payload:    NewRiskAssessmentAuditPayload(assessmentID, a),
	})
}

// RecordRiskAssessment appends a StageRiskAssessment audit event in its own transaction.
func (r *Recorder) RecordRiskAssessment(ctx context.Context, runID, assessmentID string, a risk.RiskAssessment) (AuditEvent, error) {
	if strings.TrimSpace(assessmentID) == "" {
		return AuditEvent{}, fmt.Errorf("%w: assessment_id must not be empty", ErrInvalidAuditInput)
	}
	return r.appendWithNewTx(ctx, AuditInput{
		RunID:      runID,
		Tick:       a.Tick,
		ClientID:   a.ClientID,
		Stage:      StageRiskAssessment,
		ProposalID: a.ProposalID,
		Payload:    NewRiskAssessmentAuditPayload(assessmentID, a),
	})
}

// RecordComplianceDecisionInTx records an approved or rejected StageComplianceDecision event inside tx.
func (r *Recorder) RecordComplianceDecisionInTx(ctx context.Context, tx pgx.Tx, runID string, d compliance.ComplianceDecision) (AuditEvent, error) {
	return r.RecordInTx(ctx, tx, AuditInput{
		RunID:      runID,
		Tick:       d.CheckedAtTick,
		ClientID:   d.ClientID,
		Stage:      StageComplianceDecision,
		ProposalID: d.ProposalID,
		DecisionID: d.DecisionID,
		Payload:    NewComplianceDecisionAuditPayload(d),
	})
}

// RecordComplianceDecision appends an approved or rejected StageComplianceDecision event in its own transaction.
func (r *Recorder) RecordComplianceDecision(ctx context.Context, runID string, d compliance.ComplianceDecision) (AuditEvent, error) {
	return r.appendWithNewTx(ctx, AuditInput{
		RunID:      runID,
		Tick:       d.CheckedAtTick,
		ClientID:   d.ClientID,
		Stage:      StageComplianceDecision,
		ProposalID: d.ProposalID,
		DecisionID: d.DecisionID,
		Payload:    NewComplianceDecisionAuditPayload(d),
	})
}

// RecordExecutionInTx appends an immutable StageExecution event inside the atomic settlement transaction.
func (r *Recorder) RecordExecutionInTx(ctx context.Context, tx pgx.Tx, runID string, p ExecutionAuditPayload) (AuditEvent, error) {
	return r.RecordInTx(ctx, tx, AuditInput{
		RunID:       runID,
		Tick:        p.Tick,
		ClientID:    p.ClientID,
		Stage:       StageExecution,
		ProposalID:  p.ProposalID,
		DecisionID:  p.ComplianceDecisionID,
		ExecutionID: p.ExecutionID,
		Payload:     p,
	})
}

// RecordExecutionFailure persists a StageExecutionFailure event in a separate transaction
// after a failed or rolled-back execution attempt.
func (r *Recorder) RecordExecutionFailure(ctx context.Context, runID string, p ExecutionFailureAuditPayload) (AuditEvent, error) {
	return r.appendWithNewTx(ctx, AuditInput{
		RunID:      runID,
		Tick:       p.Tick,
		ClientID:   p.ClientID,
		Stage:      StageExecutionFailure,
		ProposalID: p.ProposalID,
		DecisionID: p.DecisionID,
		Payload:    p,
	})
}

// ListByRun returns all audit events for runID ordered strictly by event_seq ASC.
func (r *Recorder) ListByRun(ctx context.Context, runID string) ([]AuditEvent, error) {
	if err := r.ensureReady(ctx); err != nil {
		return nil, err
	}
	const q = `
		SELECT event_seq, event_id, run_id, tick, client_id, stage,
		       proposal_id, decision_id, execution_id,
		       payload_json::text, prev_event_hash, event_hash, created_at
		FROM audit_events
		WHERE run_id = $1
		ORDER BY event_seq ASC`
	return r.queryEvents(ctx, q, runID)
}

// ListByClient returns all audit events for (runID, clientID) ordered strictly by event_seq ASC.
func (r *Recorder) ListByClient(ctx context.Context, runID, clientID string) ([]AuditEvent, error) {
	if err := r.ensureReady(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(clientID) == "" {
		return nil, fmt.Errorf("%w: client_id must not be empty", ErrInvalidAuditInput)
	}
	const q = `
		SELECT event_seq, event_id, run_id, tick, client_id, stage,
		       proposal_id, decision_id, execution_id,
		       payload_json::text, prev_event_hash, event_hash, created_at
		FROM audit_events
		WHERE run_id = $1 AND client_id = $2
		ORDER BY event_seq ASC`
	return r.queryEvents(ctx, q, runID, clientID)
}

// ListByProposal returns all audit events for proposalID ordered strictly by event_seq ASC.
func (r *Recorder) ListByProposal(ctx context.Context, proposalID string) ([]AuditEvent, error) {
	if err := r.ensureReady(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(proposalID) == "" {
		return nil, fmt.Errorf("%w: proposal_id must not be empty", ErrInvalidAuditInput)
	}
	const q = `
		SELECT event_seq, event_id, run_id, tick, client_id, stage,
		       proposal_id, decision_id, execution_id,
		       payload_json::text, prev_event_hash, event_hash, created_at
		FROM audit_events
		WHERE proposal_id = $1
		ORDER BY event_seq ASC`
	return r.queryEvents(ctx, q, proposalID)
}

func (r *Recorder) queryEvents(ctx context.Context, sqlQuery string, args ...any) ([]AuditEvent, error) {
	rows, err := r.pool.Query(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("audit: query events: %w", err)
	}
	defer rows.Close()

	events := make([]AuditEvent, 0)
	for rows.Next() {
		ev, err := scanAuditEventRow(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit: iterate event rows: %w", err)
	}
	return events, nil
}

func scanAuditEventRow(row pgx.Row) (AuditEvent, error) {
	var (
		ev      AuditEvent
		stage   string
		payload string
	)
	if err := row.Scan(
		&ev.EventSeq,
		&ev.EventID,
		&ev.RunID,
		&ev.Tick,
		&ev.ClientID,
		&stage,
		&ev.ProposalID,
		&ev.DecisionID,
		&ev.ExecutionID,
		&payload,
		&ev.PrevEventHash,
		&ev.EventHash,
		&ev.CreatedAt,
	); err != nil {
		return AuditEvent{}, fmt.Errorf("audit: scan event row: %w", err)
	}
	ev.Stage = AuditStage(stage)
	ev.PayloadJSON = json.RawMessage(payload)
	ev.CreatedAt = ev.CreatedAt.UTC()
	return ev, nil
}

// VerifyChainIntegrity verifies contiguous event_seq progression (1..N), genesis link,
// prev_event_hash -> event_hash continuity, SHA-256 recomputation over canonical JSONB payloads,
// and exact synchronization with audit_chain_head inside a REPEATABLE READ read-only transaction.
func (r *Recorder) VerifyChainIntegrity(ctx context.Context) (ChainVerificationReport, error) {
	if err := r.ensureReady(ctx); err != nil {
		return ChainVerificationReport{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return ChainVerificationReport{}, fmt.Errorf("audit: begin chain verification tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	var headSeq int64
	var headHash string
	const headSQL = `SELECT last_seq, last_event_hash FROM audit_chain_head WHERE scope_id = $1`
	if err := tx.QueryRow(ctx, headSQL, ChainScopeGlobal).Scan(&headSeq, &headHash); err != nil {
		return ChainVerificationReport{}, fmt.Errorf("audit: read chain head: %w", err)
	}

	const scanSQL = `
		SELECT event_seq, event_id, run_id, tick, client_id, stage,
		       proposal_id, decision_id, execution_id,
		       payload_json::text, prev_event_hash, event_hash, created_at
		FROM audit_events
		ORDER BY event_seq ASC`
	rows, err := tx.Query(ctx, scanSQL)
	if err != nil {
		return ChainVerificationReport{}, fmt.Errorf("audit: query chain events: %w", err)
	}
	defer rows.Close()

	expectedSeq := int64(1)
	expectedPrev := GenesisPrevHash
	var count int64

	for rows.Next() {
		ev, err := scanAuditEventRow(rows)
		if err != nil {
			return ChainVerificationReport{}, err
		}
		if ev.EventSeq != expectedSeq {
			return ChainVerificationReport{}, fmt.Errorf("%w: expected event_seq=%d got %d", ErrAuditChainCorrupted, expectedSeq, ev.EventSeq)
		}
		if ev.PrevEventHash != expectedPrev {
			return ChainVerificationReport{}, fmt.Errorf("%w: seq %d prev_event_hash=%s expected %s", ErrAuditChainCorrupted, ev.EventSeq, ev.PrevEventHash, expectedPrev)
		}
		canonicalPayload, err := canonicalizeJSONString(string(ev.PayloadJSON))
		if err != nil {
			return ChainVerificationReport{}, fmt.Errorf("%w: seq %d payload canonicalization: %v", ErrAuditChainCorrupted, ev.EventSeq, err)
		}
		expectedHash := ComputeEventHash(
			ev.EventSeq,
			ev.EventID,
			ev.RunID,
			ev.Tick,
			ev.ClientID,
			ev.Stage,
			ev.ProposalID,
			ev.DecisionID,
			ev.ExecutionID,
			canonicalPayload,
			ev.PrevEventHash,
		)
		if ev.EventHash != expectedHash {
			return ChainVerificationReport{}, fmt.Errorf("%w: seq %d event_hash mismatch: stored=%s computed=%s", ErrAuditChainCorrupted, ev.EventSeq, ev.EventHash, expectedHash)
		}
		expectedPrev = ev.EventHash
		expectedSeq++
		count++
	}
	if err := rows.Err(); err != nil {
		return ChainVerificationReport{}, fmt.Errorf("audit: iterate chain verification rows: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ChainVerificationReport{}, fmt.Errorf("audit: commit read tx: %w", err)
	}

	if count != headSeq {
		return ChainVerificationReport{}, fmt.Errorf("%w: audit_events count %d does not match audit_chain_head.last_seq %d", ErrAuditChainCorrupted, count, headSeq)
	}
	if expectedPrev != headHash {
		return ChainVerificationReport{}, fmt.Errorf("%w: terminal hash %s does not match audit_chain_head.last_event_hash %s", ErrAuditChainCorrupted, expectedPrev, headHash)
	}

	return ChainVerificationReport{
		ScopeID:     ChainScopeGlobal,
		TotalEvents: count,
		HeadSeq:     headSeq,
		HeadHash:    headHash,
		Verified:    true,
	}, nil
}

// VerifyAuditCompleteness verifies INV-06 parity for runID: every persisted proposal,
// risk assessment, compliance decision, and execution has a matching immutable audit_events row
// and lifecycle stage progression is intact.
func (r *Recorder) VerifyAuditCompleteness(ctx context.Context, runID string) (AuditCompletenessReport, error) {
	if err := r.ensureReady(ctx); err != nil {
		return AuditCompletenessReport{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return AuditCompletenessReport{}, fmt.Errorf("audit: begin completeness tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	report := AuditCompletenessReport{
		RunID:          runID,
		MissingEntries: make([]string, 0),
	}

	proposals, err := queryIDs(ctx, tx, `SELECT proposal_id FROM trade_proposals WHERE run_id = $1 ORDER BY proposal_id`, runID)
	if err != nil {
		return AuditCompletenessReport{}, err
	}
	assessments, err := queryIDPairs(ctx, tx, `SELECT assessment_id, proposal_id FROM risk_assessments WHERE run_id = $1 ORDER BY assessment_id`, runID)
	if err != nil {
		return AuditCompletenessReport{}, err
	}
	decisions, err := queryIDPairs(ctx, tx, `SELECT decision_id, proposal_id FROM compliance_decisions WHERE run_id = $1 ORDER BY decision_id`, runID)
	if err != nil {
		return AuditCompletenessReport{}, err
	}
	executions, err := queryExecutionLinks(ctx, tx, runID)
	if err != nil {
		return AuditCompletenessReport{}, err
	}

	auditEvents, err := queryEventsInTx(ctx, tx, runID)
	if err != nil {
		return AuditCompletenessReport{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AuditCompletenessReport{}, fmt.Errorf("audit: commit completeness read tx: %w", err)
	}

	proposalEvents := make(map[string]bool)
	riskEvents := make(map[string]bool)
	decisionEvents := make(map[string]bool)
	executionEvents := make(map[string]bool)

	for _, ev := range auditEvents {
		switch ev.Stage {
		case StageProposal:
			report.ProposalCount++
			proposalEvents[ev.ProposalID] = true
		case StageRiskAssessment:
			report.RiskCount++
			var p RiskAssessmentAuditPayload
			if json.Unmarshal(ev.PayloadJSON, &p) == nil && p.AssessmentID != "" {
				riskEvents[p.AssessmentID] = true
			} else {
				riskEvents[ev.ProposalID] = true
			}
		case StageComplianceDecision:
			report.ComplianceCount++
			decisionEvents[ev.DecisionID] = true
		case StageExecution:
			report.ExecutionCount++
			executionEvents[ev.ExecutionID] = true
		case StageExecutionFailure:
			report.FailureCount++
		}
	}

	for _, pid := range proposals {
		if !proposalEvents[pid] {
			report.MissingEntries = append(report.MissingEntries, "missing PROPOSAL audit for "+pid)
		}
	}
	for _, pair := range assessments {
		if !riskEvents[pair[0]] {
			report.MissingEntries = append(report.MissingEntries, "missing RISK_ASSESSMENT audit for "+pair[0])
		}
	}
	for _, pair := range decisions {
		if !decisionEvents[pair[0]] {
			report.MissingEntries = append(report.MissingEntries, "missing COMPLIANCE_DECISION audit for "+pair[0])
		}
		if !proposalEvents[pair[1]] {
			report.MissingEntries = append(report.MissingEntries, "decision "+pair[0]+" missing PROPOSAL audit for "+pair[1])
		}
	}
	for _, link := range executions {
		if !executionEvents[link[0]] {
			report.MissingEntries = append(report.MissingEntries, "missing EXECUTION audit for "+link[0])
		}
		if !decisionEvents[link[1]] {
			report.MissingEntries = append(report.MissingEntries, "execution "+link[0]+" missing COMPLIANCE_DECISION audit for "+link[1])
		}
		if !proposalEvents[link[2]] {
			report.MissingEntries = append(report.MissingEntries, "execution "+link[0]+" missing PROPOSAL audit for "+link[2])
		}
	}

	report.Complete = len(report.MissingEntries) == 0
	return report, nil
}

func queryIDs(ctx context.Context, tx pgx.Tx, sqlQuery, runID string) ([]string, error) {
	rows, err := tx.Query(ctx, sqlQuery, runID)
	if err != nil {
		return nil, fmt.Errorf("audit: query completeness ids: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("audit: scan completeness id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func queryIDPairs(ctx context.Context, tx pgx.Tx, sqlQuery, runID string) ([][2]string, error) {
	rows, err := tx.Query(ctx, sqlQuery, runID)
	if err != nil {
		return nil, fmt.Errorf("audit: query completeness id pairs: %w", err)
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, fmt.Errorf("audit: scan completeness id pair: %w", err)
		}
		out = append(out, [2]string{a, b})
	}
	return out, rows.Err()
}

func queryExecutionLinks(ctx context.Context, tx pgx.Tx, runID string) ([][3]string, error) {
	rows, err := tx.Query(ctx, `SELECT execution_id, compliance_decision_id, proposal_id FROM executions WHERE run_id = $1 ORDER BY execution_id`, runID)
	if err != nil {
		return nil, fmt.Errorf("audit: query completeness executions: %w", err)
	}
	defer rows.Close()
	var out [][3]string
	for rows.Next() {
		var e, d, p string
		if err := rows.Scan(&e, &d, &p); err != nil {
			return nil, fmt.Errorf("audit: scan completeness execution: %w", err)
		}
		out = append(out, [3]string{e, d, p})
	}
	return out, rows.Err()
}

func queryEventsInTx(ctx context.Context, tx pgx.Tx, runID string) ([]AuditEvent, error) {
	rows, err := tx.Query(ctx, `
		SELECT event_seq, event_id, run_id, tick, client_id, stage,
		       proposal_id, decision_id, execution_id,
		       payload_json::text, prev_event_hash, event_hash, created_at
		FROM audit_events
		WHERE run_id = $1
		ORDER BY event_seq ASC`, runID)
	if err != nil {
		return nil, fmt.Errorf("audit: query run events: %w", err)
	}
	defer rows.Close()
	var events []AuditEvent
	for rows.Next() {
		ev, err := scanAuditEventRow(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	return events, rows.Err()
}

// ComputeEventHash computes the deterministic SHA-256 chain hash over an audit record's
// immutable identity, canonical payload JSON, and predecessor hash using length-prefixed framing.
func ComputeEventHash(
	seq int64,
	eventID string,
	runID string,
	tick int,
	clientID string,
	stage AuditStage,
	proposalID string,
	decisionID string,
	executionID string,
	canonicalPayload string,
	prevHash string,
) string {
	h := sha256.New()
	_, _ = io.WriteString(h, "pulse-audit-v1|")
	writeLenPrefixed(h, strconv.FormatInt(seq, 10))
	writeLenPrefixed(h, eventID)
	writeLenPrefixed(h, runID)
	writeLenPrefixed(h, strconv.Itoa(tick))
	writeLenPrefixed(h, clientID)
	writeLenPrefixed(h, string(stage))
	writeLenPrefixed(h, proposalID)
	writeLenPrefixed(h, decisionID)
	writeLenPrefixed(h, executionID)
	writeLenPrefixed(h, canonicalPayload)
	writeLenPrefixed(h, prevHash)
	return hex.EncodeToString(h.Sum(nil))
}

func writeLenPrefixed(w io.Writer, s string) {
	_, _ = io.WriteString(w, strconv.Itoa(len(s)))
	_, _ = io.WriteString(w, ":")
	_, _ = io.WriteString(w, s)
	_, _ = io.WriteString(w, "|")
}

// CanonicalPayloadJSON marshals v into sorted-key, whitespace-free canonical JSON.
func CanonicalPayloadJSON(v any) (string, error) {
	if v == nil {
		return "", errors.New("nil payload")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return canonicalizeJSONString(string(raw))
}

func canonicalizeJSONString(raw string) (string, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var node any
	if err := dec.Decode(&node); err != nil {
		return "", err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", errors.New("unexpected trailing JSON content")
	}
	var buf bytes.Buffer
	if err := writeCanonicalJSON(&buf, node); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func writeCanonicalJSON(buf *bytes.Buffer, node any) error {
	switch v := node.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if v {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		encoded, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(encoded)
	case json.Number:
		buf.WriteString(v.String())
	case []any:
		buf.WriteByte('[')
		for i, elem := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonicalJSON(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			keyBytes, err := json.Marshal(k)
			if err != nil {
				return err
			}
			buf.Write(keyBytes)
			buf.WriteByte(':')
			if err := writeCanonicalJSON(buf, v[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("unsupported JSON node type %T", node)
	}
	return nil
}

func generateAuditID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "aud-" + hex.EncodeToString(raw[:]), nil
}
