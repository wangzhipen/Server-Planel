package ai

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBoundedBatchPreservesLastState(t *testing.T) {
	steps := []any{}
	for i := 1; i <= 20; i++ {
		status := "success"
		if i == 19 {
			status = "failed"
		} else if i == 20 {
			status = "skipped"
		}
		steps = append(steps, map[string]any{"step": i, "operation": "hostgroups.update", "status": status, "pending": i == 19, "result": strings.Repeat("detail", 600)})
	}
	raw := boundedResultText(map[string]any{"steps": steps})
	var body struct{ Steps []map[string]any }
	if len(raw) > 6000 || json.Unmarshal([]byte(raw), &body) != nil || len(body.Steps) != 20 || body.Steps[19]["status"] != "skipped" || body.Steps[18]["status"] != "failed" || body.Steps[18]["pending"] != true {
		t.Fatal(raw)
	}
}
