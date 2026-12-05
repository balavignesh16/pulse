-- +goose Up
-- +goose StatementBegin

ALTER TABLE assets
    ADD CONSTRAINT chk_assets_registered_universe CHECK (
        asset_id IN (
            'EQ_BROAD',
            'EQ_LARGECAP',
            'EQ_MIDCAP',
            'BOND_GOV_SHORT',
            'BOND_GOV_MED',
            'BOND_CORP_HG',
            'GOLD',
            'CASH_INR'
        )
    );

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE assets
    DROP CONSTRAINT IF EXISTS chk_assets_registered_universe;

-- +goose StatementEnd
