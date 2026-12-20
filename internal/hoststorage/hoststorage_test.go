package hoststorage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A cloud host: vda (40 GiB, enlarged from 20) with vda1 on / (ext4),
// vdb empty, vdc with an LVM volume on /data (xfs), a swap file, and an
// interactive shell that echoes the script first.
const fixture = `echo "__LSBLK__"
__LSBLK__
NAME="vda" KNAME="vda" PKNAME="" TYPE="disk" SIZE="42949672960" FSTYPE="" MOUNTPOINT="" UUID="" LABEL="" MODEL="" ROTA="1" RO="0"
NAME="vda1" KNAME="vda1" PKNAME="vda" TYPE="part" SIZE="21473787904" FSTYPE="ext4" MOUNTPOINT="/" UUID="11111111-aaaa" LABEL="" MODEL="" ROTA="1" RO="0"
NAME="vdb" KNAME="vdb" PKNAME="" TYPE="disk" SIZE="107374182400" FSTYPE="" MOUNTPOINT="" UUID="" LABEL="" MODEL="" ROTA="1" RO="0"
NAME="vdc" KNAME="vdc" PKNAME="" TYPE="disk" SIZE="53687091200" FSTYPE="" MOUNTPOINT="" UUID="" LABEL="" MODEL="" ROTA="1" RO="0"
NAME="vdc1" KNAME="vdc1" PKNAME="vdc" TYPE="part" SIZE="53686042624" FSTYPE="LVM2_member" MOUNTPOINT="" UUID="pv-uuid" LABEL="" MODEL="" ROTA="1" RO="0"
NAME="data-lv" KNAME="dm-0" PKNAME="vdc1" TYPE="lvm" SIZE="32212254720" FSTYPE="xfs" MOUNTPOINT="/data" UUID="lv-uuid" LABEL="" MODEL="" ROTA="1" RO="0"
NAME="vdd" KNAME="vdd" PKNAME="" TYPE="disk" SIZE="10737418240" FSTYPE="ext4" MOUNTPOINT="" UUID="vdd-uuid" LABEL="backup" MODEL="" ROTA="1" RO="0"
NAME="sr0" KNAME="sr0" PKNAME="" TYPE="rom" SIZE="1073741824" FSTYPE="" MOUNTPOINT="" UUID="" LABEL="" MODEL="QEMU\x20DVD-ROM" ROTA="1" RO="1"
__DF__
Filesystem     Type     1-blocks        Used   Available Capacity Mounted on
/dev/vda1      ext4  21003583488 10000000000 10000000000      50% /
tmpfs          tmpfs   104857600           0   104857600       0% /run
/dev/mapper/data-lv xfs 32196526080 1000000000 31196526080 4% /data
__DFI__
Filesystem      Inodes  IUsed   IFree IUse% Mounted on
/dev/vda1      1310720 131072 1179648   10% /
/dev/mapper/data-lv 15728640 100 15728540 1% /data
__FSTAB__
# /etc/fstab
UUID=11111111-aaaa / ext4 defaults 1 1
UUID=lv-uuid /data xfs defaults,nofail 0 0
/swapfile none swap sw 0 0
__SWAPS__
Filename    Type    Size    Used    Priority
/swapfile   file    2097148 524288  -2
__SWAPPINESS__
60
__MEM__
MemTotal:        2014000 kB
MemAvailable:    1024000 kB
__TOOLS__
growpart
resize2fs
xfs_growfs
mkfs.ext4
lvextend
pvresize
wipefs
fallocate
__END__
`

type fakeHost struct {
	os      string
	scripts []string
	answer  func(script string) (string, int, error)
}

func (f *fakeHost) service() *Service {
	return &Service{
		Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
			f.scripts = append(f.scripts, script)
			if strings.Contains(script, `echo "__LSBLK__"`) {
				return fixture, 0, nil
			}
			if f.answer != nil {
				return f.answer(script)
			}
			return "__DONE__\n", 0, nil
		},
		OS: func(user hosts.User, hostID string) (string, error) {
			if f.os == "" {
				return "Ubuntu 22.04", nil
			}
			return f.os, nil
		},
	}
}

func (f *fakeHost) last() string { return f.scripts[len(f.scripts)-1] }

var admin = hosts.User{ID: "u1", Role: "admin"}

func TestOverviewReadsDisksFilesystemsFstabAndSwap(t *testing.T) {
	host := &fakeHost{}
	overview, err := host.service().Overview(context.Background(), admin, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if len(overview.Devices) != 8 {
		t.Fatalf("devices = %d", len(overview.Devices))
	}
	byName := map[string]Device{}
	for _, device := range overview.Devices {
		byName[device.Name] = device
	}
	if byName["data-lv"].Path != "/dev/mapper/data-lv" || byName["vda1"].Parent != "vda" || byName["sr0"].Model != "QEMU DVD-ROM" {
		t.Fatalf("devices parsed wrong: %+v", byName)
	}
	if byName["vda"].Unallocated < 20<<30 {
		t.Fatalf("vda unallocated = %d", byName["vda"].Unallocated)
	}
	if len(overview.Filesystems) != 2 {
		t.Fatalf("tmpfs should be left out: %+v", overview.Filesystems)
	}
	root := overview.Filesystems[0]
	if root.Mountpoint != "/" || !root.Protected || !root.Growable || !root.InFstab || root.InodesUsed != 10 {
		t.Fatalf("root = %+v", root)
	}
	if overview.Filesystems[1].Growable {
		t.Fatalf("/data has no space to grow into: %+v", overview.Filesystems[1])
	}
	if overview.Swap.Total != 2097148*1024 || overview.Swap.Swappiness != 60 || !overview.Swap.Entries[0].InFstab || overview.Swap.MemAvailable != 1024000*1024 {
		t.Fatalf("swap = %+v", overview.Swap)
	}
	if !overview.Tools["growpart"] || overview.Tools["mkfs.xfs"] {
		t.Fatalf("tools = %v", overview.Tools)
	}
}

func TestWindowsHostIsRefusedOnLinuxMutations(t *testing.T) {
	host := &fakeHost{os: "Windows 10 Home China"}
	if _, err := host.service().Grow(context.Background(), admin, "h1", GrowRequest{Mountpoint: "/"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("grow err = %v", err)
	}
	if _, err := host.service().SetSwappiness(context.Background(), admin, "h1", 10); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("swappiness err = %v", err)
	}
	if len(host.scripts) != 0 {
		t.Fatal("linux storage mutations should not run on a Windows host")
	}
}

func TestParseWindowsOverview(t *testing.T) {
	sample := `__WIN_STORAGE_JSON__
{"systemDrive":"C:","memTotalKB":16777216,"memFreeKB":8388608,"disks":[{"number":0,"model":"Samsung SSD 980","size":512110190592,"unallocated":0,"readOnly":false,"mediaType":"SSD","health":"Healthy","bus":"NVMe"}],"partitions":[{"diskNumber":0,"partNumber":1,"letter":"C","size":256000000000,"type":"Basic"},{"diskNumber":0,"partNumber":2,"letter":"D","size":256000000000,"type":"Basic"}],"volumes":[{"id":"C:","label":"Windows","fs":"NTFS","size":256000000000,"free":100000000000,"driveType":3},{"id":"D:","label":"Data","fs":"NTFS","size":256000000000,"free":200000000000,"driveType":3}],"pagefiles":[{"name":"C:\\pagefile.sys","allocatedMB":4096,"usedMB":512}]}`
	ov, err := parseWindowsOverview(sample)
	if err != nil {
		t.Fatalf("parseWindowsOverview: %v", err)
	}
	if !ov.Tools["windows"] {
		t.Fatalf("expected windows tool flag, got %v", ov.Tools)
	}
	if len(ov.Filesystems) != 2 || ov.Filesystems[0].Mountpoint != `C:\` || !ov.Filesystems[0].Protected || ov.Filesystems[1].Protected {
		t.Fatalf("filesystems = %+v", ov.Filesystems)
	}
	if len(ov.Devices) != 3 || ov.Devices[0].Type != "disk" || ov.Devices[0].Label != "Healthy" {
		t.Fatalf("devices = %+v", ov.Devices)
	}
	if ov.Swap.Total != 4096*1024*1024 || ov.Swap.Used != 512*1024*1024 {
		t.Fatalf("swap = %+v", ov.Swap)
	}
}

func TestFormatRefusesUnlessSafe(t *testing.T) {
	cases := []struct {
		name    string
		request FormatRequest
		want    string
	}{
		{"confirm must repeat the name", FormatRequest{Device: "vdb", FSType: "ext4", Confirm: "vdc"}, "请输入设备名"},
		{"mounted partition", FormatRequest{Device: "vda1", FSType: "ext4", Confirm: "vda1"}, "已挂载在 /"},
		{"disk with partitions", FormatRequest{Device: "vda", FSType: "ext4", Confirm: "vda"}, "上有分区"},
		{"LVM physical volume", FormatRequest{Device: "vdc1", FSType: "ext4", Confirm: "vdc1"}, "LVM 物理卷"},
		{"unknown device", FormatRequest{Device: "sdz", FSType: "ext4", Confirm: "sdz"}, "这台主机上没有设备"},
		{"path injection", FormatRequest{Device: "/dev/vdb;reboot", FSType: "ext4", Confirm: "x"}, "不认识的设备"},
		{"only ext4 and xfs", FormatRequest{Device: "vdb", FSType: "ntfs", Confirm: "vdb"}, "ext4 或 xfs"},
		{"read-only", FormatRequest{Device: "sr0", FSType: "ext4", Confirm: "sr0"}, "不能格式化"},
		{"bad label", FormatRequest{Device: "vdb", FSType: "ext4", Confirm: "vdb", Label: "a b"}, "卷标"},
		{"system mount point", FormatRequest{Device: "vdb", FSType: "ext4", Confirm: "vdb", Mountpoint: "/usr/local"}, "系统目录"},
	}
	for _, item := range cases {
		host := &fakeHost{}
		_, err := host.service().Format(context.Background(), admin, "h1", item.request)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), item.want) {
			t.Errorf("%s: err = %v", item.name, err)
		}
		for _, script := range host.scripts {
			if strings.Contains(script, "mkfs") && !strings.Contains(script, "__LSBLK__") {
				t.Errorf("%s: mkfs ran", item.name)
			}
		}
	}
}

func TestFormatNeedsTheToolAndChecksAgainOnTheHost(t *testing.T) {
	host := &fakeHost{}
	_, err := host.service().Format(context.Background(), admin, "h1", FormatRequest{Device: "vdb", FSType: "xfs", Confirm: "vdb"})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "xfsprogs") {
		t.Fatalf("missing mkfs.xfs: err = %v", err)
	}
	host = &fakeHost{}
	result, err := host.service().Format(context.Background(), admin, "h1", FormatRequest{Device: "/dev/vdb", FSType: "ext4", Confirm: "/dev/vdb", Label: "data"})
	if err != nil {
		t.Fatal(err)
	}
	script := host.last()
	for _, want := range []string{"dev='/dev/vdb'", "lsblk -n -o MOUNTPOINT", "lsblk -n -o NAME", "wipefs -a", "mkfs.ext4"} {
		if !strings.Contains(script, want) {
			t.Errorf("format script lacks %q:\n%s", want, script)
		}
	}
	if !strings.Contains(result.Message, "formatted as ext4") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestFormatThatTheHostRefusesReportsWhy(t *testing.T) {
	host := &fakeHost{answer: func(string) (string, int, error) {
		return "__FAILED__ /dev/vdb 或它上面的分区正在挂载中\n", 0, nil
	}}
	_, err := host.service().Format(context.Background(), admin, "h1", FormatRequest{Device: "vdb", FSType: "ext4", Confirm: "vdb"})
	if !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "正在挂载中") {
		t.Fatalf("err = %v", err)
	}
}

func TestMountChecksAndWritesFstabByUUID(t *testing.T) {
	host := &fakeHost{}
	service := host.service()
	refusals := []struct {
		request MountRequest
		want    string
	}{
		{MountRequest{Device: "vdd", Mountpoint: "/etc/backup"}, "系统目录"},
		{MountRequest{Device: "vdd", Mountpoint: "/"}, "系统目录"},
		{MountRequest{Device: "vdd", Mountpoint: "/mnt/../etc"}, "绝对路径"},
		{MountRequest{Device: "vdd", Mountpoint: "/mnt/b k"}, "绝对路径"},
		{MountRequest{Device: "vdd", Mountpoint: "/data"}, "上已经挂载了别的设备"},
		{MountRequest{Device: "vdb", Mountpoint: "/mnt/new"}, "没有文件系统"},
		{MountRequest{Device: "vda1", Mountpoint: "/mnt/new"}, "已挂载在"},
		{MountRequest{Device: "vdd", Mountpoint: "/mnt/new", Options: "defaults;reboot"}, "挂载选项"},
	}
	for _, item := range refusals {
		if _, err := service.Mount(context.Background(), admin, "h1", item.request); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), item.want) {
			t.Errorf("%+v: err = %v", item.request, err)
		}
	}
	result, err := service.Mount(context.Background(), admin, "h1", MountRequest{Device: "vdd", Mountpoint: "/backup", Persist: true})
	if err != nil {
		t.Fatal(err)
	}
	script := host.last()
	for _, want := range []string{"UUID=vdd-uuid /backup ext4 defaults,nofail 0 2", "cp -p /etc/fstab \"$backup\"", "mount -a -f", "不是空目录", `mount "$mp"`} {
		if !strings.Contains(script, want) {
			t.Errorf("mount script lacks %q:\n%s", want, script)
		}
	}
	if !strings.Contains(result.Message, "added to /etc/fstab") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestUnmountProtectsSystemMountsAndReportsBusy(t *testing.T) {
	host := &fakeHost{}
	if _, err := host.service().Unmount(context.Background(), admin, "h1", UnmountRequest{Mountpoint: "/"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("/ must stay mounted: %v", err)
	}
	if _, err := host.service().Unmount(context.Background(), admin, "h1", UnmountRequest{Mountpoint: "/mnt/none"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nothing mounted: %v", err)
	}
	busy := &fakeHost{answer: func(string) (string, int, error) {
		return "__FAILED__ /data 正在被使用，无法卸载。占用的程序：nginx\n", 0, nil
	}}
	if _, err := busy.service().Unmount(context.Background(), admin, "h1", UnmountRequest{Mountpoint: "/data"}); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "正在被使用") {
		t.Fatalf("busy: %v", err)
	}
	host = &fakeHost{}
	if _, err := host.service().Unmount(context.Background(), admin, "h1", UnmountRequest{Mountpoint: "/data", RemoveFstab: true}); err != nil {
		t.Fatal(err)
	}
	if script := host.last(); !strings.Contains(script, "umount \"$mp\"") || !strings.Contains(script, "$2 != mp") || !strings.Contains(script, "mount -a -f") {
		t.Fatalf("unmount script:\n%s", script)
	}
}

func TestGrowPlansPartitionAndLVM(t *testing.T) {
	host := &fakeHost{answer: func(string) (string, int, error) {
		return "__SIZES__ 21003583488 42003583488\n", 0, nil
	}}
	result, err := host.service().Grow(context.Background(), admin, "h1", GrowRequest{Mountpoint: "/"})
	if err != nil {
		t.Fatal(err)
	}
	script := host.last()
	for _, want := range []string{"/sys/class/block/vda/device/rescan", "growpart '/dev/vda' 1", "NOCHANGE", "resize2fs \"$src\""} {
		if !strings.Contains(script, want) {
			t.Errorf("grow / lacks %q:\n%s", want, script)
		}
	}
	if result.Before != 21003583488 || result.After != 42003583488 || !strings.Contains(result.Message, "grown from 19.6 GiB to 39.1 GiB") {
		t.Fatalf("message = %q", result.Message)
	}
	// /data is xfs on LVM; xfs_growfs is there, so the plan runs.
	host = &fakeHost{answer: func(string) (string, int, error) { return "__SIZES__ 5 5\n", 0, nil }}
	result, err = host.service().Grow(context.Background(), admin, "h1", GrowRequest{Mountpoint: "/data"})
	if err != nil {
		t.Fatal(err)
	}
	script = host.last()
	for _, want := range []string{"growpart '/dev/vdc' 1", "pvresize '/dev/vdc1'", "lvextend -l +100%FREE '/dev/mapper/data-lv'", "xfs_growfs \"$mp\""} {
		if !strings.Contains(script, want) {
			t.Errorf("grow /data lacks %q:\n%s", want, script)
		}
	}
	if !strings.Contains(result.Message, "already uses all the space") {
		t.Fatalf("message = %q", result.Message)
	}
	if _, err := host.service().Grow(context.Background(), admin, "h1", GrowRequest{Mountpoint: "/nothing"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown mount: %v", err)
	}
}

func TestGrowNamesAMissingTool(t *testing.T) {
	host := &fakeHost{}
	service := host.service()
	run := service.Run
	service.Run = func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
		output, code, err := run(ctx, user, hostID, script, timeout)
		return strings.Replace(output, "growpart\n", "", 1), code, err
	}
	if _, err := service.Grow(context.Background(), admin, "h1", GrowRequest{Mountpoint: "/"}); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "cloud-utils-growpart") {
		t.Fatalf("err = %v", err)
	}
}

func TestSwapChanges(t *testing.T) {
	host := &fakeHost{}
	service := host.service()
	for _, size := range []int{0, 32, 70000} {
		if _, err := service.CreateSwap(context.Background(), admin, "h1", SwapRequest{SizeMB: size}); !errors.Is(err, ErrInvalid) {
			t.Errorf("size %d: %v", size, err)
		}
	}
	if _, err := service.CreateSwap(context.Background(), admin, "h1", SwapRequest{SizeMB: 1024}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("/swapfile exists already: %v", err)
	}
	if _, err := service.CreateSwap(context.Background(), admin, "h1", SwapRequest{Path: "/etc/swap", SizeMB: 1024}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("system path: %v", err)
	}
	if _, err := service.CreateSwap(context.Background(), admin, "h1", SwapRequest{Path: "/swap2", SizeMB: 1024}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"size=1024", "含 1 GiB 余量", "fallocate", "dd if=/dev/zero", "none swap sw 0 0", "mount -a -f"} {
		if !strings.Contains(host.last(), want) {
			t.Errorf("create swap lacks %q", want)
		}
	}
	if _, err := service.ResizeSwap(context.Background(), admin, "h1", SwapRequest{Path: "/swapfile", SizeMB: 4096}); err != nil {
		t.Fatal(err)
	}
	if script := host.last(); !strings.Contains(script, "可能让主机内存耗尽") || !strings.Contains(script, "swapoff \"$path\"") {
		t.Fatalf("resize script:\n%s", script)
	}
	if _, err := service.ResizeSwap(context.Background(), admin, "h1", SwapRequest{Path: "/swap9", SizeMB: 4096}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("not swap: %v", err)
	}
	if _, err := service.RemoveSwap(context.Background(), admin, "h1", SwapRequest{Path: "/swapfile", DeleteFile: true}); err != nil {
		t.Fatal(err)
	}
	if script := host.last(); !strings.Contains(script, `$3 == "swap"`) || !strings.Contains(script, "rm -f \"$path\"") {
		t.Fatalf("remove script:\n%s", script)
	}
	if _, err := service.RemoveSwap(context.Background(), admin, "h1", SwapRequest{Path: "/nope"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown swap: %v", err)
	}
	if _, err := service.SetSwappiness(context.Background(), admin, "h1", 101); !errors.Is(err, ErrInvalid) {
		t.Fatalf("swappiness 101: %v", err)
	}
	if _, err := service.SetSwappiness(context.Background(), admin, "h1", 10); err != nil || !strings.Contains(host.last(), "99-server-panel-swap.conf") {
		t.Fatalf("swappiness: %v", err)
	}
}

// Scripts reach some hosts through an interactive shell, where a tab
// triggers completion and hangs the session.
func TestScriptsHaveNoTabs(t *testing.T) {
	host := &fakeHost{answer: func(string) (string, int, error) { return "__SIZES__ 1 2\n__DONE__\n", 0, nil }}
	service := host.service()
	ctx := context.Background()
	_, _ = service.Mount(ctx, admin, "h1", MountRequest{Device: "vdd", Mountpoint: "/backup", Persist: true})
	_, _ = service.Unmount(ctx, admin, "h1", UnmountRequest{Mountpoint: "/data", RemoveFstab: true})
	_, _ = service.Format(ctx, admin, "h1", FormatRequest{Device: "vdb", FSType: "ext4", Confirm: "vdb"})
	_, _ = service.Grow(ctx, admin, "h1", GrowRequest{Mountpoint: "/"})
	_, _ = service.Grow(ctx, admin, "h1", GrowRequest{Mountpoint: "/data"})
	_, _ = service.CreateSwap(ctx, admin, "h1", SwapRequest{Path: "/swap2", SizeMB: 512})
	_, _ = service.ResizeSwap(ctx, admin, "h1", SwapRequest{Path: "/swapfile", SizeMB: 512})
	_, _ = service.RemoveSwap(ctx, admin, "h1", SwapRequest{Path: "/swapfile"})
	_, _ = service.SetSwappiness(ctx, admin, "h1", 10)
	if len(host.scripts) < 17 {
		t.Fatalf("only %d scripts ran", len(host.scripts))
	}
	for _, script := range host.scripts {
		if strings.Contains(script, "\t") {
			t.Fatalf("script has a tab:\n%s", script)
		}
	}
}

func TestOverviewSendsEmptyListsNotNull(t *testing.T) {
	// A host without swap or fstab entries: the page reads these as arrays.
	overview := parseOverview(sections("__LSBLK__\n__DF__\n__DFI__\n__FSTAB__\n__SWAPS__\nFilename\tType\tSize\tUsed\tPriority\n__SWAPPINESS__\n60\n__MEM__\n__TOOLS__\n__END__\n"))
	encoded, err := json.Marshal(overview)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "null") {
		t.Fatalf("null in %s", encoded)
	}
}

func TestFormatRefusesAPartitionOnTheSystemDisk(t *testing.T) {
	// web02: vda1 is the 1 MB BIOS boot partition, unmounted, next to /.
	devices := []Device{
		{Name: "vda", KName: "vda", Path: "/dev/vda", Type: "disk"},
		{Name: "vda1", KName: "vda1", Path: "/dev/vda1", Parent: "vda", Type: "part"},
		{Name: "vda2", KName: "vda2", Path: "/dev/vda2", Parent: "vda", Type: "part", FSType: "LVM2_member"},
		{Name: "vg-root", KName: "dm-0", Path: "/dev/mapper/vg-root", Parent: "vda2", Type: "lvm", FSType: "xfs", Mountpoint: "/"},
		{Name: "vdb", KName: "vdb", Path: "/dev/vdb", Type: "disk"},
		{Name: "vdb1", KName: "vdb1", Path: "/dev/vdb1", Parent: "vdb", Type: "part", Mountpoint: "/data"},
		{Name: "vdb2", KName: "vdb2", Path: "/dev/vdb2", Parent: "vdb", Type: "part"},
	}
	overview := Overview{Devices: devices}
	find := func(name string) Device {
		for _, device := range devices {
			if device.Name == name {
				return device
			}
		}
		t.Fatalf("no %s", name)
		return Device{}
	}
	if reason := inUse(overview, find("vda1")); !strings.Contains(reason, "系统盘 /dev/vda") || !strings.Contains(reason, "挂载在这块盘上") {
		t.Fatalf("vda1: %q", reason)
	}
	// A free partition on a data disk can still be formatted.
	if reason := inUse(overview, find("vdb2")); reason != "" {
		t.Fatalf("vdb2: %q", reason)
	}
}
