package security

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// File integrity, startup items, scheduled tasks and suspicious processes.
// This is a snapshot taken on demand or by the daily check and compared with
// a baseline the administrator accepted. It is not real-time monitoring:
// a change made and reverted between two snapshots is not seen.

const integrityScript = `F="/etc/passwd /etc/shadow /etc/group /etc/gshadow /etc/sudoers /etc/ssh/sshd_config /etc/crontab /etc/ld.so.preload /etc/rc.local /etc/rc.d/rc.local /etc/profile /etc/bashrc /etc/bash.bashrc /etc/hosts /etc/resolv.conf /root/.bashrc /root/.bash_profile /root/.ssh/authorized_keys"
B="/usr/bin/ps /bin/ps /usr/bin/ls /usr/bin/ss /usr/sbin/ss /usr/bin/netstat /usr/bin/top /usr/sbin/sshd /usr/bin/login /usr/bin/su /usr/bin/sudo /usr/bin/passwd /usr/bin/crontab /usr/bin/find /usr/bin/lsof /usr/bin/bash /usr/bin/curl /usr/bin/wget"
for f in $F /etc/sudoers.d/* /etc/ssh/sshd_config.d/* /etc/cron.d/* /var/spool/cron/* /var/spool/cron/crontabs/* /etc/profile.d/* /home/*/.ssh/authorized_keys /etc/systemd/system/*.service $B; do
  [ -f "$f" ] && [ ! -L "$f" ] && printf 'H\t%s\t%s\n' "$(sha256sum "$f" | cut -c1-64)" "$f"
done
if command -v rpm >/dev/null 2>&1; then
  for b in $B; do [ -f "$b" ] && [ ! -L "$b" ] && rpm -Vf "$b" 2>/dev/null | awk -v b="$b" '$NF==b && substr($1,3,1)=="5" {print "P\t"b}'; done
elif command -v dpkg >/dev/null 2>&1; then
  for b in $B; do [ -f "$b" ] && [ ! -L "$b" ] && { p=$(dpkg -S "$b" 2>/dev/null | head -n 1 | cut -d: -f1); [ -n "$p" ] && dpkg -V "$p" 2>/dev/null | awk -v b="$b" '$NF==b && substr($1,3,1)=="5" {print "P\t"b}'; }; done
fi
printf 'ID\t%s\t%s\n' "$(sha256sum /etc/machine-id 2>/dev/null | cut -c1-64)" "$(. /etc/os-release 2>/dev/null; echo "$ID")"
systemctl list-unit-files --type=service --state=enabled --no-legend 2>/dev/null | awk '{print "S\t"$1}'
for f in /etc/crontab /etc/cron.d/* /var/spool/cron/* /var/spool/cron/crontabs/*; do
  [ -f "$f" ] && grep -vE '^[[:space:]]*(#|$)|^[A-Za-z_]+=' "$f" | cut -c1-300 | sed "s#^#C\t$f\t#"
done
for f in /etc/rc.local /etc/rc.d/rc.local; do [ -f "$f" ] && [ ! -L "$f" ] && grep -vE '^[[:space:]]*(#|$|exit 0)' "$f" | cut -c1-300 | sed "s#^#R\t$f\t#"; done
[ -s /etc/ld.so.preload ] && grep -v '^[[:space:]]*$' /etc/ld.so.preload | sed 's/^/LP\t/'
for p in /proc/[0-9]*; do
  e=$(readlink "$p/exe" 2>/dev/null) || continue
  case $e in *" (deleted)"|/tmp/*|/dev/shm/*|/var/tmp/*|/run/user/*)
    printf 'X\t%s\t%s\t%s\t%s\n' "${p#/proc/}" "$(stat -c %U "$p" 2>/dev/null)" "$e" "$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null | cut -c1-200)" ;;
  esac
done
awk -F: '$3==0 && $1!="root" {print "U0\t"$1"\t"$7}' /etc/passwd
awk -F: 'NR==FNR {sh[$1]=$7; next} $2=="" && sh[$1] !~ /(nologin|false)$/ {print "EP\t"$1}' /etc/passwd /etc/shadow 2>/dev/null
for f in /etc/sudoers /etc/sudoers.d/*; do case $f in *server-panel*) continue;; esac; [ -f "$f" ] && grep -hE '^[^#]*NOPASSWD:[[:space:]]*ALL[[:space:]]*(,|$)' "$f" 2>/dev/null | grep -vE '^[[:space:]]*(root|%wheel|%sudo|%admin)[[:space:]]' | cut -c1-200 | sed "s#^#SU\t$f\t#"; done
for f in /root/.ssh/authorized_keys /home/*/.ssh/authorized_keys; do
  [ -f "$f" ] || continue; u=$(stat -c %U "$f" 2>/dev/null)
  command -v ssh-keygen >/dev/null 2>&1 && ssh-keygen -lf "$f" 2>/dev/null | awk -v u="$u" '{c=""; for (i=3;i<=NF;i++) c=c (i>3?" ":"") $i; print "AK\t" u "\t" $2 "\t" substr(c,1,120)}'
done
ps -e -o pid= -o comm= 2>/dev/null | awk 'tolower($2) ~ /^(xmrig|kdevtmpfsi|kinsing|minerd|cpuminer|ccminer|nbminer|t-rex|lolminer|phoenixminer|xmr-stak|sysupdate|networkservice)$/ {print "M\t"$1"\t"$2}'
` + revshellProbe + `echo __END__
`

// revshellProbe lists shells whose standard input and output are both a TCP
// connection: how a reverse shell looks (bash -i >& /dev/tcp/..., nc -e
// /bin/sh). Interactive logins use a terminal, and commands run over SSH or
// by the agent get a local socket pair or pipes, which are not in
// /proc/net/tcp. Lines: RS pid user exe peer command.
const revshellProbe = `for p in /proc/[0-9]*; do
  e=$(readlink "$p/exe" 2>/dev/null) || continue
  case ${e##*/} in bash|sh|dash|zsh|ksh|ash|mksh|tcsh|csh|busybox) ;; *) continue;; esac
  i=$(readlink "$p/fd/0" 2>/dev/null); o=$(readlink "$p/fd/1" 2>/dev/null)
  case "$i" in socket:*) ;; *) continue;; esac
  case "$o" in socket:*) ;; *) continue;; esac
  n=${i#socket:[}; n=${n%]}
  awk -v i="$n" '$10==i {f=1} END {exit !f}' /proc/net/tcp /proc/net/tcp6 2>/dev/null || continue
  pid=${p#/proc/}
  r=$(ss -tnp 2>/dev/null | grep "pid=$pid," | awk '{print $5}' | head -n 1)
  printf 'RS\t%s\t%s\t%s\t%s\t%s\n' "$pid" "$(stat -c %U "$p" 2>/dev/null)" "$e" "$r" "$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null | cut -c1-200)"
done
`

type ScheduledTask struct {
	Source string `json:"source"`
	Line   string `json:"line"`
}

type SuspiciousProcess struct {
	PID     string `json:"pid"`
	User    string `json:"user,omitempty"`
	Exe     string `json:"exe"`
	Command string `json:"command,omitempty"`
	Reason  string `json:"reason"`         // deleted | temp | miner | revshell
	Peer    string `json:"peer,omitempty"` // revshell: the remote end, host:port
}

// IntegritySnapshot is one collection from a host.
type IntegritySnapshot struct {
	Files     map[string]string   `json:"files"`    // path -> sha256
	Modified  []string            `json:"modified"` // binaries whose content differs from the package database
	Services  []string            `json:"services"`
	Cron      []ScheduledTask     `json:"cron"`
	RCLocal   []ScheduledTask     `json:"rcLocal"`
	Preload   []string            `json:"preload"`
	Processes []SuspiciousProcess `json:"processes"`
	// Accounts: extra UID 0 accounts, login accounts without a password,
	// passwordless sudo for ordinary users, and every SSH login key.
	RootAccounts []string `json:"rootAccounts,omitempty"`
	EmptyPasswd  []string `json:"emptyPassword,omitempty"`
	SudoNoPass   []string `json:"sudoNoPassword,omitempty"`
	LoginKeys    []string `json:"loginKeys,omitempty"` // "user fingerprint comment"
	// Which installation this is: after a reinstall or a move to another
	// machine nothing of the old baseline applies.
	MachineID string `json:"machineId,omitempty"` // hash of /etc/machine-id
	OSID      string `json:"osId,omitempty"`
}

type IntegrityChange struct {
	Kind   string `json:"kind"`   // file | service | cron | rc
	Change string `json:"change"` // added | removed | changed
	Item   string `json:"item"`
}

// IntegrityReport is the latest snapshot plus its differences from the baseline.
type IntegrityReport struct {
	Snapshot        IntegritySnapshot `json:"snapshot"`
	BaselineAt      string            `json:"baselineAt,omitempty"`
	BaselineCreated bool              `json:"baselineCreated"`
	Changes         []IntegrityChange `json:"changes"`
	PackageUpdated  []string          `json:"packageUpdated"` // binaries that changed but still match their package
	Findings        []VulnFinding     `json:"findings"`
	Note            string            `json:"note"`
	// Reinstalled: the accepted baseline is of another installation, so this
	// compares with the first snapshot of the new one (ReplacedAt) until the
	// administrator accepts it.
	Reinstalled bool   `json:"reinstalled,omitempty"`
	ReplacedAt  string `json:"replacedAt,omitempty"`
}

// reinstalled reports whether the two snapshots are of different
// installations. Baselines from before r471 do not name theirs: there, most
// files differing along with dozens of services says so.
func reinstalled(baseline, current IntegritySnapshot) bool {
	if baseline.MachineID != "" && current.MachineID != "" {
		return baseline.MachineID != current.MachineID
	}
	if len(baseline.Files) == 0 || baseline.MachineID != "" {
		return false
	}
	same := 0
	for path, sum := range baseline.Files {
		if current.Files[path] == sum {
			same++
		}
	}
	had, services := map[string]bool{}, len(baseline.Services)
	for _, name := range baseline.Services {
		had[name] = true
	}
	for _, name := range current.Services {
		if had[name] {
			services--
		} else {
			services++
		}
	}
	return same*4 < len(baseline.Files) && services >= 20
}

const integrityNote = "按需或每日一次采集的快照，与已确认的基线比对；不是实时监控，两次采集之间发生又被还原的变化无法发现。"

const MethodBaseline = "baseline"

func parseIntegrity(output string) (IntegritySnapshot, bool) {
	snapshot := IntegritySnapshot{Files: map[string]string{}, Modified: []string{}, Services: []string{}, Cron: []ScheduledTask{}, RCLocal: []ScheduledTask{}, Preload: []string{}, Processes: []SuspiciousProcess{}}
	if !strings.Contains(output, "__END__") {
		return snapshot, false
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		switch {
		case fields[0] == "H" && len(fields) >= 3 && len(fields[1]) == 64:
			snapshot.Files[fields[2]] = fields[1]
		case fields[0] == "P" && len(fields) >= 2:
			snapshot.Modified = append(snapshot.Modified, fields[1])
		case fields[0] == "S" && len(fields) >= 2:
			snapshot.Services = append(snapshot.Services, fields[1])
		case fields[0] == "C" && len(fields) >= 3:
			snapshot.Cron = append(snapshot.Cron, ScheduledTask{Source: fields[1], Line: strings.TrimSpace(strings.Join(fields[2:], " "))})
		case fields[0] == "R" && len(fields) >= 3:
			snapshot.RCLocal = append(snapshot.RCLocal, ScheduledTask{Source: fields[1], Line: strings.TrimSpace(strings.Join(fields[2:], " "))})
		case fields[0] == "LP" && len(fields) >= 2:
			snapshot.Preload = append(snapshot.Preload, fields[1])
		case fields[0] == "X" && len(fields) >= 4:
			process := SuspiciousProcess{PID: fields[1], User: fields[2], Exe: fields[3], Reason: "temp"}
			if len(fields) > 4 {
				process.Command = strings.TrimSpace(fields[4])
			}
			if strings.HasSuffix(process.Exe, " (deleted)") && !inTemp(process.Exe) {
				process.Reason = "deleted"
			}
			snapshot.Processes = append(snapshot.Processes, process)
		case fields[0] == "RS" && len(fields) >= 5:
			snapshot.Processes = append(snapshot.Processes, parseRevshell(fields))
		case fields[0] == "M" && len(fields) >= 3:
			snapshot.Processes = append(snapshot.Processes, SuspiciousProcess{PID: fields[1], Exe: fields[2], Reason: "miner"})
		case fields[0] == "U0" && len(fields) >= 2:
			snapshot.RootAccounts = append(snapshot.RootAccounts, fields[1])
		case fields[0] == "EP" && len(fields) >= 2:
			snapshot.EmptyPasswd = append(snapshot.EmptyPasswd, fields[1])
		case fields[0] == "SU" && len(fields) >= 3:
			snapshot.SudoNoPass = append(snapshot.SudoNoPass, fields[1]+": "+strings.TrimSpace(strings.Join(fields[2:], " ")))
		case fields[0] == "ID" && len(fields) >= 3:
			snapshot.MachineID, snapshot.OSID = strings.TrimSpace(fields[1]), strings.TrimSpace(fields[2])
		case fields[0] == "AK" && len(fields) >= 3:
			key := fields[1] + " " + fields[2]
			if len(fields) > 3 && strings.TrimSpace(fields[3]) != "" {
				key += " " + strings.TrimSpace(fields[3])
			}
			snapshot.LoginKeys = append(snapshot.LoginKeys, key)
		}
	}
	sort.Strings(snapshot.Services)
	return snapshot, true
}

// panelOwned is true for the panel's own units, timers and cron files: the
// panel creates and updates them, so they are not a sign of tampering.
func panelOwned(item string) bool {
	return strings.Contains(item, "/server-panel-") || strings.HasPrefix(item, "server-panel-") || strings.Contains(item, "/server-panel/")
}

// keyIDs keeps "user fingerprint" so a changed comment is not a new key.
func keyIDs(keys []string) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		fields := strings.Fields(key)
		if len(fields) >= 2 {
			out = append(out, fields[0]+" "+fields[1])
		}
	}
	return out
}

func inTemp(path string) bool {
	for _, prefix := range []string{"/tmp/", "/dev/shm/", "/var/tmp/", "/run/user/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func isBinary(path string) bool {
	return strings.HasPrefix(path, "/usr/bin/") || strings.HasPrefix(path, "/usr/sbin/") || strings.HasPrefix(path, "/bin/")
}

// compareIntegrity lists what changed since the baseline. Binaries that
// changed but still match the package database were updated by a package.
func compareIntegrity(baseline, current IntegritySnapshot) (changes []IntegrityChange, packageUpdated []string) {
	changes, packageUpdated = []IntegrityChange{}, []string{}
	modified := map[string]bool{}
	for _, path := range current.Modified {
		modified[path] = true
	}
	for path, sum := range current.Files {
		if panelOwned(path) {
			continue
		}
		old, ok := baseline.Files[path]
		switch {
		case !ok:
			changes = append(changes, IntegrityChange{"file", "added", path})
		case old != sum && isBinary(path) && !modified[path]:
			packageUpdated = append(packageUpdated, path)
		case old != sum:
			changes = append(changes, IntegrityChange{"file", "changed", path})
		}
	}
	for path := range baseline.Files {
		if _, ok := current.Files[path]; !ok && !panelOwned(path) {
			changes = append(changes, IntegrityChange{"file", "removed", path})
		}
	}
	diff := func(kind string, before, after []string) {
		had, has := map[string]bool{}, map[string]bool{}
		for _, item := range before {
			had[item] = true
		}
		for _, item := range after {
			has[item] = true
			if !had[item] && !panelOwned(item) {
				changes = append(changes, IntegrityChange{kind, "added", item})
			}
		}
		for _, item := range before {
			if !has[item] && !panelOwned(item) {
				changes = append(changes, IntegrityChange{kind, "removed", item})
			}
		}
	}
	tasks := func(items []ScheduledTask) []string {
		out := []string{}
		for _, item := range items {
			out = append(out, item.Source+": "+item.Line)
		}
		return out
	}
	diff("service", baseline.Services, current.Services)
	diff("cron", tasks(baseline.Cron), tasks(current.Cron))
	diff("rc", tasks(baseline.RCLocal), tasks(current.RCLocal))
	// A baseline from before login keys were collected has none; do not
	// report every existing key as new.
	if len(baseline.LoginKeys) > 0 || len(baseline.Files) == 0 {
		diff("key", keyIDs(baseline.LoginKeys), keyIDs(current.LoginKeys))
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Kind != changes[j].Kind {
			return changes[i].Kind < changes[j].Kind
		}
		return changes[i].Item < changes[j].Item
	})
	sort.Strings(packageUpdated)
	return changes, packageUpdated
}

// sensitiveFile rates a changed file.
func sensitiveFile(path string) (Severity, string) {
	switch {
	case strings.HasSuffix(path, "/authorized_keys"):
		return High, "SSH 登录密钥发生变化（可能被植入后门密钥）"
	case strings.HasPrefix(path, "/etc/sudoers"):
		// Critical, like a new login key: both hand over the machine, and the
		// daily check runs at night, when a warning waits out the quiet hours.
		return Critical, "sudo 权限配置发生变化"
	case path == "/etc/ld.so.preload":
		return Critical, "动态库预加载文件发生变化（常见于 rootkit）"
	case path == "/etc/passwd" || path == "/etc/shadow" || path == "/etc/group" || path == "/etc/gshadow":
		return Medium, "账号或密码文件发生变化"
	case isBinary(path):
		return Critical, "系统命令被修改"
	case strings.Contains(path, "/cron") || strings.HasSuffix(path, "rc.local") || strings.HasPrefix(path, "/etc/systemd/"):
		return Medium, "启动或计划任务文件发生变化"
	case strings.HasPrefix(path, "/etc/ssh/"):
		return Medium, "SSH 服务配置发生变化"
	}
	return Low, "关键配置文件发生变化"
}

func integrityFindings(report IntegrityReport) []VulnFinding {
	findings := []VulnFinding{}
	snapshot := report.Snapshot
	for _, path := range snapshot.Modified {
		findings = append(findings, VulnFinding{"int.pkg|" + path, Critical, "package", "系统命令与软件包记录不一致：" + path,
			"该文件的内容与包管理器记录的校验值不同（rpm -V / dpkg -V），可能被替换。请对照软件包重新安装该命令，并排查入侵痕迹。"})
	}
	for _, line := range snapshot.Preload {
		findings = append(findings, VulnFinding{"int.preload", Critical, MethodConfig, "/etc/ld.so.preload 不为空",
			"该文件会让所有程序加载指定的动态库，正常服务器上通常为空，常被 rootkit 用于隐藏进程。内容：" + clip(line, 200)})
	}
	for _, process := range snapshot.Processes {
		switch process.Reason {
		case "miner":
			findings = append(findings, VulnFinding{"int.miner|" + process.Exe, Critical, "process", "疑似挖矿进程：" + process.Exe,
				fmt.Sprintf("进程 %s（PID %s）的名称与已知挖矿程序一致。请确认后结束进程并排查其启动方式（计划任务、启动项）。", process.Exe, process.PID)})
		case "temp":
			findings = append(findings, VulnFinding{"int.tmpexe|" + process.Exe, High, "process", "进程从临时目录运行：" + process.Exe,
				fmt.Sprintf("PID %s（用户 %s）运行的程序位于临时目录，恶意程序常这样落地。命令行：%s", process.PID, process.User, clip(process.Command, 200))})
		case "revshell":
			// The key carries the peer; integrityEvents turns it into the
			// event's source address.
			findings = append(findings, VulnFinding{"int.revshell|" + peerHost(process.Peer) + "|" + process.Exe, Critical, "process", "疑似反弹 Shell：" + path.Base(process.Exe) + " → " + firstNonEmpty(process.Peer, "未知地址"),
				revshellDetail(process)})
		case "deleted":
			findings = append(findings, VulnFinding{"int.deleted|" + strings.TrimSuffix(process.Exe, " (deleted)"), Low, "process", "进程运行的程序已被替换或删除：" + strings.TrimSuffix(process.Exe, " (deleted)"),
				fmt.Sprintf("PID %s。常见原因是软件更新后服务未重启；如果不是更新造成的，请排查。", process.PID)})
		}
	}
	for _, account := range snapshot.RootAccounts {
		findings = append(findings, VulnFinding{"int.uid0|" + account, Critical, MethodConfig, "存在 root 以外的超级用户：" + account,
			"账号 " + account + " 的 UID 为 0，拥有和 root 完全相同的权限。正常系统只有 root 一个 UID 0 账号，这常是入侵者留下的后门账号；如果不是你创建的，请立即锁定（usermod -L）并排查。"})
	}
	for _, account := range snapshot.EmptyPasswd {
		findings = append(findings, VulnFinding{"int.emptypw|" + account, High, MethodConfig, "可登录账号没有密码：" + account,
			"账号 " + account + " 的密码为空且可以登录 shell，任何人都可能直接登录。请设置密码（passwd " + account + "）或锁定该账号。"})
	}
	for _, line := range snapshot.SudoNoPass {
		findings = append(findings, VulnFinding{"int.sudonopw|" + clip(line, 200), Medium, MethodConfig, "普通用户可免密码获得完整 root 权限",
			"以下 sudo 规则允许不输入密码就执行任意命令（NOPASSWD: ALL），账号一旦被盗就等于 root 被盗。若非必要，请去掉 NOPASSWD 或只放行具体命令：" + clip(line, 200)})
	}
	if report.BaselineCreated {
		return findings
	}
	if report.Reinstalled {
		findings = append(findings, VulnFinding{"int.reinstalled", High, MethodBaseline, "系统已重装或更换，完整性基线需要重新确认",
			fmt.Sprintf("现有基线（%s）是另一套系统的，逐项比对没有意义，已改为与新系统的第一次快照比对。请核对这台主机确实是你重装或更换的，并检查登录密钥，然后「确认当前状态为基线」。当前登录密钥：%s", report.BaselineAt, firstNonEmpty(clip(strings.Join(snapshot.LoginKeys, "； "), 600), "无"))})
	}
	// A changed cron file whose entries are listed below needs no second finding.
	explained := map[string]bool{}
	for _, change := range report.Changes {
		if change.Kind == "cron" || change.Kind == "rc" {
			explained[strings.SplitN(change.Item, ": ", 2)[0]] = true
		}
	}
	for _, change := range report.Changes {
		if change.Kind == "file" && change.Change == "changed" && explained[change.Item] {
			continue
		}
		severity, title, detail := Medium, "", ""
		switch change.Kind {
		case "file":
			severity, title = sensitiveFile(change.Item)
			if change.Change == "added" && (severity == Low || strings.HasPrefix(change.Item, "/etc/profile.d/")) {
				severity = Low
			}
			detail = fmt.Sprintf("%s 与基线相比%s。如果是你自己做的修改，请在主机卡片上「确认当前状态为基线」。", change.Item, map[string]string{"added": "是新出现的", "removed": "已被删除", "changed": "内容不同"}[change.Change])
			title += "：" + change.Item
		case "service":
			title, detail = map[string]string{"added": "新增开机自启服务：", "removed": "开机自启服务被移除："}[change.Change]+change.Item, "与基线相比开机自启的服务发生变化。新出现的未知服务可能是持久化后门。"
			if change.Change == "removed" {
				severity = Low
			}
		case "cron":
			title, detail = map[string]string{"added": "新增计划任务", "removed": "计划任务被移除"}[change.Change], change.Item
			if change.Change == "removed" {
				severity = Low
			}
		case "rc":
			title, detail = map[string]string{"added": "rc.local 新增开机命令", "removed": "rc.local 开机命令被移除"}[change.Change], change.Item
		case "key":
			fields := strings.Fields(change.Item)
			user, fingerprint := fields[0], strings.Join(fields[1:], " ")
			if change.Change == "added" {
				severity, title = Critical, "新增 SSH 登录密钥："+user
				detail = fmt.Sprintf("账号 %s 新增了一把登录密钥（指纹 %s）。持有这把私钥的人可以免密码登录；如果不是你添加的，请立即从 authorized_keys 中删除并排查入侵。", user, fingerprint)
			} else {
				severity, title = Low, "SSH 登录密钥被移除："+user
				detail = fmt.Sprintf("账号 %s 的一把登录密钥（指纹 %s）已被移除。", user, fingerprint)
			}
		}
		findings = append(findings, VulnFinding{"int." + change.Kind + "|" + change.Change + "|" + clip(change.Item, 200), severity, MethodBaseline, title, detail})
	}
	return findings
}

func integrityEvents(hostID string, report IntegrityReport) []Event {
	events := []Event{}
	for _, finding := range report.Findings {
		event := Event{Category: CategoryIntrusion, Rule: strings.SplitN(finding.Key, "|", 2)[0], Severity: finding.Severity, HostID: hostID,
			Fingerprint: "int|" + hostID + "|" + finding.Key, Title: finding.Title, Detail: finding.Detail + " " + integrityNote,
			Evidence: map[string]string{"method": finding.Method}}
		if report.BaselineAt != "" {
			event.Evidence["baselineAt"] = report.BaselineAt
		}
		// The subject of the finding, so path, process and account whitelist
		// entries can match it.
		parts := strings.Split(finding.Key, "|")
		subject := parts[len(parts)-1]
		if pid := processPID(report.Snapshot.Processes, event.Rule, parts); pid != "" {
			event.Evidence["pid"] = pid
		}
		switch event.Rule {
		case "int.revshell":
			// A reverse shell stays open until someone handles it, even after
			// the process is gone, so it is kept out of the int| prefix that
			// the next snapshot resolves.
			event.Fingerprint = "revshell|" + hostID + "|" + parts[1] + "|" + subject
			event.SourceIP = parts[1]
			event.Evidence["path"], event.Evidence["process"] = subject, path.Base(subject)
		case "int.miner", "int.tmpexe", "int.deleted":
			event.Evidence["path"], event.Evidence["process"] = subject, path.Base(subject)
		case "int.pkg", "int.file":
			event.Evidence["path"] = subject
		case "int.uid0", "int.emptypw":
			event.Username = subject
		}
		events = append(events, event)
	}
	return events
}

// runScript runs a read-only script as root, uploading it first when it does
// not fit one terminal line.
func (s *Service) runScript(ctx context.Context, hostID, name, body string, timeout time.Duration) (string, error) {
	script := asRoot(body)
	if len(script) > 3800 {
		return s.runHelper(ctx, hostID, workDir+"/"+name+".sh", body, "", timeout)
	}
	output, _, err := s.run(ctx, hostID, script, timeout)
	return output, err
}

// CollectIntegrity takes a snapshot and compares it with the baseline; the
// first snapshot becomes the baseline.
func (s *Service) CollectIntegrity(ctx context.Context, hostID string) (IntegrityReport, error) {
	output, err := s.runScript(ctx, hostID, "integrity", integrityScript, 120*time.Second)
	if err != nil {
		return IntegrityReport{}, err
	}
	snapshot, ok := parseIntegrity(output)
	if !ok || len(snapshot.Files) == 0 {
		return IntegrityReport{}, fmt.Errorf("the integrity check returned no data: %s", clip(strings.TrimSpace(output), 200))
	}
	report := IntegrityReport{Snapshot: snapshot, Changes: []IntegrityChange{}, PackageUpdated: []string{}, Note: integrityNote}
	raw, at, err := s.Store.Report(ctx, hostID, "integrity-baseline")
	if err != nil {
		if err := s.Store.SaveReport(ctx, hostID, "integrity-baseline", snapshot, s.now()); err != nil {
			return IntegrityReport{}, err
		}
		report.BaselineCreated, report.BaselineAt = true, s.now().Format(time.RFC3339)
	} else {
		var baseline IntegritySnapshot
		_ = json.Unmarshal(raw, &baseline)
		report.BaselineAt = at.Format(time.RFC3339)
		if reinstalled(baseline, snapshot) {
			first, firstAt := snapshot, s.now()
			var saved IntegritySnapshot
			if raw, replacedAt, err := s.Store.Report(ctx, hostID, "integrity-replaced"); err == nil && replacedAt.After(at) && json.Unmarshal(raw, &saved) == nil && !reinstalled(saved, snapshot) {
				first, firstAt = saved, replacedAt
			} else if err := s.Store.SaveReport(ctx, hostID, "integrity-replaced", snapshot, firstAt); err != nil {
				return IntegrityReport{}, err
			}
			baseline, report.Reinstalled, report.ReplacedAt = first, true, firstAt.Format(time.RFC3339)
		}
		report.Changes, report.PackageUpdated = compareIntegrity(baseline, snapshot)
	}
	report.Findings = integrityFindings(report)
	if s.IntegrityChanged != nil && !report.BaselineCreated {
		// Only what this snapshot shows for the first time: a change stays
		// in every report until the baseline is accepted again.
		previous := IntegrityReport{}
		since := time.Time{}
		if raw, at, err := s.Store.Report(ctx, hostID, "integrity"); err == nil {
			_ = json.Unmarshal(raw, &previous)
			since = at
		}
		if fresh := newIntegrityChanges(previous.Changes, report.Changes); len(fresh) > 0 {
			s.IntegrityChanged(ctx, hostID, fresh, since)
		}
	}
	_ = s.Store.SaveReport(ctx, hostID, "integrity", report, s.now())
	s.recordAll(ctx, integrityEvents(hostID, report), "int|"+hostID+"|")
	return report, nil
}

// AcceptIntegrityBaseline makes the latest snapshot the new baseline.
func (s *Service) AcceptIntegrityBaseline(ctx context.Context, hostID string) (string, error) {
	report, err := s.CollectIntegrity(ctx, hostID)
	if err != nil {
		return "", err
	}
	if err := s.Store.SaveReport(ctx, hostID, "integrity-baseline", report.Snapshot, s.now()); err != nil {
		return "", err
	}
	report.Changes, report.PackageUpdated, report.BaselineAt = []IntegrityChange{}, []string{}, s.now().Format(time.RFC3339)
	report.Reinstalled, report.ReplacedAt = false, ""
	// The live watch reported the same changes that are accepted now.
	s.recordAll(ctx, nil, "watch|"+hostID+"|")
	report.Findings = integrityFindings(report)
	_ = s.Store.SaveReport(ctx, hostID, "integrity", report, s.now())
	s.recordAll(ctx, integrityEvents(hostID, report), "int|"+hostID+"|")
	return fmt.Sprintf("已将当前状态设为基线（%d 个文件、%d 个自启服务、%d 条计划任务）", len(report.Snapshot.Files), len(report.Snapshot.Services), len(report.Snapshot.Cron)), nil
}

func integritySummary(report IntegrityReport) string {
	if report.BaselineCreated {
		return fmt.Sprintf("已建立基线（%d 个文件、%d 个自启服务、%d 条计划任务）· 风险 %d 项", len(report.Snapshot.Files), len(report.Snapshot.Services), len(report.Snapshot.Cron), len(report.Findings))
	}
	return fmt.Sprintf("与基线相比变化 %d 项 · 软件包更新 %d 个 · 风险 %d 项", len(report.Changes), len(report.PackageUpdated), len(report.Findings))
}

func parseRevshell(fields []string) SuspiciousProcess {
	process := SuspiciousProcess{PID: fields[1], User: fields[2], Exe: fields[3], Peer: strings.TrimSpace(fields[4]), Reason: "revshell"}
	if len(fields) > 5 {
		process.Command = strings.TrimSpace(fields[5])
	}
	return process
}

// peerHost is the address part of an ss peer column ("1.2.3.4:4444",
// "[::ffff:1.2.3.4]:4444"), or "" when it is not an address.
func peerHost(peer string) string {
	host, _, err := net.SplitHostPort(peer)
	if err != nil {
		return ""
	}
	host = strings.TrimPrefix(host, "::ffff:")
	if net.ParseIP(host) == nil {
		return ""
	}
	return host
}

func revshellDetail(process SuspiciousProcess) string {
	return fmt.Sprintf("进程 %s（PID %s，用户 %s）的输入和输出直接接在一条 TCP 连接上（对端 %s），这是反弹 Shell 的典型特征：对端可以远程执行任意命令。请立即结束该进程（kill -9 %s），封禁对端地址，并排查入侵入口（网站漏洞、弱口令、被入侵的程序）。命令行：%s",
		process.Exe, process.PID, firstNonEmpty(process.User, "?"), firstNonEmpty(process.Peer, "未知"), process.PID, firstNonEmpty(clip(process.Command, 200), "—"))
}

// processPID finds the process behind a process finding, so the event can
// offer to end it.
func processPID(processes []SuspiciousProcess, rule string, keyParts []string) string {
	reason := map[string]string{"int.revshell": "revshell", "int.miner": "miner", "int.tmpexe": "temp"}[rule]
	if reason == "" {
		return ""
	}
	exe := keyParts[len(keyParts)-1]
	for _, process := range processes {
		if process.Reason != reason || process.Exe != exe {
			continue
		}
		if reason == "revshell" && peerHost(process.Peer) != keyParts[1] {
			continue
		}
		return process.PID
	}
	return ""
}

// killScript ends one process, but only while the PID still runs the program
// the event saw (by path, or by name for miners): a PID that was reused by
// another process is left alone.
func killScript(pid, program string) (string, error) {
	if _, err := strconv.Atoi(pid); err != nil || program == "" || strings.ContainsAny(program, "\x00\n") {
		return "", ErrInvalid
	}
	return asRoot(`P=` + pid + `; X=` + shellQuote(program) + `
[ -d "/proc/$P" ] || { echo __GONE__; exit 0; }
e=$(readlink "/proc/$P/exe" 2>/dev/null); c=$(cat "/proc/$P/comm" 2>/dev/null)
case "$e" in "$X"|"$X (deleted)") ;; *) [ "$c" = "$X" ] || { echo __MISMATCH__; exit 0; };; esac
kill -9 "$P" && echo __OK__`), nil
}

// newIntegrityChanges lists the changes in current that were not in the
// previous report.
func newIntegrityChanges(previous, current []IntegrityChange) []IntegrityChange {
	seen := map[IntegrityChange]bool{}
	for _, change := range previous {
		seen[change] = true
	}
	out := []IntegrityChange{}
	for _, change := range current {
		if !seen[change] {
			out = append(out, change)
		}
	}
	return out
}

// IntegritySeverity is how serious a change is ("critical", "high",
// "medium" or "low") and a short reason in Chinese.
func IntegritySeverity(change IntegrityChange) (string, string) {
	if change.Kind != "file" {
		return string(Medium), "启动项或计划任务发生变化"
	}
	severity, reason := sensitiveFile(change.Item)
	return string(severity), reason
}
