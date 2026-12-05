-- +goose Up
-- +goose StatementBegin

CREATE TABLE simulation_runs (
    run_id                     VARCHAR(64) PRIMARY KEY CHECK (char_length(trim(run_id)) > 0),
    scenario_id                VARCHAR(64) NOT NULL CHECK (char_length(trim(scenario_id)) > 0),
    seed                       NUMERIC(20, 0) NOT NULL CHECK (seed >= 0 AND seed <= 18446744073709551615),
    regime_profile             VARCHAR(32) NOT NULL CHECK (char_length(trim(regime_profile)) > 0),
    total_ticks                INTEGER NOT NULL CHECK (total_ticks > 0),
    start_year                 INTEGER NOT NULL CHECK (start_year BETWEEN 1900 AND 9999),
    worker_count               INTEGER NOT NULL CHECK (worker_count > 0),
    compliance_key_fingerprint CHAR(16) NOT NULL CHECK (char_length(trim(compliance_key_fingerprint)) = 16),
    last_completed_tick        INTEGER NOT NULL DEFAULT -1 CHECK (last_completed_tick >= -1),
    status                     VARCHAR(24) NOT NULL CHECK (status IN ('RUNNING', 'COMPLETED', 'FAILED', 'ABORTED')),
    summary_json               JSONB NOT NULL DEFAULT '{}'::jsonb,
    error_message              TEXT NOT NULL DEFAULT '',
    started_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at               TIMESTAMPTZ
);

ALTER TABLE market_prices
    ADD COLUMN run_id VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN regime VARCHAR(16) NOT NULL DEFAULT '';

ALTER TABLE market_prices DROP CONSTRAINT market_prices_pkey;
ALTER TABLE market_prices ADD CONSTRAINT market_prices_pkey PRIMARY KEY (run_id, asset_id, tick);
CREATE INDEX idx_market_prices_run_tick ON market_prices (run_id, tick);

CREATE TABLE portfolio_valuations (
    run_id               VARCHAR(64) NOT NULL REFERENCES simulation_runs(run_id) ON DELETE RESTRICT,
    tick                 INTEGER NOT NULL CHECK (tick >= 0),
    client_id            VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    portfolio_id         VARCHAR(48) NOT NULL REFERENCES portfolios(portfolio_id) ON DELETE RESTRICT,
    account_version      BIGINT NOT NULL CHECK (account_version >= 0),
    cash_balance         NUMERIC(20, 2) NOT NULL CHECK (cash_balance >= 0),
    holdings_value       NUMERIC(20, 2) NOT NULL CHECK (holdings_value >= 0),
    nav                  NUMERIC(20, 2) NOT NULL CHECK (nav > 0),
    cash_weight          NUMERIC(7, 6) NOT NULL CHECK (cash_weight >= 0 AND cash_weight <= 1),
    equity_weight        NUMERIC(7, 6) NOT NULL CHECK (equity_weight >= 0 AND equity_weight <= 1.000100),
    bond_weight          NUMERIC(7, 6) NOT NULL CHECK (bond_weight >= 0 AND bond_weight <= 1.000100),
    gold_weight          NUMERIC(7, 6) NOT NULL CHECK (gold_weight >= 0 AND gold_weight <= 1.000100),
    max_asset_drift      NUMERIC(7, 6) NOT NULL CHECK (max_asset_drift >= 0 AND max_asset_drift <= 1.000100),
    annual_volatility    NUMERIC(9, 8) NOT NULL CHECK (annual_volatility >= 0),
    volatility_available BOOLEAN NOT NULL DEFAULT FALSE,
    current_drawdown     NUMERIC(9, 8) NOT NULL CHECK (current_drawdown >= 0 AND current_drawdown <= 1),
    cumulative_return    NUMERIC(12, 8) NOT NULL,
    recorded_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (run_id, tick, client_id)
);

CREATE INDEX idx_portfolio_valuations_client_tick ON portfolio_valuations (client_id, tick);

CREATE UNIQUE INDEX uq_audit_events_single_execution
    ON audit_events (execution_id)
    WHERE stage = 'EXECUTION' AND execution_id <> '';

CREATE UNIQUE INDEX uq_audit_events_single_proposal
    ON audit_events (proposal_id)
    WHERE stage = 'PROPOSAL' AND proposal_id <> '';

CREATE UNIQUE INDEX uq_audit_events_single_decision
    ON audit_events (decision_id)
    WHERE stage = 'COMPLIANCE_DECISION' AND decision_id <> '';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS uq_audit_events_single_decision;
DROP INDEX IF EXISTS uq_audit_events_single_proposal;
DROP INDEX IF EXISTS uq_audit_events_single_execution;
DROP INDEX IF EXISTS idx_portfolio_valuations_client_tick;
DROP TABLE IF EXISTS portfolio_valuations;

DROP INDEX IF EXISTS idx_market_prices_run_tick;
DELETE FROM market_prices WHERE run_id <> '';
ALTER TABLE market_prices DROP CONSTRAINT IF EXISTS market_prices_pkey;
ALTER TABLE market_prices ADD CONSTRAINT market_prices_pkey PRIMARY KEY (asset_id, tick);
ALTER TABLE market_prices DROP COLUMN IF EXISTS regime;
ALTER TABLE market_prices DROP COLUMN IF EXISTS run_id;

DROP TABLE IF EXISTS simulation_runs;

-- +goose StatementEnd
