package ai

import (
	"strings"
	"testing"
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
