package monitoring

import (
	"strings"
	"testing"
	"time"
)

const gpuFixture = "0, NVIDIA GeForce RTX 3090, 37, 2048, 24576, 61, 180.52, 350.00, 45, 550.54.14\r\n1, Tesla T4, 0, 3, 15360, 40, 9.80, 70.00, [N/A], 550.54.14\n"

func TestParseGPUs(t *testing.T) {
	gpus := ParseGPUs(gpuFixture)
	if len(gpus) != 2 || gpus[0].Name != "NVIDIA GeForce RTX 3090" || *gpus[0].Usage != 37 || gpus[0].MemoryUsed != 2<<30 || *gpus[0].Power != 180.52 || *gpus[0].Fan != 45 {
		t.Fatalf("%+v", gpus)
	}
	if gpus[1].Index != 1 || gpus[1].Fan != nil || *gpus[1].Temperature != 40 {
		t.Fatalf("%+v", gpus[1])
	}
	if got := ParseGPUs("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver."); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestGPUSeriesComeAndGo(t *testing.T) {
	registry := NewMetricRegistry()
	sample := Sample{CapturedAt: time.Now(), GPUs: ParseGPUs(gpuFixture)}
	if err := registry.RecordSample("h1", "web", sample); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		n := 0
		for _, item := range registry.series {
			if strings.HasPrefix(item.Name, "server_panel_gpu_") && item.Labels["host_id"] == "h1" {
				n++
			}
		}
		return n
	}
	if count() != 11 {
		t.Fatalf("%d series", count())
	}
	sample.GPUs = sample.GPUs[:1]
	_ = registry.RecordSample("h1", "web", sample)
	if count() != 6 {
		t.Fatalf("%d series after a card went", count())
	}
}
