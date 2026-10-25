package alerthub

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

func clockMinutes(value string) (int, bool) {
	hours, minutes, found := strings.Cut(strings.TrimSpace(value), ":")
	if !found {
		return 0, false
	}
	h, err1 := strconv.Atoi(hours)
	m, err2 := strconv.Atoi(minutes)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(minutes) != 2 {
		return 0, false
	}
	return h*60 + m, true
}

func normalizeWindows(windows []Window) ([]Window, error) {
	if len(windows) > 10 {
		return nil, fmt.Errorf("%w: at most 10 maintenance windows", ErrInvalid)
	}
	clean := []Window{}
	for _, window := range windows {
		start, ok1 := clockMinutes(window.Start)
		end, ok2 := clockMinutes(window.End)
		if !ok1 || !ok2 || start == end {
			return nil, fmt.Errorf("%w: maintenance windows need a start and an end like 03:00", ErrInvalid)
		}
		seen := map[int]bool{}
		days := []int{}
		for _, day := range window.Days {
			if day < 0 || day > 6 {
				return nil, fmt.Errorf("%w: maintenance day", ErrInvalid)
			}
			if !seen[day] {
				seen[day] = true
				days = append(days, day)
			}
		}
		sort.Ints(days)
		if len(days) == 7 {
			days = nil
		}
		clean = append(clean, Window{Days: days, Start: fmt.Sprintf("%02d:%02d", start/60, start%60), End: fmt.Sprintf("%02d:%02d", end/60, end%60)})
	}
	return clean, nil
}

func (w Window) onDay(day time.Weekday) bool {
	if len(w.Days) == 0 {
		return true
	}
	for _, value := range w.Days {
		if time.Weekday(value) == day {
			return true
		}
	}
	return false
}

// windowOpen reports whether any window covers the moment (local time).
func windowOpen(windows []Window, at time.Time) bool {
	local := at.Local()
	minute := local.Hour()*60 + local.Minute()
	for _, window := range windows {
		start, _ := clockMinutes(window.Start)
		end, _ := clockMinutes(window.End)
		if start < end {
			if window.onDay(local.Weekday()) && minute >= start && minute < end {
				return true
			}
			continue
		}
		// Crosses midnight: the window belongs to the day it starts on.
		if window.onDay(local.Weekday()) && minute >= start {
			return true
		}
		if window.onDay(local.AddDate(0, 0, -1).Weekday()) && minute < end {
			return true
		}
	}
	return false
}

// activeAt reports whether the silence applies at the moment.
func (s Silence) activeAt(at time.Time) bool {
	if !s.Enabled {
		return false
	}
	if s.EndsAt != nil {
		if s.StartsAt != nil && at.Before(*s.StartsAt) {
			return false
		}
		if at.Before(*s.EndsAt) {
			return true
		}
	}
	return len(s.Windows) > 0 && windowOpen(s.Windows, at)
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// matches reports whether the silence covers the signal.
func (s Silence) matches(signal Signal) bool {
	if len(s.Sources) > 0 && !contains(s.Sources, signal.Source) {
		return false
	}
	if len(s.HostIDs) > 0 && !contains(s.HostIDs, signal.HostID) {
		return false
	}
	if match := strings.ToLower(strings.TrimSpace(s.Match)); match != "" {
		if !strings.Contains(strings.ToLower(signal.Title), match) && !strings.Contains(strings.ToLower(signal.Key), match) {
			return false
		}
	}
	return true
}
