package security

import (
	"os"
	"testing"
	"time"
)

// Output captured from the resource script on an OpenCloudOS 9 server.
func TestParseResourcesFromRealHost(t *testing.T) {
	data, err := os.ReadFile("testdata/resources-opencloudos9.txt")
	if err != nil {
		t.Fatal(err)
	}
	result, ok := parseResources(string(data), time.Now())
	if !ok {
		t.Fatal("not parsed")
	}
	if len(result.Cores) == 0 || result.MemTotalKB != 2010392 || result.MemAvailKB != 1395272 || len(result.Load) != 3 || result.Processes == 0 {
		t.Fatalf("result=%+v", result)
	}
	if len(result.TopCPU) == 0 || result.TopCPU[0].Name != "YDService" || result.TopCPU[0].CPU != 6 || len(result.TopMemory) != 10 {
		t.Fatalf("processes cpu=%+v mem=%d", result.TopCPU, len(result.TopMemory))
	}
	if len(result.Disks) == 0 || len(result.Networks) == 0 || len(result.FileSystems) == 0 || len(result.TCPStates) == 0 {
		t.Fatalf("disks=%+v nets=%+v fs=%+v tcp=%v", result.Disks, result.Networks, result.FileSystems, result.TCPStates)
	}
	root := result.FileSystems[0]
	if root.Mount != "/" || root.SizeKB < 1000000 || root.UsedPercent <= 0 || root.UsedPercent >= 100 || root.Type == "" {
		t.Fatalf("root file system=%+v", root)
	}
	for _, disk := range result.Disks {
		if disk.Device == "vda1" || disk.Device == "loop0" {
			t.Fatalf("partitions and loop devices are not disks: %+v", result.Disks)
		}
	}
	if result.CPU < 0 || result.CPU > 100 {
		t.Fatalf("cpu=%v", result.CPU)
	}
}

func TestResourceHints(t *testing.T) {
	hints := resourceHints(Resources{CPU: 97, MemTotalKB: 1000, MemAvailKB: 50, Cores: []CoreUsage{{}, {}}, Load: []float64{9}, TCPStates: map[string]int{"SYN-RECV": 500},
		FileSystems: []FileSystem{{Mount: "/", UsedPercent: 95, InodePct: 40}}, TopPeers: []map[string]any{{"ip": "203.0.113.7", "connections": int64(800)}}})
	if len(hints) != 6 {
		t.Fatalf("hints=%v", hints)
	}
}
