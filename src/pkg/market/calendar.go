package market

import (
	"errors"
	"fmt"
	"time"

	"pulse/src/pkg/domain"
)

const (
	// DefaultStartYear is the default base Gregorian year for simulated calendars.
	DefaultStartYear = 2025

	// MinCalendarYear and MaxCalendarYear bound valid Gregorian years for the synthetic calendar.
	MinCalendarYear = 1900
	MaxCalendarYear = 9999

	// ISTOffsetSeconds is UTC+05:30 in seconds, avoiding external tzdata lookups.
	ISTOffsetSeconds = 5*3600 + 30*60

	// SessionOpenHour and SessionOpenMinute mark the synthetic 09:15 IST timestamp.
	SessionOpenHour   = 9
	SessionOpenMinute = 15
)

var (
	// ErrInvalidStartYear is returned when startYear falls outside [1900, 9999].
	ErrInvalidStartYear = errors.New("market: start year must be in [1900, 9999]")

	// ErrInvalidTick is returned when tick is negative.
	ErrInvalidTick = errors.New("market: tick must be >= 0")

	// ErrInvalidTotalTicks is returned when a multi-tick horizon count is <= 0.
	ErrInvalidTotalTicks = errors.New("market: totalTicks must be > 0")

	// ErrCalendarYearOverflow is returned when a tick maps past Gregorian year 9999.
	ErrCalendarYearOverflow = errors.New("market: simulated calendar year exceeds 9999")
)

// ISTLocation returns a deterministic fixed UTC+05:30 IST timezone without OS tzdata lookups.
func ISTLocation() *time.Location {
	return time.FixedZone("IST", ISTOffsetSeconds)
}

func validateStartYear(startYear int) error {
	if startYear < MinCalendarYear || startYear > MaxCalendarYear {
		return fmt.Errorf("%w: got %d", ErrInvalidStartYear, startYear)
	}
	return nil
}

// buildYearSessions builds the exact 252 synthetic Mon-Fri trading sessions at
// 09:15:00 IST for Gregorian `year` per Revision 9 §9.1.
// When excludeJan1 is true (base year y == 0), Jan 1 is omitted from weekday
// enumeration so Tick 0 (Jan 1 09:15 IST) strictly precedes Tick 1.
// No real NSE/BSE exchange holiday parity is claimed.
func buildYearSessions(year int, excludeJan1 bool, loc *time.Location) []time.Time {
	weekdays := make([]time.Time, 0, 262)
	startDay := 1
	if excludeJan1 {
		startDay = 2
	}
	cur := time.Date(year, time.January, startDay, SessionOpenHour, SessionOpenMinute, 0, 0, loc)
	end := time.Date(year+1, time.January, 1, SessionOpenHour, SessionOpenMinute, 0, 0, loc)
	for cur.Before(end) {
		wd := cur.Weekday()
		if wd >= time.Monday && wd <= time.Friday {
			weekdays = append(weekdays, cur)
		}
		cur = time.Date(cur.Year(), cur.Month(), cur.Day()+1, SessionOpenHour, SessionOpenMinute, 0, 0, loc)
	}

	wCount := len(weekdays)
	toDrop := wCount - domain.TradingDaysPerYear
	dropSet := make([]bool, wCount)
	for h := range toDrop {
		// Euclidean integer floor division identical across Go '/' and Python '//' for non-negative inputs.
		dropIdx := 1 + (h*(wCount-1))/toDrop
		dropSet[dropIdx] = true
	}

	sessions := make([]time.Time, 0, domain.TradingDaysPerYear)
	for idx, ts := range weekdays {
		if !dropSet[idx] {
			sessions = append(sessions, ts)
		}
	}
	return sessions
}

// TimestampForTick deterministically maps a simulation tick index to an IST
// (+05:30) timestamp per Revision 9 §9.1:
//   - Tick 0 maps to startYear-01-01 09:15:00 +0530 IST.
//   - Each update tick >= 1 maps to one of exactly 252 Mon-Fri sessions per year.
func TimestampForTick(startYear, tick int) (time.Time, error) {
	if err := validateStartYear(startYear); err != nil {
		return time.Time{}, err
	}
	if tick < 0 {
		return time.Time{}, fmt.Errorf("%w: got %d", ErrInvalidTick, tick)
	}

	loc := ISTLocation()
	if tick == 0 {
		return time.Date(startYear, time.January, 1, SessionOpenHour, SessionOpenMinute, 0, 0, loc), nil
	}

	y := (tick - 1) / domain.TradingDaysPerYear
	s := (tick - 1) % domain.TradingDaysPerYear
	year := startYear + y
	if year > MaxCalendarYear {
		return time.Time{}, fmt.Errorf("%w: year=%d", ErrCalendarYearOverflow, year)
	}

	sessions := buildYearSessions(year, y == 0, loc)
	return sessions[s], nil
}

// GenerateCalendar deterministically builds the complete timeline of totalTicks + 1
// timestamps covering Tick 0 (baseline) through Tick totalTicks in IST (+05:30).
// For the default 2-year horizon (totalTicks == 504), it emits Tick 0 plus
// 504 strictly chronological weekday sessions (252 per simulated year).
func GenerateCalendar(startYear, totalTicks int) ([]time.Time, error) {
	if err := validateStartYear(startYear); err != nil {
		return nil, err
	}
	if totalTicks <= 0 {
		return nil, fmt.Errorf("%w: got %d", ErrInvalidTotalTicks, totalTicks)
	}
	maxOffsetYear := (totalTicks - 1) / domain.TradingDaysPerYear
	if startYear+maxOffsetYear > MaxCalendarYear {
		return nil, fmt.Errorf("%w: year=%d", ErrCalendarYearOverflow, startYear+maxOffsetYear)
	}

	loc := ISTLocation()
	timeline := make([]time.Time, 0, totalTicks+1)
	timeline = append(timeline, time.Date(startYear, time.January, 1, SessionOpenHour, SessionOpenMinute, 0, 0, loc))

	for y := 0; y <= maxOffsetYear; y++ {
		sessions := buildYearSessions(startYear+y, y == 0, loc)
		remaining := totalTicks - (len(timeline) - 1)
		if remaining < len(sessions) {
			sessions = sessions[:remaining]
		}
		timeline = append(timeline, sessions...)
	}
	return timeline, nil
}
