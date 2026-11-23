package hostexec

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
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
	"swapon": true, "awk": true, "sed": true, "find": true, "tree": true, "echo": true, "printf": true, "true": true,
	"test": true, "nl": true, "fold": true, "rev": true, "base64": false, "xargs": false, "kubectl": true, "virsh": true,
}

// sensitiveFragments mark reads that would copy secrets into an AI provider
// prompt; such commands always need the operator's approval.
var sensitiveFragments = []string{"shadow", "gshadow", "id_rsa", "id_ed25519", "id_ecdsa", ".ssh/", "authorized_keys", ".pem", ".key", "password", "passwd-", "secret", "token", "credential", "/etc/server-panel", ".env", "private", ".pgpass", ".my.cnf", "kubeconfig", ".kube/", "environ", "_history", "htpasswd", "my.cnf", "wp-config"}

// metadataHosts are cloud instance-metadata endpoints; reading them can hand
// the instance's cloud credentials to the AI provider.
var metadataHosts = []string{"169.254.", "metadata.tencentyun.com", "metadata.google.internal", "100.100.100.200", "fd00:ec2::254", "metadata.azure"}

// ReadOnly reports whether command is a diagnostic pipeline that may run
// without a confirmation. It is deliberately conservative: anything it
// cannot prove harmless needs the operator's approval.
func ReadOnly(command string) bool {
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 2048 {
		return false
	}
	lower := strings.ToLower(command)
	for _, fragment := range sensitiveFragments {
		if strings.Contains(lower, fragment) && !(fragment == ".pem" && pemOnlyInCertificateReads(command)) {
			return false
		}
	}
	if readOnlyPowerShell(command) {
		return true
	}
	// Each simple command of a pipeline or sequence must be read-only on its
	// own; splitCommand refuses substitution, subshells, background jobs and
	// redirection to anything but /dev/null.
	segments, ok := splitCommand(command)
	if !ok || len(segments) == 0 {
		return false
	}
	for _, fields := range segments {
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

// shortHas reports whether any single-dash option cluster (-o, -uo, -sSo)
// contains one of letters. Exact matching alone misses combined flags.
func shortHas(args []string, letters string) bool {
	for _, arg := range args {
		if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
			continue
		}
		if strings.ContainsAny(arg[1:], letters) {
			return true
		}
	}
	return false
}

// onlyFlags reports whether every argument is one of allowed (and at least
// one was given when required).
func onlyFlags(args []string, required bool, allowed ...string) bool {
	if required && len(args) == 0 {
		return false
	}
	for _, arg := range args {
		ok := false
		for _, value := range allowed {
			if arg == value {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func positional(args []string) []string {
	var out []string
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			out = append(out, arg)
		}
	}
	return out
}

// readOnlyCurl allows plain HTTP(S) reads with display-only options. Any
// option that writes, uploads, posts or loads a config needs approval, as do
// cloud metadata endpoints.
func readOnlyCurl(args []string) bool {
	withValue := map[string]bool{"-m": true, "--max-time": true, "--connect-timeout": true, "-w": true, "--write-out": true, "-H": true, "--header": true, "-A": true, "--user-agent": true, "-e": true, "--referer": true, "--retry": true}
	bare := map[string]bool{"--silent": true, "--show-error": true, "--head": true, "--include": true, "--location": true, "--insecure": true, "--verbose": true, "--fail": true, "--compressed": true, "--http1.1": true, "--http2": true, "--ipv4": true, "--ipv6": true, "--no-progress-meter": true}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		lower := strings.ToLower(arg)
		for _, host := range metadataHosts {
			if strings.Contains(lower, host) {
				return false
			}
		}
		switch {
		case withValue[arg]:
			index++
		case strings.HasPrefix(arg, "--"):
			name := arg
			if cut := strings.Index(arg, "="); cut > 0 {
				name = arg[:cut]
			}
			if !bare[name] && !withValue[name] {
				return false
			}
		case strings.HasPrefix(arg, "-"):
			for _, letter := range arg[1:] {
				if !strings.ContainsRune("sSIiLkvf46", letter) {
					return false
				}
			}
		default:
			if strings.Contains(arg, "://") && !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
				return false
			}
			if isMetadataTarget(arg) {
				return false
			}
		}
	}
	return true
}

func isMetadataTarget(raw string) bool {
	target := raw
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return true
	}
	host := strings.Trim(strings.ToLower(parsed.Hostname()), "[]")
	if host == "" {
		return false
	}
	if ip := parseFlexibleIP(host); ip != nil && netguard.Metadata(ip) {
		return true
	}
	return false
}

// parseFlexibleIP handles standard IPs, IPv4-mapped IPv6, and integer/hex/octal IPv4 forms.
func parseFlexibleIP(host string) net.IP {
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4
		}
		return ip
	}
	if n, err := strconv.ParseUint(host, 0, 32); err == nil {
		return net.IPv4(byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	parts := strings.Split(host, ".")
	if len(parts) == 4 {
		var octets [4]byte
		for i, part := range parts {
			v, err := strconv.ParseUint(part, 0, 8)
			if err != nil {
				return nil
			}
			octets[i] = byte(v)
		}
		return net.IPv4(octets[0], octets[1], octets[2], octets[3])
	}
	return nil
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
	case "virsh":
		// dumpxml can carry graphics passwords; only state and sizing reads.
		switch firstArg(args) {
		case "list", "dominfo", "domstate", "domstats", "nodeinfo", "dommemstat", "vcpuinfo", "domblklist", "domiflist", "version", "net-list", "pool-list", "vol-list":
			return true
		}
		return false
	case "kubectl":
		switch firstArg(args) {
		case "get", "describe", "logs", "top", "version", "cluster-info", "explain", "api-resources":
			return !hasAny(args, "-f", "--follow", "-w", "--watch")
		}
		return false
	case "top":
		return shortHas(args, "b")
	case "awk":
		return readOnlyAwk(args)
	case "sed":
		return readOnlySed(args)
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
		return hasAny(args, "-L", "--list", "-S", "--list-rules") && !hasAny(args, "-A", "-D", "-I", "-R", "-F", "-X", "-P", "-Z", "-N", "-E", "--append", "--delete", "--insert", "--replace", "--flush", "--delete-chain", "--policy", "--zero", "--new-chain", "--rename-chain")
	case "nginx":
		return onlyFlags(args, true, "-t", "-T", "-v", "-V", "-q")
	case "php":
		// php -r runs code; only the informational switches are allowed.
		return onlyFlags(args, true, "-v", "-m", "-i", "--version")
	case "java":
		return onlyFlags(args, true, "-version", "--version")
	case "rpm":
		// %( … ) in a macro runs a shell command.
		for _, arg := range args {
			if strings.Contains(arg, "%(") || strings.Contains(arg, "%{lua") || strings.Contains(arg, "%{expand") {
				return false
			}
		}
		return hasAny(args, "-q", "-qa", "-qi", "-ql", "-qf", "--query") && !hasAny(args, "-e", "-i", "-U", "-F", "-E", "-D", "--erase", "--install", "--upgrade", "--eval", "--define", "--macros", "--rcfile", "--pipe", "--dbpath", "--root", "--setperms", "--setugids", "--restore", "--rebuilddb", "--initdb", "--import", "--delete")
	case "dpkg":
		flags := []string{}
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				flags = append(flags, arg)
			}
		}
		return len(flags) > 0 && onlyFlags(flags, true, "-l", "-L", "-s", "-S", "--list", "--listfiles", "--status", "--search")
	case "yum", "dnf":
		if hasAny(args, "-y", "--assumeyes") {
			return false
		}
		switch firstArg(args) {
		case "list", "info", "search", "repolist", "provides", "check-update", "deplist":
			return true
		case "history":
			// "history undo/redo/rollback" changes packages.
			words := positional(args)
			return len(words) == 1 || words[1] == "list" || words[1] == "info" || words[1] == "summary" || words[1] == "userinstalled"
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
		return readOnlyCurl(args)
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
		return hasAny(args, "-a", "-i", "-H", "-A", "--all", "--info", "--health", "-x") && !hasAny(args, "-s", "-t", "--test", "--smart", "-o", "-S", "-X", "--abort", "--offlineauto", "--saveauto", "--set")
	case "swapon":
		return hasAny(args, "-s", "--show", "--summary") || len(args) == 0
	case "mount":
		return onlyFlags(args, false, "-l")
	case "hostname":
		// Any positional argument (or -F) sets the hostname.
		return onlyFlags(args, false, "-f", "-i", "-I", "-s", "-d", "-A", "-a", "--fqdn", "--short", "--domain", "--all-ip-addresses", "--all-fqdns")
	case "hostnamectl", "timedatectl":
		return firstArg(args) == "" || firstArg(args) == "status" || firstArg(args) == "show"
	case "date":
		return readOnlyDate(args)
	case "sort":
		return !shortHas(args, "o") && !hasAny(args, "--output")
	case "uniq":
		// "uniq input output" writes output.
		return len(positional(args)) <= 1
	case "tree":
		return !shortHas(args, "o") && !hasAny(args, "--output")
	case "sar":
		return !shortHas(args, "o")
	case "ss":
		return !shortHas(args, "K") && !hasAny(args, "--kill")
	case "file":
		return !shortHas(args, "C") && !hasAny(args, "--compile")
	case "blkid":
		return !shortHas(args, "c")
	case "sensors":
		return !shortHas(args, "s") && !hasAny(args, "--set")
	case "ulimit":
		return hasAny(args, "-a") || len(args) == 0
	}
	return true
}

// readOnlyDate: date only prints, unless -s/--set or a positional time
// (not a +FORMAT) sets the clock. In "-Ins" the letters after I are its
// argument (the precision), so they are not flags.
func readOnlyDate(args []string) bool {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--set" || strings.HasPrefix(arg, "--set="):
			return false
		case strings.HasPrefix(arg, "--"):
			if arg == "--date" || arg == "--file" || arg == "--reference" {
				index++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			for position, letter := range arg[1:] {
				if letter == 's' {
					return false
				}
				if letter == 'I' || letter == 'd' || letter == 'f' || letter == 'r' {
					if position == len(arg)-2 && letter != 'I' {
						index++
					}
					break
				}
			}
		case !strings.HasPrefix(arg, "+"):
			return false
		}
	}
	return true
}

// pemOnlyInCertificateReads: every ".pem" in the command is the input of an
// "openssl x509 ... -noout" read of a certificate (not a key file), which
// prints the certificate's fields and never a private key.
func pemOnlyInCertificateReads(command string) bool {
	segments, ok := splitCommand(command)
	if !ok {
		return false
	}
	found := false
	for _, fields := range segments {
		uses := false
		for _, field := range fields {
			if strings.Contains(strings.ToLower(field), ".pem") {
				uses = true
				lower := strings.ToLower(field)
				if strings.Contains(lower, "key") || strings.Contains(lower, "private") {
					return false
				}
			}
		}
		if !uses {
			continue
		}
		program := fields[0]
		if index := strings.LastIndex(program, "/"); index >= 0 {
			program = program[index+1:]
		}
		if program != "openssl" || firstArg(fields[1:]) != "x509" || !hasAny(fields[1:], "-noout") {
			return false
		}
		found = true
	}
	return found
}
