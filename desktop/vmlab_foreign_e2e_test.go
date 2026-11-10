//go:build windows

package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestLabForeignDiskEndToEnd turns a cloud image into a VMware disk, imports
// it as a machine (the lab's name, key and Agent arrive through cloud-init),
// then exports the machine as a vmdk again. SP_LAB_FOREIGN_SOURCE is a cloud
// image file (qcow2) and SP_LAB_FOREIGN_IMAGE the kind of system on it.
func TestLabForeignDiskEndToEnd(t *testing.T) {
	source := os.Getenv("SP_LAB_FOREIGN_SOURCE")
	if os.Getenv("SP_LAB_E2E") == "" || source == "" {
		t.Skip("set SP_LAB_E2E=1 and SP_LAB_FOREIGN_SOURCE to a cloud image")
	}
	dir := os.Getenv("SP_LAB_E2E_DIR")
	if dir == "" {
		dir = `D:\sp-lab-e2e`
	}
	imageID := os.Getenv("SP_LAB_FOREIGN_IMAGE")
	if imageID == "" {
		imageID = "ubuntu-22.04"
	}
	lab := newLab(dir)
	engine := lab.refreshEngine(true)
	if !engine.Found {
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

	work := t.TempDir()
	vmdk := filepath.Join(work, "Web Server.vmdk")
	convert := exec.Command(qemuImgFor(engine.Path), "convert", "-O", "vmdk", source, vmdk)
	if output, err := convert.CombinedOutput(); err != nil {
		t.Fatalf("making the vmdk: %v %s", err, output)
	}

	name := "foreign-e2e"
	var made, exported string
	defer func() {
		if t.Failed() && os.Getenv("SP_LAB_E2E_KEEP") != "" {
			return
		}
		if made != "" {
			if err := lab.remove(made); err != nil {
				t.Errorf("remove: %v", err)
			}
		}
		if exported != "" {
			os.Remove(exported)
		}
	}()

	// A name that is not one is refused before anything is copied.
	if _, _, err := lab.importMachine(labImportRequest{Path: vmdk, ImageID: imageID}); err == nil {
		t.Fatal("the file name \"web server\" was taken as a machine name")
	}
	job, vm, err := lab.importMachine(labImportRequest{Path: vmdk, Name: name, ImageID: imageID, CPUs: 2, MemoryMB: 2048, DiskGB: 12, AgentCommand: agent, Start: true, LabNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	made = vm.ID
	waitJob(job, "the import")
	vm, _ = lab.machine(vm.ID)
	if !vm.Standalone || vm.DiskGB != 12 || !vm.Agent || hits.Load() == 0 {
		t.Fatalf("imported machine: standalone %v, disk %d GB, agent %v, installs %d", vm.Standalone, vm.DiskGB, vm.Agent, hits.Load())
	}
	output, err := lab.runSSH(context.Background(), vm, "hostname; df -BG --output=size / | tail -1; ip -4 -o addr show | grep -c ' "+vm.LabIP+"/24'", 3*time.Minute)
	if err != nil {
		t.Fatalf("ssh: %v %s", err, output)
	}
	lines := strings.Fields(output)
	if len(lines) < 3 || lines[0] != name || lines[2] != "1" {
		t.Fatalf("inside the imported machine: %q", output)
	}
	t.Logf("%s runs from the vmdk: root is %s, lab address %s", name, lines[1], vm.LabIP)

	if err := lab.power(vm.ID, "shutdown"); err != nil {
		t.Fatal(err)
	}
	labWaitFor(t, 3*time.Minute, "the machine to shut down", func() bool { current, _ := lab.machine(vm.ID); return !lab.running(current) })
	job, exported, err = lab.exportMachine(vm.ID, "vmdk")
	if err != nil {
		t.Fatal(err)
	}
	waitJob(job, "the vmdk export")
	info, err := probeForeignDisk(context.Background(), qemuImgFor(engine.Path), exported)
	if err != nil || info.Format != "vmdk" || info.VirtualSize != 12<<30 {
		t.Fatalf("the exported disk: %+v %v", info, err)
	}
	t.Logf("exported to %s", exported)
}
