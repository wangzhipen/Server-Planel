//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLabHAMachines prepares the three lab machines the K8s high
// availability acceptance (internal/k8s TestHAEndToEnd) runs on, and
// starts or removes them: SP_LAB_HA=create|start|remove. It writes
// ha-machines.json in the lab folder with what that test needs to reach
// them over SSH.
func TestLabHAMachines(t *testing.T) {
	mode := os.Getenv("SP_LAB_HA")
	if mode == "" {
		t.Skip("set SP_LAB_HA=create, start or remove")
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
	lab.watching.Store(true)
	lab.ensureSwitch()
	names := []string{"ha-1", "ha-2", "ha-3"}
	byName := map[string]labVM{}
	for _, vm := range lab.machines() {
		byName[vm.Name] = vm
	}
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
	switch mode {
	case "create":
		for _, name := range names {
			if _, ok := byName[name]; ok {
				continue
			}
			job, vm, err := lab.create(labCreateRequest{Name: name, ImageID: imageID, CPUs: 2, MemoryMB: 2048, DiskGB: 20, Username: "lab", Start: true, LabNetwork: true}, Panel{})
			if err != nil {
				t.Fatal(err)
			}
			waitJob(job, "creating "+name)
			byName[name] = vm
		}
	case "start":
		for _, name := range names {
			vm, ok := byName[name]
			if !ok {
				t.Fatalf("no machine %s", name)
			}
			if lab.status(vm) == "running" {
				continue
			}
			if err := lab.power(vm.ID, "start"); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range names {
			vm := byName[name]
			labWaitFor(t, 5*time.Minute, name+" answering SSH", func() bool {
				_, err := lab.runSSH(t.Context(), vm, "true", 20*time.Second)
				return err == nil
			})
		}
	case "remove":
		for _, name := range names {
			if vm, ok := byName[name]; ok {
				if err := lab.remove(vm.ID); err != nil {
					t.Error(err)
				}
			}
		}
		os.Remove(filepath.Join(dir, "ha-machines.json"))
		return
	default:
		t.Fatalf("unknown SP_LAB_HA=%s", mode)
	}
	type machine struct {
		Name       string `json:"name"`
		ID         string `json:"id"`
		SSHPort    int    `json:"sshPort"`
		User       string `json:"user"`
		Key        string `json:"key"`
		KnownHosts string `json:"knownHosts"`
		LabIP      string `json:"labIp"`
	}
	out := []machine{}
	for _, name := range names {
		vm, _ := lab.machine(byName[name].ID)
		out = append(out, machine{Name: vm.Name, ID: vm.ID, SSHPort: vm.SSHPort, User: vm.Username, Key: lab.keyPath(), KnownHosts: filepath.Join(lab.root, "known_hosts"), LabIP: vm.LabIP})
	}
	data, _ := json.MarshalIndent(out, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "ha-machines.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", data)
	// The machines run under this process' QEMUs only while the lab's
	// switch serves them: keep it up for the K8s test when asked.
	if wait := os.Getenv("SP_LAB_HA_HOLD"); wait != "" {
		duration, _ := time.ParseDuration(wait)
		t.Logf("holding the lab switch for %s", duration)
		// The K8s test asks for a machine it powered off to start again
		// by writing ha-start-<name> here.
		for deadline := time.Now().Add(duration); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
			for _, name := range names {
				request := filepath.Join(dir, "ha-start-"+name)
				if _, err := os.Stat(request); err != nil {
					continue
				}
				os.Remove(request)
				vm, _ := lab.machine(byName[name].ID)
				err := lab.power(vm.ID, "start")
				t.Logf("starting %s on request: %v", name, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "ha-done")); err == nil {
				os.Remove(filepath.Join(dir, "ha-done"))
				return
			}
		}
	}
}
