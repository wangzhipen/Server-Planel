package security

import (
	"context"
	"testing"
	"time"
)

// The policy page offers to go back to the version a host had before; host
// state kept only the latest result, so that version was lost (r391
// optimisation 11). A failed apply does not count as applied.
func TestPolicyHistoryNamesThePreviousAppliedVersion(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	at := time.Date(2026, 11, 15, 8, 0, 0, 0, time.UTC)
	set := func(version int, status string) {
		at = at.Add(time.Minute)
		if err := service.Store.SetPolicyHost(ctx, PolicyHostState{HostID: "h1", Kind: "ssh", Version: version, Status: status, AppliedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	previous := func() int {
		states, err := service.Store.PolicyHosts(ctx, "ssh")
		if err != nil || len(states) != 1 {
			t.Fatalf("states=%+v err=%v", states, err)
		}
		return states[0].PreviousVersion
	}
	// A row from before the history existed becomes its first entry.
	if _, err := service.Store.DB.ExecContext(ctx, `INSERT INTO security_policy_hosts (host_id,kind,version,status,message,applied_at) VALUES ('h1','ssh',1,'applied','',?)`, formatTime(at)); err != nil {
		t.Fatal(err)
	}
	set(2, "applied")
	if got := previous(); got != 1 {
		t.Fatalf("previous after v2 = %d, want 1", got)
	}
	set(3, "failed")
	if got := previous(); got != 0 {
		t.Fatalf("a failed host offers v%d", got)
	}
	set(3, "applied")
	if got := previous(); got != 2 {
		t.Fatalf("previous after v3 = %d, want 2", got)
	}
	set(2, "applied") // rolled back to v2: the one before is v3
	if got := previous(); got != 3 {
		t.Fatalf("previous after going back to v2 = %d, want 3", got)
	}
}

// The preview lists the settings the host already has next to the changes,
// so it shows the whole policy.
func TestPolicyUnchangedListsSettingsTheHostAlreadyHas(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	version, err := service.SaveSSHPolicy(ctx, DefaultSSHPolicy(), "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if got := service.PolicyUnchanged(ctx, "ssh", "h1", version.Version); len(got) != 0 {
		t.Fatalf("no report yet, got %+v", got)
	}
	directives := DefaultSSHPolicy().Directives()
	settings := map[string]string{}
	for key, value := range directives {
		settings[key] = value
	}
	settings["passwordauthentication"] = map[string]string{"yes": "no", "no": "yes"}[directives["passwordauthentication"]]
	if err := service.Store.SaveReport(ctx, "h1", "ssh", SSHReport{Settings: settings, Available: true}, service.now()); err != nil {
		t.Fatal(err)
	}
	changes, _, _ := service.PreviewSSHPolicy(ctx, "h1", version.Version)
	same := service.PolicyUnchanged(ctx, "ssh", "h1", version.Version)
	if len(changes) != 1 || changes[0].Setting != "PasswordAuthentication" || len(same) != len(sshDirectiveOrder)-1 {
		t.Fatalf("changes=%+v unchanged=%+v", changes, same)
	}
	for _, item := range same {
		if item.Setting == "PasswordAuthentication" || item.Current != item.Target {
			t.Fatalf("unchanged item %+v", item)
		}
	}
}
