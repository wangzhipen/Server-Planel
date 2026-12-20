package operations

import (
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Network diagnostics (ping, traceroute, DNS lookup, TCP and HTTP checks)
// and firewall port management. Targets and port specs are validated into a
// closed character set before they reach a fixed command.

var networkToolActions = map[string]bool{"ping": true, "traceroute": true, "lookup": true, "tcp_check": true, "http_check": true}

// IsNetworkTool reports whether a network action is a read-only diagnostic
// that runs with the connection's own (unprivileged) identity.
func IsNetworkTool(action string) bool {
	return networkToolActions[strings.ToLower(strings.TrimSpace(action))]
}

// safeTarget accepts a hostname, IPv4 or IPv6 address.
func safeTarget(value string) bool {
	if value == "" || len(value) > 253 || strings.HasPrefix(value, "-") || strings.HasPrefix(value, ".") {
		return false
	}
	for _, char := range value {
		if !(char == '.' || char == '-' || char == ':' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

// ParsePortSpec reads "8080:tcp", "8000-8100:udp" or "443" (tcp).
func ParsePortSpec(value string) (low, high int, proto string, ok bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	ports, proto, found := strings.Cut(value, ":")
	if !found {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return 0, 0, "", false
	}
	first, second, isRange := strings.Cut(ports, "-")
	low, err := strconv.Atoi(first)
	if err != nil || low < 1 || low > 65535 {
		return 0, 0, "", false
	}
	high = low
	if isRange {
		if high, err = strconv.Atoi(second); err != nil || high < low || high > 65535 {
			return 0, 0, "", false
		}
	}
	return low, high, proto, true
}

func validateNetworkRequest(request protocol.OperationRequest) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if !IsNetworkTool(action) {
		if request.Port != 0 || request.Domain != "" {
			return ErrInvalidRequest
		}
		return nil
	}
	if !safeTarget(strings.TrimSpace(request.Domain)) {
		return ErrInvalidRequest
	}
	switch action {
	case "tcp_check":
		if request.Port < 1 || request.Port > 65535 {
			return ErrInvalidRequest
		}
	case "http_check":
		if request.Port < 0 || request.Port > 65535 {
			return ErrInvalidRequest
		}
		if scope := strings.ToLower(strings.TrimSpace(request.Scope)); scope != "" && scope != "http" && scope != "https" {
			return ErrInvalidRequest
		}
	default:
		if request.Port != 0 {
			return ErrInvalidRequest
		}
	}
	return nil
}

// networkToolCommand wraps a diagnostic so its output is always returned:
// an unreachable target is a result, not an operation failure.
func networkToolCommand(request protocol.OperationRequest) (string, error) {
	command, err := networkToolScript(request)
	if err != nil {
		return "", err
	}
	return "{ " + command + "\n} 2>&1; exit 0", nil
}

func networkToolScript(request protocol.OperationRequest) (string, error) {
	target := strings.TrimSpace(request.Domain)
	quoted := shellQuote(target)
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "ping":
		if strings.Contains(target, ":") {
			return "(ping -6 -c 4 -W 2 " + quoted + " || ping6 -c 4 " + quoted + ") 2>&1", nil
		}
		return "ping -c 4 -W 2 " + quoted + " 2>&1", nil
	case "traceroute":
		return "if command -v traceroute >/dev/null 2>&1; then traceroute -n -w 1 -q 1 -m 15 " + quoted + "; elif command -v tracepath >/dev/null 2>&1; then tracepath -n -m 15 " + quoted + "; else echo 'traceroute/tracepath is not installed on this host'; fi 2>&1", nil
	case "lookup":
		return "printf '%s\\n' '[getent]'; getent ahosts " + quoted + " 2>&1 | awk '{print $1}' | sort -u; if command -v dig >/dev/null 2>&1; then printf '%s\\n' '[dig]'; dig +noall +answer " + quoted + " A " + quoted + " AAAA 2>&1; elif command -v nslookup >/dev/null 2>&1; then printf '%s\\n' '[nslookup]'; nslookup " + quoted + " 2>&1; fi; printf '%s\\n' '[resolvers]'; grep '^nameserver' /etc/resolv.conf 2>/dev/null", nil
	case "tcp_check":
		port := strconv.Itoa(request.Port)
		return "start=$(date +%s%N 2>/dev/null); if command -v nc >/dev/null 2>&1 && nc -z -w 5 " + quoted + " " + port + " 2>/dev/null; then r=open; elif command -v timeout >/dev/null 2>&1 && command -v bash >/dev/null 2>&1 && timeout 5 bash -c 'exec 3<>/dev/tcp/'" + quoted + "'/" + port + "' 2>/dev/null; then r=open; else r=closed; fi; end=$(date +%s%N 2>/dev/null); ms=''; [ -n \"$start\" ] && [ -n \"$end\" ] && ms=\" in $(( (end-start)/1000000 )) ms\"; echo \"TCP " + target + ":" + port + " is $r$ms\"", nil
	case "http_check":
		scheme := strings.ToLower(strings.TrimSpace(request.Scope))
		if scheme == "" {
			scheme = "http"
		}
		host := target
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		address := scheme + "://" + host
		if request.Port != 0 {
			address += ":" + strconv.Itoa(request.Port)
		}
		return "if command -v curl >/dev/null 2>&1; then curl -sS -o /dev/null -m 10 -w 'HTTP %{http_code} · total %{time_total}s · connect %{time_connect}s · TLS %{time_appconnect}s · remote %{remote_ip}\\n' " + shellQuote(address+"/") + " 2>&1; else wget -S --spider -T 10 " + shellQuote(address+"/") + " 2>&1 | head -n 20; fi", nil
	}
	return "", ErrInvalidRequest
}

// firewallDetect selects the active firewall: firewalld, then ufw, then raw
// iptables. Commands run as root (sudo -n for non-root SSH users).
const firewallDetect = `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"
if command -v firewall-cmd >/dev/null 2>&1 && $S firewall-cmd --state >/dev/null 2>&1; then FW=firewalld
elif command -v ufw >/dev/null 2>&1 && $S ufw status 2>/dev/null | grep -q 'Status: active'; then FW=ufw
elif command -v iptables >/dev/null 2>&1; then FW=iptables
else FW=none; fi
`

func safeRemoteAddress(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char == '.' || char == ':' || char == '/' || char == '-' || char >= '0' && char <= '9' || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F') {
			return false
		}
	}
	return true
}

func safeFirewallRuleName(value string) bool {
	if value == "" || len(value) > 160 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char == '@' || char == ':' || char == '/' || char == '{' || char == '}' || char == ' ' || char == '(' || char == ')' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func validateFirewallRequest(request protocol.OperationRequest) error {
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "status":
		return nil
	case "open", "close", "block":
		if _, _, _, ok := ParsePortSpec(request.Name); !ok {
			return ErrInvalidRequest
		}
		if scope := strings.ToLower(strings.TrimSpace(request.Scope)); scope != "" && scope != "inbound" && scope != "outbound" {
			return ErrInvalidRequest
		}
		if !safeRemoteAddress(strings.TrimSpace(request.Domain)) {
			return ErrInvalidRequest
		}
		return nil
	case "toggle":
		if !safeFirewallRuleName(strings.TrimSpace(request.Name)) {
			return ErrInvalidRequest
		}
		scope := strings.ToLower(strings.TrimSpace(request.Scope))
		if scope != "enable" && scope != "disable" {
			return ErrInvalidRequest
		}
		return nil
	}
	return ErrInvalidRequest
}

func firewallCommand(request protocol.OperationRequest) (string, error) {
	if err := validateFirewallRequest(request); err != nil {
		return "", err
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "status" {
		return "{ " + firewallDetect + `echo "backend=$FW"
case "$FW" in
firewalld) $S firewall-cmd --list-all 2>&1 ;;
ufw) $S ufw status numbered 2>&1 ;;
iptables) $S iptables -S INPUT 2>&1; echo; $S iptables -L INPUT -n --line-numbers 2>&1 | head -n 60 ;;
*) echo "no firewall (firewalld, ufw or iptables) is active on this host" ;;
esac
} 2>&1; exit 0`, nil
	}
	low, high, proto, _ := ParsePortSpec(request.Name)
	single := strconv.Itoa(low)
	firewalldSpec, ufwSpec, iptablesSpec := single+"/"+proto, single+"/"+proto, single
	if high != low {
		firewalldSpec = single + "-" + strconv.Itoa(high) + "/" + proto
		ufwSpec = single + ":" + strconv.Itoa(high) + "/" + proto
		iptablesSpec = single + ":" + strconv.Itoa(high)
	}
	if action == "open" {
		return firewallDetect + `echo "backend=$FW"
case "$FW" in
firewalld) $S firewall-cmd --permanent --add-port=` + firewalldSpec + ` && $S firewall-cmd --reload && $S firewall-cmd --list-ports ;;
ufw) $S ufw allow ` + ufwSpec + ` && $S ufw status ;;
iptables) $S iptables -C INPUT -p ` + proto + ` --dport ` + iptablesSpec + ` -j ACCEPT 2>/dev/null || $S iptables -I INPUT -p ` + proto + ` --dport ` + iptablesSpec + ` -j ACCEPT; ($S service iptables save || $S netfilter-persistent save) >/dev/null 2>&1 || echo "note: rule is active but not persisted across reboots"; $S iptables -S INPUT ;;
*) echo "no firewall is active; the port is not blocked by a host firewall"; exit 0 ;;
esac`, nil
	}
	return firewallDetect + `echo "backend=$FW"
case "$FW" in
firewalld) $S firewall-cmd --permanent --remove-port=` + firewalldSpec + ` && $S firewall-cmd --reload && $S firewall-cmd --list-ports ;;
ufw) $S ufw delete allow ` + ufwSpec + ` && $S ufw status ;;
iptables) while $S iptables -D INPUT -p ` + proto + ` --dport ` + iptablesSpec + ` -j ACCEPT 2>/dev/null; do :; done; ($S service iptables save || $S netfilter-persistent save) >/dev/null 2>&1 || true; $S iptables -S INPUT ;;
*) echo "no firewall is active"; exit 0 ;;
esac`, nil
}
