//go:build linux

package agentclient

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
)

// StartBlackbox starts the black box (O2). It also takes over SIGTERM and
// SIGINT: the recorder is stopped cleanly (so a normal reboot is not taken
// for a crash) and the signal is then raised again, so the Agent ends the
// way it always has.
func StartBlackbox(ctx context.Context, config Config, configPath string) {
	sampler := &linuxBlackboxSampler{}
	interval := 1
	if sampler.Small() {
		interval = 5
	}
	recorder := &blackbox.Recorder{Dir: blackboxDir(configPath), Interval: interval}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go runBlackbox(runCtx, config, recorder, sampler, stopped)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		received := <-signals
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
		}
		signal.Reset(syscall.SIGTERM, syscall.SIGINT)
		if value, ok := received.(syscall.Signal); ok {
			_ = syscall.Kill(os.Getpid(), value)
		}
		time.Sleep(2 * time.Second)
		os.Exit(1)
	}()
}

type linuxBlackboxSampler struct {
	cpu      cpuTimes
	disk     map[string]diskCounters
	network  map[string]netCounters
	at       time.Time
	smallSet bool
	small    bool
}

func (s *linuxBlackboxSampler) Small() bool {
	if !s.smallSet {
		s.smallSet = true
		memory := readKeyValues("/proc/meminfo")
		s.small = runtime.NumCPU() < 2 || kilobytes(memory["MemTotal"]) < 1<<30
	}
	return s.small
}

func (s *linuxBlackboxSampler) BootID() string {
	return strings.TrimSpace(readFile("/proc/sys/kernel/random/boot_id"))
}

func (s *linuxBlackboxSampler) OOMKills() (uint64, bool) {
	for _, line := range strings.Split(readFile("/proc/vmstat"), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "oom_kill" {
			value, err := strconv.ParseUint(fields[1], 10, 64)
			return value, err == nil
		}
	}
	return 0, false
}

func (s *linuxBlackboxSampler) Point(now time.Time) []float64 {
	point := make([]float64, blackbox.Columns)
	point[blackbox.ColTime] = float64(now.Unix())
	cpu := parseCPU(readFile("/proc/stat"))
	if s.cpu.total > 0 && cpu.total > s.cpu.total {
		point[blackbox.ColCPU] = 100 - 100*float64(cpu.idle-s.cpu.idle)/float64(cpu.total-s.cpu.total)
	}
	s.cpu = cpu
	memory := readKeyValues("/proc/meminfo")
	total, available := kilobytes(memory["MemTotal"]), kilobytes(memory["MemAvailable"])
	if total > 0 {
		point[blackbox.ColMemory] = 100 * float64(total-available) / float64(total)
	}
	point[blackbox.ColMemUsed] = float64(total - available)
	point[blackbox.ColSwapUsed] = float64(kilobytes(memory["SwapTotal"]) - kilobytes(memory["SwapFree"]))
	seconds := now.Sub(s.at).Seconds()
	if s.disk == nil {
		s.disk, s.network = map[string]diskCounters{}, map[string]netCounters{}
	}
	var read, write, receive, transmit float64
	for _, line := range strings.Split(readFile("/proc/diskstats"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || !wholeDisk(fields[2]) {
			continue
		}
		r, _ := strconv.ParseInt(fields[5], 10, 64)
		w, _ := strconv.ParseInt(fields[9], 10, 64)
		r, w = r*512, w*512
		if old, ok := s.disk[fields[2]]; ok && seconds > 0 {
			read += float64(max64(r-old.read, 0)) / seconds
			write += float64(max64(w-old.write, 0)) / seconds
		}
		s.disk[fields[2]] = diskCounters{r, w}
	}
	for _, line := range strings.Split(readFile("/proc/net/dev"), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		fields := strings.Fields(parts[1])
		if name == "lo" || len(fields) < 16 {
			continue
		}
		rx, _ := strconv.ParseInt(fields[0], 10, 64)
		tx, _ := strconv.ParseInt(fields[8], 10, 64)
		if old, ok := s.network[name]; ok && seconds > 0 {
			receive += float64(max64(rx-old.rx, 0)) / seconds
			transmit += float64(max64(tx-old.tx, 0)) / seconds
		}
		s.network[name] = netCounters{rx, tx}
	}
	point[blackbox.ColRead], point[blackbox.ColWrite] = read, write
	point[blackbox.ColReceive], point[blackbox.ColTransmit] = receive, transmit
	if load := strings.Fields(readFile("/proc/loadavg")); len(load) > 0 {
		point[blackbox.ColLoad], _ = strconv.ParseFloat(load[0], 64)
	}
	s.at = now
	return point
}

func (s *linuxBlackboxSampler) Top(now time.Time) blackbox.Top {
	top := blackbox.Top{At: now.Unix(), Procs: []blackbox.Proc{}, Connections: countTCPConnections()}
	for _, process := range topProcesses() {
		top.Procs = append(top.Procs, blackbox.Proc{PID: process.PID, Name: process.Name, User: process.User, CPU: process.CPU, Memory: process.Memory})
	}
	return top
}
