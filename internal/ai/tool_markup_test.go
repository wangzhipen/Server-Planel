package ai

import (
	"strings"
	"testing"
)

const dsmlSample = `<｜｜DSML｜｜ calls>
<｜｜DSML｜｜ invoke name="config_read">
<｜｜DSML｜｜ parameter name="path" string="true">/tmp/sp-ai-test/hello.conf</｜｜DSML｜｜ parameter>
<｜｜DSML｜｜ parameter name="limit" string="false">20</｜｜DSML｜｜ parameter>
</｜｜DSML｜｜ invoke>
</｜｜DSML｜｜ calls>`

func TestParseToolMarkupReadsDSML(t *testing.T) {
	calls := parseToolMarkup(dsmlSample)
	if len(calls) != 1 || calls[0].Name != "config_read" {
		t.Fatalf("calls: %+v", calls)
	}
	if calls[0].Arguments["path"] != "/tmp/sp-ai-test/hello.conf" || calls[0].Arguments["limit"] != float64(20) {
		t.Fatalf("arguments: %+v", calls[0].Arguments)
	}
}

func TestParseToolMarkupReadsOtherForms(t *testing.T) {
	calls := parseToolMarkup("<tool_call>{\"name\":\"host_exec\",\"arguments\":{\"command\":\"df\"}}</tool_call>")
	if len(calls) != 1 || calls[0].Name != "host_exec" || calls[0].Arguments["command"] != "df" {
		t.Fatalf("json form: %+v", calls)
	}
	calls = parseToolMarkup("<｜tool▁call▁begin｜>function<｜tool▁sep｜>host_query\n```json\n{\"q\":1}\n```<｜tool▁call▁end｜>")
	if len(calls) != 1 || calls[0].Name != "host_query" {
		t.Fatalf("separator form: %+v", calls)
	}
}

func TestMarkupHoldKeepsMarkupOffScreenAcrossChunks(t *testing.T) {
	hold := markupHold{}
	visible := ""
	text := "好的。" + dsmlSample
	for _, r := range text {
		visible += hold.Write(string(r))
	}
	visible += hold.Flush()
	if visible != "好的。" {
		t.Fatalf("visible: %q", visible)
	}
	if len(parseToolMarkup(hold.Captured())) != 1 {
		t.Fatalf("captured: %q", hold.Captured())
	}
}

func TestMarkupHoldLeavesOrdinaryTextAlone(t *testing.T) {
	hold := markupHold{}
	text := "比较 a<b 的结果，<html> 标签和 <|x 都照常显示"
	visible := ""
	for _, r := range text {
		visible += hold.Write(string(r))
	}
	visible += hold.Flush()
	if visible != text || hold.Captured() != "" {
		t.Fatalf("visible %q captured %q", visible, hold.Captured())
	}
}

func TestApplyToolMarkupProducesValidCalls(t *testing.T) {
	decoded := map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": dsmlSample}}}}
	applyToolMarkup(decoded, dsmlSample, 2)
	content, calls, err := validatedProviderToolCalls(decoded)
	if err != nil || len(calls) != 1 || calls[0].ID == "" {
		t.Fatalf("calls %+v err %v", calls, err)
	}
	if stripToolMarkup("前文"+content) != "前文" {
		t.Fatalf("strip: %q", stripToolMarkup("前文"+content))
	}
}

func TestSplitToolsKeepsEverydayAndDefersTheRest(t *testing.T) {
	tools := []MCPTool{}
	for name := range everydayTools {
		tools = append(tools, MCPTool{Name: name})
	}
	tools = append(tools, MCPTool{Name: "security_scan", Description: "安全扫描"}, MCPTool{Name: "k8s_apply", Description: "应用 K8s 清单"})
	everyday, deferred := splitTools(tools)
	if len(everyday) != len(everydayTools) || len(deferred) != 2 {
		t.Fatalf("everyday %d deferred %d", len(everyday), len(deferred))
	}
	definition := findToolsDefinition(deferred)
	description := definition["function"].(map[string]any)["description"].(string)
	if !strings.Contains(description, "security") || !strings.Contains(description, "k8s") {
		t.Fatalf("description: %s", description)
	}
	loaded := map[string]bool{}
	result, added := findToolsResult(deferred, loaded, "安全")
	if len(added) != 1 || added[0].Name != "security_scan" || !strings.Contains(result, "security_scan") {
		t.Fatalf("find: %s %+v", result, added)
	}
	if _, again := findToolsResult(deferred, loaded, "security"); len(again) != 0 {
		t.Fatalf("a loaded tool is not added twice: %+v", again)
	}
}

func TestAutoApprovedNeverCoversL3(t *testing.T) {
	if autoApproved(ChatRequest{}, "L2") {
		t.Fatal("confirming every change is the default")
	}
	if !autoApproved(ChatRequest{Autonomy: "auto"}, "L2") {
		t.Fatal("auto covers L2")
	}
	if autoApproved(ChatRequest{Autonomy: "auto"}, "L3") || autoApproved(ChatRequest{Autonomy: "auto"}, " l3 ") {
		t.Fatal("L3 always waits for the user")
	}
}
