import React, { useCallback, useEffect, useState } from 'react';
import {
  cancelRun,
  fetchHealth,
  getRun,
  getRunClient,
  listRunAudit,
  listRunClients,
  listRunDecisions,
  listRunExecutions,
  listRuns,
  resumeRun,
  startRun,
} from './api/client';
import { AuditView } from './components/AuditView';
import { ComplianceView } from './components/ComplianceView';
import { ExecutionView } from './components/ExecutionView';
import { OverviewPanel } from './components/OverviewPanel';
import { PortfolioView } from './components/PortfolioView';
import { RiskView } from './components/RiskView';
import { SimulationControls } from './components/SimulationControls';
import type {
  APIHealth,
  AuditResponse,
  ClientDetailResponse,
  ClientSummary,
  DecisionsResponse,
  ExecutionsResponse,
  RunSummary,
  StartRunInput,
} from './types';

type TabKey = 'portfolio' | 'risk' | 'compliance' | 'executions' | 'audit';

export const App: React.FC = () => {
  const [health, setHealth] = useState<APIHealth | null>(null);
  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [selectedRunId, setSelectedRunId] = useState<string>('');
  const [activeRunDetail, setActiveRunDetail] = useState<RunSummary | null>(null);
  const [clients, setClients] = useState<ClientSummary[]>([]);
  const [selectedClientId, setSelectedClientId] = useState<string>('CLIENT-001');
  const [clientDetail, setClientDetail] = useState<ClientDetailResponse | null>(null);
  const [loadingClientDetail, setLoadingClientDetail] = useState<boolean>(false);

  const [tab, setTab] = useState<TabKey>('portfolio');
  const [decisions, setDecisions] = useState<DecisionsResponse | null>(null);
  const [decLoading, setDecLoading] = useState<boolean>(false);
  const [decVerdict, setDecVerdict] = useState<string>('');
  const [decClient, setDecClient] = useState<string>('');
  const [decOffset, setDecOffset] = useState<number>(0);

  const [executions, setExecutions] = useState<ExecutionsResponse | null>(null);
  const [execLoading, setExecLoading] = useState<boolean>(false);
  const [execClient, setExecClient] = useState<string>('');
  const [execOffset, setExecOffset] = useState<number>(0);

  const [audit, setAudit] = useState<AuditResponse | null>(null);
  const [auditLoading, setAuditLoading] = useState<boolean>(false);
  const [auditStage, setAuditStage] = useState<string>('');
  const [auditClient, setAuditClient] = useState<string>('');
  const [auditOffset, setAuditOffset] = useState<number>(0);

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [errorBanner, setErrorBanner] = useState<string>('');

  const refreshRunsAndHealth = useCallback(async () => {
    try {
      const [h, r] = await Promise.all([fetchHealth(), listRuns()]);
      setHealth(h);
      setRuns(r.runs);
      setSelectedRunId((prev) => {
        if (prev && r.runs.some((item) => item.run_id === prev)) return prev;
        if (h.active_run_id) return h.active_run_id;
        return r.runs[0]?.run_id ?? '';
      });
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : 'Failed to connect to PULSE API');
    }
  }, []);

  useEffect(() => {
    void refreshRunsAndHealth();
  }, [refreshRunsAndHealth]);

  const loadRunSnapshot = useCallback(async (runId: string) => {
    if (!runId) {
      setActiveRunDetail(null);
      setClients([]);
      return;
    }
    try {
      const [runData, clientsData] = await Promise.all([getRun(runId), listRunClients(runId)]);
      setActiveRunDetail(runData);
      setClients(clientsData.clients);
      if (clientsData.clients.length > 0) {
        setSelectedClientId((prev) =>
          clientsData.clients.some((c) => c.client_id === prev) ? prev : clientsData.clients[0].client_id,
        );
      }
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : 'Failed to load run details');
    }
  }, []);

  useEffect(() => {
    void loadRunSnapshot(selectedRunId);
  }, [selectedRunId, loadRunSnapshot]);

  // Poll while the selected run is RUNNING.
  useEffect(() => {
    if (!selectedRunId || activeRunDetail?.status !== 'RUNNING') return;
    const timer = window.setInterval(() => {
      void refreshRunsAndHealth();
      void loadRunSnapshot(selectedRunId);
    }, 1500);
    return () => window.clearInterval(timer);
  }, [selectedRunId, activeRunDetail?.status, refreshRunsAndHealth, loadRunSnapshot]);

  useEffect(() => {
    if (!selectedRunId || !selectedClientId) {
      setClientDetail(null);
      return;
    }
    let cancelled = false;
    setLoadingClientDetail(true);
    getRunClient(selectedRunId, selectedClientId)
      .then((res) => {
        if (!cancelled) setClientDetail(res);
      })
      .catch((err) => {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : 'Failed to load client detail');
      })
      .finally(() => {
        if (!cancelled) setLoadingClientDetail(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedRunId, selectedClientId, activeRunDetail?.last_completed_tick, activeRunDetail?.status]);

  useEffect(() => {
    if (!selectedRunId) {
      setDecisions(null);
      return;
    }
    let cancelled = false;
    setDecLoading(true);
    listRunDecisions(selectedRunId, {
      clientId: decClient.trim() || undefined,
      verdict: decVerdict || undefined,
      limit: 50,
      offset: decOffset,
    })
      .then((res) => {
        if (!cancelled) setDecisions(res);
      })
      .catch((err) => {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : 'Failed to load compliance decisions');
      })
      .finally(() => {
        if (!cancelled) setDecLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedRunId, decClient, decVerdict, decOffset, activeRunDetail?.last_completed_tick, activeRunDetail?.status]);

  useEffect(() => {
    if (!selectedRunId || tab !== 'executions') return;
    let cancelled = false;
    setExecLoading(true);
    listRunExecutions(selectedRunId, {
      clientId: execClient.trim() || undefined,
      limit: 50,
      offset: execOffset,
    })
      .then((res) => {
        if (!cancelled) setExecutions(res);
      })
      .catch((err) => {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : 'Failed to load executions');
      })
      .finally(() => {
        if (!cancelled) setExecLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedRunId, tab, execClient, execOffset, activeRunDetail?.last_completed_tick, activeRunDetail?.status]);

  useEffect(() => {
    if (!selectedRunId || tab !== 'audit') return;
    let cancelled = false;
    setAuditLoading(true);
    listRunAudit(selectedRunId, {
      clientId: auditClient.trim() || undefined,
      stage: auditStage || undefined,
      limit: 50,
      offset: auditOffset,
    })
      .then((res) => {
        if (!cancelled) setAudit(res);
      })
      .catch((err) => {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : 'Failed to load audit trail');
      })
      .finally(() => {
        if (!cancelled) setAuditLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedRunId, tab, auditClient, auditStage, auditOffset, activeRunDetail?.last_completed_tick, activeRunDetail?.status]);

  const handleStart = async (input: StartRunInput) => {
    setBusyAction('start');
    setErrorBanner('');
    try {
      const res = await startRun(input);
      setSelectedRunId(res.run_id);
      await refreshRunsAndHealth();
      await loadRunSnapshot(res.run_id);
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : 'Failed to start simulation');
    } finally {
      setBusyAction(null);
    }
  };

  const handleCancel = async (runId: string) => {
    setBusyAction('cancel');
    setErrorBanner('');
    try {
      await cancelRun(runId);
      await refreshRunsAndHealth();
      await loadRunSnapshot(runId);
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : 'Failed to cancel simulation');
    } finally {
      setBusyAction(null);
    }
  };

  const handleResume = async (runId: string) => {
    setBusyAction('resume');
    setErrorBanner('');
    try {
      await resumeRun(runId);
      await refreshRunsAndHealth();
      await loadRunSnapshot(runId);
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : 'Failed to resume simulation');
    } finally {
      setBusyAction(null);
    }
  };

  const selectedClient = clients.find((c) => c.client_id === selectedClientId) ?? null;

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="brand">
          <span className="brand-mark">PULSE</span>
          <span className="brand-sub">Autonomous Portfolio Operations &amp; Audit Console</span>
        </div>
        <div className="system-badges">
          <span className={`badge ${health?.database === 'connected' ? 'ok' : 'fail'}`}>
            DB: {health?.database ?? 'checking…'}
          </span>
          <button type="button" className="btn secondary small-btn" onClick={() => void refreshRunsAndHealth()}>
            Refresh
          </button>
        </div>
      </header>

      <main className="main-content">
        {errorBanner && (
          <div className="notice error" role="alert">
            <span>{errorBanner}</span>
            <button type="button" className="btn-link" onClick={() => setErrorBanner('')}>
              Dismiss
            </button>
          </div>
        )}

        <SimulationControls
          health={health}
          runs={runs}
          selectedRunId={selectedRunId}
          onSelectRun={(id) => {
            setSelectedRunId(id);
            setDecOffset(0);
            setExecOffset(0);
            setAuditOffset(0);
          }}
          onStartRun={handleStart}
          onCancelRun={handleCancel}
          onResumeRun={handleResume}
          busyAction={busyAction}
        />

        <OverviewPanel run={activeRunDetail} clients={clients} />

        <nav className="tabs" aria-label="Dashboard Sections" role="tablist">
          {(
            [
              ['portfolio', 'Portfolio & Holdings'],
              ['risk', 'Risk Telemetry'],
              ['compliance', 'Compliance Decisions'],
              ['executions', 'Execution Ledger'],
              ['audit', 'Immutable Audit Trail'],
            ] as [TabKey, string][]
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              role="tab"
              aria-selected={tab === key}
              className={`tab-btn ${tab === key ? 'active' : ''}`}
              onClick={() => setTab(key)}
            >
              {label}
            </button>
          ))}
        </nav>

        {tab === 'portfolio' && (
          <PortfolioView
            clients={clients}
            selectedClientId={selectedClientId}
            onSelectClient={setSelectedClientId}
            detail={clientDetail}
            loadingDetail={loadingClientDetail}
          />
        )}
        {tab === 'risk' && <RiskView client={selectedClient} detail={clientDetail} decisions={decisions?.items ?? []} />}
        {tab === 'compliance' && (
          <ComplianceView
            data={decisions}
            loading={decLoading}
            verdictFilter={decVerdict}
            clientFilter={decClient}
            onVerdictFilter={(v) => {
              setDecVerdict(v);
              setDecOffset(0);
            }}
            onClientFilter={(c) => {
              setDecClient(c);
              setDecOffset(0);
            }}
            onPageChange={setDecOffset}
          />
        )}
        {tab === 'executions' && (
          <ExecutionView
            data={executions}
            loading={execLoading}
            clientFilter={execClient}
            onClientFilter={(c) => {
              setExecClient(c);
              setExecOffset(0);
            }}
            onPageChange={setExecOffset}
          />
        )}
        {tab === 'audit' && (
          <AuditView
            data={audit}
            loading={auditLoading}
            stageFilter={auditStage}
            clientFilter={auditClient}
            onStageFilter={(s) => {
              setAuditStage(s);
              setAuditOffset(0);
            }}
            onClientFilter={(c) => {
              setAuditClient(c);
              setAuditOffset(0);
            }}
            onPageChange={setAuditOffset}
          />
        )}
      </main>
    </div>
  );
};

export default App;
