package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"pulse/src/pkg/domain"
)

// ErrPortfolioNotFound indicates no portfolio row exists for the requested client or portfolio ID.
var ErrPortfolioNotFound = errors.New("portfolio not found")

// LockedPortfolio represents a persistent portfolio snapshot read inside a
// serialized SELECT ... FOR UPDATE transaction boundary.
type LockedPortfolio struct {
	PortfolioID    string
	ClientID       string
	BaseCurrency   domain.Currency
	CashBalance    domain.Money
	AccountVersion int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// PortfolioRepository provides transactional PostgreSQL access and per-client
// SELECT ... FOR UPDATE row locking without implementing execution or compliance logic.
type PortfolioRepository struct {
	pool *pgxpool.Pool
}

// NewPortfolioRepository constructs a PortfolioRepository backed by pool.
func NewPortfolioRepository(pool *pgxpool.Pool) (*PortfolioRepository, error) {
	if pool == nil {
		return nil, errors.New("postgres pool must not be nil")
	}
	return &PortfolioRepository{pool: pool}, nil
}

// UpdateCashWithLock demonstrates PULSE's per-client serialization pattern (ADR-015):
//
//  1. BEGIN transaction (READ COMMITTED)
//  2. Lock the single client's portfolio row with SELECT ... FOR UPDATE
//  3. Read current cash_balance and account_version
//  4. Invoke fn to compute signed cash delta
//  5. Validate non-negative updated cash at ScaleMoney (2dp)
//  6. Update cash_balance and increment account_version
//  7. COMMIT (or ROLLBACK on any error or context cancellation)
//
// Operations on different clients lock disjoint rows and proceed concurrently;
// operations on the same client serialize strictly on the row lock.
func (r *PortfolioRepository) UpdateCashWithLock(
	ctx context.Context,
	clientID string,
	fn func(ctx context.Context, current LockedPortfolio) (delta decimal.Decimal, err error),
) (LockedPortfolio, error) {
	if r == nil || r.pool == nil {
		return LockedPortfolio{}, errors.New("repository is not initialized")
	}
	if fn == nil {
		return LockedPortfolio{}, errors.New("update callback must not be nil")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return LockedPortfolio{}, fmt.Errorf("begin portfolio lock tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	current, err := lockPortfolioRow(ctx, tx, clientID)
	if err != nil {
		return LockedPortfolio{}, err
	}

	if err := ctx.Err(); err != nil {
		return LockedPortfolio{}, err
	}

	delta, err := fn(ctx, current)
	if err != nil {
		return LockedPortfolio{}, err
	}

	nextCash := domain.RoundMoney(current.CashBalance.Amount.Add(delta))
	if nextCash.IsNegative() {
		return LockedPortfolio{}, fmt.Errorf("updated cash balance must be non-negative, got %s %s", nextCash.String(), current.BaseCurrency)
	}

	var updated LockedPortfolio
	var currencyStr, cashStr string
	err = tx.QueryRow(ctx, `
		UPDATE portfolios
		SET cash_balance = $1,
		    account_version = account_version + 1,
		    updated_at = NOW()
		WHERE portfolio_id = $2
		RETURNING portfolio_id, client_id, base_currency, cash_balance::text, account_version, created_at, updated_at`,
		formatMoneyHalfEven(nextCash),
		current.PortfolioID,
	).Scan(
		&updated.PortfolioID,
		&updated.ClientID,
		&currencyStr,
		&cashStr,
		&updated.AccountVersion,
		&updated.CreatedAt,
		&updated.UpdatedAt,
	)
	if err != nil {
		return LockedPortfolio{}, fmt.Errorf("update locked portfolio %s: %w", current.PortfolioID, err)
	}

	parsedCash, err := parseMoney(cashStr, currencyStr, domain.RoundMoney)
	if err != nil {
		return LockedPortfolio{}, err
	}
	updated.BaseCurrency = domain.Currency(currencyStr)
	updated.CashBalance = parsedCash

	if err := tx.Commit(ctx); err != nil {
		return LockedPortfolio{}, fmt.Errorf("commit portfolio lock tx: %w", err)
	}
	return updated, nil
}

// GetPortfolio reads the current persisted state of a client's portfolio without locking.
func (r *PortfolioRepository) GetPortfolio(ctx context.Context, clientID string) (LockedPortfolio, error) {
	if r == nil || r.pool == nil {
		return LockedPortfolio{}, errors.New("repository is not initialized")
	}
	var p LockedPortfolio
	var currencyStr, cashStr string
	err := r.pool.QueryRow(ctx, `
		SELECT portfolio_id, client_id, base_currency, cash_balance::text, account_version, created_at, updated_at
		FROM portfolios
		WHERE client_id = $1`,
		clientID,
	).Scan(
		&p.PortfolioID,
		&p.ClientID,
		&currencyStr,
		&cashStr,
		&p.AccountVersion,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return LockedPortfolio{}, fmt.Errorf("%w: client %s", ErrPortfolioNotFound, clientID)
	}
	if err != nil {
		return LockedPortfolio{}, fmt.Errorf("query portfolio %s: %w", clientID, err)
	}
	parsedCash, err := parseMoney(cashStr, currencyStr, domain.RoundMoney)
	if err != nil {
		return LockedPortfolio{}, err
	}
	p.BaseCurrency = domain.Currency(currencyStr)
	p.CashBalance = parsedCash
	return p, nil
}

// UpsertPosition persists a validated non-cash position quantity rounded using
// the documented half-even policy (ScaleQuantity = 6dp).
func (r *PortfolioRepository) UpsertPosition(ctx context.Context, portfolioID string, pos domain.Position) error {
	if r == nil || r.pool == nil {
		return errors.New("repository is not initialized")
	}
	formattedQty, err := preparePositionWrite(pos)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO positions (portfolio_id, asset_id, quantity, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (portfolio_id, asset_id)
		DO UPDATE SET quantity = EXCLUDED.quantity, updated_at = NOW()`,
		portfolioID, string(pos.AssetID), formattedQty,
	)
	if err != nil {
		return fmt.Errorf("upsert position %s/%s: %w", portfolioID, pos.AssetID, err)
	}
	return nil
}

// GetPositions loads all persisted positions for portfolioID with ScaleQuantity precision.
func (r *PortfolioRepository) GetPositions(ctx context.Context, portfolioID string) (map[domain.AssetID]domain.Position, error) {
	if r == nil || r.pool == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT asset_id, quantity::text
		FROM positions
		WHERE portfolio_id = $1`,
		portfolioID,
	)
	if err != nil {
		return nil, fmt.Errorf("query positions %s: %w", portfolioID, err)
	}
	defer rows.Close()

	out := make(map[domain.AssetID]domain.Position)
	for rows.Next() {
		var assetStr, qtyStr string
		if err := rows.Scan(&assetStr, &qtyStr); err != nil {
			return nil, fmt.Errorf("scan position: %w", err)
		}
		qty, err := parseRoundedDecimal(qtyStr, domain.RoundQuantity)
		if err != nil {
			return nil, fmt.Errorf("parse position quantity %q: %w", qtyStr, err)
		}
		id := domain.AssetID(assetStr)
		out[id] = domain.Position{AssetID: id, Quantity: qty}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// InsertMarketPrice stores a legacy (run_id=”) validated MarketPrice rounded using
// the documented half-even policy (ScalePrice = 4dp).
func (r *PortfolioRepository) InsertMarketPrice(ctx context.Context, mp domain.MarketPrice) error {
	if r == nil || r.pool == nil {
		return errors.New("repository is not initialized")
	}
	formattedPrice, err := prepareMarketPriceWrite(mp)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO market_prices (run_id, asset_id, tick, currency, price)
		VALUES ('', $1, $2, $3, $4)`,
		string(mp.AssetID), mp.Tick, string(mp.Price.Currency), formattedPrice,
	)
	if err != nil {
		return fmt.Errorf("insert market price %s@%d: %w", mp.AssetID, mp.Tick, err)
	}
	return nil
}

// GetMarketPricesAtTick loads all legacy (run_id=”) persisted market prices for a
// given simulation tick with ScalePrice (4dp) precision.
func (r *PortfolioRepository) GetMarketPricesAtTick(ctx context.Context, tick int) (map[domain.AssetID]domain.MarketPrice, error) {
	if r == nil || r.pool == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT asset_id, tick, currency, price::text
		FROM market_prices
		WHERE run_id = '' AND tick = $1`,
		tick,
	)
	if err != nil {
		return nil, fmt.Errorf("query market prices tick %d: %w", tick, err)
	}
	defer rows.Close()

	out := make(map[domain.AssetID]domain.MarketPrice)
	for rows.Next() {
		var assetStr, curStr, priceStr string
		var rowTick int
		if err := rows.Scan(&assetStr, &rowTick, &curStr, &priceStr); err != nil {
			return nil, fmt.Errorf("scan market price: %w", err)
		}
		m, err := parseMoney(priceStr, curStr, domain.RoundPrice)
		if err != nil {
			return nil, err
		}
		id := domain.AssetID(assetStr)
		out[id] = domain.MarketPrice{AssetID: id, Tick: rowTick, Price: m}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetTargetAllocations loads and validates persisted target weights for portfolioID.
func (r *PortfolioRepository) GetTargetAllocations(ctx context.Context, portfolioID string) (domain.AllocationWeights, error) {
	if r == nil || r.pool == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT asset_id, target_weight::text
		FROM target_allocations
		WHERE portfolio_id = $1`,
		portfolioID,
	)
	if err != nil {
		return nil, fmt.Errorf("query target allocations %s: %w", portfolioID, err)
	}
	defer rows.Close()

	out := make(domain.AllocationWeights)
	for rows.Next() {
		var assetStr, weightStr string
		if err := rows.Scan(&assetStr, &weightStr); err != nil {
			return nil, fmt.Errorf("scan target allocation: %w", err)
		}
		w, err := parseRoundedDecimal(weightStr, domain.RoundWeight)
		if err != nil {
			return nil, fmt.Errorf("parse target weight %q: %w", weightStr, err)
		}
		out[domain.AssetID(assetStr)] = w
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := out.Validate(); err != nil {
		return nil, fmt.Errorf("persisted target allocations for %s: %w", portfolioID, err)
	}
	return out, nil
}

func lockPortfolioRow(ctx context.Context, tx pgx.Tx, clientID string) (LockedPortfolio, error) {
	var p LockedPortfolio
	var currencyStr, cashStr string
	err := tx.QueryRow(ctx, `
		SELECT portfolio_id, client_id, base_currency, cash_balance::text, account_version, created_at, updated_at
		FROM portfolios
		WHERE client_id = $1
		FOR UPDATE`,
		clientID,
	).Scan(
		&p.PortfolioID,
		&p.ClientID,
		&currencyStr,
		&cashStr,
		&p.AccountVersion,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return LockedPortfolio{}, fmt.Errorf("%w: client %s", ErrPortfolioNotFound, clientID)
	}
	if err != nil {
		return LockedPortfolio{}, fmt.Errorf("lock portfolio %s: %w", clientID, err)
	}
	parsedCash, err := parseMoney(cashStr, currencyStr, domain.RoundMoney)
	if err != nil {
		return LockedPortfolio{}, err
	}
	p.BaseCurrency = domain.Currency(currencyStr)
	p.CashBalance = parsedCash
	return p, nil
}

func preparePositionWrite(pos domain.Position) (string, error) {
	if err := pos.Validate(); err != nil {
		return "", err
	}
	return formatQuantityHalfEven(pos.Quantity), nil
}

func prepareMarketPriceWrite(mp domain.MarketPrice) (string, error) {
	if err := mp.Validate(); err != nil {
		return "", err
	}
	rounded := domain.RoundPrice(mp.Price.Amount)
	if !rounded.IsPositive() {
		return "", fmt.Errorf("market price for %s at tick %d rounds to non-positive %s %s", mp.AssetID, mp.Tick, rounded.String(), mp.Price.Currency)
	}
	return rounded.StringFixed(domain.ScalePrice), nil
}

func formatMoneyHalfEven(d decimal.Decimal) string {
	return domain.RoundMoney(d).StringFixed(domain.ScaleMoney)
}

func formatQuantityHalfEven(d decimal.Decimal) string {
	return domain.RoundQuantity(d).StringFixed(domain.ScaleQuantity)
}

func formatWeightHalfEven(d decimal.Decimal) string {
	return domain.RoundWeight(d).StringFixed(domain.ScaleWeight)
}

func formatMetricHalfEven(d decimal.Decimal) string {
	return domain.RoundMetric(d).StringFixed(domain.ScaleMetric)
}

func parseRoundedDecimal(raw string, roundFn func(decimal.Decimal) decimal.Decimal) (decimal.Decimal, error) {
	d, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, err
	}
	return roundFn(d), nil
}

func parseMoney(amountStr, currencyStr string, roundFn func(decimal.Decimal) decimal.Decimal) (domain.Money, error) {
	amt, err := parseRoundedDecimal(amountStr, roundFn)
	if err != nil {
		return domain.Money{}, fmt.Errorf("parse monetary decimal %q: %w", amountStr, err)
	}
	return domain.NewMoney(amt, domain.Currency(currencyStr))
}
