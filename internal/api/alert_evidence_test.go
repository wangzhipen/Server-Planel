package api

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestMetricEvidenceFindsTheUnusualHour(t *testing.T) {
	at := time.Date(2026, 11, 8, 10, 20, 0, 0, time.UTC)
	hour := at.Unix() / 3600 * 3600
	cpu := monitoring.LongTermSeries{Metric: "cpu", Unit: "%", Title: "CPU", TitleZh: "CPU"}
	calm := monitoring.LongTermSeries{Metric: "memory", Unit: "%", Title: "Memory", TitleZh: "内存"}
	for i := int64(48); i >= 2; i-- {
		value := 20 + float64(i%3)
		cpu.Points = append(cpu.Points, []float64{float64(hour - i*3600), value, value + 5})
		calm.Points = append(calm.Points, []float64{float64(hour - i*3600), 50, 55})
	}
	cpu.Points = append(cpu.Points, []float64{float64(hour - 3600), 22, 30}, []float64{float64(hour), 85, 99})
	calm.Points = append(calm.Points, []float64{float64(hour - 3600), 50, 55}, []float64{float64(hour), 51, 56})
	items := metricEvidence([]monitoring.LongTermSeries{cpu, calm}, at)
	if len(items) != 1 || items[0].Kind != "metric" || !strings.Contains(items[0].Title, "85%") || items[0].Score < 0.8 {
		t.Fatalf("%+v", items)
	}
}

func TestLogEvidenceKeepsNewMessages(t *testing.T) {
	output := "2026-11-08T10:15:01+0000 web nginx[12]: upstream timed out while reading\n2026-11-08T10:16:01+0000 web nginx[12]: upstream timed out while reading\n2026-11-08T10:15:30+0000 web sshd[9]: error: kex_exchange_identification\n" +
		logSplit + "\n2026-11-07T22:00:00+0000 web sshd[3]: error: kex_exchange_identification\n"
	items := logEvidence(output)
	if len(items) != 1 || !strings.Contains(items[0].Title, "upstream timed out") || items[0].At.IsZero() {
		t.Fatalf("%+v", items)
	}
	if logEvidence("__NO_JOURNAL__\n") != nil {
		t.Fatal("no journal")
	}
}

func TestEvidenceRanking(t *testing.T) {
	event := alerthub.Event{FirstAt: time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)}
	timeline := []TimelineItem{
		{At: event.FirstAt.Add(-5 * time.Minute), Kind: "change", Title: "software.host.upgrade"},
		{At: event.FirstAt.Add(-25 * time.Minute), Kind: "related", Title: "disk full"},
		{At: event.FirstAt.Add(5 * time.Minute), Kind: "related", Title: "later alert"},
	}
	items := timelineEvidence(timeline, event)
	items = append(items, processEvidence([]monitoring.TopRank{{Name: "java", MaxCPU: 95, AvgCPU: 70, PeakAt: event.FirstAt.Unix()}, {Name: "idle", MaxCPU: 2}})...)
	ranked := rankEvidence(items)
	if len(ranked) != 3 || ranked[0].ID != "E1" || ranked[0].Kind != "change" || ranked[2].Kind != "related" {
		t.Fatalf("%+v", ranked)
	}
}
