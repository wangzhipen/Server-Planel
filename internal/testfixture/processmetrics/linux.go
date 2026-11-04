//go:build linux

package processmetrics

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func Read() (Snapshot, error) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return Snapshot{}, err
	}
	io, err := os.ReadFile("/proc/self/io")
	if err != nil {
		return Snapshot{}, err
	}
	values := map[string]uint64{}
	for _, line := range strings.Split(string(status)+"\n"+string(io), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			values[strings.TrimSuffix(fields[0], ":")] = value
		}
	}
	for _, key := range []string{"VmRSS", "rchar", "wchar"} {
		if _, ok := values[key]; !ok {
			return Snapshot{}, fmt.Errorf("missing process counter %s", key)
		}
	}
	// rchar/wchar count actual process I/O including cache hits; physical
	// read_bytes alone can be zero and would miss a repeated cached full read.
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return Snapshot{}, err
	}
	cpu := uint64(usage.Utime.Sec+usage.Stime.Sec)*1_000_000_000 + uint64(usage.Utime.Usec+usage.Stime.Usec)*1000
	return Snapshot{RSS: values["VmRSS"] * 1024, ReadBytes: values["rchar"], WriteBytes: values["wchar"], CPUTimeNS: cpu}, nil
}
