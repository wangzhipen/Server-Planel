package agentclient

import (
	"encoding/json"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// smartScan reads `smartctl --scan-open -j` and returns the devices with the
// -d type smartctl chose for each (needed behind RAID controllers).
func smartScan(output []byte) [][2]string {
	var scan struct {
		Devices []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"devices"`
	}
	if json.Unmarshal(output, &scan) != nil {
		return nil
	}
	devices := [][2]string{}
	seen := map[string]bool{}
	for _, device := range scan.Devices {
		key := device.Name + "|" + device.Type
		if device.Name == "" || seen[key] || !strings.HasPrefix(device.Name, "/dev/") {
			continue
		}
		seen[key] = true
		devices = append(devices, [2]string{device.Name, device.Type})
		if len(devices) == 32 {
			break
		}
	}
	return devices
}

// parseSmart reads `smartctl -j -H -A -i <device>`. ok is false when the
// device does not answer SMART (virtual disks), so nothing is reported for it.
func parseSmart(device string, output []byte) (monitoring.DiskHealth, bool) {
	var report struct {
		Device struct {
			Protocol string `json:"protocol"`
		} `json:"device"`
		ModelName    string `json:"model_name"`
		SerialNumber string `json:"serial_number"`
		SmartStatus  *struct {
			Passed bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current float64 `json:"current"`
		} `json:"temperature"`
		PowerOnTime struct {
			Hours int64 `json:"hours"`
		} `json:"power_on_time"`
		ATA struct {
			Table []struct {
				ID  int `json:"id"`
				Raw struct {
					Value int64 `json:"value"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
		NVMe *struct {
			CriticalWarning int64 `json:"critical_warning"`
			PercentageUsed  int64 `json:"percentage_used"`
			MediaErrors     int64 `json:"media_errors"`
		} `json:"nvme_smart_health_information_log"`
	}
	if json.Unmarshal(output, &report) != nil || report.SmartStatus == nil {
		return monitoring.DiskHealth{}, false
	}
	health := monitoring.DiskHealth{
		Device: device, Model: strings.TrimSpace(report.ModelName), Serial: strings.TrimSpace(report.SerialNumber),
		Protocol: report.Device.Protocol, Passed: report.SmartStatus.Passed,
		Temperature: report.Temperature.Current, PowerOnHours: report.PowerOnTime.Hours,
	}
	for _, attribute := range report.ATA.Table {
		// The raw value of these three is a sector count; vendors pack other
		// data into the high bytes of some, so keep the low 32 bits.
		raw := attribute.Raw.Value & 0xffffffff
		switch attribute.ID {
		case 5:
			health.Reallocated = raw
		case 197:
			health.Pending = raw
		case 198:
			health.Uncorrectable = raw
		}
	}
	if report.NVMe != nil {
		health.MediaErrors, health.CriticalWarning, health.PercentUsed = report.NVMe.MediaErrors, report.NVMe.CriticalWarning, report.NVMe.PercentageUsed
	}
	return health, true
}
