import type {
  APIHealth,
  AuditResponse,
  ClientDetailResponse,
  ClientSummary,
  DecisionsResponse,
  ExecutionsResponse,
  RunSummary,
  StartRunInput,
} from '../types';

async function requestJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  });
  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      throw new Error(`HTTP ${res.status}: ${text}`);
    }
  }
  if (!res.ok) {
    const errObj = parsed as { message?: string; code?: string } | null;
    throw new Error(errObj?.message || `Request failed with HTTP ${res.status}`);
  }
  return parsed as T;
}

export function fetchHealth(): Promise<APIHealth> {
  return requestJSON<APIHealth>('/api/v1/health');
}

export function listRuns(): Promise<{ active_run_id: string; runs: RunSummary[] }> {
  return requestJSON('/api/v1/runs');
}

export function getRun(runId: string): Promise<RunSummary> {
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}`);
}

export function startRun(input: StartRunInput): Promise<{ run_id: string; status: string }> {
  return requestJSON('/api/v1/runs', {
    method: 'POST',
    body: JSON.stringify(input),
  });
}

export function cancelRun(runId: string): Promise<{ run_id: string; status: string }> {
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}/cancel`, { method: 'POST' });
}

export function resumeRun(runId: string): Promise<{ run_id: string; status: string }> {
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}/resume`, { method: 'POST' });
}

export function listRunClients(runId: string): Promise<{ run_id: string; clients: ClientSummary[] }> {
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}/clients`);
}

export function getRunClient(runId: string, clientId: string): Promise<ClientDetailResponse> {
  return requestJSON(
    `/api/v1/runs/${encodeURIComponent(runId)}/clients/${encodeURIComponent(clientId)}`,
  );
}

export function listRunDecisions(
  runId: string,
  params: { clientId?: string; verdict?: string; limit?: number; offset?: number },
): Promise<DecisionsResponse> {
  const qs = new URLSearchParams();
  if (params.clientId) qs.set('client_id', params.clientId);
  if (params.verdict) qs.set('verdict', params.verdict);
  if (params.limit != null) qs.set('limit', String(params.limit));
  if (params.offset != null) qs.set('offset', String(params.offset));
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}/decisions?${qs.toString()}`);
}

export function listRunExecutions(
  runId: string,
  params: { clientId?: string; limit?: number; offset?: number },
): Promise<ExecutionsResponse> {
  const qs = new URLSearchParams();
  if (params.clientId) qs.set('client_id', params.clientId);
  if (params.limit != null) qs.set('limit', String(params.limit));
  if (params.offset != null) qs.set('offset', String(params.offset));
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}/executions?${qs.toString()}`);
}

export function listRunAudit(
  runId: string,
  params: { clientId?: string; stage?: string; limit?: number; offset?: number },
): Promise<AuditResponse> {
  const qs = new URLSearchParams();
  if (params.clientId) qs.set('client_id', params.clientId);
  if (params.stage) qs.set('stage', params.stage);
  if (params.limit != null) qs.set('limit', String(params.limit));
  if (params.offset != null) qs.set('offset', String(params.offset));
  return requestJSON(`/api/v1/runs/${encodeURIComponent(runId)}/audit?${qs.toString()}`);
}

export function formatINR(raw: string | number | undefined): string {
  if (raw === undefined || raw === null || raw === '') return '₹0.00';
  const n = typeof raw === 'number' ? raw : Number(raw);
  if (!Number.isFinite(n)) return `₹${raw}`;
  return new Intl.NumberFormat('en-IN', {
    style: 'currency',
    currency: 'INR',
    maximumFractionDigits: 2,
    minimumFractionDigits: 2,
  }).format(n);
}

export function formatPct(raw: string | number | undefined, decimals = 2): string {
  if (raw === undefined || raw === null || raw === '') return '0.00%';
  const n = typeof raw === 'number' ? raw : Number(raw);
  if (!Number.isFinite(n)) return `${raw}`;
  return `${(n * 100).toFixed(decimals)}%`;
}
