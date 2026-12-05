package simulation

import (
	"context"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/storage/postgres"
)

// VerifyRunInvariants verifies INV-01, INV-02, INV-03, INV-04, and INV-06 across PostgreSQL
// tables and audit logs for runID, returning an InvariantReport and ClientMetricSummary slice.
func (c *Coordinator) VerifyRunInvariants(
	ctx context.Context,
	runID string,
	initialClients []postgres.LoadedClientState,
	initialOverrides map[string]domain.Portfolio,
) (InvariantReport, []ClientMetricSummary, error) {
	if ctx == nil {
		return InvariantReport{}, nil, ErrNilContext
	}
	if err := c.ensureReady(); err != nil {
		return InvariantReport{}, nil, err
	}

	report := InvariantReport{
		INV01ApprovedOnly:          true,
		INV02ZeroPostTradeBreaches: true,
		INV03UniqueIdempotency:     true,
		INV04LedgerConservation:    true,
		Violations:                 make([]string, 0),
	}

	// 1. Audit hash chain & stage completeness (INV-06).
	chainRep, err := c.audit.VerifyChainIntegrity(ctx)
	if err != nil || !chainRep.Verified {
		report.Violations = append(report.Violations, fmt.Sprintf("INV-06 VerifyChainIntegrity failed: %v", err))
	} else {
		report.INV06AuditChainVerified = true
		report.AuditHeadSeq = chainRep.HeadSeq
		report.AuditHeadHash = chainRep.HeadHash
	}

	compRep, err := c.audit.VerifyAuditCompleteness(ctx, runID)
	if err != nil || !compRep.Complete {
		report.Violations = append(report.Violations, fmt.Sprintf("INV-06 VerifyAuditCompleteness failed: missing=%v err=%v", compRep.MissingEntries, err))
	} else {
		report.INV06AuditComplete = true
	}

	inv06, err := c.simRepo.CheckRunINV06Parity(ctx, runID)
	if err != nil {
		report.Violations = append(report.Violations, fmt.Sprintf("INV-06 SQL parity query failed: %v", err))
	} else if !inv06.Satisfied {
		report.Violations = append(report.Violations, fmt.Sprintf(
			"INV-06 outcome parity failed: orphanedApproved=%d rejectedWithExec=%d proposalsMissingDec=%d rejectedMissingRules=%d",
			inv06.OrphanedApprovedCount, inv06.RejectedWithExecCount, inv06.ProposalsMissingDec, inv06.RejectedMissingRules,
		))
	} else {
		report.INV06OutcomeParity = true
	}

	// 2. Explicit INV-02 check: zero restricted-asset executions, zero equity-ceiling BUY
	// breaches, and zero cash-floor BUY breaches on settled ticks.
	var inv02Breaches int
	if err := c.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM executions e
			 JOIN client_restricted_assets cra ON cra.client_id = e.client_id AND cra.asset_id = e.asset_id
			 WHERE e.run_id = $1)
			+
			(SELECT COUNT(*) FROM executions e
			 JOIN assets a ON a.asset_id = e.asset_id
			 JOIN clients c ON c.client_id = e.client_id
			 JOIN portfolio_valuations pv ON pv.run_id = e.run_id AND pv.tick = e.tick AND pv.client_id = e.client_id
			 WHERE e.run_id = $1 AND e.side = 'BUY' AND a.category = 'EQUITY'
			   AND pv.equity_weight > c.max_equity_weight + 0.000100)
			+
			(SELECT COUNT(*) FROM executions e
			 JOIN clients c ON c.client_id = e.client_id
			 JOIN portfolio_valuations pv ON pv.run_id = e.run_id AND pv.tick = e.tick AND pv.client_id = e.client_id
			 WHERE e.run_id = $1 AND e.side = 'BUY'
			   AND pv.cash_weight < c.min_cash_weight - 0.000100)`,
		runID,
	).Scan(&inv02Breaches); err != nil {
		report.INV02ZeroPostTradeBreaches = false
		report.Violations = append(report.Violations, fmt.Sprintf("INV-02 check failed: %v", err))
	} else if inv02Breaches > 0 {
		report.INV02ZeroPostTradeBreaches = false
		report.Violations = append(report.Violations, fmt.Sprintf("INV-02 violation: %d restricted/equity/cash-floor execution breaches", inv02Breaches))
	}

	// 3. Per-client ledger reconciliation (INV-01, INV-03, INV-04) & ending metrics.
	perClientStats, err := queryPerClientLifecycleCounts(ctx, c, runID)
	if err != nil {
		return report, nil, err
	}

	clientSummaries := make([]ClientMetricSummary, 0, len(initialClients))
	for _, cs := range initialClients {
		initPort := cs.Portfolio
		if override, ok := initialOverrides[cs.Client.ID]; ok {
			initPort = override
		}
		recRep, recErr := c.exec.ReconcileClientLedger(ctx, cs.Client.ID, initPort)
		if recErr != nil || !recRep.Reconciled {
			if !recRep.ApprovedLinksValid {
				report.INV01ApprovedOnly = false
			}
			if !recRep.IdempotencyUnique {
				report.INV03UniqueIdempotency = false
			}
			if !recRep.CashConserved || !recRep.PositionsConserved {
				report.INV04LedgerConservation = false
			}
			report.Violations = append(report.Violations, fmt.Sprintf("reconcile %s failed: %v", cs.Client.ID, recErr))
		}

		// INV-02 check: verify no executed trade corresponds to a post-trade breach or rejected compliance state.
		metrics, mErr := loadClientEndMetrics(ctx, c, runID, cs.Client.ID)
		if mErr != nil {
			report.Violations = append(report.Violations, fmt.Sprintf("load end metrics %s: %v", cs.Client.ID, mErr))
		}

		st := perClientStats[cs.Client.ID]
		clientSummaries = append(clientSummaries, ClientMetricSummary{
			ClientID:         cs.Client.ID,
			RiskProfile:      string(cs.Client.RiskProfile),
			AccountVersion:   recRep.LiveAccountVersion,
			InitialNAV:       metrics.initialNAV,
			FinalNAV:         metrics.finalNAV,
			FinalCash:        recRep.LiveCash.Amount,
			CumulativeReturn: metrics.cumReturn,
			AnnualVolatility: metrics.annualVol,
			MaxDrawdown:      metrics.maxDrawdown,
			ProposalCount:    st.proposals,
			ApprovedCount:    st.approved,
			RejectedCount:    st.rejected,
			ExecutionCount:   st.executions,
			TotalFeesCharged: recRep.TotalFeesCharged.Amount,
		})
	}

	report.AllSatisfied = len(report.Violations) == 0 &&
		report.INV01ApprovedOnly &&
		report.INV02ZeroPostTradeBreaches &&
		report.INV03UniqueIdempotency &&
		report.INV04LedgerConservation &&
		report.INV06AuditChainVerified &&
		report.INV06AuditComplete &&
		report.INV06OutcomeParity

	if !report.AllSatisfied {
		return report, clientSummaries, fmt.Errorf("%w: %s", ErrInvariantViolation, strings.Join(report.Violations, "; "))
	}
	return report, clientSummaries, nil
}

type clientLifecycleCounts struct {
	proposals  int
	approved   int
	rejected   int
	executions int
}

func queryPerClientLifecycleCounts(ctx context.Context, c *Coordinator, runID string) (map[string]clientLifecycleCounts, error) {
	out := make(map[string]clientLifecycleCounts)
	rows, err := c.pool.Query(ctx, `
		SELECT c.client_id,
		       COALESCE((SELECT COUNT(*) FROM trade_proposals tp WHERE tp.run_id = $1 AND tp.client_id = c.client_id), 0),
		       COALESCE((SELECT COUNT(*) FROM compliance_decisions cd WHERE cd.run_id = $1 AND cd.client_id = c.client_id AND cd.verdict = 'APPROVED'), 0),
		       COALESCE((SELECT COUNT(*) FROM compliance_decisions cd WHERE cd.run_id = $1 AND cd.client_id = c.client_id AND cd.verdict = 'REJECTED'), 0),
		       COALESCE((SELECT COUNT(*) FROM executions e WHERE e.run_id = $1 AND e.client_id = c.client_id), 0)
		FROM clients c`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid string
		var cnt clientLifecycleCounts
		if err := rows.Scan(&cid, &cnt.proposals, &cnt.approved, &cnt.rejected, &cnt.executions); err != nil {
			return nil, err
		}
		out[cid] = cnt
	}
	return out, rows.Err()
}

type clientEndMetrics struct {
	initialNAV  decimal.Decimal
	finalNAV    decimal.Decimal
	cumReturn   decimal.Decimal
	annualVol   decimal.Decimal
	maxDrawdown decimal.Decimal
}

func loadClientEndMetrics(ctx context.Context, c *Coordinator, runID, clientID string) (clientEndMetrics, error) {
	var m clientEndMetrics
	var initStr, finalStr, retStr, volStr, ddStr string
	err := c.pool.QueryRow(ctx, `
		SELECT
			COALESCE((SELECT nav::text FROM portfolio_valuations WHERE run_id = $1 AND client_id = $2 ORDER BY tick ASC LIMIT 1), '0.00'),
			COALESCE((SELECT nav::text FROM portfolio_valuations WHERE run_id = $1 AND client_id = $2 ORDER BY tick DESC LIMIT 1), '0.00'),
			COALESCE((SELECT cumulative_return::text FROM portfolio_valuations WHERE run_id = $1 AND client_id = $2 ORDER BY tick DESC LIMIT 1), '0.00000000'),
			COALESCE((SELECT annual_volatility::text FROM portfolio_valuations WHERE run_id = $1 AND client_id = $2 ORDER BY tick DESC LIMIT 1), '0.00000000'),
			COALESCE((SELECT MAX(current_drawdown)::text FROM portfolio_valuations WHERE run_id = $1 AND client_id = $2), '0.00000000')`,
		runID, clientID,
	).Scan(&initStr, &finalStr, &retStr, &volStr, &ddStr)
	if err != nil {
		return m, err
	}
	m.initialNAV = domain.RoundMoney(decimal.RequireFromString(initStr))
	m.finalNAV = domain.RoundMoney(decimal.RequireFromString(finalStr))
	m.cumReturn = domain.RoundMetric(decimal.RequireFromString(retStr))
	m.annualVol = domain.RoundMetric(decimal.RequireFromString(volStr))
	m.maxDrawdown = domain.RoundMetric(decimal.RequireFromString(ddStr))
	return m, nil
}
