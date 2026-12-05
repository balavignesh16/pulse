package execution

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
)

// ReconcileClientLedger verifies INV-01, INV-03, INV-04, and execution-to-audit parity
// for clientID starting from initialPortfolio inside a REPEATABLE READ read-only transaction.
//
// If any invariant violation is detected, the populated ReconciliationReport is returned alongside
// an error wrapping ErrReconciliationFailed.
func (e *Engine) ReconcileClientLedger(ctx context.Context, clientID string, initialPortfolio domain.Portfolio) (ReconciliationReport, error) {
	if err := e.ensureReady(ctx); err != nil {
		return ReconciliationReport{}, err
	}
	if strings.TrimSpace(clientID) == "" || initialPortfolio.ClientID != clientID {
		return ReconciliationReport{}, fmt.Errorf("%w: client_id mismatch between argument and initialPortfolio", ErrInvalidExecutionInput)
	}
	if err := initialPortfolio.Validate(); err != nil {
		return ReconciliationReport{}, fmt.Errorf("%w: invalid initialPortfolio: %v", ErrInvalidExecutionInput, err)
	}

	tx, err := e.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return ReconciliationReport{}, fmt.Errorf("execution: begin reconciliation tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	var (
		portfolioID string
		cashRaw     string
		liveVersion int64
	)
	err = tx.QueryRow(ctx,
		`SELECT portfolio_id, cash_balance::text, account_version FROM portfolios WHERE client_id = $1`,
		clientID,
	).Scan(&portfolioID, &cashRaw, &liveVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReconciliationReport{}, fmt.Errorf("%w: client_id=%s", ErrPortfolioNotFound, clientID)
	}
	if err != nil {
		return ReconciliationReport{}, fmt.Errorf("execution: query portfolio for reconciliation: %w", err)
	}

	liveCashAmt, err := parseRoundedDecimal(cashRaw, domain.ScaleMoney)
	if err != nil {
		return ReconciliationReport{}, err
	}

	livePositions, err := readPositionsMap(ctx, tx, portfolioID)
	if err != nil {
		return ReconciliationReport{}, err
	}

	const ledgerSQL = `
		SELECT e.execution_id, e.proposal_id, e.compliance_decision_id, e.idempotency_key,
		       e.tick, e.asset_id, e.side,
		       e.executed_qty::text, e.gross_notional::text, e.fee_charged::text,
		       e.account_version_before, e.account_version_after, e.status,
		       cd.verdict, cd.token_signature, cd.client_id, cd.proposal_id,
		       (ae.event_seq IS NOT NULL) AS has_audit
		FROM executions e
		JOIN compliance_decisions cd ON cd.decision_id = e.compliance_decision_id
		LEFT JOIN audit_events ae ON ae.execution_id = e.execution_id AND ae.stage = 'EXECUTION'
		WHERE e.client_id = $1
		ORDER BY e.account_version_before ASC, ae.event_seq ASC NULLS LAST, e.executed_at ASC, e.execution_id ASC`
	rows, err := tx.Query(ctx, ledgerSQL, clientID)
	if err != nil {
		return ReconciliationReport{}, fmt.Errorf("execution: query executions for reconciliation: %w", err)
	}
	defer rows.Close()

	report := ReconciliationReport{
		ClientID:           clientID,
		PortfolioID:        portfolioID,
		LiveAccountVersion: liveVersion,
		ExpectedCash:       domain.NewINR(domain.RoundMoney(initialPortfolio.Cash.Amount)),
		LiveCash:           domain.NewINR(liveCashAmt),
		TotalBuyNotional:   domain.NewINR(decimal.Zero),
		TotalSellNotional:  domain.NewINR(decimal.Zero),
		TotalFeesCharged:   domain.NewINR(decimal.Zero),
		ExpectedPositions:  initialQuantities(initialPortfolio),
		LivePositions:      livePositions,
		ApprovedLinksValid: true,
		IdempotencyUnique:  true,
		Violations:         make([]string, 0),
	}

	seenKeys := make(map[string]struct{})
	seenProps := make(map[string]struct{})
	seenExecIDs := make(map[string]struct{})
	expectedCash := report.ExpectedCash.Amount
	expectedPos := report.ExpectedPositions

	for rows.Next() {
		var (
			execID, propID, decID, idemKey string
			tick                           int
			assetRaw, sideRaw              string
			qtyRaw, grossRaw, feeRaw       string
			verBefore, verAfter            int64
			status, verdict, sig           string
			cdClientID, cdPropID           string
			hasAudit                       bool
		)
		if err := rows.Scan(
			&execID, &propID, &decID, &idemKey, &tick, &assetRaw, &sideRaw,
			&qtyRaw, &grossRaw, &feeRaw, &verBefore, &verAfter, &status,
			&verdict, &sig, &cdClientID, &cdPropID, &hasAudit,
		); err != nil {
			return ReconciliationReport{}, fmt.Errorf("execution: scan reconciliation row: %w", err)
		}

		report.ExecutionCount++

		if verdict != "APPROVED" || strings.TrimSpace(sig) == "" || cdClientID != clientID || cdPropID != propID {
			report.ApprovedLinksValid = false
			report.Violations = append(report.Violations, fmt.Sprintf("INV-01 violation on %s (verdict=%s sig_empty=%t)", execID, verdict, strings.TrimSpace(sig) == ""))
		}
		if status != string(StatusExecuted) || verAfter != verBefore+1 || verAfter > liveVersion {
			report.Violations = append(report.Violations, fmt.Sprintf("invalid execution version/status on %s (%d->%d live=%d status=%s)", execID, verBefore, verAfter, liveVersion, status))
		}
		if !hasAudit {
			report.Violations = append(report.Violations, fmt.Sprintf("INV-06 missing EXECUTION audit for %s", execID))
		}
		if _, dup := seenExecIDs[execID]; dup {
			report.Violations = append(report.Violations, fmt.Sprintf("INV-06 duplicate EXECUTION audit row for %s", execID))
		}
		seenExecIDs[execID] = struct{}{}

		if _, dup := seenKeys[idemKey]; dup {
			report.IdempotencyUnique = false
			report.Violations = append(report.Violations, "INV-03 duplicate idempotency_key "+idemKey)
		}
		seenKeys[idemKey] = struct{}{}
		if _, dup := seenProps[propID]; dup {
			report.IdempotencyUnique = false
			report.Violations = append(report.Violations, "INV-03 duplicate proposal_id "+propID)
		}
		seenProps[propID] = struct{}{}

		qty, err := parseRoundedDecimal(qtyRaw, domain.ScaleQuantity)
		if err != nil {
			return ReconciliationReport{}, err
		}
		gross, err := parseRoundedDecimal(grossRaw, domain.ScaleMoney)
		if err != nil {
			return ReconciliationReport{}, err
		}
		fee, err := parseRoundedDecimal(feeRaw, domain.ScaleMoney)
		if err != nil {
			return ReconciliationReport{}, err
		}

		aid := domain.AssetID(assetRaw)
		report.TotalFeesCharged.Amount = domain.RoundMoney(report.TotalFeesCharged.Amount.Add(fee))

		switch domain.TradeSide(sideRaw) {
		case domain.SideBuy:
			report.TotalBuyNotional.Amount = domain.RoundMoney(report.TotalBuyNotional.Amount.Add(gross))
			expectedCash = domain.RoundMoney(expectedCash.Sub(gross).Sub(fee))
			expectedPos[aid] = domain.RoundQuantity(expectedPos[aid].Add(qty))
		case domain.SideSell:
			report.TotalSellNotional.Amount = domain.RoundMoney(report.TotalSellNotional.Amount.Add(gross))
			expectedCash = domain.RoundMoney(expectedCash.Add(gross).Sub(fee))
			newQty := domain.RoundQuantity(expectedPos[aid].Sub(qty))
			if newQty.IsNegative() {
				report.Violations = append(report.Violations, fmt.Sprintf("negative interim holding for %s on %s", aid, execID))
			}
			if newQty.IsZero() {
				delete(expectedPos, aid)
			} else {
				expectedPos[aid] = newQty
			}
		default:
			report.Violations = append(report.Violations, fmt.Sprintf("unknown execution side %q on %s", sideRaw, execID))
		}
		if expectedCash.IsNegative() {
			report.Violations = append(report.Violations, fmt.Sprintf("negative interim cash on %s: %s", execID, expectedCash.StringFixed(domain.ScaleMoney)))
		}
	}
	if err := rows.Err(); err != nil {
		return ReconciliationReport{}, fmt.Errorf("execution: iterate reconciliation rows: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ReconciliationReport{}, fmt.Errorf("execution: commit reconciliation tx: %w", err)
	}

	report.ExpectedCash = domain.NewINR(expectedCash)
	report.CashConserved = expectedCash.Equal(liveCashAmt)
	if !report.CashConserved {
		report.Violations = append(report.Violations, fmt.Sprintf("INV-04 cash mismatch: expected=%s live=%s", expectedCash.StringFixed(domain.ScaleMoney), liveCashAmt.StringFixed(domain.ScaleMoney)))
	}
	report.PositionsConserved = positionsEqual(expectedPos, livePositions)
	if !report.PositionsConserved {
		report.Violations = append(report.Violations, "INV-04 positions mismatch between ledger replay and live table")
	}

	report.Reconciled = len(report.Violations) == 0 &&
		report.ApprovedLinksValid &&
		report.IdempotencyUnique &&
		report.CashConserved &&
		report.PositionsConserved
	if !report.Reconciled {
		return report, fmt.Errorf("%w: %s", ErrReconciliationFailed, strings.Join(report.Violations, "; "))
	}
	return report, nil
}

func readPositionsMap(ctx context.Context, tx pgx.Tx, portfolioID string) (map[domain.AssetID]decimal.Decimal, error) {
	rows, err := tx.Query(ctx, `SELECT asset_id, quantity::text FROM positions WHERE portfolio_id = $1`, portfolioID)
	if err != nil {
		return nil, fmt.Errorf("execution: read positions map: %w", err)
	}
	defer rows.Close()

	out := make(map[domain.AssetID]decimal.Decimal)
	for rows.Next() {
		var aidRaw, qtyRaw string
		if err := rows.Scan(&aidRaw, &qtyRaw); err != nil {
			return nil, fmt.Errorf("execution: scan position map row: %w", err)
		}
		qty, err := parseRoundedDecimal(qtyRaw, domain.ScaleQuantity)
		if err != nil {
			return nil, err
		}
		if !qty.IsZero() {
			out[domain.AssetID(aidRaw)] = qty
		}
	}
	return out, rows.Err()
}

func initialQuantities(p domain.Portfolio) map[domain.AssetID]decimal.Decimal {
	out := make(map[domain.AssetID]decimal.Decimal, len(p.Positions))
	for aid, pos := range p.Positions {
		q := domain.RoundQuantity(pos.Quantity)
		if !q.IsZero() {
			out[aid] = q
		}
	}
	return out
}

func positionsEqual(a, b map[domain.AssetID]decimal.Decimal) bool {
	for k, va := range a {
		if va.IsZero() {
			continue
		}
		vb, ok := b[k]
		if !ok || !va.Equal(vb) {
			return false
		}
	}
	for k, vb := range b {
		if vb.IsZero() {
			continue
		}
		va, ok := a[k]
		if !ok || !vb.Equal(va) {
			return false
		}
	}
	return true
}
