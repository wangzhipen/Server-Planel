// Package insight looks ahead and beyond fixed thresholds: when a host's
// disk will be full at its current rate, and when CPU, memory or load is far
// above what is normal for that host. Findings are alerts (source
// "insight") and a summary the monitoring page shows.
package insight

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// Forecast is the disk outlook of one host.
type Forecast struct {
	Usage       float64 `json:"usage"`       // percent now
	PerDay      float64 `json:"perDay"`      // percentage points a day
	DaysLeft    float64 `json:"daysLeft"`    // until 100 %; 0 when not growing
	BasedOnDays float64 `json:"basedOnDays"` // span of the samples used
}

// Anomaly is a metric far above the host's own normal.
type Anomaly struct {
	Metric   string  `json:"metric"` // cpu | memory | load
	Value    float64 `json:"value"`
	Baseline float64 `json:"baseline"`
	Spread   float64 `json:"spread"`
	// HourBaseline is the normal for this hour of the day, when the week
	// had enough samples of it.
	HourBaseline *float64 `json:"hourBaseline,omitempty"`
}

type HostInsight struct {
	HostID    string    `json:"hostId"`
	Disk      *Forecast `json:"disk,omitempty"`
	Anomalies []Anomaly `json:"anomalies"`
	CheckedAt time.Time `json:"checkedAt"`
}

// DiskForecast fits a straight line to the disk usage (least squares) of
// the given points, oldest first. It needs a day of samples. The growth used
// is the smaller of the whole window's and its second half's: one burst of
// writes (a batch of images pulled) raises the whole window's line, but
// when the disk has not kept growing since, it is not filling up.
func DiskForecast(points []monitoring.HistoryPoint) (Forecast, bool) {
	usable := []monitoring.HistoryPoint{}
	for _, point := range points {
		if point.DiskUsage.Average > 0 {
			usable = append(usable, point)
		}
	}
	if len(usable) < 12 {
		return Forecast{}, false
	}
	start, end := usable[0].CapturedAt, usable[len(usable)-1].CapturedAt
	span := end.Sub(start).Hours() / 24
	if span < 1 {
		return Forecast{}, false
	}
	slope, ok := diskSlope(usable)
	if !ok {
		return Forecast{}, false
	}
	if recent, ok := diskSlope(usable[len(usable)/2:]); ok && recent < slope {
		slope = recent
	}
	current := usable[len(usable)-1].DiskUsage.Average
	forecast := Forecast{Usage: round(current), PerDay: round(slope), BasedOnDays: round(span)}
	// Under 0.05 points a day is noise (a disk that fills in five years).
	if slope >= 0.05 && current < 100 {
		forecast.DaysLeft = round((100 - current) / slope)
	}
	return forecast, true
}

// diskSlope is the least-squares growth of disk usage in points a day.
func diskSlope(points []monitoring.HistoryPoint) (float64, bool) {
	if len(points) < 6 {
		return 0, false
	}
	start := points[0].CapturedAt
	var sumX, sumY, sumXY, sumXX float64
	for _, point := range points {
		x := point.CapturedAt.Sub(start).Hours() / 24
		y := point.DiskUsage.Average
		sumX, sumY, sumXY, sumXX = sumX+x, sumY+y, sumXY+x*y, sumXX+x*x
	}
	count := float64(len(points))
	denominator := count*sumXX - sumX*sumX
	if denominator == 0 {
		return 0, false
	}
	return (count*sumXY - sumX*sumY) / denominator, true
}

// Anomalies compares the newest point with the ones before it (hourly
// averages over days). A metric is anomalous when it is above the mean by
// three standard deviations, half again the mean, and a floor that keeps an
// idle host's jump from 2 % to 9 % quiet.
//
// When the week holds at least three samples from the same hour of the day
// as the newest, the value must also stand out against that hour's own
// normal: a nightly backup's CPU at 2 a.m. is not news.
func Anomalies(points []monitoring.HistoryPoint, cores float64) []Anomaly {
	out := []Anomaly{}
	if len(points) < 48 {
		return out
	}
	latest, history := points[len(points)-1], points[:len(points)-1]
	sameHour := []monitoring.HistoryPoint{}
	if !latest.CapturedAt.IsZero() {
		hour := latest.CapturedAt.Local().Hour()
		for _, point := range history {
			if !point.CapturedAt.IsZero() && point.CapturedAt.Local().Hour() == hour {
				sameHour = append(sameHour, point)
			}
		}
	}
	type check struct {
		name  string
		value func(monitoring.HistoryPoint) float64
		floor float64
	}
	checks := []check{
		{"cpu", func(point monitoring.HistoryPoint) float64 { return point.CPU.Average }, 60},
		{"memory", func(point monitoring.HistoryPoint) float64 { return point.Memory.Average }, 80},
	}
	// Load only means something against the core count; until a sample has
	// reported it, load is left out rather than judged as a one-core host.
	if cores > 0 {
		checks = append(checks, check{"load", func(point monitoring.HistoryPoint) float64 { return point.Load.Average }, cores * 1.5})
	}
	for _, check := range checks {
		values := []float64{}
		for _, point := range history {
			values = append(values, check.value(point))
		}
		mean, spread := meanAndSpread(values)
		value := check.value(latest)
		if value < check.floor || value <= mean+3*math.Max(spread, 1) || value <= mean*1.5 {
			continue
		}
		anomaly := Anomaly{Metric: check.name, Value: round(value), Baseline: round(mean), Spread: round(spread)}
		if len(sameHour) >= 3 {
			hourly := []float64{}
			for _, point := range sameHour {
				hourly = append(hourly, check.value(point))
			}
			hourMean, hourSpread := meanAndSpread(hourly)
			if value <= hourMean+3*math.Max(hourSpread, 1) || value <= hourMean*1.3 {
				continue
			}
			normal := round(hourMean)
			anomaly.HourBaseline = &normal
		}
		out = append(out, anomaly)
	}
	return out
}

func anomalyText(anomaly Anomaly) string {
	text := fmt.Sprintf("最近一小时 %.1f，过去 7 天平常约 %.1f（波动 ±%.1f）", anomaly.Value, anomaly.Baseline, anomaly.Spread)
	english := fmt.Sprintf("Last hour %.1f; normal over 7 days about %.1f (±%.1f)", anomaly.Value, anomaly.Baseline, anomaly.Spread)
	if anomaly.HourBaseline != nil {
		text += fmt.Sprintf("，每天这个时段平常约 %.1f", *anomaly.HourBaseline)
		english += fmt.Sprintf(", about %.1f at this hour of the day", *anomaly.HourBaseline)
	}
	return text + "。\n" + english + "."
}

func meanAndSpread(values []float64) (float64, float64) {
	if len(values) == 0 {
		return 0, 0
	}
	var sum float64
	for _, value := range values {
		sum += value
	}
	mean := sum / float64(len(values))
	var squares float64
	for _, value := range values {
		squares += (value - mean) * (value - mean)
	}
	return mean, math.Sqrt(squares / float64(len(values)))
}

func round(value float64) float64 { return math.Round(value*100) / 100 }

// Signal is what the analyzer reports; the web layer forwards it to the
// alert hub.
type Signal struct {
	Key, Level, Title, Text, HostID string
	Resolved                        bool
}

type Host struct {
	ID, Name string
	Cores    float64
}

// Analyzer checks every host every Interval (30 minutes by default).
type Analyzer struct {
	History  func(ctx context.Context, hostID string, window monitoring.HistoryRange, now time.Time) ([]monitoring.HistoryPoint, error)
	Hosts    func(ctx context.Context) []Host
	Fire     func(ctx context.Context, signal Signal)
	// OpenKeys lists the analyzer's alerts still open from an earlier run,
	// so the first check after a restart can resolve the ones that ended.
	OpenKeys func(ctx context.Context) []string
	Interval time.Duration
	Now      func() time.Time

	mu      sync.Mutex
	results map[string]HostInsight
	firing  map[string]bool
	// capacity is the last 30-day review (see Capacity).
	capacity   []Capacity
	capacityAt time.Time
}

func (a *Analyzer) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

var (
	diskWindow     = monitoring.HistoryRange{Name: "3d", Duration: 72 * time.Hour, Bucket: time.Hour}
	baselineWindow = monitoring.HistoryRange{Name: "7d-hourly", Duration: 7 * 24 * time.Hour, Bucket: time.Hour}
)

// Check analyses every host once.
func (a *Analyzer) Check(ctx context.Context) {
	if a.History == nil || a.Hosts == nil {
		return
	}
	now := a.now()
	results := map[string]HostInsight{}
	firing := map[string]bool{}
	for _, host := range a.Hosts(ctx) {
		insight := HostInsight{HostID: host.ID, Anomalies: []Anomaly{}, CheckedAt: now}
		if points, err := a.History(ctx, host.ID, diskWindow, now); err == nil {
			if forecast, ok := DiskForecast(points); ok {
				insight.Disk = &forecast
				if forecast.DaysLeft > 0 && forecast.DaysLeft <= 7 {
					level := "warning"
					if forecast.DaysLeft <= 2 {
						level = "critical"
					}
					firing[host.ID+":disk-forecast"] = true
					a.fire(ctx, Signal{Key: host.ID + ":disk-forecast", Level: level, HostID: host.ID,
						Title: fmt.Sprintf("%s 磁盘预计 %.1f 天后写满 Disk full in about %.1f days", host.Name, forecast.DaysLeft, forecast.DaysLeft),
						Text:  fmt.Sprintf("当前使用 %.1f%%，最近 %.1f 天平均每天增长 %.2f 个百分点。\n常见可清理的空间：Docker 未使用的镜像和构建缓存（docker system df 查看）、旧日志（journalctl --vacuum-size）、软件包缓存。\nUsage %.1f%%, growing %.2f points a day over the last %.1f days.\nOften reclaimable: unused Docker images and build cache (see docker system df), old logs (journalctl --vacuum-size), package caches.", forecast.Usage, forecast.BasedOnDays, forecast.PerDay, forecast.Usage, forecast.PerDay, forecast.BasedOnDays)})
				}
			}
		}
		if points, err := a.History(ctx, host.ID, baselineWindow, now); err == nil {
			insight.Anomalies = Anomalies(points, host.Cores)
			for _, anomaly := range insight.Anomalies {
				key := host.ID + ":anomaly-" + anomaly.Metric
				firing[key] = true
				a.fire(ctx, Signal{Key: key, Level: "warning", HostID: host.ID,
					Title: fmt.Sprintf("%s %s 明显高于平常 %s far above normal", host.Name, metricName(anomaly.Metric), anomaly.Metric),
					Text:  anomalyText(anomaly)})
			}
		}
		results[host.ID] = insight
	}
	a.mu.Lock()
	previous, first := a.firing, a.firing == nil
	a.results, a.firing = results, firing
	a.mu.Unlock()
	if first && a.OpenKeys != nil {
		previous = map[string]bool{}
		for _, key := range a.OpenKeys(ctx) {
			previous[key] = true
		}
	}
	for key := range previous {
		if !firing[key] {
			hostID := key[:len(key)-len(suffixAfterColon(key))-1]
			a.fire(ctx, Signal{Key: key, Level: "info", HostID: hostID, Resolved: true, Title: "已恢复正常 Back to normal", Text: key})
		}
	}
}

func suffixAfterColon(key string) string {
	for index := len(key) - 1; index >= 0; index-- {
		if key[index] == ':' {
			return key[index+1:]
		}
	}
	return key
}

func metricName(metric string) string {
	switch metric {
	case "cpu":
		return "CPU"
	case "memory":
		return "内存"
	default:
		return "负载"
	}
}

func (a *Analyzer) fire(ctx context.Context, signal Signal) {
	if a.Fire != nil {
		a.Fire(ctx, signal)
	}
}

// Results is the last analysis, for the given hosts.
func (a *Analyzer) Results(hostIDs map[string]bool) []HostInsight {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []HostInsight{}
	for id, insight := range a.results {
		if hostIDs == nil || hostIDs[id] {
			out = append(out, insight)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	return out
}

// Start checks after a short delay, then every Interval.
func (a *Analyzer) Start(ctx context.Context) {
	interval := a.Interval
	if interval <= 0 {
		interval = 30 * time.Minute
	}
	go func() {
		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				check, cancel := context.WithTimeout(ctx, 5*time.Minute)
				a.Check(check)
				cancel()
				timer.Reset(interval)
			}
		}
	}()
}
