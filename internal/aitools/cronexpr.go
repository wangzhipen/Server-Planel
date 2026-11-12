package aitools

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A small reader for the five-field crontab expressions the cron tools
// write (plan A5: "explain the next runs before saving"). It understands
// numbers, *, ranges, steps, lists, month and weekday names and the @
// shortcuts; @reboot has no next run.

type cronSchedule struct {
	minute, hour, day, month, weekday []bool
	// Like cron itself: when both day of month and weekday are restricted,
	// a day matches if either does.
	dayStar, weekdayStar bool
}

var cronShortcuts = map[string]string{
	"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *",
	"@weekly": "0 0 * * 0", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
}

var (
	cronMonths    = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
	cronWeekdays  = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
	errCronReboot = errors.New("@reboot 在主机开机时执行一次，没有固定的下次运行时间")
)

func parseCron(expression string) (cronSchedule, error) {
	expression = strings.TrimSpace(expression)
	if strings.EqualFold(expression, "@reboot") {
		return cronSchedule{}, errCronReboot
	}
	if value, ok := cronShortcuts[strings.ToLower(expression)]; ok {
		expression = value
	}
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return cronSchedule{}, fmt.Errorf("计划表达式要有 5 段（分 时 日 月 周），现在是 %d 段", len(fields))
	}
	var schedule cronSchedule
	var err error
	if schedule.minute, err = cronField(fields[0], 0, 59, nil, "分钟"); err != nil {
		return schedule, err
	}
	if schedule.hour, err = cronField(fields[1], 0, 23, nil, "小时"); err != nil {
		return schedule, err
	}
	if schedule.day, err = cronField(fields[2], 1, 31, nil, "日"); err != nil {
		return schedule, err
	}
	if schedule.month, err = cronField(fields[3], 1, 12, cronMonths, "月"); err != nil {
		return schedule, err
	}
	if schedule.weekday, err = cronField(fields[4], 0, 7, cronWeekdays, "星期"); err != nil {
		return schedule, err
	}
	// 7 is Sunday too.
	if schedule.weekday[7] {
		schedule.weekday[0] = true
	}
	schedule.dayStar = fields[2] == "*" || fields[2] == "?"
	schedule.weekdayStar = fields[4] == "*" || fields[4] == "?"
	return schedule, nil
}

func cronField(field string, low, high int, names map[string]int, label string) ([]bool, error) {
	set := make([]bool, high+1)
	value := func(text string) (int, error) {
		if number, ok := names[strings.ToLower(text)]; ok {
			return number, nil
		}
		number, err := strconv.Atoi(text)
		if err != nil || number < low || number > high {
			return 0, fmt.Errorf("%s 「%s」不在 %d–%d 之间", label, text, low, high)
		}
		return number, nil
	}
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return nil, fmt.Errorf("%s 里有空的一项", label)
		}
		step := 1
		if index := strings.Index(part, "/"); index >= 0 {
			number, err := strconv.Atoi(part[index+1:])
			if err != nil || number < 1 {
				return nil, fmt.Errorf("%s 的步长「%s」无效", label, part[index+1:])
			}
			step, part = number, part[:index]
		}
		start, end := low, high
		switch {
		case part == "*" || part == "?":
		case strings.Contains(part, "-"):
			bounds := strings.SplitN(part, "-", 2)
			var err error
			if start, err = value(bounds[0]); err != nil {
				return nil, err
			}
			if end, err = value(bounds[1]); err != nil {
				return nil, err
			}
			if start > end {
				return nil, fmt.Errorf("%s 的范围「%s」开始大于结束", label, part)
			}
		default:
			number, err := value(part)
			if err != nil {
				return nil, err
			}
			start = number
			if step == 1 {
				end = number
			}
		}
		for number := start; number <= end; number += step {
			set[number] = true
		}
	}
	return set, nil
}

func (s cronSchedule) matchesDay(at time.Time) bool {
	day, weekday := s.day[at.Day()], s.weekday[int(at.Weekday())]
	switch {
	case s.dayStar && s.weekdayStar:
		return true
	case s.dayStar:
		return weekday
	case s.weekdayStar:
		return day
	}
	return day || weekday
}

// next is the first run strictly after the given time, within five years.
func (s cronSchedule) next(after time.Time) (time.Time, bool) {
	at := after.Truncate(time.Minute).Add(time.Minute)
	limit := after.AddDate(5, 0, 0)
	for at.Before(limit) {
		if !s.month[int(at.Month())] {
			at = time.Date(at.Year(), at.Month()+1, 1, 0, 0, 0, 0, at.Location())
			continue
		}
		if !s.matchesDay(at) {
			at = time.Date(at.Year(), at.Month(), at.Day()+1, 0, 0, 0, 0, at.Location())
			continue
		}
		if !s.hour[at.Hour()] {
			at = time.Date(at.Year(), at.Month(), at.Day(), at.Hour()+1, 0, 0, 0, at.Location())
			continue
		}
		if !s.minute[at.Minute()] {
			at = at.Add(time.Minute)
			continue
		}
		return at, true
	}
	return time.Time{}, false
}

// cronNextRuns lists the next runs of an expression after now.
func cronNextRuns(expression string, now time.Time, count int) ([]time.Time, error) {
	schedule, err := parseCron(expression)
	if err != nil {
		return nil, err
	}
	runs := []time.Time{}
	at := now
	for len(runs) < count {
		next, ok := schedule.next(at)
		if !ok {
			break
		}
		runs = append(runs, next)
		at = next
	}
	if len(runs) == 0 {
		return nil, errors.New("这个表达式在五年内不会运行（例如 2 月 30 日）")
	}
	return runs, nil
}
