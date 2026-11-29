package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The dashboards are a closed catalog: the browser names a panel and a host and
// can never send PromQL. {{H}} becomes the host selector, $r the rate window.

type PanelQuery struct {
	Expr     string `json:"-"`
	Legend   string `json:"-"`
	LegendZh string `json:"-"`
	// Negate draws the series below the axis, as sent traffic is.
	Negate bool `json:"-"`
}

type Panel struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	TitleZh string  `json:"titleZh"`
	Help    string  `json:"help,omitempty"`
	HelpZh  string  `json:"helpZh,omitempty"`
	Kind    string  `json:"kind"` // "stat" or "graph"
	Unit    string  `json:"unit"` // percent, bytes, bytesPerSecond, perSecond, count, ms
	Stack   bool    `json:"stack,omitempty"`
	Max     float64 `json:"max,omitempty"`
	Warn    float64 `json:"warn,omitempty"`
	Crit    float64 `json:"crit,omitempty"`
	// Detail panels read node_* series, which only Linux Agents publish.
	Detail  bool         `json:"detail,omitempty"`
	Queries []PanelQuery `json:"-"`
}

type PanelSection struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	TitleZh string  `json:"titleZh"`
	Panels  []Panel `json:"panels"`
}

const realInterface = `device!~"lo|docker.*|veth.*|br-.*|virbr.*|spv.*|cni.*|flannel.*|cali.*|kube-.*|tunl.*|dummy.*|nodelocaldns.*"`

func q(expr, legend, zh string) PanelQuery {
	return PanelQuery{Expr: expr, Legend: legend, LegendZh: zh}
}
func qNeg(expr, legend, zh string) PanelQuery {
	return PanelQuery{Expr: expr, Legend: legend, LegendZh: zh, Negate: true}
}

var panelSections = []PanelSection{
	{ID: "overview", Title: "Overview", TitleZh: "概览", Panels: []Panel{
		{ID: "stat_cpu", Title: "CPU busy", TitleZh: "CPU 使用率", Kind: "stat", Unit: "percent", Max: 100, Warn: 75, Crit: 90, Queries: []PanelQuery{q(`server_panel_host_cpu_usage_percent{{H}}`, "CPU", "CPU")}},
		{ID: "stat_memory", Title: "Memory used", TitleZh: "内存使用率", Kind: "stat", Unit: "percent", Max: 100, Warn: 80, Crit: 92, Queries: []PanelQuery{q(`server_panel_host_memory_usage_percent{{H}}`, "Memory", "内存")}},
		{ID: "stat_disk", Title: "Fullest disk", TitleZh: "最满磁盘", Kind: "stat", Unit: "percent", Max: 100, Warn: 80, Crit: 90, Queries: []PanelQuery{q(`server_panel_host_disk_usage_percent{{H}}`, "Disk", "磁盘")}},
		{ID: "stat_swap", Title: "Swap used", TitleZh: "Swap 使用率", Kind: "stat", Unit: "percent", Max: 100, Warn: 50, Crit: 80, Detail: true, Queries: []PanelQuery{q(`100 * (1 - node_memory_SwapFree_bytes{{H}} / (node_memory_SwapTotal_bytes{{H}} > 0))`, "Swap", "Swap")}},
		{ID: "stat_load", Title: "Load (5m)", TitleZh: "负载（5 分钟）", Kind: "stat", Unit: "count", Queries: []PanelQuery{q(`server_panel_host_load5{{H}}`, "Load", "负载")}},
		{ID: "stat_rx", Title: "Network in", TitleZh: "网络接收", Kind: "stat", Unit: "bytesPerSecond", Queries: []PanelQuery{q(`sum(rate(server_panel_host_network_receive_bytes_total{{H},`+realInterface+`}[$r]))`, "In", "接收")}},
		{ID: "stat_tx", Title: "Network out", TitleZh: "网络发送", Kind: "stat", Unit: "bytesPerSecond", Queries: []PanelQuery{q(`sum(rate(server_panel_host_network_transmit_bytes_total{{H},`+realInterface+`}[$r]))`, "Out", "发送")}},
	}},
	{ID: "cpu", Title: "CPU and load", TitleZh: "CPU 与负载", Panels: []Panel{
		{ID: "cpu_usage", Title: "CPU usage", TitleZh: "CPU 使用率", Kind: "graph", Unit: "percent", Max: 100, Queries: []PanelQuery{q(`server_panel_host_cpu_usage_percent{{H}}`, "Busy", "使用率")}},
		{ID: "cpu_modes", Title: "CPU by mode", TitleZh: "CPU 时间分布", Kind: "graph", Unit: "percent", Stack: true, Max: 100, Detail: true, Help: "Where CPU time goes. High iowait points at slow disks, steal at a crowded VM host.", HelpZh: "CPU 时间花在哪里。iowait 高说明磁盘慢，steal 高说明宿主机资源被抢。", Queries: []PanelQuery{q(`100 * sum by (mode) (rate(node_cpu_seconds_total{{H},mode!="idle"}[$r])) / scalar(sum(rate(node_cpu_seconds_total{{H}}[$r])))`, "{mode}", "{mode}")}},
		{ID: "load", Title: "Load average", TitleZh: "系统负载", Kind: "graph", Unit: "count", Queries: []PanelQuery{q(`server_panel_host_load1{{H}}`, "1m", "1 分钟"), q(`server_panel_host_load5{{H}}`, "5m", "5 分钟"), q(`server_panel_host_load15{{H}}`, "15m", "15 分钟")}},
		{ID: "procs", Title: "Processes", TitleZh: "进程状态", Kind: "graph", Unit: "count", Detail: true, Queries: []PanelQuery{q(`node_procs_running{{H}}`, "Running", "运行中"), q(`node_procs_blocked{{H}}`, "Blocked on I/O", "等待 IO")}},
		{ID: "context_switches", Title: "Context switches and interrupts", TitleZh: "上下文切换与中断", Kind: "graph", Unit: "perSecond", Detail: true, Queries: []PanelQuery{q(`rate(node_context_switches_total{{H}}[$r])`, "Context switches", "上下文切换"), q(`rate(node_intr_total{{H}}[$r])`, "Interrupts", "中断")}},
		{ID: "forks", Title: "Processes started", TitleZh: "新建进程", Kind: "graph", Unit: "perSecond", Detail: true, Queries: []PanelQuery{q(`rate(node_forks_total{{H}}[$r])`, "Forks", "新建进程")}},
	}},
	{ID: "memory", Title: "Memory", TitleZh: "内存", Panels: []Panel{
		{ID: "memory_usage", Title: "Memory used", TitleZh: "内存使用率", Kind: "graph", Unit: "percent", Max: 100, Queries: []PanelQuery{q(`server_panel_host_memory_usage_percent{{H}}`, "Used", "已用")}},
		{ID: "memory_detail", Title: "Memory breakdown", TitleZh: "内存构成", Kind: "graph", Unit: "bytes", Stack: true, Detail: true, Queries: []PanelQuery{
			q(`node_memory_MemTotal_bytes{{H}} - node_memory_MemFree_bytes{{H}} - node_memory_Cached_bytes{{H}} - node_memory_Buffers_bytes{{H}}`, "Applications", "应用"),
			q(`node_memory_Cached_bytes{{H}}`, "Cache", "缓存"), q(`node_memory_Buffers_bytes{{H}}`, "Buffers", "缓冲"), q(`node_memory_MemFree_bytes{{H}}`, "Free", "空闲")}},
		{ID: "swap", Title: "Swap", TitleZh: "Swap 用量", Kind: "graph", Unit: "bytes", Detail: true, Queries: []PanelQuery{q(`node_memory_SwapTotal_bytes{{H}} - node_memory_SwapFree_bytes{{H}}`, "Used", "已用"), q(`node_memory_SwapTotal_bytes{{H}}`, "Total", "总量")}},
	}},
	{ID: "disk", Title: "Disk", TitleZh: "磁盘", Panels: []Panel{
		{ID: "fs_usage", Title: "Filesystem used", TitleZh: "文件系统使用率", Kind: "graph", Unit: "percent", Max: 100, Detail: true, Queries: []PanelQuery{q(`100 * (1 - node_filesystem_avail_bytes{{H}} / (node_filesystem_size_bytes{{H}} > 0))`, "{mountpoint}", "{mountpoint}")}},
		{ID: "fs_inodes", Title: "Inodes used", TitleZh: "Inode 使用率", Kind: "graph", Unit: "percent", Max: 100, Detail: true, Help: "A disk can refuse new files with space left when its inodes run out.", HelpZh: "Inode 用完后，即使磁盘还有空间也无法新建文件。", Queries: []PanelQuery{q(`100 * (1 - node_filesystem_files_free{{H}} / (node_filesystem_files{{H}} > 0))`, "{mountpoint}", "{mountpoint}")}},
		{ID: "disk_throughput", Title: "Disk throughput", TitleZh: "磁盘读写速率", Kind: "graph", Unit: "bytesPerSecond", Detail: true, Queries: []PanelQuery{q(`rate(node_disk_read_bytes_total{{H}}[$r])`, "{device} read", "{device} 读"), qNeg(`rate(node_disk_written_bytes_total{{H}}[$r])`, "{device} write", "{device} 写")}},
		{ID: "disk_iops", Title: "Disk IOPS", TitleZh: "磁盘 IOPS", Kind: "graph", Unit: "perSecond", Detail: true, Queries: []PanelQuery{q(`rate(node_disk_reads_completed_total{{H}}[$r])`, "{device} read", "{device} 读"), qNeg(`rate(node_disk_writes_completed_total{{H}}[$r])`, "{device} write", "{device} 写")}},
		{ID: "disk_util", Title: "Disk busy", TitleZh: "磁盘繁忙度", Kind: "graph", Unit: "percent", Max: 100, Detail: true, Help: "Share of time the disk had I/O in progress. Near 100% the disk is the bottleneck.", HelpZh: "磁盘处理 IO 的时间占比，接近 100% 说明磁盘是瓶颈。", Queries: []PanelQuery{q(`100 * rate(node_disk_io_time_seconds_total{{H}}[$r])`, "{device}", "{device}")}},
		{ID: "disk_latency", Title: "Disk latency", TitleZh: "磁盘延迟", Kind: "graph", Unit: "ms", Detail: true, Queries: []PanelQuery{
			q(`1000 * rate(node_disk_read_time_seconds_total{{H}}[$r]) / (rate(node_disk_reads_completed_total{{H}}[$r]) > 0)`, "{device} read", "{device} 读"),
			q(`1000 * rate(node_disk_write_time_seconds_total{{H}}[$r]) / (rate(node_disk_writes_completed_total{{H}}[$r]) > 0)`, "{device} write", "{device} 写")}},
	}},
	{ID: "network", Title: "Network", TitleZh: "网络", Panels: []Panel{
		{ID: "net_traffic", Title: "Network traffic", TitleZh: "网络流量", Kind: "graph", Unit: "bytesPerSecond", Queries: []PanelQuery{q(`rate(server_panel_host_network_receive_bytes_total{{H},`+realInterface+`}[$r])`, "{device} in", "{device} 接收"), qNeg(`rate(server_panel_host_network_transmit_bytes_total{{H},`+realInterface+`}[$r])`, "{device} out", "{device} 发送")}},
		{ID: "net_packets", Title: "Packets", TitleZh: "网络包速率", Kind: "graph", Unit: "perSecond", Detail: true, Queries: []PanelQuery{q(`rate(node_network_receive_packets_total{{H},`+realInterface+`}[$r])`, "{device} in", "{device} 接收"), qNeg(`rate(node_network_transmit_packets_total{{H},`+realInterface+`}[$r])`, "{device} out", "{device} 发送")}},
		{ID: "net_errors", Title: "Errors and drops", TitleZh: "错误与丢包", Kind: "graph", Unit: "perSecond", Detail: true, Queries: []PanelQuery{
			q(`rate(node_network_receive_errs_total{{H},`+realInterface+`}[$r])`, "{device} in errors", "{device} 接收错误"), q(`rate(node_network_transmit_errs_total{{H},`+realInterface+`}[$r])`, "{device} out errors", "{device} 发送错误"),
			q(`rate(node_network_receive_drop_total{{H},`+realInterface+`}[$r])`, "{device} in drops", "{device} 接收丢包"), q(`rate(node_network_transmit_drop_total{{H},`+realInterface+`}[$r])`, "{device} out drops", "{device} 发送丢包")}},
		{ID: "tcp", Title: "TCP connections", TitleZh: "TCP 连接", Kind: "graph", Unit: "count", Detail: true, Queries: []PanelQuery{q(`node_netstat_Tcp_CurrEstab{{H}}`, "Established", "已建立"), q(`node_sockstat_TCP_tw{{H}}`, "TIME_WAIT", "TIME_WAIT"), q(`node_sockstat_TCP_inuse{{H}}`, "In use", "使用中")}},
		{ID: "tcp_retrans", Title: "TCP retransmits", TitleZh: "TCP 重传率", Kind: "graph", Unit: "percent", Detail: true, Help: "Share of sent segments sent again. Above a few percent the network is losing packets.", HelpZh: "重发的报文占比，超过几个百分点说明网络在丢包。", Queries: []PanelQuery{q(`100 * rate(node_netstat_Tcp_RetransSegs{{H}}[$r]) / (rate(node_netstat_Tcp_OutSegs{{H}}[$r]) > 0)`, "Retransmitted", "重传")}},
	}},
	// The board shows this section only for hosts that report a GPU.
	{ID: "gpu", Title: "GPU", TitleZh: "GPU", Panels: []Panel{
		{ID: "gpu_usage", Title: "GPU usage", TitleZh: "GPU 使用率", Kind: "graph", Unit: "percent", Max: 100, Queries: []PanelQuery{q(`server_panel_gpu_usage_percent{{H}}`, "{device}", "{device}")}},
		{ID: "gpu_memory", Title: "GPU memory used", TitleZh: "显存使用率", Kind: "graph", Unit: "percent", Max: 100, Queries: []PanelQuery{q(`100 * server_panel_gpu_memory_used_bytes{{H}} / (server_panel_gpu_memory_total_bytes{{H}} > 0)`, "{device}", "{device}")}},
		{ID: "gpu_temperature", Title: "GPU temperature (°C)", TitleZh: "GPU 温度（°C）", Kind: "graph", Unit: "count", Queries: []PanelQuery{q(`server_panel_gpu_temperature_celsius{{H}}`, "{device}", "{device}")}},
		{ID: "gpu_power", Title: "GPU power (W)", TitleZh: "GPU 功耗（W）", Kind: "graph", Unit: "count", Queries: []PanelQuery{q(`server_panel_gpu_power_watts{{H}}`, "{device}", "{device}")}},
	}},
	{ID: "system", Title: "System limits", TitleZh: "系统上限", Panels: []Panel{
		{ID: "file_descriptors", Title: "Open files", TitleZh: "已打开文件", Kind: "graph", Unit: "percent", Max: 100, Detail: true, Queries: []PanelQuery{q(`100 * node_filefd_allocated{{H}} / (node_filefd_maximum{{H}} > 0)`, "Of the limit", "占上限")}},
		{ID: "conntrack", Title: "Connection tracking", TitleZh: "连接跟踪表", Kind: "graph", Unit: "percent", Max: 100, Detail: true, Help: "When this table fills up the kernel drops new connections.", HelpZh: "这张表满了之后，内核会丢弃新连接。", Queries: []PanelQuery{q(`100 * node_nf_conntrack_entries{{H}} / (node_nf_conntrack_entries_limit{{H}} > 0)`, "Of the limit", "占上限")}},
	}},
}

// PanelSections lists the dashboards' sections and panels.
func PanelSections() []PanelSection { return panelSections }

func findPanel(id string) (Panel, bool) {
	for _, section := range panelSections {
		for _, panel := range section.Panels {
			if panel.ID == id {
				return panel, true
			}
		}
	}
	return Panel{}, false
}

var cpuModeNames = map[string]string{"user": "用户", "system": "系统", "iowait": "IO 等待", "nice": "低优先级", "irq": "硬中断", "softirq": "软中断", "steal": "被抢占"}

type PanelSeries struct {
	Name   string       `json:"name"`
	NameZh string       `json:"nameZh"`
	Negate bool         `json:"negate,omitempty"`
	Points [][2]float64 `json:"points"`
}

type PanelData struct {
	Panel  string        `json:"panel"`
	From   int64         `json:"from"`
	To     int64         `json:"to"`
	Step   int64         `json:"step"`
	Series []PanelSeries `json:"series"`
}

const (
	panelMaxWindow = 31 * 24 * time.Hour
	panelMinWindow = time.Minute
	panelMaxPoints = 300
	panelMaxSeries = 64
)

// panelStep picks the resolution for a window: about 240 points, and never
// finer than the 15 seconds Prometheus scrapes at.
func panelStep(window time.Duration) int64 {
	step := int64(window.Seconds()) / 240
	for _, nice := range []int64{15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600} {
		if step <= nice {
			return nice
		}
	}
	return 43200
}

// fillHost puts a label selector into a query: {{H}} stands for a selector with
// only the host, {{H},x="y"} for one with more labels after it.
func fillHost(expr, selector string) string {
	return strings.NewReplacer("{{H},", "{"+selector+",", "{{H}}", "{"+selector+"}").Replace(expr)
}

// panelExpr fills in a query for one host. The rate window covers at least two
// scrapes and always overlaps the next step, so a long range has no gaps.
func panelExpr(expr, hostID string, step int64) string {
	window := step * 2
	if window < 60 {
		window = 60
	}
	return strings.ReplaceAll(fillHost(expr, `host_id="`+hostID+`"`), "$r", strconv.FormatInt(window, 10)+"s")
}

// QueryPanel reads one panel of one host. hostID must already be authorized.
func (c *PrometheusClient) QueryPanel(ctx context.Context, panelID, hostID string, from, to time.Time) (PanelData, error) {
	panel, ok := findPanel(panelID)
	if !ok {
		return PanelData{}, errors.New("unknown monitoring panel")
	}
	if c == nil {
		return PanelData{}, ErrPrometheusUnavailable
	}
	if hostID = strings.TrimSpace(hostID); hostID == "" || strings.ContainsAny(hostID, "\"\\\x00\r\n") {
		return PanelData{}, errors.New("host ID contains invalid label characters")
	}
	window := to.Sub(from)
	if window < panelMinWindow || window > panelMaxWindow {
		return PanelData{}, errors.New("unsupported monitoring window")
	}
	step := panelStep(window)
	data := PanelData{Panel: panel.ID, From: from.Unix(), To: to.Unix(), Step: step, Series: []PanelSeries{}}
	for _, query := range panel.Queries {
		values := url.Values{"query": []string{panelExpr(query.Expr, hostID, step)}, "start": []string{strconv.FormatInt(from.Unix(), 10)}, "end": []string{strconv.FormatInt(to.Unix(), 10)}, "step": []string{strconv.FormatInt(step, 10)}}
		payload, err := c.get(ctx, "/api/v1/query_range", values)
		if err != nil {
			return PanelData{}, err
		}
		series, err := parsePanelMatrix(payload)
		if err != nil {
			return PanelData{}, err
		}
		for _, item := range series {
			if len(data.Series) >= panelMaxSeries {
				break
			}
			data.Series = append(data.Series, PanelSeries{Name: fillLegend(query.Legend, item.labels, false), NameZh: fillLegend(query.LegendZh, item.labels, true), Negate: query.Negate, Points: item.points})
		}
	}
	data.Series = mergeSameName(data.Series)
	return data, nil
}

// mergeSameName joins series that differ only in labels no legend shows, such
// as a host renamed partway through the window. At a shared time the later wins.
func mergeSameName(series []PanelSeries) []PanelSeries {
	at := map[string]int{}
	out := series[:0:0]
	for _, item := range series {
		if index, seen := at[item.Name]; seen {
			merged := map[float64]float64{}
			for _, point := range append(out[index].Points, item.Points...) {
				merged[point[0]] = point[1]
			}
			points := make([][2]float64, 0, len(merged))
			for time, value := range merged {
				points = append(points, [2]float64{time, value})
			}
			sort.Slice(points, func(i, j int) bool { return points[i][0] < points[j][0] })
			out[index].Points = points
			continue
		}
		at[item.Name] = len(out)
		out = append(out, item)
	}
	return out
}

type labeledSeries struct {
	labels map[string]string
	points [][2]float64
}

func parsePanelMatrix(raw []byte) ([]labeledSeries, error) {
	var data struct {
		Result []struct {
			Metric map[string]string   `json:"metric"`
			Values [][]json.RawMessage `json:"values"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("decode Prometheus result: %w", err)
	}
	out := make([]labeledSeries, 0, len(data.Result))
	for _, result := range data.Result {
		points := make([][2]float64, 0, len(result.Values))
		for _, pair := range result.Values {
			point, err := decodePoint(pair)
			if err != nil {
				continue
			}
			points = append(points, [2]float64{float64(point.Timestamp), point.Value})
		}
		if len(points) > panelMaxPoints {
			points = points[len(points)-panelMaxPoints:]
		}
		out = append(out, labeledSeries{labels: result.Metric, points: points})
	}
	sort.SliceStable(out, func(i, j int) bool { return seriesSortKey(out[i].labels) < seriesSortKey(out[j].labels) })
	return out, nil
}

func seriesSortKey(labels map[string]string) string {
	return labels["mode"] + labels["device"] + labels["mountpoint"]
}

var legendField = regexp.MustCompile(`\{(\w+)\}`)

func fillLegend(template string, labels map[string]string, chinese bool) string {
	return legendField.ReplaceAllStringFunc(template, func(field string) string {
		name := field[1 : len(field)-1]
		value := labels[name]
		if chinese && name == "mode" {
			if zh, ok := cpuModeNames[value]; ok {
				return zh
			}
		}
		return value
	})
}

// PanelBaseline is how a series usually behaves: its mean and standard
// deviation over the week before a window. Values more than baselineSigmas
// deviations away are marked as unusual on the chart.
type PanelBaseline struct {
	Name   string  `json:"name"`
	NameZh string  `json:"nameZh"`
	Mean   float64 `json:"mean"`
	Stddev float64 `json:"stddev"`
}

const (
	baselineWeek       = "7d"
	baselineResolution = "5m"
	// A panel with many series (per disk, per core mode) has no single normal.
	baselineMaxSeries = 6
)

// QueryPanelBaselines reads the week before at for each series of a panel.
// Panels with more series than a chart can mark sensibly return none.
func (c *PrometheusClient) QueryPanelBaselines(ctx context.Context, panelID, hostID string, at time.Time) ([]PanelBaseline, error) {
	panel, ok := findPanel(panelID)
	if !ok {
		return nil, errors.New("unknown monitoring panel")
	}
	if c == nil {
		return nil, ErrPrometheusUnavailable
	}
	if hostID = strings.TrimSpace(hostID); hostID == "" || strings.ContainsAny(hostID, "\"\\\x00\r\n") {
		return nil, errors.New("host ID contains invalid label characters")
	}
	out := []PanelBaseline{}
	for _, query := range panel.Queries {
		inner := panelExpr(query.Expr, hostID, 300)
		stats := map[string]*PanelBaseline{}
		order := []string{}
		for _, function := range []string{"avg_over_time", "stddev_over_time"} {
			expr := function + "((" + inner + ")[" + baselineWeek + ":" + baselineResolution + "])"
			payload, err := c.get(ctx, "/api/v1/query", url.Values{"query": []string{expr}, "time": []string{strconv.FormatInt(at.Unix(), 10)}})
			if err != nil {
				return nil, err
			}
			series, err := parsePanelVector(payload)
			if err != nil {
				return nil, err
			}
			for _, item := range series {
				name := fillLegend(query.Legend, item.labels, false)
				entry := stats[name]
				if entry == nil {
					entry = &PanelBaseline{Name: name, NameZh: fillLegend(query.LegendZh, item.labels, true)}
					stats[name] = entry
					order = append(order, name)
				}
				// Values are as stored; a chart that draws a series below the
				// axis turns its baseline over with it.
				if function == "avg_over_time" {
					entry.Mean = item.value
				} else {
					entry.Stddev = math.Abs(item.value)
				}
			}
		}
		for _, name := range order {
			out = append(out, *stats[name])
		}
		if len(out) > baselineMaxSeries {
			return []PanelBaseline{}, nil
		}
	}
	return out, nil
}

type labeledValue struct {
	labels map[string]string
	value  float64
}

func parsePanelVector(raw []byte) ([]labeledValue, error) {
	var data struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Value  []json.RawMessage `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("decode Prometheus result: %w", err)
	}
	out := make([]labeledValue, 0, len(data.Result))
	for _, result := range data.Result {
		point, err := decodePoint(result.Value)
		if err != nil {
			continue
		}
		out = append(out, labeledValue{labels: result.Metric, value: point.Value})
	}
	return out, nil
}

// CompareSeries is one host's line in a comparison of hosts on one panel.
type CompareSeries struct {
	HostID string `json:"hostId"`
	PanelSeries
}

// ComparePanelLimit is how many hosts one comparison draws.
const ComparePanelLimit = 8

// QueryCompare reads one panel for several hosts, for drawing on one chart.
// Every host must already be authorized. A panel with several series per host
// keeps them apart by name.
func (c *PrometheusClient) QueryCompare(ctx context.Context, panelID string, hostIDs []string, from, to time.Time) (PanelData, []CompareSeries, error) {
	if len(hostIDs) == 0 || len(hostIDs) > ComparePanelLimit {
		return PanelData{}, nil, fmt.Errorf("compare 1 to %d hosts", ComparePanelLimit)
	}
	var shape PanelData
	out := []CompareSeries{}
	for _, hostID := range hostIDs {
		data, err := c.QueryPanel(ctx, panelID, hostID, from, to)
		if err != nil {
			return PanelData{}, nil, err
		}
		shape = data
		for _, series := range data.Series {
			if len(out) >= panelMaxSeries {
				break
			}
			out = append(out, CompareSeries{HostID: hostID, PanelSeries: series})
		}
	}
	shape.Series = nil
	return shape, out, nil
}
