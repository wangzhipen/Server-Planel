//go:build windows

package agentclient

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
)

func TestWindowsBlackboxSampler(t *testing.T) {
	sampler := &windowsBlackboxSampler{}
	bootID := sampler.BootID()
	if !strings.HasPrefix(bootID, "win-") {
		t.Fatalf("unexpected Windows BootID: %q", bootID)
	}
	if sampler.BootID() != bootID {
		t.Fatalf("BootID should remain stable across calls")
	}

	now := time.Now()
	p1 := sampler.Point(now)
	if len(p1) != blackbox.Columns {
		t.Fatalf("expected %d columns, got %d", blackbox.Columns, len(p1))
	}
	if p1[blackbox.ColMemory] <= 0 || p1[blackbox.ColMemory] > 100 {
		t.Fatalf("expected valid memory percent, got %v", p1[blackbox.ColMemory])
	}
	if p1[blackbox.ColMemUsed] <= 0 {
		t.Fatalf("expected positive memory used, got %v", p1[blackbox.ColMemUsed])
	}

	time.Sleep(20 * time.Millisecond)
	p2 := sampler.Point(now.Add(time.Second))
	if p2[blackbox.ColCPU] < 0 || p2[blackbox.ColCPU] > 100 {
		t.Fatalf("expected CPU in [0,100], got %v", p2[blackbox.ColCPU])
	}

	top := sampler.Top(now)
	if top.At != now.Unix() {
		t.Fatalf("expected Top.At=%d, got %d", now.Unix(), top.At)
	}
}
