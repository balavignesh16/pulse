import React, { useState } from 'react';
import { formatINR, formatPct } from '../api/client';
import type { HoldingItem, ValuationPoint } from '../types';

export const NavTrajectoryChart: React.FC<{ valuations: ValuationPoint[] }> = ({ valuations }) => {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  if (valuations.length === 0) {
    return <div className="empty-chart">No valuation history recorded for this run yet.</div>;
  }

  const W = 680;
  const H = 220;
  const PAD = { top: 16, right: 20, bottom: 32, left: 76 };
  const plotW = W - PAD.left - PAD.right;
  const plotH = H - PAD.top - PAD.bottom;

  const navs = valuations.map((v) => Number(v.nav));
  const cashes = valuations.map((v) => Number(v.cash_balance));
  const minVal = Math.min(...navs, ...cashes) * 0.98;
  const maxVal = Math.max(...navs, ...cashes) * 1.02 || 1;
  const maxTick = Math.max(valuations[valuations.length - 1].tick, 1);

  const toX = (tick: number) => PAD.left + (tick / maxTick) * plotW;
  const toY = (val: number) => PAD.top + (1 - (val - minVal) / (maxVal - minVal || 1)) * plotH;

  const navPath = valuations
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${toX(v.tick).toFixed(1)},${toY(Number(v.nav)).toFixed(1)}`)
    .join(' ');
  const cashPath = valuations
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${toX(v.tick).toFixed(1)},${toY(Number(v.cash_balance)).toFixed(1)}`)
    .join(' ');

  const yTicks = [minVal, (minVal + maxVal) / 2, maxVal];
  const hovered = hoverIdx !== null ? valuations[hoverIdx] : null;

  return (
    <div className="chart-wrap">
      <div className="chart-header">
        <span className="chart-title">NAV &amp; Cash Balance Trajectory (INR)</span>
        <span className="chart-legend">
          <span className="legend-dot nav" /> Total NAV
          <span className="legend-dot cash" /> Cash Balance
        </span>
      </div>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        className="svg-chart"
        role="img"
        aria-label="Portfolio NAV and cash balance trajectory over simulation ticks"
        onMouseLeave={() => setHoverIdx(null)}
      >
        {yTicks.map((yt, idx) => (
          <g key={idx}>
            <line x1={PAD.left} x2={W - PAD.right} y1={toY(yt)} y2={toY(yt)} className="grid-line" />
            <text x={PAD.left - 8} y={toY(yt) + 4} textAnchor="end" className="axis-label">
              {`₹${(yt / 100000).toFixed(1)}L`}
            </text>
          </g>
        ))}
        <text x={PAD.left} y={H - 8} className="axis-label">
          Tick {valuations[0].tick}
        </text>
        <text x={W - PAD.right} y={H - 8} textAnchor="end" className="axis-label">
          Tick {valuations[valuations.length - 1].tick} (Month {Math.floor(valuations[valuations.length - 1].tick / 21) + 1})
        </text>
        <path d={cashPath} fill="none" stroke="#64748b" strokeWidth="1.5" strokeDasharray="4 3" />
        <path d={navPath} fill="none" stroke="#0f766e" strokeWidth="2.2" />
        {valuations.map((v, i) => (
          <circle
            key={v.tick}
            cx={toX(v.tick)}
            cy={toY(Number(v.nav))}
            r={hoverIdx === i ? 4.5 : 2}
            fill={hoverIdx === i ? '#0f766e' : 'transparent'}
            tabIndex={0}
            aria-label={`Tick ${v.tick}: NAV ${formatINR(v.nav)}`}
            onMouseEnter={() => setHoverIdx(i)}
            onFocus={() => setHoverIdx(i)}
          />
        ))}
      </svg>
      {hovered && (
        <div className="chart-tooltip" role="status">
          <strong>Tick {hovered.tick}</strong> · NAV: {formatINR(hovered.nav)} · Cash: {formatINR(hovered.cash_balance)} · Return:{' '}
          {formatPct(hovered.cumulative_return)} · Drawdown: {formatPct(hovered.current_drawdown)}
        </div>
      )}
    </div>
  );
};

export const DrawdownAndVolChart: React.FC<{
  valuations: ValuationPoint[];
  maxDrawdownLimit: string;
  maxVolLimit: string;
}> = ({ valuations, maxDrawdownLimit, maxVolLimit }) => {
  if (valuations.length === 0) {
    return <div className="empty-chart">No risk time-series recorded yet.</div>;
  }
  const W = 680;
  const H = 190;
  const PAD = { top: 16, right: 20, bottom: 28, left: 56 };
  const plotW = W - PAD.left - PAD.right;
  const plotH = H - PAD.top - PAD.bottom;

  const ddLim = Number(maxDrawdownLimit) || 0.25;
  const volLim = Number(maxVolLimit) || 0.25;
  const maxY = Math.max(
    ddLim * 1.1,
    volLim * 1.1,
    ...valuations.map((v) => Math.max(Number(v.current_drawdown), Number(v.annual_volatility))),
    0.05,
  );
  const maxTick = Math.max(valuations[valuations.length - 1].tick, 1);
  const toX = (tick: number) => PAD.left + (tick / maxTick) * plotW;
  const toY = (val: number) => PAD.top + (1 - val / maxY) * plotH;

  const ddPath = valuations
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${toX(v.tick).toFixed(1)},${toY(Number(v.current_drawdown)).toFixed(1)}`)
    .join(' ');
  const volPath = valuations
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${toX(v.tick).toFixed(1)},${toY(Number(v.annual_volatility)).toFixed(1)}`)
    .join(' ');

  return (
    <div className="chart-wrap">
      <div className="chart-header">
        <span className="chart-title">Realized Drawdown &amp; Annualized Volatility (%)</span>
        <span className="chart-legend">
          <span className="legend-dot dd" /> Drawdown (Limit {formatPct(ddLim, 1)})
          <span className="legend-dot vol" /> Volatility (Limit {formatPct(volLim, 1)})
        </span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} className="svg-chart" role="img" aria-label="Drawdown and volatility over ticks">
        {[0, maxY / 2, maxY].map((yt, idx) => (
          <g key={idx}>
            <line x1={PAD.left} x2={W - PAD.right} y1={toY(yt)} y2={toY(yt)} className="grid-line" />
            <text x={PAD.left - 6} y={toY(yt) + 4} textAnchor="end" className="axis-label">
              {`${(yt * 100).toFixed(1)}%`}
            </text>
          </g>
        ))}
        <line x1={PAD.left} x2={W - PAD.right} y1={toY(ddLim)} y2={toY(ddLim)} stroke="#dc2626" strokeWidth="1" strokeDasharray="5 3" />
        <path d={ddPath} fill="none" stroke="#b91c1c" strokeWidth="2" />
        <path d={volPath} fill="none" stroke="#1d4ed8" strokeWidth="1.8" />
        <text x={PAD.left} y={H - 6} className="axis-label">
          Tick {valuations[0].tick}
        </text>
        <text x={W - PAD.right} y={H - 6} textAnchor="end" className="axis-label">
          Tick {valuations[valuations.length - 1].tick}
        </text>
      </svg>
    </div>
  );
};

export const AllocationBars: React.FC<{ holdings: HoldingItem[] }> = ({ holdings }) => {
  if (holdings.length === 0) {
    return <div className="empty-chart">No holdings data available.</div>;
  }
  return (
    <div className="alloc-bars">
      {holdings.map((h) => {
        const cur = Math.min(100, Math.max(0, Number(h.current_weight) * 100));
        const tgt = Math.min(100, Math.max(0, Number(h.target_weight) * 100));
        return (
          <div key={h.asset_id} className="alloc-row">
            <div className="alloc-meta">
              <span className="mono">{h.asset_id}</span>
              <span className="mono muted">
                {cur.toFixed(2)}% vs target {tgt.toFixed(2)}%
              </span>
            </div>
            <div className="alloc-track">
              <div className="alloc-fill" style={{ width: `${cur}%` }} />
              <div className="alloc-target-marker" style={{ left: `${tgt}%` }} title={`Target ${tgt.toFixed(2)}%`} />
            </div>
          </div>
        );
      })}
    </div>
  );
};
