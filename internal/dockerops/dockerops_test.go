package dockerops

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestParseVolumes(t *testing.T) {
	output := strings.Join([]string{
		`SPVOL {"CreatedAt":"2026-11-01T10:00:00Z","Driver":"local","Mountpoint":"/var/lib/docker/volumes/pgdata/_data","Name":"pgdata"}`,
		`SPVOL {"Driver":"local","Name":"0123456789abcdef0123456789abcdef"}`,
		`SPVOL {"Driver":"local","Name":"spare"}`,
		`SPUSE db|pgdata`,
		`SPUSE web|/srv/site,0123456789ab…`,
		`SPUSE idle|`,
		`SPDF pgdata 1.2GB`,
	}, "\n")
	volumes := ParseVolumes(output)
	if len(volumes) != 3 || volumes[0].Size != "1.2GB" || len(volumes[0].UsedBy) != 1 || volumes[0].UsedBy[0] != "db" {
		t.Fatalf("%+v", volumes)
	}
	if len(volumes[1].UsedBy) != 1 || volumes[1].UsedBy[0] != "web" {
		t.Fatalf("anonymous volume users: %+v", volumes[1])
	}
	if len(volumes[2].UsedBy) != 0 {
		t.Fatalf("spare volume: %+v", volumes[2])
	}
}

func TestValidation(t *testing.T) {
	if _, err := VolumeCreateCommand("bad name", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal("volume name with a space accepted")
	}
	if command, err := VolumeCreateCommand("data", ""); err != nil || !strings.HasSuffix(command, "$D volume create --driver 'local' 'data'") {
		t.Fatalf("%q %v", command, err)
	}
	if _, err := NetworkAttachCommand(true, "net", "a;rm"); err == nil {
		t.Fatal("container name with ; accepted")
	}
	if command, _ := NetworkAttachCommand(false, "net", "web"); !strings.HasSuffix(command, "$D network disconnect -- 'net' 'web'") {
		t.Fatal(command)
	}
}

func TestUpdateCommand(t *testing.T) {
	command, err := UpdateCommand("web", Limits{CPUs: 1.5, MemoryMiB: 512, RestartPolicy: "on-failure:3"})
	if err != nil || !strings.HasSuffix(command, "$D update --cpus 1.5 --memory 512m --memory-swap 1024m --restart on-failure:3 -- 'web'") {
		t.Fatalf("%q %v", command, err)
	}
	if command, _ := UpdateCommand("web", Limits{CPUs: -1}); !strings.Contains(command, "--cpus 0 --") {
		t.Fatal(command)
	}
	for _, bad := range []Limits{{}, {MemoryMiB: 2}, {MemoryMiB: -1}, {CPUs: 999}, {RestartPolicy: "sometimes"}} {
		if _, err := UpdateCommand("web", bad); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	limits, err := ParseLimits("noise\n1500000000 536870912 on-failure 3\n")
	if err != nil || limits.CPUs != 1.5 || limits.MemoryMiB != 512 || limits.RestartPolicy != "on-failure:3" {
		t.Fatalf("%+v %v", limits, err)
	}
	if limits, _ := ParseLimits("0 0  0"); limits.RestartPolicy != "no" {
		t.Fatalf("%+v", limits)
	}
}

func TestCleanup(t *testing.T) {
	output := strings.Join([]string{
		`SPDF {"Active":"2","Reclaimable":"1.1GB (52%)","Size":"2.1GB","TotalCount":"5","Type":"Images"}`,
		`SPIMG sha256:abc|<none>:<none>|300MB|2 weeks ago`,
		`SPCTR 1a2b|old-job|0B (virtual 80MB)|Exited (0) 3 days ago`,
		`SPVOLD d00d`,
	}, "\n")
	cleanup := ParseCleanup(output)
	if len(cleanup.Usage) != 1 || cleanup.Usage[0].Reclaimable != "1.1GB (52%)" || len(cleanup.Images) != 1 || cleanup.Containers[0].Name != "old-job" || cleanup.Volumes[0].Name != "d00d" {
		t.Fatalf("%+v", cleanup)
	}
	command, err := PruneCommand([]string{"images", "containers", "images"}, true)
	if err != nil || strings.Count(command, "image prune -f -a") != 1 || !strings.Contains(command, "container prune -f") {
		t.Fatalf("%q %v", command, err)
	}
	if _, err := PruneCommand([]string{"system"}, false); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if got := Reclaimed("Deleted: x\nTotal reclaimed space: 1.2GB\n== volumes\nTotal reclaimed space: 0B"); len(got) != 2 || got[0] != "1.2GB" {
		t.Fatalf("%v", got)
	}
}

func TestParseEvents(t *testing.T) {
	output := `{"status":"die","id":"abc","Type":"container","Action":"die","Actor":{"ID":"0123456789abcdef","Attributes":{"name":"web","exitCode":"137","image":"nginx"}},"time":1762590000,"timeNano":1762590000123456789}
{"Type":"container","Action":"exec_start: bash -c ls","Actor":{"ID":"0123456789abcdef","Attributes":{"name":"web"}},"timeNano":1762590001000000000}
{"Type":"network","Action":"connect","Actor":{"ID":"fedcba9876543210","Attributes":{"container":"0123","name":"bridge","type":"bridge"}},"timeNano":1762590002000000000}
garbage`
	events := ParseEvents(output)
	if len(events) != 3 || events[0].Name != "web" || events[0].Attrs["exitCode"] != "137" || events[1].Action != "exec_start" || events[2].Name != "bridge" {
		t.Fatalf("%+v", events)
	}
	if events[0].Time.Year() != 2025 && events[0].Time.Year() != 2026 {
		t.Fatalf("time %v", events[0].Time)
	}
}

func TestParseList(t *testing.T) {
	gnu := "total 12\ndrwxr-xr-x 2 root root 4096 Nov  8 08:00 conf.d\n-rw-r--r-- 1 nginx nginx 1234 Jan  2  2025 nginx.conf\nlrwxrwxrwx 1 root root 11 Nov  8 08:00 log -> /var/log/x\ncrw-rw-rw- 1 root root 1, 3 Nov  8 08:00 null\n-rw-r--r-- 1 root root 0 Nov  8 08:00 name with spaces\n"
	entries := ParseList("/etc/nginx", gnu)
	if len(entries) != 5 {
		t.Fatalf("%+v", entries)
	}
	if !entries[0].Dir || entries[0].Path != "/etc/nginx/conf.d" || entries[1].Size != 1234 || entries[1].Owner != "nginx:nginx" || entries[2].Link != "/var/log/x" || entries[4].Name != "name with spaces" {
		t.Fatalf("%+v", entries)
	}
	busybox := "-rw-r--r--    1 root     root           612 Nov  8 08:00 index.html\n"
	if entries := ParseList("/usr/share/nginx/html", busybox); len(entries) != 1 || entries[0].Size != 612 {
		t.Fatalf("%+v", entries)
	}
	if _, _, err := ListCommand("web", "relative"); err == nil {
		t.Fatal("relative path accepted")
	}
}

type fakeHosts struct{}

func (fakeHosts) AuthorizeLevel(_ hosts.User, hostID string, _ hosts.Level) (hosts.Host, error) {
	if hostID == "win" {
		return hosts.Host{OS: "windows"}, nil
	}
	return hosts.Host{ID: hostID, OS: "linux"}, nil
}

func TestServiceReadAndAudit(t *testing.T) {
	var audited []string
	reply := ""
	service := &Service{Hosts: fakeHosts{}, Exec: func(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (hostexec.Result, error) {
		return hostexec.Result{Output: reply}, nil
	}, Record: func(_ hosts.User, _ string, action, target string, err error) {
		audited = append(audited, action+" "+target)
	}}
	user := hosts.User{ID: "u", Role: "admin"}
	reply = "hello\n"
	text, truncated, err := service.ReadFile(context.Background(), user, "h", "web", "/etc/hostname")
	if err != nil || text != "hello\n" || truncated {
		t.Fatalf("%q %v %v", text, truncated, err)
	}
	reply = "bin\x00ary"
	if _, _, err := service.ReadFile(context.Background(), user, "h", "web", "/bin/sh"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("binary read: %v", err)
	}
	reply = ""
	if err := service.CreateVolume(context.Background(), user, "h", "data", ""); err != nil || len(audited) != 1 || audited[0] != "docker.volume_create data" {
		t.Fatalf("%v %v", err, audited)
	}
	if _, err := service.Volumes(context.Background(), user, "win"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("windows host: %v", err)
	}
	reply = "SPCOPY /tmp/wrong"
	if _, err := service.CopyOut(context.Background(), user, "h", "web", "/etc/nginx"); err == nil {
		t.Fatal("copy without confirmation accepted")
	}
}
