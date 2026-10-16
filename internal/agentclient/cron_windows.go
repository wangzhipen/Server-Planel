//go:build windows

package agentclient

import (
	"context"
	"errors"
	"fmt"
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

func cronDir() string { return filepath.Join(os.Getenv("ProgramData"), "ServerPanel", "Agent") }
func cronPath() string { return filepath.Join(cronDir(), "crontab") }
func cronLogPath(name string) string {
	return filepath.Join(cronDir(), "cron-logs", name+".log")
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
func windowsCronOperation(request protocol.OperationRequest) (string, error) {
	action := strings.ToLower(strings.TrimSpace(request.Action))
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
		return tailFile(cronLogPath(request.Name), 200), nil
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

