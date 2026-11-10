package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A deleted machine waits in the recycle bin, comes back under a free name
// and lab address, and leaves for good after a week or when emptied.
func TestRecycleBin(t *testing.T) {
	lab := newLab(t.TempDir())
	made := time.Now().Add(-time.Hour)
	for _, vm := range []labVM{
		{ID: "aaaaaaaaaaaa", Name: "db", LabIP: "10.88.0.10", CreatedAt: made, Forwards: []labForward{{Proto: "tcp", HostPort: 18080, GuestPort: 80}}},
		{ID: "bbbbbbbbbbbb", Name: "web", LabIP: "10.88.0.11", CreatedAt: made},
	} {
		if err := lab.saveMachine(vm); err != nil {
			t.Fatal(err)
		}
	}
	if err := lab.remove("aaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if _, err := lab.machine("aaaaaaaaaaaa"); err == nil {
		t.Fatal("still in the lab")
	}
	trash := lab.trashStates()
	if len(trash) != 1 || trash[0].Name != "db" || trash[0].PurgeAt.Sub(trash[0].DeletedAt) != labTrashKeep {
		t.Fatalf("recycle bin %+v", trash)
	}
	// Meanwhile another machine took its name, address and port.
	if err := lab.saveMachine(labVM{ID: "cccccccccccc", Name: "db", LabIP: "10.88.0.10", CreatedAt: time.Now(),
		Forwards: []labForward{{Proto: "tcp", HostPort: 18080, GuestPort: 80}}}); err != nil {
		t.Fatal(err)
	}
	name, err := lab.restore("aaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	vm, err := lab.machine("aaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if name != "db-2" || vm.Name != "db-2" || !vm.DeletedAt.IsZero() {
		t.Fatalf("restored as %q: %+v", name, vm)
	}
	if vm.LabIP == "10.88.0.10" || vm.LabIP == "" || !vm.LabNetPending || len(vm.Forwards) != 0 {
		t.Fatalf("address %q pending %v forwards %v", vm.LabIP, vm.LabNetPending, vm.Forwards)
	}

	// A week later it is gone for good.
	if err := lab.remove("bbbbbbbbbbbb"); err != nil {
		t.Fatal(err)
	}
	lab.expireTrash(time.Now().Add(labTrashKeep - time.Hour))
	if len(lab.trashed()) != 1 {
		t.Fatal("left the recycle bin too early")
	}
	lab.expireTrash(time.Now().Add(labTrashKeep + time.Hour))
	if len(lab.trashed()) != 0 {
		t.Fatal("still in the recycle bin after a week")
	}
	if _, err := os.Stat(lab.trashPath("bbbbbbbbbbbb")); !os.IsNotExist(err) {
		t.Fatal("its files stayed")
	}
	if err := lab.remove("cccccccccccc"); err != nil {
		t.Fatal(err)
	}
	if err := lab.purge("cccccccccccc"); err != nil || len(lab.trashed()) != 0 {
		t.Fatalf("purge: %v", err)
	}
}

// A template cannot go while machines (also those in the recycle bin) read it.
func TestTemplateUsers(t *testing.T) {
	lab := newLab(t.TempDir())
	template := labTemplate{ID: "dddddddddddd", Name: "nginx", ImageID: "ubuntu-24.04-minimal", Username: "lab", CPUs: 1, MemoryMB: 1024, DiskGB: 20, CreatedAt: time.Now()}
	if err := os.MkdirAll(lab.templateDir(template.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(template)
	if err := os.WriteFile(filepath.Join(lab.templateDir(template.ID), "template.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lab.template(template.ID); err == nil {
		t.Fatal("a template without its disk was accepted")
	}
	if err := os.WriteFile(lab.templateDisk(template.ID), []byte("qcow"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lab.saveMachine(labVM{ID: "eeeeeeeeeeee", Name: "web-1", Template: template.ID, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := lab.remove("eeeeeeeeeeee"); err != nil {
		t.Fatal(err)
	}
	states := lab.templateStates()
	if len(states) != 1 || len(states[0].Users) != 1 || states[0].Users[0] != "web-1" {
		t.Fatalf("templates %+v", states)
	}
	if err := lab.removeTemplate(template.ID); err == nil || !strings.Contains(err.Error(), "web-1") {
		t.Fatalf("removed while used: %v", err)
	}
	if err := lab.updateTemplate(template.ID, labTemplateRequest{Name: "nginx 1.24", Note: "with certbot"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := lab.template(template.ID); got.Name != "nginx 1.24" || got.Note != "with certbot" {
		t.Fatalf("not renamed: %+v", got)
	}
	if err := lab.purge("eeeeeeeeeeee"); err != nil {
		t.Fatal(err)
	}
	if err := lab.removeTemplate(template.ID); err != nil {
		t.Fatal(err)
	}
	// A machine made from a template must be at least its size.
	if _, err := lab.validateCreate(labCreateRequest{Name: "x1", Template: template.ID}, labEngine{CPUs: 4}); err == nil || !strings.Contains(err.Error(), "unknown template") {
		t.Fatalf("deleted template accepted: %v", err)
	}
}

func TestFirstBootScript(t *testing.T) {
	vm := labVM{ID: "ffffffffffff", Name: "app", Username: "lab", Script: "#!/bin/bash\napt-get install -y nginx\n"}
	image, _ := labImageByID("ubuntu-24.04-minimal")
	data := labUserData(vm, image, "ssh-ed25519 AAAA lab", "", "")
	if !strings.Contains(data, labScriptExit) || !strings.Contains(data, "base64 -d") {
		t.Fatalf("script not in the user data:\n%s", data)
	}
	if strings.Contains(data, "apt-get install -y nginx") {
		t.Fatal("the script must be encoded, not spliced into YAML")
	}
	without := labUserData(labVM{ID: vm.ID, Name: vm.Name, Username: "lab"}, image, "ssh-ed25519 AAAA lab", "", "")
	if strings.Contains(without, labScriptExit) {
		t.Fatal("a machine without a script runs one")
	}
	lab := newLab(t.TempDir())
	if _, err := lab.validateCreate(labCreateRequest{Name: "app", ImageID: image.ID, CPUs: 1, MemoryMB: 1024, DiskGB: 20, Username: "lab",
		Script: strings.Repeat("x", labScriptLimit+1)}, labEngine{CPUs: 4}); err == nil || !strings.Contains(err.Error(), "script") {
		t.Fatalf("oversized script accepted: %v", err)
	}
}

func TestDataDiskArgsAndMounts(t *testing.T) {
	vm := labVM{ID: "111111111111", Name: "db", CPUs: 1, MemoryMB: 1024, MAC: "52:54:00:00:00:01",
		DataDisks: []labDataDisk{{ID: 1, SizeGB: 10}, {ID: 3, SizeGB: 5}}}
	args := strings.Join(qemuArgs(vm, `C:\lab\vms\111111111111`, "tcg", "max"), " ")
	for _, want := range []string{`data-1.qcow2,if=none,id=dd1`, "virtio-blk-pci,drive=dd1,serial=sp-data-1", "serial=sp-data-3"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	for _, good := range []string{"/data", "/data1", "/srv/mysql", "/mnt/disk-2", "/opt/app_data"} {
		if err := checkMount(good); err != nil {
			t.Errorf("%s refused: %v", good, err)
		}
	}
	for _, bad := range []string{"/", "/etc", "/usr/local", "/var/lib/mysql", "/home", "data", "/data/../etc", "/a b", "/tmp"} {
		if checkMount(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if err := checkDataDisks([]labDataDisk{{ID: 1, SizeGB: 10}, {ID: 1, SizeGB: 10}}); err == nil {
		t.Error("duplicate data disks accepted")
	}
	if err := checkDataDisks([]labDataDisk{{ID: 2, SizeGB: 10, Mount: "/etc"}}); err == nil {
		t.Error("a mount over /etc accepted")
	}
}

func TestSnapshotPlan(t *testing.T) {
	cases := []struct {
		vm    labVM
		every time.Duration
		keep  int
	}{
		{labVM{}, 0, 0},
		{labVM{AutoSnapshots: true}, 24 * time.Hour, labAutoKeep},
		{labVM{SnapshotEvery: "weekly", SnapshotKeep: 5}, 7 * 24 * time.Hour, 5},
		{labVM{SnapshotEvery: "daily"}, 24 * time.Hour, labAutoKeep},
	}
	for index, test := range cases {
		every, keep := snapshotPlan(test.vm)
		if every != test.every || keep != test.keep {
			t.Errorf("case %d: %v %d", index, every, keep)
		}
	}
	lab := newLab(t.TempDir())
	if err := lab.saveMachine(labVM{ID: "222222222222", Name: "db", AutoSnapshots: true}); err != nil {
		t.Fatal(err)
	}
	if err := lab.setSnapshotPlan("222222222222", "hourly", 3); err == nil {
		t.Error("hourly accepted")
	}
	if err := lab.setSnapshotPlan("222222222222", "weekly", labAutoKeepMax+1); err == nil {
		t.Error("too many kept")
	}
	if err := lab.setSnapshotPlan("222222222222", "weekly", 4); err != nil {
		t.Fatal(err)
	}
	vm, _ := lab.machine("222222222222")
	if vm.AutoSnapshots || vm.SnapshotEvery != "weekly" || vm.SnapshotKeep != 4 {
		t.Fatalf("plan %+v", vm)
	}
	if err := lab.setSnapshotNote("222222222222", "before upgrade", "  mysql 8.0  "); err != nil {
		t.Fatal(err)
	}
	vm, _ = lab.machine("222222222222")
	if vm.SnapshotNotes["before upgrade"] != "mysql 8.0" {
		t.Fatalf("notes %v", vm.SnapshotNotes)
	}
}

func TestAutostartOrder(t *testing.T) {
	lab := newLab(t.TempDir())
	now := time.Now()
	for index, name := range []string{"app", "db", "cache"} {
		if err := lab.saveMachine(labVM{ID: strings.Repeat(fmt.Sprint(index+3), 12), Name: name, Autostart: true, CreatedAt: now.Add(time.Duration(index) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := lab.saveMachine(labVM{ID: "999999999999", Name: "off", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := lab.setAutostartOrder([]string{"444444444444", "555555555555", "333333333333"}, 45); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, vm := range autostartQueue(lab.machines()) {
		names = append(names, vm.Name)
	}
	if strings.Join(names, ",") != "db,cache,app" {
		t.Fatalf("order %v", names)
	}
	if lab.autostartDelay() != 45*time.Second || lab.autostartDelaySec() != 45 {
		t.Fatalf("delay %v", lab.autostartDelay())
	}
	if err := lab.setAutostartOrder(nil, 0); err != nil || lab.autostartDelay() != 0 || lab.autostartDelaySec() != 0 {
		t.Fatalf("no delay: %v %v", err, lab.autostartDelay())
	}
	if err := lab.setAutostartOrder([]string{"nope"}, 10); err == nil {
		t.Fatal("unknown machine accepted")
	}
}

func TestGuestPaths(t *testing.T) {
	if got, err := guestPath("/home/lab/../lab/./x"); err != nil || got != "/home/lab/x" {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"", "home/lab", "/a\nb"} {
		if _, err := guestPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, bad := range []string{"", "..", "a/b", "x\x00"} {
		if guestName(bad) == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if got := safeLocalName(`a:b*c?.txt. `); got != "a_b_c_.txt" {
		t.Fatalf("local name %q", got)
	}
	dir := t.TempDir()
	first := filepath.Join(dir, "x.tar.gz")
	if err := os.WriteFile(first, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := uniquePath(first); got != filepath.Join(dir, "x.tar (2).gz") {
		t.Fatalf("unique %q", got)
	}
	vm := labVM{Username: "lab"}
	if ownerFor(vm, "/home/lab/a") != "lab" || ownerFor(vm, "/home/lab") != "lab" || ownerFor(vm, "/home/labx") != "" || ownerFor(vm, "/opt/a") != "" {
		t.Fatal("owner")
	}
}

// The new routes answer, and machines being made into templates stay hidden.
func TestLabMoreRoutes(t *testing.T) {
	saved := labInstance
	labOnce.Do(func() {})
	labInstance = newLab(t.TempDir())
	defer func() { labInstance = saved }()
	for _, vm := range []labVM{{ID: "abcabcabcabc", Name: "web", Want: "stopped"}, {ID: "fedfedfedfed", Name: "template-x", Building: true}} {
		if err := labInstance.saveMachine(vm); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, path, body string) (int, string) {
		recorder := httptest.NewRecorder()
		(&Gateway{}).serveLab(recorder, httptest.NewRequest(method, labPrefix+path, strings.NewReader(body)))
		return recorder.Code, recorder.Body.String()
	}
	if code, body := call("POST", "vms/abcabcabcabc/snapshot-plan", `{"every":"weekly","keep":2}`); code != 200 {
		t.Fatalf("plan: %d %s", code, body)
	}
	if code, body := call("POST", "autostart-order", `{"ids":["abcabcabcabc"],"delaySec":30}`); code != 200 {
		t.Fatalf("order: %d %s", code, body)
	}
	if code, body := call("POST", "vms/abcabcabcabc/files/remove", `{"path":"/home/lab/x"}`); code != 400 || !strings.Contains(body, "start the machine") {
		t.Fatalf("files on a stopped machine: %d %s", code, body)
	}
	if code, body := call("DELETE", "vms/abcabcabcabc", ""); code != 200 {
		t.Fatalf("delete: %d %s", code, body)
	}
	_, state := call("GET", "state", "")
	if !strings.Contains(state, `"trash":[{"id":"abcabcabcabc"`) || strings.Contains(state, "template-x") {
		t.Fatalf("state: %s", clip(state, 400))
	}
	if code, body := call("POST", "trash/abcabcabcabc/restore", ""); code != 200 || !strings.Contains(body, `"name":"web"`) {
		t.Fatalf("restore: %d %s", code, body)
	}
	if vm, err := labInstance.machine("abcabcabcabc"); err != nil || vm.SnapshotEvery != "weekly" || vm.AutostartOrder != 1 {
		t.Fatalf("after restore %+v %v", vm, err)
	}
}
