package hostmeta

import (
	"context"
	"testing"
)

func TestHostMetadataGroupsAndTagsRoundTrip(t *testing.T) {
	service := NewService(nil)
	group, err := service.CreateGroup(context.Background(), "生产", "production hosts")
	if err != nil {
		t.Fatal(err)
	}
	tag, err := service.CreateTag(context.Background(), "web", "#2563eb")
	if err != nil {
		t.Fatal(err)
	}
	item, err := service.Set(context.Background(), "host-1", group.ID, []string{tag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if item.Group == nil || item.Group.ID != group.ID || len(item.Tags) != 1 || item.Tags[0].ID != tag.ID {
		t.Fatalf("metadata=%#v", item)
	}
	read, err := service.Get(context.Background(), "host-1")
	if err != nil || read.Group == nil || len(read.Tags) != 1 {
		t.Fatalf("read=%#v err=%v", read, err)
	}
}

func TestHostMetadataRejectsUnknownBinding(t *testing.T) {
	if _, err := NewService(nil).Set(context.Background(), "host-1", "missing", nil); err == nil {
		t.Fatal("unknown group accepted")
	}
}
