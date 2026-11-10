//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestLabCloneEndToEnd clones, exports and imports a real machine: the clone
// keeps the source's files but is a new host (its own machine-id, the Agent
// installed afresh), and an import without a new identity is the same host
// moved. Runs with SP_LAB_E2E=1, like TestLabEndToEnd.
func TestLabCloneEndToEnd(t *testing.T) {
	if os.Getenv("SP_LAB_E2E") == "" {
		t.Skip("set SP_LAB_E2E=1 to run a real machine")
	}
	dir := os.Getenv("SP_LAB_E2E_DIR")
	if dir == "" {
		dir = `D:\sp-lab-e2e`
	}
	imageID := os.Getenv("SP_LAB_E2E_IMAGE")
	if imageID == "" {
		imageID = "ubuntu-24.04-minimal"
	}
	lab := newLab(dir)
	if engine := lab.refreshEngine(true); !engine.Found {
		t.Skip("QEMU is not installed")
	}

	var hits atomic.Int32
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/agent/linux/install.sh" {
			hits.Add(1)
			_, _ = writer.Write([]byte("#!/bin/sh\nset -e\nmkdir -p /etc/server-panel-agent-v8\ncat /etc/machine-id > /etc/server-panel-agent-v8/config.json\n" +
				"printf '[Unit]\\nDescription=e2e stand-in\\n[Service]\\nExecStart=/bin/sleep infinity\\n[Install]\\nWantedBy=multi-user.target\\n' > /etc/systemd/system/" + labAgentService + "\n" +
				"systemctl daemon-reload\nsystemctl enable --now " + labAgentService + "\n"))
			return
		}
		http.NotFound(writer, request)
	})}
	go server.Serve(listener)
	defer server.Close()
	panelURL := "http://" + listener.Addr().String()
	agent := "curl -fsSL '" + panelURL + "/agent/linux/install.sh' | sudo PANEL_URL='" + panelURL + "' sh"

	waitJob := func(job *labJob, what string) {
		t.Helper()
		labWaitFor(t, 45*time.Minute, what, func() bool {
			for _, current := range lab.jobList() {
				if current.ID == job.ID {
					if current.State == "failed" {
						t.Fatalf("%s failed: %s", what, current.Error)
					}
					return current.State == "done"
				}
			}
			return false
		})
	}
	ssh := func(id, command string) string {
		t.Helper()
		vm, err := lab.machine(id)
		if err != nil {
			t.Fatal(err)
		}
		output, err := lab.runSSH(context.Background(), vm, command, 3*time.Minute)
		if err != nil {
			t.Fatalf("%s on %s: %v\n%s", command, vm.Name, err, output)
		}
		return output
	}
	var made []string
	exported := ""
	defer func() {
		if t.Failed() && os.Getenv("SP_LAB_E2E_KEEP") != "" {
			t.Logf("kept %v", made)
			return
		}
		for _, id := range made {
			if err := lab.remove(id); err != nil {
				t.Errorf("remove %s: %v", id, err)
			}
		}
		if exported != "" {
			os.Remove(exported)
		}
	}()

	random := make([]byte, 2)
	_, _ = rand.Read(random)
	name := "e2e-" + hex.EncodeToString(random)
	job, source, err := lab.create(labCreateRequest{Name: name, ImageID: imageID, CPUs: 2, MemoryMB: 2048, DiskGB: 12, Username: "lab", AgentCommand: agent, Start: true, LabNetwork: true}, Panel{})
	if err != nil {
		t.Fatal(err)
	}
	made = append(made, source.ID)
	waitJob(job, "creating the source")
	source, _ = lab.machine(source.ID)
	if got := ssh(source.ID, "ip -4 -o addr show | grep -c ' "+source.LabIP+"/24'"); got != "1" {
		t.Fatalf("the source has no lab network address %s: %s", source.LabIP, ssh(source.ID, "ip -4 -o addr show"))
	}
	sourceID := ssh(source.ID, "cat /etc/machine-id")
	ssh(source.ID, "echo kept | sudo tee /var/lib/sp-clone-marker >/dev/null; sync")
	if err := lab.power(source.ID, "shutdown"); err != nil {
		t.Fatal(err)
	}
	labWaitFor(t, 3*time.Minute, "the source to shut down", func() bool { vm, _ := lab.machine(source.ID); return !lab.running(vm) })
	t.Logf("%s (machine-id %s) is off", name, sourceID)

	// A running machine is not cloned.
	if _, _, err := lab.clone(source.ID, labCloneRequest{Name: name}); err == nil {
		t.Fatal("a clone with the source's name was accepted")
	}

	installs := hits.Load()
	job, clone, err := lab.clone(source.ID, labCloneRequest{Name: name + "-c", AgentCommand: agent, Start: true})
	if err != nil {
		t.Fatal(err)
	}
	made = append(made, clone.ID)
	waitJob(job, "cloning")
	clone, _ = lab.machine(clone.ID)
	if clone.Isolated || !clone.Agent || !lab.running(clone) {
		t.Fatalf("clone state: isolated %v agent %v running %v", clone.Isolated, clone.Agent, lab.running(clone))
	}
	cloneID := ssh(clone.ID, "cat /etc/machine-id")
	if cloneID == sourceID || len(cloneID) != 32 {
		t.Fatalf("the clone kept the source's machine-id %q", cloneID)
	}
	if got := ssh(clone.ID, "hostname; sudo cat /var/lib/sp-clone-marker; sudo cat /etc/server-panel-agent-v8/config.json"); got != name+"-c\nkept\n"+cloneID {
		t.Fatalf("clone: %q", got)
	}
	if hits.Load() == installs {
		t.Fatal("the clone did not install the Agent afresh")
	}
	if got := ssh(clone.ID, "for u in https://deb.debian.org/ https://github.com/ https://mirrors.ustc.edu.cn/; do c=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' $u 2>/dev/null); [ \"$c\" = 200 ] && { echo 200; break; }; done; true"); got != "200" {
		t.Fatalf("the clone has no network after its first start: %q", got)
	}
	t.Logf("clone %s has machine-id %s", clone.Name, cloneID)

	// The clone has its own lab network address and reaches the source on it.
	if clone.LabIP == "" || clone.LabIP == source.LabIP {
		t.Fatalf("clone address %q (source %q)", clone.LabIP, source.LabIP)
	}
	if err := lab.power(source.ID, "start"); err != nil {
		t.Fatal(err)
	}
	labWaitFor(t, 10*time.Minute, "the source to answer on the lab network", func() bool {
		vm, _ := lab.machine(clone.ID)
		output, err := lab.runSSH(context.Background(), vm, "timeout 3 bash -c '</dev/tcp/"+source.LabIP+"/22' && echo open", 30*time.Second)
		return err == nil && strings.Contains(output, "open")
	})
	t.Logf("%s (%s) reaches %s (%s) on the lab network", clone.Name, clone.LabIP, source.Name, source.LabIP)
	if err := lab.power(source.ID, "shutdown"); err != nil {
		t.Fatal(err)
	}
	labWaitFor(t, 3*time.Minute, "the source to shut down again", func() bool { vm, _ := lab.machine(source.ID); return !lab.running(vm) })

	job, exported, err = lab.exportMachine(source.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	waitJob(job, "exporting")
	info, err := os.Stat(exported)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("exported to %s (%d MB)", exported, info.Size()>>20)
	found := false
	for _, file := range lab.exportFiles() {
		found = found || file.Path == exported
	}
	if !found {
		t.Fatal("the export is not offered for import")
	}

	job, moved, err := lab.importMachine(labImportRequest{Path: exported, Name: name + "-i", Start: true})
	if err != nil {
		t.Fatal(err)
	}
	made = append(made, moved.ID)
	waitJob(job, "importing")
	moved, _ = lab.machine(moved.ID)
	if !moved.Standalone || !lab.running(moved) {
		t.Fatalf("import state: standalone %v running %v", moved.Standalone, lab.running(moved))
	}
	if got := ssh(moved.ID, "hostname; cat /etc/machine-id; sudo cat /var/lib/sp-clone-marker; df -BG --output=size / | tail -1"); !strings.HasPrefix(got, name+"-i\n"+sourceID+"\nkept\n") {
		t.Fatalf("import: %q", got)
	}
	if moved.LabIP == "" || moved.LabIP == source.LabIP || ssh(moved.ID, "ip -4 -o addr show | grep -c ' "+moved.LabIP+"/24'") != "1" {
		t.Fatalf("the imported machine has no lab network address of its own: %q", moved.LabIP)
	}
	// Its use is measured: CPU from Windows, memory from the balloon, disk
	// and network from the guest agent.
	labWaitFor(t, 3*time.Minute, "the guest agent of the imported machine", func() bool {
		_, err := guestAgent(moved.AgentPort, "guest-ping", nil, 3*time.Second)
		return err == nil
	})
	lab.sample(moved, time.Now())
	time.Sleep(12 * time.Second)
	lab.sample(moved, time.Now())
	stats := labStats.latest(moved.ID)
	if stats == nil || stats.MemTotalMB < 1000 || stats.MemUsedMB <= 0 || stats.DiskTotalMB < 10000 || !stats.HasNet || stats.HostMB <= 0 {
		t.Fatalf("measurements: %+v", stats)
	}
	t.Logf("%s uses CPU %.1f%%, memory %d/%d MB (Windows %d MB), disk %d/%d MB", moved.Name, stats.CPU, stats.MemUsedMB, stats.MemTotalMB, stats.HostMB, stats.DiskUsedMB, stats.DiskTotalMB)
	// It is a snapshot-able, growable machine like any other.
	if err := lab.takeSnapshot(moved.ID, "after import"); err != nil {
		t.Fatal(err)
	}
	if _, err := lab.reconfigure(moved.ID, labConfigRequest{DiskGB: 14}); err != nil {
		t.Fatal(err)
	}
}
