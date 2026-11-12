package agentclient

import "testing"

func TestSmartScanKeepsDeviceTypes(t *testing.T) {
	devices := smartScan([]byte(`{"devices":[{"name":"/dev/sda","type":"sat"},{"name":"/dev/bus/0","type":"megaraid,0"},{"name":"/dev/sda","type":"sat"},{"name":"bogus","type":"x"}]}`))
	if len(devices) != 2 || devices[0] != [2]string{"/dev/sda", "sat"} || devices[1] != [2]string{"/dev/bus/0", "megaraid,0"} {
		t.Fatalf("devices = %v", devices)
	}
	if smartScan([]byte("smartctl: command not found")) != nil {
		t.Fatal("garbage parsed")
	}
}

func TestParseSmartATA(t *testing.T) {
	health, ok := parseSmart("/dev/sda", []byte(`{"device":{"protocol":"ATA"},"model_name":"ST4000 ","serial_number":"Z1","smart_status":{"passed":true},
	"temperature":{"current":38},"power_on_time":{"hours":41000},
	"ata_smart_attributes":{"table":[{"id":5,"raw":{"value":12}},{"id":197,"raw":{"value":4294967298}},{"id":198,"raw":{"value":0}},{"id":9,"raw":{"value":41000}}]}}`))
	if !ok || health.Model != "ST4000" || health.Protocol != "ATA" || !health.Passed || health.Temperature != 38 || health.PowerOnHours != 41000 {
		t.Fatalf("health = %+v", health)
	}
	// 197's high bytes are vendor data; only the low 32 bits count.
	if health.Reallocated != 12 || health.Pending != 2 || health.Uncorrectable != 0 {
		t.Fatalf("counters = %+v", health)
	}
	if problems := health.Problems(); len(problems) != 2 {
		t.Fatalf("problems = %v", problems)
	}
}

func TestParseSmartNVMeAndVirtualDisks(t *testing.T) {
	health, ok := parseSmart("/dev/nvme0", []byte(`{"device":{"protocol":"NVMe"},"smart_status":{"passed":false},"nvme_smart_health_information_log":{"critical_warning":4,"percentage_used":100,"media_errors":3}}`))
	if !ok || health.Passed || health.MediaErrors != 3 || health.CriticalWarning != 4 || health.PercentUsed != 100 || len(health.Problems()) != 4 {
		t.Fatalf("health = %+v problems %v", health, health.Problems())
	}
	healthy, _ := parseSmart("/dev/nvme1", []byte(`{"device":{"protocol":"NVMe"},"smart_status":{"passed":true},"nvme_smart_health_information_log":{"percentage_used":7}}`))
	if len(healthy.Problems()) != 0 {
		t.Fatalf("healthy disk has problems: %v", healthy.Problems())
	}
	// A virtio disk answers without smart_status; nothing is reported.
	if _, ok := parseSmart("/dev/vda", []byte(`{"device":{"protocol":"ATA"},"smartctl":{"messages":[{"string":"Unable to detect device type"}]}}`)); ok {
		t.Fatal("virtual disk reported")
	}
	if _, ok := parseSmart("/dev/vda", nil); ok {
		t.Fatal("empty output reported")
	}
}
