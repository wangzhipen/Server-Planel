package aitools

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Background jobs run a long command (a big download, a build, a slow scan)
// detached on the host, so a chat turn is never held open by it. The output
// goes to a log file the model reads back with host_job_status.
const jobDir = "/var/tmp/server-panel-jobs"

var jobIDPattern = regexp.MustCompile(`^[a-f0-9]{16}$`)

func newJobID() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func jobArg(arguments map[string]any) (string, error) {
	id := strings.ToLower(arg(arguments, "jobId"))
	if !jobIDPattern.MatchString(id) {
		return "", errors.New("jobId is invalid")
	}
	return id, nil
}

func (d *Deps) jobTools(admin bool) []ai.LocalTool {
	if !d.definitions && (d.Exec == nil) {
		return nil
	}
	start := ai.LocalTool{
		Name: "host_job_start", ReadOnly: false, Risk: "L2",
		Description: "在主机后台运行一个耗时较长的命令（下载、编译、大目录扫描、批量处理等，超过 1 分钟的都用它），立即返回 jobId，不占用对话。之后用 host_job_status 查看进度和输出，必要时用 host_job_stop 停止。确认规则与 host_exec 相同：只读命令直接启动，其余需要用户确认。",
		Parameters: object(map[string]any{
			"hostId":     str(hostIDHelp),
			"command":    str("要在后台执行的命令（非交互式）"),
			"reason":     str("执行原因，展示给用户"),
			"maxMinutes": integer("最长运行分钟数，超时自动结束，默认 60，最大 720"),
		}, "command"),
		NeedsConfirm: func(arguments map[string]any) bool { return !hostexec.ReadOnly(arg(arguments, "command")) },
		RiskFor:      func(arguments map[string]any) string { return hostexec.CommandRisk(arg(arguments, "command")) },
		Summary: func(arguments map[string]any) string {
			return strings.Replace(execSummary(arguments), "执行命令：", "后台执行：", 1)
		},
		Prepare: func(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
			summary, _, err := d.previewCommand(ctx, call)
			return strings.Replace(summary, "执行命令：", "后台执行：", 1), nil, err
		},
		Run: d.jobStart,
	}
	status := ai.LocalTool{
		Name: "host_job_status", ReadOnly: true,
		Description: "查看 host_job_start 启动的后台任务：运行中/已结束及退出码、输出大小和最后若干行输出。预计很快结束的任务填 waitSeconds，等到结束或超时再返回，不要反复调用。",
		Parameters:  object(map[string]any{"hostId": str(hostIDHelp), "jobId": str("host_job_start 返回的 jobId"), "lines": integer("返回最后多少行输出，默认 60，最大 400"), "waitSeconds": integer("任务还在运行时最多等多少秒再返回，默认 0，最大 120")}, "jobId"),
		Run:         d.jobStatus,
	}
	tools := []ai.LocalTool{start, status}
	if admin {
		tools = append(tools, ai.LocalTool{
			Name: "host_job_stop", ReadOnly: false, Risk: "L2",
			Description:  "停止 host_job_start 启动的后台任务（结束它的整个进程组）。只能停止面板启动的任务。",
			Parameters:   object(map[string]any{"hostId": str(hostIDHelp), "jobId": str("要停止的 jobId")}, "jobId"),
			NeedsConfirm: func(map[string]any) bool { return false },
			Run:          d.jobStop,
		})
	}
	return tools
}

func (d *Deps) jobStart(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	command := arg(call.Arguments, "command")
	if command == "" || len(command) > 4000 {
		return nil, hostexec.ErrInvalid
	}
	readOnly := hostexec.ReadOnly(command)
	if !readOnly {
		if err := d.requireLevel(call, hostID, hosts.LevelManage); err != nil {
			return nil, err
		}
	}
	minutes := intArg(call.Arguments, "maxMinutes", 60, 1, 720)
	id := newJobID()
	// The job runs in its own session (setsid) so it outlives the shell that
	// started it; "timeout" bounds it when the host has coreutils' timeout.
	script := jobStartScript(jobDir, id, command, minutes)
	result, runErr := d.Exec.Run(ctx, d.user(call), hostID, script, 30*time.Second)
	started := runErr == nil && strings.Contains(result.Output, "STARTED")
	if d.Audit != nil && !readOnly {
		outcome := "success"
		if !started {
			outcome = "failed"
		}
		audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.host_job_start", HostID: hostID, Target: truncate(command, 200), Outcome: outcome, Message: "job " + id})
	}
	if runErr != nil {
		return nil, runErr
	}
	if !started {
		return nil, fmt.Errorf("the job did not start: %s", truncate(strings.TrimSpace(result.Output), 300))
	}
	return map[string]any{"hostId": hostID, "jobId": id, "status": "running", "maxMinutes": minutes, "note": "Started in the background. Check it later with host_job_status; do not wait in a loop."}, nil
}

func (d *Deps) jobStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	id, err := jobArg(call.Arguments)
	if err != nil {
		return nil, err
	}
	lines := intArg(call.Arguments, "lines", 60, 1, 400)
	wait := intArg(call.Arguments, "waitSeconds", 0, 0, 120)
	// Wait on the host. Opening an Agent or SSH command channel every
	// three seconds would read and transfer the same log up to 41 times.
	script := jobStatusScript(jobDir, id, lines, wait)
	result, err := d.Exec.Run(ctx, d.user(call), hostID, script, time.Duration(wait+30)*time.Second)
	if err != nil {
		return nil, err
	}
	if result.TimedOut {
		return nil, errors.New("读取后台任务状态超时，任务可能仍在运行，请勿重复启动")
	}
	header, output, _ := strings.Cut(result.Output, "---\n")
	out := map[string]any{"hostId": hostID, "jobId": id, "output": output}
	var started, now int64
	for _, line := range strings.Split(header, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "MISSING":
			return nil, errors.New("no such job on this host")
		case "RUNNING":
			out["status"] = "running"
		case "LOST":
			out["status"] = "lost"
			out["note"] = "The job is no longer running and left no exit code (the host may have rebooted or it was killed)."
		case "EXIT":
			code, _ := strconv.Atoi(strings.TrimSpace(value))
			out["status"], out["exitCode"] = "finished", code
			if code == 124 {
				out["note"] = "Stopped by its time limit."
			}
		case "STARTED":
			started, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		case "NOW":
			now, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		case "SIZE":
			size, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			out["outputBytes"] = size
		}
	}
	if started > 0 && now >= started {
		out["elapsedSeconds"] = now - started
	}
	return out, nil
}

func (d *Deps) jobStop(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	id, err := jobArg(call.Arguments)
	if err != nil {
		return nil, err
	}
	if err := d.requireLevel(call, hostID, hosts.LevelManage); err != nil {
		return nil, err
	}
	script := jobStopScript(jobDir, id)
	result, err := d.Exec.Run(ctx, d.user(call), hostID, script, 30*time.Second)
	if err != nil {
		return nil, err
	}
	state := strings.TrimSpace(result.Output)
	switch {
	case strings.Contains(state, "MISSING"):
		return nil, errors.New("no such job on this host")
	case strings.Contains(state, "FINISHED"):
		return map[string]any{"hostId": hostID, "jobId": id, "status": "finished", "note": "The job had already finished."}, nil
	}
	audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.host_job_stop", HostID: hostID, Target: id, Outcome: "success"})
	return map[string]any{"hostId": hostID, "jobId": id, "status": "stopped"}, nil
}

func jobStartScript(dir, id, command string, minutes int) string {
	return fmt.Sprintf(`set -e
d=%[1]s; id=%[2]s
mkdir -p "$d"; chmod 700 "$d"
find "$d" -type f -mtime +7 -delete 2>/dev/null || true
printf %%s '%[3]s' | base64 -d > "$d/$id.sh"
limit=""; command -v timeout >/dev/null 2>&1 && limit="timeout %[4]dm"
detach=""; command -v setsid >/dev/null 2>&1 && detach="setsid"
$detach nohup sh -c '$1 sh "$0.sh" > "$0.log" 2>&1; echo $? > "$0.exit"' "$d/$id" "$limit" > /dev/null 2>&1 < /dev/null &
echo $! > "$d/$id.pid"
date +%%s > "$d/$id.started"
echo STARTED`, dir, id, base64.StdEncoding.EncodeToString([]byte(command)), minutes)
}

func jobStatusScript(dir, id string, lines, waitSeconds int) string {
	return fmt.Sprintf(`d=%s; id=%s
[ -f "$d/$id.sh" ] || { echo MISSING; exit 0; }
pid=$(cat "$d/$id.pid" 2>/dev/null)
left=%d
while [ "$left" -gt 0 ] && [ ! -f "$d/$id.exit" ] && kill -0 "$pid" 2>/dev/null; do
  delay=3
  [ "$left" -ge 3 ] || delay=$left
  sleep "$delay" || break
  left=$((left-delay))
done
if [ -f "$d/$id.exit" ]; then echo "EXIT $(cat "$d/$id.exit")"
elif kill -0 "$pid" 2>/dev/null; then echo RUNNING
else echo LOST; fi
echo "STARTED $(cat "$d/$id.started" 2>/dev/null)"
echo "NOW $(date +%%s)"
if [ -f "$d/$id.log" ]; then echo "SIZE $(wc -c < "$d/$id.log")"; else echo "SIZE 0"; fi
echo ---
tail -n %d "$d/$id.log" 2>/dev/null
true`, dir, id, waitSeconds, lines)
}

func jobStopScript(dir, id string) string {
	return fmt.Sprintf(`d=%s; id=%s
[ -f "$d/$id.pid" ] || { echo MISSING; exit 0; }
[ -f "$d/$id.exit" ] && { echo FINISHED; exit 0; }
pid=$(cat "$d/$id.pid")
kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null
sleep 1
kill -0 "$pid" 2>/dev/null && { kill -KILL -- "-$pid" 2>/dev/null || kill -KILL "$pid" 2>/dev/null; }
[ -f "$d/$id.exit" ] || echo 143 > "$d/$id.exit"
echo STOPPED`, dir, id)
}
