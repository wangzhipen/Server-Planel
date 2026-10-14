package inventory

import (
	"context"
	"testing"
	"time"
)

func TestServiceReplacesInventoryWithoutDuplicateKeys(t *testing.T) {
	store := NewMemoryStore()
	service := NewService(store)
	service.now = func() time.Time { return time.Date(2026, 8, 22, 0, 0, 0, 0, time.UTC) }
	if err := service.Replace(context.Background(), "host-1", []Item{{Category: "system", Key: "hostname", Value: "linux-1"}}); err != nil {
		t.Fatal(err)
	}
	items, err := service.List(context.Background(), "host-1")
	if err != nil || len(items) != 1 || items[0].Value != "linux-1" || items[0].UpdatedAt.IsZero() {
		t.Fatalf("items=%#v err=%v", items, err)
	}
	if err := service.Replace(context.Background(), "host-1", []Item{{Category: "system", Key: "hostname", Value: "linux-2"}, {Category: "cpu", Key: "cores", Value: "4"}}); err != nil {
		t.Fatal(err)
	}
	items, _ = service.List(context.Background(), "host-1")
	if len(items) != 2 {
		t.Fatalf("replace should remove stale items: %#v", items)
	}
	if err := service.Replace(context.Background(), "host-1", []Item{{Category: "system", Key: "hostname", Value: "a"}, {Category: "system", Key: "hostname", Value: "b"}}); err != nil {
		t.Fatalf("duplicate key error=%v", err)
	}
	items, _ = service.List(context.Background(), "host-1")
	if len(items) != 1 || items[0].Value != "b" {
		t.Fatalf("a repeated key keeps the last value: %#v", items)
	}
}
