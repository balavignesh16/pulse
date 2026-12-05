import React from 'react';
import { formatINR, formatPct } from '../api/client';
import type { ClientSummary, RunSummary } from '../types';

interface Props {
  run: RunSummary | null;
  clients: ClientSummary[];
}

export const OverviewPanel: React.FC<Props> = ({ run, clients }) => {
  if (!run) {
    return (
      <section className="panel empty-state">
        <h2>No Simulation Selected</h2>
        <p className="muted">
          Start a 50-client × 24-month simulation above to inspect portfolio NAV trajectories, risk metrics, compliance rejections, executions, and the immutable audit chain.
        </p>
      </section>
    );
  }

  const totalNAV = clients.reduce((acc, c) => acc + Number(c.nav || 0), 0);
  const totalCash = clients.reduce((acc, c) => acc + Number(c.cash_balance || 0), 0);
  const avgReturn = clients.length > 0 ? clients.reduce((acc, c) => acc + Number(c.cumulative_return || 0), 0) / clients.length : 0;

  const tickDisplay = run.last_completed_tick >= 0 ? run.last_completed_tick : 0;
  const monthDisplay = Math.min(24, Math.floor(tickDisplay / 21) + 1);

  const summary = run.summary;
  const counts = run.live_counts;
  const proposals = summary?.total_proposals ?? counts?.proposals ?? 0;
  const approved = summary?.total_approved ?? counts?.approved ?? 0;
  const rejected = summary?.total_rejected ?? counts?.rejected ?? 0;
  const executions = summary?.total_executions ?? counts?.executions ?? 0;
  const fees = summary?.total_fees_inr ?? counts?.total_fees_inr ?? '0.00';
  const inv = summary?.invariants;

  return (
    <section className="panel" aria-label="Simulation Overview">
      <div className="panel-header">
        <div>
          <h2>Simulation Overview — <span className="mono">{run.run_id}</span></h2>
          <p className="muted">
            Scenario <span className="mono">{run.scenario_id}</span> · Seed <span className="mono">{run.seed}</span> · Profile{' '}
            <span className="mono">{run.regime_profile}</span> · Workers <span className="mono">{run.worker_count}</span>
          </p>
        </div>
        <span className={`badge status-${run.status.toLowerCase()}`}>{run.status}</span>
      </div>

      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-label">Progress (Tick / Month)</div>
          <div className="kpi-value mono">
            {tickDisplay} / {run.total_ticks} <span className="kpi-sub">(M{monthDisplay}/24)</span>
          </div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Managed Clients</div>
          <div className="kpi-value mono">{clients.length || summary?.client_count || 50}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Aggregate NAV</div>
          <div className="kpi-value mono">{formatINR(totalNAV)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Aggregate Cash</div>
          <div className="kpi-value mono">{formatINR(totalCash)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Mean Client Return</div>
          <div className={`kpi-value mono ${avgReturn >= 0 ? 'pos' : 'neg'}`}>{formatPct(avgReturn)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Total Fees Charged</div>
          <div className="kpi-value mono">{formatINR(fees)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Executions / Proposals</div>
          <div className="kpi-value mono">
            {executions} / {proposals}
          </div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Compliance Decisions</div>
          <div className="kpi-value mono">
            <span className="pos">{approved} OK</span> · <span className="neg">{rejected} REJ</span>
          </div>
        </div>
      </div>

      {inv && (
        <div className="invariants-strip" aria-label="Invariant Verification Status">
          <span className={`badge ${inv.all_satisfied ? 'ok' : 'fail'}`}>
            {inv.all_satisfied ? 'INV-01..INV-06 VERIFIED' : 'INVARIANT VIOLATION'}
          </span>
          <span className="mono muted">
            Approved-Only: {String(inv.inv01_approved_only)} · Zero Breaches: {String(inv.inv02_zero_post_trade_breaches)} · Idempotency:{' '}
            {String(inv.inv03_unique_idempotency)} · Conservation: {String(inv.inv04_ledger_conservation)} · Audit Head #{inv.audit_head_seq}
          </span>
        </div>
      )}
    </section>
  );
};
