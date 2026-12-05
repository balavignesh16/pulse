export interface APIHealth {
  status: string;
  service: string;
  database: string;
  simulation_configured: boolean;
  active_run_id: string;
}

export interface InvariantReport {
  inv01_approved_only: boolean;
  inv02_zero_post_trade_breaches: boolean;
  inv03_unique_idempotency: boolean;
  inv04_ledger_conservation: boolean;
  inv06_audit_chain_verified: boolean;
  inv06_audit_complete: boolean;
  inv06_outcome_parity: boolean;
  audit_head_seq: number;
  audit_head_hash: string;
  violations: string[] | null;
  all_satisfied: boolean;
}

export interface SimulationSummaryPayload {
  run_id: string;
  scenario_id: string;
  seed: number;
  regime_profile: string;
  total_ticks: number;
  completed_tick: number;
  worker_count: number;
  client_count: number;
  status: string;
  elapsed_ms: number;
  total_proposals: number;
  total_approved: number;
  total_rejected: number;
  total_executions: number;
  total_execution_failures: number;
  total_fees_inr: string;
  invariants?: InvariantReport;
}

export interface LiveCounts {
  proposals: number;
  approved: number;
  rejected: number;
  executions: number;
  execution_failures: number;
  total_fees_inr: string;
  valuation_rows: number;
}

export interface RunSummary {
  run_id: string;
  scenario_id: string;
  seed: string;
  regime_profile: string;
  total_ticks: number;
  start_year: number;
  worker_count: number;
  last_completed_tick: number;
  status: 'RUNNING' | 'COMPLETED' | 'FAILED' | 'ABORTED' | string;
  error_message: string;
  started_at: string;
  completed_at?: string | null;
  summary?: SimulationSummaryPayload;
  live_counts?: LiveCounts;
}

export interface StartRunInput {
  run_id?: string;
  scenario_id: string;
  seed: number;
  regime_profile: string;
  total_ticks: number;
  worker_count: number;
}

export interface ClientSummary {
  client_id: string;
  portfolio_id: string;
  name: string;
  objective: string;
  risk_profile: string;
  max_equity_weight: string;
  min_cash_weight: string;
  max_single_asset_weight: string;
  max_drawdown_limit: string;
  max_annual_volatility: string;
  restricted_assets: string[];
  target_allocations: Record<string, string>;
  latest_tick?: number | null;
  account_version: number;
  cash_balance: string;
  holdings_value: string;
  nav: string;
  cash_weight: string;
  equity_weight: string;
  bond_weight: string;
  gold_weight: string;
  max_asset_drift: string;
  annual_volatility: string;
  volatility_available: boolean;
  current_drawdown: string;
  cumulative_return: string;
  proposal_count: number;
  approved_count: number;
  rejected_count: number;
  execution_count: number;
  total_fees_inr: string;
}

export interface HoldingItem {
  asset_id: string;
  name: string;
  category: string;
  quantity: string;
  latest_price: string;
  market_value: string;
  current_weight: string;
  target_weight: string;
}

export interface ValuationPoint {
  tick: number;
  account_version: number;
  cash_balance: string;
  holdings_value: string;
  nav: string;
  cash_weight: string;
  equity_weight: string;
  bond_weight: string;
  gold_weight: string;
  max_asset_drift: string;
  annual_volatility: string;
  volatility_available: boolean;
  current_drawdown: string;
  cumulative_return: string;
}

export interface ClientDetailResponse {
  run_id: string;
  profile: {
    client_id: string;
    portfolio_id: string;
    name: string;
    objective: string;
    risk_profile: string;
    max_equity_weight: string;
    min_cash_weight: string;
    max_single_asset_weight: string;
    max_drawdown_limit: string;
    max_annual_volatility: string;
    cash_balance: string;
    account_version: number;
  };
  restricted_assets: string[];
  holdings: HoldingItem[];
  valuations: ValuationPoint[];
}

export interface RuleViolation {
  rule_code?: string;
  RuleCode?: string;
  asset_id?: string;
  AssetID?: string;
  limit?: string;
  Limit?: string;
  actual?: string;
  Actual?: string;
  message?: string;
  Message?: string;
}

export interface RiskFlag {
  code?: string;
  Code?: string;
  severity?: string;
  Severity?: string;
  metric?: string;
  Metric?: string;
  actual?: string;
  Actual?: string;
  limit?: string;
  Limit?: string;
  message?: string;
  Message?: string;
}

export interface DecisionItem {
  decision_id: string;
  proposal_id: string;
  tick: number;
  client_id: string;
  asset_id: string;
  side: string;
  quantity: string;
  reference_price: string;
  verdict: 'APPROVED' | 'REJECTED';
  violated_rules: RuleViolation[];
  risk_flags: RiskFlag[];
  post_nav: string;
  post_current_drawdown: string;
  post_annual_volatility: string;
  is_risk_reducing: boolean;
  post_trade_breached: boolean;
  rationale: string;
  account_version: number;
  created_at: string;
}

export interface DecisionsResponse {
  run_id: string;
  total: number;
  approved_count: number;
  rejected_count: number;
  limit: number;
  offset: number;
  items: DecisionItem[];
}

export interface ExecutionItem {
  execution_id: string;
  proposal_id: string;
  compliance_decision_id: string;
  tick: number;
  client_id: string;
  asset_id: string;
  side: string;
  executed_qty: string;
  executed_price: string;
  gross_notional: string;
  fee_charged: string;
  cash_before: string;
  cash_after: string;
  account_version_before: number;
  account_version_after: number;
  status: string;
  executed_at: string;
}

export interface ExecutionsResponse {
  run_id: string;
  total: number;
  limit: number;
  offset: number;
  items: ExecutionItem[];
}

export interface AuditEventItem {
  event_seq: number;
  event_id: string;
  tick: number;
  client_id: string;
  stage: string;
  proposal_id: string;
  decision_id: string;
  execution_id: string;
  payload: Record<string, unknown>;
  prev_event_hash: string;
  event_hash: string;
  created_at: string;
}

export interface AuditResponse {
  run_id: string;
  total: number;
  limit: number;
  offset: number;
  chain_verification: {
    verified: boolean;
    total_events: number;
    head_seq: number;
    head_hash: string;
    error: string;
  };
  completeness: {
    complete: boolean;
    missing_entries: string[] | null;
    error: string;
  };
  items: AuditEventItem[];
}
