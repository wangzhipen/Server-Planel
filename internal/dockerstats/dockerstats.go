// Package dockerstats samples live container resource use (docker stats)
// through the host execution channel, as root when the account may sudo.
package dockerstats

import (
	"context"
	"encoding/json"
	"errors"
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

const script = `command -v docker >/dev/null 2>&1 || { echo "__NODOCKER__"; exit 0; }
S=""; [ "$(id -u)" = 0 ] || { sudo -n true 2>/dev/null && S="sudo -n"; }
$S docker stats --no-stream --format '{{json .}}' 2>&1`

// Sample returns one docker stats sample of the running containers.
func (s *Service) Sample(ctx context.Context, hostID string) ([]Stat, error) {
	if s == nil || s.Runner == nil {
		return nil, ErrUnavailable
	}
	output, _, err := s.Runner(ctx, hostID, script, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if strings.Contains(output, "__NODOCKER__") {
		return nil, errors.New("docker is not installed on this host")
	}
	stats, parseErr := Parse(output)
	if len(stats) == 0 && parseErr != nil {
		return nil, parseErr
	}
	return stats, nil
}

// Parse reads `docker stats --format '{{json .}}'` lines.
func Parse(output string) ([]Stat, error) {
	stats := []Stat{}
	var firstError string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw map[string]string
		if json.Unmarshal([]byte(line), &raw) != nil {
			if firstError == "" {
				firstError = line
			}
			continue
		}
		pids, _ := strconv.Atoi(raw["PIDs"])
		stats = append(stats, Stat{ID: raw["ID"], Name: raw["Name"], CPUPercent: percent(raw["CPUPerc"]), MemUsage: raw["MemUsage"], MemPercent: percent(raw["MemPerc"]), NetIO: raw["NetIO"], BlockIO: raw["BlockIO"], PIDs: pids})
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
