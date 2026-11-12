package agentclient

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// diskHealthProbe asks smartctl about every disk every 30 minutes, in the
// background so a slow disk never holds up a sample. Without smartmontools it
// reports nothing; it is not installed for the user.
type diskHealthProbe struct {
	mu      sync.Mutex
	at      time.Time
	running bool
	disks   []monitoring.DiskHealth
}

func (p *diskHealthProbe) get(now time.Time) []monitoring.DiskHealth {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running && (p.at.IsZero() || now.Sub(p.at) >= 30*time.Minute) {
		p.running, p.at = true, now
		go func() {
			disks := probeDiskHealth()
			p.mu.Lock()
			p.disks, p.running = disks, false
			p.mu.Unlock()
		}()
	}
	return p.disks
}

func probeDiskHealth() []monitoring.DiskHealth {
	smartctl, err := exec.LookPath("smartctl")
	if err != nil {
		return nil
	}
	run := func(args ...string) []byte {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		// smartctl's exit code is a bit mask that is non-zero for many
		// healthy disks too; the JSON tells the truth either way.
		output, _ := exec.CommandContext(ctx, smartctl, args...).Output()
		return output
	}
	disks := []monitoring.DiskHealth{}
	for _, device := range smartScan(run("--scan-open", "-j")) {
		// -n standby leaves sleeping disks asleep; they are read next time.
		args := []string{"-j", "-H", "-A", "-i", "-n", "standby"}
		if device[1] != "" {
			args = append(args, "-d", device[1])
		}
		if health, ok := parseSmart(device[0], run(append(args, device[0])...)); ok {
			disks = append(disks, health)
		}
	}
	return disks
}
