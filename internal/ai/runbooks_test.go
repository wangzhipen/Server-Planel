package ai

import (
	"context"
	"testing"
)

func TestRunbooksKeepIDsAndUpdateByName(t *testing.T) {
	ctx := context.Background()
	service := NewService(streamTestDB(t), Config{})
	saved, err := service.SetRunbooks(ctx, []Runbook{{Name: " 磁盘 ", Steps: "1. df -h"}, {Name: "empty"}})
	if err != nil || len(saved) != 1 || saved[0].ID == "" || saved[0].Name != "磁盘" {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	id := saved[0].ID
	updated, err := service.SaveRunbook(ctx, Runbook{Name: "磁盘", Steps: "1. df -h\n2. du"})
	if err != nil || updated.ID != id || updated.Steps != "1. df -h\n2. du" {
		t.Fatalf("same name updates in place: %v %v", updated, err)
	}
	if _, err := service.SaveRunbook(ctx, Runbook{Name: "nginx 502", Steps: "1. error.log"}); err != nil {
		t.Fatal(err)
	}
	if got := service.Runbooks(ctx); len(got) != 2 || got[0].ID != id {
		t.Fatalf("runbooks = %v", got)
	}
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return nil })
	tools := service.toolset(ctx, "u1", "admin", "", "")
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if !names["runbook_list"] || !names["runbook_save"] || !names[planToolName] {
		t.Fatalf("tools = %v", names)
	}
}
