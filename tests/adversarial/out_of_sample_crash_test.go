package adversarial_test

import (
	"context"
	"testing"
	"time"

	"pulse/src/pkg/simulation"
	"pulse/tests/internal/pgtest"
)

func TestAdversarialOutOfSampleSeedsAndExtremeRegimes(t *testing.T) {
	cases := []struct {
		name    string
		runID   string
		seed    uint64
		profile simulation.RegimeProfile
		ticks   int
	}{
		{
			name:    "out_of_sample_markov_seed_1",
			runID:   "RUN-OOS-MARKOV-1",
			seed:    987654321,
			profile: simulation.ProfileMarkov,
			ticks:   80,
		},
		{
			name:    "out_of_sample_whipsaw_seed_2",
			runID:   "RUN-OOS-WHIPSAW-2",
			seed:    20261299,
			profile: simulation.ProfileHighVol,
			ticks:   80,
		},
		{
			name:    "sharp_crash_stress_100_ticks",
			runID:   "RUN-STRESS-CRASH-100",
			seed:    555666777,
			profile: simulation.ProfileSharpCrash,
			ticks:   100,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool, _ := pgtest.SetupMigratedSeededDB(t)
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()

			coord, _, _, _ := pgtest.NewCoordinator(t, pool)
			cfg := simulation.DefaultRunConfig(tc.runID, "SCEN-"+tc.runID, tc.seed, tc.profile, 6)
			cfg.TotalTicks = tc.ticks

			sum, err := coord.Run(ctx, cfg)
			if err != nil {
				t.Fatalf("%s failed: %v", tc.name, err)
			}
			if sum.Status != "COMPLETED" || sum.CompletedTick != tc.ticks || !sum.Invariants.AllSatisfied {
				t.Fatalf("%s invariant/completion failure: status=%s tick=%d inv=%+v", tc.name, sum.Status, sum.CompletedTick, sum.Invariants)
			}
			t.Logf("%s: elapsed_ms=%d proposals=%d approved=%d rejected=%d executions=%d fees=%s",
				tc.name, sum.ElapsedMS, sum.TotalProposals, sum.TotalApproved, sum.TotalRejected, sum.TotalExecutions, sum.TotalFeesINR)
		})
	}
}
