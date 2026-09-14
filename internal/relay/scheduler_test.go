package relay

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWeightedPriorityQueueServesControlBeforeBulkAndNeverStarves(t *testing.T) {
	q := NewWeightedPriorityQueue(32)
	closed := make(chan struct{})
	for i := 0; i < 10; i++ {
		payload, _ := json.Marshal(map[string]any{"type": "data", "purpose": "transfer", "n": i})
		if !q.Enqueue(3, payload) {
			t.Fatal("bulk enqueue rejected")
		}
	}
	control, _ := json.Marshal(map[string]string{"type": "input", "purpose": "shell"})
	if !q.Enqueue(0, control) {
		t.Fatal("control enqueue rejected")
	}
	first, err := q.Receive(context.Background(), closed)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(first, &got)
	if got["type"] != "input" {
		t.Fatalf("first frame=%v", got)
	}
	seenBulk := false
	for i := 0; i < 9; i++ {
		next, err := q.Receive(context.Background(), closed)
		if err != nil {
			t.Fatal(err)
		}
		var item map[string]any
		_ = json.Unmarshal(next, &item)
		if item["purpose"] == "transfer" {
			seenBulk = true
		}
	}
	if !seenBulk {
		t.Fatal("bulk traffic starved")
	}
}
