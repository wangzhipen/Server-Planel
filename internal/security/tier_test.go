package security

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTiers(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, item := range []struct {
		rule     string
		severity Severity
		age      time.Duration
		want     string
	}{
		{"vuln.advisory", Critical, 90 * 24 * time.Hour, TierMust},
		{"int.file", High, 90 * 24 * time.Hour, TierMust},
		{"hardening.sysctl.x", Low, 0, TierAdvice},
		{"web.autoblock", Medium, 0, TierRecord},
		{"panel.new_ip", Info, 0, TierRecord},
		{"host.ssh.newip", High, time.Hour, TierMust},
		{"host.ssh.newip", High, 4 * 24 * time.Hour, TierRecord},
		{"watch.file", Critical, time.Hour, TierMust},
		{"watch.file", Critical, 4 * 24 * time.Hour, TierRecord},
		{"panel.account_locked", Critical, 40 * 24 * time.Hour, TierMust},
	} {
		if got := tierOf(Event{Rule: item.rule, Severity: item.severity, LastSeen: now.Add(-item.age)}, now); got != item.want {
			t.Fatalf("%+v: %s", item, got)
		}
	}
}

// One problem in a hundred places must not sink the score, and each place
// that is fixed must still raise it.
func TestTallyScoreCountsProblems(t *testing.T) {
	now := time.Now()
	counts := newTally()
	last := 100.0
	for n := 0; n < 100; n++ {
		counts.add(Event{Rule: "int.file", Severity: Critical, LastSeen: now}, now)
		if score := counts.score(); score >= last {
			t.Fatalf("%d: %.3f >= %.3f", n, score, last)
		} else {
			last = score
		}
		counts.add(Event{Rule: "web.autoblock", Severity: Medium, LastSeen: now}, now)
	}
	if counts.rounded() < 60 || counts.Open != 100 || counts.Must != 100 || counts.Records != 100 {
		t.Fatalf("score %d, %+v", counts.rounded(), counts)
	}
}

func TestOldRecordsClose(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	record, _, _ := service.Record(ctx, Event{Rule: "web.autoblock", Title: "blocked", Severity: Medium, HostID: "h", SourceIP: "1.2.3.4"})
	advice, _, _ := service.Record(ctx, Event{Rule: "hardening.x", Title: "weak", Severity: Low, HostID: "h"})
	start := service.now()
	for _, step := range []struct {
		age  time.Duration
		want Status
	}{{recordKeep - time.Hour, Open}, {recordKeep + time.Hour, Resolved}} {
		service.Now = func() time.Time { return start.Add(step.age) }
		if err := service.closeOldRecords(ctx); err != nil {
			t.Fatal(err)
		}
		if event, _ := service.Get(ctx, record.ID); event.Status != step.want {
			t.Fatalf("after %s: %s", step.age, event.Status)
		}
	}
	if event, _ := service.Get(ctx, advice.ID); event.Status != Open {
		t.Fatal("advice must stay until it is handled")
	}
}

func TestReinstalled(t *testing.T) {
	old := IntegritySnapshot{Files: map[string]string{}, Services: []string{}}
	fresh := IntegritySnapshot{Files: map[string]string{}, Services: []string{}, MachineID: "b"}
	for _, c := range strings.Split("abcdefghijklmnopqrstuvwxyz", "") {
		old.Files["/etc/"+c], fresh.Files["/etc/"+c] = "1", "2"
		old.Services = append(old.Services, "old-"+c)
		fresh.Services = append(fresh.Services, "new-"+c)
	}
	if !reinstalled(old, fresh) {
		t.Fatal("everything differs")
	}
	// An upgrade of the same system rewrites files, not the services.
	same := old
	same.Files, same.MachineID = fresh.Files, "b"
	if reinstalled(old, same) {
		t.Fatal("the same services are the same system")
	}
	if !reinstalled(IntegritySnapshot{MachineID: "a", Files: old.Files}, IntegritySnapshot{MachineID: "b", Files: old.Files}) {
		t.Fatal("another machine id is another system")
	}
	if reinstalled(IntegritySnapshot{MachineID: "a", Files: old.Files, Services: old.Services}, IntegritySnapshot{MachineID: "a", Files: fresh.Files, Services: fresh.Services}) {
		t.Fatal("the same machine id is the same system")
	}
	findings := integrityFindings(IntegrityReport{Snapshot: fresh, Reinstalled: true, BaselineAt: "x"})
	if len(findings) != 1 || findings[0].Key != "int.reinstalled" || findings[0].Severity != High {
		t.Fatalf("%+v", findings)
	}
}

func TestRkhunterPackageUpdateIsOneEvent(t *testing.T) {
	report := RkhunterReport{}
	for _, name := range []string{"a", "b", "c", "d"} {
		report.Warnings = append(report.Warnings, RkhunterWarning{"The file properties have changed: File: /usr/bin/" + name, High})
	}
	report.Warnings = append(report.Warnings, RkhunterWarning{"Possible rootkit found", Critical})
	events := rkhunterEvents("h", report)
	if len(events) != 2 || !strings.Contains(events[0].Title, "4 个") || !strings.Contains(events[0].Detail, "/usr/bin/d") {
		t.Fatalf("%+v", events)
	}
}
