package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// Stage 3 & Stage 4 operations:
// - Passive Heartbeat Push Monitor (RecordHeartbeat + evalHeartbeat)
// - Alert Escalation & Remediation Webhook
// - Batch Check Operations (enable / disable / mute / unmute / delete / set_tags)
// - Public Status Page SVG Badge & Machine-Readable JSON Summary

// evalHeartbeat produces a synthetic Result for a passive heartbeat check.
func (s *Service) evalHeartbeat(check Check, now time.Time) Result {
	res := Result{
		CheckID:  check.ID,
		Node:     PanelNode,
		NodeName: "心跳监控",
		At:       now,
		Detail:   map[string]any{},
	}
	grace := check.Spec.GraceSec
	if grace <= 0 {
		grace = 60
	}
	window := time.Duration(check.Interval+grace) * time.Second
	if check.LastBeatAt == nil {
		// Newly created heartbeat: give it one full interval+grace before alerting.
		if now.Sub(check.CreatedAt) <= window {
			res.OK = true
			res.Detail["status"] = "waiting_first_beat"
			return res
		}
		res.Error = fmt.Sprintf("从未收到心跳上报（已超过 %ds 窗口）", check.Interval+grace)
		return res
	}
	age := now.Sub(*check.LastBeatAt)
	res.Detail["lastBeatAt"] = check.LastBeatAt.Format(time.RFC3339)
	res.Detail["ageSec"] = int(age.Seconds())
	if age <= window {
		res.OK = true
		return res
	}
	res.Error = fmt.Sprintf("心跳超时未上报：距上次上报已过去 %s（窗口 %s）", age.Round(time.Second), window)
	return res
}

// RecordHeartbeat records an incoming push heartbeat by its unguessable token.
func (s *Service) RecordHeartbeat(ctx context.Context, token, sourceIP, msg string) (Check, error) {
	token = strings.TrimSpace(token)
	if !statusTokenPattern.MatchString(token) {
		return Check{}, ErrNotFound
	}
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return Check{}, err
	}
	var target *Check
	for i := range checks {
		if checks[i].Spec.Kind == KindHeartbeat && checks[i].HeartbeatToken == token {
			target = &checks[i]
			break
		}
	}
	if target == nil {
		return Check{}, ErrNotFound
	}
	now := s.now()
	target.LastBeatAt = &now
	target.UpdatedAt = now
	if err := s.Store.SaveCheck(ctx, *target); err != nil {
		return Check{}, err
	}
	res := Result{
		CheckID:  target.ID,
		Node:     PanelNode,
		NodeName: "心跳监控",
		At:       now,
		OK:       true,
		Detail: map[string]any{
			"sourceIp": sourceIP,
			"message":  clip(strings.TrimSpace(msg), 200),
		},
	}
	_ = s.Store.AddResults(ctx, target.ID, []Result{res}, Result{Node: RunNode, At: now, OK: true})
	if target.State == "down" || target.State == "unknown" {
		_, _ = s.Store.ResolveIncidents(ctx, target.ID, "down", now)
		prevDown := target.State == "down"
		target.State = "up"
		target.StateSince = &now
		target.FailRuns = 0
		target.LastSummary = "收到心跳上报（" + sourceIP + "）"
		_ = s.Store.SaveCheck(ctx, *target)
		if prevDown {
			s.alert(*target, "recover", "info", "拨测恢复："+target.Name, "已收到新的心跳上报，任务恢复正常。")
		}
	}
	return *target, nil
}

// maybeEscalate sends an escalated critical alert once if a check has remained
// down for at least Rules.EscalateAfterMin minutes.
func (s *Service) maybeEscalate(check Check, now time.Time) {
	if check.Rules.EscalateAfterMin <= 0 || check.State != "down" || check.StateSince == nil {
		return
	}
	elapsed := now.Sub(*check.StateSince)
	if elapsed < time.Duration(check.Rules.EscalateAfterMin)*time.Minute {
		return
	}
	s.mu.Lock()
	if s.escalated == nil {
		s.escalated = map[string]time.Time{}
	}
	if prev, ok := s.escalated[check.ID]; ok && prev.Equal(*check.StateSince) {
		s.mu.Unlock()
		return
	}
	s.escalated[check.ID] = *check.StateSince
	s.mu.Unlock()

	escCheck := check
	if len(check.Rules.EscalateChannels) > 0 {
		escCheck.Rules.Channels = check.Rules.EscalateChannels
	}
	s.alert(escCheck, "down", "critical",
		"【告警升级】"+check.Name+" 持续故障",
		fmt.Sprintf("目标 %s 已持续故障 %s（超过 %d 分钟升级阈值）。\n%s",
			check.Spec.Target, elapsed.Round(time.Minute), check.Rules.EscalateAfterMin, check.LastSummary))
}

func (s *Service) clearEscalation(checkID string) {
	s.mu.Lock()
	delete(s.escalated, checkID)
	s.mu.Unlock()
}

// fireRemediationWebhook triggers a best-effort bounded HTTP POST webhook when
// a down incident opens (Stage 3 auto-remediation / external SOAR hook).
func (s *Service) fireRemediationWebhook(check Check, incident Incident) {
	wh := strings.TrimSpace(check.Rules.RemediationWebhook)
	if wh == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		payload, _ := json.Marshal(map[string]any{
			"event":      "probe.down",
			"checkId":    check.ID,
			"name":       check.Name,
			"kind":       check.Spec.Kind,
			"target":     check.Spec.Target,
			"tags":       check.Tags,
			"incidentId": incident.ID,
			"reason":     incident.Reason,
			"startedAt":  incident.StartedAt.Format(time.RFC3339),
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, wh, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "ServerPanel-Probe-Webhook/1.0")
		// Sent from the panel, so it follows the probe's address rule:
		// metadata never, private ranges only when the check allows them.
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: netguard.Dialer(5*time.Second, check.Spec.AllowPrivate).DialContext}}
		resp, err := client.Do(req)
		if err == nil && resp != nil {
			_ = resp.Body.Close()
		}
	}()
}

// BatchInput describes a batch operation over multiple probe checks (Stage 4).
type BatchInput struct {
	IDs         []string `json:"ids"`
	Action      string   `json:"action"` // enable | disable | mute | unmute | delete | set_tags
	MuteMinutes int      `json:"muteMinutes,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

func (s *Service) BatchAction(ctx context.Context, input BatchInput) (int, error) {
	if len(input.IDs) == 0 {
		return 0, fmt.Errorf("%w: ids is required", ErrInvalid)
	}
	now := s.now()
	affected := 0
	for _, id := range input.IDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		switch input.Action {
		case "delete":
			if err := s.Delete(ctx, id); err == nil {
				affected++
			}
		case "enable", "disable", "mute", "unmute", "set_tags":
			check, err := s.Store.Check(ctx, id)
			if err != nil {
				continue
			}
			switch input.Action {
			case "enable":
				check.Enabled = true
			case "disable":
				check.Enabled = false
				s.pause(ctx, &check, now)
			case "mute":
				mins := input.MuteMinutes
				if mins <= 0 {
					mins = 60
				}
				until := now.Add(time.Duration(mins) * time.Minute)
				check.MutedUntil = &until
			case "unmute":
				check.MutedUntil = nil
			case "set_tags":
				clean := []string{}
				seen := map[string]bool{}
				for _, t := range input.Tags {
					t = strings.TrimSpace(t)
					if t != "" && len([]rune(t)) <= 32 && !seen[t] {
						seen[t] = true
						clean = append(clean, t)
					}
				}
				check.Tags = clean
			}
			check.UpdatedAt = now
			if err := s.Store.SaveCheck(ctx, check); err == nil {
				affected++
			}
		default:
			return 0, fmt.Errorf("%w: unsupported batch action %q", ErrInvalid, input.Action)
		}
	}
	return affected, nil
}

// PublicSummaryView is a machine-readable status summary for /status/{token}/summary.json.
type PublicSummaryView struct {
	Title        string              `json:"title"`
	Description  string              `json:"description,omitempty"`
	Overall      string              `json:"overall"` // operational | degraded | outage
	Availability float64             `json:"availability30d"`
	GeneratedAt  time.Time           `json:"generatedAt"`
	Checks       []PublicCheckStatus `json:"checks"`
}

type PublicCheckStatus struct {
	Name            string  `json:"name"`
	Kind            string  `json:"kind"`
	Target          string  `json:"target,omitempty"`
	State           string  `json:"state"`
	Availability30d float64 `json:"availability30d"`
}

func (s *Service) PublicSummary(ctx context.Context, token string) (PublicSummaryView, error) {
	page, err := s.Store.statusPage(ctx, "token", token)
	if err != nil {
		return PublicSummaryView{}, err
	}
	if !page.Enabled {
		return PublicSummaryView{}, ErrNotFound
	}
	now := s.now()
	view := PublicSummaryView{
		Title:        page.Title,
		Description:  page.Description,
		Overall:      "operational",
		Availability: 100,
		GeneratedAt:  now,
		Checks:       []PublicCheckStatus{},
	}
	var sumAvail float64
	var counted int
	for _, id := range page.Checks {
		check, err := s.Store.Check(ctx, id)
		if err != nil {
			continue
		}
		avail, _, _, _ := s.Store.AvailabilityBetween(ctx, check.ID, now.AddDate(0, 0, -30), now)
		if avail >= 0 {
			sumAvail += avail
			counted++
		}
		st := check.State
		if !check.Enabled {
			st = "paused"
		}
		if st == "down" {
			view.Overall = "outage"
		} else if st == "slow" && view.Overall == "operational" {
			view.Overall = "degraded"
		}
		item := PublicCheckStatus{
			Name:            check.Name,
			Kind:            check.Spec.Kind,
			State:           st,
			Availability30d: avail,
		}
		if page.ShowTargets {
			item.Target = check.Spec.Target
		}
		view.Checks = append(view.Checks, item)
	}
	if counted > 0 {
		view.Availability = float64(int((sumAvail/float64(counted))*100)) / 100
	}
	return view, nil
}

// RenderBadgeSVG returns a shields.io-style SVG status badge for /status/{token}/badge.svg.
func (s *Service) RenderBadgeSVG(ctx context.Context, token string) ([]byte, error) {
	summary, err := s.PublicSummary(ctx, token)
	if err != nil {
		return nil, err
	}
	label := summary.Title
	if label == "" {
		label = "status"
	}
	statusText := fmt.Sprintf("Operational %.2f%%", summary.Availability)
	color := "#22c55e"
	switch summary.Overall {
	case "outage":
		statusText = "Outage"
		color = "#ef4444"
	case "degraded":
		statusText = "Degraded"
		color = "#f59e0b"
	}
	lw := len([]rune(label))*8 + 20
	rw := len([]rune(statusText))*7 + 20
	total := lw + rw
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s">
  <linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>
  <clipPath id="r"><rect width="%d" height="20" rx="3" fill="#fff"/></clipPath>
  <g clip-path="url(#r)">
    <rect width="%d" height="20" fill="#555"/>
    <rect x="%d" width="%d" height="20" fill="%s"/>
    <rect width="%d" height="20" fill="url(#s)"/>
  </g>
  <g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">
    <text x="%d" y="14">%s</text>
    <text x="%d" y="14">%s</text>
  </g>
</svg>`,
		total, html.EscapeString(label), html.EscapeString(statusText),
		total, lw, lw, rw, color, total,
		lw/2, html.EscapeString(label),
		lw+rw/2, html.EscapeString(statusText))
	return []byte(svg), nil
}
