package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"pulse/src/pkg/platform/logging"
	"pulse/src/pkg/server"
	"pulse/src/pkg/simulation"
)

func TestBuildProductionComplianceEngine_FailClosed(t *testing.T) {
	if _, _, err := buildProductionComplianceEngine(""); !errors.Is(err, simulation.ErrMissingComplianceHMACKey) {
		t.Fatalf("expected ErrMissingComplianceHMACKey on empty key, got %v", err)
	}
	if _, _, err := buildProductionComplianceEngine("too-short-15b"); !errors.Is(err, simulation.ErrMissingComplianceHMACKey) {
		t.Fatalf("expected ErrMissingComplianceHMACKey on short key, got %v", err)
	}
	eng, fp, err := buildProductionComplianceEngine("pulse-local-dev-hmac-key-32-bytes!")
	if err != nil || eng == nil || len(fp) != 16 {
		t.Fatalf("expected valid compliance engine and 16-char fingerprint, got eng=%v fp=%q err=%v", eng, fp, err)
	}
}

func TestResolveReadiness_F01Regression(t *testing.T) {
	logger, err := logging.NewWithWriter(io.Discard, "error", "json")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	t.Run("not configured returns 200 not_configured", func(t *testing.T) {
		r := resolveReadiness(false, nil, nil)
		srv := server.New(":0", logger, r)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["status"] != "ready" || body["database"] != "not_configured" {
			t.Fatalf("unexpected body: %#v", body)
		}
	})

	t.Run("configured but unreachable returns 503 while /healthz remains 200", func(t *testing.T) {
		r := resolveReadiness(true, nil, errors.New("dial tcp 127.0.0.1:5432: connection refused"))
		srv := server.New(":0", logger, r)

		healthRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if healthRec.Code != http.StatusOK {
			t.Fatalf("expected /healthz 200 OK, got %d", healthRec.Code)
		}

		readyRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(readyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if readyRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected /readyz 503 Service Unavailable, got %d", readyRec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(readyRec.Body.Bytes(), &body)
		if body["status"] != "not_ready" || body["database"] != "disconnected" {
			t.Fatalf("unexpected /readyz body: %#v", body)
		}
		if body["error"] != "database unavailable" {
			t.Fatalf("expected generic error message, got %q", body["error"])
		}
	})
}
