package hostsoft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

// Trial kinds (design O1) for the files this package edits: a known
// configuration file, a systemd unit and a Compose project. Capture copies
// the file(s) to a private backup on the host; Restore copies them back
// and makes them take effect again.

const (
	TrialConfig  = "config"
	TrialUnit    = "unit"
	TrialCompose = "compose"
	// TrialFile is any file a person or the AI edits, with the service
	// it belongs to.
	TrialFile = "file"
)

// Where Capture keeps its copies (variables so tests can move them).
var (
	trialBackupRoot     = "/var/backups/server-panel/trials"
	trialBackupFallback = "/tmp/server-panel-trials"
)

// trialRef is what Capture saved.
type trialRef struct {
	// Files maps a path on the host to its backup ("" when it did not
	// exist, so Restore removes it).
	Files map[string]string `json:"files"`
	// Up: the watched service was running when the change began.
	Up bool `json:"up"`
	// Path is the configuration file or unit path found at capture time.
	Path string `json:"path,omitempty"`
	// Service is reloaded after a revert (file kind).
	Service string `json:"service,omitempty"`
}

func (r trialRef) encode() string {
	data, _ := json.Marshal(r)
	return string(data)
}

func decodeRef(raw string) (trialRef, error) {
	var ref trialRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil || len(ref.Files) == 0 {
		return trialRef{}, errors.New("the saved copy is unreadable")
	}
	return ref, nil
}

// TrialKinds builds the trial kinds over this service. User is the account
// the panel acts as when it reverts on its own; Extra adds signals for a
// host (its sites' probes and 5xx share) to the web-facing kinds.
type TrialKinds struct {
	Service *Service
	User    hosts.User
	Extra   func(hostID string) []healthwatch.Signal
}

func (k TrialKinds) All() []trial.Trialable {
	return []trial.Trialable{configTrial{k}, unitTrial{k}, composeTrial{k}, fileTrial{k}}
}

// backup copies files to one stamped directory and prints "SAVED <path>
// <backup>" or "NONE <path>" for each; it never changes the originals.
func (k TrialKinds) backup(ctx context.Context, hostID string, files []string) (map[string]string, error) {
	script := `S=$(date +%Y%m%d%H%M%S)-$$; D=""
for R in ` + trialBackupRoot + ` ` + trialBackupFallback + `; do if mkdir -p "$R/$S" 2>/dev/null && chmod 700 "$R" "$R/$S" 2>/dev/null; then D="$R/$S"; break; fi; done
[ -n "$D" ] || { echo "__FAILED__ no place to keep the copy"; exit 0; }
find ` + trialBackupRoot + ` ` + trialBackupFallback + ` -mindepth 1 -maxdepth 1 -mtime +14 -exec rm -rf {} + 2>/dev/null
`
	for index, file := range files {
		quoted := shellQuote(file)
		target := `"$D/` + fmt.Sprint(index) + `"`
		script += `if [ -e ` + quoted + ` ]; then cp -p ` + quoted + ` ` + target + ` && printf 'SAVED %s\n' ` + target + ` || echo "__FAILED__ could not copy ` + strings.ReplaceAll(path.Base(file), `"`, "") + `"; else echo NONE; fi
`
	}
	output, err := k.Service.run(ctx, k.User, hostID, script, 60*time.Second)
	if err != nil {
		return nil, fmt.Errorf("could not save a copy, nothing was changed: %w", err)
	}
	saved := map[string]string{}
	index := 0
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SAVED "):
			if index < len(files) {
				saved[files[index]] = strings.TrimPrefix(line, "SAVED ")
			}
			index++
		case line == "NONE":
			if index < len(files) {
				saved[files[index]] = ""
			}
			index++
		}
	}
	if index != len(files) {
		return nil, errors.New("could not save a copy, nothing was changed")
	}
	return saved, nil
}

// restoreScript copies every file back (or removes one that was new).
func restoreScript(ref trialRef) string {
	script := ""
	for file, backup := range ref.Files {
		quoted := shellQuote(file)
		if backup == "" {
			script += `rm -f ` + quoted + ` || echo "__FAILED__ could not remove ` + strings.ReplaceAll(path.Base(file), `"`, "") + `"
`
			continue
		}
		script += `if [ -e ` + shellQuote(backup) + ` ]; then cat ` + shellQuote(backup) + ` > ` + quoted + ` || echo "__FAILED__ could not write ` + strings.ReplaceAll(path.Base(file), `"`, "") + `"; else echo "__FAILED__ the saved copy is gone"; fi
`
	}
	return script
}

func (k TrialKinds) spec(hostID string, signals ...healthwatch.Signal) healthwatch.Spec {
	spec := healthwatch.Spec{Target: healthwatch.Target{Kind: "host", HostID: hostID}}
	spec.Signals = append(spec.Signals, signals...)
	return spec
}

func (k TrialKinds) web(hostID string) []healthwatch.Signal {
	if k.Extra == nil {
		return nil
	}
	return k.Extra(hostID)
}

// activeScript prints UP when any unit matching the patterns is active.
func activeScript(patterns string) string {
	return `for P in ` + patterns + `; do if systemctl list-units --type=service --state=active --no-legend "$P" 2>/dev/null | grep -q .; then echo UP; break; fi; done; true`
}

// ActiveSignal is a service up/down signal over unit patterns; the reader
// answers it with systemctl.
func ActiveSignal(patterns, label string) healthwatch.Signal {
	signal := healthwatch.ServiceActive(label)
	signal.Name = "active:" + patterns
	return signal
}

// configTrial: a known configuration file (Object is its id: nginx, php,
// mysql, postgresql, redis, docker).
type configTrial struct{ k TrialKinds }

func (configTrial) Kind() string         { return TrialConfig }
func (configTrial) CutsConnection() bool { return false }

// configUnits are the services a configuration belongs to.
var configUnits = map[string]string{
	"nginx":      "nginx.service",
	"php":        "'php*fpm*.service'",
	"mysql":      "mysql.service mysqld.service mariadb.service",
	"postgresql": "'postgresql*.service'",
	"redis":      "redis.service redis-server.service",
	"docker":     "docker.service",
}

func (t configTrial) Capture(ctx context.Context, target trial.Target) (string, error) {
	spec, ok := configSpec(target.Object)
	if !ok {
		return "", invalid("未知的配置文件")
	}
	file, err := t.k.Service.find(ctx, t.k.User, target.HostID, spec)
	if err != nil {
		return "", err
	}
	if !file.Exists {
		return "", invalid("这台主机上没有找到这个配置文件")
	}
	files, err := t.k.backup(ctx, target.HostID, []string{file.Path})
	if err != nil {
		return "", err
	}
	up := false
	if units := configUnits[spec.ID]; units != "" {
		output, _ := t.k.Service.run(ctx, t.k.User, target.HostID, activeScript(units), 30*time.Second)
		up = strings.Contains(output, "UP")
	}
	return trialRef{Files: files, Up: up, Path: file.Path}.encode(), nil
}

func (t configTrial) Restore(ctx context.Context, target trial.Target, raw string) error {
	ref, err := decodeRef(raw)
	if err != nil {
		return err
	}
	spec, ok := configSpec(target.Object)
	if !ok {
		return invalid("未知的配置文件")
	}
	script := restoreScript(ref)
	if spec.Apply != "" {
		script += `F=` + shellQuote(ref.Path) + `; ( ` + spec.Apply + ` ) >/dev/null 2>&1 || echo "__FAILED__ the file is back but reloading failed"
`
	}
	_, err = t.k.Service.run(ctx, t.k.User, target.HostID, script, 3*time.Minute)
	return err
}

func (t configTrial) Signals(target trial.Target, raw string) healthwatch.Spec {
	ref, _ := decodeRef(raw)
	signals := []healthwatch.Signal{}
	if units := configUnits[target.Object]; units != "" && ref.Up {
		label := target.Label
		if label == "" {
			label = target.Object
		}
		signals = append(signals, ActiveSignal(units, label))
	}
	if target.Object == "nginx" || target.Object == "php" {
		signals = append(signals, t.k.web(target.HostID)...)
	}
	return t.k.spec(target.HostID, signals...)
}

// unitTrial: a systemd unit (Object is the unit name).
type unitTrial struct{ k TrialKinds }

func (unitTrial) Kind() string         { return TrialUnit }
func (unitTrial) CutsConnection() bool { return false }

func (t unitTrial) Capture(ctx context.Context, target trial.Target) (string, error) {
	name, err := serviceUnit(target.Object)
	if err != nil {
		return "", err
	}
	files, err := t.k.backup(ctx, target.HostID, []string{unitDir + "/" + name})
	if err != nil {
		return "", err
	}
	output, _ := t.k.Service.run(ctx, t.k.User, target.HostID, `systemctl is-active `+shellQuote(name)+` 2>/dev/null; true`, 30*time.Second)
	return trialRef{Files: files, Up: strings.TrimSpace(output) == "active"}.encode(), nil
}

func (t unitTrial) Restore(ctx context.Context, target trial.Target, raw string) error {
	ref, err := decodeRef(raw)
	if err != nil {
		return err
	}
	name, err := serviceUnit(target.Object)
	if err != nil {
		return err
	}
	script := restoreScript(ref) + "systemctl daemon-reload\n"
	if ref.Up {
		script += `systemctl restart ` + shellQuote(name) + ` || echo "__FAILED__ the unit is back but did not start"` + "\n"
	}
	_, err = t.k.Service.run(ctx, t.k.User, target.HostID, script, 2*time.Minute)
	return err
}

func (t unitTrial) Signals(target trial.Target, raw string) healthwatch.Spec {
	ref, _ := decodeRef(raw)
	if !ref.Up {
		return t.k.spec(target.HostID)
	}
	name, _ := serviceUnit(target.Object)
	return t.k.spec(target.HostID, ActiveSignal(shellQuote(name), target.Object))
}

// composeTrial: a Compose project (Object is the compose file path); its
// .env is saved with it.
type composeTrial struct{ k TrialKinds }

func (composeTrial) Kind() string         { return TrialCompose }
func (composeTrial) CutsConnection() bool { return false }

func composeRunning(file string) string {
	return composeCmd + `cd ` + shellQuote(path.Dir(file)) + ` && [ -n "$($DC -f ` + shellQuote(file) + ` ps --status running -q 2>/dev/null)" ] && echo UP; true`
}

func (t composeTrial) Capture(ctx context.Context, target trial.Target) (string, error) {
	file, err := checkComposeFile(target.Object)
	if err != nil {
		return "", err
	}
	files, err := t.k.backup(ctx, target.HostID, []string{file, path.Join(path.Dir(file), ".env")})
	if err != nil {
		return "", err
	}
	if files[file] == "" {
		return "", invalid("找不到 Compose 文件 %s", file)
	}
	output, _ := t.k.Service.run(ctx, t.k.User, target.HostID, composeRunning(file), 60*time.Second)
	return trialRef{Files: files, Up: strings.Contains(output, "UP"), Path: file}.encode(), nil
}

func (t composeTrial) Restore(ctx context.Context, target trial.Target, raw string) error {
	ref, err := decodeRef(raw)
	if err != nil {
		return err
	}
	script := restoreScript(ref)
	if ref.Up {
		script += composeCmd + `cd ` + shellQuote(path.Dir(ref.Path)) + ` && $DC -f ` + shellQuote(ref.Path) + ` up -d --remove-orphans >/dev/null 2>&1 || echo "__FAILED__ the files are back but up -d failed"` + "\n"
	}
	_, err = t.k.Service.run(ctx, t.k.User, target.HostID, script, 5*time.Minute)
	return err
}

func (t composeTrial) Signals(target trial.Target, raw string) healthwatch.Spec {
	ref, _ := decodeRef(raw)
	if !ref.Up {
		return t.k.spec(target.HostID, t.k.web(target.HostID)...)
	}
	signal := healthwatch.ServiceActive(path.Base(path.Dir(ref.Path)))
	signal.Name = "compose:" + ref.Path
	return t.k.spec(target.HostID, append([]healthwatch.Signal{signal}, t.k.web(target.HostID)...)...)
}

// fileTrial: one file (Object is its absolute path), optionally with the
// systemd service it belongs to (Target.Service).
type fileTrial struct{ k TrialKinds }

func (fileTrial) Kind() string         { return TrialFile }
func (fileTrial) CutsConnection() bool { return false }

var trialServiceName = regexp.MustCompile(`^[A-Za-z0-9@._-]{1,120}$`)

func cleanTrialFile(raw string) (string, error) {
	file := path.Clean(strings.TrimSpace(raw))
	if !strings.HasPrefix(file, "/") || file == "/" || strings.ContainsRune(file, 0) {
		return "", invalid("文件路径无效")
	}
	return file, nil
}

func (t fileTrial) Capture(ctx context.Context, target trial.Target) (string, error) {
	file, err := cleanTrialFile(target.Object)
	if err != nil {
		return "", err
	}
	service := strings.TrimSpace(target.Service)
	if service != "" && !trialServiceName.MatchString(service) {
		return "", invalid("服务名无效")
	}
	files, err := t.k.backup(ctx, target.HostID, []string{file})
	if err != nil {
		return "", err
	}
	up := false
	if service != "" {
		output, _ := t.k.Service.run(ctx, t.k.User, target.HostID, `systemctl is-active `+shellQuote(service)+` 2>/dev/null; true`, 30*time.Second)
		up = strings.TrimSpace(output) == "active"
	}
	return trialRef{Files: files, Up: up, Path: file, Service: service}.encode(), nil
}

func (t fileTrial) Restore(ctx context.Context, target trial.Target, raw string) error {
	ref, err := decodeRef(raw)
	if err != nil {
		return err
	}
	script := restoreScript(ref)
	if strings.HasPrefix(ref.Path, "/etc/systemd/") {
		script += "systemctl daemon-reload\n"
	}
	if ref.Service != "" && trialServiceName.MatchString(ref.Service) && ref.Up {
		script += `systemctl reload-or-restart ` + shellQuote(ref.Service) + ` || echo "__FAILED__ the file is back but the service did not reload"` + "\n"
	}
	_, err = t.k.Service.run(ctx, t.k.User, target.HostID, script, 2*time.Minute)
	return err
}

func (t fileTrial) Signals(target trial.Target, raw string) healthwatch.Spec {
	ref, _ := decodeRef(raw)
	signals := []healthwatch.Signal{}
	if ref.Service != "" && ref.Up {
		signals = append(signals, ActiveSignal(shellQuote(ref.Service), ref.Service))
	}
	lower := strings.ToLower(ref.Path + " " + ref.Service)
	if strings.Contains(lower, "nginx") || strings.Contains(lower, "php") || strings.Contains(lower, "apache") || strings.Contains(lower, "httpd") {
		signals = append(signals, t.k.web(target.HostID)...)
	}
	return t.k.spec(target.HostID, signals...)
}

// ReadServiceSignal answers "active:<patterns>" and "compose:<file>" now:
// 1 when up, 0 when down.
func (k TrialKinds) ReadServiceSignal(ctx context.Context, hostID, name string) (float64, bool, error) {
	var script string
	switch {
	case strings.HasPrefix(name, "active:"):
		script = activeScript(strings.TrimPrefix(name, "active:"))
	case strings.HasPrefix(name, "compose:"):
		file, err := checkComposeFile(strings.TrimPrefix(name, "compose:"))
		if err != nil {
			return 0, true, err
		}
		script = composeRunning(file)
	default:
		return 0, false, nil
	}
	output, err := k.Service.run(ctx, k.User, hostID, script, 60*time.Second)
	if err != nil {
		return 0, true, err
	}
	if strings.Contains(output, "UP") {
		return 1, true, nil
	}
	return 0, true, nil
}
