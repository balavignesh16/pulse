import React, { useState } from 'react';
import type { APIHealth, RunSummary, StartRunInput } from '../types';

interface Props {
  health: APIHealth | null;
  runs: RunSummary[];
  selectedRunId: string;
  onSelectRun: (runId: string) => void;
  onStartRun: (input: StartRunInput) => Promise<void>;
  onCancelRun: (runId: string) => Promise<void>;
  onResumeRun: (runId: string) => Promise<void>;
  busyAction: string | null;
}

export const SimulationControls: React.FC<Props> = ({
  health,
  runs,
  selectedRunId,
  onSelectRun,
  onStartRun,
  onCancelRun,
  onResumeRun,
  busyAction,
}) => {
  const [regime, setRegime] = useState<string>('full-cycle');
  const [ticks, setTicks] = useState<number>(504);
  const [workers, setWorkers] = useState<number>(4);
  const [seed, setSeed] = useState<number>(20261204);
  const [scenarioId, setScenarioId] = useState<string>('PULSE-50x504');

  const selectedRun = runs.find((r) => r.run_id === selectedRunId) ?? null;
  const simConfigured = health?.simulation_configured ?? false;
  const activeRunId = health?.active_run_id || runs.find((r) => r.status === 'RUNNING')?.run_id || '';
  const hasActiveRun = activeRunId !== '';

  const canStart = simConfigured && !hasActiveRun && busyAction === null;
  const canCancel = Boolean(selectedRun && selectedRun.status === 'RUNNING' && activeRunId === selectedRun.run_id && busyAction === null);
  const canResume = Boolean(
    simConfigured && !hasActiveRun && selectedRun && (selectedRun.status === 'ABORTED' || selectedRun.status === 'FAILED') && busyAction === null,
  );

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!canStart) return;
    await onStartRun({
      scenario_id: scenarioId.trim() || 'PULSE-50x504',
      seed: Number(seed) || 20261204,
      regime_profile: regime,
      total_ticks: Number(ticks) || 504,
      worker_count: Number(workers) || 4,
    });
  };

  return (
    <section className="panel controls-panel" aria-label="Simulation Controls">
      <div className="panel-header">
        <div>
          <h2>Simulation Controls</h2>
          <p className="muted">
            Single-writer deterministic coordinator (no simultaneous simulation runs permitted).
          </p>
        </div>
        <div className="run-selector">
          <label htmlFor="run-select">Active / Historical Run</label>
          <select
            id="run-select"
            value={selectedRunId}
            onChange={(e) => onSelectRun(e.target.value)}
            disabled={runs.length === 0}
          >
            {runs.length === 0 ? (
              <option value="">No simulation runs in PostgreSQL yet</option>
            ) : (
              runs.map((r) => (
                <option key={r.run_id} value={r.run_id}>
                  {r.run_id} — {r.status} ({r.regime_profile}, {r.last_completed_tick}/{r.total_ticks} ticks)
                </option>
              ))
            )}
          </select>
        </div>
      </div>

      <form className="controls-form" onSubmit={handleSubmit}>
        <div className="field">
          <label htmlFor="ctrl-regime">Regime Profile</label>
          <select id="ctrl-regime" value={regime} onChange={(e) => setRegime(e.target.value)} disabled={!canStart}>
            <option value="full-cycle">full-cycle (Normal→Whipsaw→Crash→Recovery)</option>
            <option value="markov">markov (Semi-Markov Switching)</option>
            <option value="normal">normal</option>
            <option value="whipsaw">whipsaw</option>
            <option value="crash">crash</option>
          </select>
        </div>
        <div className="field">
          <label htmlFor="ctrl-ticks">Horizon Ticks</label>
          <input
            id="ctrl-ticks"
            type="number"
            min={1}
            max={5040}
            value={ticks}
            onChange={(e) => setTicks(Number(e.target.value))}
            disabled={!canStart}
          />
        </div>
        <div className="field">
          <label htmlFor="ctrl-workers">Workers</label>
          <input
            id="ctrl-workers"
            type="number"
            min={1}
            max={32}
            value={workers}
            onChange={(e) => setWorkers(Number(e.target.value))}
            disabled={!canStart}
          />
        </div>
        <div className="field">
          <label htmlFor="ctrl-seed">PRNG Seed</label>
          <input
            id="ctrl-seed"
            type="number"
            min={1}
            value={seed}
            onChange={(e) => setSeed(Number(e.target.value))}
            disabled={!canStart}
          />
        </div>
        <div className="field">
          <label htmlFor="ctrl-scenario">Scenario ID</label>
          <input
            id="ctrl-scenario"
            type="text"
            value={scenarioId}
            onChange={(e) => setScenarioId(e.target.value)}
            disabled={!canStart}
          />
        </div>
        <div className="control-actions">
          <button
            type="submit"
            className="btn primary"
            disabled={!canStart}
            title={
              !simConfigured
                ? 'Requires connected PostgreSQL and PULSE_COMPLIANCE_HMAC_KEY (>=16 bytes)'
                : hasActiveRun
                  ? `Run ${activeRunId} is currently active`
                  : 'Start deterministic simulation'
            }
          >
            {busyAction === 'start' ? 'Starting…' : 'Start Simulation'}
          </button>
          <button
            type="button"
            className="btn danger"
            disabled={!canCancel}
            onClick={() => selectedRun && onCancelRun(selectedRun.run_id)}
            title={
              canCancel
                ? 'Cancel active simulation (transitions to ABORTED for later resume)'
                : 'Enabled only while a simulation started by this server is RUNNING'
            }
          >
            {busyAction === 'cancel' ? 'Cancelling…' : 'Cancel / Pause (Abort)'}
          </button>
          <button
            type="button"
            className="btn secondary"
            disabled={!canResume}
            onClick={() => selectedRun && onResumeRun(selectedRun.run_id)}
            title={
              canResume
                ? 'Resume ABORTED or FAILED run from last_completed_tick + 1'
                : 'Enabled when selected run is ABORTED or FAILED and no run is active'
            }
          >
            {busyAction === 'resume' ? 'Resuming…' : 'Resume Run'}
          </button>
        </div>
      </form>

      {!simConfigured && (
        <p className="notice warning">
          Simulation execution is disabled: PostgreSQL or <code>PULSE_COMPLIANCE_HMAC_KEY</code> (&ge;16 bytes) is not configured on the backend.
        </p>
      )}
    </section>
  );
};
