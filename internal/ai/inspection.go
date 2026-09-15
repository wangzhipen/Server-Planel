package ai

import (
	"context"
	"fmt"
	"strings"
)

// InspectionFinding is evidence from a server-owned read-only MCP tool. The
// engine never invents a healthy result when a tool is missing or failed.
type InspectionFinding struct {
	Tool           string `json:"tool"`
	Severity       string `json:"severity"`
	Status         string `json:"status"`
	Evidence       string `json:"evidence,omitempty"`
	Recommendation string `json:"recommendation,omitempty"`
}

type InspectionResult struct {
	HostID   string              `json:"hostId"`
	Status   string              `json:"status"`
	Findings []InspectionFinding `json:"findings"`
	Tools    []string            `json:"tools"`
}

type InspectionEngine struct{ Bridge MCPBridge }

func NewInspectionEngine(bridge MCPBridge) *InspectionEngine {
	return &InspectionEngine{Bridge: bridge}
}

func (e *InspectionEngine) InspectHost(ctx context.Context, userID, role, hostID string) InspectionResult {
	result := InspectionResult{HostID: strings.TrimSpace(hostID), Status: "WARNING", Findings: []InspectionFinding{}, Tools: []string{}}
	if e == nil || e.Bridge.Tools == nil || e.Bridge.Invoke == nil || result.HostID == "" {
		result.Status = "ERROR"
		result.Findings = append(result.Findings, InspectionFinding{Severity: "error", Status: "unavailable", Evidence: "inspection bridge is unavailable"})
		return result
	}
	allow := map[string][]string{
		"host.info": {"host.info", "linux.host.info"}, "monitor.current": {"monitor.current"},
		"service.list": {"service.list", "linux.service.list"}, "process.list": {"process.list", "linux.process.list"},
		"port.list": {"port.list"}, "docker.list": {"docker.list", "docker.container.list"},
		"task.list": {"task.list"}, "monitor.alerts": {"monitor.alerts"},
	}
	available := map[string]MCPTool{}
	for _, tool := range e.Bridge.Tools(ctx) {
		if tool.ReadOnly {
			available[tool.Name] = tool
		}
	}
	for _, candidates := range allow {
		for _, candidate := range candidates {
			if _, ok := available[candidate]; ok {
				result.Tools = append(result.Tools, candidate)
				break
			}
		}
	}
	if len(result.Tools) == 0 {
		result.Status = "ERROR"
		result.Findings = append(result.Findings, InspectionFinding{Severity: "error", Status: "unavailable", Evidence: "no authorized read-only inspection tools"})
		return result
	}
	for _, name := range result.Tools {
		value, err := e.Bridge.Invoke(ctx, userID, role, result.HostID, name, map[string]any{})
		if err != nil {
			result.Findings = append(result.Findings, InspectionFinding{Tool: name, Severity: "warning", Status: "error", Evidence: boundedError(err)})
			continue
		}
		result.Findings = append(result.Findings, evidenceFinding(name, value))
	}
	allGood := len(result.Findings) == len(result.Tools)
	for _, finding := range result.Findings {
		if finding.Status != "ok" {
			allGood = false
		}
	}
	if allGood {
		result.Status = "HEALTHY"
	} else {
		result.Status = "WARNING"
	}
	return result
}

func evidenceFinding(tool string, value any) InspectionFinding {
	text := fmt.Sprintf("%v", value)
	if strings.TrimSpace(text) == "" || text == "<nil>" {
		return InspectionFinding{Tool: tool, Severity: "warning", Status: "empty", Recommendation: "collect the read-only tool result again"}
	}
	return InspectionFinding{Tool: tool, Severity: "info", Status: "ok", Evidence: truncate(text, 512)}
}

func boundedError(err error) string {
	if err == nil {
		return ""
	}
	return truncate(err.Error(), 256)
}
func truncate(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) <= max {
		return value
	}
	return value[:max]
}
