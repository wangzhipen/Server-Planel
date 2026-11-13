package aiauto

import (
	"strings"
	"testing"
)

func TestFindingsKeepOnlyPanelLinks(t *testing.T) {
	content := "巡检完成\n" + "```json\n" + `{"summary":"两处问题","findings":[
{"title":"web01 磁盘 92%","severity":"critical","hostId":"h1","evidence":"/ 92%","fix":"清理日志","link":"/hosts/h1/storage"},
{"title":"外链","severity":"bad","link":"https://evil.example/x"},
{"title":"协议相对","link":"//evil.example"},
{"title":"脚本","link":"javascript:alert(1)"},
{"title":"上跳","link":"/hosts/../../etc"},
{"title":"","link":"/alerts"},
{"title":"备份","severity":"info","link":"/backups?tab=policies"}
]}` + "\n```"
	findings := findingsFrom(content)
	if len(findings) != 6 {
		t.Fatalf("want 6 titled findings, got %d: %+v", len(findings), findings)
	}
	if findings[0].Link != "/hosts/h1/storage" || findings[0].Severity != "critical" || findings[0].HostID != "h1" {
		t.Fatalf("first: %+v", findings[0])
	}
	for _, item := range findings[1:5] {
		if item.Link != "" {
			t.Fatalf("%q kept a link that leaves the panel: %q", item.Title, item.Link)
		}
	}
	if findings[1].Severity != "warning" {
		t.Fatalf("unknown severity: %q", findings[1].Severity)
	}
	if findings[5].Link != "/backups?tab=policies" {
		t.Fatalf("query kept: %q", findings[5].Link)
	}
	if findingsFrom("no block") != nil || len(findingsFrom("```json\n{\"summary\":\"ok\"}\n```")) != 0 {
		t.Fatal("no findings expected")
	}
	many := "```json\n{\"findings\":[" + strings.TrimSuffix(strings.Repeat(`{"title":"x"},`, 40), ",") + "]}\n```"
	if len(findingsFrom(many)) != maxFindings {
		t.Fatal("findings are capped")
	}
	if !strings.Contains(taskSuffixFor(AutonomyReadOnly), "findings") || !strings.Contains(inspectionPrompt, "findings") {
		t.Fatal("prompts must ask for findings")
	}
}
