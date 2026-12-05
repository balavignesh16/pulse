package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/src/pkg/platform/logging"
	"pulse/src/pkg/storage/postgres"
	"pulse/src/pkg/storage/seed"
)

func openTestAPIPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("PULSE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PULSE_TEST_DATABASE_URL not set; skipping live PostgreSQL API test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin postgres pool: %v", err)
	}
	schemaName := fmt.Sprintf("pulse_api_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schemaName)); err != nil {
		adminPool.Close()
		t.Fatalf("create schema %s: %v", schemaName, err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		t.Fatalf("parse DSN: %v", err)
	}
	cfg.MaxConns = 10
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, fmt.Sprintf("SET search_path TO %s", schemaName))
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
		t.Fatalf("create test pool: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = adminPool.Exec(cleanCtx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schemaName))
		adminPool.Close()
	})

	migrator, err := postgres.NewMigrator(pool)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	if _, err := migrator.Up(ctx); err != nil {
		_ = migrator.Close()
		t.Fatalf("migrator.Up: %v", err)
	}
	_ = migrator.Close()

	ds, err := seed.GenerateDefaultDataset()
	if err != nil {
		t.Fatalf("GenerateDefaultDataset: %v", err)
	}
	if _, err := postgres.SeedDataset(ctx, pool, ds); err != nil {
		t.Fatalf("SeedDataset: %v", err)
	}
	return pool
}

func TestAPIHealthDoesNotExposeSecrets(t *testing.T) {
	logger, _ := logging.NewWithWriter(io.Discard, "info", "json")
	secretKey := "super-secret-hmac-key-must-not-leak!"
	srv := NewWithAPI(":0", logger, nil, &APIConfig{
		ComplianceHMACKey: secretKey,
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secretKey) {
		t.Fatalf("secret HMAC key leaked in /api/v1/health response: %s", rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if body["simulation_configured"] != false {
		t.Fatalf("expected simulation_configured=false without pool, got %#v", body["simulation_configured"])
	}
}

func TestAPISimulationStartCancelResumeAndReadEndpoints(t *testing.T) {
	pool := openTestAPIPool(t)
	logger, _ := logging.NewWithWriter(io.Discard, "info", "json")
	secretKey := "pulse-api-test-hmac-key-32-bytes!!"
	srv := NewWithAPI(":0", logger, stubReadiness{detail: "connected"}, &APIConfig{
		Pool:              pool,
		ComplianceHMACKey: secretKey,
	})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	// 1. Start a 30-tick simulation, then cancel it mid-run, then resume to completion.
	startPayload := []byte(`{"run_id":"API-RUN-1","scenario_id":"API-SCEN","seed":20261204,"regime_profile":"whipsaw","total_ticks":30,"worker_count":4}`)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/runs", bytes.NewReader(startPayload)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/v1/runs expected 202, got %d: %s", rec.Code, rec.Body.String())
	}

	// Deterministically wait until at least 1 execution has committed in PostgreSQL, then cancel mid-run.
	waitExecDeadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(waitExecDeadline) {
		getRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1", nil))
		if getRec.Code == http.StatusOK {
			var runResp struct {
				Status     string `json:"status"`
				LiveCounts *struct {
					Executions int `json:"executions"`
				} `json:"live_counts"`
			}
			if _ = json.Unmarshal(getRec.Body.Bytes(), &runResp); runResp.LiveCounts != nil && runResp.LiveCounts.Executions >= 1 {
				break
			}
			if runResp.Status == "COMPLETED" || runResp.Status == "FAILED" {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancelRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(cancelRec, httptest.NewRequest(http.MethodPost, "/api/v1/runs/API-RUN-1/cancel", nil))
	if cancelRec.Code != http.StatusAccepted && cancelRec.Code != http.StatusConflict {
		t.Fatalf("POST /cancel unexpected status %d: %s", cancelRec.Code, cancelRec.Body.String())
	}

	// Wait for active simulation goroutine to finish/abort.
	deadline := time.Now().Add(30 * time.Second)
	var status, errMsg string
	for time.Now().Before(deadline) {
		getRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1", nil))
		if getRec.Code == http.StatusOK {
			var runResp struct {
				Status       string `json:"status"`
				ErrorMessage string `json:"error_message"`
			}
			_ = json.Unmarshal(getRec.Body.Bytes(), &runResp)
			status = runResp.Status
			errMsg = runResp.ErrorMessage
			if status == "ABORTED" || status == "COMPLETED" || status == "FAILED" {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status == "" {
		t.Fatal("timed out waiting for API-RUN-1 initial status")
	}
	t.Logf("initial run status=%s err=%q", status, errMsg)

	if status == "ABORTED" || status == "FAILED" {
		resumeRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(resumeRec, httptest.NewRequest(http.MethodPost, "/api/v1/runs/API-RUN-1/resume", nil))
		if resumeRec.Code != http.StatusAccepted {
			t.Fatalf("POST /resume expected 202, got %d: %s", resumeRec.Code, resumeRec.Body.String())
		}
		deadline = time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			getRec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1", nil))
			var runResp struct {
				Status       string `json:"status"`
				ErrorMessage string `json:"error_message"`
			}
			_ = json.Unmarshal(getRec.Body.Bytes(), &runResp)
			status = runResp.Status
			errMsg = runResp.ErrorMessage
			if status == "COMPLETED" || status == "FAILED" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if status != "COMPLETED" {
		t.Fatalf("expected final status COMPLETED, got %s (err=%q)", status, errMsg)
	}

	// 2. Verify all read endpoints return accurate 50-client, decision, execution, and verified audit data.
	clientsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(clientsRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1/clients", nil))
	if clientsRec.Code != http.StatusOK {
		t.Fatalf("GET /clients expected 200, got %d: %s", clientsRec.Code, clientsRec.Body.String())
	}
	var clientsBody struct {
		Clients []clientSummaryDTO `json:"clients"`
	}
	if err := json.Unmarshal(clientsRec.Body.Bytes(), &clientsBody); err != nil || len(clientsBody.Clients) != 50 {
		t.Fatalf("expected 50 clients, got len=%d err=%v", len(clientsBody.Clients), err)
	}

	cDetailRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(cDetailRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1/clients/CLIENT-001", nil))
	if cDetailRec.Code != http.StatusOK {
		t.Fatalf("GET /clients/CLIENT-001 expected 200, got %d", cDetailRec.Code)
	}
	var cDetail struct {
		Holdings   []holdingDTO        `json:"holdings"`
		Valuations []valuationPointDTO `json:"valuations"`
	}
	if err := json.Unmarshal(cDetailRec.Body.Bytes(), &cDetail); err != nil || len(cDetail.Holdings) != 8 || len(cDetail.Valuations) != 31 {
		t.Fatalf("expected 8 holdings and 31 valuations (ticks 0..30), got holdings=%d vals=%d err=%v", len(cDetail.Holdings), len(cDetail.Valuations), err)
	}

	decRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(decRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1/decisions?limit=10", nil))
	if decRec.Code != http.StatusOK {
		t.Fatalf("GET /decisions expected 200, got %d", decRec.Code)
	}

	execRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(execRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1/executions?limit=10", nil))
	if execRec.Code != http.StatusOK {
		t.Fatalf("GET /executions expected 200, got %d", execRec.Code)
	}

	auditRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(auditRec, httptest.NewRequest(http.MethodGet, "/api/v1/runs/API-RUN-1/audit?limit=10", nil))
	if auditRec.Code != http.StatusOK {
		t.Fatalf("GET /audit expected 200, got %d", auditRec.Code)
	}
	var auditBody struct {
		ChainVerification struct {
			Verified bool `json:"verified"`
		} `json:"chain_verification"`
		Completeness struct {
			Complete bool `json:"complete"`
		} `json:"completeness"`
	}
	if err := json.Unmarshal(auditRec.Body.Bytes(), &auditBody); err != nil || !auditBody.ChainVerification.Verified || !auditBody.Completeness.Complete {
		t.Fatalf("expected verified & complete audit, got %+v err=%v", auditBody, err)
	}
}
