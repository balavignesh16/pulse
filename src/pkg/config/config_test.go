package config

import (
	"strings"
	"testing"
	"time"
)

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := values[k]
		return v, ok
	}
}

func TestLoadFromLookupDefaults(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{}))
	if err != nil {
		t.Fatalf("expected default config to succeed, got error: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Fatalf("expected default HTTPAddr :8080, got %q", cfg.HTTPAddr)
	}
	if cfg.DB.IsConfigured() {
		t.Fatalf("expected DB not configured when no credentials provided")
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Fatalf("expected default ShutdownTimeout 10s, got %v", cfg.ShutdownTimeout)
	}
}

func TestLoadFromLookupRequireDBWithoutCredsFails(t *testing.T) {
	_, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_REQUIRE_DB": "true",
	}))
	if err == nil {
		t.Fatal("expected validation error when PULSE_REQUIRE_DB=true without DB credentials")
	}
}

func TestLoadFromLookupDatabaseDSN(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_REQUIRE_DB":  "true",
		"POSTGRES_HOST":     "postgres",
		"POSTGRES_PORT":     "5432",
		"POSTGRES_USER":     "pulse_user",
		"POSTGRES_PASSWORD": "example_only_password",
		"POSTGRES_DB":       "pulse_db",
		"POSTGRES_SSLMODE":  "disable",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	dsn := cfg.DB.DSN()
	if !strings.Contains(dsn, "postgres://pulse_user:example_only_password@postgres:5432/pulse_db") {
		t.Fatalf("unexpected DSN: %s", dsn)
	}
}

func TestLoadFromLookupInvalidLogLevel(t *testing.T) {
	_, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_LOG_LEVEL": "verbose",
	}))
	if err == nil {
		t.Fatal("expected error for unsupported log level")
	}
}

func TestLoadFromLookupAutoMigrateSeedAndMaxConnsOverflow(t *testing.T) {
	if _, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_AUTO_MIGRATE": "true",
	})); err == nil {
		t.Fatal("expected error when PULSE_AUTO_MIGRATE=true without DB config")
	}
	if _, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_AUTO_SEED": "true",
	})); err == nil {
		t.Fatal("expected error when PULSE_AUTO_SEED=true without DB config")
	}
	if _, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_DB_MAX_CONNS": "9999999999999",
	})); err == nil {
		t.Fatal("expected int32 overflow guard error for PULSE_DB_MAX_CONNS")
	}
}

func TestLoadFromLookupComplianceHMACKeyRules(t *testing.T) {
	if _, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_COMPLIANCE_HMAC_KEY": "short-key",
	})); err == nil {
		t.Fatal("expected error for short PULSE_COMPLIANCE_HMAC_KEY (< 16 bytes)")
	}
	if _, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_ENV": "production",
	})); err == nil {
		t.Fatal("expected error when PULSE_ENV=production without PULSE_COMPLIANCE_HMAC_KEY")
	}
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"PULSE_ENV":                 "production",
		"PULSE_COMPLIANCE_HMAC_KEY": "prod-strong-hmac-secret-key-0123456789",
	}))
	if err != nil {
		t.Fatalf("expected valid production HMAC key config, got %v", err)
	}
	if cfg.ComplianceHMACKey != "prod-strong-hmac-secret-key-0123456789" {
		t.Fatalf("unexpected ComplianceHMACKey stored")
	}
}
