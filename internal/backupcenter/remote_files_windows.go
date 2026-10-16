package backupcenter

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Windows Agent hosts back up and restore directories with the tar.exe
// (bsdtar) that ships with Windows 10 1803+ and Windows Server 2019+, run by
// the Agent (SYSTEM) through PowerShell. Paths are drive paths written with
// forward slashes (C:/www/site); archives are staged in the Agent's
// ProgramData directory and moved over the Agent file channel like on Linux.

const windowsStagingDir = "C:/ProgramData/ServerPanel/Agent/staging"

// windowsDeniedPrefixes are system and panel trees that are never backup
// sources or restore targets (lower case).
var windowsDeniedPrefixes = []string{"c:/windows", "c:/programdata/serverpanel/agent", "c:/$recycle.bin", "c:/system volume information"}

// windowsPath validates a drive path and returns it as X:/a/b.
func windowsPath(raw string) (string, error) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if len(raw) < 3 || raw[1] != ':' || raw[2] != '/' || strings.ContainsAny(raw, "\x00\n\r\"`$") {
		return "", fmt.Errorf("%w: use a drive path such as C:/www/site", ErrInvalid)
	}
	letter := raw[0] | 0x20
	if letter < 'a' || letter > 'z' {
		return "", ErrInvalid
	}
	rest := raw[2:]
	for _, segment := range strings.Split(rest, "/") {
		if segment == ".." {
			return "", ErrInvalid
		}
	}
	clean := strings.ToUpper(raw[:1]) + ":" + path.Clean(rest)
	if path.Clean(rest) == "/" {
		return "", fmt.Errorf("%w: a whole drive cannot be archived as one unit", ErrInvalid)
	}
	lower := strings.ToLower(clean)
	for _, denied := range windowsDeniedPrefixes {
		if lower == denied || strings.HasPrefix(lower, denied+"/") {
			return "", fmt.Errorf("%w: %s cannot be backed up or restored", ErrInvalid, clean)
		}
	}
	return clean, nil
}

func psQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func windowsDir(value string) string {
	dir := path.Dir(value)
	if len(dir) == 2 && dir[1] == ':' {
		dir += "/"
	}
	return dir
}

// windowsRun runs a PowerShell script on the host and fails on a non-zero
// exit code.
func (e *RemoteFilesExecutor) windowsRun(ctx context.Context, actor hosts.User, hostID, script string, timeout time.Duration) (string, error) {
	output, code, err := e.PowerShell(ctx, actor, hostID, "$ErrorActionPreference = 'Stop'\n"+script, timeout)
	if err != nil {
		return output, err
	}
	if code != 0 {
		return output, fmt.Errorf("%w: %s", ErrInvalid, tailText(output, 400))
	}
	return output, nil
}

func (e *RemoteFilesExecutor) windowsPreflight(ctx context.Context, actor hosts.User, hostID, target string) (map[string]string, error) {
	script := "$p = " + psQuote(target) + "\nif (-not (Test-Path -LiteralPath $p)) { 'missing'; exit 0 }\n" +
		"$bad = 0; $sum = 0; Get-ChildItem -LiteralPath $p -Recurse -Force -File -ErrorAction SilentlyContinue -ErrorVariable errs | ForEach-Object { $sum += $_.Length }\n" +
		"if ((Get-Item -LiteralPath $p).PSIsContainer -eq $false) { $sum = (Get-Item -LiteralPath $p).Length }\n" +
		"[math]::Ceiling($sum / 1024); 'unreadable=' + $errs.Count"
	output, err := e.windowsRun(ctx, actor, hostID, script, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(output, "\r", "")), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "missing" || strings.TrimSpace(lines[0]) == "" {
		return nil, fmt.Errorf("%w: path does not exist on the host", ErrInvalid)
	}
	for _, line := range lines[1:] {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "unreadable="); ok && value != "0" {
			return nil, fmt.Errorf("%w: %s entries under the path could not be read; the backup would be incomplete", ErrInvalid, value)
		}
	}
	return map[string]string{"detail": "远程路径可读取，约 " + strings.TrimSpace(lines[0]) + " KiB（压缩前），通过 Agent 通道传输（Windows tar）"}, nil
}

// windowsTarCreate archives target relative to its parent (one top-level
// entry). Includes with wildcards are expanded by PowerShell into a list
// file, matching at any depth like the Linux find-based selection.
func windowsTarCreate(target string, includes, excludes []string, output string) string {
	base := path.Base(target)
	var script strings.Builder
	script.WriteString("$tar = Join-Path $env:SystemRoot 'System32\\tar.exe'\nif (-not (Test-Path -LiteralPath $tar)) { Write-Output 'tar.exe is not available on this Windows version'; exit 4 }\n")
	script.WriteString("New-Item -ItemType Directory -Force -Path " + psQuote(windowsStagingDir) + " | Out-Null\n")
	script.WriteString("Set-Location -LiteralPath " + psQuote(windowsDir(target)) + "\n")
	script.WriteString("$opts = @()\n")
	for _, exclude := range excludes {
		script.WriteString("$opts += '--exclude'; $opts += " + psQuote(exclude) + "\n")
	}
	if hasWildcard(includes) {
		script.WriteString("$base = " + psQuote(base) + "\n$patterns = @(")
		for index, include := range includes {
			if index > 0 {
				script.WriteString(", ")
			}
			script.WriteString(psQuote(base + "/" + include))
		}
		script.WriteString(")\n$list = Join-Path " + psQuote(windowsStagingDir) + " ('.list-' + [guid]::NewGuid().ToString('N'))\n" +
			"$root = (Get-Location).Path.TrimEnd('\\') + '\\'\n" +
			"$names = Get-ChildItem -LiteralPath $base -Recurse -Force -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName.Substring($root.Length).Replace('\\', '/') } | Where-Object { $n = $_; $patterns | Where-Object { $n -like $_ -or $n -like ($_ + '/*') } }\n" +
			"if (-not $names) { Write-Output 'no files matched the include patterns'; exit 3 }\n" +
			"[IO.File]::WriteAllLines($list, [string[]]$names)\n" +
			"& $tar -czf " + psQuote(output) + " @opts -n -T $list\n$rc = $LASTEXITCODE\nRemove-Item -LiteralPath $list -Force -ErrorAction SilentlyContinue\nexit $rc\n")
		return script.String()
	}
	members := []string{psQuote(base)}
	if len(includes) > 0 {
		members = members[:0]
		for _, include := range includes {
			members = append(members, psQuote(base+"/"+include))
		}
	}
	script.WriteString("& $tar -czf " + psQuote(output) + " @opts -- " + strings.Join(members, " ") + "\nexit $LASTEXITCODE\n")
	return script.String()
}

func (e *RemoteFilesExecutor) windowsBackup(ctx context.Context, actor hosts.User, hostID, target string, includes, excludes []string, destination string) error {
	staging := windowsStagingDir + "/.backup-" + randomToken() + ".tar.gz"
	defer e.windowsRemove(actor, hostID, staging)
	if _, err := e.windowsRun(ctx, actor, hostID, windowsTarCreate(target, includes, excludes, staging), agentFilesTimeout); err != nil {
		return fmt.Errorf("tar failed on the host: %w", err)
	}
	_, _, err := e.AgentFiles.DownloadVerified(ctx, actor, hostID, staging, destination)
	return err
}

func (e *RemoteFilesExecutor) windowsRemove(actor hosts.User, hostID, file string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _, _ = e.PowerShell(ctx, actor, hostID, "Remove-Item -LiteralPath "+psQuote(file)+" -Force -ErrorAction SilentlyContinue", 20*time.Second)
}

func (e *RemoteFilesExecutor) windowsRestoreTarget(ctx context.Context, actor hosts.User, hostID, targetDir, entry string) (bool, error) {
	output, err := e.windowsRun(ctx, actor, hostID, "if (Test-Path -LiteralPath "+psQuote(entry)+") { 'exists' } else { 'absent' }", time.Minute)
	if err != nil {
		return false, err
	}
	return strings.Contains(output, "exists"), nil
}

func (e *RemoteFilesExecutor) windowsRestore(ctx context.Context, actor hosts.User, hostID, archivePath, targetDir string) error {
	staging := windowsStagingDir + "/.restore-" + randomToken() + ".tar.gz"
	defer e.windowsRemove(actor, hostID, staging)
	if _, err := e.windowsRun(ctx, actor, hostID, "New-Item -ItemType Directory -Force -Path "+psQuote(windowsStagingDir)+" | Out-Null", time.Minute); err != nil {
		return err
	}
	if err := e.AgentFiles.UploadFile(ctx, actor, hostID, staging, archivePath); err != nil {
		return err
	}
	script := "$tar = Join-Path $env:SystemRoot 'System32\\tar.exe'\nNew-Item -ItemType Directory -Force -Path " + psQuote(targetDir) + " | Out-Null\n" +
		"& $tar -xzf " + psQuote(staging) + " -C " + psQuote(targetDir) + "\nexit $LASTEXITCODE\n"
	if _, err := e.windowsRun(ctx, actor, hostID, script, agentFilesTimeout); err != nil {
		return fmt.Errorf("extraction failed on the host: %w", err)
	}
	return nil
}

func (e *RemoteFilesExecutor) windowsVerifyRestore(ctx context.Context, actor hosts.User, hostID, archivePath, targetDir string) error {
	summary, err := inspectArchive(archivePath)
	if err != nil {
		return err
	}
	var script strings.Builder
	script.WriteString("Set-Location -LiteralPath " + psQuote(targetDir) + "\nif (-not (Test-Path -LiteralPath " + psQuote(summary.topLevel) + ")) { 'missing-top'; exit 3 }\n")
	for _, sample := range summary.samples {
		script.WriteString("$i = Get-Item -LiteralPath " + psQuote(sample.name) + " -Force -ErrorAction SilentlyContinue; if ($i) { [string]$i.Length } else { '-' }\n")
	}
	output, err := e.windowsRun(ctx, actor, hostID, script.String(), 2*time.Minute)
	if err != nil {
		return fmt.Errorf("restored tree verification failed: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(output, "\r", "")), "\n")
	if len(summary.samples) > 0 && len(lines) < len(summary.samples) {
		return fmt.Errorf("%w: restored tree verification returned incomplete output", ErrInvalid)
	}
	offset := len(lines) - len(summary.samples)
	for index, sample := range summary.samples {
		if got := strings.TrimSpace(lines[offset+index]); got != strconv.FormatInt(sample.size, 10) {
			return fmt.Errorf("%w: restored file %s has size %s, archive has %d", ErrInvalid, sample.name, got, sample.size)
		}
	}
	return nil
}
