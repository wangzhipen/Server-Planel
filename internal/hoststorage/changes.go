package hoststorage

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Result is what a change did, with the host's output for the record.
type Result struct {
	Message string `json:"message"`
	// Before and After are a grown filesystem's sizes in bytes.
	Before      int64  `json:"before,omitempty"`
	After       int64  `json:"after,omitempty"`
	Output      string `json:"output,omitempty"`
	FstabBackup string `json:"fstabBackup,omitempty"`
	// Backup is a configuration file saved before it was changed.
	Backup string `json:"backup,omitempty"`
}

func result(message, output string) Result {
	backup, _ := marker(output, "__FSTAB_BACKUP__")
	return Result{Message: message, Output: clip(output, 4000), FstabBackup: backup}
}

// ---- mount ----

type MountRequest struct {
	Device     string `json:"device"`
	Mountpoint string `json:"mountpoint"`
	Options    string `json:"options,omitempty"`
	// Persist adds the mount to /etc/fstab by UUID so it comes back at boot.
	Persist bool `json:"persist"`
}

// Mount mounts a formatted, unmounted device on an empty directory.
func (s *Service) Mount(ctx context.Context, user hosts.User, hostID string, request MountRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	mountpoint, err := cleanPath(request.Mountpoint)
	if err != nil {
		return Result{}, err
	}
	if protectedMount(mountpoint) {
		return Result{}, invalid("%s 是系统目录", mountpoint)
	}
	options := strings.TrimSpace(request.Options)
	if options == "" {
		options = "defaults,nofail"
	}
	if !optionsPattern.MatchString(options) {
		return Result{}, invalid("挂载选项只能用小写字母、数字和 , = . _ - :")
	}
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	device, err := findDevice(overview, request.Device)
	if err != nil {
		return Result{}, err
	}
	switch {
	case device.Mountpoint != "":
		return Result{}, invalid("%s 已挂载在 %s", device.Path, device.Mountpoint)
	case device.FSType == "" || device.FSType == "swap" || device.FSType == "LVM2_member" || strings.HasPrefix(device.FSType, "linux_raid") || device.FSType == "crypto_LUKS":
		return Result{}, invalid("%s 上没有文件系统，请先格式化", device.Path)
	case device.Type == "disk" && len(subtree(overview.Devices, device)) > 1:
		return Result{}, invalid("%s 上有分区，请挂载其中的分区", device.Path)
	}
	for _, filesystem := range overview.Filesystems {
		if filesystem.Mountpoint == mountpoint {
			return Result{}, invalid("%s 上已经挂载了别的设备", mountpoint)
		}
	}
	for _, entry := range overview.Fstab {
		if entry.Mountpoint == mountpoint && request.Persist {
			return Result{}, invalid("/etc/fstab 里已经有 %s 的条目", mountpoint)
		}
	}
	if request.Persist && device.UUID == "" {
		return Result{}, invalid("%s 没有 UUID，无法写入 /etc/fstab", device.Path)
	}
	pass := "2"
	if device.FSType == "xfs" || device.FSType == "btrfs" {
		pass = "0"
	}
	var script strings.Builder
	fmt.Fprintf(&script, "dev=%s\nmp=%s\nfs=%s\nopts=%s\n", quote(device.Path), quote(mountpoint), quote(device.FSType), quote(options))
	script.WriteString(`if [ -e "$mp" ] && [ ! -d "$mp" ]; then echo "__FAILED__ $mp 已存在且不是目录"; exit 0; fi
mkdir -p "$mp" || { echo "__FAILED__ 无法创建 $mp"; exit 0; }
if [ -n "$(ls -A "$mp" 2>/dev/null | grep -v '^lost+found$')" ]; then echo "__FAILED__ $mp 不是空目录，挂载后里面的文件会被遮住"; exit 0; fi
`)
	if request.Persist {
		script.WriteString(fstabBackup)
		fmt.Fprintf(&script, "printf '%%s\\n' %s >> /etc/fstab\n", quote(fmt.Sprintf("UUID=%s %s %s %s 0 %s", device.UUID, strings.ReplaceAll(mountpoint, " ", `\040`), device.FSType, options, pass)))
		script.WriteString(fstabVerify)
		// Mounting by the new line proves the line itself works.
		script.WriteString(`if ! mount_err=$(mount "$mp" 2>&1); then
  cp -p "$backup" /etc/fstab
  echo "__FAILED__ 挂载失败，已恢复 /etc/fstab：$(printf '%s' "$mount_err" | head -c 300)"
  exit 0
fi
`)
	} else {
		script.WriteString(`if ! mount_err=$(mount -t "$fs" -o "$opts" "$dev" "$mp" 2>&1); then
  echo "__FAILED__ 挂载失败：$(printf '%s' "$mount_err" | head -c 300)"
  exit 0
fi
`)
	}
	script.WriteString(`df -P -B1 "$mp" | tail -n 1
echo "__DONE__"
`)
	output, err := s.run(ctx, user, hostID, script.String(), changeTimeout)
	if err != nil {
		return Result{}, err
	}
	message := fmt.Sprintf("%s mounted at %s", device.Path, mountpoint)
	if request.Persist {
		message += " and added to /etc/fstab"
	}
	return result(message, output), nil
}

// ---- unmount ----

type UnmountRequest struct {
	Mountpoint string `json:"mountpoint"`
	// RemoveFstab also deletes the /etc/fstab entry for the mount point.
	RemoveFstab bool `json:"removeFstab"`
}

func (s *Service) Unmount(ctx context.Context, user hosts.User, hostID string, request UnmountRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	mountpoint, err := cleanPath(request.Mountpoint)
	if err != nil {
		return Result{}, err
	}
	if protectedMount(mountpoint) {
		return Result{}, invalid("%s 是系统挂载点，不能卸载", mountpoint)
	}
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	mounted, listed := false, false
	for _, filesystem := range overview.Filesystems {
		mounted = mounted || filesystem.Mountpoint == mountpoint
	}
	for _, entry := range overview.Fstab {
		listed = listed || entry.Mountpoint == mountpoint
	}
	if !mounted && !(request.RemoveFstab && listed) {
		return Result{}, invalid("%s 上没有挂载任何设备", mountpoint)
	}
	var script strings.Builder
	fmt.Fprintf(&script, "mp=%s\n", quote(mountpoint))
	if mounted {
		script.WriteString(`if ! umount "$mp" >/dev/null 2>&1; then
  users=$(fuser -vm "$mp" 2>&1 | awk 'NR>1 {print $NF}' | sort -u | head -n 8 | tr '\n' ' ')
  echo "__FAILED__ $mp 正在被使用，无法卸载。占用的程序：${users:--}"
  exit 0
fi
`)
	}
	if request.RemoveFstab && listed {
		script.WriteString(fstabBackup)
		// Field 2 is the mount point, with spaces written as \040.
		fmt.Fprintf(&script, "awk -v mp=%s '/^[[:space:]]*#/ || NF < 2 || $2 != mp' \"$backup\" > /etc/fstab.server-panel.new && cat /etc/fstab.server-panel.new > /etc/fstab && rm -f /etc/fstab.server-panel.new\n", quote(strings.ReplaceAll(mountpoint, " ", `\\040`)))
		script.WriteString(fstabVerify)
	}
	script.WriteString("echo \"__DONE__\"\n")
	output, err := s.run(ctx, user, hostID, script.String(), changeTimeout)
	if err != nil {
		return Result{}, err
	}
	message := fmt.Sprintf("%s unmounted", mountpoint)
	if !mounted {
		message = fmt.Sprintf("/etc/fstab entry for %s removed", mountpoint)
	} else if request.RemoveFstab && listed {
		message += " and removed from /etc/fstab"
	}
	return result(message, output), nil
}

// ---- format ----

type FormatRequest struct {
	Device string `json:"device"`
	FSType string `json:"fstype"` // ext4 or xfs
	Label  string `json:"label,omitempty"`
	// Confirm must repeat the device name ("vdb" or "/dev/vdb").
	Confirm string `json:"confirm"`
	// Mountpoint, when set, mounts the new filesystem (Persist adds it to fstab).
	Mountpoint string `json:"mountpoint,omitempty"`
	Persist    bool   `json:"persist,omitempty"`
}

func (s *Service) Format(ctx context.Context, user hosts.User, hostID string, request FormatRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	fstype := strings.ToLower(strings.TrimSpace(request.FSType))
	if fstype != "ext4" && fstype != "xfs" {
		return Result{}, invalid("文件系统只能是 ext4 或 xfs")
	}
	if !labelPattern.MatchString(request.Label) {
		return Result{}, invalid("卷标最多 12 个字母、数字、_ 或 -")
	}
	if request.Mountpoint != "" {
		mountpoint, err := cleanPath(request.Mountpoint)
		if err != nil {
			return Result{}, err
		}
		if protectedMount(mountpoint) {
			return Result{}, invalid("%s 是系统目录", mountpoint)
		}
		request.Mountpoint = mountpoint
	}
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	device, err := findDevice(overview, request.Device)
	if err != nil {
		return Result{}, err
	}
	confirm := strings.TrimSpace(request.Confirm)
	if confirm != device.Name && confirm != device.Path {
		return Result{}, invalid("请输入设备名 %s 确认格式化", device.Name)
	}
	if device.ReadOnly || device.Type == "rom" || device.Type == "loop" {
		return Result{}, invalid("%s 不能格式化", device.Path)
	}
	if device.Type == "disk" && len(subtree(overview.Devices, device)) > 1 {
		return Result{}, invalid("%s 上有分区，请格式化其中一个分区，或先删除分区", device.Path)
	}
	if reason := inUse(overview, device); reason != "" {
		return Result{}, invalid("%s", reason)
	}
	tool := "mkfs." + fstype
	if !overview.Tools[tool] {
		pkg := "e2fsprogs"
		if fstype == "xfs" {
			pkg = "xfsprogs"
		}
		return Result{}, unsupported("主机没有安装 %s（软件包 %s）", tool, pkg)
	}
	var script strings.Builder
	fmt.Fprintf(&script, "dev=%s\nlabel=%s\n", quote(device.Path), quote(request.Label))
	// The state is checked again on the host: nothing may have mounted it since.
	script.WriteString(`if grep -q "^$dev " /proc/mounts || [ -n "$(lsblk -n -o MOUNTPOINT "$dev" 2>/dev/null | tr -d " 
")" ]; then echo "__FAILED__ $dev 或它上面的分区正在挂载中"; exit 0; fi
if [ "$(lsblk -n -o NAME "$dev" 2>/dev/null | wc -l)" -ne 1 ]; then echo "__FAILED__ $dev 上有分区或卷"; exit 0; fi
`)
	if overview.Tools["wipefs"] {
		script.WriteString("wipefs -a \"$dev\" >/dev/null 2>&1\n")
	}
	if fstype == "xfs" {
		script.WriteString(`set -- -f
[ -n "$label" ] && set -- "$@" -L "$label"
if ! mkfs_out=$(mkfs.xfs "$@" "$dev" 2>&1); then echo "__FAILED__ mkfs.xfs 失败：$(printf '%s' "$mkfs_out" | tail -c 300)"; exit 0; fi
`)
	} else {
		script.WriteString(`set -- -F -q
[ -n "$label" ] && set -- "$@" -L "$label"
if ! mkfs_out=$(mkfs.ext4 "$@" "$dev" 2>&1); then echo "__FAILED__ mkfs.ext4 失败：$(printf '%s' "$mkfs_out" | tail -c 300)"; exit 0; fi
`)
	}
	script.WriteString("command -v udevadm >/dev/null 2>&1 && udevadm settle >/dev/null 2>&1\necho \"__DONE__\"\n")
	output, err := s.run(ctx, user, hostID, script.String(), longTimeout)
	if err != nil {
		return Result{}, err
	}
	formatted := result(fmt.Sprintf("%s formatted as %s", device.Path, fstype), output)
	if request.Mountpoint == "" {
		return formatted, nil
	}
	mounted, err := s.Mount(ctx, user, hostID, MountRequest{Device: device.Path, Mountpoint: request.Mountpoint, Persist: request.Persist})
	if err != nil {
		return formatted, fmt.Errorf("已格式化，但挂载失败：%w", err)
	}
	mounted.Message = formatted.Message + "; " + mounted.Message
	mounted.Output = formatted.Output + "\n" + mounted.Output
	return mounted, nil
}

// ---- grow ----

type GrowRequest struct {
	Mountpoint string `json:"mountpoint"`
}

// Grow makes a mounted filesystem use all the space its device now has:
// after a cloud disk was enlarged it rescans the disk, grows the last
// partition (growpart), the LVM physical and logical volume, then the
// filesystem (resize2fs or xfs_growfs). Each step that has nothing to do
// is skipped.
func (s *Service) Grow(ctx context.Context, user hosts.User, hostID string, request GrowRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	mountpoint, err := cleanPath(request.Mountpoint)
	if err != nil {
		return Result{}, err
	}
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	var filesystem *Filesystem
	for index := range overview.Filesystems {
		if overview.Filesystems[index].Mountpoint == mountpoint {
			filesystem = &overview.Filesystems[index]
		}
	}
	if filesystem == nil {
		return Result{}, invalid("%s 上没有挂载任何设备", mountpoint)
	}
	if !growableTypes[filesystem.Type] {
		return Result{}, unsupported("不支持扩容 %s 文件系统", filesystem.Type)
	}
	device, ok := deviceForSource(overview.Devices, filesystem.Source)
	if !ok {
		return Result{}, invalid("找不到 %s 所在的设备", mountpoint)
	}
	plan, err := growPlan(overview, device)
	if err != nil {
		return Result{}, err
	}
	var script strings.Builder
	fmt.Fprintf(&script, "mp=%s\nsrc=%s\n", quote(mountpoint), quote(device.Path))
	script.WriteString("before=$(df -P -B1 \"$mp\" | awk 'NR==2 {print $2}')\n")
	for _, step := range plan {
		script.WriteString(step)
	}
	switch filesystem.Type {
	case "xfs":
		script.WriteString(`xfs_growfs "$mp" >/tmp/server-panel-grow.out 2>&1 || { echo "__FAILED__ xfs_growfs 失败：$(tail -c 300 /tmp/server-panel-grow.out)"; exit 0; }
`)
	default:
		script.WriteString(`resize2fs "$src" >/tmp/server-panel-grow.out 2>&1 || { echo "__FAILED__ resize2fs 失败：$(tail -c 300 /tmp/server-panel-grow.out)"; exit 0; }
`)
	}
	script.WriteString(`after=$(df -P -B1 "$mp" | awk 'NR==2 {print $2}')
echo "__SIZES__ $before $after"
`)
	tools := map[string]bool{}
	for _, step := range plan {
		for _, tool := range []string{"growpart", "pvresize", "lvextend"} {
			if strings.Contains(step, tool+" ") {
				tools[tool] = true
			}
		}
	}
	if filesystem.Type == "xfs" {
		tools["xfs_growfs"] = true
	} else {
		tools["resize2fs"] = true
	}
	for tool := range tools {
		if !overview.Tools[tool] {
			pkg := map[string]string{"growpart": "cloud-utils-growpart（RHEL 系）或 cloud-guest-utils（Debian 系）", "pvresize": "lvm2", "lvextend": "lvm2", "xfs_growfs": "xfsprogs", "resize2fs": "e2fsprogs"}[tool]
			return Result{}, unsupported("主机没有安装 %s（软件包 %s）", tool, pkg)
		}
	}
	output, err := s.run(ctx, user, hostID, script.String(), longTimeout)
	if err != nil {
		return Result{}, err
	}
	grown := result(fmt.Sprintf("%s grown", mountpoint), output)
	if sizes, ok := marker(output, "__SIZES__"); ok {
		if fields := strings.Fields(sizes); len(fields) == 2 {
			grown.Before, _ = strconv.ParseInt(fields[0], 10, 64)
			grown.After, _ = strconv.ParseInt(fields[1], 10, 64)
			if grown.After <= grown.Before {
				grown.Message = fmt.Sprintf("%s already uses all the space it has (%s)", mountpoint, bytesText(grown.After))
			} else {
				grown.Message = fmt.Sprintf("%s grown from %s to %s", mountpoint, bytesText(grown.Before), bytesText(grown.After))
			}
		}
	}
	return grown, nil
}

// growPlan lists the script steps before the filesystem grows.
func growPlan(overview Overview, device Device) ([]string, error) {
	var steps []string
	growPartition := func(part Device) error {
		disk, ok := findKName(overview.Devices, part.Parent)
		if !ok {
			return invalid("找不到 %s 所在的磁盘", part.Path)
		}
		if !isLastPartition(overview.Devices, part) {
			return nil // Only the last partition can take the free space after it.
		}
		number := partitionIndex(part.KName)
		if number == 0 {
			return invalid("读不出 %s 的分区号", part.Path)
		}
		steps = append(steps, rescan(disk.KName), fmt.Sprintf(`out=$(growpart %s %d 2>&1); code=$?
if [ "$code" -ne 0 ] && ! printf '%%s' "$out" | grep -q NOCHANGE; then echo "__FAILED__ growpart 失败：$(printf '%%s' "$out" | tail -c 300)"; exit 0; fi
command -v partprobe >/dev/null 2>&1 && partprobe %s >/dev/null 2>&1
`, quote("/dev/"+disk.KName), number, quote("/dev/"+disk.KName)))
		return nil
	}
	switch device.Type {
	case "disk":
		steps = append(steps, rescan(device.KName))
	case "part":
		if err := growPartition(device); err != nil {
			return nil, err
		}
	case "lvm":
		pv, ok := findKName(overview.Devices, device.Parent)
		if !ok {
			return nil, invalid("找不到 %s 的物理卷", device.Path)
		}
		switch pv.Type {
		case "part":
			if err := growPartition(pv); err != nil {
				return nil, err
			}
		case "disk":
			steps = append(steps, rescan(pv.KName))
		}
		steps = append(steps, fmt.Sprintf(`pvresize %s >/tmp/server-panel-pv.out 2>&1 || { echo "__FAILED__ pvresize 失败：$(tail -c 300 /tmp/server-panel-pv.out)"; exit 0; }
out=$(lvextend -l +100%%FREE %s 2>&1); code=$?
if [ "$code" -ne 0 ] && ! printf '%%s' "$out" | grep -qiE 'matches existing size|not larger than existing|insufficient free space: 0 extents'; then echo "__FAILED__ lvextend 失败：$(printf '%%s' "$out" | tail -c 300)"; exit 0; fi
`, quote("/dev/"+pv.KName), quote(device.Path)))
	default:
		return nil, unsupported("不支持在 %s 类型的设备上扩容", device.Type)
	}
	return steps, nil
}

// rescan asks the kernel to read a disk's size again (cloud disks grown
// while the host runs). Not every driver offers it; failing is fine.
func rescan(disk string) string {
	return fmt.Sprintf("[ -w %s ] && echo 1 > %s 2>/dev/null\n", quote("/sys/class/block/"+disk+"/device/rescan"), quote("/sys/class/block/"+disk+"/device/rescan"))
}

func bytesText(value int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	size := float64(value)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	return strconv.FormatFloat(size, 'f', 1, 64) + " " + units[unit]
}

// ---- swap ----

type SwapRequest struct {
	Path   string `json:"path,omitempty"`
	SizeMB int    `json:"sizeMB,omitempty"`
	// DeleteFile removes the swap file when swap is turned off (remove).
	DeleteFile bool `json:"deleteFile,omitempty"`
}

const (
	minSwapMB = 64
	maxSwapMB = 64 * 1024
)

// makeSwapFile writes a swap file of $size MiB at $path and turns it on.
// fallocate is fast, but some filesystems (XFS on old kernels) refuse to
// swap on such a file; then the file is written out with dd.
const makeSwapFile = `make_swap() {
  rm -f "$path"
  if command -v fallocate >/dev/null 2>&1 && fallocate -l "${size}M" "$path" 2>/dev/null; then :; else
    dd if=/dev/zero of="$path" bs=1M count="$size" status=none 2>/dev/null || dd if=/dev/zero of="$path" bs=1M count="$size" 2>/dev/null || return 1
  fi
  chmod 600 "$path" && mkswap "$path" >/dev/null 2>&1 || return 1
  if ! swapon "$path" 2>/dev/null; then
    rm -f "$path"
    dd if=/dev/zero of="$path" bs=1M count="$size" 2>/dev/null || return 1
    chmod 600 "$path" && mkswap "$path" >/dev/null 2>&1 && swapon "$path" || return 1
  fi
}
`

func (s *Service) swapFile(path string) (string, error) {
	if path == "" {
		path = "/swapfile"
	}
	path, err := cleanPath(path)
	if err != nil {
		return "", err
	}
	if protectedMount(path) || path == "/" || strings.Count(path, "/") < 1 {
		return "", invalid("%s 是系统路径", path)
	}
	return path, nil
}

// CreateSwap creates a swap file, turns it on and adds it to /etc/fstab.
func (s *Service) CreateSwap(ctx context.Context, user hosts.User, hostID string, request SwapRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	path, err := s.swapFile(request.Path)
	if err != nil {
		return Result{}, err
	}
	if request.SizeMB < minSwapMB || request.SizeMB > maxSwapMB {
		return Result{}, invalid("Swap 大小为 %d 到 %d MiB", minSwapMB, maxSwapMB)
	}
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	for _, entry := range overview.Swap.Entries {
		if entry.Path == path {
			return Result{}, invalid("%s 已经是 Swap，请改为调整大小", path)
		}
	}
	var script strings.Builder
	fmt.Fprintf(&script, "path=%s\nsize=%d\n", quote(path), request.SizeMB)
	script.WriteString(`if [ -e "$path" ]; then echo "__FAILED__ $path 已存在"; exit 0; fi
dir=$(dirname "$path")
[ -d "$dir" ] || { echo "__FAILED__ 目录 $dir 不存在"; exit 0; }
avail=$(df -P -k "$dir" | awk 'NR==2 {print $4}')
need=$(( size * 1024 + 1048576 ))
if [ "$avail" -lt "$need" ]; then echo "__FAILED__ $dir 只剩 $((avail / 1024)) MiB，$size MiB 的 Swap 文件需要 $((need / 1024)) MiB（含 1 GiB 余量）"; exit 0; fi
`)
	script.WriteString(makeSwapFile)
	script.WriteString(`make_swap || { rm -f "$path"; echo "__FAILED__ 无法创建 Swap 文件"; exit 0; }
`)
	script.WriteString(fstabBackup)
	script.WriteString(`awk -v p="$path" '$1 == p {found=1} END {exit !found}' /etc/fstab || printf '%s none swap sw 0 0\n' "$path" >> /etc/fstab
`)
	script.WriteString(fstabVerify)
	script.WriteString("echo \"__DONE__\"\n")
	output, err := s.run(ctx, user, hostID, script.String(), longTimeout)
	if err != nil {
		return Result{}, err
	}
	return result(fmt.Sprintf("%d MiB swap file %s created and turned on", request.SizeMB, path), output), nil
}

// memoryCheck refuses to turn swap off when the memory left could not take
// in what is swapped out now (256 MiB to spare).
const memoryCheck = `used=$(awk -v p="$path" '$1 == p {print $4}' /proc/swaps)
availkb=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
if [ -n "$used" ] && [ -n "$availkb" ] && [ $(( used + 262144 )) -gt "$availkb" ]; then
  echo "__FAILED__ Swap 里有 $((used / 1024)) MiB 数据，可用内存只有 $((availkb / 1024)) MiB，现在关闭 Swap 可能让主机内存耗尽"
  exit 0
fi
`

// ResizeSwap recreates a swap file with a new size.
func (s *Service) ResizeSwap(ctx context.Context, user hosts.User, hostID string, request SwapRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	path, err := s.swapFile(request.Path)
	if err != nil {
		return Result{}, err
	}
	if request.SizeMB < minSwapMB || request.SizeMB > maxSwapMB {
		return Result{}, invalid("Swap 大小为 %d 到 %d MiB", minSwapMB, maxSwapMB)
	}
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	var current *SwapEntry
	for index := range overview.Swap.Entries {
		if overview.Swap.Entries[index].Path == path {
			current = &overview.Swap.Entries[index]
		}
	}
	if current == nil {
		return Result{}, invalid("%s 不是正在使用的 Swap", path)
	}
	if current.Kind != "file" {
		return Result{}, invalid("%s 是 Swap 分区，只能调整 Swap 文件的大小", path)
	}
	var script strings.Builder
	fmt.Fprintf(&script, "path=%s\nsize=%d\n", quote(path), request.SizeMB)
	script.WriteString(memoryCheck)
	script.WriteString(`dir=$(dirname "$path")
oldkb=$(awk -v p="$path" '$1 == p {print $3}' /proc/swaps)
avail=$(df -P -k "$dir" | awk 'NR==2 {print $4}')
need=$(( size * 1024 - oldkb + 1048576 ))
if [ "$need" -gt 0 ] && [ "$avail" -lt "$need" ]; then echo "__FAILED__ $dir 只剩 $((avail / 1024)) MiB，不够 $size MiB 的 Swap"; exit 0; fi
swapoff "$path" || { echo "__FAILED__ swapoff 失败"; exit 0; }
`)
	script.WriteString(makeSwapFile)
	script.WriteString(`make_swap || { echo "__FAILED__ 无法按新大小重建 Swap 文件，$path 现在是关闭的"; exit 0; }
echo "__DONE__"
`)
	output, err := s.run(ctx, user, hostID, script.String(), longTimeout)
	if err != nil {
		return Result{}, err
	}
	return result(fmt.Sprintf("swap file %s is now %d MiB", path, request.SizeMB), output), nil
}

// RemoveSwap turns swap off, removes its /etc/fstab entry and, for a swap
// file when asked, the file.
func (s *Service) RemoveSwap(ctx context.Context, user hosts.User, hostID string, request SwapRequest) (Result, error) {
	if err := s.linux(user, hostID); err != nil {
		return Result{}, err
	}
	path := strings.TrimSpace(request.Path)
	overview, err := s.Overview(ctx, user, hostID)
	if err != nil {
		return Result{}, err
	}
	var current *SwapEntry
	for index := range overview.Swap.Entries {
		if overview.Swap.Entries[index].Path == path {
			current = &overview.Swap.Entries[index]
		}
	}
	listed := false
	for _, entry := range overview.Fstab {
		listed = listed || entry.Type == "swap" && entry.Spec == path
	}
	if current == nil && !listed {
		return Result{}, invalid("%s 不是这台主机上的 Swap", path)
	}
	if _, err := cleanPath(path); err != nil {
		return Result{}, err
	}
	var script strings.Builder
	fmt.Fprintf(&script, "path=%s\n", quote(path))
	if current != nil {
		script.WriteString(memoryCheck)
		script.WriteString("swapoff \"$path\" || { echo \"__FAILED__ swapoff 失败\"; exit 0; }\n")
	}
	if listed {
		script.WriteString(fstabBackup)
		script.WriteString(`awk -v p="$path" '/^[[:space:]]*#/ || !($1 == p && $3 == "swap")' "$backup" > /etc/fstab.server-panel.new && cat /etc/fstab.server-panel.new > /etc/fstab && rm -f /etc/fstab.server-panel.new
`)
		script.WriteString(fstabVerify)
	}
	if request.DeleteFile && (current == nil || current.Kind == "file") {
		script.WriteString("[ -f \"$path\" ] && rm -f \"$path\"\n")
	}
	script.WriteString("echo \"__DONE__\"\n")
	output, err := s.run(ctx, user, hostID, script.String(), changeTimeout)
	if err != nil {
		return Result{}, err
	}
	message := fmt.Sprintf("swap %s turned off", path)
	if request.DeleteFile {
		message += " and deleted"
	}
	return result(message, output), nil
}

// SetSwappiness sets vm.swappiness now and at boot.
func (s *Service) SetSwappiness(ctx context.Context, user hosts.User, hostID string, value int) (Result, error) {
	if value < 0 || value > 100 {
		return Result{}, invalid("swappiness 范围是 0 到 100")
	}
	script := fmt.Sprintf(`v=%d
sysctl -w vm.swappiness="$v" >/dev/null 2>&1 || echo "$v" > /proc/sys/vm/swappiness || { echo "__FAILED__ 无法设置 vm.swappiness"; exit 0; }
mkdir -p /etc/sysctl.d && printf '# Set by Server Panel\nvm.swappiness = %%s\n' "$v" > /etc/sysctl.d/99-server-panel-swap.conf
echo "__DONE__"
`, value)
	output, err := s.run(ctx, user, hostID, script, changeTimeout)
	if err != nil {
		return Result{}, err
	}
	return result(fmt.Sprintf("vm.swappiness is %d", value), output), nil
}
