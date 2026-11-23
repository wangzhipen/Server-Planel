package aitools

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// config_restore undoes a config_edit: it puts back the backup that the edit
// made, or removes a file the edit created. A restore goes through the same
// path as an edit (backup of the current file, syntax check, optional reload,
// automatic rollback), so an undo can itself be undone.

var errRestoreBackup = errors.New("backup must be a config_edit backup of this file under " + editBackupRoot)

// restoreSource checks that backup is one config_edit wrote for file.
func restoreSource(file, backup string) (string, error) {
	backup = path.Clean(strings.TrimSpace(backup))
	root := editBackupRoot
	if strings.HasPrefix(backup, editBackupFallback+"/") {
		root = editBackupFallback
	}
	if !strings.HasPrefix(backup, root+"/") || !strings.HasSuffix(backup, file) || strings.Contains(backup, "..") {
		return "", errRestoreBackup
	}
	stamp := strings.TrimSuffix(strings.TrimPrefix(backup, root+"/"), file)
	if len(stamp) != len("20060102-150405") {
		return "", errRestoreBackup
	}
	if _, err := time.Parse("20060102-150405", stamp); err != nil {
		return "", errRestoreBackup
	}
	return backup, nil
}

// restoreCall turns a restore into the equivalent config_edit call whose
// content is the backup. The content is read on the host each time and never
// stored in the pending confirmation.
func (d *Deps) restoreCall(ctx context.Context, call ai.LocalCall) (ai.LocalCall, string, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return call, "", err
	}
	file, err := editablePath(arg(call.Arguments, "path"))
	if err != nil {
		return call, "", err
	}
	backup, err := restoreSource(file, arg(call.Arguments, "backup"))
	if err != nil {
		return call, "", err
	}
	state, err := d.Exec.ReadFile(ctx, d.user(call), hostID, backup)
	if err != nil {
		return call, "", err
	}
	if !state.Exists {
		return call, "", fmt.Errorf("the backup %s no longer exists", backup)
	}
	arguments := map[string]any{"hostId": hostID, "path": file, "content": string(state.Data), "check": arg(call.Arguments, "check"), "reload": arg(call.Arguments, "reload"), "reason": "撤销修改，恢复备份 " + backup}
	if expected := arg(call.Arguments, "expectedDigest"); expected != "" {
		arguments["expectedDigest"] = expected
	}
	return ai.LocalCall{UserID: call.UserID, Role: call.Role, HostID: call.HostID, Arguments: arguments}, backup, nil
}

func (d *Deps) prepareRestore(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	keep := map[string]any{}
	for key, value := range call.Arguments {
		keep[key] = value
	}
	if truthyArg(call.Arguments, "remove") {
		hostID, err := hostArg(call)
		if err != nil {
			return "", nil, err
		}
		file, err := editablePath(arg(call.Arguments, "path"))
		if err != nil {
			return "", nil, err
		}
		state, err := d.Exec.ReadFile(ctx, d.user(call), hostID, file)
		if err != nil {
			return "", nil, err
		}
		if !state.Exists {
			return "", nil, errors.New("the file no longer exists; nothing to undo")
		}
		keep["expectedDigest"] = state.Digest
		diff, _, removed := unifiedDiff(string(state.Data), "")
		return fmt.Sprintf("撤销新建：删除 %s（由 AI 新建，共 %d 行）\n\n%s", file, removed, maskSecrets(diff)), keep, nil
	}
	editCall, backup, err := d.restoreCall(ctx, call)
	if err != nil {
		return "", nil, err
	}
	summary, editArguments, err := d.prepareEdit(ctx, editCall)
	if err != nil {
		if errors.Is(err, errEditNoChange) {
			return "", nil, errors.New("the file already matches the backup; nothing to undo")
		}
		return "", nil, err
	}
	keep["expectedDigest"] = editArguments["expectedDigest"]
	summary = strings.Replace(summary, "修改文件：", "撤销修改：", 1)
	return summary + "\n\n恢复自备份：" + backup, keep, nil
}

func (d *Deps) configRestore(ctx context.Context, call ai.LocalCall) (any, error) {
	if truthyArg(call.Arguments, "remove") {
		hostID, err := hostArg(call)
		if err != nil {
			return nil, err
		}
		if err := hosts.RequireLevel(d.Hosts, d.user(call), hostID, hosts.LevelManage); err != nil {
			return nil, err
		}
		file, err := editablePath(arg(call.Arguments, "path"))
		if err != nil {
			return nil, err
		}
		state, err := d.Exec.ReadFile(ctx, d.user(call), hostID, file)
		if err != nil {
			return nil, err
		}
		if expected := arg(call.Arguments, "expectedDigest"); state.Exists && expected != "" && expected != state.Digest {
			return nil, errEditChanged
		}
		if state.Exists {
			out, err := d.Exec.Run(ctx, d.user(call), hostID, "rm -f -- '"+strings.ReplaceAll(file, "'", `'"'"'`)+"'", 30*time.Second)
			if err != nil || out.ExitCode != 0 {
				return nil, fmt.Errorf("could not remove %s: %s", file, truncate(strings.TrimSpace(out.Output), 300))
			}
		}
		audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.config_restore", HostID: hostID, Target: file, Outcome: "success", Message: "removed a file the AI created"})
		return map[string]any{"hostId": hostID, "path": file, "removed": true, "verified": true}, nil
	}
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if err := hosts.RequireLevel(d.Hosts, d.user(call), hostID, hosts.LevelOperate); err != nil {
		return nil, err
	}
	editCall, backup, err := d.restoreCall(ctx, call)
	if err != nil {
		return nil, err
	}
	result, err := d.configEdit(ctx, editCall)
	if err != nil {
		return nil, err
	}
	if out, ok := result.(map[string]any); ok {
		out["restoredFrom"] = backup
		if out["verified"] == true {
			audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.config_restore", HostID: arg(editCall.Arguments, "hostId"), Target: arg(editCall.Arguments, "path"), Outcome: "success", Message: "restored " + backup})
		}
	}
	return result, nil
}

func truthyArg(arguments map[string]any, key string) bool {
	switch value := arguments[key].(type) {
	case bool:
		return value
	case string:
		return value == "true" || value == "1"
	}
	return false
}

func (d *Deps) restoreTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "config_restore", ReadOnly: false, Risk: "L2",
		Description: "撤销 config_edit 做过的修改：用它当时生成的备份（结果里的 backup 路径）恢复文件；如果文件是 config_edit 新建的（created=true），用 remove=true 删除它。恢复同样会先备份当前文件、校验并可选重载服务，失败自动回滚。",
		Parameters: object(map[string]any{
			"hostId": str(hostIDHelp),
			"path":   str("被修改的文件的绝对路径"),
			"backup": str("config_edit 结果中的 backup 路径（恢复修改时必填）"),
			"remove": map[string]any{"type": "boolean", "description": "文件是 config_edit 新建的，撤销即删除它"},
			"check":  enum("校验方式，默认 auto", "auto", "nginx", "php-fpm", "apache", "sshd", "haproxy", "sudoers", "json", "none"),
			"reload": str("恢复后要重载的 systemd 服务名，可省略"),
		}, "path"),
		RiskFor: func(arguments map[string]any) string { return editRisk(arg(arguments, "path")) },
		Prepare: d.prepareRestore,
		Run:     d.configRestore,
	}
}
