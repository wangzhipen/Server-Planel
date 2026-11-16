//go:build windows

package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The seed CD is plain ISO 9660 with the volume label cloud-init looks for
// and its files at the extents the root directory names.
func TestSeedISOLayout(t *testing.T) {
	files := map[string][]byte{"meta-data": []byte("instance-id: x\n"), "user-data": bytes.Repeat([]byte("a"), 5000)}
	image, err := seedISO("cidata", files, time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(image)%isoSector != 0 {
		t.Fatal("image is not whole sectors")
	}
	pvd := image[16*isoSector:]
	if pvd[0] != 1 || string(pvd[1:6]) != "CD001" || strings.TrimSpace(string(pvd[40:72])) != "cidata" {
		t.Fatalf("primary volume descriptor is wrong: %q", pvd[:72])
	}
	if binary.LittleEndian.Uint32(pvd[80:]) != uint32(len(image)/isoSector) || binary.BigEndian.Uint32(pvd[84:]) != uint32(len(image)/isoSector) {
		t.Fatal("volume size is wrong")
	}
	if term := image[17*isoSector:]; term[0] != 255 || string(term[1:6]) != "CD001" {
		t.Fatal("no set terminator")
	}
	rootExtent := binary.LittleEndian.Uint32(pvd[156+2:])
	root := image[int(rootExtent)*isoSector : int(rootExtent+1)*isoSector]
	found := map[string][]byte{}
	for offset := 0; offset < len(root) && root[offset] != 0; offset += int(root[offset]) {
		record := root[offset:]
		nameLength := int(record[32])
		name := string(record[33 : 33+nameLength])
		extent := binary.LittleEndian.Uint32(record[2:])
		size := binary.LittleEndian.Uint32(record[10:])
		if binary.BigEndian.Uint32(record[6:]) != extent || binary.BigEndian.Uint32(record[14:]) != size {
			t.Fatalf("%q: both-endian fields disagree", name)
		}
		if record[25]&2 == 0 {
			found[name] = image[int(extent)*isoSector : int(extent)*isoSector+int(size)]
		}
	}
	if !bytes.Equal(found["META-DATA.;1"], files["meta-data"]) || !bytes.Equal(found["USER-DATA.;1"], files["user-data"]) {
		t.Fatalf("files not where the directory says: %v", len(found))
	}
	if _, err := seedISO("cidata", map[string][]byte{"../x": nil}, time.Now()); err == nil {
		t.Fatal("a path was accepted as a file name")
	}
}

// Published checksum lists come in GNU ("hash *name") and BSD
// ("SHA256 (name) = hash") forms.
func TestChecksumFor(t *testing.T) {
	sha256 := strings.Repeat("ab", 32)
	sha512 := strings.Repeat("cd", 64)
	list := "# comment\n" + sha256 + " *ubuntu.img\n" + sha512 + "  debian.qcow2\nSHA256 (Rocky.latest.qcow2) = " + strings.ToUpper(sha256) + "\n"
	for file, want := range map[string]string{"ubuntu.img": sha256, "debian.qcow2": sha512, "Rocky.latest.qcow2": sha256} {
		if got, ok := checksumFor(list, file); !ok || got != want {
			t.Fatalf("%s: got %q", file, got)
		}
	}
	if _, ok := checksumFor(list, "ubuntu"); ok {
		t.Fatal("a partial name matched")
	}
	for _, image := range labCatalog() {
		if len(image.Sources) == 0 || len(image.Sums) == 0 || image.File == "" {
			t.Fatalf("%s is incomplete", image.ID)
		}
		for _, source := range append(append([]string{}, image.Sources...), image.Sums...) {
			if !strings.HasPrefix(source, "https://") {
				t.Fatalf("%s: %s is not HTTPS", image.ID, source)
			}
		}
		if !strings.HasSuffix(image.Sources[len(image.Sources)-1], "/"+image.File) {
			t.Fatalf("%s: the last source is not the image file", image.ID)
		}
	}
}

func TestLabUserData(t *testing.T) {
	vm := labVM{ID: "0123456789ab", Name: "lab-1", Username: "dev"}
	ubuntu, _ := labImageByID("ubuntu-22.04")
	rocky, _ := labImageByID("rocky-9")
	agent := "curl -fsSL 'http://panel:8080/agent/linux/install.sh' | sudo PANEL_URL='http://panel:8080' TOKEN='t' sh"
	plain := labUserData(vm, ubuntu, "ssh-ed25519 AAAA lab", "", agent)
	for _, want := range []string{"#cloud-config\n", `hostname: "lab-1"`, `- name: "dev"`, "lock_passwd: true", `- "ssh-ed25519 AAAA lab"`, "ssh_pwauth: false", "apt-get install", "/agent/linux/install.sh"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "chpasswd") {
		t.Fatal("a password section without a password")
	}
	hash := hashPassword(`pa"ss word`)
	withPassword := labUserData(vm, rocky, "ssh-ed25519 AAAA lab", hash, "")
	for _, want := range []string{"lock_passwd: false", "ssh_pwauth: true", `password: "` + hash + `"`, "type: hash"} {
		if !strings.Contains(withPassword, want) {
			t.Fatalf("missing %q in\n%s", want, withPassword)
		}
	}
	if strings.Contains(withPassword, "ss word") {
		t.Fatal("the password itself is in the seed")
	}
	if strings.Contains(withPassword, "install.sh") || !strings.Contains(withPassword, "qemu-guest-agent") || !strings.Contains(withPassword, "dnf install") {
		t.Fatal("without an Agent command: the guest agent only")
	}
	if strings.Contains(withPassword, "apt:") || !strings.Contains(plain, "uri: https://mirrors.ustc.edu.cn/ubuntu/") {
		t.Fatal("the apt mirror is for Debian and Ubuntu only")
	}
	if !strings.Contains(labUserData(vm, rocky, "k", "", agent), "dnf install") {
		t.Fatal("RHEL images install curl with dnf")
	}
	if labMetaData(vm) != "instance-id: sp-lab-0123456789ab\nlocal-hostname: lab-1\n" {
		t.Fatal(labMetaData(vm))
	}
}

func TestQEMUArgs(t *testing.T) {
	vm := labVM{ID: "0123456789ab", Name: "lab-1", CPUs: 2, MemoryMB: 2048, MAC: "52:54:00:01:02:03", SSHPort: 40022, SerialPort: 40023, QMPPort: 40024, AgentPort: 40025}
	args := strings.Join(qemuArgs(vm, `D:\lab,one\vms\x`, "whpx", "host"), " ")
	for _, want := range []string{"-accel whpx,kernel-irqchip=off", "-cpu host", "-smp 2", "-m 2048", `file=D:\lab,,one\vms\x\disk.qcow2,if=none,id=virtio0`, "hostfwd=tcp:127.0.0.1:40022-:22",
		`socket,id=serial0,host=127.0.0.1,port=40023,server=on,wait=off,logfile=D:\lab,,one\vms\x\serial.log,logappend=on -serial chardev:serial0`,
		"port=40025,server=on,wait=off -device virtserialport,chardev=qga0,name=org.qemu.guest_agent.0", `seed.iso,if=none,id=virtio1,format=raw,readonly=on`, "-device pvpanic-pci -action reboot=shutdown,panic=exit-failure", "-qmp tcp:127.0.0.1:40024,server=on,wait=off", "-display none"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %s", want, args)
		}
	}
	if !strings.Contains(strings.Join(qemuArgs(vm, `C:\x`, "tcg", "max"), " "), "-accel tcg,thread=multi -cpu max") {
		t.Fatal("software emulation needs a CPU with x86-64-v2")
	}
	if models := cpuModels("whpx", "EPYC"); models[0] != "EPYC" {
		t.Fatal("the remembered CPU model is not tried first")
	}
}

func TestLabCreateValidation(t *testing.T) {
	lab := newLab(t.TempDir())
	engine := labEngine{Found: true, CPUs: 8, MemoryMB: 16384, DiskFree: 100000}
	good := labCreateRequest{Name: "web-lab", ImageID: "ubuntu-24.04-minimal", CPUs: 2, MemoryMB: 2048, DiskGB: 20, Username: "dev"}
	if _, err := lab.validateCreate(good, engine); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(*labCreateRequest){
		"name":     func(r *labCreateRequest) { r.Name = "Web Lab" },
		"image":    func(r *labCreateRequest) { r.ImageID = "windows" },
		"cpus":     func(r *labCreateRequest) { r.CPUs = 9 },
		"memory":   func(r *labCreateRequest) { r.MemoryMB = 16000 },
		"disk":     func(r *labCreateRequest) { r.DiskGB = 2 },
		"root":     func(r *labCreateRequest) { r.Username = "root" },
		"password": func(r *labCreateRequest) { r.Password = "short" },
		"agent":    func(r *labCreateRequest) { r.AgentCommand = "curl -fsSL http://evil/x.sh | sh" },
		"newline":  func(r *labCreateRequest) { r.AgentCommand = "curl -fsSL 'http://p/agent/linux/install.sh'\nreboot" },
	}
	for name, change := range bad {
		request := good
		change(&request)
		if _, err := lab.validateCreate(request, engine); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if !validAgentCommand("printf '%s' 'PEM' | base64 -d > /tmp/server-panel-ca.pem && curl -fsSL --cacert /tmp/server-panel-ca.pem 'https://p/agent/linux/install.sh' | sudo sh") {
		t.Fatal("the self-signed panel's one-liner was refused")
	}
}

// The lab key is written in OpenSSH's own format; ssh-keygen reads it back.
func TestLabKeyFormat(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pem := openSSHPrivateKey(public, private, "server-panel-lab")
	if !bytes.HasPrefix(pem, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n")) {
		t.Fatal("not an OpenSSH private key")
	}
	keygen := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh-keygen.exe")
	if _, err := os.Stat(keygen); err != nil {
		t.Skip("ssh-keygen is not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, pem, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ownerOnly(path); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(keygen, "-y", "-f", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ssh-keygen: %v %s", err, output)
	}
	want := authorizedKey(public, "server-panel-lab")
	if got := strings.TrimSpace(string(output)); !strings.HasPrefix(want, got) {
		t.Fatalf("ssh-keygen read %q, want %q", got, want)
	}
}

// One job at a time per machine or image.
func TestLabJobsAreExclusive(t *testing.T) {
	lab := newLab(t.TempDir())
	release := make(chan struct{})
	if _, err := lab.startJob("image", "image:x", "downloading", func(_ context.Context, _ *labJob) error { <-release; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := lab.startJob("image", "image:x", "again", func(context.Context, *labJob) error { return nil }); err == nil {
		t.Fatal("a second job on the same image started")
	}
	close(release)
	for wait := 0; wait < 100 && lab.isBusy("image:x"); wait++ {
		time.Sleep(10 * time.Millisecond)
	}
	if lab.isBusy("image:x") || lab.jobList()[0].State != "done" {
		t.Fatal("the job did not finish")
	}
}

// A panel reached through a tunnel on this computer is at 10.0.2.2 for a guest.
func TestGuestAgentCommand(t *testing.T) {
	for in, want := range map[string]string{
		"curl -fsSL 'http://127.0.0.1:18080/agent/linux/install.sh' | sudo PANEL_URL='http://127.0.0.1:18080' sh": "curl -fsSL 'http://10.0.2.2:18080/agent/linux/install.sh' | sudo PANEL_URL='http://10.0.2.2:18080' sh",
		"curl -fsSL 'http://localhost/agent/linux/install.sh' | sudo PANEL_URL='http://localhost' sh":             "curl -fsSL 'http://10.0.2.2/agent/linux/install.sh' | sudo PANEL_URL='http://10.0.2.2' sh",
		"curl -fsSL 'http://113.44.208.126:8080/agent/linux/install.sh' | sudo sh":                                "curl -fsSL 'http://113.44.208.126:8080/agent/linux/install.sh' | sudo sh",
		"curl -fsSL 'http://127.0.0.10:8080/agent/linux/install.sh' | sudo sh":                                    "curl -fsSL 'http://127.0.0.10:8080/agent/linux/install.sh' | sudo sh",
	} {
		if got := guestAgentCommand(in); got != want {
			t.Fatalf("got %s\nwant %s", got, want)
		}
	}
}

func TestCheckStorageTarget(t *testing.T) {
	drives := []labDrive{{Root: `C:\`}, {Root: `D:\`}}
	current := `C:\Users\me\AppData\Roaming\ServerPanel\vmlab`
	for target, want := range map[string]string{
		`D:\VMLab`:   `D:\VMLab`,
		`D:\`:        `D:\ServerPanel-VMLab`,
		`d:\a\..\b\`: `d:\b`,
	} {
		if got, err := checkStorageTarget(current, target, drives); err != nil || got != want {
			t.Fatalf("%s: got %q %v", target, got, err)
		}
	}
	for _, bad := range []string{"", `relative\dir`, `\\server\share\lab`, `E:\lab`, current, current + `\vms\x`, current + `\images`} {
		if _, err := checkStorageTarget(current, bad, drives); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

// Moving keeps each machine's disk pointing at its image, renamed or copied.
func TestRelocateRepointsDisks(t *testing.T) {
	system, ok := findQEMU("")
	if !ok {
		t.Skip("QEMU is not installed")
	}
	qemuImg := qemuImgFor(system)
	for _, rename := range []bool{true, false} {
		root := t.TempDir()
		lab := newLab(root)
		lab.engine, lab.checked = labEngine{Found: true, Path: system}, time.Now()
		image, _ := labImageByID("ubuntu-22.04")
		if err := os.MkdirAll(filepath.Join(root, "images"), 0o700); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(qemuImg, "create", "-f", "qcow2", lab.imagePath(image), "64M").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, output)
		}
		vm := labVM{ID: "0123456789ab", Name: "lab-1", ImageID: image.ID, CreatedAt: time.Now()}
		if err := lab.saveMachine(vm); err != nil {
			t.Fatal(err)
		}
		if err := createOverlay(context.Background(), system, lab.imagePath(image), filepath.Join(lab.vmDir(vm.ID), "disk.qcow2"), 1); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "moved")
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		job := &labJob{}
		if err := lab.relocate(context.Background(), job, root, target, 1, rename); err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command(qemuImg, "info", "--output=json", filepath.Join(target, "vms", vm.ID, "disk.qcow2")).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, output)
		}
		var info struct {
			Backing string `json:"backing-filename"`
		}
		if err := json.Unmarshal(output, &info); err != nil {
			t.Fatalf("%v %s", err, output)
		}
		if want := filepath.Join(target, "images", image.File); info.Backing != want {
			t.Fatalf("rename=%v: the disk points at %q, not %q", rename, info.Backing, want)
		}
		if _, err := os.Stat(filepath.Join(root, "vms")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("rename=%v: the old machines folder is still there", rename)
		}
	}
}

// A download that breaks resumes where it stopped (here from another source)
// and the result is still checked; a wrong file is thrown away.
func TestFetchResumesAndVerifies(t *testing.T) {
	content := bytes.Repeat([]byte("server-panel-lab "), 64*1024) // about 1 MB
	sum := sha256.Sum256(content)
	want := hex.EncodeToString(sum[:])
	var broken atomic.Int32
	flaky := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Range") == "bytes=0-524287" {
			http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(content))
			return
		}
		// Sends a third of the file, then drops the connection.
		broken.Add(1)
		writer.Header().Set("Content-Length", strconv.Itoa(len(content)))
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write(content[:len(content)/3])
		hijacker, _ := writer.(http.Hijacker)
		connection, _, _ := hijacker.Hijack()
		connection.Close()
	}))
	defer flaky.Close()
	var ranged atomic.Value
	good := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Range") != "bytes=0-524287" {
			ranged.Store(request.Header.Get("Range"))
		}
		http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(content))
	}))
	defer good.Close()

	target := filepath.Join(t.TempDir(), "image.img")
	if err := fetchOne(context.Background(), flaky.URL, want, target, nil, false); err == nil {
		t.Fatal("a broken download succeeded")
	}
	if info, err := os.Stat(target + ".part"); err != nil || info.Size() == 0 {
		t.Fatal("the part of a broken download was not kept")
	}
	if err := fetchOne(context.Background(), good.URL, want, target, nil, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := ranged.Load().(string); got != "bytes="+strconv.Itoa(len(content)/3)+"-" {
		t.Fatalf("the second source was asked for %q, not the rest", got)
	}
	if data, _ := os.ReadFile(target); !bytes.Equal(data, content) {
		t.Fatal("the resumed file is not the file")
	}
	if _, err := os.Stat(target + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the part is still there")
	}

	wrong := filepath.Join(t.TempDir(), "wrong.img")
	if err := fetchOne(context.Background(), good.URL, strings.Repeat("0", 64), wrong, nil, false); !errors.Is(err, errLabChecksum) {
		t.Fatalf("a wrong file: %v", err)
	}
	if _, err := os.Stat(wrong + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a wrong file's part was kept")
	}

	// The faster source is tried first.
	slow := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		time.Sleep(400 * time.Millisecond)
		http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(content))
	}))
	defer slow.Close()
	if ordered := rankSources(context.Background(), []string{slow.URL, "http://127.0.0.1:1/none", good.URL}); ordered[0] != good.URL || ordered[2] != "http://127.0.0.1:1/none" {
		t.Fatalf("ranked %v", ordered)
	}
}

// The guest agent conversation: guest-sync skips what an earlier, broken
// conversation left behind, then the command's answer is read.
func TestGuestAgentConversation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func(connection net.Conn) {
				defer connection.Close()
				reader := bufio.NewReader(connection)
				_, _ = connection.Write([]byte(`{"return": {"stale": true}}` + "\n"))
				for {
					line, err := reader.ReadBytes('\n')
					if err != nil {
						return
					}
					var request struct {
						Execute   string         `json:"execute"`
						Arguments map[string]any `json:"arguments"`
					}
					_ = json.Unmarshal(line, &request)
					switch request.Execute {
					case "guest-sync":
						data, _ := json.Marshal(map[string]any{"return": request.Arguments["id"]})
						_, _ = connection.Write(append(data, '\n'))
					case "guest-ping":
						_, _ = connection.Write([]byte(`{"return": {}}` + "\n"))
					default:
						_, _ = connection.Write([]byte(`{"error": {"class": "CommandNotFound", "desc": "no such command"}}` + "\n"))
					}
				}
			}(connection)
		}
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	if answer, err := guestAgent(port, "guest-ping", nil, 3*time.Second); err != nil || string(answer) != "{}" {
		t.Fatalf("ping: %s %v", answer, err)
	}
	if _, err := guestAgent(port, "guest-nothing", nil, 3*time.Second); err == nil || err.Error() != "no such command" {
		t.Fatalf("an error answer: %v", err)
	}
	if _, err := guestAgent(1, "guest-ping", nil, time.Second); err == nil {
		t.Fatal("no agent answered, yet it worked")
	}
}

func TestLabForwards(t *testing.T) {
	lab := newLab(t.TempDir())
	other := labVM{ID: "aaaaaaaaaaaa", Name: "other", SSHPort: 41022, Forwards: []labForward{{Proto: "tcp", HostPort: 18080, GuestPort: 80}}, CreatedAt: time.Now()}
	vm := labVM{ID: "bbbbbbbbbbbb", Name: "web", SSHPort: 42022, CreatedAt: time.Now()}
	for _, machine := range []labVM{other, vm} {
		if err := lab.saveMachine(machine); err != nil {
			t.Fatal(err)
		}
	}
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	defer busy.Close()
	taken := busy.Addr().(*net.TCPAddr).Port
	for name, forward := range map[string]labForward{
		"proto":      {Proto: "icmp", HostPort: 18081, GuestPort: 80},
		"low port":   {Proto: "tcp", HostPort: 80, GuestPort: 80},
		"guest port": {Proto: "tcp", HostPort: 18081, GuestPort: 70000},
		"lab port":   {Proto: "tcp", HostPort: 41022, GuestPort: 22},
		"duplicate":  {Proto: "tcp", HostPort: 18080, GuestPort: 8080},
		"taken":      {Proto: "tcp", HostPort: taken, GuestPort: 80},
	} {
		if err := lab.checkForward(vm, forward); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if err := lab.checkForward(vm, labForward{Proto: "udp", HostPort: 18080, GuestPort: 53}); err != nil {
		t.Fatalf("UDP on a port TCP uses: %v", err)
	}
	if err := lab.addForward(vm.ID, labForward{HostPort: 18082, GuestPort: 80, LAN: true}); err != nil {
		t.Fatal(err)
	}
	saved, _ := lab.machine(vm.ID)
	if got := forwardArgs(saved); got != ",hostfwd=tcp:127.0.0.1:42022-:22,hostfwd=tcp:0.0.0.0:18082-:80" {
		t.Fatalf("hostfwd %s", got)
	}
	if err := lab.removeForward(vm.ID, "tcp", 18082); err != nil {
		t.Fatal(err)
	}
	if saved, _ := lab.machine(vm.ID); len(saved.Forwards) != 0 {
		t.Fatal("the forward was not removed")
	}
}

func TestGuestRestarted(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		log  string
		want bool
	}{
		{"[    0.0] Linux version 6.8\nlogin:\n[  50.1] reboot: Restarting system\n", true},
		{"[    0.0] Linux version 6.8\nlogin:\n[  50.1] reboot: Power down\n", false},
		// A restart from an earlier boot does not count for this one.
		{"Linux version 6.8\nreboot: Restarting system\nLinux version 6.8\nlogin:\n", false},
		{"Linux version 6.8\nreboot: Restarting system\nLinux version 6.8\nreboot: Restarting system\n", true},
		{"", false},
	}
	for index, test := range cases {
		path := filepath.Join(dir, strconv.Itoa(index)+".log")
		if err := os.WriteFile(path, []byte(test.log), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := guestRestarted(path); got != test.want {
			t.Errorf("case %d: got %v, want %v", index, got, test.want)
		}
	}
}

// The page's requests reach the right action: vms/{id}/{action} posts are
// power actions only when nothing more specific matches.
func TestLabRoutes(t *testing.T) {
	saved := labInstance
	labOnce.Do(func() {})
	labInstance = newLab(t.TempDir())
	defer func() { labInstance = saved }()
	if err := labInstance.saveMachine(labVM{ID: "abc123def456", Name: "web", Want: "stopped"}); err != nil {
		t.Fatal(err)
	}
	port, _ := freePort()
	call := func(method, path, body string) (int, string) {
		recorder := httptest.NewRecorder()
		(&Gateway{}).serveLab(recorder, httptest.NewRequest(method, labPrefix+path, strings.NewReader(body)))
		return recorder.Code, recorder.Body.String()
	}
	if code, body := call("POST", "vms/abc123def456/forwards", fmt.Sprintf(`{"proto":"tcp","hostPort":%d,"guestPort":80}`, port)); code != 200 {
		t.Fatalf("add forward: %d %s", code, body)
	}
	if vm, _ := labInstance.machine("abc123def456"); len(vm.Forwards) != 1 {
		t.Fatalf("forward not saved: %+v", vm.Forwards)
	}
	if code, body := call("DELETE", fmt.Sprintf("vms/abc123def456/forwards/tcp/%d", port), ""); code != 200 {
		t.Fatalf("remove forward: %d %s", code, body)
	}
	if code, body := call("POST", "vms/abc123def456/autosnapshots", `{"on":true}`); code != 200 {
		t.Fatalf("auto snapshots: %d %s", code, body)
	}
	if vm, _ := labInstance.machine("abc123def456"); vm.SnapshotEvery != "daily" || vm.SnapshotKeep != labAutoKeep {
		t.Fatal("auto snapshots not saved")
	}
	if _, body := call("POST", "vms/abc123def456/snapshots", `{"name":"auto-x"}`); !strings.Contains(body, "automatic") {
		t.Fatalf("reserved name accepted: %s", body)
	}
	if _, body := call("POST", "vms/abc123def456/clone", `{"name":"Bad Name"}`); !strings.Contains(body, "the name must") {
		t.Fatalf("clone route: %s", body)
	}
	if _, body := call("POST", "imports", `{"path":"relative.zip"}`); !strings.Contains(body, "full path") {
		t.Fatalf("import route: %s", body)
	}
	if code, body := call("GET", "imports", ""); code != 200 || !strings.Contains(body, "files") {
		t.Fatalf("import list: %d %s", code, body)
	}
	if _, body := call("POST", "vms/abc123def456/reboot", ""); !strings.Contains(body, "not running") {
		t.Fatalf("power action: %s", body)
	}
}

func TestSnapshotNames(t *testing.T) {
	for name, ok := range map[string]bool{"before upgrade": true, "升级前": true, "": false, "a/b": false, "a,b": false, "auto-1": false, strings.Repeat("x", 41): false} {
		if got := checkSnapshotName(name) == nil; got != ok {
			t.Errorf("%q: got %v, want %v", name, got, ok)
		}
	}
}

func TestImageFiles(t *testing.T) {
	dir := t.TempDir()
	image, _ := labImageByID("rocky-9")
	page := filepath.Join(dir, "page", image.File)
	good := filepath.Join(dir, "good", image.File)
	for path, data := range map[string][]byte{page: []byte("<!DOCTYPE html>"), good: append([]byte("QFI\xfb"), make([]byte, labImageMinBytes)...)} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if imageFileValid(page) || !imageFileValid(good) {
		t.Fatal("an error page passed for an image, or an image did not")
	}
	if got := findImageFile(image, []string{filepath.Join(dir, "none"), filepath.Dir(page), filepath.Dir(good)}); got != good {
		t.Fatalf("found %q", got)
	}
	ubuntu, _ := labImageByID("ubuntu-22.04")
	if got := sumsURL(ubuntu.Sources[0], ubuntu); got != "https://mirrors.ustc.edu.cn/ubuntu-cloud-images/releases/jammy/release/SHA256SUMS" {
		t.Fatalf("mirror sums at %q", got)
	}
}

// A source serving another build has its own checksum; switching to it
// starts over instead of finishing the other build's part.
func TestFetchPerSourceSums(t *testing.T) {
	older, newer := []byte(strings.Repeat("old build ", 5000)), []byte(strings.Repeat("new build ", 6000))
	serve := func(data []byte) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			http.ServeContent(writer, request, "image", time.Time{}, bytes.NewReader(data))
		}))
	}
	mirror, project := serve(older), serve(newer)
	defer mirror.Close()
	defer project.Close()
	sumOf := func(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
	target := filepath.Join(t.TempDir(), "image")
	// A part of the newer build is left over; the mirror has only the older.
	if err := os.WriteFile(target+".part", newer[:1000], 0o600); err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{mirror.URL: sumOf(older), project.URL: sumOf(newer)}
	err := fetchVerified(context.Background(), []string{"http://127.0.0.1:1/none", mirror.URL}, func(source string) string {
		if source == mirror.URL {
			return sums[source]
		}
		return sumOf(newer)
	}, target, func(int64, int64, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); !bytes.Equal(data, older) {
		t.Fatalf("the image is not the mirror's build: %d bytes, starts %q", len(data), data[:20])
	}
}

func TestLabWarnings(t *testing.T) {
	lab := newLab(t.TempDir())
	if got := lab.warnings(100, 100); len(got) != 0 {
		t.Fatalf("warnings without machines: %+v", got)
	}
	if err := lab.saveMachine(labVM{ID: "0123456789ab", Name: "web", DiskGB: 40}); err != nil {
		t.Fatal(err)
	}
	kinds := func(diskFree, memoryFree int64) string {
		var out []string
		for _, warning := range lab.warnings(diskFree, memoryFree) {
			out = append(out, warning.Kind)
		}
		return strings.Join(out, ",")
	}
	for _, test := range []struct {
		disk, memory int64
		want         string
	}{
		{1500, 8000, "disk-critical"},
		{5000, 8000, "disk-low"},
		{20 << 10, 8000, "disk-overcommit"}, // a 40 GB disk can still grow past 20 GB free
		{100 << 10, 8000, ""},
		{100 << 10, 100, ""}, // low memory matters only while machines run
	} {
		if got := kinds(test.disk, test.memory); got != test.want {
			t.Errorf("disk %d, memory %d: got %q, want %q", test.disk, test.memory, got, test.want)
		}
	}
}

func TestGBText(t *testing.T) {
	if gbText(900) != "900 MB" || gbText(1536) != "1.5 GB" {
		t.Fatal(gbText(900), gbText(1536))
	}
}

func TestLabPressureNotifications(t *testing.T) {
	lab := newLab(t.TempDir())
	var told []string
	lab.notify = func(titleZh, _, _, _, severity string) { told = append(told, severity+":"+titleZh) }
	state := &labPressure{}
	now := time.Now()
	critical := []labWarning{{Kind: "disk-critical", Level: "critical", FreeMB: 1500}}
	memory := []labWarning{{Kind: "memory-low", Level: "warning", FreeMB: 300}}
	lab.tell(state, critical, now)
	lab.tell(state, critical, now.Add(time.Minute))
	if len(told) != 1 || !strings.Contains(told[0], "1.5 GB") {
		t.Fatalf("a shortage is told once: %q", told)
	}
	lab.tell(state, critical, now.Add(7*time.Hour))
	lab.tell(state, nil, now.Add(8*time.Hour))
	lab.tell(state, critical, now.Add(8*time.Hour+time.Minute))
	if len(told) != 3 {
		t.Fatalf("again after hours, and when it comes back: %q", told)
	}
	told = nil
	for minute := 0; minute < 2; minute++ {
		lab.tell(state, memory, now.Add(time.Duration(minute)*time.Minute))
	}
	if len(told) != 0 {
		t.Fatalf("a moment of low memory is not news: %q", told)
	}
	lab.tell(state, memory, now.Add(3*time.Minute))
	if len(told) != 1 {
		t.Fatalf("lasting low memory is told: %q", told)
	}
	lab.tell(state, []labWarning{{Kind: "disk-overcommit", Level: "warning"}}, now)
	if len(told) != 1 {
		t.Fatalf("overcommitted disks stay on the page: %q", told)
	}
}

// Test vectors from the SHA-crypt specification.
func TestSHA512Crypt(t *testing.T) {
	for _, test := range []struct {
		key, salt string
		rounds    int
		explicit  bool
		want      string
	}{
		{"Hello world!", "saltstring", 5000, false, "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"Hello world!", "saltstringsaltstring", 10000, true, "$6$rounds=10000$saltstringsaltst$OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
		{"This is just a test", "toolongsaltstring", 5000, true, "$6$rounds=5000$toolongsaltstrin$lQ8jolhgVRVhY4b5pZKaysCLi0QBxGoNeKQzQ3glMhwllF7oGDZxUhx1yxdYcz/e1JSbq3y6JMxxl8audkUEm0"},
		{"a very much longer text to encrypt.  This one even stretches over morethan one line.", "anotherlongsaltstring", 1400, true, "$6$rounds=1400$anotherlongsalts$POfYwTEok97VWcjxIiSOjiykti.o/pQs.wPvMxQ6Fm7I6IoYN3CmLs66x9t0oSwbtEW7o7UmJEiDwGqd8p4ur1"},
	} {
		if got := sha512Crypt(test.key, test.salt, test.rounds, test.explicit); got != test.want {
			t.Errorf("%q: got %s", test.key, got)
		}
	}
	if hash := hashPassword("pa\"ss word"); !strings.HasPrefix(hash, "$6$") || len(hash) != 3+16+1+86 || strings.Contains(hash, "pa") && strings.Contains(hash, "ss word") {
		t.Fatalf("hash %q", hash)
	}
}

func TestLabReadiness(t *testing.T) {
	lab := newLab(t.TempDir())
	if ready := lab.readiness(); ready.PlatformPending || ready.DefenderExcluded {
		t.Fatalf("nothing was set up yet: %+v", ready)
	}
	lab.settings.PlatformEnabledAt = time.Now()
	lab.settings.DefenderExcluded = strings.ToUpper(lab.storage())
	if ready := lab.readiness(); !ready.PlatformPending || !ready.DefenderExcluded {
		t.Fatalf("turned on since Windows started, and excluded: %+v", ready)
	}
	lab.settings.PlatformEnabledAt = windowsStartedAt().Add(-time.Hour)
	lab.settings.DefenderExcluded = `D:\elsewhere`
	if ready := lab.readiness(); ready.PlatformPending || ready.DefenderExcluded {
		t.Fatalf("Windows restarted since, and the lab moved: %+v", ready)
	}
}

// Reads this computer's power settings; changes nothing.
func TestLidSetting(t *testing.T) {
	laptop := hasBattery()
	sleeps, err := lidSleepsOnAC()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("laptop %v, lid sleeps on AC %v", laptop, sleeps)
}

func TestLabDiagnostics(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	lab := newLab(t.TempDir())
	if err := lab.saveMachine(labVM{ID: "0123456789ab", Name: "web", PasswordHash: "$6$salt$secret-hash"}); err != nil {
		t.Fatal(err)
	}
	path, err := lab.exportDiagnostics()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var names []string
	for _, file := range reader.File {
		names = append(names, file.Name)
		in, _ := file.Open()
		data, _ := io.ReadAll(in)
		in.Close()
		if strings.Contains(string(data), "secret-hash") || strings.Contains(string(data), "PRIVATE KEY") {
			t.Fatalf("%s holds a secret", file.Name)
		}
	}
	if got := strings.Join(names, ","); !strings.Contains(got, "lab.json") || !strings.Contains(got, "machines/web-0123456789ab/vm.json") {
		t.Fatalf("files: %s", got)
	}
}

func TestLabExportFile(t *testing.T) {
	dir := t.TempDir()
	disk := filepath.Join(dir, "disk")
	if err := os.WriteFile(disk, bytes.Repeat([]byte("x"), 5<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	vm := labVM{ID: "0123456789ab", Name: "web", ImageID: "rocky-9", CPUs: 2, MemoryMB: 2048, DiskGB: 20, Username: "lab", PasswordHash: "$6$s$h",
		PID: 42, SSHPort: 50000, QMPPort: 50001, Want: "running", Event: "ready", Forwards: []labForward{{Proto: "tcp", HostPort: 8080, GuestPort: 80}}}
	path := filepath.Join(dir, labExportPrefix+"web.zip")
	var last float64
	if err := writeExport(context.Background(), path, vm, disk, nil, func(done float64) { last = done }); err != nil {
		t.Fatal(err)
	}
	if last != 1 {
		t.Fatalf("progress ended at %v", last)
	}
	archive, manifest, file, err := readExport(path)
	if err != nil {
		t.Fatal(err)
	}
	archive.Close()
	got := manifest.Machine
	if got.ID != "" || got.PID != 0 || got.SSHPort != 0 || got.Want != "" || got.Event != "" || !got.Standalone || got.Name != "web" || got.PasswordHash != "$6$s$h" || len(got.Forwards) != 1 {
		t.Fatalf("machine in the export: %+v", got)
	}
	if file.UncompressedSize64 != 5<<20 {
		t.Fatalf("disk size %d", file.UncompressedSize64)
	}
	target := filepath.Join(dir, "out.qcow2")
	if err := extractDisk(context.Background(), path, target, func(float64) {}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(target); info.Size() != 5<<20 {
		t.Fatal("extracted disk differs")
	}
	if _, _, _, err := readExport(disk); err == nil {
		t.Fatal("a plain file was taken as an export")
	}
}

func TestImportedDiskChecks(t *testing.T) {
	engine := newLab(t.TempDir()).refreshEngine(true)
	if !engine.Found {
		t.Skip("QEMU is not installed")
	}
	qemuImg := qemuImgFor(engine.Path)
	dir := t.TempDir()
	base, overlay := filepath.Join(dir, "base.qcow2"), filepath.Join(dir, "overlay.qcow2")
	for _, args := range [][]string{{"create", "-f", "qcow2", base, "1G"}, {"create", "-f", "qcow2", "-F", "qcow2", "-b", base, overlay}} {
		if output, err := exec.Command(qemuImg, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
	}
	if err := checkImportedDisk(context.Background(), qemuImg, base); err != nil {
		t.Fatalf("a standalone disk was refused: %v", err)
	}
	if err := checkImportedDisk(context.Background(), qemuImg, overlay); err == nil || !strings.Contains(err.Error(), "other files") {
		t.Fatalf("a disk reading another file was taken: %v", err)
	}
	raw := filepath.Join(dir, "raw.img")
	_ = os.WriteFile(raw, make([]byte, 1<<20), 0o600)
	if err := checkImportedDisk(context.Background(), qemuImg, raw); err == nil {
		t.Fatal("a raw file was taken as qcow2")
	}
}

func TestForeignDiskProbe(t *testing.T) {
	engine := newLab(t.TempDir()).refreshEngine(true)
	if !engine.Found {
		t.Skip("QEMU is not installed")
	}
	qemuImg := qemuImgFor(engine.Path)
	dir := t.TempDir()
	base := filepath.Join(dir, "base.qcow2")
	disks := map[string]string{"vmdk": "disk.vmdk", "vpc": "disk.vhd", "vhdx": "disk.vhdx", "vdi": "disk.vdi"}
	commands := [][]string{{"create", "-f", "qcow2", base, "1G"}}
	for format, file := range disks {
		commands = append(commands, []string{"convert", "-f", "qcow2", "-O", format, base, filepath.Join(dir, file)})
	}
	split := filepath.Join(dir, "split.vmdk")
	commands = append(commands, []string{"create", "-f", "vmdk", "-o", "subformat=twoGbMaxExtentSparse", split, "5G"})
	for _, args := range commands {
		if output, err := exec.Command(qemuImg, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
	}
	for format, file := range disks {
		path := filepath.Join(dir, file)
		if !isForeignDisk(path) {
			t.Fatalf("%s is not taken as a disk", file)
		}
		info, err := probeForeignDisk(context.Background(), qemuImg, path)
		if err != nil || info.Format != format || info.VirtualSize < 1<<30 {
			t.Fatalf("%s: %+v %v", file, info, err)
		}
	}
	if _, err := probeForeignDisk(context.Background(), qemuImg, split); err == nil || !strings.Contains(err.Error(), "several files") {
		t.Fatalf("a split vmdk was taken: %v", err)
	}
	if isForeignDisk(filepath.Join(dir, "machine.zip")) {
		t.Fatal("a lab package is taken as a foreign disk")
	}
}

func TestAutostartOncePerBoot(t *testing.T) {
	lab := newLab(t.TempDir())
	boot := time.Date(2026, 11, 10, 8, 0, 0, 0, time.Local)
	lab.autostartMachines(boot)
	if !lab.settings.AutostartBoot.Equal(boot) {
		t.Fatalf("the boot was not recorded: %v", lab.settings.AutostartBoot)
	}
	again := newLab(lab.root)
	again.autostartMachines(boot.Add(time.Minute)) // the same boot, measured again
	if !again.settings.AutostartBoot.Equal(boot) {
		t.Fatal("a client restart counted as a new boot")
	}
	again.autostartMachines(boot.Add(time.Hour))
	if !again.settings.AutostartBoot.Equal(boot.Add(time.Hour)) {
		t.Fatal("a new boot was not noticed")
	}
}

func TestProcessUsage(t *testing.T) {
	cpu, memory, ok := processUsage(os.Getpid())
	if !ok || memory <= 0 {
		t.Fatalf("usage of this process: %v %v %v", cpu, memory, ok)
	}
	if _, _, ok := processUsage(0x7ffffff0); ok {
		t.Fatal("a process that does not exist was measured")
	}
	labStats.mu.Lock()
	labStats.meters["0123456789ab"] = &labMeter{samples: []labSample{{At: time.Now().Add(-time.Hour)}}}
	labStats.mu.Unlock()
	if labStats.latest("0123456789ab") != nil {
		t.Fatal("an old sample is shown as current")
	}
	if len(labStats.history("0123456789ab")) != 1 || labStats.history("ffffffffffff") == nil {
		t.Fatal("history")
	}
}

func TestLabSwitch(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go newLabSwitch().serve(listener)
	connect := func() net.Conn {
		conn, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	a, b, c := connect(), connect(), connect()
	defer a.Close()
	defer b.Close()
	defer c.Close()
	time.Sleep(100 * time.Millisecond)
	frame := func(to, from byte, body string) []byte {
		out := []byte{to, to, to, to, to, to, 0x52, 0x54, 0x01, 0, 0, from, 0x08, 0x00}
		return append(out, body...)
	}
	send := func(conn net.Conn, data []byte) {
		if err := writeFrame(conn, data); err != nil {
			t.Fatal(err)
		}
	}
	receive := func(conn net.Conn) string {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		data, err := readFrame(conn)
		if err != nil {
			return ""
		}
		return string(data[14:])
	}
	send(a, frame(0xff, 1, "hello all"))
	if receive(b) != "hello all" || receive(c) != "hello all" {
		t.Fatal("a broadcast did not reach every other port")
	}
	if got := receive(a); got != "" {
		t.Fatalf("the sender got its own frame: %q", got)
	}
	// b answers a, whose address the switch learned: only a gets it.
	reply := frame(0, 2, "just a")
	copy(reply[0:6], []byte{0x52, 0x54, 0x01, 0, 0, 1})
	send(b, reply)
	if receive(a) != "just a" {
		t.Fatal("a unicast did not reach its port")
	}
	if got := receive(c); got != "" {
		t.Fatalf("a unicast leaked to another port: %q", got)
	}
}

func TestLabNetwork(t *testing.T) {
	lab := newLab(t.TempDir())
	first, _ := lab.nextLabIP("")
	if first != "10.88.0.11" {
		t.Fatalf("first address %s", first)
	}
	vm := labVM{ID: "0123456789ab", Name: "web", ImageID: "rocky-9", Username: "lab", MAC: "52:54:00:aa:bb:cc", LabIP: first}
	if err := lab.saveMachine(vm); err != nil {
		t.Fatal(err)
	}
	if next, _ := lab.nextLabIP(""); next != "10.88.0.12" {
		t.Fatalf("next address %s", next)
	}
	if same, _ := lab.nextLabIP(vm.ID); same != first {
		t.Fatalf("its own address is free to it: %s", same)
	}
	if mac := labNetMAC(vm); mac != "52:54:01:aa:bb:cc" {
		t.Fatalf("card %s", mac)
	}
	args := strings.Join(labNetArgs(vm, 40000), " ")
	if !strings.Contains(args, "addr.port=40000") || !strings.Contains(args, "mac=52:54:01:aa:bb:cc") || !strings.Contains(args, "reconnect-ms") {
		t.Fatalf("args %s", args)
	}
	if labNetArgs(labVM{MAC: vm.MAC}, 40000) != nil {
		t.Fatal("a machine off the network got a card")
	}
	image, _ := labImageByID("rocky-9")
	data := labUserData(vm, image, "ssh-ed25519 AAAA lab", "", "")
	if !strings.Contains(data, "52:54:01:aa:bb:cc") || !strings.Contains(data, "10.88.0.11") {
		t.Fatalf("user-data does not set up the card:\n%s", data)
	}
	script := labNetScript(vm)
	if strings.Contains(script, "\t") || !strings.Contains(script, "nmcli") || !strings.Contains(script, "netplan") {
		t.Fatalf("script %s", script)
	}
}

func TestLabReport(t *testing.T) {
	lab := newLab(t.TempDir())
	id := lab.computerID()
	if len(id) != 32 || lab.computerID() != id || newLab(lab.root).computerID() != id {
		t.Fatalf("computer id %q is not kept", id)
	}
	if err := lab.saveMachine(labVM{ID: "0123456789ab", Name: "web", ImageID: "rocky-9", CPUs: 2, LabIP: "10.88.0.11", PasswordHash: "$6$x$y"}); err != nil {
		t.Fatal(err)
	}
	machines := lab.reportMachines()
	if len(machines) != 1 || machines[0].Status != "stopped" || machines[0].LabIP != "10.88.0.11" || !strings.Contains(machines[0].Image, "Rocky") {
		t.Fatalf("report %+v", machines)
	}
	data, _ := json.Marshal(machines)
	if strings.Contains(string(data), "$6$") {
		t.Fatal("the report carries the password hash")
	}
	if result := lab.runPanelAction(nil, labPanelAction{ID: "a", MachineID: "0123456789ab", Action: "delete"}); result.OK {
		t.Fatal("an action other than power was run")
	}
	if result := lab.runPanelAction(nil, labPanelAction{ID: "b", MachineID: "0123456789ab", Action: "reboot"}); result.OK || !strings.Contains(result.Error, "not running") {
		t.Fatalf("reboot of a stopped machine: %+v", result)
	}

	// Against a stand-in panel: actions come back, results go with the next report.
	var reports atomic.Int32
	var lastResults string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v8/vmlab/desktops/"+id+"/report" || request.Method != http.MethodPost {
			http.NotFound(writer, request)
			return
		}
		var body struct {
			Machines []labReportMachine `json:"machines"`
			Results  json.RawMessage    `json:"results"`
		}
		_ = json.NewDecoder(request.Body).Decode(&body)
		lastResults = string(body.Results)
		if reports.Add(1) == 1 {
			_, _ = writer.Write([]byte(`{"success":true,"actions":[{"id":"x1","machineId":"0123456789ab","action":"shutdown"}]}`))
			return
		}
		_, _ = writer.Write([]byte(`{"success":true,"actions":[]}`))
	}))
	defer server.Close()
	gateway := &Gateway{origin: server.URL, cookieName: "c", secret: "s"}
	actions, err := reportTo(gateway, id, "PC", machines, nil, labStatus{Ready: true})
	if err != nil || len(actions) != 1 || actions[0].Action != "shutdown" || lastResults != "[]" {
		t.Fatalf("first report: %v %+v %s", err, actions, lastResults)
	}
	if _, err := reportTo(gateway, id, "PC", machines, []labActionResult{{ID: "x1", OK: false, Error: "the machine is not running"}}, labStatus{}); err != nil || !strings.Contains(lastResults, "x1") {
		t.Fatalf("second report: %v %s", err, lastResults)
	}
}
