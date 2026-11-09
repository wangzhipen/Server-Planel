//go:build windows

package main

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// exportDiagnostics writes what is needed to find out why a machine
// misbehaves into one zip in Downloads, and returns its path: the lab's
// state, each machine's settings (without its password hash) and logs, the
// logs inside running machines, and the client's lab log lines. The lab's
// SSH key is never included.
func (l *Lab) exportDiagnostics() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "ServerPanel-VMLab-"+time.Now().Format("20060102-150405")+".zip")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	archive := zip.NewWriter(file)
	add := func(name string, data []byte) {
		if writer, err := archive.Create(name); err == nil {
			_, _ = writer.Write(data)
		}
	}
	addJSON := func(name string, value any) {
		data, _ := json.MarshalIndent(value, "", "  ")
		add(name, data)
	}

	engine := l.refreshEngine(true)
	l.mu.Lock()
	settings := l.settings
	jobs := append([]*labJob(nil), l.jobs...)
	l.mu.Unlock()
	addJSON("lab.json", map[string]any{
		"client": Version, "at": time.Now(), "engine": engine, "readiness": l.readiness(),
		"warnings": l.warnings(engine.DiskFree, engine.FreeMB), "settings": settings,
		"storage": l.storage(), "images": l.images(), "jobs": jobs,
	})
	for _, vm := range l.machines() {
		prefix := "machines/" + vm.Name + "-" + vm.ID + "/"
		safe := vm
		safe.PasswordHash = ""
		addJSON(prefix+"vm.json", map[string]any{"machine": safe, "status": l.status(vm)})
		for _, kind := range []string{"qemu", "serial"} {
			if text, err := l.machineLog(vm.ID, kind); err == nil {
				add(prefix+kind+".log", []byte(text))
			}
		}
		if l.running(vm) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			output, err := l.runSSH(ctx, vm, "sudo sh -c 'cloud-init status --long; echo; tail -n 300 /var/log/server-panel-lab.log; echo; tail -n 300 /var/log/cloud-init-output.log; echo; df -h; free -m; systemctl --failed --no-pager'", 30*time.Second)
			cancel()
			if err != nil {
				output += "\n(could not read the logs inside: " + err.Error() + ")"
			}
			add(prefix+"inside.log", []byte(output))
		}
	}
	add("client-vmlab.log", []byte(labLogLines(filepath.Join(dataDir(), "desktop.log"), 2000)))

	if err := archive.Close(); err != nil {
		file.Close()
		os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// labLogLines is the last limit lines of the client's log about the lab.
func labLogLines(path string, limit int) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "vmlab") {
			lines = append(lines, scanner.Text())
			if len(lines) > limit {
				lines = lines[1:]
			}
		}
	}
	return strings.Join(lines, "\n")
}
