package security

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"strings"
	"time"
)

// Component describes an open-source engine the Security Center drives.
// The panel is the management surface; these never get their own UI.
type Component struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	License   string `json:"license"`
	Site      string `json:"site"`
	Purpose   string `json:"purpose"`
	DataScope string `json:"dataScope"`
	Impact    string `json:"impact"`
	Resident  bool   `json:"resident"` // runs as a service rather than on demand
}

var Components = []Component{
	{ID: "lynis", Name: "Lynis", License: "GPL-3.0", Site: "https://cisofy.com/lynis/", Purpose: "安全基线审计", DataScope: "读取系统配置、软件包与服务信息；报告保存在主机 /var/lib/server-panel/security 并回传面板。", Impact: "按需运行，单次约 1–3 分钟，低优先级。", Resident: false},
	{ID: "clamav", Name: "ClamAV", License: "GPL-2.0", Site: "https://www.clamav.net/", Purpose: "恶意文件扫描", DataScope: "读取扫描范围内的文件内容；只回传命中文件的路径、病毒名、哈希。病毒库从 database.clamav.net 更新。", Impact: "按需运行，扫描时占用 CPU 与磁盘 IO（已降为最低优先级）；病毒库约 300 MB。", Resident: false},
	{ID: "rkhunter", Name: "Rootkit Hunter", License: "GPL-2.0-or-later", Site: "https://rkhunter.sourceforge.net/", Purpose: "Rootkit 与后门检测", DataScope: "读取系统命令、内核模块与启动文件的属性；只回传告警文字。", Impact: "按需运行，单次约 1–3 分钟，低优先级。", Resident: false},
	{ID: "fail2ban", Name: "fail2ban", License: "GPL-2.0-or-later", Site: "https://github.com/fail2ban/fail2ban", Purpose: "SSH 防暴力破解", DataScope: "读取 SSH 认证日志；封禁通过主机防火墙（firewalld / nftables / iptables）生效。", Impact: "常驻服务，内存约 20–50 MB；配置文件 /etc/fail2ban/jail.d/server-panel.local。", Resident: true},
}

// PrecheckResult is what the panel learns before installing anything.
type PrecheckResult struct {
	OS             string    `json:"os"`
	PackageManager string    `json:"packageManager"`
	Root           bool      `json:"root"`
	FreeMB         int       `json:"freeMb"`
	MemoryMB       int       `json:"memoryMb,omitempty"`
	CheckedAt      time.Time `json:"checkedAt"`
	Systemd        bool      `json:"systemd"`
	EPEL           bool      `json:"epel"`
	Compatible     bool      `json:"compatible"`
	Problems       []string  `json:"problems"`
}

const precheckScript = `. /etc/os-release 2>/dev/null; printf 'os\t%s\n' "${PRETTY_NAME:-unknown}"
PM=none; for p in apt-get dnf yum apk; do command -v $p >/dev/null 2>&1 && { PM=$p; break; }; done; printf 'pm\t%s\n' "$PM"
printf 'root\t%s\n' "$([ "$(id -u)" = 0 ] && echo 1 || echo 0)"
printf 'free\t%s\n' "$(df -Pm /var 2>/dev/null | awk 'NR==2{print $4}')"
printf 'mem\t%s\n' "$(awk '/^MemAvailable/{print int($2/1024)}' /proc/meminfo 2>/dev/null)"
printf 'systemd\t%s\n' "$([ -d /run/systemd/system ] && echo 1 || echo 0)"
printf 'epel\t%s\n' "$( (ls /etc/yum.repos.d/ 2>/dev/null | grep -qi epel) && echo 1 || echo 0)"
# One cached metadata read, not four package-manager startups. Never refresh repos.
# The installer performs its own admission and package verification before changes.
if command -v timeout >/dev/null 2>&1; then
  case $PM in
  dnf|yum) timeout 6 "$PM" -C -q list lynis clamav fail2ban rkhunter >/dev/null 2>&1; RC=$? ;;
  apt-get) timeout 6 apt-cache policy lynis clamav fail2ban rkhunter >/dev/null 2>&1; RC=$? ;;
  *) RC=0 ;;
  esac
  [ "$RC" = 0 ] || printf 'metadata\tunknown\n'
else
  printf 'metadata\tunknown\n'
fi
echo __PRECHECK_END__
`

func parsePrecheck(output string) PrecheckResult {
	result := PrecheckResult{Problems: []string{}}
	missing := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		key, value, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "os":
			result.OS = clip(value, 80)
		case "pm":
			result.PackageManager = value
		case "root":
			result.Root = value == "1"
		case "free":
			fmt.Sscanf(value, "%d", &result.FreeMB)
		case "mem":
			fmt.Sscanf(value, "%d", &result.MemoryMB)
		case "systemd":
			result.Systemd = value == "1"
		case "epel":
			result.EPEL = value == "1"
		case "nopkg":
			missing = append(missing, value)
		case "metadata":
			result.Problems = append(result.Problems, "软件源缓存未能完整核实；安装时将独立验证软件包可用性")
		}
	}
	if result.PackageManager == "" || result.PackageManager == "none" {
		result.Problems = append(result.Problems, "没有找到受支持的包管理器（apt、dnf、yum、apk）")
	}
	if !result.Root {
		result.Problems = append(result.Problems, "连接身份不是 root，且免密 sudo 不可用时无法安装")
	}
	if result.FreeMB > 0 && result.FreeMB < 600 {
		result.Problems = append(result.Problems, fmt.Sprintf("/var 剩余空间只有 %d MB，ClamAV 病毒库需要约 300 MB", result.FreeMB))
	}
	if result.MemoryMB > 0 && result.MemoryMB < 300 {
		result.Problems = append(result.Problems, fmt.Sprintf("可用内存只有 %d MB，包管理器需要至少 300 MB，安装会被拒绝", result.MemoryMB))
	}
	if !result.Systemd {
		result.Problems = append(result.Problems, "没有 systemd，fail2ban 需要手动管理服务")
	}
	if len(missing) > 0 {
		result.Problems = append(result.Problems, "本机软件源缓存里没有："+strings.Join(missing, "、")+"（安装时会刷新软件源再找，RHEL 系可能需要 EPEL）")
	}
	result.Compatible = result.PackageManager != "" && result.PackageManager != "none"
	return result
}

// Precheck inspects a host before any component change.
func (s *Service) Precheck(ctx context.Context, hostID string) (PrecheckResult, error) {
	return s.sharedPrecheck(ctx, hostID)
}

// lifecycleJobBody upgrades, reinstalls (repairs) or removes a component.
func lifecycleJobBody(tool, action string) (string, error) {
	packages, ok := toolPackages[tool]
	if !ok {
		return "", ErrInvalid
	}
	var apt, rpm, apk, before, after string
	switch action {
	case "upgrade":
		apt, rpm, apk = `$SPL apt-get update -q 2>&1 | tail -n 2; T $SPL apt-get install --only-upgrade -y -q $DEB`, `T $SPL $PM upgrade -y $RPM`, `T $SPL apk upgrade $APK`
		after = `command -v ` + packages.bin + ` >/dev/null 2>&1 || exit 1`
	case "repair":
		apt, rpm, apk = `T $SPL apt-get install --reinstall -y -q $DEB`, `T $SPL $PM reinstall -y $RPM`, `T $SPL apk fix $APK`
		after = `command -v ` + packages.bin + ` >/dev/null 2>&1 || exit 1`
		if tool == "fail2ban" {
			after += `; systemctl restart fail2ban 2>/dev/null; true`
		}
	case "uninstall":
		apt, rpm, apk = `T $SPL apt-get remove -y -q $DEB`, `T $SPL $PM remove -y $RPM`, `T $SPL apk del $APK`
		if tool == "fail2ban" {
			before = `systemctl disable --now fail2ban >/dev/null 2>&1; rm -f /etc/fail2ban/jail.d/server-panel.local`
		}
		after = `! command -v ` + packages.bin + ` >/dev/null 2>&1 || exit 1`
	default:
		return "", ErrInvalid
	}
	return hostlimit.Prefix + keepExitCode + fmt.Sprintf(`RPM=%s; DEB=%s; APK=%s
%s
if command -v apt-get >/dev/null 2>&1; then export DEBIAN_FRONTEND=noninteractive; %s || exit $?
elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then PM=$(command -v dnf || command -v yum); %s || exit $?
elif command -v apk >/dev/null 2>&1; then %s || exit $?
else echo "__NOPM__"; exit 4; fi
%s
echo __INSTALLED__`, shellQuote(packages.rpm), shellQuote(packages.deb), shellQuote(packages.apk), before, apt, rpm, apk, after), nil
}

// ComponentAction runs upgrade / repair / uninstall as a background job.
func (s *Service) ComponentAction(ctx context.Context, hostID, tool, action, by string) (Job, error) {
	body, err := lifecycleJobBody(tool, action)
	if err != nil {
		return Job{}, err
	}
	running, err := s.Store.Jobs(ctx, hostID, true, 20)
	if err != nil {
		return Job{}, err
	}
	for _, job := range running {
		if strings.HasPrefix(job.Tool, "install-") || strings.HasPrefix(job.Tool, "component-") {
			return Job{}, ErrBusy
		}
	}
	// The result is handled like an install: success is the tool's state
	// after the change.
	job := Job{ID: "sec-" + newID(), HostID: hostID, Tool: "install-" + tool, Scope: action, Status: "running", StartedBy: by, StartedAt: s.now()}
	script, err := startJobScript(job.ID, body)
	if err != nil {
		return Job{}, err
	}
	output, _, err := s.run(ctx, hostID, script, 40*time.Second)
	if err != nil {
		return Job{}, err
	}
	if !strings.Contains(output, "__STARTED__") {
		return Job{}, fmt.Errorf("the change did not start: %s", clip(output, 200))
	}
	return job, s.Store.InsertJob(ctx, job)
}

// ServiceControl starts, stops or restarts a resident component's service.
func (s *Service) ServiceControl(ctx context.Context, hostID, tool, action string) error {
	if tool != "fail2ban" || (action != "start" && action != "stop" && action != "restart") {
		return ErrInvalid
	}
	enable := "enable"
	if action == "stop" {
		enable = "disable"
	}
	output, _, err := s.run(ctx, hostID, asRoot(fmt.Sprintf(`systemctl %s fail2ban >/dev/null 2>&1; systemctl %s fail2ban && echo __OK__ || journalctl -u fail2ban -n 3 --no-pager`, enable, action)), 60*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(output, "__OK__") {
		return fmt.Errorf("systemctl %s fail2ban failed: %s", action, clip(output, 300))
	}
	_, _ = s.ToolStatus(ctx, hostID, true)
	return nil
}
