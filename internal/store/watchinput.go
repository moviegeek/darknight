package store

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/moviegeek/darknight/internal/model"
)

// ErrInvalidWatch marks a rejected WatchInput (a caller mistake, not a
// storage failure).
var ErrInvalidWatch = errors.New("invalid watch record")

const maxTheaterName = 100 // characters
const maxSeat = 50         // characters
const maxScreen = 50       // characters
const maxPeople = 99

// WatchInput is the user-editable part of a watch record.
type WatchInput struct {
	Precision string // model.Precision*; "" = day
	WatchedAt int64  // unix seconds; day precision only, otherwise derived
	HasTime   bool   // day precision only
	Period    string // "2023-06" | "2023-Q2" | "2023", matching Precision
	Location  string // "" | model.LocationHome | model.LocationTheater
	Theater   string // LocationTheater only
	Screen    string // LocationTheater only: "Screen 10", "シアター12 IMAX2D"
	Seat      string // LocationTheater only: "G-11", or "D-13, D-15"
	People    int    // people watching together, counting me; 0 is taken as 1 (alone)
}

var (
	reMonth   = regexp.MustCompile(`^(\d{4})-(0[1-9]|1[0-2])$`)
	reQuarter = regexp.MustCompile(`^(\d{4})-Q([1-4])$`)
	reYear    = regexp.MustCompile(`^(\d{4})$`)
)

// normalize validates in and fills the derived fields: for an imprecise date
// WatchedAt becomes the last second of the period (server-local), so it sorts
// as if watched at the period's end; for an unknown date it is 0.
func (in *WatchInput) normalize() error {
	if in.Precision == "" {
		in.Precision = model.PrecisionDay
	}
	if in.Precision == model.PrecisionDay {
		if in.WatchedAt == 0 {
			return fmt.Errorf("%w: watched_at required", ErrInvalidWatch)
		}
		in.Period = ""
	} else {
		at, err := periodEnd(in.Precision, in.Period)
		if err != nil {
			return err
		}
		in.WatchedAt, in.HasTime = at, false
		if in.Precision == model.PrecisionUnknown {
			in.Period = ""
		}
	}

	if in.People == 0 {
		in.People = 1
	}
	if in.People < 1 || in.People > maxPeople {
		return fmt.Errorf("%w: people must be 1 to %d", ErrInvalidWatch, maxPeople)
	}

	switch in.Location {
	case "", model.LocationHome:
		in.Theater, in.Screen, in.Seat = "", "", ""
	case model.LocationTheater:
		in.Theater = strings.Join(strings.Fields(in.Theater), " ")
		if utf8.RuneCountInString(in.Theater) > maxTheaterName {
			return fmt.Errorf("%w: theater name too long", ErrInvalidWatch)
		}
		in.Screen = strings.Join(strings.Fields(in.Screen), " ")
		if utf8.RuneCountInString(in.Screen) > maxScreen {
			return fmt.Errorf("%w: screen too long", ErrInvalidWatch)
		}
		in.Seat = strings.Join(strings.Fields(in.Seat), " ")
		if utf8.RuneCountInString(in.Seat) > maxSeat {
			return fmt.Errorf("%w: seat too long", ErrInvalidWatch)
		}
	default:
		return fmt.Errorf("%w: location %q", ErrInvalidWatch, in.Location)
	}
	return nil
}

// periodEnd returns the last second of a period in server-local time, 0 for
// the unknown precision.
func periodEnd(precision, period string) (int64, error) {
	var re *regexp.Regexp
	switch precision {
	case model.PrecisionUnknown:
		return 0, nil
	case model.PrecisionMonth:
		re = reMonth
	case model.PrecisionQuarter:
		re = reQuarter
	case model.PrecisionYear:
		re = reYear
	default:
		return 0, fmt.Errorf("%w: precision %q", ErrInvalidWatch, precision)
	}
	m := re.FindStringSubmatch(period)
	if m == nil {
		return 0, fmt.Errorf("%w: period %q is not a %s", ErrInvalidWatch, period, precision)
	}
	year, _ := strconv.Atoi(m[1])
	lastMonth := 12
	if len(m) > 2 {
		lastMonth, _ = strconv.Atoi(m[2])
		if precision == model.PrecisionQuarter {
			lastMonth *= 3
		}
	}
	// day 1 of the following month (time.Date normalizes month 13)
	return time.Date(year, time.Month(lastMonth+1), 1, 0, 0, 0, 0, time.Local).Unix() - 1, nil
}

// WatchYear is the calendar year a viewing belongs to, 0 = unknown. An
// imprecise date uses the year it names; an exact one is read in server-local
// time.
func WatchYear(p *model.WatchPlay) int {
	if len(p.Period) >= 4 {
		y, _ := strconv.Atoi(p.Period[:4])
		return y
	}
	if p.WatchedAt == 0 {
		return 0
	}
	return time.Unix(p.WatchedAt, 0).Year()
}
