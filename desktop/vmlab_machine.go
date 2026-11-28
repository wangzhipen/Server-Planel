//go:build windows

package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// ---- disks ----

// createOverlay makes the machine's disk: a qcow2 file that reads the base
// image and keeps only what the machine writes, grown to the chosen size.
func createOverlay(ctx context.Context, system, base, disk string, sizeGB int) error {
	// qemu reads a relative backing path from the disk's own folder.
	if absolute, err := filepath.Abs(base); err == nil {
		base = absolute
	}
	command := exec.CommandContext(ctx, qemuImgFor(system), "create", "-f", "qcow2", "-F", "qcow2", "-b", base, disk, strconv.Itoa(sizeGB)+"G")
	command.SysProcAttr = hiddenProcess()
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img could not create the disk: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

// ---- first boot ----

func labMetaData(vm labVM) string {
	return "instance-id: sp-lab-" + vm.ID + "\nlocal-hostname: " + vm.Name + "\n"
}

func yamlString(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

// labUserData is the machine's cloud-config: its name, the lab's user with
// the lab key (and a password when one was chosen), China time, and the
// panel's Agent so the machine joins the panel by itself.
func labUserData(vm labVM, image labImage, publicKey, passwordHash, agentCommand string) string {
	var out strings.Builder
	out.WriteString("#cloud-config\n")
	out.WriteString("hostname: " + yamlString(vm.Name) + "\n")
	out.WriteString("fqdn: " + yamlString(vm.Name) + "\n")
	out.WriteString("manage_etc_hosts: true\n")
	out.WriteString("timezone: Asia/Shanghai\n")
	out.WriteString("users:\n")
	out.WriteString("  - name: " + yamlString(vm.Username) + "\n")
	out.WriteString("    shell: /bin/bash\n")
	out.WriteString("    sudo: \"ALL=(ALL) NOPASSWD:ALL\"\n")
	out.WriteString("    lock_passwd: " + strconv.FormatBool(passwordHash == "") + "\n")
	out.WriteString("    ssh_authorized_keys:\n")
	out.WriteString("      - " + yamlString(publicKey) + "\n")
	if passwordHash != "" {
		out.WriteString("ssh_pwauth: true\n")
		out.WriteString("chpasswd:\n  expire: false\n  users:\n")
		out.WriteString("    - name: " + yamlString(vm.Username) + "\n      password: " + yamlString(passwordHash) + "\n      type: hash\n")
	} else {
		out.WriteString("ssh_pwauth: false\n")
	}
	out.WriteString("growpart:\n  mode: auto\n  devices: [\"/\"]\n")
	out.WriteString(labAptMirror(image))
	// Each step is its own entry, so one that fails does not stop the next;
	// everything goes to one log the lab reads when something is missing.
	logged := func(script string) string {
		return "  - [sh, -c, " + yamlString("{ "+script+"; } >>/var/log/server-panel-lab.log 2>&1") + "]\n"
	}
	out.WriteString("runcmd:\n")
	if image.Family == "rhel" {
		out.WriteString(logged("rpm -q curl qemu-guest-agent >/dev/null 2>&1 || dnf install -y -q curl qemu-guest-agent"))
	} else {
		// When the near mirror cannot be reached (a proxy that blocks it, an
		// outage), fall back to the distribution's own servers and try again.
		install := "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl qemu-guest-agent"
		upstream := "sed -i -e 's#https://mirrors.ustc.edu.cn/ubuntu/#http://archive.ubuntu.com/ubuntu/#g' /etc/apt/sources.list /etc/apt/sources.list.d/* 2>/dev/null"
		out.WriteString(logged("command -v curl >/dev/null 2>&1 && command -v qemu-ga >/dev/null 2>&1 || { " + install + " || { echo 'mirror failed, using upstream'; " + upstream + "; " + install + "; }; }"))
	}
	// The unit starts when its virtio channel appears; start it now too.
	out.WriteString(logged("systemctl start qemu-guest-agent"))
	if vm.LabIP != "" {
		out.WriteString(logged(labNetScript(vm)))
	}
	if agentCommand != "" {
		out.WriteString(logged(agentCommand))
	}
	if vm.Script != "" {
		out.WriteString("  - [sh, -c, " + yamlString(labScriptRun(vm.Script)) + "]\n")
	}
	out.WriteString("final_message: \"Server Panel lab machine " + vm.Name + " is up after $UPTIME seconds\"\n")
	return out.String()
}

// labAptMirror points Ubuntu at USTC's mirror, so first-boot packages and
// later updates come quickly from inside China. Rocky picks a near mirror
// itself through its mirror lists.
func labAptMirror(image labImage) string {
	if !strings.HasPrefix(image.ID, "ubuntu") {
		return ""
	}
	mirror := "https://mirrors.ustc.edu.cn/ubuntu/"
	return "apt:\n  primary:\n    - arches: [default]\n      uri: " + mirror + "\n  security:\n    - arches: [default]\n      uri: " + mirror + "\n"
}

// ---- the lab key ----

func (l *Lab) keyPath() string { return filepath.Join(l.root, "lab_ed25519") }

// publicKey returns the lab key's authorized_keys line, making the key the
// first time. The private half never leaves this computer.
func (l *Lab) publicKey() (string, error) {
	// Two machines created at once must not each make a key: the second
	// would replace the first, and the first machine would trust a key
	// that no longer exists.
	l.keyMu.Lock()
	defer l.keyMu.Unlock()
	if data, err := os.ReadFile(l.keyPath() + ".pub"); err == nil {
		if _, err := os.Stat(l.keyPath()); err == nil {
			return strings.TrimSpace(string(data)), nil
		}
	}
	if err := os.MkdirAll(l.root, 0o700); err != nil {
		return "", err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	comment := "server-panel-lab"
	if err := os.WriteFile(l.keyPath(), openSSHPrivateKey(public, private, comment), 0o600); err != nil {
		return "", err
	}
	// OpenSSH refuses a key others can read, and a file inherits its
	// folder's permissions; keep it to this user alone.
	if err := ownerOnly(l.keyPath()); err != nil {
		os.Remove(l.keyPath())
		return "", fmt.Errorf("could not protect the lab key: %w", err)
	}
	line := authorizedKey(public, comment)
	// The public half goes last and whole (temporary file, then rename):
	// its presence is what says the key is complete.
	if err := os.WriteFile(l.keyPath()+".pub.tmp", []byte(line+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(l.keyPath()+".pub.tmp", l.keyPath()+".pub"); err != nil {
		os.Remove(l.keyPath() + ".pub.tmp")
		return "", err
	}
	return line, nil
}

// ownerOnly replaces a file's permissions with full control for the current
// user and nothing inherited.
func ownerOnly(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func sshString(value []byte) []byte {
	out := make([]byte, 4+len(value))
	binary.BigEndian.PutUint32(out, uint32(len(value)))
	copy(out[4:], value)
	return out
}

func ed25519Blob(public ed25519.PublicKey) []byte {
	return append(sshString([]byte("ssh-ed25519")), sshString(public)...)
}

func authorizedKey(public ed25519.PublicKey, comment string) string {
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(ed25519Blob(public)) + " " + comment
}

// openSSHPrivateKey writes the key in OpenSSH's own unencrypted format, which
// Windows' ssh.exe reads.
func openSSHPrivateKey(public ed25519.PublicKey, private ed25519.PrivateKey, comment string) []byte {
	check := make([]byte, 4)
	_, _ = rand.Read(check)
	var inner []byte
	inner = append(inner, check...)
	inner = append(inner, check...)
	inner = append(inner, sshString([]byte("ssh-ed25519"))...)
	inner = append(inner, sshString(public)...)
	inner = append(inner, sshString(private)...)
	inner = append(inner, sshString([]byte(comment))...)
	for pad := byte(1); len(inner)%8 != 0; pad++ {
		inner = append(inner, pad)
	}
	var body []byte
	body = append(body, []byte("openssh-key-v1\x00")...)
	body = append(body, sshString([]byte("none"))...)
	body = append(body, sshString([]byte("none"))...)
	body = append(body, sshString(nil)...)
	body = append(body, 0, 0, 0, 1)
	body = append(body, sshString(ed25519Blob(public))...)
	body = append(body, sshString(inner)...)
	encoded := base64.StdEncoding.EncodeToString(body)
	var out strings.Builder
	out.WriteString("-----BEGIN OPENSSH PRIVATE KEY-----\n")
	for len(encoded) > 70 {
		out.WriteString(encoded[:70] + "\n")
		encoded = encoded[70:]
	}
	out.WriteString(encoded + "\n-----END OPENSSH PRIVATE KEY-----\n")
	return []byte(out.String())
}

// ---- running ----

func qemuPath(value string) string { return strings.ReplaceAll(value, ",", ",,") }

// qemuArgs is the machine's QEMU command line. Every listening socket is on
// this computer's loopback only.
func qemuArgs(vm labVM, dir, accel, cpu string) []string {
	args := []string{
		"-name", qemuPath(vm.Name) + ",process=sp-lab-" + vm.ID,
		"-machine", "q35",
	}
	if accel == "whpx" {
		args = append(args, "-accel", "whpx,kernel-irqchip=off")
	} else {
		args = append(args, "-accel", "tcg,thread=multi")
	}
	if cpu != "" {
		args = append(args, "-cpu", cpu)
	}
	args = append(args,
		"-smp", strconv.Itoa(vm.CPUs),
		"-m", strconv.Itoa(vm.MemoryMB),
		// The system disk boots first (data disks are blank). Its drive keeps
		// the name QEMU gave it before, virtio0, which snapshots use.
		"-drive", "file="+qemuPath(filepath.Join(dir, "disk.qcow2"))+",if=none,id=virtio0,format=qcow2,discard=unmap",
		"-device", "virtio-blk-pci,drive=virtio0,bootindex=0",
		// The seed is a virtio disk, not a CD: the minimal images' kernel
		// (linux-kvm) has no driver for q35's SATA CD-ROM.
		"-drive", "file="+qemuPath(filepath.Join(dir, "seed.iso"))+",if=none,id=virtio1,format=raw,readonly=on",
		"-device", "virtio-blk-pci,drive=virtio1",
		"-netdev", "user,id=n0,hostname="+vm.Name+restrictArg(vm)+forwardArgs(vm),
		"-device", "virtio-net-pci,netdev=n0,mac="+vm.MAC,
		"-device", "virtio-rng-pci",
		// Reports the memory the system inside uses (see sampleLoop).
		"-device", "virtio-balloon-pci,id=balloon0",
		// A guest kernel panic ends QEMU with a failure, which the watchdog
		// treats as a crash and starts the machine again.
		"-device", "pvpanic-pci", "-action", "reboot=shutdown,panic=exit-failure",
		"-rtc", "base=utc",
		"-display", "none",
		// The serial console is also written to serial.log, so a boot that
		// went wrong can be read afterwards.
		"-chardev", "socket,id=serial0,host=127.0.0.1,port="+strconv.Itoa(vm.SerialPort)+",server=on,wait=off,logfile="+qemuPath(filepath.Join(dir, "serial.log"))+",logappend=on",
		"-serial", "chardev:serial0",
		// qemu-guest-agent: clean shutdowns and a heartbeat from inside.
		"-device", "virtio-serial-pci",
		"-chardev", "socket,id=qga0,host=127.0.0.1,port="+strconv.Itoa(vm.AgentPort)+",server=on,wait=off",
		"-device", "virtserialport,chardev=qga0,name=org.qemu.guest_agent.0",
		"-qmp", "tcp:127.0.0.1:"+strconv.Itoa(vm.QMPPort)+",server=on,wait=off",
	)
	return append(args, dataDiskArgs(vm, dir)...)
}

// cpuModels are tried in order the first time a machine starts with an
// accelerator; the one that works is remembered.
func cpuModels(accel, remembered string) []string {
	if accel != "whpx" {
		// RHEL 9 and its rebuilds need x86-64-v2, which the default model lacks.
		return []string{"max"}
	}
	models := []string{"host", "max", "EPYC", "Skylake-Client", ""}
	if remembered != "" {
		models = append([]string{remembered}, models...)
	}
	return models
}

// portFree says whether nothing listens on the loopback port now.
func portFree(port int) bool {
	listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

const (
	createNoWindow         = 0x08000000
	createNewProcessGroup  = 0x00000200
	createBreakawayFromJob = 0x01000000
	stillActive            = 259
)

// processAlive says whether pid is still a running QEMU (and not a process
// that took the number over).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if windows.GetExitCodeProcess(handle, &code) != nil || code != stillActive {
		return false
	}
	buffer := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buffer))
	if windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size) != nil {
		return false
	}
	return strings.EqualFold(filepath.Base(windows.UTF16ToString(buffer[:size])), "qemu-system-x86_64.exe")
}

func (l *Lab) running(vm labVM) bool { return processAlive(vm.PID) }

// start runs the machine's QEMU, detached so the machine keeps running when
// the client closes.
func (l *Lab) start(id string) error {
	if l.isBusy(labStorageTarget) {
		return errors.New("the lab is moving to another folder; wait until it finishes")
	}
	if !l.claim(id, "starting") {
		return errors.New("the machine is busy")
	}
	err := l.boot(id)
	l.release(id)
	if err != nil {
		return err
	}
	// Joined to the lab network while it was off: set the card up inside.
	if vm, e := l.machine(id); e == nil && vm.LabNetPending && vm.LabIP != "" {
		_, _ = l.startJob("network", id, "Setting up the lab network of "+vm.Name, func(ctx context.Context, job *labJob) error {
			return l.applyLabNetwork(ctx, job, id)
		})
	}
	return nil
}

// boot starts QEMU for a machine the caller holds (a job or a claim).
func (l *Lab) boot(id string) error {
	l.vmMu.Lock()
	defer l.vmMu.Unlock()
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if l.running(vm) {
		return nil
	}
	engine := l.refreshEngine(true)
	if !engine.Found {
		return errors.New("install QEMU first")
	}
	// QEMU takes the machine's memory from Windows as it is used; starting
	// with less free than that only ends in Windows paging everything out.
	if engine.FreeMB > 0 && int64(vm.MemoryMB)+256 > engine.FreeMB {
		return fmt.Errorf("this computer has %d MB of memory free and %s needs %d MB; close programs or other machines first", engine.FreeMB, vm.Name, vm.MemoryMB)
	}
	// It would be paused at its first writes.
	if engine.DiskFree > 0 && engine.DiskFree < labBootMinFreeMB {
		return fmt.Errorf("the disk holding the lab has only %d MB free; free some space first", engine.DiskFree)
	}
	// Its QEMU went away while it was meant to run: check the disks first.
	if err := l.prepareAfterUncleanStop(&vm, engine); err != nil {
		return err
	}
	taken := map[int]bool{}
	for _, port := range []*int{&vm.SSHPort, &vm.SerialPort, &vm.QMPPort, &vm.AgentPort} {
		if *port == 0 || taken[*port] || !portFree(*port) {
			if *port, err = freePort(); err != nil {
				return err
			}
		}
		taken[*port] = true
	}
	dir := l.vmDir(id)
	rotateLabLog(filepath.Join(dir, "serial.log"), 8<<20)
	pendingSeed(dir)
	// A forward whose port another program took meanwhile would keep QEMU
	// from starting at all; the machine starts without it and says so.
	launch := vm
	launch.Forwards = nil
	var skipped []string
	for _, forward := range vm.Forwards {
		if forward.Proto == "tcp" && !portFree(forward.HostPort) {
			skipped = append(skipped, strconv.Itoa(forward.HostPort))
			continue
		}
		launch.Forwards = append(launch.Forwards, forward)
	}
	if len(skipped) > 0 {
		vm.Event, vm.EventDetail, vm.EventAt = labEventForwardSkipped, "ports "+strings.Join(skipped, ", ")+" are used by another program", time.Now()
		appendHistory(&vm, labHistory{Kind: labEventForwardSkipped, Detail: vm.EventDetail})
	}
	l.mu.Lock()
	remembered := l.settings.WHPXCPU
	l.mu.Unlock()
	var netArgs []string
	if vm.LabIP != "" {
		l.ensureSwitch()
		port, _ := l.switchPort()
		netArgs = labNetArgs(vm, port)
	}
	var failures []string
	for _, cpu := range cpuModels(engine.Accel, remembered) {
		pid, output, err := launchQEMU(engine.Path, append(qemuArgs(launch, dir, engine.Accel, cpu), netArgs...), filepath.Join(dir, "qemu.log"))
		if err != nil {
			failures = append(failures, describeCPU(cpu)+": "+output)
			continue
		}
		vm.PID, vm.Accel, vm.StartedAt, vm.Want, vm.RestartNeeded = pid, engine.Accel, time.Now(), "running", false
		if engine.Accel == "whpx" && cpu != remembered {
			l.mu.Lock()
			l.settings.WHPXCPU = cpu
			l.mu.Unlock()
			_ = l.saveSettings()
		}
		return l.saveMachine(vm)
	}
	// Hardware acceleration refused every CPU model (WHPX and QEMU disagree on
	// some processors, AMD ones most): start without it rather than not at
	// all, and say so on the machine.
	if engine.Accel == "whpx" {
		for _, cpu := range cpuModels("tcg", "") {
			pid, output, err := launchQEMU(engine.Path, append(qemuArgs(launch, dir, "tcg", cpu), netArgs...), filepath.Join(dir, "qemu.log"))
			if err != nil {
				failures = append(failures, "without acceleration: "+output)
				continue
			}
			vm.PID, vm.Accel, vm.StartedAt, vm.Want, vm.RestartNeeded = pid, "tcg", time.Now(), "running", false
			vm.Event, vm.EventDetail, vm.EventAt = labEventAccelFallback, firstLine(strings.Join(failures, "; ")), time.Now()
			appendHistory(&vm, labHistory{Kind: labEventAccelFallback, Detail: vm.EventDetail})
			logf("vmlab: %s started without hardware acceleration: %s", vm.Name, strings.Join(failures, "; "))
			return l.saveMachine(vm)
		}
	}
	return errors.New("QEMU did not start: " + strings.Join(failures, "; "))
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

func describeCPU(cpu string) string {
	if cpu == "" {
		return "default CPU"
	}
	return cpu
}

// launchQEMU starts QEMU and watches it for a few seconds: a bad option or
// an accelerator that refuses the CPU model makes it exit straight away.
func launchQEMU(program string, args []string, logPath string) (int, string, error) {
	logFile, err := os.Create(logPath)
	if err != nil {
		return 0, "", err
	}
	defer logFile.Close()
	command := exec.Command(program, args...)
	command.Dir = filepath.Dir(program)
	command.Stdout, command.Stderr = logFile, logFile
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | createNewProcessGroup | createBreakawayFromJob}
	if err := command.Start(); err != nil {
		// Not allowed to leave the client's job: start inside it instead.
		command = exec.Command(program, args...)
		command.Dir = filepath.Dir(program)
		command.Stdout, command.Stderr = logFile, logFile
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | createNewProcessGroup}
		if err := command.Start(); err != nil {
			err = explainLaunchError(err, program)
			return 0, err.Error(), err
		}
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	select {
	case <-exited:
		data, _ := os.ReadFile(logPath)
		message := strings.TrimSpace(string(data))
		if len(message) > 400 {
			message = message[len(message)-400:]
		}
		if message == "" {
			message = "exited at once"
		}
		return 0, message, errors.New(message)
	case <-time.After(4 * time.Second):
		return command.Process.Pid, "", nil
	}
}

// ---- QMP: QEMU's control socket ----

func qmp(port int, command string, arguments map[string]any) (json.RawMessage, error) {
	if port == 0 {
		return nil, errors.New("the machine is not running")
	}
	connection, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReader(connection)
	read := func() (map[string]json.RawMessage, error) {
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return nil, err
			}
			var message map[string]json.RawMessage
			if json.Unmarshal(line, &message) != nil {
				continue
			}
			if _, event := message["event"]; event {
				continue
			}
			return message, nil
		}
	}
	if _, err := read(); err != nil { // greeting
		return nil, err
	}
	send := func(name string, args map[string]any) (json.RawMessage, error) {
		request := map[string]any{"execute": name}
		if args != nil {
			request["arguments"] = args
		}
		data, _ := json.Marshal(request)
		if _, err := connection.Write(append(data, '\n')); err != nil {
			return nil, err
		}
		answer, err := read()
		if err != nil {
			return nil, err
		}
		if problem, failed := answer["error"]; failed {
			return nil, errors.New(string(problem))
		}
		return answer["return"], nil
	}
	if _, err := send("qmp_capabilities", nil); err != nil {
		return nil, err
	}
	return send(command, arguments)
}

// status is stopped, running or paused.
func (l *Lab) status(vm labVM) string {
	if !l.running(vm) {
		return "stopped"
	}
	answer, err := qmp(vm.QMPPort, "query-status", nil)
	if err != nil {
		return "running"
	}
	var state struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(answer, &state) == nil && (state.Status == "paused" || state.Status == "suspended" || state.Status == "io-error") {
		return "paused"
	}
	return "running"
}

// power carries out a power action on a machine.
func (l *Lab) power(id, action string) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if l.isBusy(id) {
		return errors.New("the machine is busy")
	}
	if l.isBusy(labStorageTarget) {
		return errors.New("the lab is moving to another folder; wait until it finishes")
	}
	if action == "start" {
		return l.start(id)
	}
	if !l.running(vm) {
		return errors.New("the machine is not running")
	}
	if action == "shutdown" || action == "poweroff" {
		// Asked to stop: the watchdog must not bring it back.
		if err := l.updateMachine(id, func(vm *labVM) { vm.Want = "stopped" }); err != nil {
			return err
		}
	}
	switch action {
	case "shutdown":
		err = askShutdown(vm)
	case "reboot":
		return l.reboot(id, true)
	case "pause":
		_, err = qmp(vm.QMPPort, "stop", nil)
	case "resume":
		_, err = qmp(vm.QMPPort, "cont", nil)
	case "poweroff":
		err = l.kill(vm)
	default:
		return errors.New("unknown action")
	}
	return err
}

// reboot restarts a machine as a fresh QEMU. Resetting a running QEMU can
// leave WHPX unable to bring up the second CPU, so the guest hangs early in
// boot; QEMU therefore runs with reboot=shutdown and every restart starts
// it anew. When clean, the system inside is asked to shut down first.
func (l *Lab) reboot(id string, clean bool) error {
	if !l.claim(id, "restarting") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if clean && askShutdown(vm) == nil {
		for wait := 0; wait < 120 && l.running(vm); wait++ {
			time.Sleep(500 * time.Millisecond)
		}
	}
	if err := l.kill(vm); err != nil {
		return err
	}
	return l.boot(id)
}

// kill ends QEMU at once: through QMP, or by ending the process.
func (l *Lab) kill(vm labVM) error {
	if _, err := qmp(vm.QMPPort, "quit", nil); err == nil {
		for wait := 0; wait < 20 && l.running(vm); wait++ {
			time.Sleep(150 * time.Millisecond)
		}
	}
	if !l.running(vm) {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(vm.PID))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.TerminateProcess(handle, 1)
}

func (l *Lab) remove(id string) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if !l.claim(id, "deleting") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	if l.isBusy(labStorageTarget) {
		return errors.New("the lab is moving to another folder; wait until it finishes")
	}
	if l.running(vm) {
		if err := l.kill(vm); err != nil {
			return err
		}
		for wait := 0; wait < 20 && l.running(vm); wait++ {
			time.Sleep(250 * time.Millisecond)
		}
	}
	if vm.Building {
		return os.RemoveAll(l.vmDir(id))
	}
	return l.toTrash(vm)
}

// sshProgram is Windows' own OpenSSH client.
func sshProgram() (string, error) {
	program := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe")
	if _, err := os.Stat(program); err == nil {
		return program, nil
	}
	if found, err := exec.LookPath("ssh.exe"); err == nil {
		return found, nil
	}
	return "", errors.New("Windows' OpenSSH client (ssh.exe) is not installed")
}

// sshArgs log in to a machine with the lab key; remote, when given, is one
// command to run instead of a shell.
func (l *Lab) sshArgs(vm labVM, remote string) []string {
	args := []string{"-i", l.keyPath(), "-p", strconv.Itoa(vm.SSHPort),
		"-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile=" + filepath.Join(l.root, "known_hosts"),
		"-o", "HostKeyAlias=sp-lab-" + vm.ID, "-o", "ServerAliveInterval=30"}
	if remote != "" {
		args = append(args, "-o", "BatchMode=yes", "-o", "ConnectTimeout=10")
	}
	args = append(args, vm.Username+"@127.0.0.1")
	if remote != "" {
		args = append(args, remote)
	}
	return args
}

// commandLine joins a program and its arguments the way Windows splits them.
func commandLine(program string, args []string) string {
	parts := []string{syscall.EscapeArg(program)}
	for _, arg := range args {
		parts = append(parts, syscall.EscapeArg(arg))
	}
	return strings.Join(parts, " ")
}

// enroll runs the panel's Agent install one-liner on a running machine over
// SSH, for a machine created without it or whose first-boot token expired.
func (l *Lab) enroll(id, agentCommand string) (*labJob, error) {
	vm, err := l.machine(id)
	if err != nil {
		return nil, err
	}
	if agentCommand == "" || !validAgentCommand(agentCommand) {
		return nil, errors.New("the Agent install command is not the panel's own")
	}
	if !l.running(vm) {
		return nil, errors.New("start the machine first")
	}
	return l.startJob("enroll", id, "Installing the Agent on "+vm.Name, func(ctx context.Context, job *labJob) error {
		output, err := l.runSSH(ctx, vm, "sudo sh -c "+shellQuote(guestAgentCommand(agentCommand)), 15*time.Minute)
		if err != nil {
			return fmt.Errorf("the install did not finish: %s", clip(output, 600))
		}
		if err := l.agentRunning(ctx, vm); err != nil {
			l.recordEvent(id, labEventAgentFailed, err.Error(), nil)
			return err
		}
		l.recordEvent(id, labEventReady, "", func(vm *labVM) { vm.Agent = true })
		return nil
	})
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}
