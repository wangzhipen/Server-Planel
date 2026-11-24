package web

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

// alertIngestWebhook receives external alerts from Prometheus Alertmanager,
// Grafana, or generic webhooks via POST /hooks/alerts/<token>.
func (s *Server) alertIngestWebhook(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.services.AlertHub == nil {
		http.Error(writer, "alert hub unavailable", http.StatusServiceUnavailable)
		return
	}
	token := strings.TrimPrefix(request.URL.Path, "/hooks/alerts/")
	token = strings.Trim(token, "/")
	policies := s.services.AlertHub.GetPolicies(request.Context())
	if !policies.Inbound.Enabled || policies.Inbound.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(policies.Inbound.Token)) != 1 {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, 512<<10))
	if err != nil {
		http.Error(writer, "bad request", http.StatusBadRequest)
		return
	}
	signals := parseExternalAlerts(body)
	if len(signals) == 0 {
		http.Error(writer, "no alerts found in payload", http.StatusBadRequest)
		return
	}
	accepted := 0
	for _, sig := range signals {
		s.services.AlertHub.Fire(request.Context(), sig)
		accepted++
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "accepted": accepted})
}

func parseExternalAlerts(raw []byte) []alerthub.Signal {
	// 1. Prometheus Alertmanager format: { "alerts": [ { "status": "firing"|"resolved", "labels": {...}, "annotations": {...}, "fingerprint": "..." } ] }
	var am struct {
		Alerts []struct {
			Status      string            `json:"status"`
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
			Fingerprint string            `json:"fingerprint"`
		} `json:"alerts"`
	}
	if json.Unmarshal(raw, &am) == nil && len(am.Alerts) > 0 {
		out := make([]alerthub.Signal, 0, len(am.Alerts))
		for _, a := range am.Alerts {
			name := a.Labels["alertname"]
			if name == "" {
				name = a.Annotations["summary"]
			}
			if name == "" {
				name = "External Alert"
			}
			key := a.Fingerprint
			if key == "" {
				key = name + ":" + a.Labels["instance"]
			}
			text := a.Annotations["description"]
			if text == "" {
				text = a.Annotations["summary"]
			}
			if inst := a.Labels["instance"]; inst != "" && !strings.Contains(text, inst) {
				text = strings.TrimSpace(inst + " · " + text)
			}
			level := a.Labels["severity"]
			if level == "" {
				level = alerthub.Warning
			}
			out = append(out, alerthub.Signal{
				Source:   "webhook",
				Key:      "am:" + key,
				Level:    level,
				Title:    name,
				Text:     text,
				Resolved: strings.EqualFold(a.Status, "resolved"),
			})
		}
		return out
	}

	// 2. Grafana / Generic format: { "title", "message"|"text", "state"|"status", "level"|"severity", "key", "source", "resolved" }
	var gen struct {
		Source   string `json:"source"`
		Key      string `json:"key"`
		Level    string `json:"level"`
		Severity string `json:"severity"`
		Title    string `json:"title"`
		RuleName string `json:"ruleName"`
		Text     string `json:"text"`
		Message  string `json:"message"`
		State    string `json:"state"`
		Status   string `json:"status"`
		HostID   string `json:"hostId"`
		Resolved bool   `json:"resolved"`
	}
	if json.Unmarshal(raw, &gen) == nil && (gen.Title != "" || gen.RuleName != "" || gen.Message != "" || gen.Text != "") {
		title := gen.Title
		if title == "" {
			title = gen.RuleName
		}
		if title == "" {
			title = "External Webhook Alert"
		}
		text := gen.Text
		if text == "" {
			text = gen.Message
		}
		level := gen.Level
		if level == "" {
			level = gen.Severity
		}
		if level == "" {
			level = alerthub.Warning
		}
		key := gen.Key
		if key == "" {
			key = title
		}
		src := gen.Source
		if src == "" {
			src = "webhook"
		}
		resolved := gen.Resolved || strings.EqualFold(gen.State, "ok") || strings.EqualFold(gen.State, "resolved") || strings.EqualFold(gen.Status, "resolved")
		return []alerthub.Signal{{
			Source:   src,
			Key:      "ext:" + key,
			Level:    level,
			Title:    title,
			Text:     text,
			HostID:   gen.HostID,
			Resolved: resolved,
		}}
	}
	return nil
}
