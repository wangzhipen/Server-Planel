package security

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Firewall and exposure: the host firewall (firewalld, ufw or iptables), its
// allow rules, the sockets listening on the network and which of them the
// host firewall lets through. Changes go through a versioned policy with a
// backup, per-rule verification and a host-side 2-minute rollback window.
// Cloud security groups are outside the host and are not visible here.

//go:embed fwhelper.sh
var fwHelper string

const fwHelperPath = workDir + "/fw.sh"

// FirewallRule is one allow rule found on the host.
type FirewallRule struct {
	Port    string `json:"port"` // 22 or 8000-8100
	Proto   string `json:"proto"`
	Source  string `json:"source,omitempty"`
	Service string `json:"service,omitempty"` // firewalld service granting the port
	Raw     string `json:"raw,omitempty"`
}

// ListenSocket is a socket listening for connections.
type ListenSocket struct {
	Proto   string `json:"proto"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Process string `json:"process"`
	Public  bool   `json:"public"`  // bound beyond loopback
	Allowed bool   `json:"allowed"` // let through by the host firewall (from any source)
	// GuardClosed: the panel's host guard drops this port for everyone but the host.
	GuardClosed bool `json:"guardClosed,omitempty"`
	Limited     bool `json:"limited"` // let through only from specific sources
}

type FirewallFinding struct {
	Key      string   `json:"key"`
	Severity Severity `json:"severity"`
	Title    string   `json:"title"`
	Advice   string   `json:"advice"`
}

type FirewallReport struct {
	Backend   string            `json:"backend"` // firewalld | ufw | iptables | nftables | none
	Zone      string            `json:"zone,omitempty"`
	Default   string            `json:"default,omitempty"` // default handling of other incoming traffic
	SSHPort   int               `json:"sshPort"`
	Rules     []FirewallRule    `json:"rules"`
	Listening []ListenSocket    `json:"listening"`
	Findings  []FirewallFinding `json:"findings"`
	Managed   bool              `json:"managed"` // the panel can change this backend
	Note      string            `json:"note"`
}

// protectedListener names the process in a port range that must not be cut
// off: the panel, its Agent, Kubernetes.
func (r FirewallReport) protectedListener(proto string, low, high int) string {
	for _, socket := range r.Listening {
		if !strings.EqualFold(socket.Proto, proto) || socket.Port < low || socket.Port > high {
			continue
		}
		process := strings.ToLower(socket.Process)
		for _, name := range []string{"server-panel", "panel-agent", "k3s", "kubelet", "etcd", "kube-apiserver"} {
			if strings.Contains(process, name) {
				return socket.Process
			}
		}
	}
	return ""
}

const firewallNote = "仅反映主机防火墙与监听端口；云服务商安全组在主机之外，请在云控制台核对。数据为检查时刻的快照。"

func parseFirewallReport(output string) FirewallReport {
	report := FirewallReport{Backend: "none", Rules: []FirewallRule{}, Listening: []ListenSocket{}, Note: firewallNote}
	iptablesPolicy := ""
	rejectAll := false
	guardClosed := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "B":
			report.Backend = strings.TrimSpace(fields[1])
		case "SSHPORT":
			report.SSHPort, _ = strconv.Atoi(strings.TrimSpace(fields[1]))
		case "Z":
			report.Zone = fields[1]
			if len(fields) > 2 {
				report.Default = strings.ToLower(strings.TrimSpace(fields[2]))
			}
		case "P":
			port, proto, ok := strings.Cut(fields[1], "/")
			if ok {
				rule := FirewallRule{Port: port, Proto: proto}
				if len(fields) > 2 {
					rule.Service = fields[2]
				}
				report.Rules = append(report.Rules, rule)
			}
		case "RR":
			if rule, ok := parseRichRule(fields[1]); ok {
				report.Rules = append(report.Rules, rule)
			}
		case "UD":
			// Default: deny (incoming), allow (outgoing), ...
			if match := regexp.MustCompile(`(\w+) \(incoming\)`).FindStringSubmatch(fields[1]); match != nil {
				report.Default = match[1]
			}
		case "U":
			if rule, ok := parseUFWRule(fields[1]); ok {
				report.Rules = append(report.Rules, rule)
			}
		case "I":
			rule := strings.TrimSpace(fields[1])
			if strings.HasPrefix(rule, "-P INPUT ") {
				iptablesPolicy = strings.ToLower(strings.TrimPrefix(rule, "-P INPUT "))
			} else if parsed, ok := parseIptablesRule(rule); ok {
				report.Rules = append(report.Rules, parsed...)
			} else if !strings.Contains(rule, " -p ") && !strings.Contains(rule, " -s ") && !strings.Contains(rule, " -i ") && (strings.HasSuffix(rule, "-j REJECT") || strings.HasSuffix(rule, "-j DROP") || strings.Contains(rule, "-j REJECT --reject-with")) {
				rejectAll = true
			}
		case "GC":
			if len(fields) >= 3 {
				guardClosed[strings.TrimSpace(fields[1])+"/"+strings.TrimSpace(fields[2])] = true
			}
		case "L":
			if len(fields) >= 3 {
				if socket, ok := parseListen(fields); ok {
					report.Listening = append(report.Listening, socket)
				}
			}
		}
	}
	if report.Backend == "iptables" {
		report.Default = iptablesPolicy
		if rejectAll {
			report.Default = "reject"
		}
	}
	report.Managed = report.Backend == "firewalld" || report.Backend == "ufw" || report.Backend == "iptables"
	report.Listening = dedupListen(report.Listening)
	for index := range report.Listening {
		socket := &report.Listening[index]
		socket.Allowed, socket.Limited = report.allows(socket.Proto, socket.Port)
		if guardClosed[strconv.Itoa(socket.Port)+"/"+socket.Proto] {
			socket.Allowed, socket.GuardClosed = false, true
		}
	}
	report.Findings = firewallFindings(report)
	return report
}

var (
	richPort   = regexp.MustCompile(`port port="?([0-9-]+)"? protocol="?(tcp|udp)"?`)
	richSource = regexp.MustCompile(`source address="?([^" ]+)"?`)
)

func parseRichRule(text string) (FirewallRule, bool) {
	if !strings.HasSuffix(strings.TrimSpace(text), "accept") || strings.Contains(text, " not ") {
		return FirewallRule{}, false
	}
	port := richPort.FindStringSubmatch(text)
	if port == nil {
		return FirewallRule{}, false
	}
	rule := FirewallRule{Port: port[1], Proto: port[2], Raw: text}
	if source := richSource.FindStringSubmatch(text); source != nil {
		rule.Source = source[1]
	}
	return rule, true
}

var ufwAdded = regexp.MustCompile(`^ufw allow (?:in )?(?:from (\S+) to any port ([0-9:]+) proto (tcp|udp)|([0-9:]+)(?:/(tcp|udp))?)$`)

func parseUFWRule(text string) (FirewallRule, bool) {
	match := ufwAdded.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return FirewallRule{}, false
	}
	if match[1] != "" {
		return FirewallRule{Port: strings.ReplaceAll(match[2], ":", "-"), Proto: match[3], Source: match[1], Raw: text}, true
	}
	return FirewallRule{Port: strings.ReplaceAll(match[4], ":", "-"), Proto: match[5], Raw: text}, true
}

// parseIptablesRule reads "-A INPUT ... --dport N ... -j ACCEPT" (also
// --dports lists from multiport). Rules on the loopback interface or with
// negations are skipped.
func parseIptablesRule(text string) ([]FirewallRule, bool) {
	tokens := strings.Fields(text)
	if len(tokens) < 4 || tokens[0] != "-A" || tokens[1] != "INPUT" || tokens[len(tokens)-2] != "-j" || tokens[len(tokens)-1] != "ACCEPT" || strings.Contains(text, " ! ") {
		return nil, false
	}
	proto, source, ports := "", "", ""
	for index := 2; index < len(tokens)-1; index++ {
		switch tokens[index] {
		case "-p":
			proto = tokens[index+1]
		case "-s":
			source = tokens[index+1]
		case "-i":
			if tokens[index+1] == "lo" {
				return nil, false
			}
		case "--dport", "--dports":
			ports = tokens[index+1]
		}
	}
	if (proto != "tcp" && proto != "udp") || ports == "" {
		return nil, false
	}
	if source == "0.0.0.0/0" {
		source = ""
	}
	rules := []FirewallRule{}
	for _, port := range strings.Split(ports, ",") {
		rules = append(rules, FirewallRule{Port: strings.ReplaceAll(port, ":", "-"), Proto: proto, Source: strings.TrimSuffix(source, "/32"), Raw: text})
	}
	return rules, true
}

func parseListen(fields []string) (ListenSocket, bool) {
	proto := strings.ToLower(fields[1])
	if proto != "tcp" && proto != "udp" {
		return ListenSocket{}, false
	}
	local := fields[2]
	index := strings.LastIndex(local, ":")
	if index < 0 {
		return ListenSocket{}, false
	}
	port, err := strconv.Atoi(local[index+1:])
	if err != nil {
		return ListenSocket{}, false
	}
	address := strings.Trim(local[:index], "[]")
	if at := strings.Index(address, "%"); at >= 0 { // fe80::1%eth0, 0.0.0.0%lo
		if strings.HasPrefix(address[at:], "%lo") {
			return ListenSocket{}, false
		}
		address = address[:at]
	}
	process := ""
	if len(fields) > 3 {
		process = fields[3]
	}
	public := true
	if address == "*" {
		address = "0.0.0.0"
	}
	if ip := net.ParseIP(address); ip != nil && (ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
		public = false
	}
	return ListenSocket{Proto: proto, Address: address, Port: port, Process: process, Public: public}, true
}

func dedupListen(items []ListenSocket) []ListenSocket {
	seen := map[string]bool{}
	out := []ListenSocket{}
	for _, item := range items {
		key := fmt.Sprintf("%s|%s|%d", item.Proto, item.Address, item.Port)
		if !seen[key] {
			seen[key] = true
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Proto < out[j].Proto
	})
	return out
}

func portRange(spec string) (int, int, bool) {
	low, high, isRange := strings.Cut(spec, "-")
	a, err := strconv.Atoi(low)
	if err != nil || a < 1 || a > 65535 {
		return 0, 0, false
	}
	if !isRange {
		return a, a, true
	}
	b, err := strconv.Atoi(high)
	if err != nil || b < a || b > 65535 {
		return 0, 0, false
	}
	return a, b, true
}

// allows says whether incoming traffic to the port passes the host firewall,
// from any source or only from listed ones.
func (r FirewallReport) allows(proto string, port int) (any bool, limited bool) {
	switch r.Backend {
	case "none":
		return true, false
	case "nftables":
		return false, false // unknown: not parsed
	}
	for _, rule := range r.Rules {
		low, high, ok := portRange(rule.Port)
		// A rule with no protocol ("ufw allow 80") covers both.
		if !ok || (rule.Proto != "" && rule.Proto != proto) || port < low || port > high {
			continue
		}
		if rule.Source == "" {
			return true, false
		}
		limited = true
	}
	if r.Backend == "iptables" && r.Default != "drop" && r.Default != "reject" {
		return true, false
	}
	if r.Backend == "firewalld" && (r.Default == "accept") {
		return true, false
	}
	if r.Backend == "ufw" && r.Default == "allow" {
		return true, false
	}
	return false, limited
}

// riskyPorts are services that should not face the internet directly.
var riskyPorts = map[int]struct {
	name     string
	severity Severity
}{
	2375: {"Docker API（无认证即可控制主机）", Critical}, 2376: {"Docker API", High},
	6379: {"Redis", High}, 11211: {"Memcached", High}, 27017: {"MongoDB", High}, 9200: {"Elasticsearch", High},
	5984: {"CouchDB", High}, 2379: {"etcd", High}, 10250: {"Kubelet", High}, 8086: {"InfluxDB", Medium},
	3306: {"MySQL", Medium}, 5432: {"PostgreSQL", Medium}, 1433: {"SQL Server", Medium}, 1521: {"Oracle", Medium},
	5672: {"RabbitMQ", Medium}, 15672: {"RabbitMQ 管理界面", Medium}, 9000: {"管理/存储服务（如 Portainer、MinIO）", Low},
	23: {"Telnet（明文）", High}, 21: {"FTP（明文）", Medium}, 111: {"rpcbind", Medium}, 445: {"SMB", High}, 3389: {"RDP", Medium}, 5900: {"VNC", High},
}

func firewallFindings(report FirewallReport) []FirewallFinding {
	findings := []FirewallFinding{}
	switch report.Backend {
	case "none":
		findings = append(findings, FirewallFinding{"fw.none", Medium, "主机防火墙未启用", "所有监听端口都直接依赖云安全组保护。建议启用 firewalld 或 ufw，并只放行需要的端口（启用前先放行 SSH 端口）；也可以在「主机防护」里直接关闭不该对外的端口。"})
	case "nftables":
		findings = append(findings, FirewallFinding{"fw.nftables", Info, "主机使用 nftables 规则", "面板暂不解析或修改 nftables 规则，端口是否放行请在主机上核对。"})
	}
	if report.Backend == "nftables" {
		return findings
	}
	reported := map[int]bool{}
	for _, socket := range report.Listening {
		if !socket.Public || !socket.Allowed || reported[socket.Port] {
			continue
		}
		if risk, ok := riskyPorts[socket.Port]; ok {
			reported[socket.Port] = true
			findings = append(findings, FirewallFinding{fmt.Sprintf("fw.exposed.%d", socket.Port), risk.severity,
				fmt.Sprintf("%s 端口 %d 对外开放", risk.name, socket.Port),
				fmt.Sprintf("%s 监听 %s:%d 且主机防火墙允许任意来源访问。若无需公网访问，请改为监听 127.0.0.1，或在防火墙策略中关闭该端口 / 仅放行指定来源。", firstNonEmpty(socket.Process, "进程"), socket.Address, socket.Port)})
		}
	}
	return findings
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func firewallEvents(hostID string, report FirewallReport) []Event {
	events := []Event{}
	for _, finding := range report.Findings {
		if finding.Severity == Info {
			continue
		}
		events = append(events, Event{Category: CategoryExposure, Rule: finding.Key, Severity: finding.Severity, HostID: hostID,
			Fingerprint: "fw|" + hostID + "|" + finding.Key, Title: finding.Title, Detail: finding.Advice + " " + firewallNote,
			Evidence: map[string]string{"tool": "ss + " + report.Backend, "method": MethodConfig, "backend": report.Backend}})
	}
	return events
}

// ensureHelper puts fw.sh on the host when it is missing or outdated. It is
// written in chunks so every command stays within one terminal line.
func (s *Service) ensureHelper(ctx context.Context, hostID string) error {
	sum := sha256.Sum256([]byte(fwHelper))
	want := hex.EncodeToString(sum[:])
	prefix := `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; `
	output, _, err := s.run(ctx, hostID, prefix+`$S sh -c 'sha256sum `+fwHelperPath+` 2>/dev/null' | cut -c1-64`, 30*time.Second)
	if err != nil {
		return err
	}
	if strings.Contains(output, want) {
		return nil
	}
	if err := s.putFile(ctx, hostID, fwHelperPath, fwHelper); err != nil {
		return fmt.Errorf("could not upload the firewall helper: %w", err)
	}
	return nil
}

// runHelper runs a helper script the panel keeps on the host, checking in
// the same command that the copy there is the current one: a check before
// every call doubled each security page's round trips to the host. A
// missing or outdated copy is written and the call made again.
func (s *Service) runHelper(ctx context.Context, hostID, path, content, args string, timeout time.Duration) (string, error) {
	if !strings.HasPrefix(path, workDir+"/") || strings.ContainsAny(path, "'\" ;&|$`\\") {
		return "", ErrInvalid
	}
	sum := sha256.Sum256([]byte(content))
	script := `[ "$(sha256sum ` + path + ` 2>/dev/null | cut -c1-64)" = "` + hex.EncodeToString(sum[:]) + `" ] || { echo __STALE_HELPER__; exit 0; }; sh ` + path + " " + args
	output, _, err := s.run(ctx, hostID, asRoot(script), timeout)
	if err != nil || !strings.Contains(output, "__STALE_HELPER__") {
		return output, err
	}
	if err := s.putFile(cmdledger.WithRoutine(ctx, false), hostID, path, content); err != nil {
		return "", err
	}
	output, _, err = s.run(ctx, hostID, asRoot("sh "+path+" "+args), timeout)
	return output, err
}

// putFile writes a file on the host (root-only, mode 700) in chunks small
// enough for one terminal line, and checks its SHA-256 afterwards.
func (s *Service) putFile(ctx context.Context, hostID, path, content string) error {
	if !strings.HasPrefix(path, workDir+"/") || strings.ContainsAny(path, "'\" ;&|$`\\") {
		return ErrInvalid
	}
	sum := sha256.Sum256([]byte(content))
	want := hex.EncodeToString(sum[:])
	prefix := `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; `
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	part := path + ".part"
	for start := 0; start < len(encoded) || start == 0; start += 3000 {
		end := min(start+3000, len(encoded))
		redirect := ">>"
		if start == 0 {
			redirect = ">"
		}
		command := prefix + `printf '%s' '` + encoded[start:end] + `' | $S sh -c 'mkdir -p ` + workDir + ` && cat ` + redirect + ` ` + part + `' && echo __OK__`
		if output, _, err := s.run(ctx, hostID, command, 30*time.Second); err != nil || !strings.Contains(output, "__OK__") {
			return fmt.Errorf("无法把辅助脚本写到主机的 %s：%s。请确认 Agent 在线、以 root 运行（或有免密 sudo），且磁盘未满", workDir, hostReason(err, output))
		}
		if end == len(encoded) {
			break
		}
	}
	output, _, err := s.run(ctx, hostID, prefix+`$S sh -c 'base64 -d `+part+` > `+path+` && rm -f `+part+` && chmod 700 `+path+` && sha256sum `+path+`' | cut -c1-64`, 30*time.Second)
	if err != nil || !strings.Contains(output, want) {
		return fmt.Errorf("写到主机的 %s 校验不一致（%s）。常见原因：磁盘已满、主机缺少 base64/sha256sum，或这不是 Linux 主机", path, hostReason(err, output))
	}
	return nil
}

// hostReason turns a remote command failure into something a person can act
// on: the error when there is one, otherwise what the host printed.
func hostReason(err error, output string) string {
	if err != nil {
		return err.Error()
	}
	if text := strings.TrimSpace(output); text != "" {
		return "主机输出：" + clip(text, 200)
	}
	return "主机没有输出"
}

func (s *Service) fw(ctx context.Context, hostID string, args string, timeout time.Duration) (string, error) {
	if err := s.ensureHelper(ctx, hostID); err != nil {
		return "", err
	}
	output, _, err := s.run(ctx, hostID, asRoot("sh "+fwHelperPath+" "+args), timeout)
	return output, err
}

// CollectFirewall reads the firewall and listening sockets (read-only).
func (s *Service) CollectFirewall(ctx context.Context, hostID string) (FirewallReport, error) {
	output, err := s.fw(ctx, hostID, "status", 60*time.Second)
	if err != nil {
		return FirewallReport{}, err
	}
	if !strings.Contains(output, "B\t") {
		return FirewallReport{}, fmt.Errorf("the firewall check returned nothing: %s", clip(strings.TrimSpace(output), 200))
	}
	report := parseFirewallReport(output)
	_ = s.Store.SaveReport(ctx, hostID, "firewall", report, s.now())
	s.recordAll(ctx, firewallEvents(hostID, report), "fw|"+hostID+"|")
	return report, nil
}

// FirewallPolicyRule is one rule of a firewall policy. "allow" lets the port
// through (from any source, or only from Source); "close" removes that
// allowance. Disabled rules are kept in the policy but not applied.
type FirewallPolicyRule struct {
	Port    string `json:"port"`
	Proto   string `json:"proto"`
	Source  string `json:"source"`
	Action  string `json:"action"` // allow | close
	Enabled bool   `json:"enabled"`
	Note    string `json:"note"`
}

type FirewallPolicy struct {
	Rules []FirewallPolicyRule `json:"rules"`
}

func (p FirewallPolicy) Validate() error {
	if len(p.Rules) > 100 {
		return fmt.Errorf("%w: at most 100 rules", ErrInvalid)
	}
	seen := map[string]bool{}
	for index, rule := range p.Rules {
		if _, _, ok := portRange(rule.Port); !ok {
			return fmt.Errorf("%w: rule %d: port must be 1-65535 or a range like 8000-8100", ErrInvalid, index+1)
		}
		if rule.Proto != "tcp" && rule.Proto != "udp" {
			return fmt.Errorf("%w: rule %d: protocol must be tcp or udp", ErrInvalid, index+1)
		}
		if rule.Action != "allow" && rule.Action != "close" {
			return fmt.Errorf("%w: rule %d: action must be allow or close", ErrInvalid, index+1)
		}
		if rule.Source != "" && !validSource(rule.Source) {
			return fmt.Errorf("%w: rule %d: source must be an IP address or CIDR", ErrInvalid, index+1)
		}
		key := rule.Port + "/" + rule.Proto + "/" + rule.Source
		if seen[key] {
			return fmt.Errorf("%w: rule %d repeats %s", ErrInvalid, index+1, key)
		}
		seen[key] = true
		if len(rule.Note) > 200 {
			return fmt.Errorf("%w: rule %d: note too long", ErrInvalid, index+1)
		}
	}
	return nil
}

func validSource(value string) bool {
	if _, _, err := net.ParseCIDR(value); err == nil {
		return true
	}
	return net.ParseIP(value) != nil
}

func (s *Service) SaveFirewallPolicy(ctx context.Context, policy FirewallPolicy, note, by string) (PolicyVersion, error) {
	if policy.Rules == nil {
		policy.Rules = []FirewallPolicyRule{}
	}
	if err := policy.Validate(); err != nil {
		return PolicyVersion{}, err
	}
	return s.Store.SavePolicy(ctx, "firewall", policy, note, by, s.now())
}

func (s *Service) firewallPolicyVersion(ctx context.Context, version int) (FirewallPolicy, error) {
	item, err := s.Store.Policy(ctx, "firewall", version)
	if err != nil {
		return FirewallPolicy{}, err
	}
	var policy FirewallPolicy
	if err := json.Unmarshal(item.Content, &policy); err != nil {
		return FirewallPolicy{}, err
	}
	return policy, policy.Validate()
}

func ruleLabel(rule FirewallPolicyRule) string {
	source := "任意来源"
	if rule.Source != "" {
		source = rule.Source
	}
	return fmt.Sprintf("%s/%s ← %s", rule.Port, rule.Proto, source)
}

// hasRule says whether the exact allow rule is present on the host.
func (r FirewallReport) hasRule(rule FirewallPolicyRule) (bool, string) {
	for _, item := range r.Rules {
		if item.Port == rule.Port && item.Proto == rule.Proto && strings.TrimSuffix(item.Source, "/32") == strings.TrimSuffix(rule.Source, "/32") {
			return true, item.Service
		}
	}
	return false, ""
}

// firewallPlan works out which operations a policy needs on a host, plus
// what blocks it and what to look out for.
func firewallPlan(policy FirewallPolicy, report FirewallReport, direct bool) (changes []PolicyChange, ops []string, blockers, warnings []string) {
	changes, blockers, warnings = []PolicyChange{}, []string{}, []string{}
	if !report.Managed {
		state := map[string]string{"none": "未启用", "nftables": "nftables（面板暂不管理）"}[report.Backend]
		blockers = append(blockers, fmt.Sprintf("主机防火墙%s，面板只能管理已启用的 firewalld、ufw 或 iptables；请先在主机上启用防火墙（启用前放行 SSH 端口），或在主机的「主机防护」里直接关闭端口（不需要启用防火墙）。", firstNonEmpty(state, "状态未知")))
		return
	}
	sshPort := report.SSHPort
	if sshPort == 0 {
		sshPort = 22
	}
	sshKept := false // some enabled allow rule (any source) keeps SSH open
	for _, rule := range policy.Rules {
		if low, high, _ := portRange(rule.Port); rule.Enabled && rule.Action == "allow" && rule.Proto == "tcp" && rule.Source == "" && sshPort >= low && sshPort <= high {
			sshKept = true
		}
	}
	for _, rule := range policy.Rules {
		if !rule.Enabled {
			continue
		}
		present, service := report.hasRule(rule)
		low, high, _ := portRange(rule.Port)
		coversSSH := rule.Proto == "tcp" && sshPort >= low && sshPort <= high
		if rule.Action == "close" && coversSSH && rule.Source == "" && !sshKept {
			if direct {
				blockers = append(blockers, fmt.Sprintf("规则「关闭 %s」会关闭 SSH 端口 %d，面板通过 SSH 直连这台主机，将失去连接。", ruleLabel(rule), sshPort))
				continue
			}
			warnings = append(warnings, fmt.Sprintf("关闭 %s 后只能从已单独放行的来源通过 SSH 登录（面板经 Agent 连接，不受影响）。", ruleLabel(rule)))
		}
		if rule.Action == "close" && rule.Source == "" {
			if owner := report.protectedListener(rule.Proto, low, high); owner != "" {
				blockers = append(blockers, fmt.Sprintf("规则「关闭 %s」会关闭 %s 正在使用的端口，面板或集群会因此断开", rule.Port, owner))
				continue
			}
		}
		if (rule.Action == "allow") == present {
			continue
		}
		current, target := "未放行", "放行"
		if rule.Action == "close" {
			current, target = "已放行", "关闭"
			if service != "" {
				current = "已放行（服务 " + service + "）"
				if report.Backend == "firewalld" {
					warnings = append(warnings, fmt.Sprintf("%s 由 firewalld 服务 %s 放行；只有当该服务只包含这一个端口时才会移除该服务，否则此项会验证失败并整体恢复。", ruleLabel(rule), service))
				}
			}
		}
		changes = append(changes, PolicyChange{Setting: ruleLabel(rule), Current: current, Target: target})
		source := rule.Source
		if source == "" {
			source = "-"
		}
		ops = append(ops, fmt.Sprintf("%s %s %s %s", rule.Action, rule.Port, rule.Proto, source))
	}
	if report.Backend == "iptables" && len(ops) > 0 {
		warnings = append(warnings, "iptables 规则会尝试用 iptables-services / netfilter-persistent 持久化；若主机没有这两者，重启后规则会丢失。")
	}
	return
}

// PreviewFirewallPolicy compares a version with the host's last firewall check.
func (s *Service) PreviewFirewallPolicy(ctx context.Context, hostID string, version int) ([]PolicyChange, []string, []string, error) {
	policy, err := s.firewallPolicyVersion(ctx, version)
	if err != nil {
		return nil, nil, nil, err
	}
	raw, _, err := s.Store.Report(ctx, hostID, "firewall")
	if err != nil {
		return []PolicyChange{}, []string{"还没有这台主机的防火墙检查结果，请先执行「防火墙与端口暴露检查」。"}, []string{}, nil
	}
	var report FirewallReport
	_ = json.Unmarshal(raw, &report)
	changes, _, blockers, warnings := firewallPlan(policy, report, s.hostMode(ctx, hostID) != "agent")
	return changes, blockers, warnings, nil
}

// ApplyFirewallPolicy applies one version to one host: fresh check, plan,
// backup, change and verify each rule, then confirm from a new session;
// the host restores the backup by itself if no confirmation arrives.
func (s *Service) ApplyFirewallPolicy(ctx context.Context, hostID string, version int) (string, error) {
	policy, err := s.firewallPolicyVersion(ctx, version)
	if err != nil {
		return "", err
	}
	record := func(status, message string) {
		_ = s.Store.SetPolicyHost(ctx, PolicyHostState{HostID: hostID, Kind: "firewall", Version: version, Status: status, Message: message, AppliedAt: s.now()})
	}
	report, err := s.CollectFirewall(ctx, hostID)
	if err != nil {
		record("failed", err.Error())
		return "", err
	}
	_, ops, blockers, _ := firewallPlan(policy, report, s.hostMode(ctx, hostID) != "agent")
	if len(blockers) > 0 {
		message := "未执行：" + strings.Join(blockers, " ")
		record("failed", message)
		return "", errors.New(message)
	}
	if len(ops) == 0 {
		record("applied", "主机规则已与策略一致，无需变更")
		return fmt.Sprintf("防火墙策略 v%d：已一致，无需变更", version), nil
	}
	token := "fw-" + newID()
	if err := s.ensureHelper(ctx, hostID); err != nil {
		record("failed", err.Error())
		return "", err
	}
	if err := s.putFile(ctx, hostID, workDir+"/"+token+".ops", strings.Join(ops, "\n")+"\n"); err != nil {
		record("failed", err.Error())
		return "", err
	}
	output, err := s.fw(ctx, hostID, "apply "+token, 90*time.Second)
	if err != nil {
		record("failed", err.Error())
		return "", err
	}
	if !strings.Contains(output, "__PENDING__") {
		message := strings.TrimSpace(output)
		if index := strings.Index(message, "__FAILED__"); index >= 0 {
			message = strings.TrimSpace(message[index+len("__FAILED__"):])
		}
		record("failed", "已恢复原规则："+clip(message, 400))
		return "", fmt.Errorf("the policy was not applied and the previous rules are in place: %s", clip(message, 300))
	}
	// The helper only checks the exact rule it removed; a wider rule or a
	// multi-port service can leave the port open.
	if after, err := s.CollectFirewall(ctx, hostID); err == nil {
		if open := portsStillOpen(ops, after); len(open) > 0 {
			_, _ = s.fw(ctx, hostID, "abort "+token, 60*time.Second)
			_, _ = s.CollectFirewall(ctx, hostID)
			message := "端口 " + strings.Join(open, "、") + " 仍被其他规则或服务放行，或防火墙默认放行，关闭没有实际效果；已恢复原规则"
			record("failed", message)
			return "", errors.New(message)
		}
	}
	output, err = s.fw(ctx, hostID, "confirm "+token, 60*time.Second)
	if err != nil || !strings.Contains(output, "__CONFIRMED__") {
		record("rolled_back", "应用后无法确认连接，主机将在 2 分钟内自动恢复原规则")
		s.hostTimed(ctx, hostID, fmt.Sprintf("firewall v%d", version), false, "应用后无法确认连接，主机在 2 分钟内自动恢复原规则", "The connection could not be confirmed after the change; the host restores the previous rules within 2 minutes")
		return "", errors.New("could not confirm the host after the change; it restores the previous rules within 2 minutes")
	}
	record("applied", fmt.Sprintf("已生效并验证（%d 项变更，备份 %s）", len(ops), token))
	s.hostTimed(ctx, hostID, fmt.Sprintf("firewall v%d", version), true, fmt.Sprintf("新会话确认连接正常，已生效（%d 项变更）", len(ops)), fmt.Sprintf("A new session confirmed the connection; in effect (%d changes)", len(ops)))
	_, _ = s.CollectFirewall(ctx, hostID)
	return fmt.Sprintf("防火墙策略 v%d 已生效并验证（%d 项变更）", version, len(ops)), nil
}

// portsStillOpen lists the ports a close operation asked for that the fresh
// report still shows as reachable from anywhere.
func portsStillOpen(ops []string, report FirewallReport) []string {
	open := []string{}
	for _, op := range ops {
		fields := strings.Fields(op)
		if len(fields) != 4 || fields[0] != "close" || fields[3] != "-" {
			continue
		}
		low, high, ok := portRange(fields[1])
		if !ok {
			continue
		}
		for port := low; port <= high; port++ {
			if anySource, _ := report.allows(fields[2], port); anySource {
				open = append(open, fields[1]+"/"+fields[2])
				break
			}
		}
	}
	return open
}

// hostTimed reports a host-timed change, when someone listens.
func (s *Service) hostTimed(ctx context.Context, hostID, object string, kept bool, reason, reasonEN string) {
	if s.HostTimed != nil {
		s.HostTimed(context.WithoutCancel(ctx), hostID, object, kept, reason, reasonEN)
	}
}

// RollbackFirewall undoes the operations of the last confirmed change, with
// the same confirm-or-restore window as applying one.
func (s *Service) RollbackFirewall(ctx context.Context, hostID string) (string, error) {
	output, err := s.fw(ctx, hostID, "rollback", 90*time.Second)
	if err != nil {
		return "", err
	}
	if index := strings.Index(output, "__TOKEN__"); index >= 0 {
		token := strings.TrimSpace(strings.SplitN(output[index+len("__TOKEN__"):], "\n", 2)[0])
		confirmed, err := s.fw(ctx, hostID, "confirm "+token, 60*time.Second)
		if err != nil || !strings.Contains(confirmed, "__CONFIRMED__") {
			_ = s.Store.SetPolicyHost(ctx, PolicyHostState{HostID: hostID, Kind: "firewall", Status: "failed", Message: "撤销后无法确认连接，主机将在 2 分钟内恢复撤销前的规则", AppliedAt: s.now()})
			s.hostTimed(ctx, hostID, "firewall undo", false, "撤销后无法确认连接，主机在 2 分钟内恢复撤销前的规则", "The connection could not be confirmed after the undo; the host goes back within 2 minutes")
			return "", errors.New("could not confirm the host after undoing the change; it goes back to the previous rules within 2 minutes")
		}
		_ = s.Store.SetPolicyHost(ctx, PolicyHostState{HostID: hostID, Kind: "firewall", Status: "rolled_back", Message: "已撤销上次变更（" + token + "），其他程序之后写入的规则没有变动", AppliedAt: s.now()})
		_, _ = s.CollectFirewall(ctx, hostID)
		return "已撤销上次防火墙变更，其他程序之后写入的规则没有变动", nil
	}
	message := strings.TrimSpace(output)
	if index := strings.Index(message, "__FAILED__"); index >= 0 {
		message = strings.TrimSpace(message[index+len("__FAILED__"):])
	}
	return "", errors.New(clip(message, 300))
}

func firewallSummary(report FirewallReport) string {
	exposed := map[string]bool{}
	for _, socket := range report.Listening {
		if socket.Public && socket.Allowed {
			exposed[fmt.Sprint(socket.Port, "/", socket.Proto)] = true
		}
	}
	return fmt.Sprintf("防火墙 %s · 对外可达端口 %d 个 · 风险 %d 项", report.Backend, len(exposed), len(report.Findings))
}
