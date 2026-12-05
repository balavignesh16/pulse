package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/storage/seed"
)

// SeedReport summarizes rows inserted during an idempotent seeding run.
type SeedReport struct {
	AssetsInserted       int
	ClientsInserted      int
	RestrictionsInserted int
	PortfoliosInserted   int
	AllocationsInserted  int
}

// ValidateSeedDataset enforces domain, registered-universe, and half-even scale
// invariants on a seed.Dataset prior to opening a database transaction.
func ValidateSeedDataset(ds seed.Dataset) error {
	if len(ds.Assets) == 0 || len(ds.Clients) == 0 {
		return errors.New("seed dataset must contain assets and clients")
	}
	for _, asset := range ds.Assets {
		if err := asset.Validate(); err != nil {
			return fmt.Errorf("validate asset %s: %w", asset.ID, err)
		}
		canonical, ok := domain.LookupAsset(asset.ID)
		if !ok {
			return fmt.Errorf("seed asset %s is not registered in DefaultUniverse", asset.ID)
		}
		if asset != canonical {
			return fmt.Errorf("seed asset %s definition %#v does not match canonical DefaultUniverse %#v", asset.ID, asset, canonical)
		}
	}
	for _, cs := range ds.Clients {
		if err := cs.Client.Validate(); err != nil {
			return err
		}
		if err := cs.InitialPortfolio.Validate(); err != nil {
			return err
		}
		if err := cs.TargetAllocations.Validate(); err != nil {
			return err
		}
		for _, ra := range cs.Restrictions.RestrictedAssets {
			if ra.AssetID == domain.AssetCashINR {
				return fmt.Errorf("client %s cannot restrict %s", cs.Client.ID, domain.AssetCashINR)
			}
			if !domain.IsRegisteredAsset(ra.AssetID) {
				return fmt.Errorf("client %s restricted asset %s is not registered in DefaultUniverse", cs.Client.ID, ra.AssetID)
			}
		}
	}
	return nil
}

// SeedDataset idempotently inserts registered assets, 50 deterministic clients,
// restrictions, initial portfolios, and target allocations inside a single PostgreSQL
// transaction. Repeated calls use ON CONFLICT DO NOTHING so existing balances and
// versions are preserved.
func SeedDataset(ctx context.Context, pool *pgxpool.Pool, ds seed.Dataset) (SeedReport, error) {
	if pool == nil {
		return SeedReport{}, errors.New("postgres pool must not be nil")
	}
	if err := ValidateSeedDataset(ds); err != nil {
		return SeedReport{}, err
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return SeedReport{}, fmt.Errorf("begin seed transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var report SeedReport

	for _, asset := range ds.Assets {
		tag, err := tx.Exec(ctx, `
			INSERT INTO assets (asset_id, name, category, currency, risk_tier, tradable)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (asset_id) DO NOTHING`,
			string(asset.ID), asset.Name, string(asset.Category), string(asset.Currency), asset.RiskTier, asset.Tradable,
		)
		if err != nil {
			return SeedReport{}, fmt.Errorf("insert asset %s: %w", asset.ID, err)
		}
		report.AssetsInserted += int(tag.RowsAffected())
	}

	for _, cs := range ds.Clients {
		tag, err := tx.Exec(ctx, `
			INSERT INTO clients (
				client_id, name, objective, risk_profile, base_currency, horizon_ticks,
				max_equity_weight, min_cash_weight, max_single_asset_weight,
				max_drawdown_limit, max_annual_volatility
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (client_id) DO NOTHING`,
			cs.Client.ID,
			cs.Client.Name,
			string(cs.Client.Objective),
			string(cs.Client.RiskProfile),
			string(cs.Client.BaseCurrency),
			cs.Client.HorizonTicks,
			formatWeightHalfEven(cs.Restrictions.MaxEquityWeight),
			formatWeightHalfEven(cs.Restrictions.MinCashWeight),
			formatWeightHalfEven(cs.Restrictions.MaxSingleAssetWeight),
			formatMetricHalfEven(cs.Restrictions.MaxDrawdownLimit),
			formatMetricHalfEven(cs.Restrictions.MaxAnnualVolatility),
		)
		if err != nil {
			return SeedReport{}, fmt.Errorf("insert client %s: %w", cs.Client.ID, err)
		}
		report.ClientsInserted += int(tag.RowsAffected())

		for _, ra := range cs.Restrictions.RestrictedAssets {
			rTag, err := tx.Exec(ctx, `
				INSERT INTO client_restricted_assets (client_id, asset_id, reason)
				VALUES ($1, $2, $3)
				ON CONFLICT (client_id, asset_id) DO NOTHING`,
				cs.Client.ID, string(ra.AssetID), ra.Reason,
			)
			if err != nil {
				return SeedReport{}, fmt.Errorf("insert restriction %s/%s: %w", cs.Client.ID, ra.AssetID, err)
			}
			report.RestrictionsInserted += int(rTag.RowsAffected())
		}

		pTag, err := tx.Exec(ctx, `
			INSERT INTO portfolios (portfolio_id, client_id, base_currency, cash_balance, account_version)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (client_id) DO NOTHING`,
			cs.PortfolioID,
			cs.Client.ID,
			string(cs.InitialPortfolio.BaseCurrency),
			formatMoneyHalfEven(cs.InitialPortfolio.Cash.Amount),
			cs.InitialPortfolio.AccountVersion,
		)
		if err != nil {
			return SeedReport{}, fmt.Errorf("insert portfolio %s: %w", cs.PortfolioID, err)
		}
		report.PortfoliosInserted += int(pTag.RowsAffected())

		// Only insert initial target allocations if this portfolio was freshly created
		// so re-seeding never alters an existing portfolio's targets.
		if pTag.RowsAffected() > 0 {
			for assetID, weight := range cs.TargetAllocations {
				aTag, err := tx.Exec(ctx, `
					INSERT INTO target_allocations (portfolio_id, asset_id, target_weight)
					VALUES ($1, $2, $3)
					ON CONFLICT (portfolio_id, asset_id) DO NOTHING`,
					cs.PortfolioID, string(assetID), formatWeightHalfEven(weight),
				)
				if err != nil {
					return SeedReport{}, fmt.Errorf("insert target allocation %s/%s: %w", cs.PortfolioID, assetID, err)
				}
				report.AllocationsInserted += int(aTag.RowsAffected())
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return SeedReport{}, fmt.Errorf("commit seed transaction: %w", err)
	}
	return report, nil
}
