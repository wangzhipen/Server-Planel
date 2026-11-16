package aitools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// recent_changes answers "what changed before this broke": the panel's own
// audit trail for the host (who changed what through the panel or the AI)
// next to what the host itself recorded (edited config files, package
// installs, service starts and stops, logins, the last boot).

// changesScript only reads; %[1]d is the window in minutes.
const changesScript = `n=%[1]d
echo "== boot"; uptime -s 2>/dev/null || uptime
echo "== config files"
find /etc /usr/lib/systemd/system /lib/systemd/system -xdev -type f -mmin -$n 2>/dev/null | head -n 60 | while IFS= read -r f; do echo "$(date -r "$f" '+%%F %%T' 2>/dev/null) $f"; done | sort -r | head -n 40
echo "== packages"
if [ -r /var/log/dpkg.log ]; then s=$(date -d "$n min ago" '+%%F %%T' 2>/dev/null); awk -v s="$s" '($3=="install"||$3=="upgrade"||$3=="remove"||$3=="purge") && ($1" "$2)>=s {print $1, $2, $3, $4, $6}' /var/log/dpkg.log | tail -n 40; fi
if command -v rpm >/dev/null 2>&1; then now=$(date +%%s); rpm -qa --qf '%%{INSTALLTIME} %%{NAME}-%%{VERSION}-%%{RELEASE}\n' 2>/dev/null | awk -v c=$((now-n*60)) '$1>=c' | sort -rn | head -n 40 | while read t p; do echo "$(date -d @$t '+%%F %%T' 2>/dev/null) $p"; done; fi
echo "== services"
journalctl _PID=1 --since "$n min ago" -o short-iso --no-pager -q 2>/dev/null | grep -E 'Started|Stopped|Reloaded|Failed|failed|Main process exited|Scheduled restart' | tail -n 40
echo "== logins"
last -n 15 -F 2>/dev/null | grep -v '^$' | head -n 15
true`

func (d *Deps) changeTools() []ai.LocalTool {
	if !d.definitions && (d.Exec == nil) {
		return nil
	}
	return []ai.LocalTool{{
		Name: "recent_changes", ReadOnly: true,
		Description: "列出主机最近一段时间内发生的变更，用于判断故障是否由变更引起：面板审计日志里对这台主机的操作（含 AI 执行的操作），以及主机上被修改的配置文件、软件包安装/升级/卸载、服务启停与失败、登录记录和最近一次开机时间。排查\"之前好好的，突然不行了\"类问题时优先调用。",
		Parameters:  object(map[string]any{"hostId": str(hostIDHelp), "hours": integer("回看多少小时，默认 24，最大 168")}),
		Run:         d.recentChanges,
	}}
}

// Audit actions that only read are not changes.
var readOnlyAuditWords = []string{".read", ".list", ".get", ".view", ".download", ".search", ".test", "login", "logout", "session", ".stream", ".status"}

func changeAction(action string) bool {
	action = strings.ToLower(action)
	if action == "" || action == "api.v8.request" {
		return false
	}
	for _, word := range readOnlyAuditWords {
		if strings.Contains(action, word) {
			return false
		}
	}
	return true
}

func (d *Deps) recentChanges(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	hours := intArg(call.Arguments, "hours", 24, 1, 168)
	since := time.Now().Add(-time.Duration(hours) * time.Hour)
	out := map[string]any{"hostId": hostID, "hours": hours, "since": since.UTC().Format(time.RFC3339)}

	// What the Agent recorded, each change tagged with who made it, comes
	// first: it says panel, system or outside the panel without guessing.
	if d.StoredChanges != nil {
		if rows, err := d.StoredChanges(ctx, call.UserID, call.Role, hostID, since); err == nil {
			out["recordedChanges"] = rows
			out["recordedNote"] = "source: panel = made through the panel (auditId), system = automatic updates or certificate renewal, outside = made directly on the host; ackState says whether someone owned it."
		} else {
			out["recordedChangesError"] = err.Error()
		}
	}

	// The audit trail names users, so it is for administrators only.
	if d.Audit != nil && strings.EqualFold(call.Role, "admin") {
		items, err := d.Audit.List(ctx, audit.Filter{HostID: hostID, ExcludeAction: "api.v8.request", Limit: 500})
		if err == nil {
			rows := []map[string]any{}
			for _, item := range items {
				if item.CreatedAt.Before(since) || !changeAction(item.Action) {
					continue
				}
				rows = append(rows, map[string]any{"at": item.CreatedAt.UTC().Format(time.RFC3339), "user": item.Username, "action": item.Action, "target": truncate(item.Target, 160), "outcome": item.Outcome, "message": truncate(item.Message, 160)})
				if len(rows) == 60 {
					break
				}
			}
			out["panelChanges"] = rows
		} else {
			out["panelChangesError"] = "audit log unavailable"
		}
	}

	result, err := d.Exec.Run(ctx, d.user(call), hostID, fmt.Sprintf(changesScript, hours*60), 45*time.Second)
	if err != nil {
		out["hostChangesError"] = err.Error()
		return out, nil
	}
	out["hostChanges"] = result.Output
	out["note"] = "Times on the host are in the host's local time zone; panel times are UTC. Match a symptom's start time against changes shortly before it."
	return out, nil
}
