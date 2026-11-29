package agentclient

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// gpuProbe asks nvidia-smi for the GPUs every 15 seconds, in the background so
// a slow driver never holds up a sample. Without nvidia-smi it reports
// nothing and looks again every ten minutes.
type gpuProbe struct {
	mu       sync.Mutex
	at, seen time.Time
	wait     time.Duration
	running  bool
	gpus     []monitoring.GPUSample
}

// hostGPUs outlives the collector.
var hostGPUs = &gpuProbe{}

func (p *gpuProbe) get(now time.Time) []monitoring.GPUSample {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running && (p.at.IsZero() || now.Sub(p.at) >= p.wait) {
		p.running, p.at = true, now
		go func() {
			gpus := probeGPUs()
			p.mu.Lock()
			defer p.mu.Unlock()
			p.running, p.gpus, p.seen, p.wait = false, gpus, time.Now(), 15*time.Second
			if len(gpus) == 0 {
				p.wait = 10 * time.Minute
			}
		}()
	}
	// A driver that hangs must not leave the last reading on the charts.
	if now.Sub(p.seen) > time.Minute {
		return nil
	}
	return p.gpus
}

func probeGPUs() []monitoring.GPUSample {
	path := nvidiaSMI()
	if path == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, monitoring.GPUQuery, "--format=csv,noheader,nounits")
	hideWindow(command)
	output, err := command.Output()
	if err != nil {
		return nil
	}
	return monitoring.ParseGPUs(string(output))
}
