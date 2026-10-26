package settings

import (
	"context"
	"strings"
	"testing"
)

func TestIgnoredFailedServicesPerHost(t *testing.T) {
	ctx := context.Background()
	service := NewService(&memoryStore{values: map[string]string{}})
	if list, err := service.SetIgnoredFailedService(ctx, "h1", "mariadb", true); err != nil || strings.Join(list, ",") != "mariadb" {
		t.Fatalf("list=%v err=%v", list, err)
	}
	_, _ = service.SetIgnoredFailedService(ctx, "h1", "cicd-tools-build", true)
	_, _ = service.SetIgnoredFailedService(ctx, "h2", "mysqld", true)
	if list, _ := service.SetIgnoredFailedService(ctx, "h1", "mariadb", false); strings.Join(list, ",") != "cicd-tools-build" {
		t.Fatalf("after removal %v", list)
	}
	all, _ := service.IgnoredFailedServices(ctx)
	if len(all) != 2 || all["h2"][0] != "mysqld" {
		t.Fatalf("all=%v", all)
	}
	if _, err := service.SetIgnoredFailedService(ctx, "h1", "bad name;rm", true); err == nil {
		t.Fatal("unsafe service name accepted")
	}
}
