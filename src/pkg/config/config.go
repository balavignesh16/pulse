package config

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds application startup and runtime infrastructure configuration.
// Financial and simulation parameters are intentionally excluded until Phase 1/2.
type Config struct {
	AppEnv            string
	HTTPAddr          string
	LogLevel          string
	LogFormat         string
	ShutdownTimeout   time.Duration
	RequireDB         bool
	AutoMigrate       bool
	AutoSeed          bool
	ComplianceHMACKey string
	DB                DatabaseConfig
}

// DatabaseConfig holds PostgreSQL connection and readiness settings.
type DatabaseConfig struct {
	URL            string
	Host           string
	Port           int
	User           string
	Password       string
	Name           string
	SSLMode        string
	ConnectTimeout time.Duration
	MaxConns       int32
}

// LoadFromEnv reads configuration from process environment variables using safe,
// non-secret defaults. Real credentials must never be hardcoded here.
func LoadFromEnv() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup reads configuration using a custom lookup function, enabling
// deterministic unit testing without mutating global process environment state.
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		AppEnv:            getString(lookup, "PULSE_ENV", "development"),
		HTTPAddr:          getString(lookup, "PULSE_HTTP_ADDR", ":8080"),
		LogLevel:          strings.ToLower(getString(lookup, "PULSE_LOG_LEVEL", "info")),
		LogFormat:         strings.ToLower(getString(lookup, "PULSE_LOG_FORMAT", "json")),
		ShutdownTimeout:   10 * time.Second,
		RequireDB:         false,
		ComplianceHMACKey: getString(lookup, "PULSE_COMPLIANCE_HMAC_KEY", ""),
		DB: DatabaseConfig{
			URL:            getString(lookup, "DATABASE_URL", ""),
			Host:           getString(lookup, "POSTGRES_HOST", "localhost"),
			Port:           5432,
			User:           getString(lookup, "POSTGRES_USER", ""),
			Password:       getString(lookup, "POSTGRES_PASSWORD", ""),
			Name:           getString(lookup, "POSTGRES_DB", "pulse"),
			SSLMode:        getString(lookup, "POSTGRES_SSLMODE", "disable"),
			ConnectTimeout: 30 * time.Second,
			MaxConns:       10,
		},
	}

	var err error
	if cfg.ShutdownTimeout, err = getDuration(lookup, "PULSE_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.RequireDB, err = getBool(lookup, "PULSE_REQUIRE_DB", cfg.RequireDB); err != nil {
		return Config{}, err
	}
	if cfg.AutoMigrate, err = getBool(lookup, "PULSE_AUTO_MIGRATE", cfg.AutoMigrate); err != nil {
		return Config{}, err
	}
	if cfg.AutoSeed, err = getBool(lookup, "PULSE_AUTO_SEED", cfg.AutoSeed); err != nil {
		return Config{}, err
	}
	if cfg.DB.Port, err = getInt(lookup, "POSTGRES_PORT", cfg.DB.Port); err != nil {
		return Config{}, err
	}
	if cfg.DB.ConnectTimeout, err = getDuration(lookup, "PULSE_DB_CONNECT_TIMEOUT", cfg.DB.ConnectTimeout); err != nil {
		return Config{}, err
	}
	maxConnsInt, err := getInt(lookup, "PULSE_DB_MAX_CONNS", int(cfg.DB.MaxConns))
	if err != nil {
		return Config{}, err
	}
	if maxConnsInt < 1 || maxConnsInt > math.MaxInt32 {
		return Config{}, fmt.Errorf("PULSE_DB_MAX_CONNS must be in [1, %d], got %d", math.MaxInt32, maxConnsInt)
	}
	cfg.DB.MaxConns = int32(maxConnsInt)

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks structural configuration invariants.
func (c Config) Validate() error {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return fmt.Errorf("PULSE_HTTP_ADDR must not be empty")
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("unsupported PULSE_LOG_LEVEL %q (expected debug|info|warn|error)", c.LogLevel)
	}
	switch c.LogFormat {
	case "json", "text":
	default:
		return fmt.Errorf("unsupported PULSE_LOG_FORMAT %q (expected json|text)", c.LogFormat)
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("PULSE_SHUTDOWN_TIMEOUT must be positive")
	}
	if c.DB.Port < 1 || c.DB.Port > 65535 {
		return fmt.Errorf("POSTGRES_PORT out of range: %d", c.DB.Port)
	}
	if c.DB.ConnectTimeout <= 0 {
		return fmt.Errorf("PULSE_DB_CONNECT_TIMEOUT must be positive")
	}
	if c.RequireDB && !c.DB.IsConfigured() {
		return fmt.Errorf("database required (PULSE_REQUIRE_DB=true) but neither DATABASE_URL nor POSTGRES_USER is set")
	}
	if (c.AutoMigrate || c.AutoSeed) && !c.DB.IsConfigured() {
		return fmt.Errorf("PULSE_AUTO_MIGRATE / PULSE_AUTO_SEED require database configuration")
	}
	if key := strings.TrimSpace(c.ComplianceHMACKey); key != "" && len([]byte(key)) < 16 {
		return fmt.Errorf("PULSE_COMPLIANCE_HMAC_KEY must be at least 16 bytes")
	}
	if strings.EqualFold(strings.TrimSpace(c.AppEnv), "production") && strings.TrimSpace(c.ComplianceHMACKey) == "" {
		return fmt.Errorf("PULSE_COMPLIANCE_HMAC_KEY is required when PULSE_ENV=production")
	}
	return nil
}

// IsConfigured reports whether enough information was provided to attempt a PostgreSQL connection.
func (d DatabaseConfig) IsConfigured() bool {
	return strings.TrimSpace(d.URL) != "" || strings.TrimSpace(d.User) != ""
}

// DSN builds a PostgreSQL connection string from either DATABASE_URL or discrete parameters.
func (d DatabaseConfig) DSN() string {
	if strings.TrimSpace(d.URL) != "" {
		return d.URL
	}
	u := &url.URL{
		Scheme: "postgres",
		Host:   fmt.Sprintf("%s:%d", d.Host, d.Port),
		Path:   "/" + d.Name,
	}
	if d.Password != "" {
		u.User = url.UserPassword(d.User, d.Password)
	} else if d.User != "" {
		u.User = url.User(d.User)
	}
	q := u.Query()
	if d.SSLMode != "" {
		q.Set("sslmode", d.SSLMode)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func getString(lookup func(string) (string, bool), key, fallback string) string {
	if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func getInt(lookup func(string) (string, bool), key string, fallback int) (int, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("invalid integer for %s: %w", key, err)
	}
	return parsed, nil
}

func getBool(lookup func(string) (string, bool), key string, fallback bool) (bool, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return false, fmt.Errorf("invalid boolean for %s: %w", key, err)
	}
	return parsed, nil
}

func getDuration(lookup func(string) (string, bool), key string, fallback time.Duration) (time.Duration, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("invalid duration for %s: %w", key, err)
	}
	return parsed, nil
}
