package ai

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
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
		if tool.ReadOnly && (tool.Status == "" || tool.Status == "AVAILABLE") {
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
	result.Status = "OBSERVED"
	for _, finding := range findings {
		if finding.Status != "ok" {
			result.Status = "WARNING"
			break
		}
		if finding.Tool == "host.health" {
			result.Status = "HEALTHY"
		}
	}
	return result
}

// Only explicit health evidence can support a healthy verdict. Empty list
// results can be meaningful (for instance no alerts), unlike absent metrics.
func emptyInspectionValue(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Invalid:
		return true
	case reflect.String:
		switch strings.TrimSpace(rv.String()) {
		case "", "null", "{}", "[]", "<nil>":
			return true
		}
	case reflect.Map, reflect.Slice, reflect.Array:
		return rv.Len() == 0
	case reflect.Pointer:
		return rv.IsNil()
	case reflect.Struct:
		return rv.IsZero()
	}
	return false
}

func evidenceFinding(tool string, value any) InspectionFinding {
	f := InspectionFinding{Tool: tool, SourceTool: tool, Severity: "warning", Status: "empty", EvidenceClass: "UNKNOWN", Reason: "tool returned no evidence", Recommendation: "collect the read-only tool result again"}
	if emptyInspectionValue(value) {
		return f
	}
	doc, _ := value.(map[string]any)
	for _, key := range []string{"sample", "points"} {
		if v, ok := doc[key]; ok && emptyInspectionValue(v) {
			return f
		}
	}
	f.Evidence = truncate(fmt.Sprint(mcp.FilterSensitive(providerSafeToolContent(value))), 512)
	status := strings.ToLower(stringArgument(doc, "status"))
	bad := doc["ok"] == false || doc["healthy"] == false || doc["success"] == false || doc["isError"] == true || doc["complete"] == false || doc["truncated"] == true || (!emptyInspectionValue(doc["error"]) && doc["error"] != false)
	switch status {
	case "failed", "error", "degraded", "unhealthy", "offline", "unavailable", "warning", "critical", "unknown", "stale":
		bad = true
	}
	if bad {
		f.Status, f.Reason = "warning", "read-only output indicates a problem or incomplete evidence"
		return f
	}
	if tool == "host.health" && !(status == "healthy" || doc["healthy"] == true && (status == "" || status == "ok")) {
		f.Status, f.Reason = "unknown", "host health was not confirmed"
		return f
	}
	f.Severity, f.Status, f.EvidenceClass, f.Reason, f.Recommendation = "info", "ok", "OBSERVED", "server-owned read-only result", ""
	return f
}

func boundedError(err error) string {
	if err == nil {
		return ""
	}
	return truncate(fmt.Sprint(mcp.FilterSensitive(err.Error())), 256)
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

func diagnosticRun(in ChatRequest) bool {
	return in.Headless && (in.ContextType == "ai-diagnostic" || strings.HasPrefix(in.ContextType, "ai-diagnostic."))
}

// Keep built-in, host-scoped reads and diagnostic probes. Some tools that
// write chat artifacts or select workspaces also carry the read-only label.
func diagnosticRead(t MCPTool) bool {
	if t.client || t.Name == "task_fanout" || t.Name == agentToolName || strings.HasPrefix(t.Name, ExternalToolPrefix) || outsideDelegation(t.Name, true, false) {
		return false
	}
	if t.local == nil {
		return t.ReadOnly
	}
	if !t.ReadOnly || !t.local.ReadOnly || takesWorkspace(*t.local) {
		return false
	}
	switch t.Name {
	case "probe_test", "probe_block_check", "probe_checks", "security_overview", "security_events", "security_report":
		return true
	}
	return hostBound(t.Parameters)
}
