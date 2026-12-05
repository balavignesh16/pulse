import React from 'react';
import { formatINR } from '../api/client';
import type { ExecutionsResponse } from '../types';

interface Props {
  data: ExecutionsResponse | null;
  loading: boolean;
  clientFilter: string;
  onClientFilter: (c: string) => void;
  onPageChange: (offset: number) => void;
}

export const ExecutionView: React.FC<Props> = ({ data, loading, clientFilter, onClientFilter, onPageChange }) => {
  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const limit = data?.limit ?? 50;
  const offset = data?.offset ?? 0;

  return (
    <section className="panel" aria-label="Execution History">
      <div className="panel-header">
        <div>
          <h2>Execution Ledger</h2>
          <p className="muted">Atomic PostgreSQL settlements ({total} total executions).</p>
        </div>
        <div className="inline-filters">
          <input
            type="text"
            placeholder="Filter client_id…"
            aria-label="Filter executions by client ID"
            value={clientFilter}
            onChange={(e) => onClientFilter(e.target.value)}
          />
        </div>
      </div>

      {loading ? (
        <div className="loading">Loading execution ledger…</div>
      ) : items.length === 0 ? (
        <div className="empty-state">No executions recorded for this filter.</div>
      ) : (
        <>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Tick</th>
                  <th>Client</th>
                  <th>Side / Asset</th>
                  <th className="num">Qty</th>
                  <th className="num">Price</th>
                  <th className="num">Notional</th>
                  <th className="num">Fee</th>
                  <th className="num">Cash Before → After</th>
                  <th className="num">Version</th>
                  <th>Status</th>
                </tr>
              </thead>
              <tbody>
                {items.map((ex) => (
                  <tr key={ex.execution_id}>
                    <td className="mono">{ex.tick}</td>
                    <td className="mono">{ex.client_id}</td>
                    <td className="mono">
                      <span className={ex.side === 'BUY' ? 'pos' : 'neg'}>{ex.side}</span> {ex.asset_id}
                    </td>
                    <td className="num mono">{ex.executed_qty}</td>
                    <td className="num mono">{formatINR(ex.executed_price)}</td>
                    <td className="num mono">{formatINR(ex.gross_notional)}</td>
                    <td className="num mono">{formatINR(ex.fee_charged)}</td>
                    <td className="num mono small">
                      {formatINR(ex.cash_before)} → {formatINR(ex.cash_after)}
                    </td>
                    <td className="num mono">
                      v{ex.account_version_before}→v{ex.account_version_after}
                    </td>
                    <td>
                      <span className="badge ok">{ex.status}</span>
                    </td>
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
