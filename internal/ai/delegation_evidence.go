package ai

import (
	"encoding/json"
	"strings"
)

// The inputs here have already passed through mcp.FilterSensitive. Only
// shorten free text. A clipped host, workspace or change argument could
// direct a later action to the wrong target.
func delegationRows(data map[string]any) (kind, id string, rows []any) {
	if data["statusCounts"] == nil || data["tokenBudgetEach"] == nil {
		return
	}
	if list, ok := data["agents"].([]any); ok {
		return "agents", "id", list
	}
	if list, ok := data["hosts"].([]any); ok {
		return "hosts", "hostId", list
	}
	return
}

func delegationSize(value any) int {
	buf, _ := marshalPlain(value)
	return len(buf)
}

// Keep identities and errors ahead of findings. Charge the JSON field name,
// quotes and escaping against the same byte limit as the wire format.
func addDelegationText(dst, src map[string]any, key string, room int) int {
	value, _ := src[key].(string)
	if value == "" || room <= len(key)+6 {
		return 0
	}
	available := room - len(key) - 6
	for available > 0 {
		prefix := clipText(value, available)
		if prefix == "" {
			break
		}
		size := delegationSize(prefix) + len(key) + 4
		if size <= room {
			dst[key] = prefix
			return size
		}
		available = len(prefix) * (room - len(key) - 6) / (size - len(key) - 6)
	}
	return 0
}

func boundedDelegation(data map[string]any, limit int) (any, bool) {
	kind, id, rows := delegationRows(data)
	if len(rows) == 0 || len(rows) > fanoutMaxTargets {
		return nil, false
	}
	out := map[string]any{"statusCounts": data["statusCounts"], "total": data["total"], "tokens": data["tokens"], "tokenBudgetEach": data["tokenBudgetEach"], "truncated": true, "complete": false}
	note := "摘要已缩短。只核对缺失的证据，勿重复派发整批。"
	text := "summary"
	if kind == "agents" {
		note += "已返回的结论仍需核对实际差异和测试。"
		text = "answer"
	} else {
		note += "建议尚未执行，不可推测省略的参数。"
	}
	out["note"] = note
	filtered := make([]map[string]any, len(rows))
	for i, v := range rows {
		row, ok := v.(map[string]any)
		if !ok || row[id] == nil || row["status"] == nil {
			return nil, false
		}
		dst := map[string]any{id: row[id], "status": row["status"], "tokens": row["tokens"], "truncated": true}
		if kind == "agents" {
			dst["agent"], dst["elapsedMs"] = row["agent"], row["elapsedMs"]
			if tree, ok := row["worktree"].(map[string]any); ok {
				dst["worktree"] = map[string]any{"workspaceId": tree["workspaceId"], "branch": tree["branch"]}
			}
		} else if row["issues"] == true {
			dst["issues"] = true
		}
		if changes, _ := row["proposedChanges"].([]any); len(changes) > 0 {
			dst["omittedChanges"] = len(changes)
		}
		filtered[i] = dst
	}
	out[kind] = filtered
	room := limit - delegationSize(out)
	if room < 0 {
		return delegationSummary(data, limit), true
	}

	errors := 0
	for _, v := range rows {
		if err, _ := v.(map[string]any)["error"].(string); err != "" {
			errors++
		}
	}
	for i, v := range rows {
		row := v.(map[string]any)
		if err, _ := row["error"].(string); err != "" {
			room -= addDelegationText(filtered[i], row, "error", min(512, room/errors))
			errors--
		}
	}
	for i, v := range rows {
		row := v.(map[string]any)
		if kind == "agents" {
			room -= addDelegationText(filtered[i], row, "title", min(144, room/(len(rows)-i)/2))
		}
	}
	// Keep proposals whole when there is room after reserving a short
	// finding for each host. Never convert partial arguments into a plan.
	for i, v := range rows {
		changes, _ := v.(map[string]any)["proposedChanges"].([]any)
		if len(changes) == 0 {
			continue
		}
		dst := filtered[i]
		var kept []any
		for _, change := range changes {
			size := delegationSize(change) + 1
			if len(kept) == 0 {
				size += len("proposedChanges") + 5
			}
			if size > room-48*len(rows) {
				continue
			}
			room -= size
			kept = append(kept, change)
		}
		if len(kept) > 0 {
			dst["proposedChanges"] = kept
			if len(kept) == len(changes) {
				delete(dst, "omittedChanges")
			} else {
				dst["omittedChanges"] = len(changes) - len(kept)
			}
		}
	}
	for i, v := range rows {
		room -= addDelegationText(filtered[i], v.(map[string]any), text, room/(len(rows)-i))
	}
	return out, true
}

// Later context compaction still needs the batch counts and, when they fit,
// the specific failures. A JSON prefix loses the last host and encourages
// repeating a whole fan-out. Keep this summary stable across compactions.
func delegationSummary(data map[string]any, limit int) map[string]any {
	out := map[string]any{"statusCounts": data["statusCounts"], "total": data["total"], "complete": false, "compacted": true}
	kind, id, rows := delegationRows(data)
	if kind == "" {
		kind, _ = data["batch"].(string)
	}
	out["batch"] = kind
	if delegationSize(out) > limit {
		delete(out, "total")
		delete(out, "compacted")
		if delegationSize(out) > limit {
			return map[string]any{"complete": false}
		}
	}
	targets, _ := data["attention"].([]any)
	for _, v := range rows {
		row, _ := v.(map[string]any)
		if row[id] != nil && row["status"] != "done" && row["status"] != "ok" {
			targets = append(targets, map[string]any{id: row[id], "status": row["status"]})
		}
	}
	room := limit - delegationSize(out) - len(`,"attention":[]`)
	var selected []any
	for _, v := range targets {
		size := delegationSize(v) + 1
		if size <= room {
			selected = append(selected, v)
			room -= size
		}
	}
	if len(selected) > 0 {
		out["attention"] = selected
	}
	return out
}

func compactDelegation(content string, limit int) (string, bool) {
	if !strings.Contains(content, `"statusCounts"`) {
		return "", false
	}
	var data map[string]any
	if json.Unmarshal([]byte(content), &data) != nil || data["statusCounts"] == nil {
		return "", false
	}
	if kind, _, _ := delegationRows(data); kind == "" && data["batch"] != "hosts" && data["batch"] != "agents" {
		return "", false
	}
	encoded, _ := marshalPlain(delegationSummary(data, limit))
	return string(encoded), true
}
