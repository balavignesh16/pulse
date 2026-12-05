import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from './App';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('PULSE Dashboard', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it('renders empty state and disables start when simulation_configured is false', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith('/api/v1/health')) {
        return Promise.resolve(
          jsonResponse({
            status: 'ok',
            service: 'pulse',
            database: 'not_configured',
            simulation_configured: false,
            active_run_id: '',
          }),
        );
      }
      if (url.endsWith('/api/v1/runs')) {
        return Promise.resolve(jsonResponse({ active_run_id: '', runs: [] }));
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    render(<App />);

    expect(await screen.findByText(/No Simulation Selected/i)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Start Simulation/i })).toBeDisabled();
    expect(screen.getByText(/PULSE_COMPLIANCE_HMAC_KEY/i)).toBeInTheDocument();
  });

  it('displays run overview, portfolio, compliance, execution, and verified audit tabs', async () => {
    const startSpy = vi.fn(() => Promise.resolve(jsonResponse({ run_id: 'RUN-NEW', status: 'RUNNING' }, 202)));

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith('/api/v1/health')) {
        return Promise.resolve(
          jsonResponse({
            status: 'ok',
            service: 'pulse',
            database: 'connected',
            simulation_configured: true,
            active_run_id: '',
          }),
        );
      }
      if (url.endsWith('/api/v1/runs') && init?.method === 'POST') {
        return startSpy();
      }
      if (url.endsWith('/api/v1/runs')) {
        return Promise.resolve(
          jsonResponse({
            active_run_id: '',
            runs: [
              {
                run_id: 'RUN-100',
                scenario_id: 'PULSE-50x504',
                seed: '20261204',
                regime_profile: 'full-cycle',
                total_ticks: 504,
                start_year: 2025,
                worker_count: 4,
                last_completed_tick: 504,
                status: 'COMPLETED',
                error_message: '',
                started_at: '2026-12-05T10:00:00Z',
                summary: {
                  run_id: 'RUN-100',
                  scenario_id: 'PULSE-50x504',
                  seed: 20261204,
                  regime_profile: 'full-cycle',
                  total_ticks: 504,
                  completed_tick: 504,
                  worker_count: 4,
                  client_count: 50,
                  status: 'COMPLETED',
                  elapsed_ms: 22000,
                  total_proposals: 120,
                  total_approved: 100,
                  total_rejected: 20,
                  total_executions: 100,
                  total_execution_failures: 0,
                  total_fees_inr: '12500.00',
                  invariants: {
                    inv01_approved_only: true,
                    inv02_zero_post_trade_breaches: true,
                    inv03_unique_idempotency: true,
                    inv04_ledger_conservation: true,
                    inv06_audit_chain_verified: true,
                    inv06_audit_complete: true,
                    inv06_outcome_parity: true,
                    audit_head_seq: 420,
                    audit_head_hash: 'abcdef0123456789',
                    violations: null,
                    all_satisfied: true,
                  },
                },
              },
            ],
          }),
        );
      }
      if (url.endsWith('/api/v1/runs/RUN-100')) {
        return Promise.resolve(
          jsonResponse({
            run_id: 'RUN-100',
            scenario_id: 'PULSE-50x504',
            seed: '20261204',
            regime_profile: 'full-cycle',
            total_ticks: 504,
            start_year: 2025,
            worker_count: 4,
            last_completed_tick: 504,
            status: 'COMPLETED',
            error_message: '',
            started_at: '2026-12-05T10:00:00Z',
            summary: {
              total_proposals: 120,
              total_approved: 100,
              total_rejected: 20,
              total_executions: 100,
              total_fees_inr: '12500.00',
              invariants: {
                inv01_approved_only: true,
                inv02_zero_post_trade_breaches: true,
                inv03_unique_idempotency: true,
                inv04_ledger_conservation: true,
                inv06_audit_chain_verified: true,
                inv06_audit_complete: true,
                inv06_outcome_parity: true,
                audit_head_seq: 420,
                audit_head_hash: 'abcdef0123456789',
                violations: null,
                all_satisfied: true,
              },
            },
          }),
        );
      }
      if (url.endsWith('/api/v1/runs/RUN-100/clients')) {
        return Promise.resolve(
          jsonResponse({
            run_id: 'RUN-100',
            clients: [
              {
                client_id: 'CLIENT-001',
                portfolio_id: 'PORT-001',
                name: 'Aarav Mehta',
                objective: 'BALANCED',
                risk_profile: 'BALANCED',
                max_equity_weight: '0.550000',
                min_cash_weight: '0.100000',
                max_single_asset_weight: '0.350000',
                max_drawdown_limit: '0.200000',
                max_annual_volatility: '0.180000',
                restricted_assets: ['EQ_MID_CAP'],
                target_allocations: { CASH_INR: '0.150000' },
                latest_tick: 504,
                account_version: 12,
                cash_balance: '150000.00',
                holdings_value: '850000.00',
                nav: '1000000.00',
                cash_weight: '0.150000',
                equity_weight: '0.500000',
                bond_weight: '0.300000',
                gold_weight: '0.050000',
                max_asset_drift: '0.012000',
                annual_volatility: '0.065000',
                volatility_available: true,
                current_drawdown: '0.042000',
                cumulative_return: '0.084000',
                proposal_count: 10,
                approved_count: 8,
                rejected_count: 2,
                execution_count: 8,
                total_fees_inr: '450.00',
              },
            ],
          }),
        );
      }
      if (url.endsWith('/api/v1/runs/RUN-100/clients/CLIENT-001')) {
        return Promise.resolve(
          jsonResponse({
            run_id: 'RUN-100',
            profile: {
              client_id: 'CLIENT-001',
              portfolio_id: 'PORT-001',
              name: 'Aarav Mehta',
              objective: 'BALANCED',
              risk_profile: 'BALANCED',
              max_equity_weight: '0.550000',
              min_cash_weight: '0.100000',
              max_single_asset_weight: '0.350000',
              max_drawdown_limit: '0.200000',
              max_annual_volatility: '0.180000',
              cash_balance: '150000.00',
              account_version: 12,
            },
            restricted_assets: ['EQ_MID_CAP'],
            holdings: [
              {
                asset_id: 'EQ_LARGE_CAP',
                name: 'Large Cap Equity',
                category: 'EQUITY',
                quantity: '100.000000',
                latest_price: '2500.0000',
                market_value: '250000.00',
                current_weight: '0.250000',
                target_weight: '0.250000',
              },
            ],
            valuations: [
              {
                tick: 0,
                account_version: 0,
                cash_balance: '1000000.00',
                holdings_value: '0.00',
                nav: '1000000.00',
                cash_weight: '1.000000',
                equity_weight: '0.000000',
                bond_weight: '0.000000',
                gold_weight: '0.000000',
                max_asset_drift: '0.000000',
                annual_volatility: '0.00000000',
                volatility_available: false,
                current_drawdown: '0.00000000',
                cumulative_return: '0.00000000',
              },
              {
                tick: 504,
                account_version: 12,
                cash_balance: '150000.00',
                holdings_value: '850000.00',
                nav: '1000000.00',
                cash_weight: '0.150000',
                equity_weight: '0.500000',
                bond_weight: '0.300000',
                gold_weight: '0.050000',
                max_asset_drift: '0.012000',
                annual_volatility: '0.06500000',
                volatility_available: true,
                current_drawdown: '0.04200000',
                cumulative_return: '0.08400000',
              },
            ],
          }),
        );
      }
      if (url.includes('/decisions')) {
        return Promise.resolve(
          jsonResponse({
            run_id: 'RUN-100',
            total: 1,
            approved_count: 0,
            rejected_count: 1,
            limit: 50,
            offset: 0,
            items: [
              {
                decision_id: 'DEC-1',
                proposal_id: 'PROP-1',
                tick: 260,
                client_id: 'CLIENT-001',
                asset_id: 'EQ_LARGE_CAP',
                side: 'BUY',
                quantity: '10.000000',
                reference_price: '2100.0000',
                verdict: 'REJECTED',
                violated_rules: [{ rule_code: 'COMP_CRASH_EQUITY_FREEZE', message: 'Equity buy blocked in CRASH regime' }],
                risk_flags: [{ code: 'RISK_DRAWDOWN_WARNING', message: 'Drawdown elevated' }],
                post_nav: '990000.00',
                post_current_drawdown: '0.12000000',
                post_annual_volatility: '0.09000000',
                is_risk_reducing: false,
                post_trade_breached: true,
                rationale: 'rebalance',
                account_version: 12,
                created_at: '2026-12-05T10:01:00Z',
              },
            ],
          }),
        );
      }
      if (url.includes('/executions')) {
        return Promise.resolve(
          jsonResponse({
            run_id: 'RUN-100',
            total: 1,
            limit: 50,
            offset: 0,
            items: [
              {
                execution_id: 'EXEC-1',
                proposal_id: 'PROP-0',
                compliance_decision_id: 'DEC-0',
                tick: 1,
                client_id: 'CLIENT-001',
                asset_id: 'EQ_LARGE_CAP',
                side: 'BUY',
                executed_qty: '100.000000',
                executed_price: '2500.0000',
                gross_notional: '250000.00',
                fee_charged: '375.00',
                cash_before: '1000000.00',
                cash_after: '749625.00',
                account_version_before: 0,
                account_version_after: 1,
                status: 'EXECUTED',
                executed_at: '2026-12-05T10:00:05Z',
              },
            ],
          }),
        );
      }
      if (url.includes('/audit')) {
        return Promise.resolve(
          jsonResponse({
            run_id: 'RUN-100',
            total: 1,
            limit: 50,
            offset: 0,
            chain_verification: {
              verified: true,
              total_events: 420,
              head_seq: 420,
              head_hash: 'abcdef0123456789abcdef0123456789',
              error: '',
            },
            completeness: {
              complete: true,
              missing_entries: null,
              error: '',
            },
            items: [
              {
                event_seq: 420,
                event_id: 'EVT-420',
                tick: 504,
                client_id: 'CLIENT-001',
                stage: 'EXECUTION',
                proposal_id: 'PROP-0',
                decision_id: 'DEC-0',
                execution_id: 'EXEC-1',
                payload: {},
                prev_event_hash: '0000000000000000',
                event_hash: 'abcdef0123456789',
                created_at: '2026-12-05T10:00:05Z',
              },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({}, 404));
    });

    render(<App />);

    expect(await screen.findByText(/INV-01\.\.INV-06 VERIFIED/i)).toBeInTheDocument();
    expect(await screen.findByText('Aarav Mehta')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: /Compliance Decisions/i }));
    expect(await screen.findByText(/COMP_CRASH_EQUITY_FREEZE/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: /Execution Ledger/i }));
    expect(await screen.findByText('EXECUTED')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: /Immutable Audit Trail/i }));
    expect(await screen.findByText(/HASH CHAIN: VERIFIED/i)).toBeInTheDocument();
    expect(await screen.findByText(/COMPLETENESS \(INV-06\): COMPLETE/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Start Simulation/i }));
    await waitFor(() => expect(startSpy).toHaveBeenCalledTimes(1));
  });
});
