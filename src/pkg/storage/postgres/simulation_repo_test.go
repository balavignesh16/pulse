package postgres

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"pulse/src/pkg/audit"
	"pulse/src/pkg/domain"
)

func TestSimulationRepositoryNilGuards(t *testing.T) {
	if _, err := NewSimulationRepository(nil); err == nil {
		t.Fatal("expected NewSimulationRepository(nil) error")
	}
	ctx := context.Background()
	var nilRepo *SimulationRepository
	if _, err := nilRepo.LoadSimulationClients(ctx); err == nil {
		t.Fatal("expected error for nil repository")
	}
	repo, _ := NewSimulationRepository(&pgxpool.Pool{})
	if _, err := repo.LoadSimulationClients(nil); err == nil {
		t.Fatal("expected error for nil context")
	}
	if err := repo.PersistEvaluatedBatch(ctx, "RUN-1", []domain.TradeProposal{{}}, nil, nil, nil, nil); err == nil {
		t.Fatal("expected error for nil audit recorder")
	}
	if err := repo.PersistEvaluatedBatch(ctx, "RUN-1", []domain.TradeProposal{{}}, []string{"a"}, nil, nil, &audit.Recorder{}); err == nil {
		t.Fatal("expected error for mismatched slice lengths")
	}
}
