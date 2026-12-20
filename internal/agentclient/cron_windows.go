//go:build windows

package agentclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Scheduled tasks on Windows keep the panel's crontab format in
// %ProgramData%\ServerPanel\Agent\crontab ("m h dom mon dow command
// # panel:name", "# ... disabled" when paused) so the cron page works
// unchanged; the Agent service runs due entries every minute with cmd.exe as
// SYSTEM and keeps one log per task.

var cronFileMu sync.Mutex

func cronDir() string  { return filepath.Join(os.Getenv("ProgramData"), "ServerPanel", "Agent") }
func cronPath() string { return filepath.Join(cronDir(), "crontab") }
func cronLogPath(name string) string {
	return filepath.Join(cronDir(), "cron-logs", name+".log")
}

func validWindowsCronName(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return !strings.Contains(value, "..")
}

func tailFileBounded(path string, maxLines int, maxBytes int64) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	if size > maxBytes {
		_, _ = file.Seek(size-maxBytes, 0)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

func readCrontab() []string {
	data, err := os.ReadFile(cronPath())
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func writeCrontab(lines []string) error {
	if err := os.MkdirAll(cronDir(), 0o700); err != nil {
		return err
	}
	temp := cronPath() + ".tmp"
	if err := os.WriteFile(temp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(temp, cronPath())
}

type cronLine struct {
	schedule, command, name string
	enabled                 bool
}

// parseCronLine reads one panel entry; the command keeps its \% escapes.
func parseCronLine(line string) (cronLine, bool) {
	text := strings.TrimSpace(line)
	enabled := true
	if strings.HasPrefix(text, "# ") {
		enabled = false
		text = strings.TrimPrefix(text, "# ")
		text = strings.TrimSuffix(text, " disabled")
	}
	index := strings.LastIndex(text, " # panel:")
	if index < 0 {
		return cronLine{}, false
	}
	name := text[index+len(" # panel:"):]
	fields := strings.Fields(text[:index])
	if len(fields) < 6 || name == "" {
		return cronLine{}, false
	}
	schedule := strings.Join(fields[:5], " ")
	rest := strings.TrimSpace(text[:index])
	for i := 0; i < 5; i++ {
		rest = strings.TrimSpace(rest[len(strings.Fields(rest)[0]):])
	}
	return cronLine{schedule: schedule, command: rest, name: name, enabled: enabled}, true
}

func formatCronLine(entry cronLine) string {
	line := entry.schedule + " " + entry.command + " # panel:" + entry.name
	if !entry.enabled {
		return "# " + line + " disabled"
	}
	return line
}

// windowsCronOperation serves the cron area on Windows.
// Scope "system" talks directly to the native Windows Task Scheduler
// (Get-ScheduledTask / Register-ScheduledTask / Start-ScheduledTask);
// scope "user" (default) uses the Agent's crontab file.
func windowsCronOperation(request protocol.OperationRequest) (string, error) {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if strings.EqualFold(strings.TrimSpace(request.Scope), "system") {
		return windowsTaskSchedulerOperation(action, request)
	}
	cronFileMu.Lock()
	defer cronFileMu.Unlock()
	lines := readCrontab()
	find := func() int {
		for index, line := range lines {
			if entry, ok := parseCronLine(line); ok && entry.name == request.Name {
				return index
			}
		}
		return -1
	}
	switch action {
	case "list":
		return strings.Join(lines, "\n"), nil
	case "logs":
		if request.Name == "" {
			return "", nil
		}
		if !validWindowsCronName(request.Name) {
			return "", errors.New("invalid cron job name")
		}
		return tailFileBounded(cronLogPath(request.Name), 200, 512<<10), nil
	case "create", "update":
		entry := cronLine{schedule: strings.Join(strings.Fields(request.Schedule), " "), command: strings.ReplaceAll(request.Command, "%", `\%`), name: request.Name, enabled: true}
		if index := find(); index >= 0 {
			if old, ok := parseCronLine(lines[index]); ok {
				entry.enabled = old.enabled || action == "create"
			}
			lines[index] = formatCronLine(entry)
		} else {
			lines = append(lines, formatCronLine(entry))
		}
		return "saved", writeCrontab(lines)
	case "delete":
		if index := find(); index >= 0 {
			lines = append(lines[:index], lines[index+1:]...)
		}
		return "deleted", writeCrontab(lines)
	case "enable", "disable":
		index := find()
		if index < 0 {
			return "", errors.New("task not found")
		}
		entry, _ := parseCronLine(lines[index])
		entry.enabled = action == "enable"
		lines[index] = formatCronLine(entry)
		return action + "d", writeCrontab(lines)
	case "run":
		command := request.Command
		if index := find(); index >= 0 {
			entry, _ := parseCronLine(lines[index])
			command = strings.ReplaceAll(entry.command, `\%`, "%")
		}
		go runCronCommand(request.Name, command)
		return "started; output goes to the task log", nil
	}
	return "", errOperationInvalid
}

func runWinSchedulerPS(script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	full := "[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); " + script
	out, err := exec.CommandContext(ctx, powershellExecutable(), "-NoProfile", "-NonInteractive", "-Command", full).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			return text, errors.New(text)
		}
		return "", err
	}
	return text, nil
}

func windowsTaskSchedulerOperation(action string, request protocol.OperationRequest) (string, error) {
	switch action {
	case "list":
		return runWinSchedulerPS(`$ErrorActionPreference='SilentlyContinue'
Get-ScheduledTask | Where-Object { $_.TaskPath -notlike '\Microsoft\Windows\*' } | Select-Object -First 200 | ForEach-Object {
  $info = $_ | Get-ScheduledTaskInfo -ErrorAction SilentlyContinue
  $act = $_.Actions | Select-Object -First 1
  $cmd = if ($act) { ($act.Execute + ' ' + $act.Arguments).Trim() } else { '' }
  $cmd = $cmd -replace '\|','/' -replace '[\r\n]+',' '
  $next = if ($info -and $info.NextRunTime -and $info.NextRunTime.Year -gt 2000) { $info.NextRunTime.ToString('yyyy-MM-dd HH:mm') } else { '' }
  $last = if ($info -and $info.LastRunTime -and $info.LastRunTime.Year -gt 2000) { $info.LastRunTime.ToString('yyyy-MM-dd HH:mm') } else { '' }
  Write-Output ('WINTASK|' + $_.TaskPath + '|' + $_.TaskName + '|' + $_.State + '|' + $next + '|' + $last + '|' + $cmd)
}`)
	case "create", "update":
		if !validWindowsCronName(request.Name) {
			return "", errors.New("invalid task name")
		}
		cmdText := strings.TrimSpace(request.Command)
		if cmdText == "" {
			return "", errors.New("command is required")
		}
		trigger := windowsTriggerFromCron(request.Schedule)
		ps := fmt.Sprintf(`$ErrorActionPreference='Stop'
$act = New-ScheduledTaskAction -Execute 'cmd.exe' -Argument %s
$trg = %s
$set = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
Register-ScheduledTask -TaskPath '\ServerPanel\' -TaskName %s -Action $act -Trigger $trg -Settings $set -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
Write-Output 'saved'`, powershellQuote("/d /s /c "+cmdText), trigger, powershellQuote(request.Name))
		return runWinSchedulerPS(ps)
	case "run", "enable", "disable", "delete":
		name := strings.TrimSpace(request.Name)
		if !validWindowsCronName(name) {
			return "", errors.New("invalid task name")
		}
		quoted := powershellQuote(name)
		switch action {
		case "run":
			return runWinSchedulerPS("$t = Get-ScheduledTask -TaskName " + quoted + " -ErrorAction Stop | Select-Object -First 1; Start-ScheduledTask -InputObject $t; Write-Output 'started'")
		case "enable":
			return runWinSchedulerPS("$t = Get-ScheduledTask -TaskName " + quoted + " -ErrorAction Stop | Select-Object -First 1; Enable-ScheduledTask -InputObject $t | Out-Null; Write-Output 'enabled'")
		case "disable":
			return runWinSchedulerPS("$t = Get-ScheduledTask -TaskName " + quoted + " -ErrorAction Stop | Select-Object -First 1; Disable-ScheduledTask -InputObject $t | Out-Null; Write-Output 'disabled'")
		case "delete":
			return runWinSchedulerPS("$t = Get-ScheduledTask -TaskName " + quoted + " -ErrorAction Stop | Where-Object { $_.TaskPath -notlike '\\Microsoft\\*' } | Select-Object -First 1; if (-not $t) { throw 'task not found or protected' }; Unregister-ScheduledTask -InputObject $t -Confirm:$false; Write-Output 'deleted'")
		}
	case "logs":
		name := strings.TrimSpace(request.Name)
		if !validWindowsCronName(name) {
			return "", errors.New("invalid task name")
		}
		quoted := powershellQuote(name)
		return runWinSchedulerPS(`$ErrorActionPreference='SilentlyContinue'
$t = Get-ScheduledTask -TaskName ` + quoted + ` | Select-Object -First 1
if (-not $t) { Write-Output 'Task not found'; exit 0 }
$info = $t | Get-ScheduledTaskInfo
Write-Output ('Task: ' + $t.TaskPath + $t.TaskName + '  State: ' + $t.State)
Write-Output ('LastRun: ' + $info.LastRunTime + '  LastResult: ' + $info.LastTaskResult + '  NextRun: ' + $info.NextRunTime)
Write-Output '---'
Get-WinEvent -LogName 'Microsoft-Windows-TaskScheduler/Operational' -MaxEvents 400 -ErrorAction SilentlyContinue | Where-Object { $_.Message -match [regex]::Escape($t.TaskName) } | Select-Object -First 50 | Sort-Object TimeCreated | ForEach-Object { $_.TimeCreated.ToString('yyyy-MM-dd HH:mm:ss') + ' [' + $_.Id + '] ' + (($_.Message -split [char]10 | ForEach-Object { $_.Trim() } | Where-Object { $_ }) -join ' ') }`)
	}
	return "", errOperationInvalid
}

func windowsTriggerFromCron(expr string) string {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return "New-ScheduledTaskTrigger -Daily -At '03:00'"
	}
	min, hour, _, _, dow := fields[0], fields[1], fields[2], fields[3], fields[4]
	if strings.HasPrefix(min, "*/") && hour == "*" {
		n := strings.TrimPrefix(min, "*/")
		if n != "" {
			return fmt.Sprintf("New-ScheduledTaskTrigger -Once -At (Get-Date) -RepetitionInterval (New-TimeSpan -Minutes %s) -RepetitionDuration ([TimeSpan]::MaxValue)", n)
		}
	}
	if hour == "*" {
		return "New-ScheduledTaskTrigger -Once -At (Get-Date) -RepetitionInterval (New-TimeSpan -Hours 1) -RepetitionDuration ([TimeSpan]::MaxValue)"
	}
	hh, mm := "03", "00"
	if len(hour) <= 2 && hour != "*" {
		if len(hour) == 1 {
			hh = "0" + hour
		} else {
			hh = hour
		}
	}
	if len(min) <= 2 && min != "*" {
		if len(min) == 1 {
			mm = "0" + min
		} else {
			mm = min
		}
	}
	at := hh + ":" + mm
	if dow != "*" {
		days := map[string]string{"0": "Sunday", "1": "Monday", "2": "Tuesday", "3": "Wednesday", "4": "Thursday", "5": "Friday", "6": "Saturday", "7": "Sunday"}
		if day, ok := days[dow]; ok {
			return fmt.Sprintf("New-ScheduledTaskTrigger -Weekly -DaysOfWeek %s -At '%s'", day, at)
		}
	}
	return fmt.Sprintf("New-ScheduledTaskTrigger -Daily -At '%s'", at)
}

func tailFile(path string, lines int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimRight(string(data), "\r\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}

// runCronCommand runs one task with cmd.exe and appends to its log (rotated
// at 1 MB).
func runCronCommand(name, command string) {
	path := cronLogPath(name)
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		_ = os.Rename(path, path+".1")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	started := time.Now()
	fmt.Fprintf(file, "==== %s start\r\n", started.Format("2006-01-02 15:04:05"))
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/s", "/c", command)
	cmd.Stdout, cmd.Stderr = file, file
	cmd.Dir = os.Getenv("SystemRoot")
	err = cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		code = -1
		fmt.Fprintf(file, "%v\r\n", err)
	}
	fmt.Fprintf(file, "==== %s exit %d (%s)\r\n", time.Now().Format("2006-01-02 15:04:05"), code, time.Since(started).Round(time.Second))
}

// StartWindowsCron runs due crontab entries at the top of every minute.
func StartWindowsCron(ctx context.Context) {
	go func() {
		for {
			now := time.Now()
			next := now.Truncate(time.Minute).Add(time.Minute)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(next)):
			}
			cronFileMu.Lock()
			lines := readCrontab()
			cronFileMu.Unlock()
			for _, line := range lines {
				entry, ok := parseCronLine(line)
				if !ok || !entry.enabled || !cronMatches(entry.schedule, next) {
					continue
				}
				log.Printf("cron: running %s", entry.name)
				go runCronCommand(entry.name, strings.ReplaceAll(entry.command, `\%`, "%"))
			}
		}
	}()
}
