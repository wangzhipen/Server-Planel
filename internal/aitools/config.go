package aitools

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

// Configuration edits are the AI's way to change a file: the confirmation
// card shows a diff, the original is backed up, the result is checked with
// the service's own validator and rolled back automatically when the check
// or the reload fails.

const editBackupRoot = "/var/backups/server-panel/ai-edits"

// editBackupFallback holds backups when the account the edits run as cannot
// write under /var/backups (an Agent or SSH login that is not root): a file
// it may edit must not be refused just for want of a backup directory.
const editBackupFallback = "/tmp/server-panel-ai-edits"

var (
	errEditPath     = errors.New("path must be an absolute file path")
	errEditRefused  = errors.New("this file cannot be read or edited by the AI (keys, password hashes and kernel/device paths are excluded)")
	errEditNothing  = errors.New("give either edits (old/new pairs) or content")
	errEditChanged  = errors.New("the file changed after the confirmation was created; read it again and propose the edit anew")
	errEditNoChange = errors.New("the edit does not change the file")
	secretLine      = regexp.MustCompile(`(?i)((?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth[_-]?pass|requirepass|masterauth)["']?(?:\s*[=:]\s*|\s+)["']?)([^\s"';#]+)`)
)

const secretMask = "******"

// maskSecrets hides values that look like credentials, so a configuration
// can be shown to the model and the operator without leaking them.
func maskSecrets(text string) string {
	return secretLine.ReplaceAllString(text, "${1}"+secretMask)
}

func editablePath(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" || !strings.HasPrefix(value, "/") || strings.ContainsRune(value, 0) {
		return "", errEditPath
	}
	value = path.Clean(value)
	if value == "/" {
		return "", errEditPath
	}
	lower := strings.ToLower(value)
	for _, prefix := range []string{"/proc/", "/sys/", "/dev/", "/boot/", "/run/"} {
		if strings.HasPrefix(lower, prefix) {
			return "", errEditRefused
		}
	}
	base := path.Base(lower)
	if lower == "/etc/shadow" || lower == "/etc/gshadow" || strings.HasPrefix(base, "shadow") || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") || strings.HasPrefix(base, "id_ecdsa") ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx") || strings.Contains(lower, "/.ssh/") || strings.HasPrefix(lower, "/etc/server-panel") {
		return "", errEditRefused
	}
	return value, nil
}

// editRisk is L3 for files that can lock the operator out of the host.
func editRisk(file string) string {
	lower := strings.ToLower(file)
	for _, prefix := range []string{"/etc/ssh/sshd_config", "/etc/sudoers", "/etc/fstab", "/etc/passwd", "/etc/group", "/etc/pam.d/", "/etc/security/", "/etc/selinux/", "/etc/hosts.allow", "/etc/hosts.deny", "/etc/crypttab", "/etc/default/grub", "/etc/nsswitch.conf"} {
		if strings.HasPrefix(lower, prefix) {
			return "L3"
		}
	}
	return "L2"
}

// editCheck returns the validator for a file: the named one, or the one its
// path implies. Every validator only reads the configuration.
func editCheck(name, file string) (string, string) {
	lower := strings.ToLower(file)
	if name == "" || name == "auto" {
		switch {
		case strings.Contains(lower, "nginx"):
			name = "nginx"
		case strings.Contains(lower, "php-fpm") || strings.Contains(lower, "/fpm/"):
			name = "php-fpm"
		case strings.Contains(lower, "/httpd/") || strings.Contains(lower, "/apache2/"):
			name = "apache"
		case strings.HasPrefix(lower, "/etc/ssh/sshd_config"):
			name = "sshd"
		case strings.Contains(lower, "haproxy"):
			name = "haproxy"
		case strings.HasPrefix(lower, "/etc/sudoers"):
			name = "sudoers"
		case strings.HasSuffix(lower, ".json"):
			name = "json"
		default:
			return "none", ""
		}
	}
	quoted := "'" + strings.ReplaceAll(file, "'", `'"'"'`) + "'"
	switch name {
	case "nginx":
		return name, "nginx -t"
	case "php-fpm":
		return name, `b=$(command -v php-fpm || ls /usr/sbin/php-fpm* /usr/sbin/php*-fpm* 2>/dev/null | head -1); [ -n "$b" ] && "$b" -t`
	case "apache":
		return name, "apachectl -t 2>&1 || httpd -t"
	case "sshd":
		return name, "sshd -t"
	case "haproxy":
		return name, "haproxy -c -f " + quoted
	case "sudoers":
		return name, "visudo -cf " + quoted
	case "json":
		return name, "python3 -m json.tool " + quoted + " >/dev/null || python -m json.tool " + quoted + " >/dev/null"
	}
	return "none", ""
}

// editPlan is a proposed change computed against the file as it is now.
type editPlan struct {
	hostID, file string
	before       hostexec.FileState
	after        []byte
	diff         string
	added        int
	removed      int
}

func (d *Deps) planEdit(ctx context.Context, call ai.LocalCall) (editPlan, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return editPlan{}, err
	}
	file, err := editablePath(arg(call.Arguments, "path"))
	if err != nil {
		return editPlan{}, err
	}
	before, err := d.Exec.ReadFile(ctx, d.user(call), hostID, file)
	if err != nil {
		return editPlan{}, err
	}
	after, err := applyEdits(before, call.Arguments)
	if err != nil {
		return editPlan{}, err
	}
	if before.Exists && string(after) == string(before.Data) {
		return editPlan{}, errEditNoChange
	}
	if len(after) > hostexec.MaxEditBytes {
		return editPlan{}, hostexec.ErrFileTooLarge
	}
	diff, added, removed := unifiedDiff(string(before.Data), string(after))
	return editPlan{hostID: hostID, file: file, before: before, after: after, diff: diff, added: added, removed: removed}, nil
}

func applyEdits(before hostexec.FileState, arguments map[string]any) ([]byte, error) {
	if content, ok := arguments["content"].(string); ok {
		if strings.Contains(content, secretMask) {
			return nil, errors.New("content contains the masked value ******; write the real value or leave that line unchanged with an old/new edit")
		}
		return []byte(content), nil
	}
	raw, _ := arguments["edits"].([]any)
	if len(raw) == 0 {
		return nil, errEditNothing
	}
	if !before.Exists {
		return nil, fmt.Errorf("%w; to create a new file pass content", hostexec.ErrFileMissing)
	}
	text := string(before.Data)
	for index, item := range raw {
		edit, _ := item.(map[string]any)
		oldText, _ := edit["old"].(string)
		newText, _ := edit["new"].(string)
		if oldText == "" {
			return nil, fmt.Errorf("edit %d: old must be the exact existing text to replace", index+1)
		}
		if strings.Contains(oldText, secretMask) || strings.Contains(newText, secretMask) {
			return nil, fmt.Errorf("edit %d: lines with masked secrets (******) cannot be edited by the AI; ask the operator to change them", index+1)
		}
		switch count := strings.Count(text, oldText); count {
		case 1:
			text = strings.Replace(text, oldText, newText, 1)
		case 0:
			return nil, fmt.Errorf("edit %d: old text not found; read the file again with config_read and copy the exact lines, including indentation", index+1)
		default:
			return nil, fmt.Errorf("edit %d: old text appears %d times; include surrounding lines so it is unique", index+1, count)
		}
	}
	return []byte(text), nil
}

func (d *Deps) configRead(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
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
	if !state.Exists {
		return map[string]any{"hostId": hostID, "path": file, "exists": false}, nil
	}
	content := maskSecrets(string(state.Data))
	result := map[string]any{"hostId": hostID, "path": file, "exists": true, "bytes": len(state.Data), "lines": strings.Count(content, "\n") + 1}
	if runes := []rune(content); len(runes) > 40000 {
		content = string(runes[:40000])
		result["truncated"] = true
	}
	result["content"] = content
	if strings.Contains(content, secretMask) {
		result["note"] = "values that look like passwords or keys are shown as ******; they cannot be edited by the AI"
	}
	return result, nil
}

func (d *Deps) prepareEdit(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	plan, err := d.planEdit(ctx, call)
	if err != nil {
		return "", nil, err
	}
	arguments := make(map[string]any, len(call.Arguments)+1)
	for key, value := range call.Arguments {
		arguments[key] = value
	}
	arguments["expectedDigest"] = plan.before.Digest
	checkName, _ := editCheck(arg(call.Arguments, "check"), plan.file)
	lines := []string{"修改文件：" + plan.file}
	if !plan.before.Exists {
		lines[0] = "新建文件：" + plan.file
	}
	steps := []string{"备份原文件"}
	if !plan.before.Exists {
		steps = nil
	}
	steps = append(steps, "写入")
	if checkName != "none" {
		steps = append(steps, "校验（"+checkName+"）")
	}
	if strings.HasPrefix(plan.file, "/etc/systemd/") {
		steps = append(steps, "systemctl daemon-reload")
	}
	if service := arg(call.Arguments, "reload"); service != "" {
		steps = append(steps, "重载 "+service)
	}
	steps = append(steps, "失败自动恢复")
	lines = append(lines, fmt.Sprintf("步骤：%s　·　+%d −%d 行", strings.Join(steps, " → "), plan.added, plan.removed))
	if reason := arg(call.Arguments, "reason"); reason != "" {
		lines = append(lines, "原因："+truncate(reason, 200))
	}
	lines = append(lines, "", maskSecrets(plan.diff))
	return strings.Join(lines, "\n"), arguments, nil
}

func (d *Deps) configEdit(ctx context.Context, call ai.LocalCall) (any, error) {
	plan, err := d.planEdit(ctx, call)
	if err != nil {
		return nil, err
	}
	if expected := arg(call.Arguments, "expectedDigest"); expected != "" && expected != plan.before.Digest {
		return nil, errEditChanged
	}
	if err := d.requireLevel(call, plan.hostID, hosts.LevelManage); err != nil {
		return nil, err
	}
	// Design O1: an object on trial is not changed again by the AI (it may
	// only suggest), and its own edit goes on a ten-minute trial.
	reloadService := arg(call.Arguments, "reload")
	trialTarget := trial.Target{HostID: plan.hostID, Object: plan.file, Label: plan.file, Service: reloadService}
	if d.Trials != nil {
		if open, busy := d.Trials.ActiveFor(ctx, hostsoft.TrialFile, trialTarget); busy {
			return nil, fmt.Errorf("this file is on trial until %s; suggest the change instead of making it", open.EndsAt.Local().Format("15:04"))
		}
	}
	user := d.user(call)
	run := func(command string, timeout time.Duration) (hostexec.Result, error) {
		return d.Exec.Run(ctx, user, plan.hostID, command, timeout)
	}
	quoted := "'" + strings.ReplaceAll(plan.file, "'", `'"'"'`) + "'"
	result := map[string]any{"hostId": plan.hostID, "path": plan.file, "created": !plan.before.Exists, "diff": maskSecrets(plan.diff)}
	backup := ""
	if plan.before.Exists {
		stamp := time.Now().Format("20060102-150405")
		var out hostexec.Result
		var err error
		for _, root := range []string{editBackupRoot, editBackupFallback} {
			backup = root + "/" + stamp + plan.file
			target := "'" + strings.ReplaceAll(backup, "'", `'"'"'`) + "'"
			out, err = run("mkdir -p \"$(dirname "+target+")\" && chmod 700 "+root+" && cp -p -- "+quoted+" "+target, 30*time.Second)
			if err == nil && out.ExitCode == 0 {
				break
			}
		}
		if err != nil || out.ExitCode != 0 {
			return nil, fmt.Errorf("backup failed, nothing was changed: %s", strings.TrimSpace(truncate(out.Output, 300)))
		}
		result["backup"] = backup
	}
	var opened *trial.Trial
	if d.Trials != nil && plan.before.Exists && (reloadService == "" || serviceName.MatchString(reloadService)) {
		if started, err := d.Trials.Start(ctx, trial.Begin{Kind: hostsoft.TrialFile, Target: trialTarget, ActorKind: trial.ActorAI, ActorID: call.UserID}); err == nil {
			opened = &started
		}
	}
	restore := func(why string) (map[string]any, error) {
		if opened != nil {
			_ = d.Trials.Discard(context.WithoutCancel(ctx), opened.ID)
			opened = nil
		}
		command := "rm -f -- " + quoted
		if backup != "" {
			command = "cp -p -- '" + strings.ReplaceAll(backup, "'", `'"'"'`) + "' " + quoted
		}
		out, err := run(command, 30*time.Second)
		result["rolledBack"] = err == nil && out.ExitCode == 0
		result["verified"] = false
		result["error"] = why
		return result, nil
	}
	if err := d.Exec.WriteFile(ctx, user, plan.hostID, plan.file, plan.after); err != nil {
		if opened != nil {
			_ = d.Trials.Discard(context.WithoutCancel(ctx), opened.ID)
		}
		return nil, fmt.Errorf("write failed, the original is unchanged: %w", err)
	}
	written, err := d.Exec.ReadFile(ctx, user, plan.hostID, plan.file)
	if err != nil || written.Digest != hostexec.Digest(plan.after) {
		return restore("the written file does not match the intended content")
	}
	checkName, checkCommand := editCheck(arg(call.Arguments, "check"), plan.file)
	if checkCommand != "" {
		out, err := run(checkCommand, 60*time.Second)
		result["check"] = map[string]any{"name": checkName, "command": checkCommand, "exitCode": out.ExitCode, "output": truncate(maskSecrets(out.Output), 2000)}
		if err != nil || out.ExitCode != 0 {
			return restore("validation failed (" + checkName + "); the original file was restored")
		}
	}
	if strings.HasPrefix(plan.file, "/etc/systemd/") {
		_, _ = run("systemctl daemon-reload", 60*time.Second)
	}
	if service := arg(call.Arguments, "reload"); service != "" {
		if !serviceName.MatchString(service) {
			return restore("invalid service name for reload")
		}
		out, err := run("systemctl reload-or-restart "+service+" && sleep 1 && systemctl is-active "+service, 90*time.Second)
		result["reload"] = map[string]any{"service": service, "exitCode": out.ExitCode, "output": truncate(out.Output, 1000)}
		if err != nil || out.ExitCode != 0 {
			restored, _ := restore("reloading " + service + " failed; the original file was restored")
			_, _ = run("systemctl reload-or-restart "+service, 90*time.Second)
			return restored, nil
		}
	}
	result["verified"] = true
	if opened != nil {
		result["trial"] = map[string]any{"id": opened.ID, "endsAt": opened.EndsAt, "note": "watched for 10 minutes; reverted automatically if the service gets worse. The person can keep or revert it from the duty card."}
	}
	if d.Audit != nil {
		audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.config_edit", HostID: plan.hostID, Target: plan.file, Outcome: "success", Message: fmt.Sprintf("+%d -%d backup=%s", plan.added, plan.removed, backup)})
	}
	return result, nil
}

func (d *Deps) configTools(admin bool) []ai.LocalTool {
	if !d.definitions && (d.Exec == nil) {
		return nil
	}
	tools := []ai.LocalTool{
		{Name: "config_read", ReadOnly: true, Description: "读取主机上的一个配置/文本文件（最大 96 KiB），密码、密钥类的值会显示为 ******。修改文件前先用它读取，再用 config_edit 提交修改。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "path": str("文件的绝对路径")}, "path"), Run: d.configRead},
	}
	if admin {
		edit := map[string]any{"type": "object", "properties": map[string]any{"old": str("文件中现有的一段文本，必须原样（含缩进）且只出现一次"), "new": str("替换后的文本")}, "required": []string{"old", "new"}, "additionalProperties": false}
		tools = append(tools, ai.LocalTool{
			Name: "config_edit", ReadOnly: false, Risk: "L2",
			Description: "安全地修改或新建主机上的配置文件：确认卡片展示改动对比；执行时先备份原文件，写入后用对应服务的校验命令检查（nginx -t、php-fpm -t、sshd -t 等，按路径自动选择），可选重载服务；校验或重载失败会自动恢复原文件。修改现有文件用 edits（old/new 精确替换），新建或整体替换用 content。改配置一律用它，不要用 host_exec 的 sed/echo。",
			Parameters: object(map[string]any{
				"hostId":  str(hostIDHelp),
				"path":    str("文件的绝对路径"),
				"edits":   map[string]any{"type": "array", "description": "按顺序执行的精确替换", "items": edit},
				"content": str("完整的新内容（新建文件或整体替换时使用，与 edits 二选一）"),
				"check":   enum("校验方式，默认 auto 按路径自动选择", "auto", "nginx", "php-fpm", "apache", "sshd", "haproxy", "sudoers", "json", "none"),
				"reload":  str("校验通过后要重载的 systemd 服务名，例如 nginx；不需要时省略"),
				"reason":  str("修改原因，展示给用户"),
			}, "path"),
			RiskFor: func(arguments map[string]any) string { return editRisk(arg(arguments, "path")) },
			Prepare: d.prepareEdit,
			Run:     d.configEdit,
		})
		tools = append(tools, d.restoreTool())
	}
	return tools
}
