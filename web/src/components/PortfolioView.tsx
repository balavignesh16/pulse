import React, { useMemo, useState } from 'react';
import { formatINR, formatPct } from '../api/client';
import type { ClientDetailResponse, ClientSummary } from '../types';
import { AllocationBars, NavTrajectoryChart } from './Charts';

interface Props {
  clients: ClientSummary[];
  selectedClientId: string;
  onSelectClient: (clientId: string) => void;
  detail: ClientDetailResponse | null;
  loadingDetail: boolean;
}

export const PortfolioView: React.FC<Props> = ({
  clients,
  selectedClientId,
  onSelectClient,
  detail,
  loadingDetail,
}) => {
  const [tierFilter, setTierFilter] = useState<string>('ALL');
  const [search, setSearch] = useState<string>('');

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return clients.filter((c) => {
      if (tierFilter !== 'ALL' && c.risk_profile !== tierFilter) return false;
      if (q && !c.client_id.toLowerCase().includes(q) && !c.name.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [clients, tierFilter, search]);

  const selected = clients.find((c) => c.client_id === selectedClientId) ?? null;

  return (
    <div className="split-view">
      <section className="panel client-list-panel" aria-label="Client Accounts">
        <div className="panel-header compact">
          <h3>Clients ({filtered.length})</h3>
          <div className="inline-filters">
            <input
              type="search"
              placeholder="Search client ID/name…"
              aria-label="Search clients"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
            <select aria-label="Filter by risk tier" value={tierFilter} onChange={(e) => setTierFilter(e.target.value)}>
              <option value="ALL">All Tiers</option>
              <option value="CONSERVATIVE">Conservative</option>
              <option value="MODERATE">Moderate</option>
              <option value="BALANCED">Balanced</option>
              <option value="GROWTH">Growth</option>
              <option value="AGGRESSIVE">Aggressive</option>
            </select>
          </div>
        </div>
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Client</th>
                <th>Tier</th>
                <th className="num">NAV</th>
                <th className="num">Return</th>
                <th className="num">Execs / Rej</th>
              </tr>
            </thead>
            <tbody>
              {filtered.map((c) => (
                <tr
                  key={c.client_id}
                  className={c.client_id === selectedClientId ? 'selected-row' : ''}
                  onClick={() => onSelectClient(c.client_id)}
                  tabIndex={0}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      onSelectClient(c.client_id);
                    }
                  }}
                >
                  <td>
                    <div className="mono">{c.client_id}</div>
                    <div className="muted small">{c.name}</div>
                  </td>
                  <td>
                    <span className="pill">{c.risk_profile}</span>
                  </td>
                  <td className="num mono">{formatINR(c.nav)}</td>
                  <td className={`num mono ${Number(c.cumulative_return) >= 0 ? 'pos' : 'neg'}`}>
                    {formatPct(c.cumulative_return)}
                  </td>
                  <td className="num mono">
                    {c.execution_count} / {c.rejected_count}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <section className="panel client-detail-panel" aria-label="Selected Client Portfolio">
        {!selected ? (
          <div className="empty-state">Select a client account to inspect holdings and performance.</div>
        ) : (
          <>
            <div className="panel-header">
              <div>
                <h3>
                  <span className="mono">{selected.client_id}</span> — {selected.name}
                </h3>
                <p className="muted">
                  Objective: {selected.objective} · Risk Tier: {selected.risk_profile} · Account Version:{' '}
                  <span className="mono">v{selected.account_version}</span>
                </p>
              </div>
              <div className="mono right-metrics">
                <div>NAV: {formatINR(selected.nav)}</div>
                <div className="muted small">Cash: {formatINR(selected.cash_balance)}</div>
              </div>
            </div>

            {loadingDetail ? (
              <div className="loading">Loading portfolio trajectory &amp; holdings…</div>
            ) : detail ? (
              <>
                <NavTrajectoryChart valuations={detail.valuations} />
                <h4>Current Holdings &amp; Target Allocation</h4>
                <AllocationBars holdings={detail.holdings} />
                <div className="table-scroll">
                  <table className="data-table">
                    <thead>
                      <tr>
                        <th>Asset</th>
                        <th>Category</th>
                        <th className="num">Quantity</th>
                        <th className="num">Latest Price</th>
                        <th className="num">Market Value</th>
                        <th className="num">Weight / Target</th>
                      </tr>
                    </thead>
                    <tbody>
                      {detail.holdings.map((h) => {
                        const restricted = detail.restricted_assets.includes(h.asset_id);
                        return (
                          <tr key={h.asset_id}>
                            <td className="mono">
                              {h.asset_id} {restricted && <span className="badge fail">RESTRICTED</span>}
                            </td>
                            <td>{h.category}</td>
                            <td className="num mono">{h.quantity}</td>
                            <td className="num mono">{formatINR(h.latest_price)}</td>
                            <td className="num mono">{formatINR(h.market_value)}</td>
                            <td className="num mono">
                              {formatPct(h.current_weight)} / {formatPct(h.target_weight)}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              </>
            ) : (
              <div className="empty-state">No detail loaded.</div>
            )}
          </>
        )}
      </section>
    </div>
  );
};
