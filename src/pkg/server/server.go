package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// ReadinessChecker checks whether external dependencies (such as PostgreSQL) are ready.
type ReadinessChecker interface {
	Ready(ctx context.Context) (detail string, err error)
}

type staticReadiness struct {
	detail string
	err    error
}

func (s staticReadiness) Ready(context.Context) (string, error) {
	return s.detail, s.err
}

// NewStaticReadiness constructs a ReadinessChecker that always reports detail and err
// (used to represent configured-but-unreachable dependencies instead of nil "not_configured").
func NewStaticReadiness(detail string, err error) ReadinessChecker {
	return staticReadiness{detail: detail, err: err}
}

// Server wraps the HTTP foundation server and its lifecycle handlers.
type Server struct {
	httpServer *http.Server
	logger     *slog.Logger
	readiness  ReadinessChecker
	api        *simController
	staticDir  string
}

// New constructs the minimal HTTP server exposing liveness (/healthz) and readiness (/readyz).
func New(addr string, logger *slog.Logger, readiness ReadinessChecker) *Server {
	return NewWithAPI(addr, logger, readiness, nil)
}

// NewWithAPI constructs the HTTP server with optional PostgreSQL-backed dashboard API and static UI.
func NewWithAPI(addr string, logger *slog.Logger, readiness ReadinessChecker, apiCfg *APIConfig) *Server {
	var sc *simController
	var staticDir string
	if apiCfg != nil {
		sc = newSimController(apiCfg.Pool, apiCfg.ComplianceHMACKey)
		staticDir = apiCfg.StaticDir
	}
	s := &Server{
		logger:    logger,
		readiness: readiness,
		api:       sc,
		staticDir: staticDir,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.registerAPIRoutes(mux)

	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return s
}

// Handler exposes the underlying http.Handler for in-process httptest verification.
func (s *Server) Handler() http.Handler {
	return s.httpServer.Handler
}

// Start begins listening on l (or the configured address when l is nil) and serves
// until Shutdown is called or an unrecoverable listener error occurs.
func (s *Server) Start(l net.Listener) error {
	var err error
	if l != nil {
		s.logger.Info("http server listening", "addr", l.Addr().String())
		err = s.httpServer.Serve(l)
	} else {
		s.logger.Info("http server listening", "addr", s.httpServer.Addr)
		err = s.httpServer.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown gracefully drains active HTTP connections and stops any active simulation within ctx.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down http server")
	s.api.shutdown()
	return s.httpServer.Shutdown(ctx)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "pulse",
	})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if s.readiness == nil {
		writeJSON(w, http.StatusOK, map[string]string{
			"status":   "ready",
			"database": "not_configured",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	detail, err := s.readiness.Ready(ctx)
	if err != nil {
		s.logger.Warn("readiness check failed", "database", detail, "error", err.Error())
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status":   "not_ready",
			"database": detail,
			"error":    "database unavailable",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":   "ready",
		"database": detail,
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
