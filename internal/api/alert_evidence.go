package api

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/logcluster"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/gin-gonic/gin"
)

// Evidence for an alert's root cause, gathered from what the panel already
// keeps: hourly metrics against the week before, the busiest processes at
// the time, error log messages that were new around it, and the changes and
// other alerts of the timeline. Each item has a rough likelihood so the list
// reads most likely first; the AI uses the same items, cited by ID.

// Evidence is one fact that may explain an alert.
type Evidence struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"` // change | metric | process | log | related
	At    time.Time `json:"at,omitempty"`
	Title string    `json:"title"`
	// TitleEn is Title in English.
	TitleEn string `json:"titleEn"`
	Detail  string `json:"detail,omitempty"`
	// Score is how likely it is to be the cause, 0 to 1. A heuristic, not
	// a probability.
	Score float64 `json:"score"`
}

// metricEvidence compares the hour of the alert and the hour before with
// the week before them.
func metricEvidence(series []monitoring.LongTermSeries, at time.Time) []Evidence {
	hour := at.UTC().Unix() / 3600 * 3600
	out := []Evidence{}
	for _, metric := range series {
		var usual []float64
		var recent [][]float64
		for _, point := range metric.Points {
			if len(point) < 3 {
				continue
			}
			switch {
			case int64(point[0]) >= hour-3600 && int64(point[0]) <= hour:
				recent = append(recent, point)
			case int64(point[0]) < hour-3600:
				usual = append(usual, point[1])
			}
		}
		if len(usual) < 12 || len(recent) == 0 {
			continue
		}
		mean, spread := meanStddev(usual)
		spread = math.Max(spread, math.Max(math.Abs(mean)*0.05, 0.5))
		best, z := recent[0], -math.MaxFloat64
		for _, point := range recent {
			if value := (point[1] - mean) / spread; value > z {
				best, z = point, value
			}
		}
		if z < 2 {
			continue
		}
		unit := metric.Unit
		out = append(out, Evidence{
			Kind:    "metric",
			At:      time.Unix(int64(best[0]), 0).UTC(),
			Title:   fmt.Sprintf("%s 偏高：该小时平均 %s，峰值 %s；前一周通常 %s ±%s", metric.TitleZh, number(best[1], unit), number(best[2], unit), number(mean, unit), number(spread, unit)),
			TitleEn: fmt.Sprintf("%s is high: hour average %s, peak %s; the week before usually %s ±%s", metric.Title, number(best[1], unit), number(best[2], unit), number(mean, unit), number(spread, unit)),
			Detail:  fmt.Sprintf("%.1fσ", z),
			Score:   math.Min(0.85, 0.35+0.08*z),
		})
	}
	return out
}

func meanStddev(values []float64) (float64, float64) {
	var sum float64
	for _, value := range values {
		sum += value
	}
	mean := sum / float64(len(values))
	var square float64
	for _, value := range values {
		square += (value - mean) * (value - mean)
	}
	return mean, math.Sqrt(square / float64(len(values)))
}

func number(value float64, unit string) string {
	text := strconv.FormatFloat(math.Round(value*10)/10, 'f', -1, 64)
	if unit == "%" {
		return text + "%"
	}
	if unit != "" {
		return text + " " + unit
	}
	return text
}

// processEvidence: the busiest processes from 30 minutes before the alert.
func processEvidence(ranks []monitoring.TopRank) []Evidence {
	out := []Evidence{}
	for _, rank := range ranks {
		if rank.MaxCPU < 40 && rank.MaxMemory < 30 {
			continue
		}
		out = append(out, Evidence{
			Kind:    "process",
			At:      time.Unix(rank.PeakAt, 0).UTC(),
			Title:   fmt.Sprintf("进程 %s：CPU 峰值 %.0f%%（平均 %.0f%%），内存峰值 %.0f%%", rank.Name, rank.MaxCPU, rank.AvgCPU, rank.MaxMemory),
			TitleEn: fmt.Sprintf("Process %s: CPU peak %.0f%% (average %.0f%%), memory peak %.0f%%", rank.Name, rank.MaxCPU, rank.AvgCPU, rank.MaxMemory),
			Detail:  fmt.Sprintf("%.0f%%", rank.Seen*100),
			Score:   math.Min(0.7, 0.3+math.Max(rank.MaxCPU, rank.MaxMemory)/250),
		})
	}
	return out
}

const logSplit = "__SP_LOG_BEFORE__"

// newLogCommand reads error lines from the hour around the alert, then the
// day before it, so messages that only began around the alert stand out.
func newLogCommand(at time.Time) string {
	start, end, before := at.Add(-time.Hour).Unix(), at.Add(10*time.Minute).Unix(), at.Add(-25*time.Hour).Unix()
	return fmt.Sprintf(`command -v journalctl >/dev/null 2>&1 || { echo __NO_JOURNAL__; exit 0; }
journalctl -q -p err --since @%d --until @%d --no-pager -o short-iso -n 3000 2>/dev/null
echo %s
journalctl -q -p err --since @%d --until @%d --no-pager -o short-iso -n 6000 2>/dev/null`, start, end, logSplit, before, start)
}

func logEvidence(output string) []Evidence {
	during, before, ok := strings.Cut(output, logSplit)
	if !ok || strings.Contains(output, "__NO_JOURNAL__") {
		return nil
	}
	seen := map[string]bool{}
	for _, cluster := range logcluster.Group(strings.Split(before, "\n"), 500) {
		seen[cluster.Pattern] = true
	}
	out := []Evidence{}
	for _, cluster := range logcluster.Group(strings.Split(during, "\n"), 30) {
		if seen[cluster.Pattern] {
			continue
		}
		evidence := Evidence{Kind: "log", Title: fmt.Sprintf("新出现的错误日志（%d 次）：%s", cluster.Count, clipText(cluster.Sample, 240)), TitleEn: fmt.Sprintf("New error message (%d times): %s", cluster.Count, clipText(cluster.Sample, 240)), Score: math.Min(0.75, 0.45+float64(cluster.Count)/200)}
		if first, err := time.Parse("2006-01-02T15:04:05-0700", cluster.First); err == nil {
			evidence.At = first.UTC()
		}
		out = append(out, evidence)
		if len(out) == 8 {
			break
		}
	}
	return out
}

// timelineEvidence: changes shortly before the alert, closer is likelier,
// and alerts on the host that started first.
func timelineEvidence(timeline []TimelineItem, event alerthub.Event) []Evidence {
	out := []Evidence{}
	for _, item := range timeline {
		before := event.FirstAt.Sub(item.At)
		switch item.Kind {
		case "change":
			out = append(out, Evidence{Kind: "change", At: item.At, Title: "变更：" + item.Title, TitleEn: "Change: " + item.Title, Detail: item.Detail, Score: math.Max(0.4, 0.9-before.Minutes()/60)})
		case "related":
			if before > 0 {
				out = append(out, Evidence{Kind: "related", At: item.At, Title: "更早的告警：" + item.Title, TitleEn: "Earlier alert: " + item.Title, Detail: clipText(item.Detail, 300), Score: math.Max(0.35, 0.7-before.Minutes()/90)})
			}
		}
	}
	return out
}

func rankEvidence(items []Evidence) []Evidence {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Score > items[j].Score })
	if len(items) > 20 {
		items = items[:20]
	}
	for index := range items {
		items[index].ID = "E" + strconv.Itoa(index+1)
		items[index].Score = math.Round(items[index].Score*100) / 100
	}
	return items
}

// timeline is the alert's timeline as EventContext builds it.
func (h *AlertCenterHandler) timeline(ctx context.Context, actor hosts.User, event alerthub.Event) []TimelineItem {
	allowed := h.visible(actor)
	filter := alerthub.Filter{HostID: event.HostID, Limit: 300}
	if event.HostID == "" {
		filter.Source = event.Source
	}
	others, _, _ := h.Hub.List(ctx, filter)
	visibleOthers := []alerthub.Event{}
	for _, other := range others {
		if canSee(allowed, other) {
			visibleOthers = append(visibleOthers, other)
		}
	}
	changes := []audit.Event{}
	// The audit log is for administrators; others see the alerts only.
	if h.Audit != nil && actor.Role == "admin" && event.HostID != "" {
		changes, _ = h.Audit.List(ctx, audit.Filter{HostID: event.HostID, Since: event.FirstAt.Add(-correlationWindow), Until: event.FirstAt, Limit: 200})
	}
	timeline := Correlate(event, visibleOthers, changes, h.ReadRoute)
	// Hardware and software changes on the host shortly before it are likely causes.
	if h.Inventory != nil && event.HostID != "" {
		if assets, err := h.Inventory.Changes(ctx, event.HostID, 300); err == nil {
			timeline = append(timeline, assetItems(assets, event.FirstAt.Add(-correlationWindow), event.FirstAt, event.HostID)...)
			sort.SliceStable(timeline, func(i, j int) bool { return timeline[i].At.Before(timeline[j].At) })
		}
	}
	return timeline
}

// EventEvidence gathers the evidence for one alert.
func (h *AlertCenterHandler) EventEvidence(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	event, err := h.Hub.Get(c.Request.Context(), c.Param("eventId"))
	if err != nil || !canSee(h.visible(actor), event) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "alert not found"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	items := timelineEvidence(h.timeline(ctx, actor, event), event)
	notes := []string{}
	if event.HostID != "" {
		if h.Rollup != nil {
			if series, err := h.Rollup.Series(ctx, event.HostID, event.FirstAt.Add(-7*24*time.Hour), event.FirstAt.Add(time.Hour), 3600); err == nil {
				items = append(items, metricEvidence(series, event.FirstAt)...)
			}
		}
		if h.TopHistory != nil {
			if ranks, _, err := h.TopHistory.Rank(ctx, event.HostID, monitoring.TopProcess, event.FirstAt.Add(-30*time.Minute), event.FirstAt.Add(5*time.Minute), "cpu", 5); err == nil {
				items = append(items, processEvidence(ranks)...)
			}
		}
		if h.Exec != nil && h.linuxHost(actor, event.HostID) {
			if result, err := h.Exec(ctx, actor, event.HostID, newLogCommand(event.FirstAt), 40*time.Second); err == nil {
				if strings.Contains(result.Output, "__NO_JOURNAL__") {
					notes = append(notes, "no-journal")
				}
				items = append(items, logEvidence(result.Output)...)
			} else {
				notes = append(notes, "logs-unavailable")
			}
		}
	}
	ranked := rankEvidence(items)
	if event.HostID != "" && h.Inventory != nil {
		if changes, err := h.Inventory.QueryChanges(ctx, inventory.ChangeQuery{HostID: event.HostID, Since: event.FirstAt.Add(-30 * time.Minute), Until: event.FirstAt, Limit: 200}); err == nil {
			ranked = append([]Evidence{recentChangesEvidence(changes)}, ranked...)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event, "evidence": ranked, "notes": notes})
}

// recentChangesEvidence is the fixed first line of the evidence (design C):
// what changed on the host in the 30 minutes before the alert, and how many
// of those changes were made outside the panel; or that nothing changed.
func recentChangesEvidence(changes []inventory.Change) Evidence {
	if len(changes) == 0 {
		return Evidence{ID: "E0", Kind: "changes", Title: "此前 30 分钟没有发现改动", TitleEn: "No changes found in the 30 minutes before", Score: 0}
	}
	outside, lines := 0, []string{}
	for _, change := range changes {
		mark := ""
		if change.Source == "outside" {
			outside++
			mark = " [面板外 / outside the panel]"
		}
		if len(lines) < 10 {
			lines = append(lines, change.ChangedAt.UTC().Format("15:04")+" "+change.Category+" "+change.Key+" "+change.Kind+mark)
		}
	}
	title := fmt.Sprintf("此前 30 分钟的改动：%d 项", len(changes))
	titleEn := fmt.Sprintf("Changes in the 30 minutes before: %d", len(changes))
	if outside > 0 {
		title += fmt.Sprintf("，其中 %d 项在面板外", outside)
		titleEn += fmt.Sprintf(", %d made outside the panel", outside)
	}
	return Evidence{ID: "E0", Kind: "changes", At: changes[0].ChangedAt, Title: title, TitleEn: titleEn, Detail: strings.Join(lines, "\n"), Score: 0.8}
}

func (h *AlertCenterHandler) linuxHost(actor hosts.User, hostID string) bool {
	if h.Hosts == nil {
		return false
	}
	items, _ := h.Hosts.AccessibleHosts(actor)
	for _, item := range items {
		if item.ID == hostID {
			return !hostexec.IsWindows(item.OS)
		}
	}
	return false
}
