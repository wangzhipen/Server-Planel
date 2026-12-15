package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func TestParseDrillSitesKeepsSitesWithFoldersOnly(t *testing.T) {
	output := strings.Join([]string{
		"site\tshop.example.com\ton\t80\t/var/www/shop\t-\tshop\tno\tphp\toff\t-\t0",
		"site\tapi.example.com\ton\t80\t/var/www/api\thttp://127.0.0.1:8080\tapi\tno\tproxy\toff\t-\t0",
		"site\tdocs.example.com\ton\t80\t/var/www/docs\t-\tdocs\tno\tstatic\toff\t-\t0",
		"note\tsomething else",
		"site\t\ton\t80\t/var/www/x",
	}, "\r\n")
	sites := parseDrillSites(output)
	if len(sites) != 2 || sites[0].Domain != "shop.example.com" || !sites[0].PHP || sites[1].Domain != "docs.example.com" || sites[1].PHP || sites[1].Root != "/var/www/docs" {
		t.Fatalf("sites %+v", sites)
	}
}

func TestDrillTaskFollowsTheDrill(t *testing.T) {
	running := backupcenter.Drill{ID: "drill-1", UserID: "admin-1", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillRunning, Artifact: "site.tgz",
		Steps: []backupcenter.DrillStep{{Key: "create", Name: "创建演练虚拟机", OK: true}, {Key: "isolate", Name: "隔离网络", Pending: true}}}
	task := drillTask(running)
	if task.ID != "drill-1" || task.Source != taskcenter.SourceDrill || task.Status != taskcenter.Running || task.Progress >= 100 || task.Message != "隔离网络" || !strings.Contains(task.Name, "site.tgz") {
		t.Fatalf("running task %+v", task)
	}
	failed := running
	failed.Status = backupcenter.DrillFailed
	failed.Steps = []backupcenter.DrillStep{{Key: "create", Name: "创建演练虚拟机", OK: true}, {Key: "rowsOff", Name: "行数不符", Detail: "orders 10 → 2"}}
	failed.Cleanup, failed.CleanupDetail = "failed", "电脑不在线"
	task = drillTask(failed)
	if task.Status != taskcenter.Failed || task.Progress != 100 || !strings.Contains(task.ErrorMessage, "orders 10 → 2") || !strings.Contains(task.Message, "清理失败") {
		t.Fatalf("failed task %+v", task)
	}
	cancelled := running
	cancelled.Status = backupcenter.DrillCancelled
	if drillTask(cancelled).Status != taskcenter.Cancelled {
		t.Fatal("a cancelled drill must show cancelled")
	}
}

func TestDrillItemsReachTheDutyFeed(t *testing.T) {
	ctx := context.Background()
	center := backupcenter.NewService(backupcenter.NewMemoryRepository(t.TempDir()), t.TempDir(), nil, nil)
	center.DrillStore = backupcenter.NewMemoryDrillStore()
	now := time.Now()
	save := func(drill backupcenter.Drill) {
		if err := center.SaveDrillReport(ctx, drill); err != nil {
			t.Fatal(err)
		}
	}
	save(backupcenter.Drill{ID: "drill-a", PolicyID: "pol-a", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillFailed, At: now.Add(-time.Hour), Cleanup: "failed"})
	save(backupcenter.Drill{ID: "drill-b", PolicyID: "pol-b", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillPassed, OK: true, At: now.Add(-2 * time.Hour), Cleanup: "done"})
	save(backupcenter.Drill{ID: "drill-old", PolicyID: "pol-b", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillPassed, OK: true, At: now.Add(-48 * time.Hour), Cleanup: "done"})
	for index := 0; index < 3; index++ {
		save(backupcenter.Drill{ID: "drill-s" + string(rune('0'+index)), PolicyID: "pol-c", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillSkipped, Skip: "no_sandbox", At: now.Add(-time.Duration(index+1) * 24 * time.Hour)})
	}
	save(backupcenter.Drill{ID: "drill-archive", PolicyID: "pol-d", Mode: backupcenter.DrillModeArchive, Status: backupcenter.DrillFailed, At: now.Add(-time.Hour)})

	items, err := drillItems(ctx, center, now)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, item := range items {
		kinds[item.Key] = item.Kind + "/" + string(item.Group)
	}
	want := map[string]string{
		"drill:drill-a":             duty.KindDrillFailed + "/" + string(duty.GroupDecide),
		"drill-cleanup:drill-a":     duty.KindDrillCleanup + "/" + string(duty.GroupDecide),
		"drill:drill-b":             duty.KindDrillPassed + "/" + string(duty.GroupHandled),
		"drill-skip:pol-c:drill-s0": duty.KindDrillSkipped + "/" + string(duty.GroupDecide),
	}
	if len(kinds) != len(want) {
		t.Fatalf("items %v", kinds)
	}
	for key, value := range want {
		if kinds[key] != value {
			t.Fatalf("%s: got %q want %q (all %v)", key, kinds[key], value, kinds)
		}
	}
}

func TestDrillHostsLeaveTheHostListAndAlerts(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	drillHosts.add("host-1")
	defer drillHosts.remove("host-1")
	signIn := httptest.NewRequest(http.MethodPost, "http://panel.example/login", strings.NewReader(validLoginForm(t).Encode()))
	signIn.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	signed := httptest.NewRecorder()
	server.ServeHTTP(signed, signIn)
	if signed.Code != http.StatusFound || len(signed.Result().Cookies()) != 1 {
		t.Fatalf("login status=%d", signed.Code)
	}
	cookie := signed.Result().Cookies()[0]
	list := func(query string) string {
		request := httptest.NewRequest(http.MethodGet, "http://panel.example/api/v8/hosts"+query, nil)
		request.AddCookie(cookie)
		record := httptest.NewRecorder()
		server.ServeHTTP(record, request)
		if record.Code != http.StatusOK {
			t.Fatalf("list %d %s", record.Code, record.Body.String())
		}
		return record.Body.String()
	}
	if strings.Contains(list(""), `"host-1"`) {
		t.Fatal("a drill host is in the default host list")
	}
	if !strings.Contains(list("?all=1"), `"host-1"`) {
		t.Fatal("?all=1 must show drill hosts")
	}
	hub := newAlertHub(services)
	if decision := hub.Fire(context.Background(), alerthub.Signal{Source: "monitor", Key: "offline:host-1", HostID: "host-1", Level: "critical", Title: "offline"}); decision.EventID != "" {
		t.Fatalf("a drill host raised an alert: %+v", decision)
	}
	panel := &drillPanel{server: server}
	for _, address := range panel.Deny(context.Background()) {
		if address == "192.168.64.125" {
			t.Fatal("a drill host's own address is denied to itself")
		}
	}
	// The drill removes the host record of its own machine: no re-auth, no
	// typed name, no recycle-bin point for a throwaway machine.
	if err := server.removeDrillHost(context.Background(), hosts.User{ID: "admin-1", Role: "admin"}, "host-1"); err != nil {
		t.Fatalf("drill removes its host: %v", err)
	}
	if strings.Contains(list("?all=1"), `"host-1"`) {
		t.Fatal("the drill host record is still there")
	}
}
