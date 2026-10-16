package agentclient

import (
	"strconv"
	"strings"
	"time"
)

// cronMatches reports whether a five-field cron schedule (minute hour
// day-of-month month day-of-week) fires at t. It supports *, lists, ranges,
// steps and month/day names; when both day fields are restricted either may
// match, as in Vixie cron. Sunday is 0 or 7.
func cronMatches(schedule string, t time.Time) bool {
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return false
	}
	minute, ok1 := cronField(fields[0], 0, 59, nil)
	hour, ok2 := cronField(fields[1], 0, 23, nil)
	dom, ok3 := cronField(fields[2], 1, 31, nil)
	month, ok4 := cronField(fields[3], 1, 12, monthNames)
	dow, ok5 := cronField(fields[4], 0, 7, dayNames)
	if !(ok1 && ok2 && ok3 && ok4 && ok5) {
		return false
	}
	if dow[7] {
		dow[0] = true
	}
	if !minute[t.Minute()] || !hour[t.Hour()] || !month[int(t.Month())] {
		return false
	}
	domAny, dowAny := fields[2] == "*" || strings.HasPrefix(fields[2], "*/") && fields[2] == "*/1", fields[4] == "*" || fields[4] == "*/1"
	domHit, dowHit := dom[t.Day()], dow[int(t.Weekday())]
	switch {
	case domAny && dowAny:
		return true
	case domAny:
		return dowHit
	case dowAny:
		return domHit
	}
	return domHit || dowHit
}

var (
	monthNames = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
	dayNames   = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
)

func cronField(field string, low, high int, names map[string]int) (map[int]bool, bool) {
	set := map[int]bool{}
	value := func(text string) (int, bool) {
		if n, ok := names[strings.ToLower(text)]; ok {
			return n, true
		}
		n, err := strconv.Atoi(text)
		return n, err == nil && n >= low && n <= high
	}
	for _, part := range strings.Split(field, ",") {
		step := 1
		if base, stepText, found := strings.Cut(part, "/"); found {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 {
				return nil, false
			}
			part, step = base, n
		}
		first, last := low, high
		switch {
		case part == "*":
		case strings.Contains(part, "-"):
			a, b, _ := strings.Cut(part, "-")
			var okA, okB bool
			if first, okA = value(a); !okA {
				return nil, false
			}
			if last, okB = value(b); !okB || last < first {
				return nil, false
			}
		default:
			n, ok := value(part)
			if !ok {
				return nil, false
			}
			first, last = n, n
			if step > 1 {
				last = high
			}
		}
		for n := first; n <= last; n += step {
			set[n] = true
		}
	}
	return set, true
}
