import React from 'react';
import { formatPct } from '../api/client';
import type { ClientDetailResponse, ClientSummary, DecisionItem } from '../types';
import { DrawdownAndVolChart } from './Charts';

interface Props {
  client: ClientSummary | null;
  detail: ClientDetailResponse | null;
  decisions: DecisionItem[];
}

export const RiskView: React.FC<Props> = ({ client, detail, decisions }) => {
  if (!client) {
    return <section className="panel empty-state">Select a client in the Portfolio tab or run a simulation to inspect risk telemetry.</section>;
  }

  const flagged = decisions.filter((d) => Array.isArray(d.risk_flags) && d.risk_flags.length > 0);

  return (
    <section className="panel" aria-label="Risk Assessment View">
      <div className="panel-header">
        <div>
          <h2>
            Risk Telemetry — <span className="mono">{client.client_id}</span> ({client.risk_profile})
          </h2>
          <p className="muted">
            Policy bounds: Max Equity {formatPct(client.max_equity_weight, 1)} · Min Cash {formatPct(client.min_cash_weight, 1)} · Max Single Asset{' '}
            {formatPct(client.max_single_asset_weight, 1)} · Max Drawdown {formatPct(client.max_drawdown_limit, 1)} · Max Vol{' '}
            {formatPct(client.max_annual_volatility, 1)}
          </p>
        </div>
      </div>

      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-label">Annualized Volatility</div>
          <div className="kpi-value mono">
            {client.volatility_available ? formatPct(client.annual_volatility) : 'Warmup (<2 ticks)'}
          </div>
          <div className="kpi-sub muted">Limit: {formatPct(client.max_annual_volatility)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Current Drawdown</div>
          <div className="kpi-value mono">{formatPct(client.current_drawdown)}</div>
          <div className="kpi-sub muted">Limit: {formatPct(client.max_drawdown_limit)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Equity Exposure</div>
          <div className="kpi-value mono">{formatPct(client.equity_weight)}</div>
          <div className="kpi-sub muted">Limit: {formatPct(client.max_equity_weight)}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">Cash / Bond / Gold</div>
          <div className="kpi-value mono">
            {formatPct(client.cash_weight, 1)} / {formatPct(client.bond_weight, 1)} / {formatPct(client.gold_weight, 1)}
          </div>
          <div className="kpi-sub muted">Min Cash: {formatPct(client.min_cash_weight, 1)}</div>
        </div>
      </div>

      {detail && (
        <DrawdownAndVolChart
          valuations={detail.valuations}
          maxDrawdownLimit={client.max_drawdown_limit}
          maxVolLimit={client.max_annual_volatility}
        />
      )}

      <h3>Triggered Risk Flags ({flagged.length} proposals)</h3>
      {flagged.length === 0 ? (
        <p className="muted">No risk flags recorded in the current decision page.</p>
      ) : (
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Tick</th>
                <th>Client</th>
                <th>Proposal</th>
                <th>Risk-Reducing</th>
                <th>Post-Breach</th>
                <th>Flags</th>
              </tr>
            </thead>
            <tbody>
              {flagged.map((d) => (
                <tr key={d.decision_id}>
                  <td className="mono">{d.tick}</td>
                  <td className="mono">{d.client_id}</td>
                  <td className="mono">
                    {d.side} {d.quantity} {d.asset_id}
                  </td>
                  <td>{d.is_risk_reducing ? 'Yes' : 'No'}</td>
                  <td>{d.post_trade_breached ? <span className="badge fail">BREACH</span> : 'No'}</td>
                  <td>
                    {d.risk_flags.map((f, idx) => (
                      <div key={idx} className="small">
                        <span className="mono">{f.code || f.Code}</span>: {f.message || f.Message}
                      </div>
                    ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
};
