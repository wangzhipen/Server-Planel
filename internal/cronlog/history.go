package cronlog

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"strconv"
	"strings"
	"time"
)

// HistoryRun is one run read from the "==sp" markers of a task log: a
// start, then its exit code and end, or a skip logged by a locked task
// whose previous run was still going.
type HistoryRun struct {
	Started  string `json:"started"`
	Finished string `json:"finished,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
	Seconds  *int64 `json:"seconds,omitempty"`
}

const markerLayout = "2006-01-02T15:04:05"

// parseHistory turns marker lines into runs, oldest first. A start with no
// exit is a run still going, or one killed before it could log its end.
func parseHistory(output string) []HistoryRun {
	runs := []HistoryRun{}
	open := -1
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "==sp" {
			continue
		}
		switch fields[1] {
		case "start":
			runs = append(runs, HistoryRun{Started: fields[2]})
			open = len(runs) - 1
		case "skip":
			runs = append(runs, HistoryRun{Started: fields[2], Skipped: true})
		case "exit":
			if open < 0 || len(fields) < 4 {
				continue
			}
			code, err := strconv.Atoi(fields[2])
			if err != nil {
				continue
			}
			run := &runs[open]
			run.ExitCode, run.Finished = &code, fields[3]
			if start, err1 := time.Parse(markerLayout, run.Started); err1 == nil {
				if end, err2 := time.Parse(markerLayout, run.Finished); err2 == nil && !end.Before(start) {
					seconds := int64(end.Sub(start) / time.Second)
					run.Seconds = &seconds
				}
			}
			open = -1
		}
	}
	return runs
}

// History returns the last runs (up to 200) of one task.
func (s *Service) History(ctx context.Context, hostID, scope, name string) ([]HistoryRun, error) {
	if s == nil || s.Runner == nil {
		return nil, ErrUnavailable
	}
	if !namePattern.MatchString(name) || (scope != "user" && scope != "system") {
		return nil, ErrInvalid
	}
	dir := `"$U"`
	if scope == "system" {
		dir = `"$Y"`
	}
	output, _, err := s.Runner(cmdledger.WithRoutine(ctx, true), hostID, script(`f=`+dir+`/'`+name+`.log'; [ ! -f "$f" ] || grep -a '^==sp ' "$f" | tail -n 600`), 30*time.Second)
	if err != nil {
		return nil, err
	}
	runs := parseHistory(output)
	if len(runs) > 200 {
		runs = runs[len(runs)-200:]
	}
	return runs, nil
}
