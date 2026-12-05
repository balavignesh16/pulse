package postgres

import (
	"context"
	"io/fs"
	"strings"
	"testing"

	"pulse/src/pkg/storage/migrations"
	"pulse/src/pkg/storage/seed"
)

func TestEmbeddedMigrationsStructure(t *testing.T) {
	entries, err := fs.ReadDir(migrations.Files, ".")
	if err != nil {
		t.Fatalf("read embedded migrations dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one embedded SQL migration")
	}

	rawBytes, err := fs.ReadFile(migrations.Files, "00001_initial_schema.sql")
	if err != nil {
		t.Fatalf("read 00001_initial_schema.sql: %v", err)
	}
	sqlText := string(rawBytes)

	requiredTokens := []string{
		"-- +goose Up",
		"-- +goose Down",
		"CREATE TABLE clients",
		"CREATE TABLE assets",
		"CREATE TABLE client_restricted_assets",
		"CREATE TABLE portfolios",
		"CREATE TABLE positions",
		"CREATE TABLE target_allocations",
		"CREATE TABLE market_prices",
		"NUMERIC(20, 2)",
		"NUMERIC(24, 6)",
		"NUMERIC(7, 6)",
		"NUMERIC(9, 8)",
		"NUMERIC(20, 4)",
		"asset_id <> 'CASH_INR'",
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(sqlText, tok) {
			t.Fatalf("00001_initial_schema.sql missing expected SQL token %q", tok)
		}
	}

	upper := strings.ToUpper(sqlText)
	if strings.Contains(upper, " FLOAT") || strings.Contains(upper, " REAL") || strings.Contains(upper, " DOUBLE PRECISION") {
		t.Fatal("schema must use NUMERIC, never FLOAT/REAL/DOUBLE PRECISION")
	}

	rawM2, err := fs.ReadFile(migrations.Files, "00002_enforce_registered_assets.sql")
	if err != nil {
		t.Fatalf("read 00002_enforce_registered_assets.sql: %v", err)
	}
	sqlM2 := string(rawM2)
	m2Tokens := []string{
		"-- +goose Up",
		"-- +goose Down",
		"chk_assets_registered_universe",
		"'EQ_BROAD'",
		"'EQ_LARGECAP'",
		"'EQ_MIDCAP'",
		"'BOND_GOV_SHORT'",
		"'BOND_GOV_MED'",
		"'BOND_CORP_HG'",
		"'GOLD'",
		"'CASH_INR'",
	}
	for _, tok := range m2Tokens {
		if !strings.Contains(sqlM2, tok) {
			t.Fatalf("00002_enforce_registered_assets.sql missing expected SQL token %q", tok)
		}
	}

	rawM4, err := fs.ReadFile(migrations.Files, "00004_simulation_run_tables.sql")
	if err != nil {
		t.Fatalf("read 00004_simulation_run_tables.sql: %v", err)
	}
	sqlM4 := string(rawM4)
	m4Tokens := []string{
		"-- +goose Up",
		"-- +goose Down",
		"CREATE TABLE simulation_runs",
		"CREATE TABLE portfolio_valuations",
		"PRIMARY KEY (run_id, asset_id, tick)",
		"uq_audit_events_single_execution",
		"uq_audit_events_single_proposal",
		"uq_audit_events_single_decision",
		"PRIMARY KEY (asset_id, tick)",
	}
	for _, tok := range m4Tokens {
		if !strings.Contains(sqlM4, tok) {
			t.Fatalf("00004_simulation_run_tables.sql missing expected SQL token %q", tok)
		}
	}
	upperM4 := strings.ToUpper(sqlM4)
	if strings.Contains(upperM4, " FLOAT") || strings.Contains(upperM4, " REAL") || strings.Contains(upperM4, " DOUBLE PRECISION") {
		t.Fatal("00004 migration must use NUMERIC, never FLOAT/REAL/DOUBLE PRECISION")
	}
}

func TestNilPoolGuards(t *testing.T) {
	ctx := context.Background()
	if _, err := NewMigrator(nil); err == nil {
		t.Fatal("expected NewMigrator(nil) error")
	}
	if _, err := NewPortfolioRepository(nil); err == nil {
		t.Fatal("expected NewPortfolioRepository(nil) error")
	}
	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("generate default dataset: %v", err)
	}
	if _, err := SeedDataset(ctx, nil, ds); err == nil {
		t.Fatal("expected SeedDataset(nil) error")
	}
}
