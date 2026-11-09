//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestLabEndToEnd runs a real machine on this computer: it downloads an
// official image, creates and boots a machine, logs in, checks the network,
// the first-boot settings and the Agent install path, then exercises power
// actions and the watchdog. It takes minutes and real disk, so it runs only
// with SP_LAB_E2E=1; SP_LAB_E2E_DIR keeps images between runs.
func TestLabEndToEnd(t *testing.T) {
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
	engine := lab.refreshEngine(true)
	if !engine.Found {
		t.Skip("QEMU is not installed")
	}
	t.Logf("engine: QEMU %s, accel %s, %d MB free", engine.Version, engine.Accel, engine.FreeMB)

	// A stand-in for the panel on this computer's loopback: the guest must
	// reach it through 10.0.2.2 and run its install script with sudo.
	var hits atomic.Int32
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/agent/linux/install.sh" {
			hits.Add(1)
			// Stands in for the Agent: a service under the Agent's unit name.
			_, _ = writer.Write([]byte("#!/bin/sh\nset -e\necho \"panel=$PANEL_URL user=$(id -un)\" > /var/lib/sp-lab-e2e\n" +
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

	secret := make([]byte, 8)
	_, _ = rand.Read(secret)
	name := "e2e-" + hex.EncodeToString(secret[:2])
	job, vm, err := lab.create(labCreateRequest{Name: name, ImageID: imageID, CPUs: 2, MemoryMB: 2048, DiskGB: 12, Username: "lab", Password: hex.EncodeToString(secret), AgentCommand: agent, Start: true}, Panel{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() && os.Getenv("SP_LAB_E2E_KEEP") != "" {
			t.Logf("kept %s for a look: ssh -i %s -p %d lab@127.0.0.1", vm.Name, lab.keyPath(), vm.SSHPort)
			return
		}
		if err := lab.remove(vm.ID); err != nil {
			t.Errorf("remove: %v", err)
		}
	}()
	labWaitFor(t, 45*time.Minute, "the machine to be created", func() bool {
		for _, current := range lab.jobList() {
			if current.ID == job.ID {
				if current.State == "failed" {
					t.Fatalf("create failed: %s", current.Error)
				}
				return current.State == "done"
			}
		}
		return false
	})
	vm, _ = lab.machine(vm.ID)
	t.Logf("%s runs as pid %d (ssh %d, serial %d)", vm.Name, vm.PID, vm.SSHPort, vm.SerialPort)
	if vm.Event != labEventReady {
		t.Fatalf("the create job ended without the machine being ready: %q %s", vm.Event, vm.EventDetail)
	}

	program, err := sshProgram()
	if err != nil {
		t.Fatal(err)
	}
	ssh := func(command string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		current, _ := lab.machine(vm.ID)
		run := exec.CommandContext(ctx, program, lab.sshArgs(current, command)...)
		run.SysProcAttr = hiddenProcess()
		output, err := run.CombinedOutput()
		return strings.TrimSpace(string(output)), err
	}
	mustSSH := func(command string) string {
		output, err := ssh(command)
		if err != nil {
			t.Fatalf("%s: %v\n%s", command, err, output)
		}
		return output
	}
	waitSSH := func(what string) {
		labWaitFor(t, 10*time.Minute, what, func() bool { _, err := ssh("true"); return err == nil })
	}
	waitSSH("SSH to answer")

	// First boot finished, with our settings.
	if status := mustSSH("cloud-init status --wait --long || true"); !strings.Contains(status, "done") {
		t.Fatalf("cloud-init did not finish cleanly:\n%s\n%s", status, mustSSH("sudo tail -40 /var/log/cloud-init-output.log"))
	}
	if got := mustSSH("hostname"); got != name {
		t.Fatalf("hostname %q", got)
	}
	mustSSH("sudo -n true")
	if got := mustSSH("timedatectl show -p Timezone --value 2>/dev/null || cat /etc/timezone"); got != "Asia/Shanghai" {
		t.Fatalf("timezone %q", got)
	}
	if got := mustSSH("passwd -S lab 2>/dev/null || sudo passwd -S lab"); !strings.Contains(got, " P ") && !strings.Contains(got, " PS ") {
		t.Fatalf("the password is not set: %q", got)
	}
	if got := mustSSH("sudo sshd -T | grep -i '^passwordauthentication'"); !strings.Contains(got, "yes") {
		t.Fatalf("password logins are off: %q", got)
	}
	size := mustSSH("df -BG --output=size / | tail -1")
	if gigabytes, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(size), "G")); err != nil || gigabytes < 10 {
		t.Fatalf("the root disk did not grow to the 12 GB asked for: %q", size)
	}

	// The panel's install one-liner ran with sudo, reaching this computer.
	if got := mustSSH("sudo cat /var/lib/sp-lab-e2e"); !strings.Contains(got, "panel=http://10.0.2.2:") || !strings.Contains(got, "user=root") {
		t.Fatalf("the Agent install did not run as expected: %q (log: %s)", got, mustSSH("sudo cat /var/log/server-panel-lab.log"))
	}
	if hits.Load() == 0 {
		t.Fatal("the guest never fetched the install script")
	}

	// The internet, by name.
	if got := mustSSH("for u in https://deb.debian.org/ https://github.com/ https://mirrors.ustc.edu.cn/; do c=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' $u 2>/dev/null); [ \"$c\" = 200 ] && { echo 200; break; }; done; true"); got != "200" {
		t.Fatalf("no internet from the guest: %q", got)
	}
	t.Logf("network: DNS and HTTPS work; %s", mustSSH("ip -4 -o addr show scope global | awk '{print $2, $4}'"))

	// The serial console gives a login prompt.
	serial, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(vm.SerialPort), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = serial.Write([]byte("\r"))
	_ = serial.SetReadDeadline(time.Now().Add(15 * time.Second))
	var console strings.Builder
	buffer := make([]byte, 4096)
	for !strings.Contains(console.String(), "login:") {
		count, err := serial.Read(buffer)
		console.Write(buffer[:count])
		if err != nil {
			break
		}
	}
	serial.Close()
	if !strings.Contains(console.String(), "login:") {
		t.Fatalf("no login prompt on the serial console: %q", console.String())
	}

	// The guest agent answers, and the serial console is kept in a log.
	if _, err := guestAgent(vm.AgentPort, "guest-ping", nil, 5*time.Second); err != nil {
		t.Fatalf("the guest agent does not answer: %v (%s)", err, mustSSH("systemctl status qemu-guest-agent --no-pager | head -5"))
	}
	if text, _ := lab.machineLog(vm.ID, "serial"); !strings.Contains(text, "login:") {
		t.Fatalf("serial.log has no login prompt: %q", clip(text, 400))
	}

	// A port forward added while running reaches the machine at once
	// (SSH's banner on port 22), and is gone once removed.
	forwardPort, _ := freePort()
	if err := lab.addForward(vm.ID, labForward{Proto: "tcp", HostPort: forwardPort, GuestPort: 22}); err != nil {
		t.Fatal(err)
	}
	banner := func() string {
		connection, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(forwardPort), 3*time.Second)
		if err != nil {
			return ""
		}
		defer connection.Close()
		_ = connection.SetReadDeadline(time.Now().Add(5 * time.Second))
		line := make([]byte, 64)
		count, _ := connection.Read(line)
		return string(line[:count])
	}
	if got := banner(); !strings.HasPrefix(got, "SSH-2.0") {
		t.Fatalf("the forward did not reach the machine: %q", got)
	}
	if err := lab.removeForward(vm.ID, "tcp", forwardPort); err != nil {
		t.Fatal(err)
	}
	if got := banner(); got != "" {
		t.Fatalf("the removed forward still answers: %q", got)
	}

	// A live snapshot, then a change, then going back: the change is gone and
	// the machine runs again.
	if err := lab.takeSnapshot(vm.ID, "clean"); err != nil {
		t.Fatal(err)
	}
	mustSSH("echo changed | sudo tee /etc/sp-lab-marker >/dev/null && sync")
	if err := lab.revertSnapshot(vm.ID, "clean"); err != nil {
		t.Fatal(err)
	}
	vm, _ = lab.machine(vm.ID)
	if !lab.running(vm) || vm.Want != "running" {
		t.Fatalf("not running after going back: want %q", vm.Want)
	}
	waitSSH("SSH after going back to a snapshot")
	if got, _ := ssh("cat /etc/sp-lab-marker 2>/dev/null || echo gone"); got != "gone" {
		t.Fatalf("the change survived going back: %q", got)
	}
	if snapshots, err := lab.snapshots(vm.ID); err != nil || len(snapshots) != 1 || snapshots[0].Name != "clean" {
		t.Fatalf("snapshots: %+v %v", snapshots, err)
	}
	if err := lab.deleteSnapshot(vm.ID, "clean"); err != nil {
		t.Fatal(err)
	}
	if snapshots, _ := lab.snapshots(vm.ID); len(snapshots) != 0 {
		t.Fatalf("snapshot not deleted: %+v", snapshots)
	}

	// Settings change after creation: a live rename and disk growth, a new
	// password, and CPUs that apply at the restart below.
	if shadow := mustSSH("sudo getent shadow lab | cut -d: -f2"); shadow != vm.PasswordHash || !strings.HasPrefix(shadow, "$6$") {
		t.Fatalf("the shadow hash is not the lab's: %q", shadow)
	}
	before := mustSSH("df -BG --output=size / | tail -1")
	notes, err := lab.reconfigure(vm.ID, labConfigRequest{Name: name + "-r", DiskGB: 16, CPUs: 1})
	if err != nil {
		t.Fatal(err)
	}
	vm, _ = lab.machine(vm.ID)
	if got := mustSSH("hostname"); got != name+"-r" || vm.Name != name+"-r" || !vm.RestartNeeded {
		t.Fatalf("after renaming: hostname %q, name %q, restart needed %v, notes %v", got, vm.Name, vm.RestartNeeded, notes)
	}
	if after := mustSSH("df -BG --output=size / | tail -1"); after == before {
		t.Fatalf("the root filesystem did not grow: %s, notes %v", after, notes)
	}
	if err := lab.setPassword(vm.ID, "another-secret-1"); err != nil {
		t.Fatal(err)
	}
	vm, _ = lab.machine(vm.ID)
	if shadow := mustSSH("sudo getent shadow lab | cut -d: -f2"); shadow != vm.PasswordHash {
		t.Fatalf("the new password did not reach the machine: %q", shadow)
	}

	// Restart keeps the machine and its settings.
	boot := mustSSH("cat /proc/sys/kernel/random/boot_id")
	if err := lab.power(vm.ID, "reboot"); err != nil {
		t.Fatal(err)
	}
	labWaitFor(t, 5*time.Minute, "the machine to come back after a restart", func() bool {
		id, err := ssh("cat /proc/sys/kernel/random/boot_id")
		return err == nil && id != boot
	})
	vm, _ = lab.machine(vm.ID)
	if got := mustSSH("nproc; hostname"); got != "1\n"+name+"-r" || vm.RestartNeeded {
		t.Fatalf("after the restart: %q, restart needed %v", got, vm.RestartNeeded)
	}

	// A restart from inside ends QEMU, and the watchdog starts it anew.
	handles := map[string]watchedProcess{}
	lab.watchOnce(handles)
	vm, _ = lab.machine(vm.ID)
	boot = mustSSH("cat /proc/sys/kernel/random/boot_id")
	_, _ = ssh("sudo systemctl reboot")
	labWaitFor(t, 2*time.Minute, "QEMU to end after the guest restarted", func() bool { return !lab.running(vm) })
	lab.watchOnce(handles)
	if current, _ := lab.machine(vm.ID); current.Want != "running" || !lab.running(current) {
		t.Fatalf("not started again after a restart inside: event %q, want %q", current.Event, current.Want)
	}
	labWaitFor(t, 5*time.Minute, "the machine to come back after a restart inside", func() bool {
		id, err := ssh("cat /proc/sys/kernel/random/boot_id")
		return err == nil && id != boot
	})

	// A crash is noticed and the machine started again.
	lab.watchOnce(handles)
	vm, _ = lab.machine(vm.ID)
	terminate(t, vm.PID)
	lab.watchOnce(handles)
	vm, _ = lab.machine(vm.ID)
	if vm.Event != labEventRestarted || !lab.running(vm) {
		t.Fatalf("after a crash: event %q (%s), running %v", vm.Event, vm.EventDetail, lab.running(vm))
	}
	waitSSH("SSH after the crash restart")

	// The system inside powering off leaves the machine off.
	lab.watchOnce(handles)
	_, _ = ssh("sudo systemctl poweroff")
	labWaitFor(t, 2*time.Minute, "QEMU to end after the guest powered off", func() bool { current, _ := lab.machine(vm.ID); return !lab.running(current) })
	lab.watchOnce(handles)
	vm, _ = lab.machine(vm.ID)
	if vm.Event != labEventGuestShutdown || vm.Want != "stopped" || lab.running(vm) {
		t.Fatalf("after the guest powered off: event %q, want %q, running %v", vm.Event, vm.Want, lab.running(vm))
	}

	// Started again it keeps its SSH port; after Windows restarts (here: the
	// process gone while no client watched it) it comes back.
	port := vm.SSHPort
	if err := lab.power(vm.ID, "start"); err != nil {
		t.Fatal(err)
	}
	vm, _ = lab.machine(vm.ID)
	if vm.SSHPort != port {
		t.Fatalf("the SSH port moved from %d to %d", port, vm.SSHPort)
	}
	waitSSH("SSH after starting again")
	terminate(t, vm.PID)
	lab.watchOnce(map[string]watchedProcess{})
	vm, _ = lab.machine(vm.ID)
	if vm.Event != labEventRestored || !lab.running(vm) {
		t.Fatalf("not brought back: event %q (%s)", vm.Event, vm.EventDetail)
	}
	waitSSH("SSH after being brought back")

	// Shutting down from the lab is clean and final.
	if err := lab.power(vm.ID, "shutdown"); err != nil {
		t.Fatal(err)
	}
	labWaitFor(t, 2*time.Minute, "a clean shutdown", func() bool { current, _ := lab.machine(vm.ID); return !lab.running(current) })
	lab.watchOnce(handles)
	vm, _ = lab.machine(vm.ID)
	if vm.Want != "stopped" || lab.running(vm) {
		t.Fatalf("after shutdown: want %q, running %v", vm.Want, lab.running(vm))
	}

	// Snapshots of a machine that is off, and going back while it stays off.
	if err := lab.takeSnapshot(vm.ID, "off"); err != nil {
		t.Fatal(err)
	}
	if err := lab.revertSnapshot(vm.ID, "off"); err != nil {
		t.Fatal(err)
	}
	if vm, _ = lab.machine(vm.ID); lab.running(vm) {
		t.Fatal("going back started a machine that was off")
	}
	if err := lab.deleteSnapshot(vm.ID, "off"); err != nil {
		t.Fatal(err)
	}
}

func labWaitFor(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(3 * time.Second)
	}
}

// terminate ends a QEMU the way a crash would, with a failure exit code.
func terminate(t *testing.T, pid int) {
	t.Helper()
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 3); err != nil {
		t.Fatal(err)
	}
	_, _ = windows.WaitForSingleObject(handle, 10000)
}

// TestLabImport imports downloaded images from SP_LAB_IMPORT_FROM (a folder)
// into the end-to-end lab, the way the page's Import does.
func TestLabImport(t *testing.T) {
	from := os.Getenv("SP_LAB_IMPORT_FROM")
	if os.Getenv("SP_LAB_E2E") == "" || from == "" {
		t.Skip("set SP_LAB_E2E=1 and SP_LAB_IMPORT_FROM to a folder of images")
	}
	dir := os.Getenv("SP_LAB_E2E_DIR")
	if dir == "" {
		dir = `D:\sp-lab-e2e`
	}
	lab := newLab(dir)
	lab.refreshEngine(true)
	for _, image := range labCatalog() {
		found := findImageFile(image, []string{from})
		if found == "" {
			continue
		}
		job, err := lab.importImage(image.ID, from)
		if err != nil {
			t.Logf("%s: %v", image.ID, err)
			continue
		}
		labWaitFor(t, 20*time.Minute, "the import of "+image.ID, func() bool {
			lab.mu.Lock()
			defer lab.mu.Unlock()
			return job.State != "running"
		})
		if job.State != "done" || !imageFileValid(lab.imagePath(image)) {
			t.Fatalf("%s: %s %s", image.ID, job.State, job.Error)
		}
		t.Logf("%s imported from %s", image.ID, found)
	}
}
