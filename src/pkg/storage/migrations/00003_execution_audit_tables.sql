-- +goose Up
-- +goose StatementBegin

CREATE TABLE trade_proposals (
    proposal_id     VARCHAR(64) PRIMARY KEY CHECK (char_length(trim(proposal_id)) > 0),
    idempotency_key VARCHAR(64) NOT NULL UNIQUE CHECK (char_length(trim(idempotency_key)) > 0),
    run_id          VARCHAR(64) NOT NULL DEFAULT '',
    client_id       VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    tick            INTEGER NOT NULL CHECK (tick >= 0),
    asset_id        VARCHAR(32) NOT NULL REFERENCES assets(asset_id) ON DELETE RESTRICT CHECK (asset_id <> 'CASH_INR'),
    side            VARCHAR(8) NOT NULL CHECK (side IN ('BUY', 'SELL')),
    quantity        NUMERIC(24, 6) NOT NULL CHECK (quantity > 0),
    currency        CHAR(3) NOT NULL CHECK (currency = 'INR'),
    reference_price NUMERIC(20, 4) NOT NULL CHECK (reference_price > 0),
    rationale       TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_trade_proposals_run_client_tick ON trade_proposals (run_id, client_id, tick);

CREATE TABLE risk_assessments (
    assessment_id                VARCHAR(64) PRIMARY KEY CHECK (char_length(trim(assessment_id)) > 0),
    proposal_id                  VARCHAR(64) NOT NULL REFERENCES trade_proposals(proposal_id) ON DELETE RESTRICT,
    run_id                       VARCHAR(64) NOT NULL DEFAULT '',
    client_id                    VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    tick                         INTEGER NOT NULL CHECK (tick >= 0),
    account_version              BIGINT NOT NULL CHECK (account_version >= 0),
    pre_nav                      NUMERIC(20, 2) NOT NULL CHECK (pre_nav > 0),
    post_nav                     NUMERIC(20, 2) NOT NULL CHECK (post_nav > 0),
    pre_cash_weight              NUMERIC(7, 6) NOT NULL CHECK (pre_cash_weight >= 0 AND pre_cash_weight <= 1),
    post_cash_weight             NUMERIC(7, 6) NOT NULL CHECK (post_cash_weight >= 0 AND post_cash_weight <= 1),
    post_max_single_asset_weight NUMERIC(7, 6) NOT NULL CHECK (post_max_single_asset_weight >= 0 AND post_max_single_asset_weight <= 1),
    post_equity_weight           NUMERIC(7, 6) NOT NULL CHECK (post_equity_weight >= 0 AND post_equity_weight <= 1.000100),
    post_current_drawdown        NUMERIC(9, 8) NOT NULL CHECK (post_current_drawdown >= 0 AND post_current_drawdown <= 1),
    post_annual_volatility       NUMERIC(9, 8) NOT NULL CHECK (post_annual_volatility >= 0),
    volatility_available         BOOLEAN NOT NULL,
    is_risk_reducing             BOOLEAN NOT NULL,
    post_trade_breached          BOOLEAN NOT NULL,
    flags_json                   JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at                   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_risk_assessments_proposal_id ON risk_assessments (proposal_id);

CREATE TABLE compliance_decisions (
    decision_id         VARCHAR(64) PRIMARY KEY CHECK (char_length(trim(decision_id)) > 0),
    proposal_id         VARCHAR(64) NOT NULL REFERENCES trade_proposals(proposal_id) ON DELETE RESTRICT,
    idempotency_key     VARCHAR(64) NOT NULL CHECK (char_length(trim(idempotency_key)) > 0),
    run_id              VARCHAR(64) NOT NULL DEFAULT '',
    client_id           VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    policy_id           VARCHAR(64) NOT NULL CHECK (char_length(trim(policy_id)) > 0),
    policy_version      BIGINT NOT NULL CHECK (policy_version > 0),
    account_version     BIGINT NOT NULL CHECK (account_version >= 0),
    checked_at_tick     INTEGER NOT NULL CHECK (checked_at_tick >= 0),
    verdict             VARCHAR(16) NOT NULL CHECK (verdict IN ('APPROVED', 'REJECTED')),
    client_state_hash   CHAR(64) NOT NULL,
    policy_hash         CHAR(64) NOT NULL,
    violated_rules_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    token_signature     VARCHAR(128) NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (
        (verdict = 'APPROVED' AND char_length(token_signature) > 0 AND violated_rules_json = '[]'::jsonb)
        OR (verdict = 'REJECTED' AND token_signature = '' AND jsonb_array_length(violated_rules_json) > 0)
    )
);

CREATE INDEX idx_compliance_decisions_proposal_id ON compliance_decisions (proposal_id);
CREATE INDEX idx_compliance_decisions_client_tick ON compliance_decisions (client_id, checked_at_tick);

CREATE TABLE executions (
    execution_id           VARCHAR(64) PRIMARY KEY CHECK (char_length(trim(execution_id)) > 0),
    proposal_id            VARCHAR(64) NOT NULL UNIQUE REFERENCES trade_proposals(proposal_id) ON DELETE RESTRICT,
    compliance_decision_id VARCHAR(64) NOT NULL REFERENCES compliance_decisions(decision_id) ON DELETE RESTRICT,
    idempotency_key        VARCHAR(64) NOT NULL UNIQUE CHECK (char_length(trim(idempotency_key)) > 0),
    run_id                 VARCHAR(64) NOT NULL DEFAULT '',
    client_id              VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    portfolio_id           VARCHAR(48) NOT NULL REFERENCES portfolios(portfolio_id) ON DELETE RESTRICT,
    tick                   INTEGER NOT NULL CHECK (tick >= 0),
    asset_id               VARCHAR(32) NOT NULL REFERENCES assets(asset_id) ON DELETE RESTRICT CHECK (asset_id <> 'CASH_INR'),
    side                   VARCHAR(8) NOT NULL CHECK (side IN ('BUY', 'SELL')),
    executed_qty           NUMERIC(24, 6) NOT NULL CHECK (executed_qty > 0),
    currency               CHAR(3) NOT NULL CHECK (currency = 'INR'),
    executed_price         NUMERIC(20, 4) NOT NULL CHECK (executed_price > 0),
    gross_notional         NUMERIC(20, 2) NOT NULL CHECK (gross_notional > 0),
    fee_charged            NUMERIC(20, 2) NOT NULL CHECK (fee_charged >= 0),
    cash_before            NUMERIC(20, 2) NOT NULL CHECK (cash_before >= 0),
    cash_after             NUMERIC(20, 2) NOT NULL CHECK (cash_after >= 0),
    account_version_before BIGINT NOT NULL CHECK (account_version_before >= 0),
    account_version_after  BIGINT NOT NULL CHECK (account_version_after = account_version_before + 1),
    status                 VARCHAR(24) NOT NULL CHECK (status = 'EXECUTED'),
    executed_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_executions_run_client_tick ON executions (run_id, client_id, tick);

CREATE TABLE audit_chain_head (
    scope_id        VARCHAR(64) PRIMARY KEY CHECK (char_length(trim(scope_id)) > 0),
    last_seq        BIGINT NOT NULL CHECK (last_seq >= 0),
    last_event_hash CHAR(64) NOT NULL CHECK (char_length(last_event_hash) = 64),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO audit_chain_head (scope_id, last_seq, last_event_hash)
VALUES ('GLOBAL', 0, repeat('0', 64))
ON CONFLICT (scope_id) DO NOTHING;

CREATE TABLE audit_events (
    event_seq       BIGINT PRIMARY KEY CHECK (event_seq > 0),
    event_id        VARCHAR(64) NOT NULL UNIQUE CHECK (char_length(trim(event_id)) > 0),
    run_id          VARCHAR(64) NOT NULL DEFAULT '',
    tick            INTEGER NOT NULL CHECK (tick >= 0),
    client_id       VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    stage           VARCHAR(32) NOT NULL CHECK (stage IN ('PROPOSAL', 'RISK_ASSESSMENT', 'COMPLIANCE_DECISION', 'EXECUTION', 'EXECUTION_FAILURE')),
    proposal_id     VARCHAR(64) NOT NULL DEFAULT '',
    decision_id     VARCHAR(64) NOT NULL DEFAULT '',
    execution_id    VARCHAR(64) NOT NULL DEFAULT '',
    payload_json    JSONB NOT NULL,
    prev_event_hash CHAR(64) NOT NULL CHECK (char_length(prev_event_hash) = 64),
    event_hash      CHAR(64) NOT NULL CHECK (char_length(event_hash) = 64),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_audit_events_run_client_tick ON audit_events (run_id, client_id, tick);
CREATE INDEX idx_audit_events_proposal_id ON audit_events (proposal_id);

CREATE OR REPLACE FUNCTION prevent_audit_event_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is immutable and append-only (% prohibited)', TG_OP;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_audit_events_immutable
BEFORE UPDATE OR DELETE ON audit_events
FOR EACH ROW EXECUTE FUNCTION prevent_audit_event_mutation();

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TRIGGER IF EXISTS trg_audit_events_immutable ON audit_events;
DROP FUNCTION IF EXISTS prevent_audit_event_mutation();
DROP INDEX IF EXISTS idx_audit_events_proposal_id;
DROP INDEX IF EXISTS idx_audit_events_run_client_tick;
DROP TABLE IF EXISTS audit_events;
DROP TABLE IF EXISTS audit_chain_head;
DROP INDEX IF EXISTS idx_executions_run_client_tick;
DROP TABLE IF EXISTS executions;
DROP INDEX IF EXISTS idx_compliance_decisions_client_tick;
DROP INDEX IF EXISTS idx_compliance_decisions_proposal_id;
DROP TABLE IF EXISTS compliance_decisions;
DROP INDEX IF EXISTS idx_risk_assessments_proposal_id;
DROP TABLE IF EXISTS risk_assessments;
DROP INDEX IF EXISTS idx_trade_proposals_run_client_tick;
DROP TABLE IF EXISTS trade_proposals;

-- +goose StatementEnd
