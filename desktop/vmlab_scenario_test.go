//go:build windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScenarioScripts(t *testing.T) {
	run := labScenarioRun{Prefix: "app", Addresses: []string{"10.88.0.11", "10.88.0.12", "10.88.0.13"}, Domain: "shop.lab"}
	for _, scenario := range labScenarios {
		for index := 0; index < scenario.Machines; index++ {
			script := scenarioScript(scenario.ID, index, run, "s3cr3t0123456789abcdef01")
			if scenario.ID == "k8s-ha" {
				if script != "" {
					t.Fatalf("k8s-ha machines need no script, got %q", script)
				}
				continue
			}
			if script == "" || strings.Contains(script, "\t") || !strings.HasPrefix(script, "set -eu\n") {
				t.Fatalf("%s/%d: the script must start with set -eu and have no tabs", scenario.ID, index)
			}
			if len(script) > labScriptLimit {
				t.Fatalf("%s/%d: the script is too long", scenario.ID, index)
			}
			if !strings.Contains(script, labScenarioSecrets) {
				t.Fatalf("%s/%d: the secrets file is not written", scenario.ID, index)
			}
		}
	}
	lnmp := scenarioScript("lnmp", 0, run, "pw")
	for _, want := range []string{"/etc/nginx/conf.d/server-panel-shop-lab.conf", "server_name shop.lab;", "include /etc/nginx/server-panel.d/shop-lab/*.conf;", `fastcgi_pass unix:$sock;`, `try_files \$uri`} {
		if !strings.Contains(lnmp, want) {
			t.Fatalf("the LNMP script lacks %q", want)
		}
	}
	replica := scenarioScript("mysql-replica", 1, run, "pw")
	if !strings.Contains(replica, "SOURCE_HOST='10.88.0.11'") || !strings.Contains(replica, "server-id = 2") || !strings.Contains(replica, "read_only = ON") {
		t.Fatal("the replica must follow the first machine")
	}
	sentinel := scenarioScript("redis-sentinel", 2, run, "pw")
	if !strings.Contains(sentinel, "replicaof 10.88.0.11 6379") || !strings.Contains(sentinel, "sentinel announce-ip 10.88.0.13") || !strings.Contains(sentinel, "sentinel monitor lab 10.88.0.11 6379 2") {
		t.Fatal("the Sentinel script is wrong")
	}
	if strings.Contains(scenarioScript("redis-sentinel", 0, run, "pw"), "\nreplicaof ") {
		t.Fatal("the primary must not replicate")
	}
}

func TestScenarioAddresses(t *testing.T) {
	lab := newLab(t.TempDir())
	if err := lab.saveMachine(labVM{ID: "aaaaaaaaaaaa", Name: "one", LabIP: "10.88.0.11"}); err != nil {
		t.Fatal(err)
	}
	lab.settings.Scenarios = []labScenarioRun{{ID: "r1", State: "running", Addresses: []string{"10.88.0.12", "10.88.0.13"}, VIP: "10.88.0.100"}}
	got, err := lab.freeLabIPs(2, labNetFirst)
	if err != nil || strings.Join(got, ",") != "10.88.0.14,10.88.0.15" {
		t.Fatalf("free addresses: %v %v", got, err)
	}
	if next, _ := lab.nextLabIP(""); next != "10.88.0.14" {
		t.Fatalf("a new machine must skip held addresses, got %s", next)
	}
	if vip, _ := lab.freeLabIPs(1, 100); vip[0] != "10.88.0.101" {
		t.Fatalf("the next virtual IP must skip the held one, got %v", vip)
	}
	// A finished scenario keeps its virtual IP but not its machines' addresses
	// (the machines hold them themselves).
	lab.settings.Scenarios[0].State = "done"
	if next, _ := lab.nextLabIP(""); next != "10.88.0.12" {
		t.Fatalf("got %s", next)
	}
}

func TestScenarioValidation(t *testing.T) {
	lab := newLab(t.TempDir())
	if err := lab.saveMachine(labVM{ID: "aaaaaaaaaaaa", Name: "web-1"}); err != nil {
		t.Fatal(err)
	}
	engine := labEngine{CPUs: 8, MemoryMB: 16384}
	lnmp, _ := labScenarioByID("lnmp")
	request := labScenarioRequest{Scenario: "lnmp", Prefix: "web"}
	if err := lab.validateScenario(&request, lnmp, engine); err == nil || !strings.Contains(err.Error(), "web-1") {
		t.Fatalf("a taken name must be refused: %v", err)
	}
	request = labScenarioRequest{Scenario: "lnmp", Prefix: "shop"}
	if err := lab.validateScenario(&request, lnmp, engine); err != nil {
		t.Fatal(err)
	}
	if request.Domain != "shop.lab" || request.CPUs != lnmp.CPUs || request.MemoryMB != lnmp.MemoryMB {
		t.Fatalf("defaults not filled: %+v", request)
	}
	request = labScenarioRequest{Scenario: "lnmp", Prefix: "shop", Domain: "bad domain"}
	if lab.validateScenario(&request, lnmp, engine) == nil {
		t.Fatal("a bad domain must be refused")
	}
	k8s, _ := labScenarioByID("k8s-ha")
	request = labScenarioRequest{Scenario: "k8s-ha", Prefix: "k8s", MemoryMB: 8192}
	if err := lab.validateScenario(&request, k8s, engine); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("three 8 GB machines do not fit in 16 GB: %v", err)
	}
	request = labScenarioRequest{Scenario: "k8s-ha", Prefix: "K8s"}
	if lab.validateScenario(&request, k8s, engine) == nil {
		t.Fatal("an upper-case prefix must be refused")
	}
}

func TestPanelCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		cookie, err := request.Cookie("sp")
		switch {
		case err != nil || cookie.Value != "secret":
			writer.WriteHeader(http.StatusUnauthorized)
		case request.URL.Path == "/api/v8/hosts":
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "hosts": []map[string]any{{"id": "h1", "name": "k8s-1"}}})
		case request.URL.Path == "/refused":
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "message": "no room"})
		default:
			writer.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(writer).Encode(map[string]any{"error": "bad input"})
		}
	}))
	defer server.Close()
	gateway := &Gateway{origin: server.URL, cookieName: "sp", secret: "secret"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hosts, err := panelHosts(ctx, gateway)
	if err != nil || len(hosts) != 1 || hosts[0].Name != "k8s-1" {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	if err := panelCall(ctx, gateway, http.MethodPost, "/refused", map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "no room") {
		t.Fatalf("a refusal must carry its message: %v", err)
	}
	if err := panelCall(ctx, gateway, http.MethodGet, "/other", nil, nil); err == nil || !strings.Contains(err.Error(), "bad input") {
		t.Fatalf("an error must carry its text: %v", err)
	}
	if err := panelCall(ctx, &Gateway{origin: server.URL, cookieName: "sp", secret: "old"}, http.MethodGet, "/api/v8/hosts", nil, nil); err == nil || !strings.Contains(err.Error(), "sign in") {
		t.Fatalf("an ended session must say so: %v", err)
	}
}

func TestIdleSettings(t *testing.T) {
	lab := newLab(t.TempDir())
	if err := lab.saveMachine(labVM{ID: "aaaaaaaaaaaa", Name: "one"}); err != nil {
		t.Fatal(err)
	}
	if lab.setIdle("aaaaaaaaaaaa", 7, "pause") == nil || lab.setIdle("aaaaaaaaaaaa", 30, "sleep") == nil {
		t.Fatal("bad idle settings must be refused")
	}
	if err := lab.setIdle("aaaaaaaaaaaa", 30, "shutdown"); err != nil {
		t.Fatal(err)
	}
	vm, _ := lab.machine("aaaaaaaaaaaa")
	if vm.IdleMinutes != 30 || vm.IdleAction != "shutdown" {
		t.Fatalf("not saved: %+v", vm)
	}
	if quietSample(&labSample{CPU: 30}) || !quietSample(&labSample{CPU: 1, HasNet: true, RxBps: 100}) || quietSample(&labSample{CPU: 1, HasNet: true, RxBps: 1 << 20}) || quietSample(nil) {
		t.Fatal("quiet samples are misjudged")
	}
	labConsoles.enter("aaaaaaaaaaaa")
	defer labConsoles.leave("aaaaaaaaaaaa")
	vm.IdleMinutes = 15
	lab.checkIdle(vm, time.Now())
	labIdleSince.Lock()
	_, tracked := labIdleSince.at[vm.ID]
	labIdleSince.Unlock()
	if tracked {
		t.Fatal("a machine with a console open is not idle")
	}
}

func TestLabWatchMutexName(t *testing.T) {
	base := os.Getenv("LOCALAPPDATA")
	if base != "" {
		if got := labWatchMutexName(filepath.Join(base, "ServerPanel", "vmlab")); got != `Local\ServerPanelVMLabWatch` {
			t.Fatalf("usual folder: %s", got)
		}
	}
	a, b := labWatchMutexName(`D:\one\vmlab`), labWatchMutexName(`D:\two\vmlab`)
	if a == b || a == `Local\ServerPanelVMLabWatch` {
		t.Fatalf("portable folders share a lock: %s %s", a, b)
	}
	if labWatchMutexName(`D:\One\VMLab`) != a {
		t.Fatal("case should not matter")
	}
}
