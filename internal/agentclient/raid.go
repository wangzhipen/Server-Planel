package agentclient

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// raidProbe reads the md arrays from /sys every minute, and the ZFS pools when
// zpool is installed, in the background so a hung pool never holds up a sample.
type raidProbe struct {
	mu      sync.Mutex
	at      time.Time
	running bool
	arrays  []monitoring.RAIDArray
}

// hostRAIDs outlives the collector.
var hostRAIDs = &raidProbe{}

func (p *raidProbe) get(now time.Time) []monitoring.RAIDArray {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running && (p.at.IsZero() || now.Sub(p.at) >= time.Minute) {
		p.running, p.at = true, now
		go func() {
			arrays := append(readMD("/sys/block"), readZpools()...)
			p.mu.Lock()
			p.arrays, p.running = arrays, false
			p.mu.Unlock()
		}()
	}
	return p.arrays
}

func readZpools() []monitoring.RAIDArray {
	zpool, err := exec.LookPath("zpool")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, zpool, "list", "-H", "-o", "name,health").Output()
	if err != nil {
		return nil
	}
	return monitoring.ParseZpools(string(output))
}

func readMD(root string) []monitoring.RAIDArray {
	folders, _ := filepath.Glob(filepath.Join(root, "md*", "md"))
	sort.Strings(folders)
	arrays := []monitoring.RAIDArray{}
	for _, folder := range folders {
		read := func(name string) string {
			data, _ := os.ReadFile(filepath.Join(folder, name))
			return strings.TrimSpace(string(data))
		}
		array := monitoring.RAIDArray{Name: filepath.Base(filepath.Dir(folder)), Kind: "md", Level: read("level"), State: read("array_state")}
		// A container or an assembled-but-stopped array keeps nothing safe.
		if array.Level == "" || array.Level == "container" || array.State == "clear" || array.State == "inactive" || len(arrays) == 32 {
			continue
		}
		array.Disks, _ = strconv.Atoi(strings.Fields(read("raid_disks") + " 0")[0])
		array.Missing, _ = strconv.Atoi(read("degraded"))
		if action := read("sync_action"); action != "" && action != "idle" {
			array.Sync = action
			if done, total, ok := strings.Cut(read("sync_completed"), " / "); ok {
				a, _ := strconv.ParseFloat(strings.TrimSpace(done), 64)
				b, _ := strconv.ParseFloat(strings.TrimSpace(total), 64)
				if b > 0 && a >= 0 && a <= b {
					array.SyncPercent = a / b * 100
				}
			}
		}
		members, _ := filepath.Glob(filepath.Join(folder, "dev-*", "state"))
		sort.Strings(members)
		for _, member := range members {
			data, _ := os.ReadFile(member)
			if strings.Contains(string(data), "faulty") && len(array.Faulty) < 16 {
				array.Faulty = append(array.Faulty, strings.TrimPrefix(filepath.Base(filepath.Dir(member)), "dev-"))
			}
		}
		arrays = append(arrays, array)
	}
	return arrays
}
