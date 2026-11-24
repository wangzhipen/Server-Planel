//go:build windows

package agentclient

import (
	"strings"
	"testing"
)

func TestKernelVersionString(t *testing.T) {
	cases := []struct {
		hasMajor    bool
		build       string
		hasRevision bool
		want        string
	}{
		{true, "19045", true, "10.0.19045.5131"},
		{true, "19045", false, "10.0.19045"},
		{false, "9600", false, "9600"},
		{false, "", false, "windows"},
	}
	for _, item := range cases {
		if got := kernelVersionString(item.hasMajor, 10, 0, item.build, item.hasRevision, 5131); got != item.want {
			t.Fatalf("kernelVersionString(%v, %q, %v) = %q, want %q", item.hasMajor, item.build, item.hasRevision, got, item.want)
		}
	}
}

func TestWindowsInventoryReportsHardware(t *testing.T) {
	items, err := CollectInventory()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, item := range items {
		found[item.Category+"/"+item.Key] = true
		if item.Category == "system" && item.Key == "kernel" && (item.Value == "windows" || !strings.Contains(item.Value, ".")) {
			t.Fatalf("kernel is not a version: %q", item.Value)
		}
	}
	for _, key := range []string{"cpu/model", "memory/total_bytes", "disk/C:"} {
		if !found[key] {
			t.Fatalf("inventory has no %s", key)
		}
	}
}
