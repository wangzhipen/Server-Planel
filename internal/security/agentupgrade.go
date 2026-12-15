package security

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

// One-click Agent upgrade. The panel's own release carries the matching
// Agent binary; the host downloads it from the panel URL the Agent already
// uses, verifies the SHA-256 the panel computed, checks that the new binary
// reports the target version and reads every Agent configuration, swaps it
// atomically and restarts every service running that binary. A watchdog on
// the host waits for the panel connection and restores the previous binary
// when it does not come back. The worker runs in its own transient systemd
// unit because restarting the Agent ends the shell that started it.

type AgentInfo struct {
	AgentID       string    `json:"agentId"`
	Version       string    `json:"version"`
	Status        string    `json:"status"`
	LastHeartbeat time.Time `json:"lastHeartbeat"`
	// ClockSkew is how far the host's clock is behind the panel's
	// (negative: ahead), from its latest report; zero when unknown.
	ClockSkew time.Duration `json:"-"`
}

type AgentRelease struct {
	Version   string `json:"version"`
	AgentSHA  string `json:"agentSha256"`
	BrokerSHA string `json:"brokerSha256,omitempty"`
	// WindowsSHA is the release's Windows Agent ("" when it carries none).
	WindowsSHA string `json:"windowsAgentSha256,omitempty"`
	// ArmSHA and ArmBrokerSHA are the arm64 Linux builds ("" when absent).
	ArmSHA       string `json:"arm64AgentSha256,omitempty"`
	ArmBrokerSHA string `json:"arm64BrokerSha256,omitempty"`
}

// AgentVersionRow is one host in the upgrade overview.
type AgentVersionRow struct {
	HostID     string `json:"hostId"`
	Name       string `json:"name"`
	Mode       string `json:"mode"`
	Version    string `json:"version"`
	Status     string `json:"status"`
	Upgradable bool   `json:"upgradable"`
	Reason     string `json:"reason,omitempty"`
	Job        *Job   `json:"job,omitempty"`
	// LastFailure is the host's latest upgrade when it failed and the host
	// is still behind.
	LastFailure *UpgradeFailure `json:"lastFailure,omitempty"`
	// ClockSkewSeconds: the host's clock is this many seconds behind the
	// panel's (negative: ahead).
	ClockSkewSeconds int64 `json:"clockSkewSeconds,omitempty"`
}

var (
	ErrAgentCurrent = errors.New("the Agent already runs the panel version")
	ErrAgentOffline = errors.New("the Agent is offline")
	sha256Pattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionPattern  = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,80}$`)
	agentIDPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

const agentUpgradeTool = "agent-upgrade"

// UpgradeFailure is a failed Agent upgrade. Unchanged: it failed before the
// host's Agent was touched, so the host runs its old version as before.
type UpgradeFailure struct {
	At        time.Time `json:"at"`
	Error     string    `json:"error"`
	Unchanged bool      `json:"unchanged"`
}

// upgradeUnchangedNote ends the message of an upgrade that failed before the
// host's Agent was touched.
const upgradeUnchangedNote = "，未做任何改动"

// sameAgentCode reports whether two Agent versions carry the same source
// fingerprint ("v1.1.0-abc-r80+0123456789").
func sameAgentCode(a, b string) bool {
	_, left, okLeft := strings.Cut(a, "+")
	_, right, okRight := strings.Cut(b, "+")
	return okLeft && okRight && left != "" && left == right
}

func (s *Service) release() (AgentRelease, error) {
	if s.AgentRelease == nil {
		return AgentRelease{}, fmt.Errorf("%w: agent upgrade is not configured", ErrInvalid)
	}
	release := s.AgentRelease()
	if !versionPattern.MatchString(release.Version) || release.Version == "development" || !sha256Pattern.MatchString(release.AgentSHA) {
		return AgentRelease{}, errors.New("this panel release does not include a Linux Agent")
	}
	if release.BrokerSHA != "" && !sha256Pattern.MatchString(release.BrokerSHA) {
		release.BrokerSHA = ""
	}
	if !sha256Pattern.MatchString(release.ArmSHA) {
		release.ArmSHA, release.ArmBrokerSHA = "", ""
	}
	if release.ArmBrokerSHA != "" && !sha256Pattern.MatchString(release.ArmBrokerSHA) {
		release.ArmBrokerSHA = ""
	}
	return release, nil
}

// AgentVersions lists every host with its Agent version and whether it can
// be upgraded to the panel's version.
func (s *Service) AgentVersions(ctx context.Context) ([]AgentVersionRow, AgentRelease, error) {
	release, releaseErr := s.release()
	rows := []AgentVersionRow{}
	running, latest := map[string]*Job{}, map[string]Job{}
	if jobs, err := s.Store.Jobs(ctx, "", false, 300); err == nil {
		for index := range jobs {
			job := jobs[index]
			if job.Tool != agentUpgradeTool {
				continue
			}
			if job.Status == "running" && running[job.HostID] == nil {
				running[job.HostID] = &jobs[index]
			}
			if _, seen := latest[job.HostID]; !seen {
				latest[job.HostID] = job
			}
		}
	}
	for _, host := range s.hostsList(ctx) {
		row := AgentVersionRow{HostID: host.ID, Name: host.Name, Mode: host.Mode}
		switch {
		case host.Mode != "agent":
			row.Reason = "SSH 直连主机没有 Agent / Direct SSH hosts have no Agent"
		case s.Agent == nil:
			row.Reason = "Agent 信息不可用 / Agent details are unavailable"
		default:
			info, err := s.Agent(ctx, host.ID)
			if err != nil {
				row.Reason = "尚未注册 Agent / No Agent registered yet"
				break
			}
			row.Version, row.Status, row.ClockSkewSeconds = info.Version, info.Status, int64(info.ClockSkew.Seconds())
			switch {
			case releaseErr != nil:
				row.Reason = releaseErr.Error()
			case info.Version == release.Version:
				row.Reason = "已是最新 / Up to date"
			case sameAgentCode(info.Version, release.Version):
				row.Reason = "与面板版本的 Agent 代码相同，无需升级 / Same Agent code as the panel; no upgrade needed"
			case info.Status != "online":
				row.Reason = "Agent 离线 / Agent offline"
			case strings.Contains(strings.ToLower(host.OS), "windows") && (s.WindowsUpgrade == nil || !sha256Pattern.MatchString(release.WindowsSHA)):
				row.Reason = "本版本面板未包含 Windows Agent / This panel release has no Windows Agent"
			default:
				row.Upgradable = true
			}
		}
		row.Job = running[host.ID]
		if job, ok := latest[host.ID]; ok && row.Upgradable && row.Job == nil && (job.Status == "failed" || job.Status == "cancelled") {
			at := job.StartedAt
			if job.FinishedAt != nil {
				at = *job.FinishedAt
			}
			row.LastFailure = &UpgradeFailure{At: at, Error: job.Error, Unchanged: strings.Contains(job.Error, strings.TrimPrefix(upgradeUnchangedNote, "，"))}
		}
		rows = append(rows, row)
	}
	return rows, release, nil
}

// StartAgentUpgrade checks the host and starts the upgrade job.
func (s *Service) StartAgentUpgrade(ctx context.Context, hostID, by string) (Job, error) {
	release, err := s.release()
	if err != nil {
		return Job{}, err
	}
	var host *HostRef
	for _, item := range s.hostsList(ctx) {
		if item.ID == hostID {
			item := item
			host = &item
		}
	}
	if host == nil || !host.Enabled {
		return Job{}, fmt.Errorf("%w: unknown or disabled host", ErrInvalid)
	}
	if host.Mode != "agent" || s.Agent == nil {
		return Job{}, fmt.Errorf("%w: only Agent hosts can be upgraded", ErrInvalid)
	}
	windows := strings.Contains(strings.ToLower(host.OS), "windows")
	if windows && (s.WindowsUpgrade == nil || !sha256Pattern.MatchString(release.WindowsSHA)) {
		return Job{}, fmt.Errorf("%w: this panel release carries no Windows Agent", ErrInvalid)
	}
	info, err := s.Agent(ctx, hostID)
	if err != nil {
		return Job{}, fmt.Errorf("%w: the host has no registered Agent", ErrInvalid)
	}
	if info.Version == release.Version || sameAgentCode(info.Version, release.Version) {
		return Job{}, ErrAgentCurrent
	}
	if info.Status != "online" {
		return Job{}, ErrAgentOffline
	}
	if !agentIDPattern.MatchString(info.AgentID) {
		return Job{}, fmt.Errorf("%w: unexpected Agent id", ErrInvalid)
	}
	running, err := s.Store.Jobs(ctx, hostID, true, 20)
	if err != nil {
		return Job{}, err
	}
	for _, job := range running {
		if job.Tool == agentUpgradeTool {
			return Job{}, ErrBusy
		}
	}
	job := Job{ID: "sec-" + newID(), HostID: hostID, Tool: agentUpgradeTool, Scope: release.Version, Status: "running", StartedBy: by, StartedAt: s.now()}
	if windows {
		// The Agent starts a detached worker on the host; the job finishes
		// when a heartbeat reports the new version.
		if err := s.WindowsUpgrade(ctx, hostID, release.WindowsSHA); err != nil {
			return Job{}, err
		}
	} else if err := s.startJob(ctx, hostID, job.ID, agentUpgradeBody(info.AgentID, release)); err != nil {
		return Job{}, err
	}
	if err := s.Store.InsertJob(ctx, job); err != nil {
		return job, err
	}
	if s.ChangeWindow != nil {
		s.ChangeWindow(hostID, "Agent 升级", true)
	}
	return job, nil
}

func (s *Service) windowsHost(ctx context.Context, hostID string) bool {
	for _, host := range s.hostsList(ctx) {
		if host.ID == hostID {
			return strings.Contains(strings.ToLower(host.OS), "windows")
		}
	}
	return false
}

// agentUpgradeBody writes the worker and starts it in a transient unit. The
// job itself ends right away; the panel follows the worker's own files.
func agentUpgradeBody(agentID string, release AgentRelease) string {
	return `W="$D/$J.worker"
cat > "$W" <<'SPAU_WORKER'
` + agentUpgradeWorker + `SPAU_WORKER
chmod 700 "$W"
rm -f "$D/$J.rc" "$D/$J.msg" "$D/$J.log"
if command -v systemd-run >/dev/null 2>&1; then
  # A failed earlier worker stays listed as a failed unit; clear it, and let
  # systemd collect this one when it ends (--collect needs systemd 236+).
  systemctl reset-failed 'server-panel-agent-upgrade-*' >/dev/null 2>&1
  C=""; systemd-run --help 2>&1 | grep -q -- --collect && C=--collect
  systemd-run $C --unit="server-panel-agent-upgrade-$J" --description="Server Panel Agent upgrade" /bin/sh "$W" "$D" "$J" ` + shellQuote(agentID) + ` ` + shellQuote(release.Version) + ` ` + shellQuote(release.AgentSHA) + ` ` + shellQuote(release.BrokerSHA) + ` ` + shellQuote(release.ArmSHA) + ` ` + shellQuote(release.ArmBrokerSHA) + ` >/dev/null 2>&1 || { echo "systemd-run failed"; exit 97; }
else
  nohup setsid /bin/sh "$W" "$D" "$J" ` + shellQuote(agentID) + ` ` + shellQuote(release.Version) + ` ` + shellQuote(release.AgentSHA) + ` ` + shellQuote(release.BrokerSHA) + ` ` + shellQuote(release.ArmSHA) + ` ` + shellQuote(release.ArmBrokerSHA) + ` >/dev/null 2>&1 &
fi
echo dispatched
`
}

const agentUpgradeWorker = `D=$1; J=$2; AGENT_ID=$3; TARGET=$4; SHA=$5; BSHA=$6; ASHA=${7:-}; ABSHA=${8:-}
R="$D/$J"; LOG="$R.log"
log() { printf '%s %s\n' "$(date '+%H:%M:%S')" "$*" >> "$LOG"; }
finish() { printf '%s\n' "$2" > "$R.msg"; log "$2"; printf '%s\n' "$1" > "$R.rc"; exit "$1"; }
BIN=""
BROKER=/usr/local/sbin/server-panel-docker-broker
DRILL=/etc/server-panel-agent-upgrade.drill
command -v systemctl >/dev/null 2>&1 || finish 11 "主机没有 systemd，未做任何改动 / The host has no systemd; nothing was changed"
command -v sha256sum >/dev/null 2>&1 || finish 11 "主机没有 sha256sum，未做任何改动 / The host has no sha256sum; nothing was changed"
# The build for this machine's architecture.
SFX=""
case "$(uname -m)" in
  x86_64|amd64) ;;
  aarch64|arm64) SFX=-arm64; SHA=$ASHA; BSHA=$ABSHA
    [ -n "$SHA" ] || finish 15 "面板版本不含 arm64 Agent，未做任何改动 / This panel release has no arm64 Agent; nothing was changed";;
  *) finish 15 "面板没有为 $(uname -m) 打包 Agent，未做任何改动 / The panel packages no Agent for $(uname -m); nothing was changed";;
esac
# Any Agent binary under /usr/local/libexec counts (the standard
# server-panel-v8 directory, or a versioned one from a manual install); the
# one to upgrade is the binary of the unit whose config holds this Agent's ID.
ALL_UNITS=""; UNITS=""; BROKER_UNITS=""; CONFIGS=""; OUR_UNIT=""; URL=""
for u in $(systemctl list-units --type=service --all --no-legend 'server-panel*' 2>/dev/null | awk '{for(i=1;i<=NF;i++) if ($i ~ /\.service$/) {print $i; break}}'); do
  exec_line=$(systemctl show -p ExecStart "$u" 2>/dev/null)
  case "$exec_line" in
    *"path=$BROKER ;"*) systemctl is-active --quiet "$u" && BROKER_UNITS="$BROKER_UNITS $u"; continue;;
  esac
  path=$(printf '%s' "$exec_line" | sed -n 's/.*path=\([^ ;]*\) ;.*/\1/p')
  case "$path" in /usr/local/libexec/*/server-panel-agent) ;; *) continue;; esac
  systemctl is-active --quiet "$u" || continue
  ALL_UNITS="$ALL_UNITS $u"
  cfg=$(printf '%s' "$exec_line" | sed -n 's/.*--config \([^ ;]*\).*/\1/p')
  [ -n "$cfg" ] && [ -f "$cfg" ] || continue
  id=$(sed -n 's/.*"agentId"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$cfg" | head -n 1)
  if [ "$id" = "$AGENT_ID" ]; then
    OUR_UNIT=$u
    BIN=$path
    URL=$(sed -n 's/.*"panelUrl"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$cfg" | head -n 1)
  fi
done
[ -n "$ALL_UNITS" ] || finish 12 "没有找到正在运行该 Agent 的服务，未做任何改动 / No service runs this Agent; nothing was changed"
[ -n "$OUR_UNIT" ] || finish 13 "没有找到与面板记录一致的 Agent 配置，未做任何改动 / No Agent configuration matches the panel record; nothing was changed"
[ -x "$BIN" ] && [ ! -L "$BIN" ] || finish 10 "Agent 程序（$BIN）不是普通可执行文件，请用主机页面的安装命令重新安装，未做任何改动 / The Agent program ($BIN) is not a plain executable; reinstall it with the install command on the host page. Nothing was changed"
# Only the services running this same binary are restarted; an Agent of
# another panel on the host keeps its own binary and keeps running.
for u in $ALL_UNITS; do
  exec_line=$(systemctl show -p ExecStart "$u" 2>/dev/null)
  case "$exec_line" in *"path=$BIN ;"*) ;; *) continue;; esac
  UNITS="$UNITS $u"
  cfg=$(printf '%s' "$exec_line" | sed -n 's/.*--config \([^ ;]*\).*/\1/p')
  [ -n "$cfg" ] && [ -f "$cfg" ] && CONFIGS="$CONFIGS $cfg"
done
case "$URL" in http://*|https://*) ;; *) finish 13 "Agent 配置里的面板地址无效，未做任何改动 / The panel address in the Agent configuration is not valid; nothing was changed";; esac
URL=${URL%/}
log "运行该 Agent 的服务：$UNITS（连接本面板：$OUR_UNIT）"
avail=$(df -Pk "$D" | awk 'NR==2 {print $4}')
[ "${avail:-0}" -gt 204800 ] || finish 14 "磁盘空间不足（需要至少 200 MB），未做任何改动 / Not enough disk space (200 MB needed); nothing was changed"
# Downloads are checked against the panel's SHA-256 below, so the panel's own
# (possibly self-signed) HTTPS certificate is accepted here.
fetch() {
  if command -v curl >/dev/null 2>&1; then curl -fsSk --retry 2 --connect-timeout 15 -m 600 "$URL/agent/linux/$1" -o "$2"
  else wget -q --no-check-certificate -T 600 -O "$2" "$URL/agent/linux/$1"; fi
}
log "从 $URL 下载 $TARGET"
fetch "server-panel-agent$SFX" "$R.bin" || finish 20 "无法从面板（$URL）下载新版本，未做任何改动 / Could not download the new version from the panel ($URL); nothing was changed"
[ "$(sha256sum "$R.bin" | cut -d ' ' -f 1)" = "$SHA" ] || finish 21 "下载文件的 SHA-256 与面板不一致，未做任何改动 / The download does not match the panel SHA-256; nothing was changed"
chmod 0755 "$R.bin"
got=$("$R.bin" version 2>/dev/null | head -n 1)
[ "$got" = "$TARGET" ] || finish 22 "新版本自检失败（报告版本：${got:-无}），未做任何改动 / The new version failed its self-check (reported: ${got:-none}); nothing was changed"
for cfg in $CONFIGS; do
  "$R.bin" check-config --config "$cfg" >/dev/null 2>&1 || finish 23 "新版本无法读取配置 $cfg，未做任何改动 / The new version cannot read the configuration $cfg; nothing was changed"
done
DO_BROKER=""
if [ -n "$BSHA" ] && [ -n "$BROKER_UNITS" ] && [ -x "$BROKER" ]; then
  if fetch "server-panel-docker-broker$SFX" "$R.broker" && [ "$(sha256sum "$R.broker" | cut -d ' ' -f 1)" = "$BSHA" ]; then
    DO_BROKER=1
  else
    log "Docker broker 下载或校验失败，本次只升级 Agent"
  fi
fi
cp -p "$BIN" "$R.prev" || finish 30 "无法备份旧版本，未做任何改动 / Could not back up the old version; nothing was changed"
[ -z "$DO_BROKER" ] || cp -p "$BROKER" "$R.prev-broker" || finish 30 "无法备份旧 Docker broker，未做任何改动 / Could not back up the old Docker broker; nothing was changed"
install -o root -g root -m 0755 "$R.bin" "$BIN.new" && mv -f "$BIN.new" "$BIN" || finish 31 "替换 Agent 失败，未重启服务 / Replacing the Agent failed; services were not restarted"
if [ -n "$DO_BROKER" ]; then
  install -o root -g root -m 0755 "$R.broker" "$BROKER.new" && mv -f "$BROKER.new" "$BROKER" || DO_BROKER=""
fi
restore() {
  install -o root -g root -m 0755 "$R.prev" "$BIN.new" && mv -f "$BIN.new" "$BIN"
  # The previous Agent may not send watchdog beats: drop the watchdog this
  # run added, or systemd would kill the restored Agent every five minutes.
  if [ -n "$WATCHDOG_ADDED" ]; then
    for u in $WATCHDOG_ADDED; do rm -f "/etc/systemd/system/$u.d/63-watchdog.conf"; done
    systemctl daemon-reload
  fi
  [ -z "$DO_BROKER" ] || { install -o root -g root -m 0755 "$R.prev-broker" "$BROKER.new" && mv -f "$BROKER.new" "$BROKER"; }
  systemctl restart $BROKER_UNITS_DONE $UNITS
}
BROKER_UNITS_DONE=""
[ -z "$DO_BROKER" ] || BROKER_UNITS_DONE=$BROKER_UNITS
# Agents installed before the journal drop-in get it now, so they can read
# error logs; hosts without the systemd-journal group are left as they are.
if getent group systemd-journal >/dev/null 2>&1; then
  for u in $UNITS; do
    [ -f "/etc/systemd/system/$u.d/50-journal.conf" ] && continue
    mkdir -p "/etc/systemd/system/$u.d" && printf '[Service]\nSupplementaryGroups=systemd-journal\n' > "/etc/systemd/system/$u.d/50-journal.conf" && log "$u 加入 systemd-journal 组以读取系统日志"
  done
  systemctl daemon-reload
fi
# The Agent is the way in when a host is short of memory.
for u in $UNITS; do
  case "$u" in *broker*) continue ;; esac
  [ -f "/etc/systemd/system/$u.d/61-oom.conf" ] && continue
  mkdir -p "/etc/systemd/system/$u.d" && printf '[Service]\nOOMScoreAdjust=-500\n' > "/etc/systemd/system/$u.d/61-oom.conf" && systemctl daemon-reload
done
# Agents installed before the state directory get one: without it the command
# ledger, audit and operational logs and the black box have nowhere to write.
for u in $UNITS; do
  case "$u" in *broker*) continue ;; esac
  case "$(systemctl show -p Environment "$u" 2>/dev/null)" in *SERVER_PANEL_AGENT_STATE_DIR=*) continue ;; esac
  s="/var/lib/${u%.service}"
  owner=$(systemctl show -p User "$u" 2>/dev/null | sed -n 's/^User=//p')
  [ ! -L "$s" ] && install -d -o "${owner:-root}" -g "$(id -gn "${owner:-root}")" -m 0700 "$s" || { log "$u 的状态目录 $s 无法创建，审计日志不会上报"; continue; }
  mkdir -p "/etc/systemd/system/$u.d" && printf '[Service]\nEnvironment=SERVER_PANEL_AGENT_STATE_DIR=%s\nReadWriteDirectories=%s\n' "$s" "$s" > "/etc/systemd/system/$u.d/62-state.conf" && systemctl daemon-reload && log "$u 使用状态目录 $s"
done
# Agents installed before the watchdog get it now: the Agent beats while its
# report loop turns, and systemd restarts one whose loop is stuck. Only the
# units that run the Agent itself; a unit that already sets a watchdog keeps it.
WATCHDOG_ADDED=""
for u in $UNITS; do
  case "$(systemctl show -p ExecStart "$u" 2>/dev/null)" in *"argv[]=$BIN run "*) ;; *) continue ;; esac
  systemctl cat "$u" 2>/dev/null | grep -q '^WatchdogSec=' && continue
  mkdir -p "/etc/systemd/system/$u.d" && printf '[Service]\nNotifyAccess=main\nWatchdogSec=300\n' > "/etc/systemd/system/$u.d/63-watchdog.conf" && WATCHDOG_ADDED="$WATCHDOG_ADDED $u" && log "$u 启用看门狗：Agent 卡住时自动重启"
done
[ -z "$WATCHDOG_ADDED" ] || systemctl daemon-reload
# Brokers installed before root command execution get the same unit settings.
for u in $UNITS; do
  case "$u" in *software-broker*)
    [ -f "/etc/systemd/system/$u.d/60-root.conf" ] && continue
    mkdir -p "/etc/systemd/system/$u.d" && printf '[Service]\nNoNewPrivileges=false\nKillMode=process\nPrivateTmp=false\nProtectHome=false\n' > "/etc/systemd/system/$u.d/60-root.conf" && systemctl daemon-reload && log "$u 已允许完整 root 权限"
  esac
done
since=$(date '+%Y-%m-%d %H:%M:%S')
log "重启服务"
systemctl restart $BROKER_UNITS_DONE $UNITS || { restore; finish 40 "服务重启失败，已恢复旧版本 / Restarting the services failed; the old version was restored"; }
ok=""; i=0
while [ $i -lt 75 ]; do
  sleep 2; i=$((i + 1))
  up=1
  for u in $BROKER_UNITS_DONE $UNITS; do systemctl is-active --quiet "$u" || up=""; done
  [ -n "$up" ] || continue
  if command -v journalctl >/dev/null 2>&1; then
    journalctl -u "$OUR_UNIT" --since "$since" --no-pager 2>/dev/null | grep -q 'agent tunnel status: connected' && { ok=1; break; }
  elif [ $i -ge 15 ]; then
    ok=1; break
  fi
done
if [ -z "$ok" ]; then
  log "新版本在 150 秒内没有连上面板，恢复旧版本"
  restore
  finish 41 "新版本启动后没有连上面板，已自动恢复旧版本 / The new version did not reach the panel after starting; the old version was restored"
fi
# Rollback drill: root can touch this file to rehearse the rollback once.
# The new version is installed, started and seen connected, then the
# previous one is restored exactly as after a failed start.
if [ -f "$DRILL" ]; then
  rm -f "$DRILL"
  log "回滚演练：新版本已连上面板，现在恢复旧版本"
  restore
  finish 42 "回滚演练完成：新版本启动并连上面板后，已恢复旧版本 / Rollback drill done: the new version started and reached the panel, then the old version was restored"
fi
rm -f "$R.bin" "$R.broker"
finish 0 "已升级到 $TARGET（重启：$(echo $BROKER_UNITS_DONE $UNITS)） / Upgraded to $TARGET (restarted: $(echo $BROKER_UNITS_DONE $UNITS))"
`

func agentUpgradePollScript(job string) (string, error) {
	if !jobIDPattern.MatchString(job) {
		return "", ErrInvalid
	}
	return asRoot(`D=` + workDir + `; R="$D/` + job + `"
if [ -f "$R.rc" ]; then echo "__RC__ $(cat "$R.rc")"; echo "__MSG__ $(head -n 1 "$R.msg" 2>/dev/null)"; tail -n 20 "$R.log" 2>/dev/null
elif [ -f "$R.worker" ]; then echo __RUNNING__; tail -n 3 "$R.log" 2>/dev/null
else echo __UNKNOWN__; fi`), nil
}

type agentUpgradePoll struct {
	State   string // running | finished | unknown
	Code    int
	Message string
	Log     string
}

func parseAgentUpgradePoll(output string) agentUpgradePoll {
	output = strings.ReplaceAll(output, "\r", "")
	switch {
	case strings.Contains(output, "__UNKNOWN__"):
		return agentUpgradePoll{State: "unknown"}
	case strings.Contains(output, "__RUNNING__"):
		return agentUpgradePoll{State: "running", Log: strings.TrimSpace(output[strings.Index(output, "__RUNNING__")+len("__RUNNING__"):])}
	}
	index := strings.Index(output, "__RC__ ")
	if index < 0 {
		return agentUpgradePoll{State: "unknown"}
	}
	poll := agentUpgradePoll{State: "finished", Code: -1}
	for _, line := range strings.Split(output[index:], "\n") {
		switch {
		case strings.HasPrefix(line, "__RC__ "):
			if code, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "__RC__ "))); err == nil {
				poll.Code = code
			}
		case strings.HasPrefix(line, "__MSG__ "):
			poll.Message = strings.TrimSpace(strings.TrimPrefix(line, "__MSG__ "))
		default:
			poll.Log += line + "\n"
		}
	}
	poll.Log = strings.TrimSpace(poll.Log)
	return poll
}

const (
	agentUpgradeMax       = 20 * time.Minute
	agentHeartbeatTimeout = 10 * time.Minute
)

// windowsUpgradeProblem reads what the upgrade worker left on the host: why it
// gave up, or that it put the previous Agent back. Empty while it is running
// or the Agent does not answer.
func (s *Service) windowsUpgradeProblem(ctx context.Context, hostID string) string {
	if s.WindowsRunner == nil || s.AgentRelease == nil || s.agentOffline(ctx, hostID) {
		return ""
	}
	output, err := s.WindowsRunner(cmdledger.WithRoutine(ctx, true), hostID, operations.WindowsAgentUpgradeStatus, 20*time.Second)
	if err != nil {
		return ""
	}
	_, line, found := strings.Cut(output, "__UPGRADE__")
	fields := strings.SplitN(strings.TrimSpace(line), "|", 3)
	if !found || len(fields) != 3 || !strings.EqualFold(fields[1], s.AgentRelease().WindowsSHA) {
		return ""
	}
	why := clip(strings.Join(strings.Fields(fields[2]), " "), 200)
	switch fields[0] {
	case "failed":
		return "升级没有完成：" + why + " / The upgrade did not finish: " + why
	case "restored":
		return "新版本没能运行，已自动恢复原来的版本：" + why + " / The new version did not run; the previous one was restored: " + why
	}
	return ""
}

// pollAgentUpgrade follows the worker on the host. While the Agent
// restarts the host cannot be reached; that is expected and only the
// overall deadline ends the job.
func (s *Service) pollAgentUpgrade(ctx context.Context, job Job, now time.Time) {
	if s.ChangeWindow != nil {
		defer func() {
			if current, err := s.Store.Job(ctx, job.ID); err == nil && current.Status != "running" {
				s.ChangeWindow(job.HostID, "Agent 升级", false)
			}
		}()
	}
	if s.windowsHost(ctx, job.HostID) {
		if s.Agent != nil {
			if info, err := s.Agent(ctx, job.HostID); err == nil && info.Version == job.Scope {
				_ = s.Store.FinishJob(ctx, job.ID, "done", nil, "已升级到 "+job.Scope+" / Upgraded to "+job.Scope, now)
				return
			}
		}
		// An Agent that still answers with the old version can say why.
		if reason := s.windowsUpgradeProblem(ctx, job.HostID); reason != "" {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, reason, now)
			return
		}
		if now.Sub(job.StartedAt) > agentHeartbeatTimeout {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "10 分钟内没有收到新版本 Agent 的心跳；主机上的记录见 %ProgramData%\\ServerPanel\\Agent\\agent-upgrade.log / No heartbeat from the new Agent within 10 minutes; the host's log is %ProgramData%\\ServerPanel\\Agent\\agent-upgrade.log", now)
		}
		return
	}
	script, err := agentUpgradePollScript(job.ID)
	if err != nil {
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, err.Error(), now)
		return
	}
	output, _, err := s.run(ctx, job.HostID, script, 30*time.Second)
	if err != nil {
		if now.Sub(job.StartedAt) > agentUpgradeMax {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "升级超时：20 分钟内无法连接主机读取结果，请检查 Agent 状态 / Upgrade timed out: the host could not be reached for 20 minutes; check the Agent", now)
		}
		return
	}
	poll := parseAgentUpgradePoll(output)
	switch {
	case poll.State == "unknown":
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "升级任务在主机上丢失（主机重启或文件被清理） / The upgrade was lost on the host (it restarted or the files were removed)", now)
	case poll.State == "running":
		if now.Sub(job.StartedAt) > agentUpgradeMax {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "升级超时（20 分钟） / Upgrade timed out: "+strings.Join(strings.Fields(clip(poll.Log, 300)), " "), now)
		}
	case poll.Code != 0:
		message := poll.Message
		if message == "" {
			message = fmt.Sprintf("升级失败（退出码 %d） / Upgrade failed (exit code %d)", poll.Code, poll.Code)
		}
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, message, now)
	default:
		// The host is done; the job succeeds once the panel sees the new
		// version in a heartbeat.
		if s.Agent != nil {
			if info, err := s.Agent(ctx, job.HostID); err == nil && info.Version == job.Scope {
				_ = s.Store.FinishJob(ctx, job.ID, "done", nil, poll.Message, now)
				return
			}
		}
		if now.Sub(job.StartedAt) > agentHeartbeatTimeout {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "主机端已升级，但面板 10 分钟内没有收到新版本的心跳 / The host upgraded, but no heartbeat from the new version reached the panel within 10 minutes", now)
		}
	}
}
