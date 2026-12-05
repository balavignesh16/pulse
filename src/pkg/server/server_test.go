package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"pulse/src/pkg/platform/logging"
)

type stubReadiness struct {
	detail string
	err    error
}

func (s stubReadiness) Ready(context.Context) (string, error) {
	return s.detail, s.err
}

func TestHealthzEndpoint(t *testing.T) {
	logger, err := logging.NewWithWriter(io.Discard, "info", "json")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	srv := New(":0", logger, nil)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if body["status"] != "ok" || body["service"] != "pulse" {
		t.Fatalf("unexpected /healthz body: %#v", body)
	}
}

func TestReadyzEndpointStates(t *testing.T) {
	logger, _ := logging.NewWithWriter(io.Discard, "info", "json")

	t.Run("not configured", func(t *testing.T) {
		srv := New(":0", logger, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
	})

	t.Run("connected", func(t *testing.T) {
		srv := New(":0", logger, stubReadiness{detail: "connected"})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
	})

	t.Run("database down", func(t *testing.T) {
		srv := New(":0", logger, stubReadiness{detail: "disconnected", err: errors.New("connection refused")})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 Service Unavailable, got %d", rec.Code)
		}
	})

	t.Run("configured but unreachable via static readiness", func(t *testing.T) {
		srv := New(":0", logger, NewStaticReadiness("disconnected", errors.New("secret-dsn-details")))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 Service Unavailable, got %d", rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode JSON: %v", err)
		}
		if body["database"] != "disconnected" || body["error"] != "database unavailable" {
			t.Fatalf("unexpected /readyz error payload: %#v", body)
		}
	})
}
