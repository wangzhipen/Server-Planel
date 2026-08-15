package monitoring

import (
	"testing"
	"time"
)

func TestDirectCollectorCalculatesNetworkRatesFromPreviousSample(t *testing.T) {
	collector := &DirectCollector{}
	first := Sample{CapturedAt: time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC), Network: []NetworkSample{{Interface: "eth0", ReceiveBytes: 100, TransmitBytes: 200}}}
	second := Sample{CapturedAt: first.CapturedAt.Add(2 * time.Second), Network: []NetworkSample{{Interface: "eth0", ReceiveBytes: 160, TransmitBytes: 260}}}
	collector.applyNetworkRates("host-1", &first)
	collector.applyNetworkRates("host-1", &second)
	if second.Network[0].ReceiveRateBytes != 30 || second.Network[0].TransmitRateBytes != 30 {
		t.Fatalf("network sample = %#v", second.Network[0])
	}
}
