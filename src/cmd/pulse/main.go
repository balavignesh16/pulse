package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/config"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
	"pulse/src/pkg/platform/db"
	"pulse/src/pkg/platform/logging"
	"pulse/src/pkg/server"
	"pulse/src/pkg/simulation"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

type dbReadiness struct {
	pool *pgxpool.Pool
}

func (r dbReadiness) Ready(ctx context.Context) (string, error) {
	if err := db.Ping(ctx, r.pool); err != nil {
		return "disconnected", err
	}
	return "connected", nil
}

// resolveReadiness returns nil only when no database is configured. If a database
// is configured but startup connection failed, it returns an explicit unavailable
// readiness checker so /readyz reports 503 instead of a false 200 not_configured (F-01).
func resolveReadiness(dbConfigured bool, pool *pgxpool.Pool, connectErr error) server.ReadinessChecker {
	if !dbConfigured {
		return nil
	}
	if pool == nil {
		if connectErr == nil {
			connectErr = errors.New("database pool not initialized")
		}
		return server.NewStaticReadiness("disconnected", connectErr)
	}
	return dbReadiness{pool: pool}
}

func buildProductionComplianceEngine(rawKey string) (*compliance.Engine, string, error) {
	fp, err := simulation.ComputeKeyFingerprint([]byte(rawKey))
	if err != nil {
		return nil, "", err
	}
	eng, err := compliance.NewEngine([]byte(rawKey))
	if err != nil {
		return nil, "", err
	}
	return eng, fp, nil
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "run HTTP /healthz probe against local server and exit")
	simulate := flag.Bool("simulate", false, "run full PostgreSQL multi-agent simulation and exit")
	runID := flag.String("run-id", "", "unique simulation run ID (auto-generated when omitted)")
	scenarioID := flag.String("scenario-id", "PULSE-50x504", "deterministic scenario identifier")
	simSeed := flag.Uint64("seed", seed.DefaultSeed, "deterministic market PRNG seed")
	regimeProfile := flag.String("regime", string(simulation.ProfileFullCycle), "regime profile: full-cycle|normal|whipsaw|crash|markov")
	totalTicks := flag.Int("ticks", domain.SimulationTotalTicks, "simulation horizon ticks")
	workers := flag.Int("workers", 4, "bounded per-tick worker count")
	resumeRunID := flag.String("resume-run-id", "", "existing ABORTED/FAILED run_id to resume")
	flag.Parse()

	cfg, err := config.LoadFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(1)
	}

	if *healthcheck {
		if err := runHealthcheck(cfg.HTTPAddr); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	logger, err := logging.New(cfg.LogLevel, cfg.LogFormat)
	if err != nil {
		fmt.Fprintf(os.Stderr, "logger initialization error: %v\n", err)
		os.Exit(1)
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var pool *pgxpool.Pool
	var connectErr error
	if cfg.DB.IsConfigured() {
		pool, connectErr = db.ConnectAndWait(rootCtx, cfg.DB, logger)
		if connectErr != nil {
			if cfg.RequireDB {
				logger.Error("required database unavailable on startup", "error", connectErr.Error())
				os.Exit(1)
			}
			logger.Warn("database configured but unreachable; /readyz will report not_ready", "error", connectErr.Error())
		} else {
			defer pool.Close()
			if cfg.AutoMigrate {
				migrator, mErr := postgres.NewMigrator(pool)
				if mErr != nil {
					logger.Error("migrator initialization failed", "error", mErr.Error())
					os.Exit(1)
				}
				applied, upErr := migrator.Up(rootCtx)
				_ = migrator.Close()
				if upErr != nil {
					logger.Error("database migration failed", "error", upErr.Error())
					os.Exit(1)
				}
				logger.Info("database migrations verified", "applied_count", len(applied))
			}
			if cfg.AutoSeed {
				ds, dsErr := seed.GenerateDefaultDataset()
				if dsErr != nil {
					logger.Error("seed dataset generation failed", "error", dsErr.Error())
					os.Exit(1)
				}
				report, seedErr := postgres.SeedDataset(rootCtx, pool, ds)
				if seedErr != nil {
					logger.Error("database seeding failed", "error", seedErr.Error())
					os.Exit(1)
				}
				logger.Info("database seed verified", "clients_inserted", report.ClientsInserted, "portfolios_inserted", report.PortfoliosInserted)
			}
		}
	} else {
		logger.Info("database not configured; running foundation HTTP server only")
	}

	if *simulate {
		if pool == nil {
			logger.Error("simulation mode requires a connected PostgreSQL database")
			os.Exit(1)
		}
		compEng, keyFP, kErr := buildProductionComplianceEngine(cfg.ComplianceHMACKey)
		if kErr != nil {
			logger.Error("invalid or missing PULSE_COMPLIANCE_HMAC_KEY for simulation", "error", kErr.Error())
			os.Exit(1)
		}
		rec, rErr := audit.NewRecorder(pool)
		if rErr != nil {
			logger.Error("audit recorder init failed", "error", rErr.Error())
			os.Exit(1)
		}
		execEng, eErr := execution.NewEngine(pool, compEng, rec)
		if eErr != nil {
			logger.Error("execution engine init failed", "error", eErr.Error())
			os.Exit(1)
		}
		coord, cErr := simulation.NewCoordinator(pool, compEng, keyFP, rec, execEng)
		if cErr != nil {
			logger.Error("simulation coordinator init failed", "error", cErr.Error())
			os.Exit(1)
		}
		effectiveRunID := strings.TrimSpace(*runID)
		if effectiveRunID == "" {
			if strings.TrimSpace(*resumeRunID) != "" {
				effectiveRunID = strings.TrimSpace(*resumeRunID)
			} else {
				effectiveRunID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
			}
		}
		simCfg := simulation.DefaultRunConfig(effectiveRunID, *scenarioID, *simSeed, simulation.RegimeProfile(*regimeProfile), *workers)
		simCfg.TotalTicks = *totalTicks
		simCfg.ResumeRunID = strings.TrimSpace(*resumeRunID)

		summary, simErr := coord.Run(rootCtx, simCfg)
		outBytes, _ := json.MarshalIndent(summary, "", "  ")
		fmt.Println(string(outBytes))
		if simErr != nil {
			logger.Error("simulation failed", "run_id", effectiveRunID, "error", simErr.Error())
			os.Exit(1)
		}
		logger.Info("simulation completed", "run_id", summary.RunID, "elapsed_ms", summary.ElapsedMS, "executions", summary.TotalExecutions)
		return
	}

	readiness := resolveReadiness(cfg.DB.IsConfigured(), pool, connectErr)
	staticDir := ""
	if info, statErr := os.Stat("web/dist"); statErr == nil && info.IsDir() {
		staticDir = "web/dist"
	}
	srv := server.NewWithAPI(cfg.HTTPAddr, logger, readiness, &server.APIConfig{
		Pool:              pool,
		ComplianceHMACKey: cfg.ComplianceHMACKey,
		StaticDir:         staticDir,
	})
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(nil)
	}()

	logger.Info("pulse foundation started", "env", cfg.AppEnv, "http_addr", cfg.HTTPAddr)

	select {
	case <-rootCtx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil {
			logger.Error("http server terminated unexpectedly", "error", err.Error())
			os.Exit(1)
		}
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown error", "error", err.Error())
		os.Exit(1)
	}
	logger.Info("pulse foundation stopped cleanly")
}

func runHealthcheck(httpAddr string) error {
	_, port, err := net.SplitHostPort(httpAddr)
	if err != nil {
		port = strings.TrimPrefix(httpAddr, ":")
		if port == "" {
			port = "8080"
		}
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}
