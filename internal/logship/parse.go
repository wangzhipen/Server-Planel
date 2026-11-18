// Package logship is the Agent's half of log audit (LA1): it reads security
// events from the host (journald or auth logs, package logs, the Windows
// event log, Docker events), turns them into protocol.LogEvent, numbers them
// per source, keeps them in a bounded on-disk buffer and ships them to the
// panel. Secrets are redacted before an event leaves the host.
package logship

import (
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// Kinds, matching internal/logaudit.
const (
	KindLoginSuccess     = "login_success"
	KindLoginFailure     = "login_failure"
	KindPrivilege        = "privilege"
	KindAccountCreated   = "account_created"
	KindAccountDeleted   = "account_deleted"
	KindAccountChanged   = "account_changed"
	KindGroupChanged     = "group_changed"
	KindServiceInstalled = "service_installed"
	KindTaskCreated      = "task_created"
	KindPackageChanged   = "package_changed"
	KindLogCleared       = "log_cleared"
	KindContainerExec    = "container_exec"
	KindContainer        = "container_lifecycle"
	KindVolumeRemoved    = "volume_removed"
	KindImageRemoved     = "image_removed"
	KindAgentStart       = "agent_start"
	KindAgentStop        = "agent_stop"
	KindClockJump        = "clock_jump"
	// KindAgentCommand is one entry of the Agent's command ledger.
	KindAgentCommand = "agent_command"
)

const (
	success = "success"
	failure = "failure"
)

var (
	sshAccepted   = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port (\d+)`)
	sshFailed     = regexp.MustCompile(`^Failed (\S+) for (\S+) from (\S+) port (\d+)`)
	sshInvalid    = regexp.MustCompile(`^Invalid user (\S*) from (\S+)(?: port (\d+))?`)
	sudoCommand   = regexp.MustCompile(`^\s*(\S+) : (?:(.*?) ; )?TTY=(\S+) ; PWD=(.*?) ; USER=(\S+) ;(?: [A-Z]+=\S+ ;)* COMMAND=(.*)$`)
	sudoAuthFail  = regexp.MustCompile(`pam_unix\(sudo:auth\): authentication failure;.*\bruser=(\S*)`)
	suOpened      = regexp.MustCompile(`pam_unix\(su(?:-l)?:session\): session opened for user (\S+?)(?:\(uid=\d+\))? by (\S*?)(?:\(uid=\d+\))?$`)
	suFailed      = regexp.MustCompile(`^FAILED SU \(to (\S+)\) (\S+) on`)
	suAuthFail    = regexp.MustCompile(`pam_unix\(su(?:-l)?:auth\): authentication failure;.*\bruser=(\S*).*\buser=(\S+)`)
	userNew       = regexp.MustCompile(`^new user: name=([^,\s]+)`)
	groupNew      = regexp.MustCompile(`^new group: name=([^,\s]+)`)
	userDelete    = regexp.MustCompile(`^delete user '([^']+)'`)
	groupDelete   = regexp.MustCompile(`^(?:group '([^']+)' removed|removed group '([^']+)')`)
	userChange    = regexp.MustCompile(`^change user '([^']+)' (.+)$`)
	groupAdd      = regexp.MustCompile(`^add '([^']+)' to (?:shadow )?group '([^']+)'`)
	groupRemove   = regexp.MustCompile(`^delete '([^']+)' from (?:shadow )?group '([^']+)'`)
	passwdChanged = regexp.MustCompile(`pam_unix\((?:passwd|chpasswd):chauthtok\): password changed for (\S+)`)
	loginRoot     = regexp.MustCompile(`^ROOT LOGIN ON (\S+)`)
	loginUser     = regexp.MustCompile(`^LOGIN ON (\S+) BY (\S+)`)
)

func ev(kind, actor, origin, target, outcome, message string, fields map[string]string) protocol.LogEvent {
	if fields == nil {
		fields = map[string]string{}
	}
	return protocol.LogEvent{Kind: kind, Actor: actor, Origin: origin, Target: target, Outcome: outcome, Message: message, Fields: fields}
}

func login(kind, method, user, origin, port, message string) protocol.LogEvent {
	outcome := success
	if kind == KindLoginFailure {
		outcome = failure
	}
	fields := map[string]string{"method": method, "service": "sshd"}
	if port != "" {
		fields["port"] = port
	}
	if user == "root" {
		fields["root"] = "true"
	}
	return ev(kind, user, origin, user, outcome, message, fields)
}

// ParseSyslog turns one auth-facility message into an event. program is the
// syslog identifier (sshd, sudo, su, useradd...). It returns false for the
// many messages that are not audit events.
func ParseSyslog(program, message string) (protocol.LogEvent, bool) {
	message = strings.TrimSpace(message)
	program = strings.ToLower(strings.TrimSpace(program))
	switch {
	case program == "sshd" || strings.HasPrefix(program, "sshd-"):
		if m := sshAccepted.FindStringSubmatch(message); m != nil {
			return login(KindLoginSuccess, m[1], m[2], m[3], m[4], message), true
		}
		if m := sshFailed.FindStringSubmatch(message); m != nil {
			if strings.HasPrefix(m[2], "invalid") {
				// "Failed password for invalid user x": the "Invalid user"
				// line before it is the one counted.
				return protocol.LogEvent{}, false
			}
			return login(KindLoginFailure, m[1], m[2], m[3], m[4], message), true
		}
		if m := sshInvalid.FindStringSubmatch(message); m != nil {
			event := login(KindLoginFailure, "invalid_user", m[1], m[2], m[3], message)
			event.Fields["invalidUser"] = "true"
			return event, true
		}
	case program == "sudo":
		if m := sudoCommand.FindStringSubmatch(message); m != nil {
			outcome, fields := success, map[string]string{"tool": "sudo", "tty": m[3], "pwd": m[4], "command": audit.Redact(m[6])}
			if strings.Contains(m[2], "NOT in sudoers") || strings.Contains(m[2], "incorrect password") || strings.Contains(m[2], "command not allowed") {
				outcome, fields["reason"] = failure, strings.TrimSpace(m[2])
			}
			return ev(KindPrivilege, m[1], "", m[5], outcome, message, fields), true
		}
		if m := sudoAuthFail.FindStringSubmatch(message); m != nil {
			return ev(KindPrivilege, m[1], "", "root", failure, message, map[string]string{"tool": "sudo"}), true
		}
	case program == "su":
		if m := suOpened.FindStringSubmatch(message); m != nil {
			return ev(KindPrivilege, m[2], "", m[1], success, message, map[string]string{"tool": "su"}), true
		}
		if m := suFailed.FindStringSubmatch(message); m != nil {
			return ev(KindPrivilege, m[2], "", m[1], failure, message, map[string]string{"tool": "su"}), true
		}
		if m := suAuthFail.FindStringSubmatch(message); m != nil {
			return ev(KindPrivilege, m[1], "", m[2], failure, message, map[string]string{"tool": "su"}), true
		}
	case program == "useradd" || program == "adduser":
		if m := userNew.FindStringSubmatch(message); m != nil {
			return ev(KindAccountCreated, "", "", m[1], success, message, map[string]string{"tool": program}), true
		}
	case program == "groupadd" || program == "addgroup":
		if m := groupNew.FindStringSubmatch(message); m != nil {
			return ev(KindGroupChanged, "", "", m[1], success, message, map[string]string{"tool": program, "change": "created"}), true
		}
	case program == "userdel" || program == "deluser":
		if m := userDelete.FindStringSubmatch(message); m != nil {
			return ev(KindAccountDeleted, "", "", m[1], success, message, map[string]string{"tool": program}), true
		}
	case program == "groupdel":
		if m := groupDelete.FindStringSubmatch(message); m != nil {
			return ev(KindGroupChanged, "", "", m[1]+m[2], success, message, map[string]string{"tool": program, "change": "deleted"}), true
		}
	case program == "usermod" || program == "gpasswd":
		if m := groupAdd.FindStringSubmatch(message); m != nil {
			return ev(KindGroupChanged, "", "", m[1], success, message, map[string]string{"tool": program, "change": "added", "group": m[2]}), true
		}
		if m := groupRemove.FindStringSubmatch(message); m != nil {
			return ev(KindGroupChanged, "", "", m[1], success, message, map[string]string{"tool": program, "change": "removed", "group": m[2]}), true
		}
		if m := userChange.FindStringSubmatch(message); m != nil {
			return ev(KindAccountChanged, "", "", m[1], success, message, map[string]string{"tool": program, "change": m[2]}), true
		}
	case program == "passwd" || program == "chpasswd" || program == "chage":
		if m := passwdChanged.FindStringSubmatch(message); m != nil {
			return ev(KindAccountChanged, "", "", m[1], success, message, map[string]string{"tool": program, "change": "password"}), true
		}
	case program == "login":
		if m := loginRoot.FindStringSubmatch(message); m != nil {
			return ev(KindLoginSuccess, "root", m[1], "root", success, message, map[string]string{"service": "console", "root": "true"}), true
		}
		if m := loginUser.FindStringSubmatch(message); m != nil {
			return ev(KindLoginSuccess, m[2], m[1], m[2], success, message, map[string]string{"service": "console"}), true
		}
	}
	return protocol.LogEvent{}, false
}

var (
	dpkgLine = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) (install|upgrade|remove|purge) (\S+) (\S+) (\S+)`)
	dnfLine  = regexp.MustCompile(`^(\S+) SUBDEBUG (Installed|Upgrade|Upgraded|Erase|Erased|Reinstall|Reinstalled|Downgrade|Downgraded): (\S+)`)
)

// ParsePackageLine turns a dpkg.log or dnf.rpm.log line into an event and its
// timestamp text (local time without zone for dpkg).
func ParsePackageLine(line string) (protocol.LogEvent, string, bool) {
	if m := dpkgLine.FindStringSubmatch(line); m != nil {
		version := m[5]
		if m[2] == "remove" || m[2] == "purge" {
			version = m[4]
		}
		return ev(KindPackageChanged, "", "", m[3], success, strings.TrimSpace(line), map[string]string{"action": m[2], "version": version, "tool": "dpkg"}), m[1], true
	}
	if m := dnfLine.FindStringSubmatch(line); m != nil {
		action := strings.ToLower(m[2])
		switch action {
		case "installed":
			action = "install"
		case "upgrade", "upgraded":
			action = "upgrade"
		case "erase", "erased":
			action = "remove"
		case "reinstall", "reinstalled":
			action = "reinstall"
		case "downgrade", "downgraded":
			action = "downgrade"
		}
		return ev(KindPackageChanged, "", "", m[3], success, strings.TrimSpace(line), map[string]string{"action": action, "tool": "dnf"}), m[1], true
	}
	return protocol.LogEvent{}, "", false
}
