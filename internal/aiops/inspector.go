// Package aiops contains deterministic, read-only operations analysis seams.
// The package deliberately does not execute commands or call an AI provider;
// it produces bounded evidence that can be rendered or sent through the
// existing provider service after authorization and redaction.
package aiops

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Snapshot struct {
	CPUUsage        float64   `json:"cpuUsage"`
	MemoryUsage     float64   `json:"memoryUsage"`
	DiskUsage       float64   `json:"diskUsage"`
	NetworkErrors   int       `json:"networkErrors"`
	FailedServices  int       `json:"failedServices"`
	ProcessCount    int       `json:"processCount"`
	DockerInstalled bool      `json:"dockerInstalled"`
	DockerHealthy   bool      `json:"dockerHealthy"`
	WebsiteHealthy  bool      `json:"websiteHealthy"`
	DatabaseHealthy bool      `json:"databaseHealthy"`
	BackupAgeHours  float64   `json:"backupAgeHours"`
	WarningLogCount int       `json:"warningLogCount"`
	FailedTaskCount int       `json:"failedTaskCount"`
	CapturedAt      time.Time `json:"capturedAt"`
}

type Finding struct {
	Component string `json:"component"`
	Severity  string `json:"severity"`
	Metric    string `json:"metric"`
	Value     string `json:"value"`
	Reason    string `json:"reason"`
	Action    string `json:"action"`
}

type Report struct {
	Score           int       `json:"score"`
	Status          string    `json:"status"`
	Findings        []Finding `json:"findings"`
	Reasons         []string  `json:"reasons"`
	Recommendations []string  `json:"recommendations"`
	ReadOnly        bool      `json:"readOnly"`
	GeneratedAt     time.Time `json:"generatedAt"`
}

func Inspect(snapshot Snapshot) Report {
	score := 100
	findings := make([]Finding, 0, 10)
	add := func(component, severity, metric, value, reason, action string, penalty int) {
		findings = append(findings, Finding{Component: component, Severity: severity, Metric: metric, Value: value, Reason: reason, Action: action})
		score -= penalty
	}
	if snapshot.CPUUsage >= 90 {
		add("monitoring", "high", "cpu", percent(snapshot.CPUUsage), "CPU 使用率持续过高", "检查高占用进程和近期部署", 20)
	} else if snapshot.CPUUsage >= 75 {
		add("monitoring", "medium", "cpu", percent(snapshot.CPUUsage), "CPU 使用率偏高", "观察趋势并检查进程", 8)
	}
	if snapshot.MemoryUsage >= 90 {
		add("monitoring", "high", "memory", percent(snapshot.MemoryUsage), "内存压力过高", "检查进程内存和可用交换空间", 20)
	} else if snapshot.MemoryUsage >= 80 {
		add("monitoring", "medium", "memory", percent(snapshot.MemoryUsage), "内存使用率偏高", "观察内存趋势", 8)
	}
	if snapshot.DiskUsage >= 90 {
		add("disk", "high", "disk", percent(snapshot.DiskUsage), "磁盘空间不足", "清理安全范围内的日志或扩容", 20)
	} else if snapshot.DiskUsage >= 80 {
		add("disk", "medium", "disk", percent(snapshot.DiskUsage), "磁盘使用率偏高", "检查增长最快的目录", 8)
	}
	if snapshot.FailedServices > 0 {
		add("services", "high", "failedServices", itoa(snapshot.FailedServices), "存在失败的系统服务", "查看服务状态和最近日志", 18)
	}
	if snapshot.NetworkErrors > 0 {
		add("network", "medium", "errors", itoa(snapshot.NetworkErrors), "网络接口报告错误或丢包", "检查接口和上游连通性", 10)
	}
	if snapshot.DockerInstalled && !snapshot.DockerHealthy {
		add("docker", "high", "health", "unhealthy", "Docker 已安装但当前不健康", "检查 Docker 服务和容器状态", 18)
	}
	if !snapshot.WebsiteHealthy {
		add("website", "medium", "health", "unhealthy", "网站健康检查未通过", "查看站点和反向代理状态", 10)
	}
	if !snapshot.DatabaseHealthy {
		add("database", "high", "health", "unhealthy", "数据库健康检查未通过", "检查连接和只读备份", 18)
	}
	if snapshot.BackupAgeHours > 24 {
		add("backup", "medium", "ageHours", itoa(int(snapshot.BackupAgeHours)), "最近备份超过 24 小时", "检查备份策略和存储可用性", 12)
	}
	if snapshot.WarningLogCount > 0 {
		add("logs", "low", "warnings", itoa(snapshot.WarningLogCount), "近期日志包含警告", "按时间线核对相关服务", 3)
	}
	if snapshot.FailedTaskCount > 0 {
		add("tasks", "medium", "failedTasks", itoa(snapshot.FailedTaskCount), "存在失败任务", "查看任务日志并确认是否可重试", 8)
	}
	if score < 0 {
		score = 0
	}
	sort.SliceStable(findings, func(i, j int) bool { return severityRank(findings[i].Severity) < severityRank(findings[j].Severity) })
	reasons, recommendations := make([]string, 0, len(findings)), make([]string, 0, len(findings))
	for _, finding := range findings {
		reasons = append(reasons, finding.Reason)
		recommendations = append(recommendations, finding.Action)
	}
	status := "healthy"
	if score < 70 {
		status = "critical"
	} else if score < 90 {
		status = "degraded"
	}
	return Report{Score: score, Status: status, Findings: findings, Reasons: reasons, Recommendations: recommendations, ReadOnly: true, GeneratedAt: snapshot.CapturedAt.UTC()}
}

type Observation struct {
	At        time.Time `json:"at"`
	Component string    `json:"component"`
	Severity  string    `json:"severity"`
	Message   string    `json:"message"`
}
type Incident struct {
	Timeline   []Observation `json:"timeline"`
	Components []string      `json:"components"`
	Summary    string        `json:"summary"`
	ReadOnly   bool          `json:"readOnly"`
}

func AnalyzeIncident(items []Observation) Incident {
	copyItems := append([]Observation(nil), items...)
	sort.SliceStable(copyItems, func(i, j int) bool { return copyItems[i].At.Before(copyItems[j].At) })
	seen := map[string]bool{}
	components := make([]string, 0, len(copyItems))
	for i := range copyItems {
		copyItems[i].Component = safe(copyItems[i].Component)
		copyItems[i].Severity = safe(copyItems[i].Severity)
		copyItems[i].Message = safe(copyItems[i].Message)
		if !seen[copyItems[i].Component] {
			seen[copyItems[i].Component] = true
			components = append(components, copyItems[i].Component)
		}
	}
	summary := "未发现足够的关联事件"
	if len(copyItems) > 0 {
		summary = "已按时间排序关联 " + itoa(len(copyItems)) + " 条只读运维证据"
	}
	return Incident{Timeline: copyItems, Components: components, Summary: summary, ReadOnly: true}
}

var ErrSensitive = errors.New("sensitive value is not allowed in AI context")
var ErrUnavailable = errors.New("operations evidence is unavailable")

var sensitiveMarkers = []string{"password", "token", "secret", "api_key", "api-key", "apikey", "credential", "private key", "private_key", "authorization", "env="}

func IsSensitive(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range sensitiveMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func Sanitize(value string) (string, error) {
	if IsSensitive(value) {
		return "", ErrSensitive
	}
	return strings.TrimSpace(value), nil
}

func percent(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmtFloat(value), "0"), ".") + "%"
}
func fmtFloat(value float64) string { return strconv.FormatFloat(value, 'f', 1, 64) }
func itoa(value int) string         { return strconv.Itoa(value) }
func safe(value string) string {
	if IsSensitive(value) {
		return "[REDACTED]"
	}
	return strings.TrimSpace(value)
}

func severityRank(value string) int {
	switch value {
	case "high":
		return 0
	case "medium":
		return 1
	default:
		return 2
	}
}
