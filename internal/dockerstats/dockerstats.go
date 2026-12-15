// Package dockerstats samples live container resource use (docker stats)
// through the host execution channel, as root when the account may sudo.
package dockerstats

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"strconv"
	"strings"
	"time"
)

var ErrUnavailable = errors.New("docker stats are unavailable")

// Runner runs a shell script on a managed host.
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

type Service struct{ Runner Runner }

// Stat is one container's sample.
type Stat struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CPUPercent float64 `json:"cpuPercent"`
	MemUsage   string  `json:"memUsage"`
	MemPercent float64 `json:"memPercent"`
	NetIO      string  `json:"netIO"`
	BlockIO    string  `json:"blockIO"`
	PIDs       int     `json:"pids"`
}

// The fields are spelled out because "{{json .}}" prints {} on Docker before
// 17.x and .Name does not exist there; names come from docker ps. Docker
// expands the "\t" escapes itself: a literal tab would reach the Agent's
// interactive shell and trigger completion.
const script = "command -v docker >/dev/null 2>&1 || { echo __NODOCKER__; exit 0; }\n" +
	"S=\"\"; [ \"$(id -u)\" = 0 ] || { sudo -n true 2>/dev/null && S=\"sudo -n\"; }\n" +
	"$S docker ps --no-trunc --format 'N\\t{{.ID}}\\t{{.Names}}' 2>&1\n" +
	"$S docker stats --no-stream --format 'S\\t{{.Container}}\\t{{.CPUPerc}}\\t{{.MemUsage}}\\t{{.MemPerc}}\\t{{.NetIO}}\\t{{.BlockIO}}\\t{{.PIDs}}' 2>&1\n"

// Sample returns one docker stats sample of the running containers.
func (s *Service) Sample(ctx context.Context, hostID string) ([]Stat, error) {
	if s == nil || s.Runner == nil {
		return nil, ErrUnavailable
	}
	output, _, err := s.Runner(cmdledger.WithRoutine(ctx, true), hostID, script, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if strings.Contains(output, "__NODOCKER__") {
		return nil, errors.New("docker is not installed on this host")
	}
	return Parse(output)
}

// Parse reads the "N" (id, name) and "S" (stats) lines of the script.
func Parse(output string) ([]Stat, error) {
	names := map[string]string{}
	stats := []Stat{}
	var firstError string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		switch {
		case len(fields) == 3 && fields[0] == "N":
			names[fields[1]] = strings.TrimPrefix(fields[2], "/")
		case len(fields) == 8 && fields[0] == "S":
			pids, _ := strconv.Atoi(strings.TrimSpace(fields[7]))
			stats = append(stats, Stat{ID: fields[1], CPUPercent: percent(fields[2]), MemUsage: fields[3], MemPercent: percent(fields[4]), NetIO: fields[5], BlockIO: fields[6], PIDs: pids})
		case strings.TrimSpace(line) != "" && firstError == "":
			firstError = strings.TrimSpace(line)
		}
	}
	for i := range stats {
		for id, name := range names {
			// Stats print a short ID (or the name on newer Docker).
			if strings.HasPrefix(id, stats[i].ID) || name == stats[i].ID {
				stats[i].ID, stats[i].Name = id, name
				break
			}
		}
	}
	if len(stats) == 0 && firstError != "" {
		if strings.Contains(firstError, "permission denied") {
			return nil, errors.New("the panel account cannot read docker on this host (add it to the docker group or allow sudo)")
		}
		return nil, errors.New(firstError)
	}
	return stats, nil
}

func percent(value string) float64 {
	number, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "%"), 64)
	return number
}
