package market

import (
	"errors"
	"fmt"
	"math/bits"

	"github.com/shopspring/decimal"
)

// PRNGAlgorithmVersion identifies the canonical integer PRNG specification
// frozen in ADR-019 (TASK-005 Design Revision 9, Section 4.1).
const PRNGAlgorithmVersion = "splitmix64-pcg32-xsh-rr-v1"

const (
	splitMix64Gamma uint64 = 0x9E3779B97F4A7C15
	splitMix64Mul1  uint64 = 0xBF58476D1CE4E5B9
	splitMix64Mul2  uint64 = 0x94D049BB133111EB

	pcg32Multiplier uint64 = 6364136223846793005

	// IrwinHallK is the fixed number of independent uniform integer draws per sample (§4.2).
	IrwinHallK = 12

	// IrwinHallM is the discrete uniform bound M = 10^6; each draw u_k is in [0, 999999] (§4.2).
	IrwinHallM uint32 = 1_000_000
)

// Fixed domain-separation salts specified by ADR-019 for independent PRNG streams.
const (
	StreamSaltRegime  uint64 = 0x243F6A8885A308D3
	StreamSaltFactors uint64 = 0x13198A2E03707344
	StreamSaltIdio    uint64 = 0xA4093822299F31D0
)

var (
	// ErrInvalidSampleBound is returned (or panicked by unchecked wrappers) when a
	// bounded sample request specifies bound == 0.
	ErrInvalidSampleBound = errors.New("market: sample bound must be greater than zero")

	// ErrInvalidStreamID is returned when an unknown PRNG stream identifier is requested.
	ErrInvalidStreamID = errors.New("market: invalid PRNG stream ID")

	// ErrUninitializedPRNG is returned (or panicked by unchecked wrappers) when a
	// PCG32 or SplitMix64 instance is nil or violates its odd-increment invariant.
	ErrUninitializedPRNG = errors.New("market: PRNG is nil or uninitialized (increment must be odd)")

	// ErrInvalidIrwinHallDraw is returned when a discrete uniform input to
	// IrwinHallFromDraws falls outside [0, IrwinHallM-1] = [0, 999999].
	ErrInvalidIrwinHallDraw = errors.New("market: Irwin-Hall uniform draw must be in [0, 999999]")
)

// StreamID identifies one of the three domain-separated PRNG streams defined in ADR-019.
type StreamID uint8

const (
	// StreamRegime drives Markov regime transitions only.
	StreamRegime StreamID = 1
	// StreamFactors drives Z_mkt then Z_rate factor innovations per tick.
	StreamFactors StreamID = 2
	// StreamIdio drives asset idiosyncratic innovations in DefaultUniverse order per tick.
	StreamIdio StreamID = 3
)

// Salt returns the canonical 64-bit domain-separation salt for id.
func (id StreamID) Salt() (uint64, error) {
	switch id {
	case StreamRegime:
		return StreamSaltRegime, nil
	case StreamFactors:
		return StreamSaltFactors, nil
	case StreamIdio:
		return StreamSaltIdio, nil
	default:
		return 0, fmt.Errorf("%w: %d", ErrInvalidStreamID, id)
	}
}

// Validate reports whether id is one of the three canonical ADR-019 streams.
func (id StreamID) Validate() error {
	_, err := id.Salt()
	return err
}

// String returns the canonical stream name.
func (id StreamID) String() string {
	switch id {
	case StreamRegime:
		return "StreamRegime"
	case StreamFactors:
		return "StreamFactors"
	case StreamIdio:
		return "StreamIdio"
	default:
		return fmt.Sprintf("StreamID(%d)", id)
	}
}

// mixSplitMix64 advances state using Sebastiano Vigna's canonical SplitMix64 mixing function.
func mixSplitMix64(state *uint64) uint64 {
	*state += splitMix64Gamma
	z := *state
	z = (z ^ (z >> 30)) * splitMix64Mul1
	z = (z ^ (z >> 27)) * splitMix64Mul2
	return z ^ (z >> 31)
}

// SplitMix64 implements the canonical 64-bit SplitMix64 PRNG used for seed derivation.
// Instances hold no global state and are safe for concurrent independent use across goroutines.
type SplitMix64 struct {
	state uint64
}

// NewSplitMix64 constructs a deterministic SplitMix64 generator initialized with seed.
func NewSplitMix64(seed uint64) *SplitMix64 {
	return &SplitMix64{state: seed}
}

// Next advances the SplitMix64 state once and returns the mixed 64-bit output.
// It panics with ErrUninitializedPRNG if s is nil.
func (s *SplitMix64) Next() uint64 {
	if s == nil {
		panic(ErrUninitializedPRNG)
	}
	return mixSplitMix64(&s.state)
}

// State returns the current internal 64-bit SplitMix64 state.
func (s *SplitMix64) State() uint64 {
	if s == nil {
		return 0
	}
	return s.state
}

// DeriveStreamSeeds derives canonical PCG32 (initState, initSeq) values from
// (masterSeed, streamSalt) via Revision 9 Section 4.1 two-step SplitMix64 mixing.
func DeriveStreamSeeds(masterSeed, streamSalt uint64) (initState, initSeq uint64) {
	tmp := masterSeed
	mixed := mixSplitMix64(&tmp)
	smState := mixed ^ streamSalt
	initState = mixSplitMix64(&smState)
	initSeq = mixSplitMix64(&smState)
	return initState, initSeq
}

// PCG32 implements Melissa O'Neill's canonical PCG32 (XSH-RR) generator with a
// 64-bit internal state and guaranteed odd 64-bit increment for a full 2^64 period.
// Callers must construct instances via NewPCG32, NewStreamPRNG, or NewPRNGStreams.
type PCG32 struct {
	state uint64
	inc   uint64
}

// NewPCG32 constructs a canonical PCG32 (XSH-RR) generator from (initState, initSeq),
// enforcing an odd increment inc = (initSeq << 1) | 1 and executing the standard
// two-step seeding mix.
func NewPCG32(initState, initSeq uint64) *PCG32 {
	p := &PCG32{
		state: 0,
		inc:   (initSeq << 1) | 1,
	}
	p.stepUint32()
	p.state += initState
	p.stepUint32()
	return p
}

// Validate verifies that p is non-nil and satisfies the PCG32 odd-increment invariant.
func (p *PCG32) Validate() error {
	if p == nil || (p.inc&1) == 0 {
		return ErrUninitializedPRNG
	}
	return nil
}

// State returns the current 64-bit LCG state for inspection and deterministic checks.
func (p *PCG32) State() uint64 {
	if p == nil {
		return 0
	}
	return p.state
}

// Increment returns the 64-bit stream increment (always odd for valid generators).
func (p *PCG32) Increment() uint64 {
	if p == nil {
		return 0
	}
	return p.inc
}

// Clone returns an independent copy of p preserving its exact current state and increment.
func (p *PCG32) Clone() (*PCG32, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &PCG32{state: p.state, inc: p.inc}, nil
}

// stepUint32 executes one canonical PCG32 XSH-RR transition and output rotation.
func (p *PCG32) stepUint32() uint32 {
	oldstate := p.state
	p.state = oldstate*pcg32Multiplier + p.inc
	xorshifted := uint32(((oldstate >> 18) ^ oldstate) >> 27)
	rot := uint32(oldstate >> 59)
	return bits.RotateLeft32(xorshifted, -int(rot))
}

// TryNextUint32 advances p by one step and returns the next uniformly distributed
// 32-bit unsigned integer, failing closed if p is nil or uninitialized.
func (p *PCG32) TryNextUint32() (uint32, error) {
	if err := p.Validate(); err != nil {
		return 0, err
	}
	return p.stepUint32(), nil
}

// NextUint32 advances p by one step and returns the next 32-bit unsigned integer.
// It fails closed by panicking with ErrUninitializedPRNG if p is nil or uninitialized
// (zero-value PCG32 with even increment).
func (p *PCG32) NextUint32() uint32 {
	v, err := p.TryNextUint32()
	if err != nil {
		panic(err)
	}
	return v
}

// TryNextUint32N returns a uniformly distributed integer in [0, bound) using
// canonical rejection sampling to eliminate modulo bias with zero floating-point
// operations. If p is invalid or bound == 0, it leaves p's state untouched and
// returns ErrUninitializedPRNG or ErrInvalidSampleBound respectively.
func (p *PCG32) TryNextUint32N(bound uint32) (uint32, error) {
	if err := p.Validate(); err != nil {
		return 0, err
	}
	if bound == 0 {
		return 0, ErrInvalidSampleBound
	}
	threshold := (-bound) % bound
	for {
		r := p.stepUint32()
		if r >= threshold {
			return r % bound, nil
		}
	}
}

// NextUint32N returns a uniformly distributed integer in [0, bound) using
// canonical rejection sampling per Revision 9 Section 4.1.
//
// Fail-closed invalid-bound behavior: if bound == 0 (or p is nil/uninitialized),
// NextUint32N does NOT mutate generator state and panics with ErrInvalidSampleBound
// (or ErrUninitializedPRNG) rather than triggering an opaque divide-by-zero panic
// or silently returning 0. Callers needing an error return should use TryNextUint32N.
func (p *PCG32) NextUint32N(bound uint32) uint32 {
	v, err := p.TryNextUint32N(bound)
	if err != nil {
		panic(err)
	}
	return v
}

// IrwinHallFromDraws computes the centered discrete Irwin-Hall (K = 12, M = 10^6)
// sample from 12 discrete uniform draws u_k in [0, 999999] per Revision 9 §4.2:
//
//	sumHalfMicro = sum_{k=1}^{12} (2*u_k + 1 - 1_000_000)
//	Z            = decimal.New(sumHalfMicro * 5, -7)
//
// Exact discrete distribution properties (distinct from continuous Irwin-Hall
// and unbounded N(0,1)):
//   - Mean: 0
//   - Support: [-5.999994, +5.999994] (strictly exact multiples of 10^-6)
//   - Variance: 1 - 10^-12 = 0.999999999999 (not 1.0)
//   - Excess kurtosis: -(10^12 + 1) / (10 * (10^12 - 1)) = -0.100000000000200...
//
// Every input draw is validated against IrwinHallM (fail-closed) and zero float64
// or rounding arithmetic is performed.
func IrwinHallFromDraws(draws [IrwinHallK]uint32) (decimal.Decimal, error) {
	var sumHalfMicro int64
	for i, u := range draws {
		if u >= IrwinHallM {
			return decimal.Zero, fmt.Errorf("%w: draw[%d]=%d", ErrInvalidIrwinHallDraw, i, u)
		}
		sumHalfMicro += 2*int64(u) + 1 - int64(IrwinHallM)
	}
	return decimal.New(sumHalfMicro*5, -7), nil
}

// TryNextIrwinHall draws IrwinHallK (12) sequential independent uniform integers
// in [0, 999999] via p.TryNextUint32N(IrwinHallM) and returns the exact centered
// bounded sample Z in [-5.999994, +5.999994] without float64 or rounding.
// Fails closed with ErrUninitializedPRNG without mutating state if p is invalid.
func (p *PCG32) TryNextIrwinHall() (decimal.Decimal, error) {
	if err := p.Validate(); err != nil {
		return decimal.Zero, err
	}
	var draws [IrwinHallK]uint32
	for i := range IrwinHallK {
		u, err := p.TryNextUint32N(IrwinHallM)
		if err != nil {
			return decimal.Zero, err
		}
		draws[i] = u
	}
	return IrwinHallFromDraws(draws)
}

// NextIrwinHall returns the next discrete Irwin-Hall (K = 12, M = 10^6) sample from p.
// It fails closed by panicking with ErrUninitializedPRNG if p is nil or uninitialized.
// Callers needing an error return should use TryNextIrwinHall.
func (p *PCG32) NextIrwinHall() decimal.Decimal {
	z, err := p.TryNextIrwinHall()
	if err != nil {
		panic(err)
	}
	return z
}

// NewStreamPRNG derives and initializes a single domain-separated PCG32 stream
// from masterSeed using the fixed ADR-019 salt associated with id.
func NewStreamPRNG(masterSeed uint64, id StreamID) (*PCG32, error) {
	salt, err := id.Salt()
	if err != nil {
		return nil, err
	}
	initState, initSeq := DeriveStreamSeeds(masterSeed, salt)
	return NewPCG32(initState, initSeq), nil
}

// PRNGStreams bundles the three independently initialized deterministic streams
// derived from a single master seed without any global mutable state.
type PRNGStreams struct {
	MasterSeed       uint64
	AlgorithmVersion string
	Regime           *PCG32
	Factors          *PCG32
	Idio             *PCG32
}

// mustStreamPRNG derives a domain-separated PCG32 stream via NewStreamPRNG and
// fails closed if a statically registered StreamID ever becomes invalid.
func mustStreamPRNG(masterSeed uint64, id StreamID) *PCG32 {
	p, err := NewStreamPRNG(masterSeed, id)
	if err != nil {
		panic(fmt.Errorf("market: unexpected invalid canonical stream %s: %w", id, err))
	}
	return p
}

// NewPRNGStreams constructs the three canonical ADR-019 streams (StreamRegime,
// StreamFactors, StreamIdio) from masterSeed without silently ignoring errors.
func NewPRNGStreams(masterSeed uint64) *PRNGStreams {
	return &PRNGStreams{
		MasterSeed:       masterSeed,
		AlgorithmVersion: PRNGAlgorithmVersion,
		Regime:           mustStreamPRNG(masterSeed, StreamRegime),
		Factors:          mustStreamPRNG(masterSeed, StreamFactors),
		Idio:             mustStreamPRNG(masterSeed, StreamIdio),
	}
}

// Stream returns the PCG32 stream corresponding to id, failing closed if s is
// invalid or id is unknown.
func (s *PRNGStreams) Stream(id StreamID) (*PCG32, error) {
	if s == nil {
		return nil, ErrUninitializedPRNG
	}
	var p *PCG32
	switch id {
	case StreamRegime:
		p = s.Regime
	case StreamFactors:
		p = s.Factors
	case StreamIdio:
		p = s.Idio
	default:
		return nil, fmt.Errorf("%w: %d", ErrInvalidStreamID, id)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}

// Validate checks that s has the canonical version string and three valid streams.
func (s *PRNGStreams) Validate() error {
	if s == nil {
		return ErrUninitializedPRNG
	}
	if s.AlgorithmVersion != PRNGAlgorithmVersion {
		return fmt.Errorf("market: unexpected PRNG algorithm version %q", s.AlgorithmVersion)
	}
	for _, id := range []StreamID{StreamRegime, StreamFactors, StreamIdio} {
		if _, err := s.Stream(id); err != nil {
			return err
		}
	}
	return nil
}
