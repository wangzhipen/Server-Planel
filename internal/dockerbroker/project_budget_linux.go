//go:build linux

package dockerbroker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

const customProfileLabelValue = "custom"

// A broker lock serializes the fresh resource observation and the Compose up.
// Stopped managed containers still retain commitment; down releases it.
func (h *handler) requireProjectBudget(ctx context.Context, content []byte, name string, p ProjectPolicy) error {
	var doc struct {
		Services map[string]struct {
			CPUs   float64 `json:"cpus"`
			Memory any     `json:"mem_limit"`
		} `json:"services"`
	}
	if json.Unmarshal(content, &doc) != nil {
		return ErrDenied
	}
	requestedCPU, requestedMem := 0, 0
	for _, s := range doc.Services {
		mem, ok := composeMemoryMiB(s.Memory)
		if !ok {
			return ErrDenied
		}
		requestedCPU += int(s.CPUs*1000 + 0.5)
		requestedMem += mem
	}
	maxCPU := runtime.NumCPU() * 500
	if maxCPU > p.CPUMilli {
		maxCPU = p.CPUMilli
	}
	meminfo, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return err
	}
	total, available := 0, 0
	for _, line := range strings.Split(string(meminfo), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, e := strconv.Atoi(f[1])
		if e != nil {
			continue
		}
		if f[0] == "MemTotal:" {
			total = kb / 1024
		}
		if f[0] == "MemAvailable:" {
			available = kb / 1024
		}
	}
	maxMem := total / 2
	if maxMem > p.MemoryMiB {
		maxMem = p.MemoryMiB
	}
	if available < 128 || requestedMem > available-128 {
		return fmt.Errorf("project live memory reserve: %w", ErrDenied)
	}
	ids, err := h.runner.Run(ctx, "ps", "-aq", "--filter", "label="+ManagedLabel+"="+ManagedValue, "--filter", "label="+OwnerLabel+"="+OwnerValue)
	if err != nil {
		return err
	}
	refs := strings.Fields(ids)
	if len(refs) > 64 {
		return ErrDenied
	}
	usedCPU, usedMem := 0, 0
	for _, id := range refs {
		if !containerIDPattern.MatchString(id) {
			return ErrDenied
		}
		out, err := h.runner.Run(ctx, "inspect", "--format", `{{.HostConfig.NanoCpus}}|{{.HostConfig.Memory}}|{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.server-panel.profile"}}`, id)
		if err != nil {
			return err
		}
		fields := strings.Split(strings.TrimSpace(out), "|")
		if len(fields) != 4 {
			return ErrDenied
		}
		cpu, e1 := parseDockerResourceInteger(fields[0])
		mem, e2 := parseDockerResourceInteger(fields[1])
		if e1 != nil || e2 != nil || cpu < 0 || mem < 0 {
			return ErrDenied
		}
		// An ordinary container created in the Docker page may have no CPU or
		// memory limit; it commits nothing to the project budget. Without
		// this, one such container refused every project start and every
		// managed create on the host.
		if (cpu == 0 || mem == 0) && fields[3] != customProfileLabelValue {
			return ErrDenied
		}
		if fields[2] == name {
			continue
		}
		usedCPU += int((cpu + 999999) / 1000000)
		usedMem += int((mem + (1 << 20) - 1) / (1 << 20))
	}
	if requestedCPU+usedCPU > maxCPU || requestedMem+usedMem > maxMem {
		return fmt.Errorf("project cumulative resource commitment: %w", ErrDenied)
	}
	return nil
}
