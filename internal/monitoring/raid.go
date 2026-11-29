package monitoring

import "strings"

// RAIDArray is one software RAID (md) array or ZFS pool of a Linux host.
type RAIDArray struct {
	Name string `json:"name"`
	// Kind is "md" or "zfs"; Level is md's (raid1, raid5, …).
	Kind  string `json:"kind"`
	Level string `json:"level,omitempty"`
	// State is md's array_state or the pool's health.
	State string `json:"state"`
	// Disks is how many members the array should have, Missing how many are
	// not there, Faulty those the kernel has thrown out.
	Disks   int      `json:"disks,omitempty"`
	Missing int      `json:"missing,omitempty"`
	Faulty  []string `json:"faulty,omitempty"`
	// Sync is what the array is doing (resync, recover, check…), and how far.
	Sync        string  `json:"sync,omitempty"`
	SyncPercent float64 `json:"syncPercent,omitempty"`
}

// Failing reports whether the array has lost redundancy or data.
func (a RAIDArray) Failing() bool {
	if a.Kind == "zfs" {
		return a.State != "ONLINE"
	}
	return a.Missing > 0 || len(a.Faulty) > 0 || a.State == "broken"
}

// RAIDProblems counts the arrays that need attention.
func RAIDProblems(arrays []RAIDArray) int {
	count := 0
	for _, array := range arrays {
		if array.Failing() {
			count++
		}
	}
	return count
}

// ParseZpools reads `zpool list -H -o name,health`.
func ParseZpools(output string) []RAIDArray {
	pools := []RAIDArray{}
	for _, line := range strings.Split(output, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && len(pools) < 32 {
			pools = append(pools, RAIDArray{Name: fields[0], Kind: "zfs", State: fields[1]})
		}
	}
	return pools
}
