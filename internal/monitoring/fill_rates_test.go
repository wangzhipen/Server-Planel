package monitoring

import (
	"testing"
	"time"
)

func TestFillMissingRates(t *testing.T) {
	at := time.Date(2026, 11, 24, 5, 0, 0, 0, time.UTC)
	previous := Sample{CapturedAt: at, Network: []NetworkSample{{Interface: "WLAN", ReceiveBytes: 1000, TransmitBytes: 500}}, DiskIO: []DiskIOSample{{Device: "PhysicalDrive0", ReadBytes: 0, WriteBytes: 0}}}
	current := Sample{CapturedAt: at.Add(20 * time.Second), Network: []NetworkSample{{Interface: "WLAN", ReceiveBytes: 3000, TransmitBytes: 900}}, DiskIO: []DiskIOSample{{Device: "PhysicalDrive0", ReadBytes: 400, WriteBytes: 200}}}
	FillMissingRates(&previous, &current)
	if current.Network[0].ReceiveRateBytes != 100 || current.Network[0].TransmitRateBytes != 20 {
		t.Fatalf("network rates = %+v", current.Network[0])
	}
	if current.DiskIO[0].ReadRateBytes != 20 || current.DiskIO[0].WriteRateBytes != 10 {
		t.Fatalf("disk rates = %+v", current.DiskIO[0])
	}
	// Rates the Agent sent are kept.
	reported := Sample{CapturedAt: at.Add(20 * time.Second), Network: []NetworkSample{{Interface: "WLAN", ReceiveBytes: 3000, ReceiveRateBytes: 7}}}
	FillMissingRates(&previous, &reported)
	if reported.Network[0].ReceiveRateBytes != 7 {
		t.Fatalf("reported rate overwritten: %+v", reported.Network[0])
	}
	// A stale previous sample gives nothing.
	stale := Sample{CapturedAt: at.Add(time.Hour), Network: []NetworkSample{{Interface: "WLAN", ReceiveBytes: 9000}}}
	FillMissingRates(&previous, &stale)
	if stale.Network[0].ReceiveRateBytes != 0 {
		t.Fatalf("stale delta used: %+v", stale.Network[0])
	}
}
