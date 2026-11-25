package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/gin-gonic/gin"
)

// Postmortem is the newest postmortem written for an alert (plan I7).
func (h *AlertCenterHandler) Postmortem(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	event, err := h.Hub.Get(c.Request.Context(), c.Param("eventId"))
	if err != nil || !canSee(h.visible(actor), event) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "alert not found"})
		return
	}
	if h.Postmortems == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "report": nil})
		return
	}
	report, found := h.Postmortems.LatestPostmortem(c.Request.Context(), event.ID)
	if !found {
		c.JSON(http.StatusOK, gin.H{"success": true, "report": nil})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

// WritePostmortem has the AI write the alert's postmortem from what the
// panel recorded and files it in the reports and the knowledge base.
func (h *AlertCenterHandler) WritePostmortem(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" && actor.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "operator access required"})
		return
	}
	if h.Postmortems == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI 自动化不可用"})
		return
	}
	event, err := h.Hub.Get(c.Request.Context(), c.Param("eventId"))
	if err != nil || !canSee(h.visible(actor), event) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "alert not found"})
		return
	}
	material := postmortemMaterial(event, h.timeline(c.Request.Context(), actor, event), viewerZone(c.Query("tz")))
	result, err := h.Postmortems.Postmortem(c.Request.Context(), aiauto.PostmortemRequest{EventID: event.ID, UserID: actor.ID, Role: actor.Role, HostID: event.HostID, Title: event.Title, Material: material, Language: c.Query("lang")})
	switch {
	case errors.Is(err, aiauto.ErrPostmortemInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error(), "report": result.Report})
	default:
		audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "alert.postmortem", HostID: event.HostID, Target: event.Title, Outcome: "success"})
		c.JSON(http.StatusOK, gin.H{"success": true, "report": result.Report, "knowledgeId": result.KnowledgeID})
	}
}

// viewerZone is the time zone the browser reported, or the panel's own.
func viewerZone(name string) *time.Location {
	if name = strings.TrimSpace(name); name != "" && len(name) <= 64 {
		if zone, err := time.LoadLocation(name); err == nil {
			return zone
		}
	}
	return time.Local
}

// postmortemMaterial is the panel's own record of an alert, as plain text.
// Times are written in the viewer's zone, as the alert list shows them; in
// UTC the report described "18:30 on the 13th" for an alert the list showed
// at 02:30 on the 14th.
func postmortemMaterial(event alerthub.Event, timeline []TimelineItem, zone *time.Location) string {
	if zone == nil {
		zone = time.Local
	}
	stamp := func(at time.Time) string { return at.In(zone).Format("2006-01-02 15:04:05") }
	var out strings.Builder
	fmt.Fprintf(&out, "（以下时间均为 %s，UTC%s）\n", zone.String(), event.LastAt.In(zone).Format("-07:00"))
	fmt.Fprintf(&out, "告警：%s\n来源：%s　级别：%s　状态：%s　次数：%d\n", event.Title, event.Source, event.Level, event.State, event.Count)
	if event.HostID != "" {
		fmt.Fprintf(&out, "主机 ID：%s\n", event.HostID)
	}
	fmt.Fprintf(&out, "首次：%s　最近：%s\n", stamp(event.FirstAt), stamp(event.LastAt))
	if event.Count > 1 {
		fmt.Fprintf(&out, "这条告警共触发 %d 次，复盘以最近一次（%s）为主。\n", event.Count, stamp(event.LastAt))
	}
	if event.ResolvedAt != nil {
		fmt.Fprintf(&out, "恢复：%s（持续 %s）\n", stamp(*event.ResolvedAt), event.ResolvedAt.Sub(event.FirstAt).Round(time.Second))
	}
	if event.AckBy != "" {
		fmt.Fprintf(&out, "确认人：%s\n", event.AckBy)
	}
	if text := strings.TrimSpace(event.Text); text != "" {
		fmt.Fprintf(&out, "内容：\n%s\n", clipText(text, 2000))
	}
	if fix := event.Remediation; fix != nil {
		mode := "手动"
		if fix.Auto {
			mode = "自动"
		}
		fmt.Fprintf(&out, "处置：%s执行预案「%s」，开始 %s，结果 %s", mode, fix.RunbookName, stamp(fix.StartedAt), fix.Status)
		if fix.CheckedAt != nil {
			fmt.Fprintf(&out, "，验证于 %s", stamp(*fix.CheckedAt))
		}
		if fix.Note != "" {
			fmt.Fprintf(&out, "（%s）", fix.Note)
		}
		out.WriteString("\n")
	}
	if len(timeline) > 0 {
		out.WriteString("时间线：\n")
		for index, item := range timeline {
			if index >= 60 {
				fmt.Fprintf(&out, "……另有 %d 条\n", len(timeline)-index)
				break
			}
			line := fmt.Sprintf("%s [%s] %s", stamp(item.At), item.Kind, item.Title)
			if item.Detail != "" && item.Kind != "alert" {
				line += " — " + clipText(strings.Join(strings.Fields(item.Detail), " "), 300)
			}
			out.WriteString(line + "\n")
		}
	}
	return out.String()
}
