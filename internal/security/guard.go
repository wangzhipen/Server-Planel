package security

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"log"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Host guard: the panel's own block list on a host, independent of whether
// firewalld, ufw or iptables is in use (a dedicated iptables chain, re-applied
// every two minutes and at boot), plus a real-time watch of key files through
// a systemd path unit and alerts for SSH logins from addresses never seen on
// that host. It also closes ports on hosts that run no firewall at all, and
// bans the sources of web attacks found in the access logs.

//go:embed guardhelper.sh
var guardHelper string

const guardHelperPath = workDir + "/guard.sh"

var ErrGuardUnavailable = errors.New("iptables is not available on this host")

// ErrNoRoot: the Agent runs as a non-root user under systemd's
// NoNewPrivileges, so sudo cannot raise it and root-only checks cannot run.
var ErrNoRoot = errors.New("Agent 不是以 root 运行，且服务设置了 NoNewPrivileges，sudo 无法提权；请让 Agent 以 root 运行或去掉该设置 / the Agent is not root and NoNewPrivileges blocks sudo")

// rootRefused reports whether a host's output says sudo could not raise the
// account to root.
func rootRefused(output string) bool {
	return strings.Contains(output, "no new privileges") || strings.Contains(output, "sudo: a password is required")
}

// GuardBlock is one blocked address.
type GuardBlock struct {
	IP        string     `json:"ip"`
	Ports     string     `json:"ports"` // all | web | 22,80
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Note      string     `json:"note,omitempty"`
}

// GuardPort is one port closed by the block list.
type GuardPort struct {
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	Note  string `json:"note,omitempty"`
}

// GuardHost is what the panel remembers about a host's guard.
type GuardHost struct {
	Watch       bool  `json:"watch"`       // real-time key file watch
	Logins      bool  `json:"logins"`      // SSH new-address alerts
	LoginsSince int64 `json:"loginsSince"` // unix time already checked
	Offset      int64 `json:"offset"`      // guard.log already read
}

type GuardStatus struct {
	Installed bool         `json:"installed"`
	Iptables  bool         `json:"iptables"`
	SSHPort   int          `json:"sshPort"`
	Timer     string       `json:"timer"`
	Watch     string       `json:"watch"`
	Active    bool         `json:"active"`
	Logins    bool         `json:"loginAlerts"`
	Blocks    []GuardBlock `json:"blocks"`
	Closed    []GuardPort  `json:"closed"`
}

const guardHostsKey = "guard.hosts"

var guardMu sync.Mutex

func (s *Service) guardHosts(ctx context.Context) map[string]GuardHost {
	hosts := map[string]GuardHost{}
	_ = s.Store.Setting(ctx, guardHostsKey, &hosts)
	return hosts
}

func (s *Service) updateGuardHost(ctx context.Context, hostID string, change func(*GuardHost)) GuardHost {
	guardMu.Lock()
	defer guardMu.Unlock()
	hosts := s.guardHosts(ctx)
	host := hosts[hostID]
	change(&host)
	hosts[hostID] = host
	_ = s.Store.SaveSetting(ctx, guardHostsKey, hosts)
	return host
}

func (s *Service) guard(ctx context.Context, hostID, args string, timeout time.Duration) (string, error) {
	output, err := s.runHelper(ctx, hostID, guardHelperPath, guardHelper, args, timeout)
	if err != nil {
		return "", err
	}
	if rootRefused(output) {
		return output, ErrNoRoot
	}
	if index := strings.Index(output, "__FAILED__"); index >= 0 {
		reason := strings.TrimSpace(output[index+len("__FAILED__"):])
		switch {
		case strings.Contains(reason, "iptables is not available"):
			return output, ErrGuardUnavailable
		case strings.Contains(reason, "protected address"):
			return output, ErrProtected
		}
		return output, fmt.Errorf("%w: %s", ErrInvalid, reason)
	}
	return output, nil
}

// GuardStatus reads the host's block list and watch state.
func (s *Service) GuardStatus(ctx context.Context, hostID string) (GuardStatus, error) {
	output, err := s.guard(cmdledger.WithRoutine(ctx, true), hostID, "status", 30*time.Second)
	if err != nil {
		return GuardStatus{}, err
	}
	status := GuardStatus{Blocks: []GuardBlock{}, Closed: []GuardPort{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		switch fields[0] {
		case "IPT":
			status.Iptables = len(fields) > 1 && fields[1] == "yes"
		case "SSHPORT":
			if len(fields) > 1 {
				status.SSHPort, _ = strconv.Atoi(fields[1])
			}
		case "TIMER":
			if len(fields) > 1 {
				status.Timer = fields[1]
			}
		case "WATCH":
			if len(fields) > 1 {
				status.Watch = fields[1]
			}
		case "ACTIVE":
			status.Active = len(fields) > 1 && fields[1] == "yes"
		case "R":
			switch {
			case len(fields) >= 5 && fields[1] == "B":
				block := GuardBlock{IP: fields[2], Ports: fields[3]}
				if expires, _ := strconv.ParseInt(fields[4], 10, 64); expires > 0 {
					at := time.Unix(expires, 0).UTC()
					block.ExpiresAt = &at
				}
				if len(fields) > 5 {
					block.Note = fields[5]
				}
				status.Blocks = append(status.Blocks, block)
			case len(fields) >= 4 && fields[1] == "C":
				port, _ := strconv.Atoi(fields[2])
				item := GuardPort{Port: port, Proto: fields[3]}
				if len(fields) > 4 {
					item.Note = fields[4]
				}
				status.Closed = append(status.Closed, item)
			}
		}
	}
	status.Installed = status.Timer == "active" || status.Timer == "cron"
	status.Logins = s.guardHosts(ctx)[hostID].Logins
	return status, nil
}

var guardPorts = regexp.MustCompile(`^(all|web|[0-9]{1,5}(,[0-9]{1,5}){0,14})$`)

func guardNote(note string) string {
	note = strings.Map(func(r rune) rune {
		if r == '\'' || r == '\t' || r == '\n' || r == '\r' || r == '\\' || r == '`' || r == '$' {
			return ' '
		}
		return r
	}, strings.TrimSpace(note))
	return clip(note, 100)
}

func guardAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if ip := net.ParseIP(raw); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return "", ErrProtected
		}
		return ip.String(), nil
	}
	if _, network, err := net.ParseCIDR(raw); err == nil {
		if ones, bits := network.Mask.Size(); (bits == 32 && ones < 16) || (bits == 128 && ones < 48) {
			return "", fmt.Errorf("%w: the range %s is too broad", ErrInvalid, raw)
		}
		return network.String(), nil
	}
	return "", fmt.Errorf("%w: %q is not an address", ErrInvalid, raw)
}

// BlockIP blocks an address on a host (ports "all", "web" or a list) for
// hours (0 = until removed). Whitelisted addresses, this host and the
// panel's own connection are never blocked.
func (s *Service) BlockIP(ctx context.Context, hostID, address, ports string, hours int, note string) (GuardBlock, error) {
	ip, err := guardAddress(address)
	if err != nil {
		return GuardBlock{}, err
	}
	if ports == "" {
		ports = "all"
	}
	if !guardPorts.MatchString(ports) {
		return GuardBlock{}, fmt.Errorf("%w: ports", ErrInvalid)
	}
	if s.addressProtected(ctx, hostID, ip) {
		return GuardBlock{}, ErrProtected
	}
	if strings.Contains(ip, "/") {
		if covered, err := s.hostProtects(ctx, hostID, ip); err != nil {
			return GuardBlock{}, err
		} else if covered {
			return GuardBlock{}, ErrProtected
		}
	}
	if hours < 0 || hours > 24*365 {
		return GuardBlock{}, fmt.Errorf("%w: hours", ErrInvalid)
	}
	expires := int64(0)
	block := GuardBlock{IP: ip, Ports: ports, Note: guardNote(note)}
	if hours > 0 {
		at := s.now().Add(time.Duration(hours) * time.Hour).UTC()
		expires, block.ExpiresAt = at.Unix(), &at
	}
	if _, err := s.guard(ctx, hostID, fmt.Sprintf("block %s %s %d '%s'", ip, ports, expires, block.Note), 60*time.Second); err != nil {
		return GuardBlock{}, err
	}
	s.updateGuardHost(ctx, hostID, func(*GuardHost) {})
	return block, nil
}

func (s *Service) UnblockIP(ctx context.Context, hostID, address string) error {
	ip, err := guardAddress(address)
	if err != nil {
		return err
	}
	_, err = s.guard(ctx, hostID, "unblock "+ip, 60*time.Second)
	return err
}

// ClosePort drops a port for every source but the host itself; it works
// whether or not the host runs a firewall. The SSH port is refused.
func (s *Service) ClosePort(ctx context.Context, hostID string, port int, proto, note string) error {
	if port < 1 || port > 65535 || (proto != "tcp" && proto != "udp") {
		return fmt.Errorf("%w: port", ErrInvalid)
	}
	_, err := s.guard(ctx, hostID, fmt.Sprintf("close %d %s '%s'", port, proto, guardNote(note)), 60*time.Second)
	if err == nil {
		s.updateGuardHost(ctx, hostID, func(*GuardHost) {})
		s.refreshFirewallLater(ctx, hostID)
	}
	return err
}

// refreshFirewallLater re-reads the port exposure after a guard change, so
// "port open" findings resolve (or appear) without waiting for the next check.
func (s *Service) refreshFirewallLater(ctx context.Context, hostID string) {
	go func() {
		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		defer cancel()
		_, _ = s.CollectFirewall(checkCtx, hostID)
	}()
}

func (s *Service) OpenPort(ctx context.Context, hostID string, port int, proto string) error {
	if port < 1 || port > 65535 || (proto != "tcp" && proto != "udp") {
		return fmt.Errorf("%w: port", ErrInvalid)
	}
	_, err := s.guard(ctx, hostID, fmt.Sprintf("open %d %s", port, proto), 60*time.Second)
	if err == nil {
		s.refreshFirewallLater(ctx, hostID)
	}
	return err
}

// SetGuardMonitoring turns the real-time file watch and the SSH login alerts
// on or off for a host.
func (s *Service) SetGuardMonitoring(ctx context.Context, hostID string, on bool) (GuardStatus, error) {
	command := "watch-off"
	if on {
		command = "watch-on"
	}
	if _, err := s.guard(ctx, hostID, command, 60*time.Second); err != nil {
		return GuardStatus{}, err
	}
	s.updateGuardHost(ctx, hostID, func(host *GuardHost) {
		host.Watch, host.Logins = on, on
		if on && host.LoginsSince == 0 {
			host.LoginsSince = -1 // learn the current addresses first
		}
	})
	return s.GuardStatus(ctx, hostID)
}

const knownLoginsPrefix = "ssh.known."

// PollGuard turns the host's guard log into events and checks for SSH logins
// from new addresses.
func (s *Service) PollGuard(ctx context.Context, hostID string, logins bool) error {
	host := s.guardHosts(ctx)[hostID]
	output, err := s.guard(cmdledger.WithRoutine(ctx, true), hostID, "events "+strconv.FormatInt(host.Offset, 10), time.Minute)
	if err != nil {
		return err
	}
	offset, consumed, size := host.Offset, int64(0), int64(-1)
	changes := map[string][]string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "SIZE\t") {
			size, _ = strconv.ParseInt(strings.TrimPrefix(line, "SIZE\t"), 10, 64)
			if size < offset {
				offset = 0
			}
			continue
		}
		if !strings.HasPrefix(line, "E\t") {
			continue
		}
		consumed += int64(len(line)) + 1
		fields := strings.Split(line, "\t")
		if len(fields) >= 5 && fields[2] == "file" {
			at := fields[1]
			if seconds, err := strconv.ParseInt(at, 10, 64); err == nil {
				at = time.Unix(seconds, 0).Local().Format("01-02 15:04:05")
			}
			changes[fields[4]] = append(changes[fields[4]], at+" "+map[string]string{"added": "新增", "changed": "被修改", "removed": "被删除"}[fields[3]])
		}
	}
	if size < 0 {
		return fmt.Errorf("unexpected guard output: %s", clip(output, 200))
	}
	paths := make([]string, 0, len(changes))
	for path := range changes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		severity, title := sensitiveFile(path)
		_, _, err := s.Record(ctx, Event{Category: CategoryIntrusion, Rule: "watch.file", Severity: severity, HostID: hostID, Count: len(changes[path]),
			Fingerprint: "watch|" + hostID + "|" + path, Title: "实时监控：" + title + "：" + path,
			Detail:   fmt.Sprintf("%s 在 %s。这是实时监控捕获的变化；如果是你自己的操作，可以把事件标记为已处理，并在完整性检查中确认新的基线。", path, strings.Join(changes[path], "、")),
			Evidence: map[string]string{"method": "watch", "path": path}})
		if err != nil {
			log.Printf("security: guard event %s %s: %v", hostID, path, err)
		}
	}
	s.updateGuardHost(ctx, hostID, func(stored *GuardHost) { stored.Offset = offset + consumed })
	if !logins {
		return nil
	}
	if err := s.checkRevshells(ctx, hostID); err != nil {
		log.Printf("security: reverse shell check %s: %v", hostID, err)
	}
	if host.Logins {
		return s.checkLogins(ctx, hostID, host)
	}
	return nil
}

// checkRevshells looks for reverse shells every couple of minutes on watched
// hosts; they are often short-lived, so the daily integrity check alone would
// miss most of them. Events stay open until handled.
func (s *Service) checkRevshells(ctx context.Context, hostID string) error {
	output, _, err := s.run(cmdledger.WithRoutine(ctx, true), hostID, asRoot(revshellProbe+"echo __END__\n"), time.Minute)
	if err != nil {
		return err
	}
	if !strings.Contains(output, "__END__") {
		return fmt.Errorf("unexpected output: %s", clip(output, 200))
	}
	snapshot := IntegritySnapshot{}
	for _, line := range strings.Split(output, "\n") {
		if fields := strings.Split(strings.TrimRight(line, "\r"), "\t"); fields[0] == "RS" && len(fields) >= 5 {
			snapshot.Processes = append(snapshot.Processes, parseRevshell(fields))
		}
	}
	for _, event := range integrityEvents(hostID, IntegrityReport{Snapshot: snapshot, Findings: integrityFindings(IntegrityReport{Snapshot: snapshot, BaselineCreated: true})}) {
		if _, _, err := s.Record(ctx, event); err != nil {
			log.Printf("security: record %s: %v", event.Rule, err)
		}
	}
	return nil
}

// checkLogins raises an event for a successful SSH login from an address
// this host has not seen before. The first run only learns.
func (s *Service) checkLogins(ctx context.Context, hostID string, host GuardHost) error {
	now := s.now().Unix()
	since := host.LoginsSince
	learning := since <= 0
	if learning {
		since = now - 30*24*3600
	}
	output, err := s.guard(cmdledger.WithRoutine(ctx, true), hostID, "logins "+strconv.FormatInt(since, 10), time.Minute)
	if err != nil {
		return err
	}
	known := map[string]int64{}
	_ = s.Store.Setting(ctx, knownLoginsPrefix+hostID, &known)
	latest := since
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 5 || fields[0] != "L" || net.ParseIP(fields[4]) == nil {
			continue
		}
		at, _ := strconv.ParseInt(fields[1], 10, 64)
		if at <= host.LoginsSince && !learning {
			continue
		}
		if at > latest {
			latest = at
		}
		ip, user, method := fields[4], clip(fields[3], 64), clip(fields[2], 30)
		_, seen := known[ip]
		known[ip] = at
		if learning || seen || s.IPWhitelisted(ctx, hostID, ip) {
			continue
		}
		severity := Medium
		if user == "root" {
			severity = High
		}
		when := time.Unix(at, 0).Local().Format("2006-01-02 15:04:05")
		_, _, err := s.Record(ctx, Event{Category: CategoryLogin, Rule: "host.ssh.newip", Severity: severity, HostID: hostID, SourceIP: ip, Username: user,
			Fingerprint: "sshnew|" + hostID + "|" + ip + "|" + user, Title: fmt.Sprintf("SSH 新地址登录：%s 从 %s 登录", user, ip),
			Detail:   fmt.Sprintf("%s，账号 %s 用 %s 方式从从未见过的地址 %s 登录成功。如果不是你本人或同事，请立即修改密码、检查 authorized_keys，并封禁该地址。", when, user, method, ip),
			Evidence: map[string]string{"method": "log", "loginMethod": method, "time": when}})
		if err != nil {
			log.Printf("security: ssh login event %s: %v", hostID, err)
		}
	}
	// Keep the known list bounded.
	if len(known) > 500 {
		type entry struct {
			ip string
			at int64
		}
		entries := make([]entry, 0, len(known))
		for ip, at := range known {
			entries = append(entries, entry{ip, at})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].at > entries[j].at })
		known = map[string]int64{}
		for _, item := range entries[:500] {
			known[item.ip] = item.at
		}
	}
	_ = s.Store.SaveSetting(ctx, knownLoginsPrefix+hostID, known)
	if latest < now-60 {
		latest = now - 60 // a little overlap; seen addresses are ignored anyway
	}
	s.updateGuardHost(ctx, hostID, func(stored *GuardHost) { stored.LoginsSince = latest })
	return nil
}

// autoBlockWeb bans the sources of serious web attacks found by the access
// log scan for the configured number of hours.
func (s *Service) autoBlockWeb(ctx context.Context, hostID string, settings Settings) {
	report, err := s.ScanWebLogs(ctx, hostID)
	if err != nil {
		log.Printf("security: web log scan on %s: %v", hostID, err)
		return
	}
	status, err := s.GuardStatus(ctx, hostID)
	if err != nil {
		return
	}
	blocked := map[string]bool{}
	for _, block := range status.Blocks {
		blocked[block.IP] = true
	}
	for _, attacker := range report.Attackers {
		if webAttackSeverity(attacker) != High || blocked[attacker.IP] || net.ParseIP(attacker.IP) == nil {
			continue
		}
		block, err := s.BlockIP(ctx, hostID, attacker.IP, "web", settings.WebBlockHours, "自动封禁：Web 攻击")
		if err != nil {
			continue
		}
		blocked[block.IP] = true
		until := "永久"
		if block.ExpiresAt != nil {
			until = block.ExpiresAt.Local().Format("01-02 15:04") + " 前"
		}
		_, _, _ = s.Record(ctx, Event{Category: CategoryIntrusion, Rule: "web.autoblock", Severity: Medium, HostID: hostID, SourceIP: attacker.IP,
			Fingerprint: "autoblock|" + hostID + "|" + attacker.IP, Title: "已自动封禁 Web 攻击来源：" + attacker.IP,
			Detail:   fmt.Sprintf("%s 有 %d 次严重的攻击请求（命令执行 / Webshell / 大量注入），已禁止其访问 80/443 端口（%s）。可在主机的「主机防护」里解封。", attacker.IP, attacker.Total, until),
			Evidence: map[string]string{"method": "log", "ports": "web"}})
	}
}

var guardPolling sync.Mutex

// pollAllGuard runs in the background loop: the guard log every minute,
// SSH logins every 2 minutes and, when automatic web blocking is on, the
// access log scan every 10 minutes.
func (s *Service) pollAllGuard(ctx context.Context, settings Settings) {
	if !guardPolling.TryLock() {
		return
	}
	state := s.state()
	now := s.now()
	state.mu.Lock()
	if now.Sub(state.lastGuard) < 50*time.Second {
		state.mu.Unlock()
		guardPolling.Unlock()
		return
	}
	state.lastGuard = now
	logins := now.Sub(state.lastLogins) >= 2*time.Minute
	if logins {
		state.lastLogins = now
	}
	web := settings.WebAutoBlock && now.Sub(state.lastWebBlock) >= 10*time.Minute
	if web {
		state.lastWebBlock = now
	}
	state.mu.Unlock()
	go func() {
		defer guardPolling.Unlock()
		var managed map[string]bool // nil: the host list could not be read
		if s.Hosts != nil {
			if list := s.Hosts(ctx); len(list) > 0 {
				managed = map[string]bool{}
				for _, host := range list {
					managed[host.ID] = host.Enabled
				}
			}
		}
		for hostID, host := range s.guardHosts(ctx) {
			// A removed or disabled host keeps its guard settings, but is
			// not polled; nor, for a while, is one where sudo is refused.
			if (managed != nil && !managed[hostID]) || s.agentOffline(ctx, hostID) || rootBlocked(hostID, now) {
				continue
			}
			if host.Watch || host.Logins {
				pollCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
				err := s.PollGuard(pollCtx, hostID, logins)
				logPollFailure("guard", hostID, err)
				noteRootRefused(hostID, err, now)
				cancel()
			}
			if web {
				scanCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
				s.autoBlockWeb(scanCtx, hostID, settings)
				cancel()
			}
		}
	}()
}
