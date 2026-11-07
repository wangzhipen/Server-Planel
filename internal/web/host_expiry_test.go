package web

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
)

func TestExpirySignalsSayWhenAndWhereToRenew(t *testing.T) {
	now := time.Date(2026, 11, 8, 9, 0, 0, 0, time.UTC)
	signals := expirySignals([]hostprofile.Profile{
		{HostID: "a", ExpiresOn: "2026-11-20", Provider: "腾讯云", RenewURL: "https://console.cloud.tencent.com"},
		{HostID: "b", ExpiresOn: "2026-11-01"},
		{HostID: "c", ExpiresOn: "2027-06-01"},
		{HostID: "gone", ExpiresOn: "2026-11-09"},
	}, map[string]string{"a": "web01", "b": "db01", "c": "cache"}, now, time.UTC)
	if len(signals) != 3 {
		t.Fatalf("hosts the panel no longer has are skipped: %d", len(signals))
	}
	a, b, c := signals[0], signals[1], signals[2]
	if a.Resolved || a.Level != "warning" || !strings.Contains(a.Text, "还剩 12 天") || !strings.Contains(a.Text, "https://console.cloud.tencent.com") || a.Key != "host-expiry:a" || a.Source != "expiry" {
		t.Fatalf("a: %+v", a)
	}
	if b.Resolved || b.Level != "critical" || !strings.Contains(b.Title, "已到期") {
		t.Fatalf("b: %+v", b)
	}
	if !c.Resolved {
		t.Fatalf("c far away must resolve: %+v", c)
	}
}
