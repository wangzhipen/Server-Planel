//go:build !linux && !windows

// Package agentclient keeps the agent command buildable while Linux is the only supported runtime in Phase 3A.
package agentclient

import (
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

type LinuxCollector struct{}

func Identity() (protocol.Identity, error) {
	return protocol.Identity{}, errors.New("Linux Agent can only run on Linux")
}
func (c *LinuxCollector) Collect(time.Time) (monitoring.Sample, error) {
	return monitoring.Sample{}, errors.New("Linux metrics are unavailable on this operating system")
}
