package ai

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

func newTestService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return NewService(db, Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true}), db
}

func TestCleanProjectPath(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../x", "a/../../x", "/etc/passwd", "C:/x", "a\nb", "a$(b)", "`x`"} {
		if clean, err := CleanProjectPath(bad); err == nil {
			t.Errorf("%q passed as %q", bad, clean)
		}
	}
	for value, want := range map[string]string{"index.html": "index.html", "src/app.js": "src/app.js", `css\a.css`: "css/a.css", "./a//b.txt": "a/b.txt", "页面/首页.html": "页面/首页.html"} {
		if clean, err := CleanProjectPath(value); err != nil || clean != want {
			t.Errorf("%q: %q %v", value, clean, err)
		}
	}
}

func TestProjectChanges(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()
	project, err := service.ProjectApply(ctx, "u1", "我的 站点", "站点", []ProjectChange{
		{Path: "index.html", Content: "<h1>a</h1>"},
		{Path: "src/app.js", Content: "one("},
		{Path: "src/app.js", Content: ");", Append: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if project.Name != "我的-站点" || project.Title != "站点" || len(project.Files) != 2 || project.Size != len("<h1>a</h1>")+len("one();") || project.Files[0].Content != "" {
		t.Fatalf("%+v", project)
	}
	// One bad change leaves everything as it was.
	if _, err := service.ProjectApply(ctx, "u1", "我的 站点", "", []ProjectChange{{Path: "index.html", Content: "changed"}, {Path: "../x", Content: "y"}}); err == nil {
		t.Fatal("a path out of the project passed")
	}
	if _, err := service.ProjectApply(ctx, "u1", "我的 站点", "", []ProjectChange{{Path: "index.html", Old: "<h1>a</h1>", New: "<h1>b</h1>"}, {Path: "src/app.js", Delete: true}}); err != nil {
		t.Fatal(err)
	}
	full, err := service.Project(ctx, "u1", "我的-站点", true)
	if err != nil || len(full.Files) != 1 || full.Files[0].Content != "<h1>b</h1>" {
		t.Fatalf("%+v %v", full, err)
	}
	if _, err := service.ProjectApply(ctx, "u1", "我的-站点", "", []ProjectChange{{Path: "index.html", Old: "nothing", New: "x"}}); err == nil {
		t.Fatal("a replacement of absent text passed")
	}
	// Another user sees nothing of it, by id or by name, and their same name is theirs.
	if _, err := service.Project(ctx, "u2", full.ID, true); err != ErrProjectNotFound {
		t.Fatalf("another user: %v", err)
	}
	other, err := service.ProjectApply(ctx, "u2", "我的-站点", "", []ProjectChange{{Path: "a.txt", Content: "x"}})
	if err != nil || other.ID == full.ID {
		t.Fatalf("%+v %v", other, err)
	}
	if _, err := service.ProjectApply(ctx, "u1", "big", "", []ProjectChange{{Path: "a.txt", Content: strings.Repeat("x", maxProjectFileBytes+1)}}); err == nil {
		t.Fatal("an oversized file passed")
	}
	if _, err := service.Project(ctx, "u1", "big", false); err != ErrProjectNotFound {
		t.Fatalf("a refused new project stayed: %v", err)
	}
}

func TestOldProjectsGoFirst(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()
	first, err := service.ProjectApply(ctx, "u1", "p-first", "", []ProjectChange{{Path: "a", Content: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.db.ExecContext(ctx, `UPDATE ai_projects SET updated_at='2000-01-01T00:00:00Z' WHERE id=?`, first.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxProjectsPerUser; i++ {
		if _, err := service.ProjectApply(ctx, "u1", "p-"+strings.Repeat("n", i+1), "", []ProjectChange{{Path: "a", Content: "x"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.Project(ctx, "u1", first.ID, false); err != ErrProjectNotFound {
		t.Fatalf("the oldest project stayed: %v", err)
	}
}

func TestOutputLimitLearnsTheCeiling(t *testing.T) {
	payload := map[string]any{"max_tokens": 16384}
	if lowerOutputLimit(payload, "m-unrelated", "invalid api key 12345") {
		t.Fatal("an unrelated error lowered the limit")
	}
	body := `{"error":{"message":"Invalid max_tokens value, the valid range of max_tokens is [1, 8192]"}}`
	if !lowerOutputLimit(payload, "vendor/m-range", body) || payload["max_tokens"] != 8192 {
		t.Fatalf("%v", payload)
	}
	next := map[string]any{"max_tokens": 16384}
	capOutputLimit(next, "m-range")
	if next["max_tokens"] != 8192 {
		t.Fatalf("not remembered: %v", next)
	}
	halved := map[string]any{"max_completion_tokens": 32768}
	if !lowerOutputLimit(halved, "m-halve", "max_completion_tokens is too large") || halved["max_completion_tokens"] != 16384 {
		t.Fatalf("%v", halved)
	}
	floor := map[string]any{"max_tokens": 1024}
	if lowerOutputLimit(floor, "m-floor", "max_tokens too large") {
		t.Fatal("went below any useful size")
	}
}

func TestChatKeepsTheModelsTemperature(t *testing.T) {
	payload := map[string]any{}
	applyChatPayload(payload, "gpt-4o", ModeStandard)
	if _, set := payload["temperature"]; set || payload["max_tokens"] != 8192 {
		t.Fatalf("%v", payload)
	}
}

func TestPromptIsNotOnlyOperations(t *testing.T) {
	prompt := agentSystemPrompt()
	for _, want := range []string{"通用 AI 助手", "web_search", "project_write", "project_deploy", "不限于服务器"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "你是\"服务器运维面板\"的 AI 运维助手") {
		t.Error("the old identity is still there")
	}
}

// Audit F-06: projects are found by title too, and a write that pushes the
// oldest projects out says which.
func TestProjectFoundByTitleAndPruneIsReported(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()
	if err := EnsureExtensionSchema(ctx, service.db); err != nil {
		t.Fatal(err)
	}
	service.SetExtensionsReady(true)
	first, err := service.ProjectApply(ctx, "u1", "report-1", "审计报告", []ProjectChange{{Path: "a.md", Content: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	found, err := service.Project(ctx, "u1", "审计报告", false)
	if err != nil || found.ID != first.ID {
		t.Fatalf("by title: %+v %v", found, err)
	}
	if _, err := service.Project(ctx, "u2", "审计报告", false); err != ErrProjectNotFound {
		t.Fatalf("another user's title: %v", err)
	}
	var last Project
	for i := 2; i <= maxProjectsPerUser+1; i++ {
		if last, err = service.ProjectApply(ctx, "u1", fmt.Sprintf("report-%d", i), "", []ProjectChange{{Path: "a.md", Content: "a"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(last.Pruned) != 1 {
		t.Fatalf("pruned %v", last.Pruned)
	}
	list, err := service.ProjectSummaries(ctx, "u1", 0)
	if err != nil || len(list) != maxProjectsPerUser {
		t.Fatalf("%d %v", len(list), err)
	}
}

// The project just written is never the one pruned, even when the others
// sort ahead of it (times are stored to the second, so they often tie).
func TestPruneNeverRemovesTheProjectJustWritten(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()
	if err := EnsureExtensionSchema(ctx, service.db); err != nil {
		t.Fatal(err)
	}
	service.SetExtensionsReady(true)
	for i := 1; i <= maxProjectsPerUser; i++ {
		if _, err := service.ProjectApply(ctx, "u1", fmt.Sprintf("old-%d", i), "", []ProjectChange{{Path: "a.md", Content: "a"}}); err != nil {
			t.Fatal(err)
		}
	}
	// Every older project now sorts ahead of the new one.
	if _, err := service.db.ExecContext(ctx, `UPDATE ai_projects SET updated_at='2999-01-01T00:00:00Z' WHERE user_id='u1'`); err != nil {
		t.Fatal(err)
	}
	written, err := service.ProjectApply(ctx, "u1", "newest", "", []ProjectChange{{Path: "a.md", Content: "a"}})
	if err != nil {
		t.Fatalf("the project just written was pruned: %v", err)
	}
	if written.Name != "newest" || len(written.Pruned) != 1 || written.Pruned[0] == "newest" {
		t.Fatalf("%+v", written)
	}
}
