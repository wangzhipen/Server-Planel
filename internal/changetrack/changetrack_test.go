package changetrack

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	_ "modernc.org/sqlite"
)

var found = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

func request(id, method, path string, minutesBefore int) Event {
	return Event{ID: id, UserID: "u1", Role: "admin", Action: "api.v8.request", HostID: "h1", Target: path, Outcome: "success", Message: method + " " + path, CreatedAt: found.Add(-time.Duration(minutesBefore) * time.Minute)}
}

func change(category, key, kind string) inventory.Change {
	return inventory.Change{HostID: "h1", Category: category, Key: key, Kind: kind, After: "x"}
}

func TestPanelOperationsAreAttributedAndDirectChangesAreOutside(t *testing.T) {
	events := []Event{
		request("a-file", "POST", "/api/v8/hosts/h1/files/write", 3),
		request("a-svc", "POST", "/api/v8/hosts/h1/services/nginx/restart", 4),
		request("a-fw", "POST", "/api/v8/hosts/h1/firewall/rules", 5),
		request("a-sw", "POST", "/api/v8/software/h1/install", 6),
		{ID: "a-ai", UserID: "u1", Action: "ai.host_exec", HostID: "h1", Target: "useradd deploy", Outcome: "success", CreatedAt: found.Add(-2 * time.Minute)},
		request("a-read", "GET", "/api/v8/hosts/h1/users", 1),
		request("a-old", "POST", "/api/v8/hosts/h1/cron/jobs", 30),
		{ID: "a-failed", Action: "api.v8.request", Target: "/api/v8/hosts/h1/docker/containers", Message: "POST /api/v8/hosts/h1/docker/containers → 500", Outcome: "failed", CreatedAt: found.Add(-time.Minute)},
	}
	changes := []inventory.Change{
		change("config", "/etc/nginx/nginx.conf", "changed"),
		change("unit", "nginx.service", "changed"),
		change("firewall", "iptables", "changed"),
		change("software", "redis", "added"),
		change("account", "user:deploy", "added"),
		change("cron", "/etc/cron.d/backup", "changed"),
		change("container", "web", "added"),
	}
	out := Attribute(changes, nil, events, nil, ProfilePersonal, found)
	want := map[string]string{"/etc/nginx/nginx.conf": "a-file", "nginx.service": "a-svc", "iptables": "a-fw", "redis": "a-sw", "user:deploy": "a-ai"}
	for _, item := range out {
		if audit, ok := want[item.Key]; ok {
			if item.Source != SourcePanel || item.AuditID != audit {
				t.Errorf("%s: source %q audit %q, want panel %s", item.Key, item.Source, item.AuditID, audit)
			}
			continue
		}
		// Too old, a read and a failed request explain nothing.
		if item.Source != SourceOutside {
			t.Errorf("%s: source %q, want outside", item.Key, item.Source)
		}
	}
	if out[4].ActorKind != ActorAI || out[0].ActorKind != ActorPerson {
		t.Fatalf("actors: %s %s", out[4].ActorKind, out[0].ActorKind)
	}
	viaAI := request("v", "POST", "/api/v8/hosts/h1/services/redis/start", 1)
	viaAI.Message += " · via AI"
	if kind, _ := ActorOf(viaAI); kind != ActorAI {
		t.Fatalf("a request the AI made through the panel API is by %s", kind)
	}
}

func TestNamedObjectWinsOverAnyOperation(t *testing.T) {
	events := []Event{
		request("other", "POST", "/api/v8/hosts/h1/services/redis/restart", 1),
		request("named", "POST", "/api/v8/hosts/h1/services/nginx/restart", 5),
	}
	matched, ok := Match(change("unit", "nginx.service", "changed"), events, found)
	if !ok || matched.ID != "named" {
		t.Fatalf("matched %q", matched.ID)
	}
}

func TestAutomaticUpdatesAreSystemAndOutsideChangesCarryTheLoginHint(t *testing.T) {
	items := []inventory.Item{
		{Category: inventory.StateCategory, Key: "unit", Value: `{"unattended-upgrades.service":"enabled running"}`},
		{Category: inventory.StateCategory, Key: "sessions", Value: `["ann@203.0.113.9"]`},
	}
	out := Attribute([]inventory.Change{change("software", "openssl", "changed"), change("package", "manager", "changed"), change("config", "/etc/ssh/sshd_config", "changed")}, items, nil, nil, ProfilePersonal, found)
	if out[0].Source != SourceSystem || out[1].Source != SourceSystem {
		t.Fatalf("automatic updates: %+v", out[:2])
	}
	if out[2].Source != SourceOutside || out[2].Hint != "ann@203.0.113.9" || !out[2].Sensitive {
		t.Fatalf("sshd change: %+v", out[2])
	}
	out = Attribute([]inventory.Change{change("software", "openssl", "changed")}, nil, nil, nil, ProfilePersonal, found)
	if out[0].Source != SourceOutside {
		t.Fatal("a package change without automatic updates is not the system's")
	}
}

func TestSensitiveDependsOnTheProfile(t *testing.T) {
	cases := []struct {
		change   inventory.Change
		personal bool
		studio   bool
	}{
		{change("account", "key:root:SHA256:abc", "added"), true, true},
		{change("account", "sudo:ann", "added"), false, true},
		{change("firewall", "nftables", "changed"), true, true},
		{change("config", "/etc/ssh/sshd_config.d/10.conf", "changed"), true, true},
		{change("config", "/etc/sudoers.d/ann", "added"), false, true},
		{change("config", "/etc/nginx/nginx.conf", "changed"), false, false},
		{change("listen", "tcp:0.0.0.0:8080", "added"), false, true},
		{change("listen", "tcp:127.0.0.1:8080", "added"), false, false},
		{change("listen", "tcp:0.0.0.0:8080", "removed"), false, false},
		{inventory.Change{Category: "unit", Key: "evil.service", Kind: "added", After: "enabled running"}, false, true},
		{change("cron", "/etc/cron.d/x", "added"), false, true},
	}
	for _, item := range cases {
		if got := Sensitive(item.change, ProfilePersonal); got != item.personal {
			t.Errorf("personal %s %s = %v", item.change.Category, item.change.Key, got)
		}
		if got := Sensitive(item.change, ProfileStudio); got != item.studio {
			t.Errorf("studio %s %s = %v", item.change.Category, item.change.Key, got)
		}
	}
	added := change("unit", "evil.service", "added")
	added.After = "running"
	if Sensitive(added, ProfileBusiness) {
		t.Error("a service that runs but is not enabled is not newly enabled")
	}
}

func TestIgnoreRulesStopAsking(t *testing.T) {
	rules := []IgnoreRule{{HostID: "h1", Category: "config", Pattern: "/etc/nginx/*"}, {HostID: "h1", Category: "cron"}}
	out := Attribute([]inventory.Change{change("config", "/etc/nginx/site.conf", "changed"), change("config", "/etc/ssh/sshd_config", "changed"), change("cron", "/etc/crontab", "changed")}, nil, nil, rules, ProfileStudio, found)
	if out[0].AckState != AckIgnored || out[1].AckState != "" || out[2].AckState != AckIgnored {
		t.Fatalf("ignored: %q %q %q", out[0].AckState, out[1].AckState, out[2].AckState)
	}
}

func TestRuleStoresRefuseBadRules(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/rules.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, store := range []RuleStore{NewSQLRuleStore(db), &MemoryRuleStore{}} {
		ctx := context.Background()
		for _, bad := range []IgnoreRule{{HostID: "h1", Category: "nope"}, {HostID: "", Category: "cron"}, {HostID: "h1", Category: "config", Pattern: "["}} {
			if _, err := store.AddRule(ctx, bad); !errors.Is(err, ErrInvalidRule) {
				t.Fatalf("%T accepted %+v: %v", store, bad, err)
			}
		}
		rule, err := store.AddRule(ctx, IgnoreRule{HostID: "h1", Category: "config", Pattern: "/etc/nginx/*", CreatedBy: "u1"})
		if err != nil {
			t.Fatal(err)
		}
		if rules, _ := store.Rules(ctx, "h1"); len(rules) != 1 || rules[0].Pattern != "/etc/nginx/*" {
			t.Fatalf("%T rules = %+v", store, rules)
		}
		if rules, _ := store.Rules(ctx, "h2"); len(rules) != 0 {
			t.Fatalf("%T leaked rules to another host", store)
		}
		if err := store.DeleteRule(ctx, "h2", rule.ID); !errors.Is(err, ErrRuleNotFound) {
			t.Fatalf("%T deleted through another host: %v", store, err)
		}
		if err := store.DeleteRule(ctx, "h1", rule.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStateAtMatchesTheSnapshotsOfThatTime(t *testing.T) {
	t0 := found
	snapshots := []map[string]string{
		{"config\x00/etc/a": "h1 10", "listen\x00tcp:0.0.0.0:22": "sshd"},
		{"config\x00/etc/a": "h2 11", "listen\x00tcp:0.0.0.0:22": "sshd", "listen\x00tcp:0.0.0.0:8080": "python3"},
		{"config\x00/etc/a": "h2 11", "listen\x00tcp:0.0.0.0:22": "sshd", "account\x00user:ann": "1000 /bin/bash"},
		{"config\x00/etc/a": "h3 12", "listen\x00tcp:0.0.0.0:22": "sshd", "account\x00user:ann": "1000 /bin/bash"},
	}
	changes := []inventory.Change{}
	for index := 1; index < len(snapshots); index++ {
		at := t0.Add(time.Duration(index) * time.Hour)
		for _, difference := range Compare(snapshots[index-1], snapshots[index]) {
			changes = append(changes, inventory.Change{Category: difference.Category, Key: difference.Key, Kind: difference.Kind, Before: difference.Before, After: difference.After, ChangedAt: at})
		}
	}
	current := snapshots[len(snapshots)-1]
	for index, snapshot := range snapshots {
		at := t0.Add(time.Duration(index)*time.Hour + 30*time.Minute)
		if differences := Compare(snapshot, StateAt(current, changes, at)); len(differences) != 0 {
			t.Fatalf("state at snapshot %d differs: %+v", index, differences)
		}
	}
	got := Compare(StateAt(current, changes, t0), current)
	if len(got) != 2 {
		t.Fatalf("from the start to now: %+v", got)
	}
}
