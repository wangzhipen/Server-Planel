package operations

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Visual systemd unit generator: validates inputs against injection/newlines
// and renders a hardened systemd .service unit file ready for review & apply.

var (
	systemdUnitNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._@-]{0,63}$`)
	systemdUserRe     = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,32}$`)
	systemdLimitRe    = regexp.MustCompile(`^[0-9]+([KMGTP%]|%)$`)
)

type SystemdUnitSpec struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	WorkingDir  string            `json:"workingDir,omitempty"`
	ExecStart   string            `json:"execStart"`
	User        string            `json:"user,omitempty"`
	Restart     string            `json:"restart,omitempty"` // on-failure | always | no
	MemoryMax   string            `json:"memoryMax,omitempty"`
	CPUQuota    string            `json:"cpuQuota,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
}

type SystemdUnitPreview struct {
	UnitName string `json:"unitName"`
	UnitPath string `json:"unitPath"`
	Content  string `json:"content"`
}

func RenderSystemdUnit(spec SystemdUnitSpec) (SystemdUnitPreview, error) {
	name := strings.TrimSuffix(strings.TrimSpace(spec.Name), ".service")
	if !systemdUnitNameRe.MatchString(name) {
		return SystemdUnitPreview{}, errors.New("invalid systemd unit name")
	}
	execStart := strings.TrimSpace(spec.ExecStart)
	if execStart == "" || strings.ContainsAny(execStart, "\r\n") {
		return SystemdUnitPreview{}, errors.New("execStart is required and must be single-line")
	}
	if strings.ContainsAny(spec.Description, "\r\n") || strings.ContainsAny(spec.WorkingDir, "\r\n") {
		return SystemdUnitPreview{}, errors.New("description and workingDir must be single-line")
	}
	user := strings.TrimSpace(spec.User)
	if user != "" && !systemdUserRe.MatchString(user) {
		return SystemdUnitPreview{}, errors.New("invalid linux user name")
	}
	restart := strings.TrimSpace(spec.Restart)
	switch restart {
	case "", "on-failure":
		restart = "on-failure"
	case "always", "no":
	default:
		return SystemdUnitPreview{}, errors.New("restart must be on-failure, always, or no")
	}
	memMax := strings.TrimSpace(spec.MemoryMax)
	if memMax != "" && !systemdLimitRe.MatchString(memMax) {
		return SystemdUnitPreview{}, errors.New("invalid memoryMax (e.g. 512M, 2G)")
	}
	cpuQuota := strings.TrimSpace(spec.CPUQuota)
	if cpuQuota != "" && !systemdLimitRe.MatchString(cpuQuota) {
		return SystemdUnitPreview{}, errors.New("invalid cpuQuota (e.g. 100%, 200%)")
	}

	desc := strings.TrimSpace(spec.Description)
	if desc == "" {
		desc = name + " service (managed by Server Panel)"
	}

	var b strings.Builder
	b.WriteString("[Unit]\n")
	fmt.Fprintf(&b, "Description=%s\n", desc)
	b.WriteString("After=network-online.target\nWants=network-online.target\n\n")
	b.WriteString("[Service]\nType=simple\n")
	if user != "" {
		fmt.Fprintf(&b, "User=%s\n", user)
	}
	if wd := strings.TrimSpace(spec.WorkingDir); wd != "" {
		fmt.Fprintf(&b, "WorkingDirectory=%s\n", wd)
	}
	fmt.Fprintf(&b, "ExecStart=%s\n", execStart)
	fmt.Fprintf(&b, "Restart=%s\nRestartSec=5\n", restart)
	if memMax != "" {
		fmt.Fprintf(&b, "MemoryMax=%s\n", memMax)
	}
	if cpuQuota != "" {
		fmt.Fprintf(&b, "CPUQuota=%s\n", cpuQuota)
	}
	for k, v := range spec.Env {
		if strings.ContainsAny(k+v, "\r\n") || strings.TrimSpace(k) == "" {
			continue
		}
		fmt.Fprintf(&b, "Environment=%q\n", k+"="+v)
	}
	b.WriteString("\n[Install]\nWantedBy=multi-user.target\n")

	unitName := name + ".service"
	return SystemdUnitPreview{
		UnitName: unitName,
		UnitPath: "/etc/systemd/system/" + unitName,
		Content:  b.String(),
	}, nil
}
