package probe

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// The monthly SLA report: per check, the month's availability against its
// promise (Rules.SLO), the downtime the promise allows and the downtime
// there was, from the incidents.

// SLARow is one check in the report.
type SLARow struct {
	CheckID string `json:"checkId"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	// Availability is the share of successful runs in percent; -1 = no runs.
	Availability float64 `json:"availability"`
	Runs         int     `json:"runs"`
	AvgLatencyMs float64 `json:"avgLatencyMs"`
	SLO          float64 `json:"slo,omitempty"`
	// Met is whether the promise was kept; absent without an SLO or runs.
	Met             *bool   `json:"met,omitempty"`
	AllowedMinutes  float64 `json:"allowedMinutes,omitempty"`
	DowntimeMinutes float64 `json:"downtimeMinutes"`
	Incidents       int     `json:"incidents"`
	LongestMinutes  float64 `json:"longestMinutes"`
}

// SLAReport is one month.
type SLAReport struct {
	Month string    `json:"month"`
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	// Partial is true for the month in progress.
	Partial bool     `json:"partial"`
	Rows    []SLARow `json:"rows"`
	// Overall is the run-weighted availability of all checks; -1 = no runs.
	Overall float64 `json:"overall"`
	Met     int     `json:"met"`
	Missed  int     `json:"missed"`
}

// AvailabilityBetween is the share of successful runs in [from, to).
func (s *Store) AvailabilityBetween(ctx context.Context, checkID string, from, to time.Time) (float64, float64, int, error) {
	var total, ok, sum sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT SUM(total),SUM(ok),SUM(latency_sum_us) FROM probe_hourly WHERE check_id=? AND node=? AND hour>=? AND hour<?`, checkID, RunNode, formatTime(from.UTC().Truncate(time.Hour)), formatTime(to.UTC())).Scan(&total, &ok, &sum)
	if err != nil || !total.Valid || total.Int64 == 0 {
		return -1, 0, 0, err
	}
	return float64(ok.Int64) * 100 / float64(total.Int64), float64(sum.Int64) / float64(total.Int64) / 1000, int(total.Int64), nil
}

// monthRange reads "2026-10" in the panel's time zone; empty is this month.
func monthRange(month string, now time.Time) (time.Time, time.Time, error) {
	now = now.Local()
	if strings.TrimSpace(month) == "" {
		month = now.Format("2006-01")
	}
	from, err := time.ParseInLocation("2006-01", month, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: month is YYYY-MM", ErrInvalid)
	}
	if from.After(now) || from.Year() < 2000 {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: month is in the future", ErrInvalid)
	}
	return from, from.AddDate(0, 1, 0), nil
}

// downtime adds up the down incidents overlapping [from, to).
func downtime(incidents []Incident, from, to, now time.Time) (count int, total, longest float64) {
	for _, incident := range incidents {
		if incident.Kind != "down" {
			continue
		}
		end := now
		if incident.ResolvedAt != nil {
			end = *incident.ResolvedAt
		}
		start := incident.StartedAt
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if !end.After(start) {
			continue
		}
		minutes := end.Sub(start).Minutes()
		count++
		total += minutes
		longest = math.Max(longest, minutes)
	}
	return count, math.Round(total*10) / 10, math.Round(longest*10) / 10
}

// SLAReport builds the report of one month for every scheduled check.
func (s *Service) SLAReport(ctx context.Context, month string) (SLAReport, error) {
	now := s.now()
	from, to, err := monthRange(month, now)
	if err != nil {
		return SLAReport{}, err
	}
	report := SLAReport{Month: from.Format("2006-01"), From: from, To: to, Partial: now.Before(to), Rows: []SLARow{}, Overall: -1}
	end := to
	if report.Partial {
		end = now
	}
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return report, err
	}
	var weighted float64
	var runs int
	for _, check := range checks {
		if check.Line != "" || check.CreatedAt.After(to) {
			continue
		}
		row := SLARow{CheckID: check.ID, Name: check.Name, Kind: check.Spec.Kind, Target: check.Spec.Target, SLO: check.Rules.SLO}
		row.Availability, row.AvgLatencyMs, row.Runs, err = s.Store.AvailabilityBetween(ctx, check.ID, from, end)
		if err != nil {
			return report, err
		}
		row.AvgLatencyMs = math.Round(row.AvgLatencyMs*10) / 10
		incidents, _ := s.Store.Incidents(ctx, check.ID, 1000)
		row.Incidents, row.DowntimeMinutes, row.LongestMinutes = downtime(incidents, from, end, now)
		if row.SLO > 0 {
			row.AllowedMinutes = math.Round(to.Sub(from).Minutes()*(100-row.SLO)/100*10) / 10
			if row.Runs > 0 {
				met := row.Availability >= row.SLO
				row.Met = &met
				if met {
					report.Met++
				} else {
					report.Missed++
				}
			}
		}
		if row.Runs > 0 {
			weighted += row.Availability * float64(row.Runs)
			runs += row.Runs
		}
		report.Rows = append(report.Rows, row)
	}
	if runs > 0 {
		report.Overall = math.Round(weighted/float64(runs)*1000) / 1000
	}
	// Missed promises first, then the least available.
	sort.SliceStable(report.Rows, func(i, j int) bool {
		a, b := report.Rows[i], report.Rows[j]
		if (a.Met != nil && !*a.Met) != (b.Met != nil && !*b.Met) {
			return a.Met != nil && !*a.Met
		}
		if (a.Availability < 0) != (b.Availability < 0) {
			return b.Availability < 0
		}
		return a.Availability < b.Availability
	})
	return report, nil
}
