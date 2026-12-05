package concurrency_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/simulation"
	"pulse/src/pkg/storage/postgres"
	"pulse/tests/internal/pgtest"
)

// TestConcurrencyMultiWorkerSimulationWithLiveAuditAndReconcileReaders stresses
// multi-worker Coordinator execution (WorkerCount=12) concurrently with live audit
// hash-chain verification, run audit listing, and ledger reconciliation readers.
func TestConcurrencyMultiWorkerSimulationWithLiveAuditAndReconcileReaders(t *testing.T) {
	pool, ds := pgtest.SetupMigratedSeededDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	coord, _, rec, execEngine := pgtest.NewCoordinator(t, pool)
	repo, err := postgres.NewPortfolioRepository(pool)
	if err != nil {
		t.Fatalf("NewPortfolioRepository: %v", err)
	}

	lp, err := repo.GetPortfolio(ctx, ds.Clients[0].Client.ID)
	if err != nil {
		t.Fatalf("load initial portfolio for %s: %v", ds.Clients[0].Client.ID, err)
	}
	initialPortfolio := domain.Portfolio{
		ClientID:       lp.ClientID,
		BaseCurrency:   lp.BaseCurrency,
		Cash:           lp.CashBalance,
		AccountVersion: lp.AccountVersion,
		Positions:      map[domain.AssetID]domain.Position{},
	}

	cfg := simulation.DefaultRunConfig("RUN-CONCURRENCY-12W", "SCEN-CONCURRENCY-12W", 20261212, simulation.ProfileHighVol, 12)
	cfg.TotalTicks = 40

	doneCh := make(chan struct{})
	var readerErrs []error
	var readerMu sync.Mutex
	var readerCycles int
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-doneCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				chainRep, err := rec.VerifyChainIntegrity(ctx)
				if err != nil || !chainRep.Verified {
					readerMu.Lock()
					if err != nil {
						readerErrs = append(readerErrs, err)
					} else {
						readerErrs = append(readerErrs, context.DeadlineExceeded)
					}
					readerMu.Unlock()
					return
				}

				if _, err := rec.ListByRun(ctx, cfg.RunID); err != nil {
					readerMu.Lock()
					readerErrs = append(readerErrs, err)
					readerMu.Unlock()
					return
				}

				if _, err := execEngine.ReconcileClientLedger(ctx, initialPortfolio.ClientID, initialPortfolio); err != nil {
					readerMu.Lock()
					readerErrs = append(readerErrs, err)
					readerMu.Unlock()
					return
				}

				readerMu.Lock()
				readerCycles++
				readerMu.Unlock()
			}
		}
	}()

	sum, runErr := coord.Run(ctx, cfg)
	close(doneCh)
	wg.Wait()

	if runErr != nil {
		t.Fatalf("concurrent Coordinator.Run failed: %v", runErr)
	}
	if len(readerErrs) > 0 {
		t.Fatalf("concurrent reader observed errors: %v", readerErrs)
	}
	if sum.Status != "COMPLETED" || sum.CompletedTick != 40 || !sum.Invariants.AllSatisfied {
		t.Fatalf("unexpected simulation outcome: status=%s tick=%d inv=%+v", sum.Status, sum.CompletedTick, sum.Invariants)
	}

	t.Logf("12-worker concurrent simulation completed in %dms with %d live reader verification cycles and 0 errors",
		sum.ElapsedMS, readerCycles)
}
