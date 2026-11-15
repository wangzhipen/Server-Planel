package aitools

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The file tools are the AI's file manager: file_browse lists, searches and
// measures; file_manage creates folders, copies, moves, deletes (into a
// trash folder, so a deletion can be undone), changes permissions and packs
// or unpacks archives. File contents are read with config_read and written
// with config_edit, which back up and validate. Linux hosts run POSIX shell,
// Windows hosts PowerShell.

const (
	linuxTrash   = "/var/backups/server-panel/ai-trash"
	windowsTrash = `$env:ProgramData\ServerPanel\ai-trash`
)

var (
	errFilePath     = errors.New("path must be absolute (Linux: /…, Windows: C:\\…)")
	errFileGuarded  = errors.New("this path is a system or panel directory; it cannot be changed this way")
	errFileArgument = errors.New("invalid argument")
	fileMode        = regexp.MustCompile(`^([0-7]{3,4}|[ugoa]*[-+=][rwxXst]+(,[ugoa]*[-+=][rwxXst]+)*)$`)
	fileOwner       = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}(:[a-z_][a-z0-9_.-]{0,31})?$`)
	windowsAbs      = regexp.MustCompile(`^[A-Za-z]:\\`)
)

// Linux directories that must never be moved, deleted or re-owned as a
// whole, and panel directories that must not be touched at all.
var guardedLinux = map[string]bool{"/": true, "/bin": true, "/sbin": true, "/usr": true, "/usr/bin": true, "/usr/sbin": true, "/usr/lib": true, "/usr/local": true, "/lib": true, "/lib64": true, "/etc": true, "/var": true, "/var/lib": true, "/var/log": true, "/home": true, "/root": true, "/opt": true, "/srv": true, "/boot": true, "/tmp": true, "/mnt": true, "/media": true, "/data": true, "/www": true}

func shQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }
func psQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func cleanFilePath(raw string, windows bool) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" || strings.ContainsAny(value, "\x00\r\n") || len(value) > 1024 {
		return "", errFilePath
	}
	if windows {
		value = strings.ReplaceAll(value, "/", `\`)
		if !windowsAbs.MatchString(value) {
			return "", errFilePath
		}
		// "C:\" stays a root; any other trailing separator goes.
		if trimmed := strings.TrimRight(value, `\`); len(trimmed) > 2 {
			return trimmed, nil
		}
		return value[:2] + `\`, nil
	}
	if !strings.HasPrefix(value, "/") {
		return "", errFilePath
	}
	return path.Clean(value), nil
}

// changeablePath refuses paths a file operation must not change.
func changeablePath(value string, windows, whole bool) error {
	if windows {
		lower := strings.ToLower(strings.TrimRight(value, `\`))
		if len(lower) <= 2 || lower == `c:\windows` || strings.HasPrefix(lower, `c:\windows\`) || lower == `c:\program files` || lower == `c:\program files (x86)` || lower == `c:\programdata` || lower == `c:\users` || strings.Contains(lower, `\serverpanel\agent`) {
			return errFileGuarded
		}
		return nil
	}
	lower := strings.ToLower(value)
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/run", "/boot", "/etc/server-panel", "/var/lib/server-panel", "/usr/local/bin/server-panel", "/opt/server-panel/agent"} {
		if lower == prefix || strings.HasPrefix(lower, prefix+"/") {
			return errFileGuarded
		}
	}
	if whole && guardedLinux[value] {
		return errFileGuarded
	}
	return nil
}

func (d *Deps) fileHost(call ai.LocalCall) (string, bool, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return "", false, err
	}
	if d.Hosts == nil {
		return "", false, errors.New("host inventory is unavailable")
	}
	host, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
	if err != nil {
		return "", false, hosts.ErrDenied
	}
	return hostID, hostexec.IsWindows(host.OS), nil
}

func (d *Deps) fileTools(admin bool) []ai.LocalTool {
	if !d.definitions && (d.Exec == nil) {
		return nil
	}
	tools := []ai.LocalTool{{
		Name: "file_browse", ReadOnly: true,
		Description: "主机文件管理（只读）：list 列出目录（类型、权限、属主、大小、修改时间）；stat 查看文件详情；find 按文件名查找（支持 * 通配）；grep 在目录下搜索文本内容；du 统计目录下各子目录占用并排序；tail 读取日志文件最后若干行。读取或修改文件内容用 config_read / config_edit。Linux 与 Windows 主机均可用。",
		Parameters: object(map[string]any{
			"hostId":  str(hostIDHelp),
			"action":  enum("操作", "list", "stat", "find", "grep", "du", "tail"),
			"path":    str("绝对路径：目录（list/find/grep/du）或文件（stat/tail）"),
			"pattern": str("find 的文件名模式（如 *.log）或 grep 的搜索文本"),
			"regex":   map[string]any{"type": "boolean", "description": "grep 时把 pattern 当正则表达式（默认按普通文本）"},
			"depth":   integer("find/du 的目录深度，默认 3（du 为 1）"),
			"lines":   integer("tail 的行数，默认 100，最大 1000"),
		}, "action", "path"),
		Run: d.fileBrowse,
	}}
	if admin {
		tools = append(tools, ai.LocalTool{
			Name: "file_manage", ReadOnly: false, Risk: "L2",
			Description: "主机文件管理（修改）：mkdir 新建目录；copy 复制；move 移动或重命名（目标已存在时不覆盖）；delete 删除（移到回收目录 Linux " + linuxTrash + "/、Windows %ProgramData%\\ServerPanel\\ai-trash\\，可用 move 移回恢复）；chmod 改权限（如 755、u+x）；chown 改属主（如 www:www）；compress 打包（tar.gz 或 zip）；extract 解压（tar/tar.gz/tgz/zip/gz）。系统目录与面板目录受保护。每次都需要用户确认；delete 可从回收目录恢复，为 L2；递归改权限/属主为 L3 高危。",
			Parameters: object(map[string]any{
				"hostId":    str(hostIDHelp),
				"action":    enum("操作", "mkdir", "copy", "move", "delete", "chmod", "chown", "compress", "extract"),
				"path":      str("要操作的绝对路径（compress 时为要打包的文件或目录，extract 时为压缩包）"),
				"target":    str("目标绝对路径：copy/move 的目标、compress 生成的压缩包（.tar.gz 或 .zip）、extract 的解压目录"),
				"mode":      str("chmod 的权限，如 755、644、u+x"),
				"owner":     str("chown 的属主，如 www 或 www:www"),
				"recursive": map[string]any{"type": "boolean", "description": "chmod/chown 是否递归处理目录"},
				"reason":    str("操作原因，展示给用户"),
			}, "action", "path"),
			RiskFor: func(arguments map[string]any) string {
				action := arg(arguments, "action")
				recursive, _ := arguments["recursive"].(bool)
				// delete moves the item to the recycle folder, from where move
				// brings it back: a change (L2), not a loss like rm (L3, O5 in
				// acceptance, r390).
				if (action == "chmod" || action == "chown") && recursive {
					return "L3"
				}
				return "L2"
			},
			Summary: fileSummary,
			Run:     d.fileManage,
		})
	}
	return tools
}

func fileSummary(arguments map[string]any) string {
	action := arg(arguments, "action")
	summary := "文件操作：" + action + " " + arg(arguments, "path")
	if target := arg(arguments, "target"); target != "" {
		summary += " → " + target
	}
	if mode := arg(arguments, "mode"); mode != "" {
		summary += "\n权限：" + mode
	}
	if owner := arg(arguments, "owner"); owner != "" {
		summary += "\n属主：" + owner
	}
	if recursive, _ := arguments["recursive"].(bool); recursive {
		summary += "（递归）"
	}
	if action == "delete" {
		summary += "\n删除的内容会移到回收目录，可恢复"
	}
	if reason := arg(arguments, "reason"); reason != "" {
		summary += "\n原因：" + reason
	}
	return summary
}

func (d *Deps) fileBrowse(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, windows, err := d.fileHost(call)
	if err != nil {
		return nil, err
	}
	target, err := cleanFilePath(arg(call.Arguments, "path"), windows)
	if err != nil {
		return nil, err
	}
	action := arg(call.Arguments, "action")
	manage := func() bool { return d.requireLevel(call, hostID, hosts.LevelManage) == nil }
	if err := fileaccess.CheckRead(manage, target); err != nil {
		return nil, err
	}
	pattern := arg(call.Arguments, "pattern")
	regex, _ := call.Arguments["regex"].(bool)
	if (action == "find" || action == "grep") && (pattern == "" || len(pattern) > 256 || strings.ContainsAny(pattern, "\x00\r\n")) {
		return nil, fmt.Errorf("%s 需要 pattern", action)
	}
	if action == "tail" && !windows {
		if _, err := editablePath(target); err != nil {
			return nil, err
		}
	}
	var script string
	if windows {
		script, err = windowsBrowseScript(action, target, pattern, regex, call.Arguments)
	} else {
		script, err = linuxBrowseScript(action, target, pattern, regex, call.Arguments)
	}
	if err != nil {
		return nil, err
	}
	result, err := d.Exec.Run(ctx, d.user(call), hostID, script, 90*time.Second)
	if err != nil {
		return nil, err
	}
	output := strings.TrimSpace(result.Output)
	out := map[string]any{"hostId": hostID, "action": action, "path": target}
	if result.ExitCode != 0 && output == "" {
		return nil, fmt.Errorf("%s failed (exit %d)", action, result.ExitCode)
	}
	if action == "list" {
		out["entries"] = parseListing(output)
	} else {
		if action == "grep" || action == "find" {
			output = dropSensitiveLines(output, manage)
		}
		if action == "grep" || action == "tail" {
			output = maskSecrets(output)
		}
		out["output"] = truncate(output, 24000)
	}
	if result.Truncated || result.TimedOut {
		out["truncated"] = true
	}
	return out, nil
}

func linuxBrowseScript(action, target, pattern string, regex bool, arguments map[string]any) (string, error) {
	q := shQuote(target)
	switch action {
	case "list":
		return "export LC_ALL=C; cd -- " + q + " || exit 1; if find . -maxdepth 0 -printf '' 2>/dev/null; then find . -mindepth 1 -maxdepth 1 -printf '%y|%m|%u:%g|%s|%TY-%Tm-%Td %TH:%TM|%f\\n' 2>/dev/null | sort -t'|' -k1,1 -k6 | head -n 500; else ls -la; fi", nil
	case "stat":
		return "stat -- " + q + " && (file -b -- " + q + " 2>/dev/null || true)", nil
	case "find":
		depth := intArg(arguments, "depth", 3, 1, 10)
		return fmt.Sprintf("find %s -maxdepth %d -iname %s -printf '%%y %%s %%TY-%%Tm-%%Td %%TH:%%TM %%p\\n' 2>/dev/null | head -n 300", q, depth, shQuote(pattern)), nil
	case "grep":
		flag := "-F"
		if regex {
			flag = "-E"
		}
		return "grep -rIn " + flag + " -m 20 --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=proc --exclude=*.key --exclude=*.pem --exclude=shadow* -e " + shQuote(pattern) + " -- " + q + " 2>/dev/null | cut -c1-400 | head -n 300", nil
	case "du":
		depth := intArg(arguments, "depth", 1, 1, 3)
		return fmt.Sprintf("du -x -h --max-depth=%d -- %s 2>/dev/null | sort -rh | head -n 40", depth, q), nil
	case "tail":
		return fmt.Sprintf("tail -n %d -- %s", intArg(arguments, "lines", 100, 1, 1000), q), nil
	}
	return "", errFileArgument
}

func windowsBrowseScript(action, target, pattern string, regex bool, arguments map[string]any) (string, error) {
	q := psQuote(target)
	switch action {
	case "list":
		return "$ErrorActionPreference='Stop'; Get-ChildItem -LiteralPath " + q + " -Force | Sort-Object @{e={-not $_.PSIsContainer}},Name | Select-Object -First 500 | ForEach-Object { '{0}|-|{1}|{2}|{3}|{4}' -f $(if ($_.PSIsContainer) {'d'} else {'f'}), $(try { (Get-Acl -LiteralPath $_.FullName).Owner } catch { '' }), $(if ($_.PSIsContainer) {0} else {$_.Length}), $_.LastWriteTime.ToString('yyyy-MM-dd HH:mm'), $_.Name }", nil
	case "stat":
		return "Get-Item -LiteralPath " + q + " -Force | Format-List FullName,Length,Mode,CreationTime,LastWriteTime,Attributes,@{n='Owner';e={(Get-Acl -LiteralPath $_.FullName).Owner}}", nil
	case "find":
		depth := intArg(arguments, "depth", 3, 1, 10)
		return fmt.Sprintf("Get-ChildItem -LiteralPath %s -Recurse -Depth %d -Filter %s -Force -ErrorAction SilentlyContinue | Select-Object -First 300 | ForEach-Object { '{0} {1} {2} {3}' -f $(if ($_.PSIsContainer) {'d'} else {'f'}), $(if ($_.PSIsContainer) {0} else {$_.Length}), $_.LastWriteTime.ToString('yyyy-MM-dd HH:mm'), $_.FullName }", q, depth, psQuote(pattern)), nil
	case "grep":
		simple := " -SimpleMatch"
		if regex {
			simple = ""
		}
		return "Get-ChildItem -LiteralPath " + q + " -Recurse -File -Force -ErrorAction SilentlyContinue | Where-Object { $_.Length -lt 20MB -and $_.Extension -notin '.key','.pem','.pfx','.exe','.dll' } | Select-String -Pattern " + psQuote(pattern) + simple + " -ErrorAction SilentlyContinue | Select-Object -First 300 | ForEach-Object { $l = $_.Line; if ($l.Length -gt 300) { $l = $l.Substring(0,300) }; '{0}:{1}:{2}' -f $_.Path, $_.LineNumber, $l }", nil
	case "du":
		return "Get-ChildItem -LiteralPath " + q + " -Force -ErrorAction SilentlyContinue | ForEach-Object { $s = if ($_.PSIsContainer) { (Get-ChildItem -LiteralPath $_.FullName -Recurse -File -Force -ErrorAction SilentlyContinue | Measure-Object Length -Sum).Sum } else { $_.Length }; [pscustomobject]@{MB=[math]::Round($s/1MB,1); Name=$_.Name} } | Sort-Object MB -Descending | Select-Object -First 40 | Format-Table -AutoSize | Out-String -Width 200", nil
	case "tail":
		return fmt.Sprintf("Get-Content -LiteralPath %s -Tail %d", q, intArg(arguments, "lines", 100, 1, 1000)), nil
	}
	return "", errFileArgument
}

func parseListing(output string) []map[string]any {
	entries := []map[string]any{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.SplitN(strings.TrimRight(line, "\r"), "|", 6)
		if len(fields) != 6 {
			if strings.TrimSpace(line) != "" && len(entries) == 0 {
				// ls -la fallback (BusyBox find has no -printf).
				return []map[string]any{{"raw": truncate(output, 24000)}}
			}
			continue
		}
		kind := map[string]string{"d": "dir", "f": "file", "l": "link"}[fields[0]]
		if kind == "" {
			kind = fields[0]
		}
		size, _ := strconv.ParseInt(fields[3], 10, 64)
		entry := map[string]any{"name": fields[5], "type": kind, "size": size, "modified": fields[4]}
		if fields[1] != "-" {
			entry["mode"] = fields[1]
		}
		if fields[2] != "" {
			entry["owner"] = fields[2]
		}
		entries = append(entries, entry)
	}
	return entries
}

func (d *Deps) fileManage(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, windows, err := d.fileHost(call)
	if err != nil {
		return nil, err
	}
	action := arg(call.Arguments, "action")
	source, err := cleanFilePath(arg(call.Arguments, "path"), windows)
	if err != nil {
		return nil, err
	}
	recursive, _ := call.Arguments["recursive"].(bool)
	whole := action == "move" || action == "delete" || (action == "chmod" || action == "chown") && recursive
	// Deleting and recursive ownership changes need manage; the rest operate.
	need := hosts.LevelOperate
	if action == "delete" || (action == "chmod" || action == "chown") && recursive {
		need = hosts.LevelManage
	}
	if err := d.requireLevel(call, hostID, need); err != nil {
		return nil, err
	}
	if action != "copy" && action != "compress" {
		if err := changeablePath(source, windows, whole); err != nil {
			return nil, err
		}
	}
	target := ""
	if raw := arg(call.Arguments, "target"); raw != "" || action == "copy" || action == "move" || action == "compress" || action == "extract" {
		if target, err = cleanFilePath(raw, windows); err != nil {
			return nil, fmt.Errorf("target: %w", err)
		}
		if err := changeablePath(target, windows, false); err != nil {
			return nil, err
		}
	}
	// Copying or compressing a credential file would let it be read from
	// the copy, so naming one needs manage.
	if err := fileaccess.CheckRead(func() bool { return d.requireLevel(call, hostID, hosts.LevelManage) == nil }, fileaccess.RequestPaths(source, target, nil)...); err != nil {
		return nil, err
	}
	var script string
	if windows {
		script, err = windowsManageScript(action, source, target, call.Arguments)
	} else {
		script, err = linuxManageScript(action, source, target, recursive, call.Arguments)
	}
	if err != nil {
		return nil, err
	}
	result, runErr := d.Exec.Run(ctx, d.user(call), hostID, script, 10*time.Minute)
	failed := runErr != nil || result.ExitCode != 0
	if d.Audit != nil {
		outcome := map[bool]string{true: "failed", false: "success"}[failed]
		audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.file_" + action, HostID: hostID, Target: truncate(strings.TrimSpace(source+" "+target), 300), Outcome: outcome, Message: truncate(strings.TrimSpace(result.Output), 300)})
	}
	if runErr != nil {
		return nil, runErr
	}
	out := map[string]any{"hostId": hostID, "action": action, "path": source, "ok": !failed, "output": truncate(strings.TrimSpace(result.Output), 4000)}
	if target != "" {
		out["target"] = target
	}
	if failed {
		out["exitCode"] = result.ExitCode
	}
	return out, nil
}

func linuxManageScript(action, source, target string, recursive bool, arguments map[string]any) (string, error) {
	s, t := shQuote(source), shQuote(target)
	r := ""
	if recursive {
		r = "-R "
	}
	switch action {
	case "mkdir":
		return "mkdir -p -- " + s + " && echo created", nil
	case "copy":
		return "[ -e " + t + " ] && [ ! -d " + t + " ] && { echo 'target exists' >&2; exit 1; }; cp -a -- " + s + " " + t + " && echo copied", nil
	case "move":
		return "[ -e " + s + " ] || { echo 'no such file' >&2; exit 1; }; [ -e " + t + " ] && { echo 'target exists' >&2; exit 1; }; mkdir -p -- \"$(dirname -- " + t + ")\" && mv -- " + s + " " + t + " && echo moved", nil
	case "delete":
		return "[ -e " + s + " ] || [ -L " + s + " ] || { echo 'no such file' >&2; exit 1; }; T=" + linuxTrash + "/$(date +%Y%m%d-%H%M%S)-$$; mkdir -p \"$T\" && chmod 700 " + linuxTrash + " && mv -- " + s + " \"$T\"/ && echo \"moved to $T/$(basename -- " + s + ")\"", nil
	case "chmod":
		mode := arg(arguments, "mode")
		if !fileMode.MatchString(mode) {
			return "", fmt.Errorf("mode 格式不对：%q", mode)
		}
		return "chmod " + r + mode + " -- " + s + " && stat -c '%A %U:%G %n' -- " + s, nil
	case "chown":
		owner := arg(arguments, "owner")
		if !fileOwner.MatchString(owner) {
			return "", fmt.Errorf("owner 格式不对：%q", owner)
		}
		return "chown " + r + owner + " -- " + s + " && stat -c '%A %U:%G %n' -- " + s, nil
	case "compress":
		dir, base := path.Dir(source), path.Base(source)
		if strings.HasSuffix(strings.ToLower(target), ".zip") {
			return "[ -e " + t + " ] && { echo 'target exists' >&2; exit 1; }; command -v zip >/dev/null || { echo 'zip is not installed; use a .tar.gz target' >&2; exit 1; }; cd -- " + shQuote(dir) + " && zip -qr " + t + " " + shQuote(base) + " && ls -lh -- " + t, nil
		}
		if !strings.HasSuffix(strings.ToLower(target), ".tar.gz") && !strings.HasSuffix(strings.ToLower(target), ".tgz") {
			return "", errors.New("target must end in .tar.gz, .tgz or .zip")
		}
		return "[ -e " + t + " ] && { echo 'target exists' >&2; exit 1; }; tar -czf " + t + " -C " + shQuote(dir) + " -- " + shQuote(base) + " && ls -lh -- " + t, nil
	case "extract":
		lower := strings.ToLower(source)
		var unpack string
		switch {
		case strings.HasSuffix(lower, ".zip"):
			unpack = "command -v unzip >/dev/null || { echo 'unzip is not installed' >&2; exit 1; }; unzip -o -q " + s + " -d " + t
		case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"), strings.HasSuffix(lower, ".tar"), strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".tar.bz2"):
			unpack = "tar -xf " + s + " -C " + t
		case strings.HasSuffix(lower, ".gz"):
			unpack = "gunzip -c -- " + s + " > " + t + "/" + shQuote(strings.TrimSuffix(path.Base(source), path.Ext(source)))
		default:
			return "", errors.New("unsupported archive (zip, tar, tar.gz, tgz, tar.xz, tar.bz2, gz)")
		}
		return "mkdir -p -- " + t + " && " + unpack + " && ls -la -- " + t + " | head -n 40", nil
	}
	return "", errFileArgument
}

func windowsManageScript(action, source, target string, arguments map[string]any) (string, error) {
	s, t := psQuote(source), psQuote(target)
	prefix := "$ErrorActionPreference='Stop'; "
	switch action {
	case "mkdir":
		return prefix + "New-Item -ItemType Directory -Force -Path " + s + " | Out-Null; 'created'", nil
	case "copy":
		return prefix + "Copy-Item -LiteralPath " + s + " -Destination " + t + " -Recurse; 'copied'", nil
	case "move":
		return prefix + "if (Test-Path -LiteralPath " + t + ") { throw 'target exists' }; Move-Item -LiteralPath " + s + " -Destination " + t + "; 'moved'", nil
	case "delete":
		return prefix + "if (-not (Test-Path -LiteralPath " + s + ")) { throw 'no such file' }; $t = Join-Path \"" + windowsTrash + "\" ((Get-Date -Format yyyyMMdd-HHmmss) + '-' + $PID); New-Item -ItemType Directory -Force -Path $t | Out-Null; Move-Item -LiteralPath " + s + " -Destination $t; 'moved to ' + $t", nil
	case "compress":
		if !strings.HasSuffix(strings.ToLower(target), ".zip") {
			return "", errors.New("on Windows the target must end in .zip")
		}
		return prefix + "if (Test-Path -LiteralPath " + t + ") { throw 'target exists' }; Compress-Archive -LiteralPath " + s + " -DestinationPath " + t + "; Get-Item -LiteralPath " + t + " | Select-Object FullName,Length | Format-List", nil
	case "extract":
		if !strings.HasSuffix(strings.ToLower(source), ".zip") {
			return "", errors.New("on Windows only .zip archives can be extracted")
		}
		return prefix + "Expand-Archive -LiteralPath " + s + " -DestinationPath " + t + " -Force; Get-ChildItem -LiteralPath " + t + " | Select-Object -First 40 Name,Length | Format-Table -AutoSize | Out-String -Width 200", nil
	case "chmod", "chown":
		return "", errors.New("chmod/chown are not available on Windows hosts")
	}
	return "", errFileArgument
}

// dropSensitiveLines removes find and grep output lines that name a
// credential file (fileaccess.Sensitive) unless the user may manage the
// host. A grep line starts with "path:"; a find line is the path.
func dropSensitiveLines(output string, manage func() bool) string {
	lines := strings.Split(output, "\n")
	kept := lines[:0]
	allowed := -1
	for _, line := range lines {
		name, rest := line, line
		drive := ""
		// A Windows path starts with a drive letter; the separator is the
		// next colon after it.
		if len(line) > 2 && line[1] == ':' && (line[2] == '/' || line[2] == '\\') {
			drive, rest = line[:2], line[2:]
		}
		if index := strings.Index(rest, ":"); index > 0 {
			name = drive + rest[:index]
		}
		if fileaccess.Forbidden(name) {
			continue
		}
		if fileaccess.Sensitive(name) {
			if allowed < 0 {
				allowed = 0
				if manage() {
					allowed = 1
				}
			}
			if allowed == 0 {
				continue
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
