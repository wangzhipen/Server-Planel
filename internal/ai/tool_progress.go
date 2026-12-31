package ai

import (
	"crypto/sha256"
	"encoding/json"
	"maps"
	"strings"
)

// A turn may have hundreds of rounds. Remember only fingerprints of recent
// requests and of the evidence actually shown to this model. No result, path
// or argument is cached or shared with another turn.
type callKey [sha256.Size]byte

type observation struct {
	result  callKey
	round   int
	matches int
	samples int
	stalled bool
}

type toolProgress struct {
	seen     map[callKey]observation
	round    int
	idle     int
	warned   bool
	finish   bool
	sampling bool
}

const (
	progressWindow   = 6
	idleLimit        = 3
	repeatWarning    = "（系统提示）已多次执行相同调用。请汇总已有证据；确实缺少证据时只补缺失的一步。后台任务未完成可说明当前进度，必要时用 waitSeconds 等待，不要循环查询或重复提交相同修改。"
	repeatConclusion = "已停止没有进展的重复调用。请根据已有工具结果直接回答，说明尚未完成、未验证或被阻止的部分。不要再调用工具，不要声称未执行的操作已完成。"
	repeatStopped    = "已停止没有进展的重复调用。请查看上方的实际结果，未完成的操作尚未验证。"
)

func newToolProgress(input ChatRequest) toolProgress {
	for i := len(input.Messages) - 1; i >= 0; i-- {
		if input.Messages[i].Role == "user" {
			return toolProgress{sampling: requestsSampling(input.Messages[i].Content)}
		}
	}
	return toolProgress{}
}

func requestsSampling(text string) bool {
	return mentions(requestToolIntent(text), "连续", "采样", "每隔", "持续观察", "持续监控", "直到", "多次", "sample", "every ", "until ", "monitor for")
}

// Compute before invoking: a bridge can consume fields such as hostId. JSON
// normalizes object key order, while preserving paths, scopes, pages and types.
func callFingerprint(call providerToolCall) callKey {
	arguments := call.Arguments
	// A different caption or poll interval does not identify new work.
	// Never change the actual arguments used for authorization or execution.
	switch call.Name {
	case "host_exec", "run_command", "host_query":
		arguments = maps.Clone(arguments)
		delete(arguments, "reason")
	case "host_job_status":
		arguments = maps.Clone(arguments)
		delete(arguments, "waitSeconds")
	}
	args, _ := json.Marshal(arguments)
	return sha256.Sum256(append(append(args, 0), call.Name...))
}

// A new step may still use any tool, including one we saw before. Only stop
// when the model ignored a warning and the entire proposed batch would repeat
// calls that have stalled or already supplied several live snapshots.
func (p *toolProgress) start(calls []providerToolCall, tools []MCPTool, loaded map[string]bool) ([]callKey, bool) {
	p.round++
	if p.seen == nil {
		p.seen = make(map[callKey]observation)
	}
	for key, entry := range p.seen {
		if p.round-entry.round > progressWindow {
			delete(p.seen, key)
		}
	}
	keys := make([]callKey, len(calls))
	// A new checklist caption, note or empty search is not new host evidence.
	// When the entire batch is bookkeeping, still detect exact repeats of it.
	executing, stalled, allStalled := false, true, true
	for i, call := range calls {
		keys[i] = callFingerprint(call)
		repeated := p.seen[keys[i]].stalled
		allStalled = allStalled && repeated
		if call.Name != todoToolName && call.Name != contextNoteToolName && call.Name != findToolsName {
			executing = true
			stalled = stalled && repeated
		}
	}
	stop := len(calls) > 0 && (p.warned && (allStalled || executing && stalled) || !executing && p.idle >= idleLimit)
	// Only inspect searches again when we would otherwise end the turn.
	// A new capability can unblock a stalled task, even on the last retry.
	stop = stop && !discoversNewTool(calls, tools, loaded)
	p.finish = stop
	if executing {
		p.idle = 0
		p.warned = false
	} else {
		// Separately scheduling a checklist between repeated reads does not
		// clear a warning. A genuinely new schema resets this count below.
		p.idle++
	}
	return keys, stop
}

func discoversNewTool(calls []providerToolCall, tools []MCPTool, loaded map[string]bool) bool {
	for _, call := range calls {
		if call.Name != findToolsName {
			continue
		}
		for _, tool := range matchTools(tools, stringArgument(call.Arguments, "query")) {
			if !loaded[tool.Name] {
				return true
			}
		}
	}
	return false
}

func (p *toolProgress) discovery(key callKey, result string, added int) {
	if added > 0 {
		p.idle = 0
		p.warned = false
	}
	p.observe(key, []byte(result), false, false)
}

func (p *toolProgress) warning() string {
	if p.idle >= idleLimit {
		return "（系统提示）连续多轮只更新了计划、笔记或搜索工具，没有取得新证据。请直接用已提供的工具执行下一步，或者总结现有结果和阻塞原因。"
	}
	if p.warned {
		return repeatWarning
	}
	return ""
}

// Only compare across rounds. Grant a pending job an extra poll. Changing
// output resets its counter, but time passing alone does not count as progress.
func (p *toolProgress) observe(key callKey, encoded []byte, polling, snapshot bool) {
	last := p.seen[key]
	if last.round == p.round {
		return
	}
	next := observation{result: sha256.Sum256(encoded), round: p.round, matches: 1, samples: 1}
	if last.result == next.result {
		next.matches += last.matches
	}
	// start already evicted old entries. Count tools rotating through
	// several different snapshots within the same observation window.
	next.samples += last.samples
	limit := 2
	if polling {
		limit = 3
	}
	if snapshot && p.sampling {
		limit = ToolRounds()
	}
	// Uptime, process times and CPU readings change on every invocation.
	// A one-off health check does not need an endless series of snapshots.
	next.stalled = next.matches >= limit || snapshot && !p.sampling && next.samples >= 3
	p.seen[key] = next
	p.warned = p.warned || next.stalled
}

func toolInFlight(name string, result any) bool {
	switch name {
	case "term_read", "browser_wait":
		return true
	}
	obj, _ := result.(map[string]any)
	if pending, _ := obj["pending"].(bool); pending {
		return true
	}
	task, _ := obj["task"].(map[string]any)
	for _, item := range []map[string]any{obj, task} {
		status, _ := item["status"].(string)
		switch strings.ToLower(status) {
		case "running", "pending", "queued", "in_progress", "waiting":
			return true
		}
	}
	return false
}

// These do not require approval but affect what later reads will see.
func changesReadScope(name string) bool {
	return name == "ws_open" || name == "project_write" || name == "memory_save" || name == "knowledge_save"
}

func progressEvidence(call providerToolCall, tools []MCPTool, result any, encoded []byte) []byte {
	// Compare the actual output and exit status. The displayed result still
	// includes the real runtime, even when only the runtime changed.
	var timing string
	switch call.Name {
	case "host_job_status":
		timing = "elapsedSeconds"
	case "host_exec":
		timing = "durationMs"
	case "run_command", "run_test", "run_build":
		timing = "seconds"
	}
	obj, _ := result.(map[string]any)
	if call.Name == agentToolName || call.Name == fanoutToolName {
		field := "agents"
		if call.Name == fanoutToolName {
			field = "hosts"
		}
		if rows, ok := obj[field].([]any); ok {
			// FilterSensitive has converted the typed rows to JSON objects.
			// Copy each row: the UI and audit need the original run metadata.
			evidence := providerSafeToolContent(obj).(map[string]any)
			delete(evidence, "tokens")
			delete(evidence, "tokenBudgetEach")
			stable := make([]any, len(rows))
			for i, row := range rows {
				stable[i] = row
				if fields, ok := row.(map[string]any); ok {
					clone := maps.Clone(fields)
					delete(clone, "elapsedMs")
					delete(clone, "tokens")
					if call.Name == agentToolName {
						delete(clone, "id")
					}
					stable[i] = clone
				}
			}
			evidence[field] = stable
			encoded, _ = marshalPlain(evidence)
		}
		return encoded
	}
	if call.Name == "ws_open" || call.Name == "ws_summary" {
		if ws, ok := obj["workspace"].(map[string]any); ok && ws["usedAt"] != nil {
			// Opening or inspecting a folder refreshes its last-use timestamp.
			// Retain its identity, actual contents and permissions.
			evidence := providerSafeToolContent(obj).(map[string]any)
			folder := maps.Clone(ws)
			delete(folder, "usedAt")
			evidence["workspace"] = folder
			encoded, _ = marshalPlain(evidence)
		}
		return encoded
	}
	auto, _ := obj["autoApproved"].(bool)
	localAudit := false
	if auto && obj["changeId"] != nil {
		for _, tool := range tools {
			if tool.Name == call.Name && tool.local != nil {
				localAudit = true
				break
			}
		}
	}
	if timing != "" && obj[timing] != nil || localAudit {
		evidence, _ := providerSafeToolContent(obj).(map[string]any)
		if timing != "" {
			delete(evidence, timing)
		}
		if localAudit {
			// The generated local audit ID changes on every auto/rule approval.
			// Keep it on the actual receipt and in the audit log.
			delete(evidence, "changeId")
		}
		encoded, _ = marshalPlain(evidence)
	}
	return encoded
}

func (p *toolProgress) record(key callKey, call providerToolCall, tools []MCPTool, result any, encoded []byte, success bool) {
	encoded = progressEvidence(call, tools, result, encoded)
	// A failed test or build is a completed tool invocation, but it did not
	// fix the project. Alternating it with the same file read can otherwise
	// erase the loop history on each failure. A real edit still resets it.
	obj, _ := result.(map[string]any)
	passed, verified := obj["passed"].(bool)
	failedCheck := (call.Name == "run_test" || call.Name == "run_build") && verified && !passed
	if success && !failedCheck && (changesReadScope(call.Name) || !readsOnly(tools, call.Name, call.Arguments)) {
		// A write or a real workspace switch requires fresh verification.
		// Reopening the same unchanged folder must not restart a read loop.
		last, found := p.seen[key]
		if call.Name != "ws_open" || !found || last.result != sha256.Sum256(encoded) {
			clear(p.seen)
			if found {
				p.seen[key] = last
			}
			p.warned = false
		}
	}
	polling := success && toolInFlight(call.Name, result)
	snapshot := call.Name == "host_diagnose" || call.Name == "host_metrics" || call.Name == "linux.host.info" ||
		call.Name == "panel_overview" || call.Name == "host_docker" ||
		call.Name == "host_query" && stringArgument(call.Arguments, "area") == "services" && stringArgument(call.Arguments, "action") == "status"
	p.observe(key, encoded, polling, success && snapshot)
}
