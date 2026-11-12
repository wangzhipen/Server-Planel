package cronlog

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed five-field cron expression (Vixie cron semantics:
// when both day fields are restricted, either one matching is enough).
type Schedule struct {
	minute, hour, dom, month, dow uint64
	domAny, dowAny                bool
}

var cronAliases = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var monthNames = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
var dayNames = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

// ParseSchedule reads "m h dom mon dow" or an @alias. @reboot and anything
// unreadable are refused: such tasks have no time to be late for.
func ParseSchedule(expr string) (Schedule, error) {
	expr = strings.TrimSpace(expr)
	if alias, ok := cronAliases[strings.ToLower(expr)]; ok {
		expr = alias
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("%w: schedule %q", ErrInvalid, expr)
	}
	var s Schedule
	var err error
	if s.minute, err = cronField(fields[0], 0, 59, nil); err != nil {
		return Schedule{}, err
	}
	if s.hour, err = cronField(fields[1], 0, 23, nil); err != nil {
		return Schedule{}, err
	}
	if s.dom, err = cronField(fields[2], 1, 31, nil); err != nil {
		return Schedule{}, err
	}
	if s.month, err = cronField(fields[3], 1, 12, monthNames); err != nil {
		return Schedule{}, err
	}
	if s.dow, err = cronField(fields[4], 0, 7, dayNames); err != nil {
		return Schedule{}, err
	}
	if s.dow&(1<<7) != 0 { // 7 is Sunday too
		s.dow |= 1
	}
	s.domAny, s.dowAny = strings.HasPrefix(fields[2], "*"), strings.HasPrefix(fields[4], "*")
	return s, nil
}

func cronField(field string, low, high int, names map[string]int) (uint64, error) {
	var bits uint64
	value := func(text string) (int, error) {
		if n, ok := names[strings.ToLower(text)]; ok {
			return n, nil
		}
		n, err := strconv.Atoi(text)
		if err != nil || n < low || n > high {
			return 0, fmt.Errorf("%w: cron field %q", ErrInvalid, field)
		}
		return n, nil
	}
	for _, part := range strings.Split(field, ",") {
		rangePart, stepText, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 {
				return 0, fmt.Errorf("%w: cron step %q", ErrInvalid, part)
			}
			step = n
		}
		start, end := low, high
		if rangePart != "*" {
			from, to, isRange := strings.Cut(rangePart, "-")
			var err error
			if start, err = value(from); err != nil {
				return 0, err
			}
			end = start
			if isRange {
				if end, err = value(to); err != nil || end < start {
					return 0, fmt.Errorf("%w: cron range %q", ErrInvalid, part)
				}
			} else if hasStep {
				end = high
			}
		}
		for n := start; n <= end; n += step {
			bits |= 1 << uint(n)
		}
	}
	return bits, nil
}

func (s Schedule) dayMatches(t time.Time) bool {
	dom := s.dom&(1<<uint(t.Day())) != 0
	dow := s.dow&(1<<uint(t.Weekday())) != 0
	switch {
	case s.domAny && s.dowAny:
		return true
	case s.domAny:
		return dow
	case s.dowAny:
		return dom
	default:
		return dom || dow
	}
}

// Prev is the latest minute at or before t when the task is due, within
// the past 400 days; ok is false when there is none (31 February).
func (s Schedule) Prev(t time.Time) (time.Time, bool) {
	t = t.Truncate(time.Minute)
	limit := t.AddDate(0, 0, -400)
	for t.After(limit) {
		switch {
		case s.month&(1<<uint(t.Month())) == 0:
			// Last minute of the previous month.
			t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location()).Add(-time.Minute)
		case !s.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()).Add(-time.Minute)
		case s.hour&(1<<uint(t.Hour())) == 0:
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location()).Add(-time.Minute)
		case s.minute&(1<<uint(t.Minute())) == 0:
			t = t.Add(-time.Minute)
		default:
			return t, true
		}
	}
	return time.Time{}, false
}
