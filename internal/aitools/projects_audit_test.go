package aitools

import (
	"context"
	"fmt"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Audit F-06: a saved report is read back by its id on save, can be found
// again by its id, name or title, and a miss lists what exists.
func TestProjectWriteVerifiesAndProjectReadFindsByTitle(t *testing.T) {
	ctx := context.Background()
	deps := &Deps{AI: backendService(t)}
	write := func(args map[string]any) map[string]any {
		t.Helper()
		result, err := deps.projectWrite(ctx, ai.LocalCall{UserID: "u1", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)
	}
	saved := write(map[string]any{"project": "panel-call-audit-20261204", "title": "AI助手与面板调用完整审计报告", "files": []any{
		map[string]any{"path": "README.md", "content": "# 报告\n"},
		map[string]any{"path": "coverage.csv", "content": "module,status\n"},
		map[string]any{"path": "coverage.csv", "content": "hosts,ok\n", "append": true},
	}})
	id, _ := saved["projectId"].(string)
	if saved["verified"] != true || id == "" || fmt.Sprint(saved["readWith"]) == "" {
		t.Fatalf("write was not verified: %v", saved)
	}
	for _, name := range []string{id, "panel-call-audit-20261204", "AI助手与面板调用完整审计报告"} {
		result, err := deps.projectRead(ctx, ai.LocalCall{UserID: "u1", Arguments: map[string]any{"project": name, "path": "coverage.csv"}})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if content := result.(map[string]any)["content"]; content != "module,status\nhosts,ok\n" {
			t.Fatalf("%s: %q", name, content)
		}
	}
	miss, err := deps.projectRead(ctx, ai.LocalCall{UserID: "u1", Arguments: map[string]any{"project": "面板调用审计（旧名）"}})
	if err != nil {
		t.Fatal(err)
	}
	result := miss.(map[string]any)
	projects, _ := result["projects"].([]map[string]any)
	if result["found"] != false || len(projects) != 1 || projects[0]["projectId"] != id {
		t.Fatalf("a miss should list the projects: %v", result)
	}
	// Another user's project is never offered.
	other, _ := deps.projectRead(ctx, ai.LocalCall{UserID: "u2", Arguments: map[string]any{"project": id}})
	if listed, _ := other.(map[string]any)["projects"].([]map[string]any); len(listed) != 0 {
		t.Fatalf("u2 sees %v", listed)
	}
}

func TestVerifyProjectWriteReportsMismatches(t *testing.T) {
	project := ai.Project{Files: []ai.ProjectFile{{Path: "a.md", Content: "old"}, {Path: "gone.md", Content: "x"}}}
	ok, mismatches := verifyProjectWrite([]ai.ProjectChange{{Path: "a.md", Content: "new"}, {Path: "gone.md", Delete: true}, {Path: "b.md", Content: "b"}}, project)
	if ok || len(mismatches) != 3 {
		t.Fatalf("%v %v", ok, mismatches)
	}
}
