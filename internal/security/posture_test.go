package security

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPosturesNeverReportUncheckedHostsAsSafe(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "fresh", Enabled: true}, {ID: "clean", Enabled: true}, {ID: "risky", Enabled: true}, {ID: "down", Enabled: true}, {ID: "off"}}
	}
	service.Runner = func(_ context.Context, hostID, _ string, _ time.Duration) (string, int, error) {
		if hostID == "down" {
			return "", -1, errors.New("agent offline")
		}
		return "lynis\t1\t3\nclamav\t0\t\nfail2ban\t0\t0\t0\n", 0, nil
	}
	_ = service.Store.SaveReport(ctx, "clean", "lynis", LynisReport{HardeningIndex: 80}, service.now())
	_ = service.Store.SaveReport(ctx, "risky", "lynis", LynisReport{HardeningIndex: 50}, service.now())
	_, _, _ = service.Record(ctx, Event{Rule: "clamav.detection", Title: "t", Severity: Critical, HostID: "risky"})
	_, _ = service.ToolStatus(ctx, "down", true)
	postures, err := service.Postures(ctx)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]HostPosture{}
	for _, posture := range postures {
		states[posture.HostID] = posture
	}
	expect := map[string]string{"fresh": StateUnchecked, "clean": StateOK, "risky": StateRisk, "down": StateUnreachable, "off": StateUnchecked}
	for host, want := range expect {
		if got := states[host].State; got != want {
			t.Fatalf("%s state=%s want %s", host, got, want)
		}
	}
	if states["fresh"].Score != nil {
		t.Fatal("an unchecked host must have no score")
	}
	if states["clean"].Score == nil || *states["clean"].Score != 100 || *states["risky"].Score != 70 {
		t.Fatalf("scores clean=%v risky=%v", states["clean"].Score, states["risky"].Score)
	}
	if postures[0].HostID != "risky" {
		t.Fatalf("risky hosts must sort first: %+v", postures[0])
	}
}
