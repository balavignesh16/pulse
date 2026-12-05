import React from 'react';
import { formatINR } from '../api/client';
import type { DecisionsResponse } from '../types';

interface Props {
  data: DecisionsResponse | null;
  loading: boolean;
  verdictFilter: string;
  clientFilter: string;
  onVerdictFilter: (v: string) => void;
  onClientFilter: (c: string) => void;
  onPageChange: (offset: number) => void;
}

export const ComplianceView: React.FC<Props> = ({
  data,
  loading,
  verdictFilter,
  clientFilter,
  onVerdictFilter,
  onClientFilter,
  onPageChange,
}) => {
  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const limit = data?.limit ?? 50;
  const offset = data?.offset ?? 0;

  return (
    <section className="panel" aria-label="Compliance Decisions">
      <div className="panel-header">
        <div>
          <h2>Compliance Decisions</h2>
          <p className="muted">
            Independent rule engine verdicts: <strong className="pos">{data?.approved_count ?? 0} APPROVED</strong> ·{' '}
            <strong className="neg">{data?.rejected_count ?? 0} REJECTED</strong> (showing {items.length} of {total})
          </p>
        </div>
        <div className="inline-filters">
          <input
            type="text"
            placeholder="Filter client_id (e.g. CLIENT-001)"
            aria-label="Filter decisions by client ID"
            value={clientFilter}
            onChange={(e) => onClientFilter(e.target.value)}
          />
          <select aria-label="Filter decisions by verdict" value={verdictFilter} onChange={(e) => onVerdictFilter(e.target.value)}>
            <option value="">All Verdicts</option>
            <option value="APPROVED">APPROVED</option>
            <option value="REJECTED">REJECTED</option>
          </select>
        </div>
      </div>

      {loading ? (
        <div className="loading">Loading compliance decisions…</div>
      ) : items.length === 0 ? (
        <div className="empty-state">No compliance decisions match the current filters.</div>
      ) : (
        <>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Tick</th>
                  <th>Client</th>
                  <th>Trade Proposal</th>
                  <th>Verdict</th>
                  <th>Violated Rules &amp; Explanation</th>
                  <th>Rationale</th>
                </tr>
              </thead>
              <tbody>
                {items.map((d) => (
                  <tr key={d.decision_id}>
                    <td className="mono">{d.tick}</td>
                    <td className="mono">{d.client_id}</td>
                    <td className="mono">
                      {d.side} {d.quantity} {d.asset_id} @ {formatINR(d.reference_price)}
                    </td>
                    <td>
                      <span className={`badge ${d.verdict === 'APPROVED' ? 'ok' : 'fail'}`}>{d.verdict}</span>
                    </td>
                    <td>
                      {d.violated_rules && d.violated_rules.length > 0 ? (
                        d.violated_rules.map((vr, idx) => (
                          <div key={idx} className="small">
                            <span className="mono neg">{vr.rule_code || vr.RuleCode}</span>: {vr.message || vr.Message}
                          </div>
                        ))
                      ) : (
                        <span className="muted small">All rules satisfied (HMAC-signed token)</span>
                      )}
                    </td>
                    <td className="small muted">{d.rationale}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="pagination">
            <button type="button" className="btn secondary" disabled={offset === 0} onClick={() => onPageChange(Math.max(0, offset - limit))}>
              Previous
            </button>
            <span className="mono muted">
              Offset {offset} · Page {Math.floor(offset / limit) + 1} of {Math.max(1, Math.ceil(total / limit))}
            </span>
            <button type="button" className="btn secondary" disabled={offset + limit >= total} onClick={() => onPageChange(offset + limit)}>
              Next
            </button>
          </div>
        </>
      )}
    </section>
  );
};
