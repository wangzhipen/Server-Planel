package monitoring

import (
	"math"
	"time"
)

// CapacityForecast projects when disk or memory utilization will cross a
// critical threshold (default 95%) using ordinary least-squares linear
// regression over recent history points.

type MetricForecast struct {
	Metric          string  `json:"metric"` // disk | memory
	CurrentPercent  float64 `json:"currentPercent"`
	SlopePerDay     float64 `json:"slopePerDay"`
	DaysUntilFull   float64 `json:"daysUntilFull"` // -1 when stable or decreasing
	Warning7Days    bool    `json:"warning7Days"`
	SampleCount     int     `json:"sampleCount"`
	SummaryZh       string  `json:"summaryZh"`
	SummaryEn       string  `json:"summaryEn"`
}

type CapacityForecastReport struct {
	HostID      string         `json:"hostId"`
	Threshold   float64        `json:"threshold"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Disk        MetricForecast `json:"disk"`
	Memory      MetricForecast `json:"memory"`
}

// ComputeMetricForecast fits a linear trend y = a + b*t (t in days) over
// timestamped percentage samples and estimates days until threshold (e.g. 95%).
func ComputeMetricForecast(metric string, points []HistoryPoint, pick func(HistoryPoint) float64, threshold float64) MetricForecast {
	if threshold <= 0 || threshold > 100 {
		threshold = 95
	}
	n := len(points)
	res := MetricForecast{
		Metric:        metric,
		DaysUntilFull: -1,
		SampleCount:   n,
	}
	if n == 0 {
		res.SummaryZh = "暂无足够历史采样数据，无法预测容量趋势。"
		res.SummaryEn = "Not enough historical samples to forecast capacity."
		return res
	}
	res.CurrentPercent = math.Round(pick(points[n-1])*10) / 10
	if n < 2 {
		res.SummaryZh = "历史样本不足 2 个点，暂维持当前水位观测。"
		res.SummaryEn = "Fewer than 2 samples; continuing to observe."
		return res
	}

	t0 := points[0].CapturedAt
	var sumX, sumY, sumXY, sumXX float64
	for _, pt := range points {
		x := pt.CapturedAt.Sub(t0).Hours() / 24.0
		y := pick(pt)
		sumX += x
		sumY += y
		sumXY += x * y
		sumXX += x * x
	}
	fn := float64(n)
	denom := fn*sumXX - sumX*sumX
	if math.Abs(denom) < 1e-9 {
		res.SummaryZh = "采样时间跨度过短，趋势平稳。"
		res.SummaryEn = "Time span too short; trend is flat."
		return res
	}
	slope := (fn*sumXY - sumX*sumY) / denom
	res.SlopePerDay = math.Round(slope*100) / 100
	if slope <= 0.05 {
		res.SummaryZh = "当前趋势平稳或呈下降，短期内无耗尽风险。"
		res.SummaryEn = "Usage is stable or decreasing; no near-term exhaustion risk."
		return res
	}
	remaining := threshold - res.CurrentPercent
	if remaining <= 0 {
		res.DaysUntilFull = 0
		res.Warning7Days = true
		res.SummaryZh = "当前使用率已超过警戒阈值，建议立即清理或扩容。"
		res.SummaryEn = "Current utilization already exceeds warning threshold; clean up or expand immediately."
		return res
	}
	days := remaining / slope
	res.DaysUntilFull = math.Round(days*10) / 10
	res.Warning7Days = days <= 7.0
	if res.Warning7Days {
		res.SummaryZh = "按当前增长斜率预计 7 天内将触达告警水位，建议提前扩容或清理。"
		res.SummaryEn = "Projected to reach threshold within 7 days at current growth rate."
	} else {
		res.SummaryZh = "存在缓慢增长趋势，建议持续观察。"
		res.SummaryEn = "Gradual upward trend detected; continue monitoring."
	}
	return res
}
