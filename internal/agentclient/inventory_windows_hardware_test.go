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

func TestWindowsInventoryMeetsTheContract(t *testing.T) {
	items, err := CollectInventory()
	if err != nil {
		t.Fatal(err)
	}
	if missing := missingInventoryKeys(items); len(missing) > 0 {
		t.Fatalf("Windows inventory misses %v", missing)
	}
	for _, item := range items {
		if item.Category == "system" && item.Key == "kernel" && (item.Value == "windows" || !strings.Contains(item.Value, ".")) {
			t.Fatalf("kernel is not a version: %q", item.Value)
		}
		if item.Category == "disk" && item.Key == "C:" && !strings.Contains(item.Value, "\"mount\":\"C:\"") {
			t.Fatalf("C: disk lacks its mount: %s", item.Value)
		}
	}
}

func TestPageFileSwap(t *testing.T) {
	total, free := pageFileSwap(memoryStatusEx{TotalPhys: 16, AvailPhys: 6, TotalPageFile: 20, AvailPageFile: 8})
	// swap total 4; commit used 12, RAM used 10, so 2 of swap used.
	if total != 4 || free != 2 {
		t.Fatalf("pageFileSwap = %d, %d", total, free)
	}
	if total, free := pageFileSwap(memoryStatusEx{TotalPhys: 16, TotalPageFile: 16}); total != 0 || free != 0 {
		t.Fatalf("no page file = %d, %d", total, free)
	}
}
