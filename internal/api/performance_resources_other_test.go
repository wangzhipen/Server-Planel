//go:build !windows && !linux

package api

import (
	"fmt"
	"os"
)

func performanceGateEnabled() bool { return os.Getenv("PANEL_PERFORMANCE_GATE") == "1" }
func readGateResources() (gateResources, error) {
	return gateResources{}, fmt.Errorf("performance resource counters require Windows or Linux")
}
