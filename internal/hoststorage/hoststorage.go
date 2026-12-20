// Package hoststorage manages the disks of a Linux host: disks and
// partitions with their use, mounting (now and at boot), formatting, growing
// a partition and its filesystem after a cloud disk was enlarged (LVM
// included), and swap files.
//
// Every script is fixed text with quoted values; device names and paths are
// checked against what the host reported a moment earlier, so a request can
// only name a device that exists and is in the expected state. Changes to
// /etc/fstab keep a backup, are checked with mount itself and are put back
// when the check fails.
package hoststorage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

var (
	ErrInvalid     = errors.New("invalid request")
	ErrUnsupported = errors.New("not supported on this host")
	// ErrFailed is a change the host refused or could not finish; the
	// reason says why (busy, not empty, out of space…).
	ErrFailed = errors.New("host refused the change")
)

// Runner runs a POSIX shell script as root on the host for user.
type Runner func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error)

// HostOS returns the operating system the panel recorded for a host.
type HostOS func(user hosts.User, hostID string) (string, error)

type Service struct {
	Run Runner
	OS  HostOS
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
}

var quote = shellquote.Quote

const (
	readTimeout   = 45 * time.Second
	changeTimeout = 3 * time.Minute
	longTimeout   = 10 * time.Minute
)

func clip(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		return "…" + value[len(value)-limit:]
	}
	return value
}

// marker finds a line starting with name. Only a line start counts: a host
// reached through an interactive shell echoes the script back first.
func marker(output, name string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			return strings.TrimSpace(line[len(name):]), true
		}
	}
	return "", false
}

func (s *Service) linux(user hosts.User, hostID string) error {
	if s == nil || s.Run == nil {
		return errors.New("host execution is unavailable")
	}
	if s.OS == nil {
		return nil
	}
	osName, err := s.OS(user, hostID)
	if err != nil {
		return err
	}
	if strings.Contains(strings.ToLower(osName), "windows") {
		return unsupported("存储管理只支持 Linux 主机；Windows 请用磁盘管理")
	}
	return nil
}

// run fails on a non-zero exit and turns "__FAILED__ reason" into the error.
func (s *Service) run(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, error) {
	if err := s.linux(user, hostID); err != nil {
		return "", err
	}
	output, code, err := s.Run(ctx, user, hostID, script, timeout)
	if err != nil {
		return output, err
	}
	if reason, found := marker(output, "__FAILED__"); found {
		return output, fmt.Errorf("%w: %s", ErrFailed, reason)
	}
	if reason, found := marker(output, "__UNSUPPORTED__"); found {
		return output, unsupported("%s", reason)
	}
	if code != 0 {
		return output, fmt.Errorf("exit %d: %s", code, clip(output, 600))
	}
	return output, nil
}

// ---- reading ----

// Device is one block device as lsblk reports it. Parent is the device it
// sits on (a partition's disk, a logical volume's physical volume).
type Device struct {
	Name       string `json:"name"`
	KName      string `json:"kname"`
	Path       string `json:"path"`
	Parent     string `json:"parent,omitempty"`
	Type       string `json:"type"` // disk, part, lvm, crypt, raid*, rom, loop
	Size       int64  `json:"size"`
	FSType     string `json:"fstype,omitempty"`
	Mountpoint string `json:"mountpoint,omitempty"`
	UUID       string `json:"uuid,omitempty"`
	Label      string `json:"label,omitempty"`
	Model      string `json:"model,omitempty"`
	Rotational bool   `json:"rotational"`
	ReadOnly   bool   `json:"readOnly"`
	// Unallocated is the space on a disk not covered by its partitions.
	Unallocated int64 `json:"unallocated,omitempty"`
}

// Filesystem is one mounted filesystem with its use.
type Filesystem struct {
	Source     string `json:"source"`
	Type       string `json:"type"`
	Size       int64  `json:"size"`
	Used       int64  `json:"used"`
	Available  int64  `json:"available"`
	Mountpoint string `json:"mountpoint"`
	InodesUsed int    `json:"inodesUsedPercent"`
	// DeviceSize is the size of the device under the filesystem; when it is
	// clearly larger than Size the filesystem can grow (Growable).
	DeviceSize int64 `json:"deviceSize,omitempty"`
	Growable   bool  `json:"growable"`
	Protected  bool  `json:"protected"`
	InFstab    bool  `json:"inFstab"`
}

// FstabEntry is one line of /etc/fstab.
type FstabEntry struct {
	Spec       string `json:"spec"`
	Mountpoint string `json:"mountpoint"`
	Type       string `json:"type"`
	Options    string `json:"options"`
	Mounted    bool   `json:"mounted"`
}

type SwapEntry struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"` // file or partition
	Size     int64  `json:"size"`
	Used     int64  `json:"used"`
	Priority int    `json:"priority"`
	InFstab  bool   `json:"inFstab"`
}

type Swap struct {
	Entries      []SwapEntry `json:"entries"`
	Total        int64       `json:"total"`
	Used         int64       `json:"used"`
	Swappiness   int         `json:"swappiness"`
	MemTotal     int64       `json:"memTotal"`
	MemAvailable int64       `json:"memAvailable"`
}

type Overview struct {
	Devices     []Device        `json:"devices"`
	Filesystems []Filesystem    `json:"filesystems"`
	Fstab       []FstabEntry    `json:"fstab"`
	Swap        Swap            `json:"swap"`
	Tools       map[string]bool `json:"tools"`
}

// The overview script prints each section after a marker line. No tabs and
// nothing beyond POSIX sh: some hosts are reached through an interactive
// shell.
const overviewScript = `export LC_ALL=C
echo "__LSBLK__"
lsblk -P -b -o NAME,KNAME,PKNAME,TYPE,SIZE,FSTYPE,MOUNTPOINT,UUID,LABEL,MODEL,ROTA,RO 2>/dev/null || lsblk -P -b -o NAME,KNAME,TYPE,SIZE,FSTYPE,MOUNTPOINT,UUID,LABEL,MODEL,ROTA,RO
echo "__DF__"
df -P -B1 -T 2>/dev/null
echo "__DFI__"
df -P -i 2>/dev/null
echo "__FSTAB__"
cat /etc/fstab 2>/dev/null
echo "__SWAPS__"
cat /proc/swaps 2>/dev/null
echo "__SWAPPINESS__"
cat /proc/sys/vm/swappiness 2>/dev/null
echo "__MEM__"
grep -E '^(MemTotal|MemAvailable):' /proc/meminfo 2>/dev/null
echo "__TOOLS__"
for t in growpart resize2fs xfs_growfs mkfs.ext4 mkfs.xfs lvextend pvresize wipefs fallocate; do command -v "$t" >/dev/null 2>&1 && echo "$t"; done
echo "__END__"
`

var sectionNames = []string{"__LSBLK__", "__DF__", "__DFI__", "__FSTAB__", "__SWAPS__", "__SWAPPINESS__", "__MEM__", "__TOOLS__", "__END__"}

// sections splits the output at the marker lines (whole lines only).
func sections(output string) map[string][]string {
	result := map[string][]string{}
	current := ""
	known := map[string]bool{}
	for _, name := range sectionNames {
		known[name] = true
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(strings.TrimLeft(line, "\r"), "\r")
		if known[strings.TrimSpace(line)] {
			current = strings.TrimSpace(line)
			if _, seen := result[current]; !seen {
				result[current] = []string{}
			}
			continue
		}
		if current != "" && current != "__END__" && strings.TrimSpace(line) != "" {
			result[current] = append(result[current], line)
		}
	}
	return result
}

// Overview reads disks, filesystems, fstab and swap in one round trip.
func (s *Service) Overview(ctx context.Context, user hosts.User, hostID string) (Overview, error) {
	if win, err := s.isWindows(user, hostID); err != nil {
		return Overview{}, err
	} else if win {
		return s.windowsOverview(ctx, user, hostID)
	}
	output, err := s.run(ctx, user, hostID, overviewScript, readTimeout)
	if err != nil {
		return Overview{}, err
	}
	parts := sections(output)
	if _, ok := parts["__LSBLK__"]; !ok {
		return Overview{}, fmt.Errorf("主机返回了无法识别的内容：%s", clip(output, 300))
	}
	return parseOverview(parts), nil
}

var pairPattern = regexp.MustCompile(`([A-Z:-]+)="((?:[^"\\]|\\.)*)"`)

// unescape decodes lsblk's \xHH escapes (spaces in mount points, labels).
func unescape(value string) string {
	if !strings.Contains(value, `\x`) {
		return value
	}
	var out strings.Builder
	for index := 0; index < len(value); index++ {
		if value[index] == '\\' && index+3 < len(value) && value[index+1] == 'x' {
			if code, err := strconv.ParseUint(value[index+2:index+4], 16, 8); err == nil {
				out.WriteByte(byte(code))
				index += 3
				continue
			}
		}
		out.WriteByte(value[index])
	}
	return out.String()
}

func parseLsblk(lines []string) []Device {
	var devices []Device
	seen := map[string]bool{}
	for _, line := range lines {
		fields := map[string]string{}
		for _, match := range pairPattern.FindAllStringSubmatch(line, -1) {
			fields[match[1]] = unescape(match[2])
		}
		name := fields["NAME"]
		if name == "" {
			continue
		}
		kname := fields["KNAME"]
		if kname == "" {
			kname = name
		}
		key := name + "|" + fields["PKNAME"]
		if seen[key] {
			continue
		}
		seen[key] = true
		size, _ := strconv.ParseInt(fields["SIZE"], 10, 64)
		device := Device{
			Name: name, KName: kname, Parent: fields["PKNAME"], Type: fields["TYPE"], Size: size,
			FSType: fields["FSTYPE"], Mountpoint: fields["MOUNTPOINT"], UUID: fields["UUID"], Label: fields["LABEL"],
			Model: strings.TrimSpace(fields["MODEL"]), Rotational: fields["ROTA"] == "1", ReadOnly: fields["RO"] == "1",
		}
		device.Path = devicePath(device)
		devices = append(devices, device)
	}
	// lsblk without PKNAME (very old util-linux): a partition belongs to the
	// disk whose name starts its own (sda1 on sda, nvme0n1p1 on nvme0n1).
	for index, device := range devices {
		if device.Parent != "" || device.Type != "part" {
			continue
		}
		best := ""
		for _, disk := range devices {
			if disk.Type == "disk" && strings.HasPrefix(device.KName, disk.KName) && len(disk.KName) > len(best) {
				best = disk.KName
			}
		}
		devices[index].Parent = best
	}
	// Space on each disk its partitions do not cover.
	for index, device := range devices {
		if device.Type != "disk" {
			continue
		}
		var used int64
		children := 0
		for _, child := range devices {
			if child.Parent == device.KName && child.Type == "part" {
				used += child.Size
				children++
			}
		}
		if children > 0 && device.Size-used > 16<<20 {
			devices[index].Unallocated = device.Size - used
		}
	}
	return devices
}

func devicePath(device Device) string {
	switch {
	case device.Type == "lvm" || device.Type == "crypt" || strings.HasPrefix(device.KName, "dm-") && device.Type != "disk":
		return "/dev/mapper/" + device.Name
	default:
		return "/dev/" + device.Name
	}
}

// pseudo filesystems are left out of the list.
var pseudoFS = map[string]bool{"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true, "efivarfs": true, "proc": true, "sysfs": true, "cgroup": true, "cgroup2": true, "devpts": true, "shm": true, "nsfs": true, "fuse.lxcfs": true}

func parseDF(lines, inodeLines []string) []Filesystem {
	inodes := map[string]int{}
	for index, line := range inodeLines {
		fields := strings.Fields(line)
		if index == 0 && len(fields) > 0 && fields[0] == "Filesystem" || len(fields) < 6 {
			continue
		}
		percent, _ := strconv.Atoi(strings.TrimSuffix(fields[4], "%"))
		inodes[strings.Join(fields[5:], " ")] = percent
	}
	var result []Filesystem
	for index, line := range lines {
		fields := strings.Fields(line)
		if index == 0 && len(fields) > 0 && fields[0] == "Filesystem" || len(fields) < 7 {
			continue
		}
		if pseudoFS[fields[1]] {
			continue
		}
		size, _ := strconv.ParseInt(fields[2], 10, 64)
		used, _ := strconv.ParseInt(fields[3], 10, 64)
		available, _ := strconv.ParseInt(fields[4], 10, 64)
		mountpoint := strings.Join(fields[6:], " ")
		result = append(result, Filesystem{
			Source: fields[0], Type: fields[1], Size: size, Used: used, Available: available,
			Mountpoint: mountpoint, InodesUsed: inodes[mountpoint], Protected: protectedMount(mountpoint),
		})
	}
	return result
}

func parseFstab(lines []string) []FstabEntry {
	var result []FstabEntry
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			continue
		}
		entry := FstabEntry{Spec: fields[0], Mountpoint: unescapeOctal(fields[1]), Type: fields[2]}
		if len(fields) > 3 {
			entry.Options = fields[3]
		}
		result = append(result, entry)
	}
	return result
}

// unescapeOctal decodes fstab's \040 escapes.
func unescapeOctal(value string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, " ", `\134`, `\`).Replace(value)
}

func parseSwaps(lines []string) []SwapEntry {
	var result []SwapEntry
	for index, line := range lines {
		fields := strings.Fields(line)
		if index == 0 && len(fields) > 0 && fields[0] == "Filename" || len(fields) < 5 {
			continue
		}
		size, _ := strconv.ParseInt(fields[2], 10, 64)
		used, _ := strconv.ParseInt(fields[3], 10, 64)
		priority, _ := strconv.Atoi(fields[4])
		result = append(result, SwapEntry{Path: unescapeOctal(fields[0]), Kind: fields[1], Size: size * 1024, Used: used * 1024, Priority: priority})
	}
	return result
}

func parseOverview(parts map[string][]string) Overview {
	overview := Overview{Tools: map[string]bool{}}
	overview.Devices = parseLsblk(parts["__LSBLK__"])
	overview.Filesystems = parseDF(parts["__DF__"], parts["__DFI__"])
	overview.Fstab = parseFstab(parts["__FSTAB__"])
	overview.Swap.Entries = parseSwaps(parts["__SWAPS__"])
	if values := parts["__SWAPPINESS__"]; len(values) > 0 {
		overview.Swap.Swappiness, _ = strconv.Atoi(strings.TrimSpace(values[0]))
	}
	for _, line := range parts["__MEM__"] {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, _ := strconv.ParseInt(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			overview.Swap.MemTotal = value * 1024
		case "MemAvailable:":
			overview.Swap.MemAvailable = value * 1024
		}
	}
	for _, line := range parts["__TOOLS__"] {
		overview.Tools[strings.TrimSpace(line)] = true
	}
	mounted := map[string]bool{}
	for _, filesystem := range overview.Filesystems {
		mounted[filesystem.Mountpoint] = true
	}
	inFstab := map[string]bool{}
	for index, entry := range overview.Fstab {
		overview.Fstab[index].Mounted = mounted[entry.Mountpoint]
		inFstab[entry.Mountpoint] = true
		if entry.Type == "swap" {
			inFstab["swap:"+entry.Spec] = true
		}
	}
	for index := range overview.Filesystems {
		filesystem := &overview.Filesystems[index]
		filesystem.InFstab = inFstab[filesystem.Mountpoint]
		if device, ok := deviceForSource(overview.Devices, filesystem.Source); ok {
			filesystem.DeviceSize = device.Size
			grow := device.Size
			// A partition or volume whose disk or group has room counts too.
			if device.Type == "part" {
				if disk, ok := findKName(overview.Devices, device.Parent); ok && disk.Unallocated > 0 && isLastPartition(overview.Devices, device) {
					grow += disk.Unallocated
				}
			}
			filesystem.Growable = growableTypes[filesystem.Type] && grow > filesystem.Size+filesystem.Size/20+64<<20
		}
	}
	for index, entry := range overview.Swap.Entries {
		overview.Swap.Total += entry.Size
		overview.Swap.Used += entry.Used
		overview.Swap.Entries[index].InFstab = inFstab["swap:"+entry.Path]
	}
	// Empty lists go out as [] rather than null: a host without swap or
	// fstab entries crashed the storage page, which reads them as arrays.
	if overview.Devices == nil {
		overview.Devices = []Device{}
	}
	if overview.Filesystems == nil {
		overview.Filesystems = []Filesystem{}
	}
	if overview.Fstab == nil {
		overview.Fstab = []FstabEntry{}
	}
	if overview.Swap.Entries == nil {
		overview.Swap.Entries = []SwapEntry{}
	}
	return overview
}

var growableTypes = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true}

func findKName(devices []Device, kname string) (Device, bool) {
	for _, device := range devices {
		if device.KName == kname {
			return device, true
		}
	}
	return Device{}, false
}

// deviceForSource finds the device df names: /dev/sda1, /dev/mapper/vg-lv
// or /dev/dm-0.
func deviceForSource(devices []Device, source string) (Device, bool) {
	for _, device := range devices {
		if device.Path == source || "/dev/"+device.KName == source || "/dev/"+device.Name == source {
			return device, true
		}
	}
	return Device{}, false
}

var partitionNumber = regexp.MustCompile(`(\d+)$`)

// isLastPartition reports whether device has the highest partition number
// on its disk: only the last partition can grow into free space after it.
func isLastPartition(devices []Device, device Device) bool {
	number := partitionIndex(device.KName)
	for _, other := range devices {
		if other.Parent == device.Parent && other.Type == "part" && partitionIndex(other.KName) > number {
			return false
		}
	}
	return true
}

func partitionIndex(kname string) int {
	match := partitionNumber.FindStringSubmatch(kname)
	if match == nil {
		return 0
	}
	value, _ := strconv.Atoi(match[1])
	return value
}

// ---- checks shared by the changes ----

var (
	devicePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:+-]{0,127}$`)
	pathPattern    = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,200}$`)
	optionsPattern = regexp.MustCompile(`^[a-z0-9_,=.:-]{1,120}$`)
	labelPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{0,12}$`)
)

// systemMounts may never be mounted over, unmounted or formatted.
var systemMounts = map[string]bool{"/": true, "/boot": true, "/boot/efi": true, "/usr": true, "/var": true, "/etc": true, "/home": true, "/root": true, "/tmp": true, "/bin": true, "/sbin": true, "/lib": true, "/lib64": true}

var systemPrefixes = []string{"/proc", "/sys", "/dev", "/run", "/boot", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/var/lib/docker", "/var/lib/containerd", "/snap"}

func protectedMount(mountpoint string) bool {
	if systemMounts[mountpoint] {
		return true
	}
	for _, prefix := range systemPrefixes {
		if mountpoint == prefix || strings.HasPrefix(mountpoint, prefix+"/") {
			return true
		}
	}
	return false
}

func cleanPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len(value) > 1 {
		value = strings.TrimRight(value, "/")
	}
	if value == "/" {
		return value, nil
	}
	if !pathPattern.MatchString(value) || strings.Contains(value, "//") || strings.Contains(value, "/../") || strings.HasSuffix(value, "/..") || strings.Contains(value, "/./") || strings.HasSuffix(value, "/.") {
		return "", invalid("路径必须是绝对路径，只能用字母、数字、.、_、- 和 /")
	}
	return value, nil
}

// findDevice names a device the host listed: "vdb", "/dev/vdb" or
// "/dev/mapper/vg-data".
func findDevice(overview Overview, name string) (Device, error) {
	name = strings.TrimSpace(name)
	short := strings.TrimPrefix(strings.TrimPrefix(name, "/dev/mapper/"), "/dev/")
	if !devicePattern.MatchString(short) {
		return Device{}, invalid("不认识的设备 %q", name)
	}
	for _, device := range overview.Devices {
		if device.Name == short || device.KName == short || device.Path == name {
			return device, nil
		}
	}
	return Device{}, invalid("这台主机上没有设备 %s", name)
}

// subtree is the device and everything on it (partitions, volumes).
func subtree(devices []Device, root Device) []Device {
	result := []Device{root}
	for index := 0; index < len(result); index++ {
		for _, device := range devices {
			if device.Parent != "" && device.Parent == result[index].KName {
				result = append(result, device)
			}
		}
	}
	return result
}

// inUse explains why a device cannot be formatted, or "".
func inUse(overview Overview, device Device) string {
	swaps := map[string]bool{}
	for _, entry := range overview.Swap.Entries {
		swaps[entry.Path] = true
	}
	for _, item := range subtree(overview.Devices, device) {
		switch {
		case item.Mountpoint != "":
			return fmt.Sprintf("%s 已挂载在 %s", item.Path, item.Mountpoint)
		case swaps[item.Path] || swaps["/dev/"+item.KName]:
			return fmt.Sprintf("%s 正在用作 Swap", item.Path)
		case item.FSType == "LVM2_member":
			return fmt.Sprintf("%s 是 LVM 物理卷", item.Path)
		case strings.HasPrefix(item.FSType, "linux_raid") || item.FSType == "crypto_LUKS":
			return fmt.Sprintf("%s 属于 RAID 阵列或加密卷", item.Path)
		}
	}
	for _, entry := range overview.Fstab {
		for _, item := range subtree(overview.Devices, device) {
			if entry.Spec == item.Path || item.UUID != "" && entry.Spec == "UUID="+item.UUID {
				return fmt.Sprintf("%s 在 /etc/fstab 里挂载到 %s，请先删除这一条", item.Path, entry.Mountpoint)
			}
		}
	}
	if disk, mount := systemDisk(overview.Devices, device); mount != "" {
		return fmt.Sprintf("%s 在系统盘 %s 上（%s 挂载在这块盘上），系统盘上的分区不能格式化", device.Path, disk.Path, mount)
	}
	return ""
}

// systemDisk finds the disk under device and, when the system runs from
// that disk, a system mountpoint on it. A small unmounted partition next to
// the root filesystem is usually the boot loader's (BIOS boot, EFI), and
// formatting it leaves the host unable to start.
func systemDisk(devices []Device, device Device) (Device, string) {
	disk := device
	for range devices {
		parent, ok := findKName(devices, disk.Parent)
		if disk.Parent == "" || !ok {
			break
		}
		disk = parent
	}
	for _, item := range subtree(devices, disk) {
		if item.Mountpoint != "" && (systemMounts[item.Mountpoint] || item.Mountpoint == "[SWAP]") {
			return disk, item.Mountpoint
		}
	}
	return disk, ""
}

// fstabGuard backs up /etc/fstab before $1 changes it and puts it back when
// mount no longer reads the file. Used as a prefix and suffix around a change.
const fstabBackup = `backup="/etc/fstab.server-panel.$(date +%Y%m%d%H%M%S)"
cp -p /etc/fstab "$backup" || { echo "__FAILED__ 无法备份 /etc/fstab"; exit 0; }
ls -1t /etc/fstab.server-panel.* 2>/dev/null | tail -n +11 | while read -r old; do rm -f "$old"; done
`

const fstabVerify = `if ! mount -a -f >/tmp/server-panel-fstab.err 2>&1; then
  cp -p "$backup" /etc/fstab
  echo "__FAILED__ /etc/fstab 检查没通过，已恢复原文件：$(head -c 300 /tmp/server-panel-fstab.err)"
  exit 0
fi
echo "__FSTAB_BACKUP__ $backup"
`
