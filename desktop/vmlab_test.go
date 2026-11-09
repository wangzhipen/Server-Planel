//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	debian, _ := labImageByID("debian-12")
	rocky, _ := labImageByID("rocky-9")
	agent := "curl -fsSL 'http://panel:8080/agent/linux/install.sh' | sudo PANEL_URL='http://panel:8080' TOKEN='t' sh"
	plain := labUserData(vm, debian, "ssh-ed25519 AAAA lab", "", agent)
	for _, want := range []string{"#cloud-config\n", `hostname: "lab-1"`, `- name: "dev"`, "lock_passwd: true", `- "ssh-ed25519 AAAA lab"`, "ssh_pwauth: false", "apt-get install", "/agent/linux/install.sh"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "chpasswd") {
		t.Fatal("a password section without a password")
	}
	withPassword := labUserData(vm, rocky, "ssh-ed25519 AAAA lab", `pa"ss word`, "")
	for _, want := range []string{"lock_passwd: false", "ssh_pwauth: true", `password: "pa\"ss word"`} {
		if !strings.Contains(withPassword, want) {
			t.Fatalf("missing %q in\n%s", want, withPassword)
		}
	}
	if strings.Contains(withPassword, "runcmd") {
		t.Fatal("runcmd without an Agent command")
	}
	if !strings.Contains(labUserData(vm, rocky, "k", "", agent), "dnf install") {
		t.Fatal("RHEL images install curl with dnf")
	}
	if labMetaData(vm) != "instance-id: sp-lab-0123456789ab\nlocal-hostname: lab-1\n" {
		t.Fatal(labMetaData(vm))
	}
}

func TestQEMUArgs(t *testing.T) {
	vm := labVM{ID: "0123456789ab", Name: "lab-1", CPUs: 2, MemoryMB: 2048, MAC: "52:54:00:01:02:03", SSHPort: 40022, SerialPort: 40023, QMPPort: 40024}
	args := strings.Join(qemuArgs(vm, `D:\lab,one\vms\x`, "whpx", "host"), " ")
	for _, want := range []string{"-accel whpx,kernel-irqchip=off", "-cpu host", "-smp 2", "-m 2048", `file=D:\lab,,one\vms\x\disk.qcow2,if=virtio`, "hostfwd=tcp:127.0.0.1:40022-:22", "-serial tcp:127.0.0.1:40023,server=on,wait=off", "-qmp tcp:127.0.0.1:40024,server=on,wait=off", "-display none"} {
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
		image, _ := labImageByID("debian-12")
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
