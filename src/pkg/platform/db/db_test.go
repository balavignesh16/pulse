package db

import (
	"context"
	"io"
	"testing"
	"time"

	"pulse/src/pkg/config"
	"pulse/src/pkg/platform/logging"
)

func TestPingNilPoolReturnsError(t *testing.T) {
	if err := Ping(context.Background(), nil); err == nil {
		t.Fatal("expected error when pinging nil pool")
	}
}

func TestConnectAndWaitRespectsContextCancellation(t *testing.T) {
	logger, err := logging.NewWithWriter(io.Discard, "error", "json")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()

	cfg := config.DatabaseConfig{
		Host:           "127.0.0.1",
		Port:           1, // unreachable closed port
		User:           "pulse",
		Password:       "example_only",
		Name:           "pulse",
		SSLMode:        "disable",
		ConnectTimeout: 5 * time.Second,
		MaxConns:       2,
	}

	_, err = ConnectAndWait(ctx, cfg, logger)
	if err == nil {
		t.Fatal("expected ConnectAndWait to fail when context times out against unreachable port")
	}
}
