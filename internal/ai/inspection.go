package ai

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"
)

// InspectionFinding is evidence from a server-owned read-only MCP tool. The
// engine never invents a healthy result when a tool is missing or failed.
type InspectionFinding struct {
	Tool           string `json:"tool"`
	SourceTool     string `json:"sourceTool,omitempty"`
	Severity       string `json:"severity"`
	Status         string `json:"status"`
	EvidenceClass  string `json:"evidenceClass"`
	Evidence       string `json:"evidence,omitempty"`
	Reason         string `json:"reason,omitempty"`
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
	if e == nil || (e.Bridge.Tools == nil && e.Bridge.ToolsFor == nil) || e.Bridge.Invoke == nil || result.HostID == "" {
		result.Status = "ERROR"
		result.Findings = append(result.Findings, InspectionFinding{Severity: "error", Status: "unavailable", Evidence: "inspection bridge is unavailable"})
		return result
	}
	allow := [][]string{{"host.info", "linux.host.info"}, {"host.health"}, {"monitor.current"}, {"monitor.range"}, {"monitor.alerts"}, {"service.list", "linux.service.list"}, {"process.list", "linux.process.list"}, {"port.list"}, {"docker.list", "docker.container.list"}, {"task.list"}}
	available := map[string]MCPTool{}
	tools := []MCPTool{}
	if e.Bridge.ToolsFor != nil {
		// Diagnostics must use the same principal/host readiness gate as a
		// provider request; the broad Tools fallback is only for embedded
		// callers that do not have an actor context.
		tools = e.Bridge.ToolsFor(ctx, userID, role, result.HostID, "diagnostic")
	} else if e.Bridge.Tools != nil {
		tools = e.Bridge.Tools(ctx)
	}
	for _, tool := range tools {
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
	findings := make([]InspectionFinding, len(result.Tools))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for index, name := range result.Tools {
		index, name := index, name
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				findings[index] = InspectionFinding{Tool: name, SourceTool: name, Severity: "warning", Status: "unknown", EvidenceClass: "UNKNOWN", Reason: ctx.Err().Error()}
				return
			}
			defer func() { <-sem }()
			value, err := e.Bridge.Invoke(ctx, userID, role, result.HostID, name, map[string]any{})
			if err != nil {
				findings[index] = InspectionFinding{Tool: name, SourceTool: name, Severity: "warning", Status: "error", EvidenceClass: "UNKNOWN", Evidence: boundedError(err), Reason: "read-only tool failed"}
				return
			}
			findings[index] = evidenceFinding(name, value)
		}()
	}
	wg.Wait()
	result.Findings = findings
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
		return InspectionFinding{Tool: tool, SourceTool: tool, Severity: "warning", Status: "empty", EvidenceClass: "UNKNOWN", Reason: "tool returned no evidence", Recommendation: "collect the read-only tool result again"}
	}
	return InspectionFinding{Tool: tool, SourceTool: tool, Severity: "info", Status: "ok", EvidenceClass: "OBSERVED", Evidence: truncate(text, 512), Reason: "server-owned read-only result"}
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
	// Cut on a character boundary: half a Chinese character is invalid UTF-8,
	// which PostgreSQL refuses to store.
	for max > 0 && !utf8.RuneStart(value[max]) {
		max--
	}
	return value[:max]
}
