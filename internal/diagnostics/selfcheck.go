package diagnostics

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SelfCheck is the panel checking itself on demand: its database, Prometheus,
// disks, memory, Agent connections and certificate. It only reads.
type SelfCheck struct {
	DB         *sql.DB
	Prometheus func(context.Context) PrometheusState
	Disks      []Disk
	Agents     func(context.Context) ([]AgentState, error)
	// Certificate is nil when the panel serves plain HTTP.
	Certificate func() (notAfter time.Time, selfSigned bool)
	Version     string
	Started     time.Time
	MemInfo     string // /proc/meminfo; empty skips the memory check
	Now         func() time.Time
}

type PrometheusState struct {
	Configured     bool
	Healthy        bool
	Targets        int
	HealthyTargets int
	Reason         string
}

type Disk struct {
	Label string
	Path  string
}

type AgentState struct {
	Name     string
	Online   bool
	LastSeen time.Time
	Version  string
}

type SelfReport struct {
	CheckedAt time.Time `json:"checkedAt"`
	Overall   Status    `json:"overall"`
	Version   string    `json:"version"`
	UptimeSec int64     `json:"uptimeSec"`
	Checks    []Check   `json:"checks"`
}

const selfCheckTimeout = 8 * time.Second

func (s SelfCheck) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Run performs every check at once, each bounded, and reports them in a fixed
// order.
func (s SelfCheck) Run(ctx context.Context) SelfReport {
	ctx, cancel := context.WithTimeout(ctx, selfCheckTimeout)
	defer cancel()
	type job struct {
		run func(context.Context) Check
	}
	jobs := []job{{run: s.database}, {run: s.prometheus}}
	for _, disk := range s.Disks {
		disk := disk
		jobs = append(jobs, job{run: func(context.Context) Check { return checkDisk(disk) }})
	}
	jobs = append(jobs, job{run: func(context.Context) Check { return checkMemory(s.MemInfo) }}, job{run: s.agents}, job{run: func(context.Context) Check { return s.certificate() }}, job{run: func(context.Context) Check { return s.process() }})
	checks := make([]Check, len(jobs))
	var wait sync.WaitGroup
	for index, item := range jobs {
		wait.Add(1)
		go func(index int, run func(context.Context) Check) {
			defer wait.Done()
			started := time.Now()
			check := run(ctx)
			check.Ms = time.Since(started).Milliseconds()
			checks[index] = check
		}(index, item.run)
	}
	wait.Wait()
	report := SelfReport{CheckedAt: s.now(), Overall: Healthy, Version: s.Version, Checks: []Check{}}
	if !s.Started.IsZero() {
		report.UptimeSec = int64(s.now().Sub(s.Started).Seconds())
	}
	for _, check := range checks {
		if check.Name == "" {
			continue
		}
		report.Checks = append(report.Checks, check)
		if check.Status == Failed {
			report.Overall = Failed
		} else if check.Status == Warning && report.Overall == Healthy {
			report.Overall = Warning
		}
	}
	return report
}

func (s SelfCheck) database(ctx context.Context) Check {
	check := Check{Name: "database"}
	if s.DB == nil {
		check.Status, check.Detail = Failed, "no database connection"
		return check
	}
	started := time.Now()
	var one int
	if err := s.DB.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
		check.Status, check.Detail = Failed, "query failed: "+err.Error()
		check.Suggestion = "check that PostgreSQL is running and the panel can reach it"
		return check
	}
	elapsed := time.Since(started)
	check.Status, check.Detail = Healthy, fmt.Sprintf("answered in %d ms", elapsed.Milliseconds())
	var size int64
	if err := s.DB.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&size); err == nil && size > 0 {
		check.Detail += ", " + humanBytes(size)
	}
	check.Detail += fmt.Sprintf(", %d connections open", s.DB.Stats().OpenConnections)
	if elapsed > 500*time.Millisecond {
		check.Status, check.Suggestion = Warning, "the database is slow to answer; look at the panel host's load and disk"
	}
	return check
}

func (s SelfCheck) prometheus(ctx context.Context) Check {
	check := Check{Name: "prometheus"}
	if s.Prometheus == nil {
		check.Status, check.Detail = Warning, "not configured; monitoring history is unavailable"
		return check
	}
	state := s.Prometheus(ctx)
	switch {
	case !state.Configured:
		check.Status, check.Detail = Warning, "not configured; monitoring history is unavailable"
	case !state.Healthy:
		check.Status, check.Detail = Failed, "not answering"
		if state.Reason != "" {
			check.Detail += ": " + state.Reason
		}
		check.Suggestion = "check the Prometheus service on the panel host"
	default:
		check.Status, check.Detail = Healthy, fmt.Sprintf("%d of %d scrape targets up", state.HealthyTargets, state.Targets)
		if state.Targets > 0 && state.HealthyTargets < state.Targets {
			check.Status, check.Suggestion = Warning, "some hosts are not being scraped; check their Agents"
		}
	}
	return check
}

func checkDisk(disk Disk) Check {
	check := Check{Name: "disk:" + disk.Label}
	free, total, ok := diskSpace(disk.Path)
	if !ok || total <= 0 {
		check.Status, check.Detail = Warning, "cannot read free space"
		return check
	}
	share := float64(free) / float64(total) * 100
	check.Status, check.Detail = Healthy, fmt.Sprintf("%s free of %s (%.0f%%)", humanBytes(free), humanBytes(total), share)
	switch {
	case free < 1<<30 || share < 5:
		check.Status, check.Suggestion = Failed, "almost full; backups and logs will start failing"
	case share < 15:
		check.Status, check.Suggestion = Warning, "running low; remove old backups or logs"
	}
	return check
}

// checkMemory reads MemAvailable, which already counts reclaimable cache.
func checkMemory(path string) Check {
	if path == "" {
		return Check{}
	}
	check := Check{Name: "memory"}
	file, err := os.Open(path)
	if err != nil {
		check.Status, check.Detail = Warning, "cannot read memory figures"
		return check
	}
	defer file.Close()
	values := map[string]int64{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 {
			if value, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				values[strings.TrimSuffix(fields[0], ":")] = value * 1024
			}
		}
	}
	total, available := values["MemTotal"], values["MemAvailable"]
	if total <= 0 {
		check.Status, check.Detail = Warning, "cannot read memory figures"
		return check
	}
	share := float64(available) / float64(total) * 100
	check.Status, check.Detail = Healthy, fmt.Sprintf("%s available of %s (%.0f%%)", humanBytes(available), humanBytes(total), share)
	if swapTotal := values["SwapTotal"]; swapTotal > 0 {
		check.Detail += fmt.Sprintf(", swap %s used", humanBytes(swapTotal-values["SwapFree"]))
	}
	switch {
	case share < 5:
		check.Status, check.Suggestion = Failed, "the panel host is nearly out of memory"
	case share < 15:
		check.Status, check.Suggestion = Warning, "memory is tight on the panel host"
	case total < minimumMemory:
		check.Status, check.Suggestion = Warning, "the panel host has less than the 4 GB minimum; add memory before managing many hosts"
	}
	return check
}

// minimumMemory is the 4 GB minimum as the kernel reports it (a little
// under what is installed).
const minimumMemory = 3500 << 20

func (s SelfCheck) agents(ctx context.Context) Check {
	check := Check{Name: "agents"}
	if s.Agents == nil {
		return Check{}
	}
	items, err := s.Agents(ctx)
	if err != nil {
		check.Status, check.Detail = Warning, "cannot list Agents: "+err.Error()
		return check
	}
	if len(items) == 0 {
		check.Status, check.Detail = Healthy, "no Agent hosts"
		return check
	}
	offline := []string{}
	for _, item := range items {
		if !item.Online {
			name := item.Name
			if !item.LastSeen.IsZero() {
				name += " (last seen " + item.LastSeen.UTC().Format("2006-01-02 15:04") + " UTC)"
			}
			offline = append(offline, name)
		}
	}
	check.Status, check.Detail = Healthy, fmt.Sprintf("%d of %d online", len(items)-len(offline), len(items))
	if len(offline) > 0 {
		check.Detail += "; offline: " + strings.Join(offline, ", ")
		check.Status, check.Suggestion = Warning, "open the host's Agent diagnosis to see why it is offline"
		if len(offline) == len(items) {
			check.Status, check.Suggestion = Failed, "no Agent can reach the panel; check the panel address and port from a host"
		}
	}
	return check
}

func (s SelfCheck) certificate() Check {
	if s.Certificate == nil {
		return Check{}
	}
	check := Check{Name: "certificate"}
	notAfter, selfSigned := s.Certificate()
	if notAfter.IsZero() {
		check.Status, check.Detail = Warning, "no certificate loaded"
		return check
	}
	days := int(notAfter.Sub(s.now()).Hours() / 24)
	check.Status, check.Detail = Healthy, fmt.Sprintf("valid for %d more days (until %s)", days, notAfter.UTC().Format("2006-01-02"))
	if selfSigned {
		check.Detail += ", self-signed"
	}
	switch {
	case days < 0:
		check.Status, check.Suggestion = Failed, "the certificate has expired; browsers and the desktop client will refuse it"
	case days < 14:
		check.Status, check.Suggestion = Warning, "renew or replace the panel certificate soon"
	}
	return check
}

func (s SelfCheck) process() Check {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	return processCheck(runtime.NumGoroutine(), memory.Sys)
}

// processCheck judges the panel process itself. A panel managing tens of
// hosts runs a few hundred goroutines in well under 500 MB; thousands of
// goroutines or gigabytes mean something is leaking (delivery plan 2.11).
func processCheck(goroutines int, sys uint64) Check {
	check := Check{Name: "process", Status: Healthy, Detail: fmt.Sprintf("%d goroutines, %s in use by the panel", goroutines, humanBytes(int64(sys)))}
	switch {
	case goroutines > 20000 || sys > 3<<30:
		check.Status, check.Suggestion = Failed, "the panel process is using far more than usual; restart it (systemctl restart server-panel) and report the panel log"
	case goroutines > 5000 || sys > 1<<30:
		check.Status, check.Suggestion = Warning, "the panel process is using more than usual; watch whether it keeps growing"
	}
	return check
}

func humanBytes(value int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	size := float64(value)
	index := 0
	for size >= 1024 && index < len(units)-1 {
		size /= 1024
		index++
	}
	if index == 0 {
		return fmt.Sprintf("%d B", value)
	}
	return fmt.Sprintf("%.1f %s", size, units[index])
}
