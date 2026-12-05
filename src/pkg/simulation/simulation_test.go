package simulation

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/src/pkg/audit"
	"pulse/src/pkg/compliance"
	"pulse/src/pkg/domain"
	"pulse/src/pkg/execution"
)

func TestNewCoordinatorAndFailClosedGuards(t *testing.T) {
	pool := &pgxpool.Pool{}
	comp, err := compliance.NewEngine([]byte("simulation-unit-test-secret-key-32b!"))
	if err != nil {
		t.Fatalf("compliance.NewEngine: %v", err)
	}
	rec, _ := audit.NewRecorder(pool)
	exec, _ := execution.NewEngine(pool, comp, rec)

	if _, err := NewCoordinator(nil, comp, "0123456789abcdef", rec, exec); !errors.Is(err, ErrCoordinatorUninitialized) {
		t.Fatalf("expected ErrCoordinatorUninitialized for nil pool, got %v", err)
	}
	if _, err := NewCoordinator(pool, nil, "0123456789abcdef", rec, exec); !errors.Is(err, ErrCoordinatorUninitialized) {
		t.Fatalf("expected ErrCoordinatorUninitialized for nil compliance, got %v", err)
	}
	if _, err := NewCoordinator(pool, comp, "short", rec, exec); !errors.Is(err, ErrMissingComplianceHMACKey) {
		t.Fatalf("expected ErrMissingComplianceHMACKey for invalid fingerprint, got %v", err)
	}

	coord, err := NewCoordinator(pool, comp, "0123456789abcdef", rec, exec)
	if err != nil {
		t.Fatalf("NewCoordinator unexpected error: %v", err)
	}
	if _, err := coord.Run(nil, DefaultRunConfig("r1", "s1", 1, ProfileFullCycle, 2)); !errors.Is(err, ErrNilContext) {
		t.Fatalf("expected ErrNilContext, got %v", err)
	}
	var nilCoord *Coordinator
	if _, err := nilCoord.Run(context.Background(), DefaultRunConfig("r1", "s1", 1, ProfileFullCycle, 2)); !errors.Is(err, ErrCoordinatorUninitialized) {
		t.Fatalf("expected ErrCoordinatorUninitialized for nil coord, got %v", err)
	}
}

func TestRunConfigValidationAndKeyFingerprint(t *testing.T) {
	cfg := DefaultRunConfig("RUN-1", "SCEN-1", 20261204, ProfileFullCycle, 4)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config valid expected, got %v", err)
	}
	if cfg.TotalTicks != domain.SimulationTotalTicks || cfg.RollingWindow != 20 || cfg.DrawdownWindow != 0 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	bad := cfg
	bad.RunID = ""
	if err := bad.Validate(); !errors.Is(err, ErrInvalidRunConfig) {
		t.Fatalf("expected ErrInvalidRunConfig for blank RunID, got %v", err)
	}

	bad = cfg
	bad.WorkerCount = 0
	if err := bad.Validate(); !errors.Is(err, ErrInvalidRunConfig) {
		t.Fatalf("expected ErrInvalidRunConfig for WorkerCount=0, got %v", err)
	}

	bad = cfg
	bad.ResumeRunID = "OTHER-RUN"
	if err := bad.Validate(); !errors.Is(err, ErrInvalidRunConfig) {
		t.Fatalf("expected ErrInvalidRunConfig for mismatched ResumeRunID, got %v", err)
	}

	bad = cfg
	bad.RegimeProfile = RegimeProfile("bogus")
	if err := bad.Validate(); !errors.Is(err, ErrInvalidRunConfig) {
		t.Fatalf("expected ErrInvalidRunConfig for unknown profile, got %v", err)
	}

	for _, prof := range []RegimeProfile{ProfileNormalGrowth, ProfileHighVol, ProfileSharpCrash, ProfileMarkov} {
		pCfg := cfg
		pCfg.RegimeProfile = prof
		if err := pCfg.Validate(); err != nil {
			t.Fatalf("profile %s failed validation: %v", prof, err)
		}
	}

	if _, err := ComputeKeyFingerprint([]byte("too-short")); !errors.Is(err, ErrMissingComplianceHMACKey) {
		t.Fatalf("expected ErrMissingComplianceHMACKey for short key, got %v", err)
	}
	fp, err := ComputeKeyFingerprint([]byte("0123456789abcdef"))
	if err != nil || len(fp) != 16 {
		t.Fatalf("expected 16-char fingerprint, got %q err=%v", fp, err)
	}
}
