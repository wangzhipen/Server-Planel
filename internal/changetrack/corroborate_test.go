package changetrack

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

func TestCorroborateUsesTheHostsOwnLogs(t *testing.T) {
	at := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	changes := []inventory.Change{
		{Category: "account", Key: "user:backup:1003", Kind: "added", Source: SourceOutside, Sensitive: true},
		{Category: "account", Key: "user:deploy:1001", Kind: "changed", Source: SourceOutside, Sensitive: true},
		{Category: "unit", Key: "miner.service", Kind: "added", Source: SourceOutside},
		{Category: "firewall", Key: "rule:22", Kind: "removed", Source: SourceOutside},
		{Category: "account", Key: "user:old:1004", Kind: "removed", Source: SourcePanel, AuditID: "a1"},
	}
	evidence := []HostEvidence{
		{ID: "e1", Kind: "account_created", Actor: "root", Origin: "203.0.113.9", Target: "backup", At: at.Add(-5 * time.Minute), AttrKind: "outside"},
		{ID: "e2", Kind: "account_changed", Actor: "root", Target: "deploy", At: at.Add(-2 * time.Minute), AttrKind: "session", UserID: "u-carol"},
		{ID: "e3", Kind: "service_installed", Target: "miner", At: at.Add(-time.Hour), AttrKind: "outside"},
		{ID: "e4", Kind: "account_deleted", Target: "old", At: at.Add(-time.Minute), AttrKind: "outside"},
	}
	got := Corroborate(changes, evidence, at)
	if got[0].HostEventID != "e1" || got[0].Source != SourceOutside || !strings.Contains(got[0].Hint, "203.0.113.9") {
		t.Errorf("outside account change not corroborated: %+v", got[0])
	}
	if got[1].HostEventID != "e2" || got[1].Source != SourcePanel || got[1].ActorID != "u-carol" || got[1].Sensitive {
		t.Errorf("a change made in a panel terminal stays outside: %+v", got[1])
	}
	if got[2].HostEventID != "" {
		t.Errorf("an event outside the window was used: %+v", got[2])
	}
	if got[3].HostEventID != "" {
		t.Errorf("a category without host events was matched: %+v", got[3])
	}
	if got[4].HostEventID != "" || got[4].AuditID != "a1" {
		t.Errorf("a panel change was touched: %+v", got[4])
	}
}
