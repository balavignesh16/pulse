package market

import (
	"errors"
	"math"
	"math/big"
	"sync"
	"testing"

	"github.com/shopspring/decimal"
)

func TestPRNGAlgorithmVersionAndSalts(t *testing.T) {
	if PRNGAlgorithmVersion != "splitmix64-pcg32-xsh-rr-v1" {
		t.Fatalf("PRNGAlgorithmVersion = %q, want %q", PRNGAlgorithmVersion, "splitmix64-pcg32-xsh-rr-v1")
	}

	cases := []struct {
		id       StreamID
		wantSalt uint64
		wantName string
	}{
		{id: StreamRegime, wantSalt: 0x243F6A8885A308D3, wantName: "StreamRegime"},
		{id: StreamFactors, wantSalt: 0x13198A2E03707344, wantName: "StreamFactors"},
		{id: StreamIdio, wantSalt: 0xA4093822299F31D0, wantName: "StreamIdio"},
	}

	for _, tc := range cases {
		if err := tc.id.Validate(); err != nil {
			t.Fatalf("%s Validate() unexpected error: %v", tc.wantName, err)
		}
		salt, err := tc.id.Salt()
		if err != nil {
			t.Fatalf("%s Salt() unexpected error: %v", tc.wantName, err)
		}
		if salt != tc.wantSalt {
			t.Fatalf("%s Salt() = 0x%016X, want 0x%016X", tc.wantName, salt, tc.wantSalt)
		}
		if got := tc.id.String(); got != tc.wantName {
			t.Fatalf("%v String() = %q, want %q", tc.id, got, tc.wantName)
		}
	}

	for _, bad := range []StreamID{0, 4, 255} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidStreamID) {
			t.Fatalf("StreamID(%d).Validate() error = %v, want ErrInvalidStreamID", bad, err)
		}
		if _, err := bad.Salt(); !errors.Is(err, ErrInvalidStreamID) {
			t.Fatalf("StreamID(%d).Salt() error = %v, want ErrInvalidStreamID", bad, err)
		}
		if _, err := NewStreamPRNG(12345, bad); !errors.Is(err, ErrInvalidStreamID) {
			t.Fatalf("NewStreamPRNG(12345, %d) error = %v, want ErrInvalidStreamID", bad, err)
		}
	}
}

func TestSplitMix64KnownAnswerVectors(t *testing.T) {
	// Independent canonical SplitMix64 (Vigna) reference outputs.
	cases := []struct {
		seed uint64
		want []uint64
	}{
		{
			seed: 0,
			want: []uint64{
				0xE220A8397B1DCDAF,
				0x6E789E6AA1B965F4,
				0x06C45D188009454F,
				0xF88BB8A8724C81EC,
			},
		},
		{
			seed: 1,
			want: []uint64{
				0x910A2DEC89025CC1,
				0xBEEB8DA1658EEC67,
				0xF893A2EEFB32555E,
				0x71C18690EE42C90B,
			},
		},
	}

	for _, tc := range cases {
		sm := NewSplitMix64(tc.seed)
		expectedState := tc.seed
		for i, want := range tc.want {
			got := sm.Next()
			expectedState += splitMix64Gamma
			if got != want {
				t.Fatalf("SplitMix64(%d) draw %d = 0x%016X, want 0x%016X", tc.seed, i, got, want)
			}
			if sm.State() != expectedState {
				t.Fatalf("SplitMix64(%d) state after draw %d = 0x%016X, want 0x%016X", tc.seed, i, sm.State(), expectedState)
			}
		}
	}

	var nilSM *SplitMix64
	if nilSM.State() != 0 {
		t.Fatalf("(*SplitMix64)(nil).State() = %d, want 0", nilSM.State())
	}
	assertPanicsWithError(t, ErrUninitializedPRNG, func() {
		nilSM.Next()
	})
}

func TestPCG32KnownAnswerVectors(t *testing.T) {
	// Canonical Melissa O'Neill PCG32 (XSH-RR) reference outputs.
	cases := []struct {
		name      string
		initState uint64
		initSeq   uint64
		wantInc   uint64
		wantOut   []uint32
	}{
		{
			name:      "canonical_42_54",
			initState: 42,
			initSeq:   54,
			wantInc:   0x000000000000006D,
			wantOut: []uint32{
				0xA15C02B7,
				0x7B47F409,
				0xBA1D3330,
				0x83D2F293,
				0xBFA4784B,
				0xCBED606E,
			},
		},
		{
			name:      "zero_seed_zero_seq",
			initState: 0,
			initSeq:   0,
			wantInc:   0x0000000000000001,
			wantOut: []uint32{
				0xE4C14788,
				0x379C6516,
				0x5C4AB3BB,
				0x601D23E0,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rng := NewPCG32(tc.initState, tc.initSeq)
			if err := rng.Validate(); err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
			if rng.Increment() != tc.wantInc {
				t.Fatalf("Increment() = 0x%016X, want 0x%016X", rng.Increment(), tc.wantInc)
			}
			for i, want := range tc.wantOut {
				got := rng.NextUint32()
				if got != want {
					t.Fatalf("draw %d = 0x%08X, want 0x%08X", i, got, want)
				}
			}
		})
	}
}

func TestPCG32InitializationAndOddIncrementValidation(t *testing.T) {
	seqInputs := []uint64{
		0,
		1,
		2,
		54,
		(1 << 62) - 1,
		1 << 63,
		math.MaxUint64 - 1,
		math.MaxUint64,
	}
	for _, seq := range seqInputs {
		rng := NewPCG32(999, seq)
		inc := rng.Increment()
		if (inc & 1) != 1 {
			t.Fatalf("NewPCG32(_, %d) produced even increment 0x%016X", seq, inc)
		}
		if inc != ((seq << 1) | 1) {
			t.Fatalf("NewPCG32(_, %d) increment = 0x%016X, want 0x%016X", seq, inc, (seq<<1)|1)
		}
		if err := rng.Validate(); err != nil {
			t.Fatalf("NewPCG32(_, %d) Validate() failed: %v", seq, err)
		}
	}

	// Uninitialized zero-value, forged even-increment, and nil generators must fail closed.
	invalidGenerators := []*PCG32{
		nil,
		{},
		{state: 12345, inc: 0},
		{state: 12345, inc: 2},
		{state: 12345, inc: math.MaxUint64 - 1},
	}
	for i, bad := range invalidGenerators {
		if err := bad.Validate(); !errors.Is(err, ErrUninitializedPRNG) {
			t.Fatalf("invalid generator %d Validate() error = %v, want ErrUninitializedPRNG", i, err)
		}
		if _, err := bad.TryNextUint32(); !errors.Is(err, ErrUninitializedPRNG) {
			t.Fatalf("invalid generator %d TryNextUint32() error = %v, want ErrUninitializedPRNG", i, err)
		}
		if _, err := bad.TryNextUint32N(10); !errors.Is(err, ErrUninitializedPRNG) {
			t.Fatalf("invalid generator %d TryNextUint32N(10) error = %v, want ErrUninitializedPRNG", i, err)
		}
		if _, err := bad.Clone(); !errors.Is(err, ErrUninitializedPRNG) {
			t.Fatalf("invalid generator %d Clone() error = %v, want ErrUninitializedPRNG", i, err)
		}
		assertPanicsWithError(t, ErrUninitializedPRNG, func() {
			bad.NextUint32()
		})
		assertPanicsWithError(t, ErrUninitializedPRNG, func() {
			bad.NextUint32N(10)
		})
	}
}

func TestStreamDeterminismAndDistinction(t *testing.T) {
	seeds := []uint64{0, 1, 20261204, math.MaxUint64}

	for _, masterSeed := range seeds {
		streamsA := NewPRNGStreams(masterSeed)
		streamsB := NewPRNGStreams(masterSeed)

		if err := streamsA.Validate(); err != nil {
			t.Fatalf("seed %d Validate() error: %v", masterSeed, err)
		}
		if err := streamsB.Validate(); err != nil {
			t.Fatalf("seed %d Validate() error: %v", masterSeed, err)
		}

		type streamTrace struct {
			id      StreamID
			state0  uint64
			inc     uint64
			outputs []uint32
		}
		traces := make([]streamTrace, 0, 3)

		for _, id := range []StreamID{StreamRegime, StreamFactors, StreamIdio} {
			sA, err := streamsA.Stream(id)
			if err != nil {
				t.Fatalf("streamsA.Stream(%s) error: %v", id, err)
			}
			sB, err := streamsB.Stream(id)
			if err != nil {
				t.Fatalf("streamsB.Stream(%s) error: %v", id, err)
			}
			direct, err := NewStreamPRNG(masterSeed, id)
			if err != nil {
				t.Fatalf("NewStreamPRNG(%d, %s) error: %v", masterSeed, id, err)
			}

			if sA.State() != sB.State() || sA.Increment() != sB.Increment() {
				t.Fatalf("seed %d stream %s initial mismatch between identical runs", masterSeed, id)
			}
			if sA.State() != direct.State() || sA.Increment() != direct.Increment() {
				t.Fatalf("seed %d stream %s mismatch against NewStreamPRNG", masterSeed, id)
			}

			out := make([]uint32, 64)
			for i := range out {
				a := sA.NextUint32()
				b := sB.NextUint32()
				d := direct.NextUint32()
				if a != b || a != d {
					t.Fatalf("seed %d stream %s draw %d mismatch: %d vs %d vs %d", masterSeed, id, i, a, b, d)
				}
				out[i] = a
			}
			traces = append(traces, streamTrace{id: id, state0: sA.State(), inc: sA.Increment(), outputs: out})
		}

		// All three streams must produce distinct states, increments, and sequences.
		for i := 0; i < len(traces); i++ {
			for j := i + 1; j < len(traces); j++ {
				if traces[i].inc == traces[j].inc && traces[i].state0 == traces[j].state0 {
					t.Fatalf("seed %d streams %s and %s collided in (state, inc)", masterSeed, traces[i].id, traces[j].id)
				}
				sameAll := true
				for k := range traces[i].outputs {
					if traces[i].outputs[k] != traces[j].outputs[k] {
						sameAll = false
						break
					}
				}
				if sameAll {
					t.Fatalf("seed %d streams %s and %s produced identical outputs", masterSeed, traces[i].id, traces[j].id)
				}
			}
		}

		// Stream separation: consuming StreamRegime must never perturb StreamFactors or StreamIdio.
		ref := NewPRNGStreams(masterSeed)
		adv := NewPRNGStreams(masterSeed)
		for range 5000 {
			adv.Regime.NextUint32()
		}
		for i := range 200 {
			if got, want := adv.Factors.NextUint32(), ref.Factors.NextUint32(); got != want {
				t.Fatalf("seed %d Factors draw %d perturbed by Regime draws: got %d want %d", masterSeed, i, got, want)
			}
			if got, want := adv.Idio.NextUint32(), ref.Idio.NextUint32(); got != want {
				t.Fatalf("seed %d Idio draw %d perturbed by Regime draws: got %d want %d", masterSeed, i, got, want)
			}
		}
	}
}

func TestBoundedSamplingRangeAndInvalidBounds(t *testing.T) {
	rng := NewPRNGStreams(20261204).Factors

	// Invalid bound == 0 must fail closed and preserve exact PRNG state.
	beforeState := rng.State()
	beforeInc := rng.Increment()
	if _, err := rng.TryNextUint32N(0); !errors.Is(err, ErrInvalidSampleBound) {
		t.Fatalf("TryNextUint32N(0) error = %v, want ErrInvalidSampleBound", err)
	}
	if rng.State() != beforeState || rng.Increment() != beforeInc {
		t.Fatalf("TryNextUint32N(0) mutated PRNG state: (%d,%d) -> (%d,%d)", beforeState, beforeInc, rng.State(), rng.Increment())
	}
	assertPanicsWithError(t, ErrInvalidSampleBound, func() {
		rng.NextUint32N(0)
	})
	if rng.State() != beforeState || rng.Increment() != beforeInc {
		t.Fatalf("NextUint32N(0) mutated PRNG state after panic")
	}

	bounds := []uint32{1, 2, 3, 7, 100, 10_000, 1_000_000, 1 << 20, math.MaxUint32}
	for _, bound := range bounds {
		for i := range 500 {
			v, err := rng.TryNextUint32N(bound)
			if err != nil {
				t.Fatalf("TryNextUint32N(%d) draw %d unexpected error: %v", bound, i, err)
			}
			if v >= bound {
				t.Fatalf("TryNextUint32N(%d) draw %d = %d >= bound", bound, i, v)
			}
		}
	}

	// Verify small non-power-of-two bound covers all buckets [0..6].
	seen := make([]bool, 7)
	for range 500 {
		seen[rng.NextUint32N(7)] = true
	}
	for bucket, ok := range seen {
		if !ok {
			t.Fatalf("NextUint32N(7) failed to cover bucket %d in 500 draws", bucket)
		}
	}
}

func TestRejectionSamplingBoundaryCases(t *testing.T) {
	t.Run("bound_one_single_step_zero", func(t *testing.T) {
		r1 := NewPCG32(123, 456)
		r2, err := r1.Clone()
		if err != nil {
			t.Fatalf("Clone() error: %v", err)
		}
		for i := range 25 {
			if got := r1.NextUint32N(1); got != 0 {
				t.Fatalf("NextUint32N(1) draw %d = %d, want 0", i, got)
			}
			r2.NextUint32()
			if r1.State() != r2.State() {
				t.Fatalf("NextUint32N(1) draw %d did not advance state once", i)
			}
		}
	})

	t.Run("power_of_two_threshold_zero", func(t *testing.T) {
		const bound uint32 = 1 << 31 // threshold = (-bound) % bound = 0
		r1 := NewPCG32(99, 77)
		r2, err := r1.Clone()
		if err != nil {
			t.Fatalf("Clone() error: %v", err)
		}
		for i := range 50 {
			got := r1.NextUint32N(bound)
			want := r2.NextUint32() % bound
			if got != want || r1.State() != r2.State() {
				t.Fatalf("power-of-two bound %d draw %d mismatch: got (%d, %d), want (%d, %d)",
					bound, i, got, r1.State(), want, r2.State())
			}
		}
	})

	t.Run("worst_case_threshold_triggers_rejection", func(t *testing.T) {
		bound := uint32((1 << 31) + 1) // threshold = 0x7FFFFFFF (~50% rejection rate)
		threshold := (-bound) % bound
		if threshold != 0x7FFFFFFF {
			t.Fatalf("unexpected threshold 0x%08X", threshold)
		}

		r1 := NewPCG32(2026, 1204)
		r2, err := r1.Clone()
		if err != nil {
			t.Fatalf("Clone() error: %v", err)
		}

		rejectedCount := 0
		for i := range 64 {
			got := r1.NextUint32N(bound)
			var want uint32
			for {
				raw := r2.NextUint32()
				if raw < threshold {
					rejectedCount++
					continue
				}
				want = raw % bound
				break
			}
			if got != want || r1.State() != r2.State() {
				t.Fatalf("rejection draw %d mismatch: got (%d,%d) want (%d,%d)", i, got, r1.State(), want, r2.State())
			}
		}
		if rejectedCount == 0 {
			t.Fatalf("expected at least one rejected draw for bound 0x%08X across 64 samples", bound)
		}
	})

	t.Run("max_uint32_rejects_exact_zero_raw_draw", func(t *testing.T) {
		// With oldstate = 0 and odd inc = 1, both step 1 (oldstate = 0) and
		// step 2 (oldstate = 1) produce xorshifted = 0 < threshold (1) for math.MaxUint32,
		// so NextUint32N(math.MaxUint32) must reject both zeros and accept step 3.
		r1 := &PCG32{state: 0, inc: 1}
		r2 := &PCG32{state: 0, inc: 1}

		firstRaw := r2.NextUint32()
		secondRaw := r2.NextUint32()
		thirdRaw := r2.NextUint32()
		if firstRaw != 0 || secondRaw != 0 || thirdRaw == 0 {
			t.Fatalf("unexpected raw outputs from {state:0, inc:1}: (%d, %d, %d)", firstRaw, secondRaw, thirdRaw)
		}

		got := r1.NextUint32N(math.MaxUint32)
		want := thirdRaw % math.MaxUint32
		if got != want || r1.State() != r2.State() {
			t.Fatalf("MaxUint32 zero-rejection mismatch: got (%d,%d), want (%d,%d)", got, r1.State(), want, r2.State())
		}
	})
}

func TestDeterministicReplayAndSeedSensitivity(t *testing.T) {
	runSequence := func(seed uint64) ([]uint32, [3]uint64) {
		s := NewPRNGStreams(seed)
		seq := make([]uint32, 0, 1200)
		for range 400 {
			seq = append(seq, s.Regime.NextUint32N(10_000))
			seq = append(seq, s.Factors.NextUint32N(1_000_000))
			seq = append(seq, s.Idio.NextUint32N(1_000_000))
		}
		return seq, [3]uint64{s.Regime.State(), s.Factors.State(), s.Idio.State()}
	}

	seq1, states1 := runSequence(20261204)
	seq2, states2 := runSequence(20261204)
	if states1 != states2 {
		t.Fatalf("replay terminal states differed: %v vs %v", states1, states2)
	}
	for i := range seq1 {
		if seq1[i] != seq2[i] {
			t.Fatalf("replay value mismatch at %d: %d vs %d", i, seq1[i], seq2[i])
		}
	}

	distinctPairs := [][2]uint64{
		{0, 1},
		{20261204, 20261205},
		{1 << 63, 0},
		{math.MaxUint64 - 1, math.MaxUint64},
	}
	for _, pair := range distinctPairs {
		aSeq, _ := runSequence(pair[0])
		bSeq, _ := runSequence(pair[1])
		identical := true
		for i := range aSeq {
			if aSeq[i] != bSeq[i] {
				identical = false
				break
			}
		}
		if identical {
			t.Fatalf("seeds %d and %d produced identical sequences", pair[0], pair[1])
		}
	}
}

func TestConcurrentIndependentPRNGInstances(t *testing.T) {
	const workers = 16
	const draws = 500

	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for w := range workers {
		seed := uint64(20261204 + w*97)
		wg.Add(1)
		go func(masterSeed uint64) {
			defer wg.Done()
			got := NewPRNGStreams(masterSeed)
			want := NewPRNGStreams(masterSeed)

			for i := range draws {
				gR, err := got.Regime.TryNextUint32N(10_000)
				if err != nil {
					errs <- err
					return
				}
				wR := want.Regime.NextUint32N(10_000)
				if gR != wR {
					errs <- errors.New("regime draw mismatch")
					return
				}
				if got.Factors.NextUint32N(1_000_000) != want.Factors.NextUint32N(1_000_000) {
					errs <- errors.New("factors draw mismatch")
					return
				}
				if got.Idio.NextUint32N(1_000_000) != want.Idio.NextUint32N(1_000_000) {
					errs <- errors.New("idio draw mismatch")
					return
				}
				_ = i
			}
		}(seed)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent PRNG worker failed: %v", err)
		}
	}
}

func TestPRNGStreamsValidation(t *testing.T) {
	var nilStreams *PRNGStreams
	if err := nilStreams.Validate(); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("(*PRNGStreams)(nil).Validate() = %v, want ErrUninitializedPRNG", err)
	}
	if _, err := nilStreams.Stream(StreamRegime); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("(*PRNGStreams)(nil).Stream(StreamRegime) = %v, want ErrUninitializedPRNG", err)
	}

	s := NewPRNGStreams(42)
	if _, err := s.Stream(StreamID(99)); !errors.Is(err, ErrInvalidStreamID) {
		t.Fatalf("Stream(99) error = %v, want ErrInvalidStreamID", err)
	}

	badVer := NewPRNGStreams(42)
	badVer.AlgorithmVersion = "invalid-version"
	if err := badVer.Validate(); err == nil {
		t.Fatal("Validate() accepted unexpected AlgorithmVersion")
	}

	missingStream := NewPRNGStreams(42)
	missingStream.Idio = &PCG32{}
	if _, err := missingStream.Stream(StreamIdio); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("Stream(StreamIdio) with zero PCG32 = %v, want ErrUninitializedPRNG", err)
	}
	if err := missingStream.Validate(); !errors.Is(err, ErrUninitializedPRNG) {
		t.Fatalf("Validate() with uninitialized Idio = %v, want ErrUninitializedPRNG", err)
	}

	// Verify defensive fail-closed guard used by NewPRNGStreams rejects invalid stream IDs.
	if p := mustStreamPRNG(42, StreamRegime); p.Validate() != nil {
		t.Fatal("mustStreamPRNG(42, StreamRegime) returned invalid stream")
	}
	assertPanicsWithError(t, ErrInvalidStreamID, func() {
		mustStreamPRNG(42, StreamID(99))
	})
}

func assertPanicsWithError(t *testing.T, wantErr error, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic matching %v, did not panic", wantErr)
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, wantErr) {
			t.Fatalf("panic value = %#v (%T), want error matching %v", r, r, wantErr)
		}
	}()
	fn()
}

func TestIrwinHallConstantsAndKnownAnswerVectors(t *testing.T) {
	if IrwinHallK != 12 {
		t.Fatalf("IrwinHallK = %d, want 12", IrwinHallK)
	}
	if IrwinHallM != 1_000_000 {
		t.Fatalf("IrwinHallM = %d, want 1000000", IrwinHallM)
	}

	type katEntry struct {
		want      string
		wantState uint64
	}
	cases := []struct {
		name string
		new  func() *PCG32
		want []katEntry
	}{
		{
			name: "pcg32_42_54",
			new:  func() *PCG32 { return NewPCG32(42, 54) },
			want: []katEntry{
				{want: "-1.574531", wantState: 15338585481445723404},
				{want: "1.297601", wantState: 2374603583655398880},
				{want: "-0.546285", wantState: 509044315432696436},
			},
		},
		{
			name: "streams_20261204_factors",
			new:  func() *PCG32 { return NewPRNGStreams(20261204).Factors },
			want: []katEntry{
				{want: "0.640258", wantState: 9229418052849339095},
				{want: "-1.601947", wantState: 15316344769047822387},
				{want: "1.075941", wantState: 14537558211799556815},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rTry := tc.new()
			rDirect := tc.new()
			for i, entry := range tc.want {
				wantDec := decimal.RequireFromString(entry.want)
				gotTry, err := rTry.TryNextIrwinHall()
				if err != nil {
					t.Fatalf("TryNextIrwinHall draw %d unexpected error: %v", i, err)
				}
				gotDirect := rDirect.NextIrwinHall()
				if !gotTry.Equal(wantDec) {
					t.Fatalf("TryNextIrwinHall draw %d = %s, want %s", i, gotTry.String(), wantDec.String())
				}
				if !gotDirect.Equal(wantDec) {
					t.Fatalf("NextIrwinHall draw %d = %s, want %s", i, gotDirect.String(), wantDec.String())
				}
				if rTry.State() != entry.wantState || rDirect.State() != entry.wantState {
					t.Fatalf("draw %d terminal state = (%d, %d), want %d", i, rTry.State(), rDirect.State(), entry.wantState)
				}
			}
		})
	}
}

func TestIrwinHallSupportBoundariesAndCentering(t *testing.T) {
	minBound := decimal.RequireFromString("-5.999994")
	maxBound := decimal.RequireFromString("5.999994")

	allMin := [IrwinHallK]uint32{}
	gotMin, err := IrwinHallFromDraws(allMin)
	if err != nil || !gotMin.Equal(minBound) {
		t.Fatalf("IrwinHallFromDraws(all 0) = (%s, %v), want (%s, nil)", gotMin, err, minBound)
	}

	var allMax [IrwinHallK]uint32
	for i := range allMax {
		allMax[i] = IrwinHallM - 1
	}
	gotMax, err := IrwinHallFromDraws(allMax)
	if err != nil || !gotMax.Equal(maxBound) {
		t.Fatalf("IrwinHallFromDraws(all 999999) = (%s, %v), want (%s, nil)", gotMax, err, maxBound)
	}

	// Exact centering and 10^-6 lattice spacing.
	var halfPairs [IrwinHallK]uint32
	var midZero [IrwinHallK]uint32
	var midPlusHalfMicro [IrwinHallK]uint32
	var midMinusHalfMicro [IrwinHallK]uint32
	for i := range IrwinHallK {
		if i%2 == 0 {
			halfPairs[i] = 0
			midZero[i] = 499_999
		} else {
			halfPairs[i] = IrwinHallM - 1
			midZero[i] = 500_000
		}
		midPlusHalfMicro[i] = 500_000
		midMinusHalfMicro[i] = 499_999
	}

	zHalfPairs, err := IrwinHallFromDraws(halfPairs)
	if err != nil || !zHalfPairs.IsZero() {
		t.Fatalf("symmetric extreme pairs = (%s, %v), want 0", zHalfPairs, err)
	}
	zMidZero, err := IrwinHallFromDraws(midZero)
	if err != nil || !zMidZero.IsZero() {
		t.Fatalf("symmetric mid pairs = (%s, %v), want 0", zMidZero, err)
	}
	zStepUp, err := IrwinHallFromDraws(midPlusHalfMicro)
	if err != nil || !zStepUp.Equal(decimal.RequireFromString("0.000006")) {
		t.Fatalf("all 500000 = (%s, %v), want 0.000006", zStepUp, err)
	}
	zStepDown, err := IrwinHallFromDraws(midMinusHalfMicro)
	if err != nil || !zStepDown.Equal(decimal.RequireFromString("-0.000006")) {
		t.Fatalf("all 499999 = (%s, %v), want -0.000006", zStepDown, err)
	}

	// Exact reflection antisymmetry: Z(u) + Z(M-1-u) == 0.
	sampleArray := [IrwinHallK]uint32{0, 1, 123, 4567, 89101, 499999, 500000, 612345, 777777, 888888, 999998, 999999}
	var mirrorArray [IrwinHallK]uint32
	for i, u := range sampleArray {
		mirrorArray[i] = (IrwinHallM - 1) - u
	}
	zOrig, err := IrwinHallFromDraws(sampleArray)
	if err != nil {
		t.Fatalf("IrwinHallFromDraws(sampleArray) error: %v", err)
	}
	zMirror, err := IrwinHallFromDraws(mirrorArray)
	if err != nil {
		t.Fatalf("IrwinHallFromDraws(mirrorArray) error: %v", err)
	}
	if !zOrig.Add(zMirror).IsZero() {
		t.Fatalf("antisymmetry failed: %s + %s != 0", zOrig, zMirror)
	}

	// Every sampled realization lies on the 10^-6 lattice within [-5.999994, +5.999994].
	rng := NewPRNGStreams(20261204).Idio
	for i := range 2000 {
		z, err := rng.TryNextIrwinHall()
		if err != nil {
			t.Fatalf("draw %d unexpected error: %v", i, err)
		}
		if z.LessThan(minBound) || z.GreaterThan(maxBound) {
			t.Fatalf("draw %d = %s outside [%s, %s]", i, z, minBound, maxBound)
		}
		if !z.Shift(6).IsInteger() {
			t.Fatalf("draw %d = %s is not an exact multiple of 10^-6", i, z)
		}
	}
}

func TestIrwinHallConsumesExactlyTwelveDraws(t *testing.T) {
	rngA := NewPRNGStreams(20261204).Factors
	rngB, err := rngA.Clone()
	if err != nil {
		t.Fatalf("Clone() error: %v", err)
	}

	for sample := range 100 {
		zA, err := rngA.TryNextIrwinHall()
		if err != nil {
			t.Fatalf("sample %d TryNextIrwinHall error: %v", sample, err)
		}

		var draws [IrwinHallK]uint32
		for k := range IrwinHallK {
			u, err := rngB.TryNextUint32N(IrwinHallM)
			if err != nil {
				t.Fatalf("sample %d draw %d TryNextUint32N error: %v", sample, k, err)
			}
			draws[k] = u
		}
		zB, err := IrwinHallFromDraws(draws)
		if err != nil {
			t.Fatalf("sample %d IrwinHallFromDraws error: %v", sample, err)
		}

		if !zA.Equal(zB) {
			t.Fatalf("sample %d value mismatch: %s vs %s", sample, zA, zB)
		}
		if rngA.State() != rngB.State() || rngA.Increment() != rngB.Increment() {
			t.Fatalf("sample %d stream state mismatch after 12 draws: (%d,%d) vs (%d,%d)",
				sample, rngA.State(), rngA.Increment(), rngB.State(), rngB.Increment())
		}
	}
}

func TestIrwinHallAnalyticalDiscreteMomentsAndNoModuloBias(t *testing.T) {
	// 1. Verify zero modulo bias for M = 1_000_000 in 32-bit rejection sampling.
	bound := IrwinHallM
	threshold := (-bound) % bound // 2^32 mod 1_000_000 = 967296
	if threshold != 967_296 {
		t.Fatalf("threshold for M=%d got %d, want 967296", IrwinHallM, threshold)
	}
	acceptedCount := (uint64(1) << 32) - uint64(threshold)
	if acceptedCount%uint64(IrwinHallM) != 0 {
		t.Fatalf("accepted space %d not an exact multiple of M=%d", acceptedCount, IrwinHallM)
	}

	// Verify crafted raw zeros (< threshold) are rejected inside TryNextIrwinHall rather than biased modulo.
	rCrafted := &PCG32{state: 0, inc: 1}
	rRef := &PCG32{state: 0, inc: 1}
	if raw0 := rRef.NextUint32(); raw0 != 0 || raw0 >= threshold {
		t.Fatalf("expected raw0 == 0 < %d, got %d", threshold, raw0)
	}
	rRefReset := &PCG32{state: 0, inc: 1}
	var expectedDraws [IrwinHallK]uint32
	for k := range IrwinHallK {
		expectedDraws[k] = rRefReset.NextUint32N(IrwinHallM)
	}
	wantCrafted, err := IrwinHallFromDraws(expectedDraws)
	if err != nil {
		t.Fatalf("IrwinHallFromDraws error: %v", err)
	}
	gotCrafted := rCrafted.NextIrwinHall()
	if !gotCrafted.Equal(wantCrafted) || rCrafted.State() != rRefReset.State() {
		t.Fatalf("crafted rejection check mismatch: got (%s,%d) want (%s,%d)",
			gotCrafted, rCrafted.State(), wantCrafted, rRefReset.State())
	}

	// 2. Analytical proof over all M = 1,000,000 discrete uniform integers using exact big.Int/big.Rat
	//    (zero float64 arithmetic, deterministic):
	//    U_k = (2*u + 1 - M) / (2*M), Z = sum_{k=1}^{12} U_k.
	var sum1, sum2, sum4 big.Int
	var t1, t2, t4 big.Int
	mInt64 := int64(IrwinHallM)
	for u := int64(0); u < mInt64; u++ {
		c := 2*u + 1 - mInt64
		t1.SetInt64(c)
		sum1.Add(&sum1, &t1)

		t2.Mul(&t1, &t1)
		sum2.Add(&sum2, &t2)

		t4.Mul(&t2, &t2)
		sum4.Add(&sum4, &t4)
	}

	// Exact mean: E[U_k] == 0 => E[Z] == 0.
	if sum1.Sign() != 0 {
		t.Fatalf("first centered moment sum = %s, want exact 0", sum1.String())
	}

	// Exact variance: Var(U_k) = sum2 / (M * (2M)^2) = (M^2 - 1) / (12 * M^2);
	//                 Var(Z)   = K * Var(U_k) = (10^12 - 1) / 10^12 = 1 - 10^-12.
	mBig := big.NewInt(mInt64)
	twoM := new(big.Int).Lsh(mBig, 1) // 2*M
	twoM2 := new(big.Int).Mul(twoM, twoM)
	denom2 := new(big.Int).Mul(mBig, twoM2) // M * (2M)^2 = 4 * M^3

	varU := new(big.Rat).SetFrac(&sum2, denom2)
	varZ := new(big.Rat).Mul(big.NewRat(IrwinHallK, 1), varU)

	wantVarZ := new(big.Rat).SetFrac(
		big.NewInt(1_000_000_000_000-1),
		big.NewInt(1_000_000_000_000),
	)
	if varZ.Cmp(wantVarZ) != 0 {
		t.Fatalf("exact discrete Var(Z) = %s, want %s (1 - 10^-12)", varZ.RatString(), wantVarZ.RatString())
	}
	if varZ.Cmp(big.NewRat(1, 1)) >= 0 {
		t.Fatalf("discrete Var(Z) = %s must be strictly less than continuous variance 1", varZ.RatString())
	}

	// Exact fourth cumulant / excess kurtosis:
	//   gamma_2(U_k) = E[U_k^4]/Var(U_k)^2 - 3
	//   gamma_2(Z)   = gamma_2(U_k) / 12 = -(M^2 + 1) / (10 * (M^2 - 1))
	twoM4 := new(big.Int).Mul(twoM2, twoM2)
	denom4 := new(big.Int).Mul(mBig, twoM4)
	mu4U := new(big.Rat).SetFrac(&sum4, denom4)
	varU2 := new(big.Rat).Mul(varU, varU)
	gamma2U := new(big.Rat).Quo(mu4U, varU2)
	gamma2U.Sub(gamma2U, big.NewRat(3, 1))
	gamma2Z := new(big.Rat).Quo(gamma2U, big.NewRat(IrwinHallK, 1))

	m2 := int64(1_000_000_000_000)
	wantGamma2Z := new(big.Rat).SetFrac(
		big.NewInt(-(m2 + 1)),
		big.NewInt(10*(m2-1)),
	)
	if gamma2Z.Cmp(wantGamma2Z) != 0 {
		t.Fatalf("exact discrete excess kurtosis gamma2(Z) = %s, want %s", gamma2Z.RatString(), wantGamma2Z.RatString())
	}
}

func TestIrwinHallInvalidPRNGDrawErrorsReplayAndConcurrency(t *testing.T) {
	// Invalid/nil/even-increment PRNGs must fail closed cleanly.
	invalidPRNGs := []*PCG32{
		nil,
		{},
		{state: 42, inc: 0},
		{state: 42, inc: 2},
	}
	for i, bad := range invalidPRNGs {
		beforeState := bad.State()
		beforeInc := bad.Increment()
		if _, err := bad.TryNextIrwinHall(); !errors.Is(err, ErrUninitializedPRNG) {
			t.Fatalf("invalid[%d] TryNextIrwinHall error = %v, want ErrUninitializedPRNG", i, err)
		}
		if bad.State() != beforeState || bad.Increment() != beforeInc {
			t.Fatalf("invalid[%d] TryNextIrwinHall mutated state", i)
		}
		assertPanicsWithError(t, ErrUninitializedPRNG, func() {
			bad.NextIrwinHall()
		})
	}

	// Out-of-range discrete uniform draw validation in IrwinHallFromDraws.
	badInputs := []struct {
		idx int
		val uint32
	}{
		{idx: 0, val: IrwinHallM},
		{idx: 5, val: IrwinHallM + 1},
		{idx: IrwinHallK - 1, val: math.MaxUint32},
	}
	for _, tc := range badInputs {
		var draws [IrwinHallK]uint32
		draws[tc.idx] = tc.val
		if _, err := IrwinHallFromDraws(draws); !errors.Is(err, ErrInvalidIrwinHallDraw) {
			t.Fatalf("IrwinHallFromDraws(draw[%d]=%d) error = %v, want ErrInvalidIrwinHallDraw", tc.idx, tc.val, err)
		}
	}

	// Deterministic replay & seed sensitivity.
	sampleSeries := func(seed uint64, count int) []decimal.Decimal {
		stream := NewPRNGStreams(seed).Factors
		out := make([]decimal.Decimal, count)
		for i := range count {
			out[i] = stream.NextIrwinHall()
		}
		return out
	}

	s1 := sampleSeries(20261204, 200)
	s2 := sampleSeries(20261204, 200)
	sOther := sampleSeries(20261205, 200)
	sZero := sampleSeries(0, 200)
	sOne := sampleSeries(1, 200)

	allDiffOther := false
	allDiffZeroOne := false
	for i := range s1 {
		if !s1[i].Equal(s2[i]) {
			t.Fatalf("replay mismatch at %d: %s vs %s", i, s1[i], s2[i])
		}
		if !s1[i].Equal(sOther[i]) {
			allDiffOther = true
		}
		if !sZero[i].Equal(sOne[i]) {
			allDiffZeroOne = true
		}
	}
	if !allDiffOther {
		t.Fatal("seeds 20261204 and 20261205 produced identical Irwin-Hall sequences")
	}
	if !allDiffZeroOne {
		t.Fatal("seeds 0 and 1 produced identical Irwin-Hall sequences")
	}

	// Concurrent independent goroutines under race detector.
	const workers = 16
	const samplesPerWorker = 100
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for w := range workers {
		seed := uint64(9000 + w*13)
		wg.Add(1)
		go func(masterSeed uint64) {
			defer wg.Done()
			got := NewPRNGStreams(masterSeed).Idio
			want := NewPRNGStreams(masterSeed).Idio
			for range samplesPerWorker {
				g, err := got.TryNextIrwinHall()
				if err != nil {
					errs <- err
					return
				}
				wVal := want.NextIrwinHall()
				if !g.Equal(wVal) {
					errs <- errors.New("concurrent Irwin-Hall mismatch")
					return
				}
			}
		}(seed)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Irwin-Hall worker failed: %v", err)
		}
	}
}
