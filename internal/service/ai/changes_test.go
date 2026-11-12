package ai

import (
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The model hears what the check found and whether the user can undo, so
// its answer does not claim more than happened.
func TestChangeNoteTellsTheModelTheCheckAndUndo(t *testing.T) {
	note := changeNote(map[string]any{"changeId": "0b5f3c2e-8f6a-4c1d-9a7e-1f2d3c4b5a69", "verified": false, "verification": "nginx：failed", "undo": map[string]any{"available": true, "summary": "stop nginx（x）"}, "hint": "不要自行再做修改去掩盖。"})
	for _, want := range []string{"改动后的检查：没有通过 nginx：failed", "一键撤销（stop nginx(x)）。变更编号：0b5f3c2e-8f6a-4c1d-9a7e-1f2d3c4b5a69", "不要自行再做修改"} {
		if !strings.Contains(note, want) {
			t.Fatalf("note %q lacks %q", note, want)
		}
	}
	if note := changeNote(map[string]any{"undo": map[string]any{"available": false, "reason": "删除不能撤销"}}); !strings.Contains(note, "这次修改不能一键撤销：删除不能撤销") {
		t.Fatalf("permanent change note: %q", note)
	}
	if changeNote(nil) != "" {
		t.Fatal("a read had a change note")
	}
}

// A page on a host the user cannot reach never reaches the model.
func TestPageContextFromAnotherHostIsDropped(t *testing.T) {
	service := NewService(nil, nil, onlyHosts{"h1": true})
	actor := hosts.User{ID: "u1", Role: "operator"}
	page := service.checkedPage(actor, &core.PageContext{Route: "/hosts/h2/docker", HostID: "h2", Object: &core.PageObject{Type: "container", Name: "db"}})
	if page == nil || page.HostID != "" || page.Object != nil || page.Route == "" {
		t.Fatalf("another host's page kept: %+v", page)
	}
	if page := service.checkedPage(actor, &core.PageContext{HostID: "h1", Object: &core.PageObject{Type: "container", Name: "web"}}); page == nil || page.Object == nil || page.HostID != "h1" {
		t.Fatalf("own host's page dropped: %+v", page)
	}
}
