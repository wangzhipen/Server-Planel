package hostcompare

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
)

func index(pairs ...string) map[string]string {
	out := map[string]string{}
	for i := 0; i+2 < len(pairs)+1; i += 3 {
		out[pairs[i]+"\x00"+pairs[i+1]] = pairs[i+2]
	}
	return out
}

func TestComparableLeavesOutWhatDiffersOnEveryHost(t *testing.T) {
	got := Comparable(index(
		"system", "hostname", "web01",
		"system", "kernel", "6.1",
		"memory", "total_bytes", "2 GiB",
		"network", "interface:eth0", "10.0.0.5",
		"config", "/etc/hosts", "abc 10",
		"config", "/etc/nginx/nginx.conf", "def 20",
		"listen", "tcp:10.0.0.5:80", "nginx",
		"listen", "tcp:127.0.0.1:6379", "redis",
		"listen", "tcp:0.0.0.0:22", "sshd",
	))
	want := index(
		"system", "kernel", "6.1",
		"config", "/etc/nginx/nginx.conf", "def 20",
		"listen", "tcp:host-address:80", "nginx",
		"listen", "tcp:127.0.0.1:6379", "redis",
		"listen", "tcp:0.0.0.0:22", "sshd",
	)
	if len(got) != len(want) {
		t.Fatalf("comparable = %q", got)
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("%q = %q, want %q (all %q)", key, got[key], value, got)
		}
	}
}

// The plan's finish line: one host has an extra package and an extra port;
// comparing lists both, and the plan installs the package.
func TestCompareListsBothSidesAndPlansWhatCanBeAligned(t *testing.T) {
	this := index(
		"software", "nginx", "1.24",
		"listen", "tcp:0.0.0.0:80", "nginx",
		"unit", "nginx.service", "enabled running",
		"unit", "cron.service", "disabled",
		"unit", "redis.service", "enabled",
		"config", "/etc/nginx/nginx.conf", "aaa 10",
	)
	other := index(
		"software", "nginx", "1.24",
		"software", "redis", "7.2",
		"listen", "tcp:0.0.0.0:80", "nginx",
		"listen", "tcp:0.0.0.0:6379", "redis-server",
		"unit", "nginx.service", "enabled running",
		"unit", "cron.service", "enabled running",
		"unit", "redis.service", "enabled running",
		"config", "/etc/nginx/nginx.conf", "bbb 12",
	)
	differences := Compare(this, other, nil)
	kinds := map[string]Difference{}
	for _, item := range differences {
		kinds[item.Category+" "+item.Key] = item
	}
	if item := kinds["software redis"]; item.Kind != OnlyOther || item.Align == nil || item.Align.Tool != "software.install" {
		t.Fatalf("redis = %+v", item)
	}
	if item := kinds["listen tcp:0.0.0.0:6379"]; item.Kind != OnlyOther || item.Align != nil {
		t.Fatalf("port = %+v", item)
	}
	if item := kinds["unit cron.service"]; item.Kind != Different || item.Align == nil || item.Align.Tool != "service.enable" || item.Align.Arguments["service"] != "cron" {
		t.Fatalf("cron = %+v", item)
	}
	if item := kinds["unit redis.service"]; item.Align == nil || item.Align.Tool != "service.start" {
		t.Fatalf("redis unit = %+v", item)
	}
	if item := kinds["config /etc/nginx/nginx.conf"]; item.Kind != Different || item.Align != nil {
		t.Fatalf("config = %+v", item)
	}
	if _, ok := kinds["software nginx"]; ok {
		t.Fatal("equal entries are not differences")
	}
	steps := Plan(differences, nil)
	if len(steps) != 3 || steps[0].Tool != "software.install" || steps[1].Tool != "service.enable" || steps[2].Tool != "service.start" {
		t.Fatalf("steps = %+v", steps)
	}
	if only := Plan(differences, []string{"unit\x00cron.service"}); len(only) != 1 || only[0].Tool != "service.enable" {
		t.Fatalf("chosen steps = %+v", only)
	}
	if extra := Compare(other, this, nil); len(extra) != len(differences) {
		t.Fatalf("the other way round = %+v", extra)
	}
}

func TestCompareHonoursIgnoreRules(t *testing.T) {
	this := index("cron", "/etc/cron.d/a", "1", "config", "/etc/app.conf", "x 1")
	other := index("cron", "/etc/cron.d/b", "2", "config", "/etc/app.conf", "y 1")
	got := Compare(this, other, []changetrack.IgnoreRule{{Category: "cron"}})
	if len(got) != 1 || got[0].Category != "config" {
		t.Fatalf("differences = %+v", got)
	}
}

func TestOutliersFindsTheOddHostOut(t *testing.T) {
	base := func(extra ...string) map[string]string {
		state := index("software", "nginx", "1.24", "listen", "tcp:0.0.0.0:80", "nginx", "unit", "nginx.service", "enabled running")
		for key, value := range index(extra...) {
			state[key] = value
		}
		return state
	}
	members := []Member{
		{HostID: "a", Name: "web01", State: base()},
		{HostID: "b", Name: "web02", State: base()},
		{HostID: "c", Name: "web03", State: base("software", "redis", "7.2", "unit", "nginx.service", "disabled")},
	}
	got := Outliers(members)
	if len(got) != 1 || got[0].HostID != "c" || got[0].Count != 2 {
		t.Fatalf("outliers = %+v", got)
	}
	for _, entry := range got[0].Entries {
		if entry.Category == "software" && (!entry.UsualMissing || entry.Missing || entry.Value != "7.2") {
			t.Fatalf("redis entry = %+v", entry)
		}
		if entry.Category == "unit" && (entry.Usual != "enabled running" || entry.Value != "disabled") {
			t.Fatalf("unit entry = %+v", entry)
		}
	}
	members[2].Rules = []changetrack.IgnoreRule{{Category: "software"}}
	if got := Outliers(members); len(got) != 1 || got[0].Count != 1 {
		t.Fatalf("with a rule = %+v", got)
	}
	if got := Outliers(members[:1]); got != nil {
		t.Fatalf("one host = %+v", got)
	}
	pair := Outliers([]Member{{HostID: "a", Name: "a", State: base()}, {HostID: "b", Name: "b", State: base("software", "redis", "7.2")}})
	if len(pair) != 2 || pair[0].Count != 1 || pair[1].Count != 1 {
		t.Fatalf("two hosts = %+v", pair)
	}
	split := Outliers([]Member{
		{HostID: "a", State: base("software", "php", "8.1")},
		{HostID: "b", State: base("software", "php", "8.2")},
		{HostID: "c", State: base("software", "php", "8.3")},
		{HostID: "d", State: base()},
	})
	if len(split) != 0 {
		t.Fatalf("no majority = %+v", split)
	}
}
