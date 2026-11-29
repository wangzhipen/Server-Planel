package monitoring

import (
	"strconv"
	"strings"
)

// GPUSample is one NVIDIA GPU, as nvidia-smi reports it. What a card does not
// report (a passively cooled one has no fan) is left out.
type GPUSample struct {
	Index       int      `json:"index"`
	Name        string   `json:"name"`
	Usage       *float64 `json:"usage,omitempty"` // percent
	MemoryUsed  int64    `json:"memoryUsedBytes"`
	MemoryTotal int64    `json:"memoryTotalBytes"`
	Temperature *float64 `json:"temperature,omitempty"` // Celsius
	Power       *float64 `json:"power,omitempty"`       // watts
	PowerLimit  *float64 `json:"powerLimit,omitempty"`
	Fan         *float64 `json:"fan,omitempty"` // percent
	Driver      string   `json:"driver,omitempty"`
}

const maxGPUs = 16

// GPUQuery is the nvidia-smi query ParseGPUs reads.
const GPUQuery = "--query-gpu=index,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,power.limit,fan.speed,driver_version"

// ParseGPUs reads nvidia-smi's CSV (no header, no units).
func ParseGPUs(output string) []GPUSample {
	gpus := []GPUSample{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimSpace(line), ",")
		if len(fields) != 10 {
			continue
		}
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}
		index, err := strconv.Atoi(fields[0])
		if err != nil || index < 0 || fields[1] == "" {
			continue
		}
		number := func(i int) *float64 {
			value, err := strconv.ParseFloat(fields[i], 64)
			if err != nil || value < 0 || value > 1e9 {
				return nil
			}
			return &value
		}
		mib := func(i int) int64 {
			if value := number(i); value != nil {
				return int64(*value * 1024 * 1024)
			}
			return 0
		}
		gpus = append(gpus, GPUSample{Index: index, Name: fields[1], Usage: number(2), MemoryUsed: mib(3), MemoryTotal: mib(4), Temperature: number(5), Power: number(6), PowerLimit: number(7), Fan: number(8), Driver: fields[9]})
		if len(gpus) == maxGPUs {
			break
		}
	}
	return gpus
}

func init() {
	for name, help := range map[string]string{
		"server_panel_gpu_usage_percent":       "GPU utilization percentage",
		"server_panel_gpu_memory_used_bytes":   "GPU memory in use",
		"server_panel_gpu_memory_total_bytes":  "GPU memory installed",
		"server_panel_gpu_temperature_celsius": "GPU temperature",
		"server_panel_gpu_power_watts":         "GPU power draw",
		"server_panel_gpu_fan_percent":         "GPU fan speed percentage",
	} {
		metricHelp[name] = struct {
			help string
			typ  string
		}{help, "gauge"}
	}
}

// recordGPUs publishes a sample's GPUs and drops the series of cards and
// readings it no longer lists.
func (r *MetricRegistry) recordGPUs(identity map[string]string, sample Sample) {
	written := map[string]bool{}
	for index, gpu := range sample.GPUs {
		if index >= maxGPUs || strings.TrimSpace(gpu.Name) == "" {
			break
		}
		labels := map[string]string{"host_id": identity["host_id"], "device": strconv.Itoa(gpu.Index) + " " + gpu.Name}
		set := func(name string, value *float64) {
			if value != nil && r.Set(name, *value, labels) == nil {
				written[seriesKey(name, labels)] = true
			}
		}
		used, total := float64(gpu.MemoryUsed), float64(gpu.MemoryTotal)
		set("server_panel_gpu_usage_percent", gpu.Usage)
		set("server_panel_gpu_memory_used_bytes", &used)
		set("server_panel_gpu_memory_total_bytes", &total)
		set("server_panel_gpu_temperature_celsius", gpu.Temperature)
		set("server_panel_gpu_power_watts", gpu.Power)
		set("server_panel_gpu_fan_percent", gpu.Fan)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, item := range r.series {
		if strings.HasPrefix(item.Name, "server_panel_gpu_") && item.Labels["host_id"] == identity["host_id"] && !written[key] {
			delete(r.series, key)
		}
	}
}
