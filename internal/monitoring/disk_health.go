package monitoring

// DiskHealth is one physical disk's SMART report. Linux Agents send it when
// smartmontools is installed and the disk answers SMART; virtual cloud disks
// usually do not, and then nothing is reported.
type DiskHealth struct {
	Device string `json:"device"`
	Model  string `json:"model,omitempty"`
	Serial string `json:"serial,omitempty"`
	// Protocol is "ATA", "NVMe" or "SCSI", as smartctl names it.
	Protocol string `json:"protocol,omitempty"`
	// Passed is the drive's own overall verdict (smartctl -H).
	Passed       bool    `json:"passed"`
	Temperature  float64 `json:"temperature,omitempty"`
	PowerOnHours int64   `json:"powerOnHours,omitempty"`
	// ATA counters: sectors remapped, waiting to be remapped, and unreadable.
	Reallocated   int64 `json:"reallocated,omitempty"`
	Pending       int64 `json:"pending,omitempty"`
	Uncorrectable int64 `json:"uncorrectable,omitempty"`
	// NVMe: media errors, the critical-warning bit field and wear in percent.
	MediaErrors     int64 `json:"mediaErrors,omitempty"`
	CriticalWarning int64 `json:"criticalWarning,omitempty"`
	PercentUsed     int64 `json:"percentUsed,omitempty"`
}

// Problems lists what is wrong with the disk, in Chinese, empty when nothing
// is. These are the signs that usually come before a disk fails.
func (d DiskHealth) Problems() []string {
	problems := []string{}
	if !d.Passed {
		problems = append(problems, "磁盘自检未通过")
	}
	if d.Reallocated > 0 {
		problems = append(problems, "有已重映射的坏扇区")
	}
	if d.Pending > 0 {
		problems = append(problems, "有待重映射的扇区")
	}
	if d.Uncorrectable > 0 {
		problems = append(problems, "有无法读取的扇区")
	}
	if d.MediaErrors > 0 {
		problems = append(problems, "NVMe 有介质错误")
	}
	if d.CriticalWarning != 0 {
		problems = append(problems, "NVMe 报告严重警告")
	}
	if d.PercentUsed >= 100 {
		problems = append(problems, "SSD 寿命已用尽")
	}
	return problems
}

// DiskHealthProblems counts the disks with at least one problem.
func DiskHealthProblems(disks []DiskHealth) int {
	count := 0
	for _, disk := range disks {
		if len(disk.Problems()) > 0 {
			count++
		}
	}
	return count
}
