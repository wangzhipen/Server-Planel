package backupcenter

import (
	"context"
	"testing"
)

func waitingConfigPolicy(id, hostID string) Policy {
	return Policy{ID: id, Name: "config " + hostID, Source: Source{ID: HostConfigSourceID(hostID), Kind: SourceFiles, HostID: hostID, Name: "config", Path: "/etc"}, StorageID: "local", Schedule: "daily", RetentionCount: 7, MaxAgeDays: 7}
}

func TestAHostsFirstReportSettlesItsConfigurationBackup(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(root)
	service, ctx := NewService(repository, root, []string{root}, nil), context.Background()
	for _, policy := range []Policy{waitingConfigPolicy("linux", "host-linux"), waitingConfigPolicy("windows", "host-windows"), waitingConfigPolicy("other", "host-other")} {
		if err := repository.SavePolicy(ctx, policy); err != nil {
			t.Fatal(err)
		}
	}
	// Someone's own policy that is switched off is not touched, even on
	// the same host.
	mine := waitingConfigPolicy("mine", "host-linux")
	mine.Source.ID = "files-etc"
	if err := repository.SavePolicy(ctx, mine); err != nil {
		t.Fatal(err)
	}
	if did, err := service.HostReported(ctx, "host-linux", "Ubuntu"); err != nil || did != "enabled" {
		t.Fatalf("linux: %q %v", did, err)
	}
	if did, err := service.HostReported(ctx, "host-windows", "Microsoft Windows Server 2022 Datacenter"); err != nil || did != "removed" {
		t.Fatalf("windows: %q %v", did, err)
	}
	// Nothing waiting, or no system named yet: nothing happens.
	for _, args := range [][2]string{{"host-linux", "Ubuntu"}, {"host-none", "Debian"}, {"host-other", ""}} {
		if did, err := service.HostReported(ctx, args[0], args[1]); err != nil || did != "" {
			t.Fatalf("%v: %q %v", args, did, err)
		}
	}
	state := map[string]bool{}
	policies, _ := repository.ListPolicies(ctx)
	for _, policy := range policies {
		state[policy.ID] = policy.Enabled
	}
	if len(state) != 3 || !state["linux"] || state["mine"] || state["other"] {
		t.Fatalf("policies: %v", state)
	}
	if _, kept := state["windows"]; kept {
		t.Fatal("windows host kept an /etc backup")
	}
}

func TestHostConfigBackupFollowsTheHostsName(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(root)
	service, ctx := NewService(repository, root, []string{root}, nil), context.Background()
	old := waitingConfigPolicy("zh", "host-a")
	old.Name, old.Enabled = "old-name 系统配置每日备份（主机上线后开启）", true
	english := waitingConfigPolicy("en", "host-b")
	english.Name = "web configuration daily backup (starts once the host is online)"
	renamed := waitingConfigPolicy("mine", "host-a")
	renamed.Name = "etc of host a"
	for _, policy := range []Policy{old, english, renamed} {
		if err := repository.SavePolicy(ctx, policy); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := service.SyncHostConfigName(ctx, "host-a", "new-name"); err != nil || !changed {
		t.Fatalf("host-a: %v %v", changed, err)
	}
	if changed, err := service.SyncHostConfigName(ctx, "host-b", "web"); err != nil || changed {
		t.Fatalf("host-b is already right: %v %v", changed, err)
	}
	names := map[string]string{}
	policies, _ := repository.ListPolicies(ctx)
	for _, policy := range policies {
		names[policy.ID] = policy.Name
	}
	if names["zh"] != "new-name 系统配置每日备份" || names["en"] != english.Name || names["mine"] != "etc of host a" {
		t.Fatalf("names: %v", names)
	}
}
