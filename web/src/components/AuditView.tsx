import React from 'react';
import type { AuditResponse } from '../types';

interface Props {
  data: AuditResponse | null;
  loading: boolean;
  stageFilter: string;
  clientFilter: string;
  onStageFilter: (s: string) => void;
  onClientFilter: (c: string) => void;
  onPageChange: (offset: number) => void;
}

export const AuditView: React.FC<Props> = ({
  data,
  loading,
  stageFilter,
  clientFilter,
  onStageFilter,
  onClientFilter,
  onPageChange,
}) => {
  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const limit = data?.limit ?? 50;
  const offset = data?.offset ?? 0;
  const chain = data?.chain_verification;
  const comp = data?.completeness;

  return (
    <section className="panel" aria-label="Immutable Audit Trail">
      <div className="panel-header">
        <div>
          <h2>Immutable Audit Trail</h2>
          <p className="muted">SHA-256 hash-chained append-only event log ({total} events for run).</p>
        </div>
        <div className="inline-filters">
          <input
            type="text"
            placeholder="Filter client_id…"
            aria-label="Filter audit events by client ID"
            value={clientFilter}
            onChange={(e) => onClientFilter(e.target.value)}
          />
          <select aria-label="Filter audit events by stage" value={stageFilter} onChange={(e) => onStageFilter(e.target.value)}>
            <option value="">All Stages</option>
            <option value="PROPOSAL">PROPOSAL</option>
            <option value="RISK_ASSESSMENT">RISK_ASSESSMENT</option>
            <option value="COMPLIANCE_DECISION">COMPLIANCE_DECISION</option>
            <option value="EXECUTION">EXECUTION</option>
            <option value="EXECUTION_FAILURE">EXECUTION_FAILURE</option>
          </select>
        </div>
      </div>

      {data && (
        <div className="invariants-strip">
          <span className={`badge ${chain?.verified ? 'ok' : 'fail'}`}>
            HASH CHAIN: {chain?.verified ? 'VERIFIED' : 'FAILED'}
          </span>
          <span className={`badge ${comp?.complete ? 'ok' : 'fail'}`}>
            COMPLETENESS (INV-06): {comp?.complete ? 'COMPLETE' : 'INCOMPLETE'}
          </span>
          <span className="mono small muted">
            Head Seq #{chain?.head_seq} · Total Chain Events: {chain?.total_events} · Head Hash: {chain?.head_hash?.slice(0, 16)}…
          </span>
        </div>
      )}

      {loading ? (
        <div className="loading">Verifying hash chain &amp; loading audit events…</div>
      ) : items.length === 0 ? (
        <div className="empty-state">No audit events match the current filter.</div>
      ) : (
        <>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th className="num">Seq</th>
                  <th>Tick</th>
                  <th>Client</th>
                  <th>Stage</th>
                  <th>References</th>
                  <th>Event Hash</th>
                  <th>Timestamp</th>
                </tr>
              </thead>
              <tbody>
                {items.map((ev) => (
                  <tr key={ev.event_seq}>
                    <td className="num mono">#{ev.event_seq}</td>
                    <td className="mono">{ev.tick}</td>
                    <td className="mono">{ev.client_id}</td>
                    <td>
                      <span className="pill">{ev.stage}</span>
                    </td>
                    <td className="mono small muted">
                      {ev.proposal_id && <span>P:{ev.proposal_id} </span>}
                      {ev.decision_id && <span>D:{ev.decision_id} </span>}
                      {ev.execution_id && <span>E:{ev.execution_id}</span>}
                    </td>
                    <td className="mono small" title={ev.event_hash}>
                      {ev.event_hash.slice(0, 14)}…
                    </td>
                    <td className="mono small muted">{new Date(ev.created_at).toLocaleString()}</td>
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
