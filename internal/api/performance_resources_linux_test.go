//go:build linux

package api

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func performanceGateEnabled() bool { return os.Getenv("PANEL_PERFORMANCE_GATE") == "1" }
func readGateResources() (gateResources, error) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return gateResources{}, err
	}
	io, err := os.ReadFile("/proc/self/io")
	if err != nil {
		return gateResources{}, err
	}
	values := map[string]uint64{}
	for _, line := range strings.Split(string(status)+"\n"+string(io), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			values[strings.TrimSuffix(fields[0], ":")] = value
		}
	}
	if _, ok := values["VmRSS"]; !ok {
		return gateResources{}, fmt.Errorf("missing process RSS")
	}
	// rchar/wchar count actual process I/O including cache hits; physical
	// read_bytes alone can be zero and would miss a repeated cached full read.
	return gateResources{RSS: values["VmRSS"] * 1024, ReadBytes: values["rchar"], WriteBytes: values["wchar"]}, nil
}
