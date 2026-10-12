package hostexec

import (
	"strings"
)

// readOnlyPrograms may run without a human confirmation. Each entry is a
// diagnostic that does not change host state with the arguments it accepts;
// arguments that would change state are rejected by readOnlyArgs.
var readOnlyPrograms = map[string]bool{
	"df": true, "free": true, "uptime": true, "uname": true, "hostname": true, "hostnamectl": true,
	"cat": true, "tail": true, "head": true, "grep": true, "egrep": true, "zgrep": true, "less": false,
	"ps": true, "top": true, "pgrep": true, "pstree": true, "ss": true, "netstat": true, "ip": true, "ifconfig": true,
	"lsblk": true, "blkid": true, "du": true, "ls": true, "stat": true, "file": true, "wc": true, "sort": true, "uniq": true,
	"cut": true, "tr": true, "column": true, "systemctl": true, "journalctl": true, "dmesg": true, "docker": true,
	"who": true, "w": true, "last": true, "lastb": true, "vmstat": true, "iostat": true, "mpstat": true, "pidstat": true,
	"sar": true, "lscpu": true, "lsmem": true, "nproc": true, "date": true, "timedatectl": true, "id": true,
	"getenforce": true, "sestatus": true, "firewall-cmd": true, "iptables": true, "mount": true, "findmnt": true,
	"lsof": true, "nginx": true, "php": true, "mysql": false, "redis-cli": false, "java": true, "python": false,
	"which": true, "whereis": true, "type": true, "rpm": true, "dpkg": true, "yum": true, "apt": true, "dnf": true,
	"ping": true, "curl": true, "dig": true, "nslookup": true, "host": true, "traceroute": true, "tracepath": true,
	"openssl": true, "sha256sum": true, "md5sum": true, "readlink": true, "realpath": true, "basename": true,
	"dirname": true, "env": false, "printenv": false, "crontab": true, "getent": true, "ulimit": true, "sysctl": true,
	"lsmod": true, "modinfo": true, "dmidecode": true, "lspci": true, "lsusb": true, "sensors": true, "smartctl": true,
	"swapon": true, "awk": false, "sed": false, "find": true, "tree": true, "echo": true, "printf": true, "true": true,
	"test": true, "nl": true, "fold": true, "rev": true, "base64": false, "xargs": false, "kubectl": true,
}

// dangerousFragments are rejected anywhere in a read-only candidate:
// redirection, command chaining and substitution would let one allowed
// program start another, unchecked one.
var dangerousFragments = []string{">", "<", ";", "&", "`", "$(", "${", "\n", "\r", "||"}

// sensitiveFragments mark reads that would copy secrets into an AI provider
// prompt; such commands always need the operator's approval.
var sensitiveFragments = []string{"shadow", "gshadow", "id_rsa", "id_ed25519", "id_ecdsa", ".ssh/", "authorized_keys", ".pem", ".key", "password", "passwd-", "secret", "token", "credential", "/etc/server-panel", ".env", "private", ".pgpass", ".my.cnf", "kubeconfig", ".kube/"}

// ReadOnly reports whether command is a diagnostic pipeline that may run
// without a confirmation. It is deliberately conservative: anything it
// cannot prove harmless needs the operator's approval.
func ReadOnly(command string) bool {
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 2048 {
		return false
	}
	for _, fragment := range dangerousFragments {
		if strings.Contains(command, fragment) {
			return false
		}
	}
	lower := strings.ToLower(command)
	for _, fragment := range sensitiveFragments {
		if strings.Contains(lower, fragment) {
			return false
		}
	}
	for _, segment := range strings.Split(command, "|") {
		fields := strings.Fields(segment)
		if len(fields) == 0 {
			return false
		}
		if fields[0] == "sudo" {
			return false
		}
		program := fields[0]
		if index := strings.LastIndex(program, "/"); index >= 0 {
			program = program[index+1:]
		}
		if !readOnlyPrograms[program] || !readOnlyArgs(program, fields[1:]) {
			return false
		}
	}
	return true
}

func hasAny(args []string, values ...string) bool {
	for _, arg := range args {
		for _, value := range values {
			if arg == value || strings.HasPrefix(arg, value+"=") {
				return true
			}
		}
	}
	return false
}

func firstArg(args []string) string {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
	}
	return ""
}

func readOnlyArgs(program string, args []string) bool {
	switch program {
	case "systemctl":
		switch firstArg(args) {
		case "status", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "list-timers", "show", "cat", "list-dependencies", "--failed", "":
			return true
		}
		return false
	case "journalctl":
		return !hasAny(args, "--vacuum-size", "--vacuum-time", "--vacuum-files", "--rotate", "--flush", "--sync", "--setup-keys", "--relinquish-var")
	case "dmesg":
		return !hasAny(args, "-c", "-C", "--clear", "--read-clear", "-n", "--console-level", "-D", "-E")
	case "docker":
		switch firstArg(args) {
		case "ps", "images", "info", "version", "inspect", "logs", "stats", "top", "port", "diff", "history", "events":
			return !strings.Contains(strings.Join(args, " "), "--follow") && !hasAny(args, "-f") || firstArg(args) == "inspect"
		case "network", "volume", "image", "container", "system", "compose":
			sub := ""
			if len(args) > 1 {
				sub = args[1]
			}
			return sub == "ls" || sub == "list" || sub == "inspect" || sub == "df" || sub == "ps" || sub == "info"
		}
		return false
	case "kubectl":
		switch firstArg(args) {
		case "get", "describe", "logs", "top", "version", "cluster-info", "explain", "api-resources":
			return !hasAny(args, "-f", "--follow", "-w", "--watch")
		}
		return false
	case "top":
		return hasAny(args, "-b", "-bn1", "-bn", "-n1")
	case "tail":
		return !hasAny(args, "-f", "-F", "--follow")
	case "ip":
		switch firstArg(args) {
		case "a", "addr", "address", "r", "route", "link", "l", "n", "neigh", "s", "-s", "rule", "maddr":
			for _, arg := range args {
				if arg == "add" || arg == "del" || arg == "delete" || arg == "set" || arg == "flush" || arg == "change" || arg == "replace" {
					return false
				}
			}
			return true
		}
		return false
	case "ifconfig":
		return len(args) <= 1
	case "firewall-cmd":
		for _, arg := range args {
			if !(strings.HasPrefix(arg, "--list") || strings.HasPrefix(arg, "--get") || strings.HasPrefix(arg, "--query") || arg == "--state" || strings.HasPrefix(arg, "--zone") || strings.HasPrefix(arg, "--info")) {
				return false
			}
		}
		return true
	case "iptables":
		return hasAny(args, "-L", "--list", "-S", "--list-rules") && !hasAny(args, "-A", "-D", "-I", "-R", "-F", "-X", "-P", "-Z", "-N", "-E")
	case "nginx":
		return hasAny(args, "-t", "-T", "-v", "-V")
	case "php":
		return hasAny(args, "-v", "-m", "-i")
	case "java":
		return hasAny(args, "-version", "--version")
	case "rpm":
		return hasAny(args, "-q", "-qa", "-qi", "-ql", "-qf", "--query") && !hasAny(args, "-e", "-i", "-U", "-F", "--erase", "--install", "--upgrade")
	case "dpkg":
		return hasAny(args, "-l", "-L", "-s", "-S", "--list", "--status", "--search")
	case "yum", "dnf":
		switch firstArg(args) {
		case "list", "info", "search", "repolist", "history", "provides", "check-update", "deplist":
			return true
		}
		return false
	case "apt":
		switch firstArg(args) {
		case "list", "show", "search", "policy":
			return true
		}
		return false
	case "crontab":
		return hasAny(args, "-l") && !hasAny(args, "-r", "-e")
	case "sysctl":
		for _, arg := range args {
			if strings.Contains(arg, "=") || arg == "-w" || arg == "-p" || arg == "--system" || arg == "--write" || arg == "--load" {
				return false
			}
		}
		return true
	case "curl":
		for _, arg := range args {
			if arg == "-o" || arg == "-O" || arg == "--output" || arg == "-T" || arg == "--upload-file" || arg == "-d" || arg == "--data" || arg == "-X" || arg == "--request" || arg == "-F" || arg == "--form" || strings.HasPrefix(arg, "--data") {
				return false
			}
		}
		return true
	case "ping":
		return hasAny(args, "-c")
	case "find":
		return !hasAny(args, "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprintf", "-fls", "-fprint0")
	case "openssl":
		switch firstArg(args) {
		case "x509", "s_client", "version", "verify", "crl", "req":
			return !hasAny(args, "-out", "-new", "-newkey", "-keyout")
		}
		return false
	case "smartctl":
		return hasAny(args, "-a", "-i", "-H", "-A", "--all", "--info", "--health", "-x") && !hasAny(args, "-s", "-t", "--test", "--smart", "-o", "-S")
	case "swapon":
		return hasAny(args, "-s", "--show", "--summary") || len(args) == 0
	case "mount":
		return len(args) == 0 || hasAny(args, "-l")
	case "hostname":
		return len(args) == 0 || hasAny(args, "-f", "-i", "-I", "-s", "-d")
	case "hostnamectl", "timedatectl":
		return firstArg(args) == "" || firstArg(args) == "status" || firstArg(args) == "show"
	case "date":
		return !hasAny(args, "-s", "--set")
	case "ulimit":
		return hasAny(args, "-a") || len(args) == 0
	}
	return true
}
