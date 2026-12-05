package smoke_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"pulse/src/pkg/config"
	"pulse/src/pkg/platform/logging"
	"pulse/src/pkg/server"
)

func TestFoundationServerLifecycle(t *testing.T) {
	cfg, err := config.LoadFromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("load default config: %v", err)
	}

	logger, err := logging.NewWithWriter(io.Discard, cfg.LogLevel, cfg.LogFormat)
	if err != nil {
		t.Fatalf("init logger: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}

	srv := server.New(listener.Addr().String(), logger, nil)
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(listener)
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + listener.Addr().String() + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /healthz, got %d", resp.StatusCode)
	}

	var payload map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode /healthz response: %v", err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("expected status=ok, got %#v", payload)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("graceful shutdown: %v", err)
	}

	if err := <-errCh; err != nil {
		t.Fatalf("server returned unexpected error after shutdown: %v", err)
	}
}
