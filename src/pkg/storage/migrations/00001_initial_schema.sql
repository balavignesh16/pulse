-- +goose Up
-- +goose StatementBegin

CREATE TABLE clients (
    client_id               VARCHAR(32) PRIMARY KEY CHECK (char_length(trim(client_id)) > 0),
    name                    VARCHAR(120) NOT NULL CHECK (char_length(trim(name)) > 0),
    objective               VARCHAR(24) NOT NULL CHECK (objective IN ('PRESERVATION', 'INCOME', 'BALANCED', 'GROWTH')),
    risk_profile            VARCHAR(24) NOT NULL CHECK (risk_profile IN ('CONSERVATIVE', 'MODERATE', 'BALANCED', 'GROWTH', 'AGGRESSIVE')),
    base_currency           CHAR(3) NOT NULL CHECK (base_currency = 'INR'),
    horizon_ticks           INTEGER NOT NULL CHECK (horizon_ticks > 0),
    max_equity_weight       NUMERIC(7, 6) NOT NULL CHECK (max_equity_weight >= 0 AND max_equity_weight <= 1),
    min_cash_weight         NUMERIC(7, 6) NOT NULL CHECK (min_cash_weight >= 0 AND min_cash_weight <= 1),
    max_single_asset_weight NUMERIC(7, 6) NOT NULL CHECK (max_single_asset_weight > 0 AND max_single_asset_weight <= 1),
    max_drawdown_limit      NUMERIC(9, 8) NOT NULL CHECK (max_drawdown_limit > 0 AND max_drawdown_limit <= 1),
    max_annual_volatility   NUMERIC(9, 8) NOT NULL CHECK (max_annual_volatility > 0),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE assets (
    asset_id   VARCHAR(32) PRIMARY KEY CHECK (char_length(trim(asset_id)) > 0),
    name       VARCHAR(120) NOT NULL CHECK (char_length(trim(name)) > 0),
    category   VARCHAR(16) NOT NULL CHECK (category IN ('EQUITY', 'BOND', 'GOLD', 'CASH')),
    currency   CHAR(3) NOT NULL CHECK (currency = 'INR'),
    risk_tier  SMALLINT NOT NULL CHECK (risk_tier BETWEEN 1 AND 5),
    tradable   BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (
        (asset_id = 'CASH_INR' AND category = 'CASH' AND tradable = FALSE)
        OR (asset_id <> 'CASH_INR' AND category <> 'CASH' AND tradable = TRUE)
    )
);

CREATE TABLE client_restricted_assets (
    client_id  VARCHAR(32) NOT NULL REFERENCES clients(client_id) ON DELETE RESTRICT,
    asset_id   VARCHAR(32) NOT NULL REFERENCES assets(asset_id) ON DELETE RESTRICT,
    reason     VARCHAR(160) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (client_id, asset_id),
    CHECK (asset_id <> 'CASH_INR')
);

CREATE TABLE portfolios (
    portfolio_id    VARCHAR(48) PRIMARY KEY CHECK (char_length(trim(portfolio_id)) > 0),
    client_id       VARCHAR(32) NOT NULL UNIQUE REFERENCES clients(client_id) ON DELETE RESTRICT,
    base_currency   CHAR(3) NOT NULL CHECK (base_currency = 'INR'),
    cash_balance    NUMERIC(20, 2) NOT NULL CHECK (cash_balance >= 0),
    account_version BIGINT NOT NULL DEFAULT 0 CHECK (account_version >= 0),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE positions (
    portfolio_id VARCHAR(48) NOT NULL REFERENCES portfolios(portfolio_id) ON DELETE RESTRICT,
    asset_id     VARCHAR(32) NOT NULL REFERENCES assets(asset_id) ON DELETE RESTRICT,
    quantity     NUMERIC(24, 6) NOT NULL CHECK (quantity >= 0),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (portfolio_id, asset_id),
    CHECK (asset_id <> 'CASH_INR')
);

CREATE INDEX idx_positions_asset_id ON positions (asset_id);

CREATE TABLE target_allocations (
    portfolio_id  VARCHAR(48) NOT NULL REFERENCES portfolios(portfolio_id) ON DELETE RESTRICT,
    asset_id      VARCHAR(32) NOT NULL REFERENCES assets(asset_id) ON DELETE RESTRICT,
    target_weight NUMERIC(7, 6) NOT NULL CHECK (target_weight >= 0 AND target_weight <= 1),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (portfolio_id, asset_id)
);

CREATE INDEX idx_target_allocations_asset_id ON target_allocations (asset_id);

CREATE TABLE market_prices (
    asset_id    VARCHAR(32) NOT NULL REFERENCES assets(asset_id) ON DELETE RESTRICT,
    tick        INTEGER NOT NULL CHECK (tick >= 0),
    currency    CHAR(3) NOT NULL CHECK (currency = 'INR'),
    price       NUMERIC(20, 4) NOT NULL CHECK (price > 0),
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (asset_id, tick)
);

CREATE INDEX idx_market_prices_tick ON market_prices (tick);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_market_prices_tick;
DROP TABLE IF EXISTS market_prices;
DROP INDEX IF EXISTS idx_target_allocations_asset_id;
DROP TABLE IF EXISTS target_allocations;
DROP INDEX IF EXISTS idx_positions_asset_id;
DROP TABLE IF EXISTS positions;
DROP TABLE IF EXISTS portfolios;
DROP TABLE IF EXISTS client_restricted_assets;
DROP TABLE IF EXISTS assets;
DROP TABLE IF EXISTS clients;

-- +goose StatementEnd
