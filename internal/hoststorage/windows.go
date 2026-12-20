package hoststorage

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const windowsOverviewScript = `$ErrorActionPreference = 'SilentlyContinue'
$os = Get-CimInstance Win32_OperatingSystem | Select-Object TotalVisibleMemorySize,FreePhysicalMemory,SystemDrive
$phys = @{}
Get-PhysicalDisk | ForEach-Object { $phys[[string]$_.DeviceId] = $_ }
$disks = @(Get-Disk | Sort-Object Number | ForEach-Object {
  $p = $phys[[string]$_.Number]
  [pscustomobject]@{
    number = [int]$_.Number
    model = if ($_.FriendlyName) { [string]$_.FriendlyName } else { "Disk $($_.Number)" }
    size = [int64]$_.Size
    unallocated = [int64]$_.LargestFreeExtent
    readOnly = [bool]$_.IsReadOnly
    mediaType = if ($p -and $p.MediaType) { [string]$p.MediaType } else { '' }
    health = if ($_.HealthStatus) { [string]$_.HealthStatus } elseif ($p) { [string]$p.HealthStatus } else { '' }
    bus = if ($_.BusType) { [string]$_.BusType } else { '' }
  }
})
$parts = @(Get-Partition | Sort-Object DiskNumber,PartitionNumber | ForEach-Object {
  [pscustomobject]@{
    diskNumber = [int]$_.DiskNumber
    partNumber = [int]$_.PartitionNumber
    letter = if ($_.DriveLetter) { [string]$_.DriveLetter } else { '' }
    size = [int64]$_.Size
    type = [string]$_.Type
  }
})
$vols = @(Get-CimInstance Win32_LogicalDisk | Where-Object { $_.DriveType -in 2,3,4 } | Sort-Object DeviceID | ForEach-Object {
  [pscustomobject]@{
    id = [string]$_.DeviceID
    label = [string]$_.VolumeName
    fs = [string]$_.FileSystem
    size = [int64]$_.Size
    free = [int64]$_.FreeSpace
    driveType = [int]$_.DriveType
  }
})
$pages = @(Get-CimInstance Win32_PageFileUsage | ForEach-Object {
  [pscustomobject]@{
    name = [string]$_.Name
    allocatedMB = [int64]$_.AllocatedBaseSize
    usedMB = [int64]$_.CurrentUsage
  }
})
$payload = [pscustomobject]@{
  systemDrive = if ($os -and $os.SystemDrive) { [string]$os.SystemDrive } else { 'C:' }
  memTotalKB = if ($os) { [int64]$os.TotalVisibleMemorySize } else { 0 }
  memFreeKB = if ($os) { [int64]$os.FreePhysicalMemory } else { 0 }
  disks = $disks
  partitions = $parts
  volumes = $vols
  pagefiles = $pages
}
Write-Output '__WIN_STORAGE_JSON__'
$payload | ConvertTo-Json -Depth 5 -Compress
`

type winStoragePayload struct {
	SystemDrive string `json:"systemDrive"`
	MemTotalKB  int64  `json:"memTotalKB"`
	MemFreeKB   int64  `json:"memFreeKB"`
	Disks       []struct {
		Number      int    `json:"number"`
		Model       string `json:"model"`
		Size        int64  `json:"size"`
		Unallocated int64  `json:"unallocated"`
		ReadOnly    bool   `json:"readOnly"`
		MediaType   string `json:"mediaType"`
		Health      string `json:"health"`
		Bus         string `json:"bus"`
	} `json:"disks"`
	Partitions []struct {
		DiskNumber int    `json:"diskNumber"`
		PartNumber int    `json:"partNumber"`
		Letter     string `json:"letter"`
		Size       int64  `json:"size"`
		Type       string `json:"type"`
	} `json:"partitions"`
	Volumes []struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		FS        string `json:"fs"`
		Size      int64  `json:"size"`
		Free      int64  `json:"free"`
		DriveType int    `json:"driveType"`
	} `json:"volumes"`
	Pagefiles []struct {
		Name        string `json:"name"`
		AllocatedMB int64  `json:"allocatedMB"`
		UsedMB      int64  `json:"usedMB"`
	} `json:"pagefiles"`
}

func (s *Service) isWindows(user hosts.User, hostID string) (bool, error) {
	if s == nil || s.OS == nil {
		return false, nil
	}
	osName, err := s.OS(user, hostID)
	if err != nil {
		return false, err
	}
	return strings.Contains(strings.ToLower(osName), "windows"), nil
}

func (s *Service) windowsOverview(ctx context.Context, user hosts.User, hostID string) (Overview, error) {
	if s == nil || s.Run == nil {
		return Overview{}, fmt.Errorf("host execution is unavailable")
	}
	output, code, err := s.Run(ctx, user, hostID, windowsOverviewScript, readTimeout)
	if err != nil {
		return Overview{}, err
	}
	if code != 0 && !strings.Contains(output, "__WIN_STORAGE_JSON__") {
		return Overview{}, fmt.Errorf("exit %d: %s", code, clip(output, 600))
	}
	return parseWindowsOverview(output)
}

func parseWindowsOverview(output string) (Overview, error) {
	_, rest, found := strings.Cut(output, "__WIN_STORAGE_JSON__")
	if !found {
		return Overview{}, fmt.Errorf("unexpected windows storage output")
	}
	raw := strings.TrimSpace(rest)
	start := strings.IndexByte(raw, '{')
	end := strings.LastIndexByte(raw, '}')
	if start < 0 || end <= start {
		return Overview{}, fmt.Errorf("windows storage json missing")
	}
	var data winStoragePayload
	if err := json.Unmarshal([]byte(raw[start:end+1]), &data); err != nil {
		return Overview{}, fmt.Errorf("parse windows storage: %w", err)
	}
	sysDrive := strings.ToUpper(strings.TrimSpace(data.SystemDrive))
	if sysDrive == "" {
		sysDrive = "C:"
	}
	overview := Overview{
		Devices:     []Device{},
		Filesystems: []Filesystem{},
		Fstab:       []FstabEntry{},
		Swap: Swap{
			Entries:      []SwapEntry{},
			MemTotal:     data.MemTotalKB * 1024,
			MemAvailable: data.MemFreeKB * 1024,
		},
		Tools: map[string]bool{"windows": true},
	}
	volByLetter := map[string]struct {
		Label string
		FS    string
	}{}
	for _, v := range data.Volumes {
		id := strings.ToUpper(strings.TrimSpace(v.ID))
		if id == "" {
			continue
		}
		letter := strings.TrimSuffix(id, ":")
		volByLetter[letter] = struct {
			Label string
			FS    string
		}{Label: strings.TrimSpace(v.Label), FS: strings.TrimSpace(v.FS)}
		used := v.Size - v.Free
		if used < 0 {
			used = 0
		}
		driveKind := "Local Disk"
		switch v.DriveType {
		case 2:
			driveKind = "Removable"
		case 4:
			driveKind = "Network Drive"
		}
		source := driveKind
		if strings.TrimSpace(v.Label) != "" {
			source = strings.TrimSpace(v.Label) + " (" + driveKind + ")"
		}
		overview.Filesystems = append(overview.Filesystems, Filesystem{
			Source:     source,
			Type:       strings.TrimSpace(v.FS),
			Size:       v.Size,
			Used:       used,
			Available:  v.Free,
			Mountpoint: id + `\`,
			Protected:  id == sysDrive,
			InFstab:    v.DriveType == 3,
		})
	}
	for _, d := range data.Disks {
		kname := "disk" + strconv.Itoa(d.Number)
		model := strings.TrimSpace(d.Model)
		meta := []string{}
		if d.Bus != "" {
			meta = append(meta, d.Bus)
		}
		if d.MediaType != "" && !strings.EqualFold(d.MediaType, "Unspecified") {
			meta = append(meta, d.MediaType)
		}
		if len(meta) > 0 {
			model = strings.TrimSpace(model + " (" + strings.Join(meta, " · ") + ")")
		}
		overview.Devices = append(overview.Devices, Device{
			Name:        fmt.Sprintf("Disk %d", d.Number),
			KName:       kname,
			Path:        fmt.Sprintf("Disk %d", d.Number),
			Type:        "disk",
			Size:        d.Size,
			Model:       model,
			Label:       strings.TrimSpace(d.Health),
			Rotational:  strings.EqualFold(strings.TrimSpace(d.MediaType), "HDD"),
			ReadOnly:    d.ReadOnly,
			Unallocated: d.Unallocated,
		})
	}
	for _, p := range data.Partitions {
		parent := "disk" + strconv.Itoa(p.DiskNumber)
		kname := fmt.Sprintf("disk%dp%d", p.DiskNumber, p.PartNumber)
		letter := strings.ToUpper(strings.TrimSpace(p.Letter))
		mount := ""
		fs := ""
		label := strings.TrimSpace(p.Type)
		if letter != "" && letter != "\x00" {
			mount = letter + `:\`
			if v, ok := volByLetter[letter]; ok {
				fs = v.FS
				if v.Label != "" {
					label = v.Label
				}
			}
		}
		overview.Devices = append(overview.Devices, Device{
			Name:       fmt.Sprintf("Partition %d", p.PartNumber),
			KName:      kname,
			Path:       fmt.Sprintf("Disk %d · Partition %d", p.DiskNumber, p.PartNumber),
			Parent:     parent,
			Type:       "part",
			Size:       p.Size,
			FSType:     fs,
			Mountpoint: mount,
			Label:      label,
		})
	}
	for _, pf := range data.Pagefiles {
		size := pf.AllocatedMB * 1024 * 1024
		used := pf.UsedMB * 1024 * 1024
		overview.Swap.Total += size
		overview.Swap.Used += used
		overview.Swap.Entries = append(overview.Swap.Entries, SwapEntry{
			Path:    pf.Name,
			Kind:    "file",
			Size:    size,
			Used:    used,
			InFstab: true,
		})
	}
	return overview, nil
}
