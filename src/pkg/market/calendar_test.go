package market

import (
	"errors"
	"testing"
	"time"

	"pulse/src/pkg/domain"
)

func TestCalendarDefault504SessionsAndBoundaries(t *testing.T) {
	timeline, err := GenerateCalendar(DefaultStartYear, domain.SimulationTotalTicks)
	if err != nil {
		t.Fatalf("GenerateCalendar(%d, %d) unexpected error: %v", DefaultStartYear, domain.SimulationTotalTicks, err)
	}
	if len(timeline) != domain.SimulationTotalTicks+1 {
		t.Fatalf("len(timeline) = %d, want %d", len(timeline), domain.SimulationTotalTicks+1)
	}

	// Verify Tick 0 baseline timestamp: 2025-01-01 09:15:00 +05:30 IST.
	tick0 := timeline[0]
	if tick0.Year() != 2025 || tick0.Month() != time.January || tick0.Day() != 1 ||
		tick0.Hour() != 9 || tick0.Minute() != 15 || tick0.Second() != 0 {
		t.Fatalf("Tick 0 = %v, want 2025-01-01 09:15:00 IST", tick0)
	}
	zoneName, offset := tick0.Zone()
	if zoneName != "IST" || offset != ISTOffsetSeconds {
		t.Fatalf("Tick 0 zone = (%q, %d), want (\"IST\", %d)", zoneName, offset, ISTOffsetSeconds)
	}

	// Verify Ticks 1..252 (2025) and 253..504 (2026) counts, bounds, weekday-only, monotonicity, and IST zone.
	yearCounts := map[int]int{}
	for tick, ts := range timeline {
		zn, off := ts.Zone()
		if zn != "IST" || off != ISTOffsetSeconds {
			t.Fatalf("tick %d zone = (%q, %d), want (\"IST\", %d)", tick, zn, off, ISTOffsetSeconds)
		}
		if ts.Hour() != 9 || ts.Minute() != 15 || ts.Second() != 0 || ts.Nanosecond() != 0 {
			t.Fatalf("tick %d time-of-day = %v, want 09:15:00.000", tick, ts)
		}

		single, err := TimestampForTick(DefaultStartYear, tick)
		if err != nil {
			t.Fatalf("TimestampForTick(%d, %d) unexpected error: %v", DefaultStartYear, tick, err)
		}
		if !single.Equal(ts) {
			t.Fatalf("tick %d TimestampForTick (%v) != GenerateCalendar (%v)", tick, single, ts)
		}

		if tick == 0 {
			continue
		}
		if !ts.After(timeline[tick-1]) {
			t.Fatalf("non-monotonic chronology at tick %d: %v <= %v", tick, ts, timeline[tick-1])
		}
		wd := ts.Weekday()
		if wd == time.Saturday || wd == time.Sunday {
			t.Fatalf("tick %d (%v) landed on weekend %s", tick, ts, wd)
		}
		yearCounts[ts.Year()]++
	}

	if yearCounts[2025] != domain.TradingDaysPerYear {
		t.Fatalf("2025 session count = %d, want %d", yearCounts[2025], domain.TradingDaysPerYear)
	}
	if yearCounts[2026] != domain.TradingDaysPerYear {
		t.Fatalf("2026 session count = %d, want %d", yearCounts[2026], domain.TradingDaysPerYear)
	}
	if len(yearCounts) != 2 {
		t.Fatalf("unexpected years present: %v", yearCounts)
	}

	// Exact boundary session dates per §10 #5: 2025 Jan 2..Dec 31, 2026 Jan 1..Dec 31.
	if timeline[1].Year() != 2025 || timeline[1].Month() != time.January || timeline[1].Day() != 2 {
		t.Fatalf("Tick 1 = %v, want 2025-01-02", timeline[1])
	}
	if timeline[252].Year() != 2025 || timeline[252].Month() != time.December || timeline[252].Day() != 31 {
		t.Fatalf("Tick 252 = %v, want 2025-12-31", timeline[252])
	}
	if timeline[253].Year() != 2026 || timeline[253].Month() != time.January || timeline[253].Day() != 1 {
		t.Fatalf("Tick 253 = %v, want 2026-01-01", timeline[253])
	}
	if timeline[504].Year() != 2026 || timeline[504].Month() != time.December || timeline[504].Day() != 31 {
		t.Fatalf("Tick 504 = %v, want 2026-12-31", timeline[504])
	}
}

func TestCalendarLeapCenturyAndBoundaryYears(t *testing.T) {
	validCases := []struct {
		name       string
		startYear  int
		totalTicks int
		wantYears  int
	}{
		{name: "min_year_1900_century_nonleap", startYear: 1900, totalTicks: 504, wantYears: 2},
		{name: "leap_year_2028", startYear: 2028, totalTicks: 504, wantYears: 2},
		{name: "century_nonleap_2100", startYear: 2100, totalTicks: 504, wantYears: 2},
		{name: "max_two_year_9998", startYear: 9998, totalTicks: 504, wantYears: 2},
		{name: "max_single_year_9999", startYear: 9999, totalTicks: 252, wantYears: 1},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			tl, err := GenerateCalendar(tc.startYear, tc.totalTicks)
			if err != nil {
				t.Fatalf("GenerateCalendar(%d, %d) error: %v", tc.startYear, tc.totalTicks, err)
			}
			if len(tl) != tc.totalTicks+1 {
				t.Fatalf("len = %d, want %d", len(tl), tc.totalTicks+1)
			}
			counts := make(map[int]int)
			for i := 1; i < len(tl); i++ {
				if !tl[i].After(tl[i-1]) {
					t.Fatalf("non-monotonic at tick %d: %v <= %v", i, tl[i], tl[i-1])
				}
				wd := tl[i].Weekday()
				if wd == time.Saturday || wd == time.Sunday {
					t.Fatalf("weekend at tick %d: %v", i, tl[i])
				}
				counts[tl[i].Year()]++
			}
			if len(counts) != tc.wantYears {
				t.Fatalf("distinct session years = %d, want %d (%v)", len(counts), tc.wantYears, counts)
			}
			for y := tc.startYear; y < tc.startYear+tc.wantYears; y++ {
				if counts[y] != domain.TradingDaysPerYear {
					t.Fatalf("year %d count = %d, want %d", y, counts[y], domain.TradingDaysPerYear)
				}
			}
		})
	}

	// Verify 2028 leap day Feb 29 (Tuesday) is processed cleanly and Tick 0 (Jan 1) precedes Tick 1.
	tl2028, err := GenerateCalendar(2028, 252)
	if err != nil {
		t.Fatalf("GenerateCalendar(2028, 252) error: %v", err)
	}
	if !tl2028[1].After(tl2028[0]) {
		t.Fatalf("2028 Tick 1 (%v) did not follow Tick 0 (%v)", tl2028[1], tl2028[0])
	}

	// Invalid start years, ticks, totalTicks, and overflow bounds.
	for _, badYear := range []int{-1, 0, 1899, 10000} {
		if _, err := TimestampForTick(badYear, 0); !errors.Is(err, ErrInvalidStartYear) {
			t.Fatalf("TimestampForTick(%d, 0) error = %v, want ErrInvalidStartYear", badYear, err)
		}
		if _, err := GenerateCalendar(badYear, 10); !errors.Is(err, ErrInvalidStartYear) {
			t.Fatalf("GenerateCalendar(%d, 10) error = %v, want ErrInvalidStartYear", badYear, err)
		}
	}
	if _, err := TimestampForTick(DefaultStartYear, -1); !errors.Is(err, ErrInvalidTick) {
		t.Fatalf("TimestampForTick(2025, -1) error = %v, want ErrInvalidTick", err)
	}
	for _, badTotal := range []int{0, -1, -252} {
		if _, err := GenerateCalendar(DefaultStartYear, badTotal); !errors.Is(err, ErrInvalidTotalTicks) {
			t.Fatalf("GenerateCalendar(2025, %d) error = %v, want ErrInvalidTotalTicks", badTotal, err)
		}
	}
	if _, err := TimestampForTick(9999, 253); !errors.Is(err, ErrCalendarYearOverflow) {
		t.Fatalf("TimestampForTick(9999, 253) error = %v, want ErrCalendarYearOverflow", err)
	}
	if _, err := GenerateCalendar(9999, 253); !errors.Is(err, ErrCalendarYearOverflow) {
		t.Fatalf("GenerateCalendar(9999, 253) error = %v, want ErrCalendarYearOverflow", err)
	}
}

func TestCalendarDeterminismAndMultiYearHorizon(t *testing.T) {
	a, err := GenerateCalendar(DefaultStartYear, domain.SimulationTotalTicks)
	if err != nil {
		t.Fatalf("run A error: %v", err)
	}
	b, err := GenerateCalendar(DefaultStartYear, domain.SimulationTotalTicks)
	if err != nil {
		t.Fatalf("run B error: %v", err)
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			t.Fatalf("replay mismatch at tick %d: %v vs %v", i, a[i], b[i])
		}
		znA, offA := a[i].Zone()
		znB, offB := b[i].Zone()
		if znA != znB || offA != offB {
			t.Fatalf("zone replay mismatch at tick %d: (%s,%d) vs (%s,%d)", i, znA, offA, znB, offB)
		}
	}

	// 10-year (2,520-session) monotonicity and exact 252 sessions/year invariant.
	tenYear, err := GenerateCalendar(DefaultStartYear, domain.TradingDaysPerYear*10)
	if err != nil {
		t.Fatalf("10-year GenerateCalendar error: %v", err)
	}
	if len(tenYear) != domain.TradingDaysPerYear*10+1 {
		t.Fatalf("len(tenYear) = %d, want %d", len(tenYear), domain.TradingDaysPerYear*10+1)
	}
	counts := map[int]int{}
	for i := 1; i < len(tenYear); i++ {
		if !tenYear[i].After(tenYear[i-1]) {
			t.Fatalf("non-monotonic 10-year tick %d", i)
		}
		wd := tenYear[i].Weekday()
		if wd == time.Saturday || wd == time.Sunday {
			t.Fatalf("weekend in 10-year tick %d: %v", i, tenYear[i])
		}
		counts[tenYear[i].Year()]++
	}
	for y := DefaultStartYear; y < DefaultStartYear+10; y++ {
		if counts[y] != domain.TradingDaysPerYear {
			t.Fatalf("year %d count = %d, want 252", y, counts[y])
		}
	}
}
