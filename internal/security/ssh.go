package security

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SSH and login security: the effective sshd settings (sshd -T), which
// accounts have login keys, recent successful logins and failed attempts by
// source address. Collection is read-only.

const sshCollectScript = `echo __SSHD__
sshd -T 2>/dev/null | grep -Ei '^(port|permitrootlogin|passwordauthentication|pubkeyauthentication|permitemptypasswords|maxauthtries|logingracetime|x11forwarding|allowusers|allowgroups|clientaliveinterval|kbdinteractiveauthentication|usepam|loglevel) '
echo __KEYS__
awk -F: '($3==0 || $3>=1000) && $7 !~ /(nologin|false)$/ {print $1"\t"$6}' /etc/passwd | while IFS="$(printf '\t')" read -r u h; do
  n=0; [ -f "$h/.ssh/authorized_keys" ] && n=$(grep -cE '^[^#]*(ssh-|ecdsa-|sk-)' "$h/.ssh/authorized_keys" 2>/dev/null)
  printf 'K\t%s\t%s\n' "$u" "$n"
  if [ "$n" -gt 0 ] 2>/dev/null; then ssh-keygen -lf "$h/.ssh/authorized_keys" 2>/dev/null | head -n 100 | while read -r b f rest; do printf 'P\t%s\t%s\t%s\t%s\n' "$u" "$b" "$f" "$rest"; done; fi
done
L=""
if command -v journalctl >/dev/null 2>&1; then L=$(journalctl -u sshd -u ssh --since -24h --no-pager -o short-iso 2>/dev/null | tail -n 50000); fi
[ -z "$L" ] && for f in /var/log/secure /var/log/auth.log; do [ -f "$f" ] && L=$(tail -n 50000 "$f" | grep sshd); done
echo __AUTH__
printf '%s\n' "$L" | grep -E 'Accepted [a-z-]+ for ' | tail -n 50 | sed -E -e 's|^([^ ]+ +[^ ]+( +[0-9:]+)?).*Accepted ([a-z-]+) for ([^ ]+) from ([^ ]+) .*(SHA256:[A-Za-z0-9+/]+).*|A\t\1\t\3\t\4\t\5\t\6|;t' -e 's/^([^ ]+ +[^ ]+( +[0-9:]+)?).*Accepted ([a-z-]+) for ([^ ]+) from ([^ ]+).*/A\t\1\t\3\t\4\t\5/'
printf '%s\n' "$L" | grep -E 'Failed [a-z-]+ for |Invalid user ' | grep -oE 'from [0-9a-fA-F:.]+' | awk '{c[$2]++} END {for (ip in c) print "F\t" ip "\t" c[ip]}' | sort -t "$(printf '\t')" -k3 -nr | head -n 50
`

// SSHLogin is one successful login.
type SSHLogin struct {
	Time   string `json:"time"`
	Method string `json:"method"`
	User   string `json:"user"`
	From   string `json:"from"`
	Key    string `json:"key,omitempty"` // fingerprint of the key that logged in
}

// SSHKey is one entry of an account's authorized_keys.
type SSHKey struct {
	User        string `json:"user"`
	Bits        int    `json:"bits"`
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Comment     string `json:"comment"`
	Weak        bool   `json:"weak,omitempty"`
}

var sshKeyFingerprint = regexp.MustCompile(`^(SHA256|MD5):[A-Za-z0-9+/=:]{8,100}$`)

// parseSSHKey reads one ssh-keygen -l line: bits, fingerprint and
// "comment (TYPE)".
func parseSSHKey(user, bits, fingerprint, rest string) (SSHKey, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(bits))
	if err != nil || n <= 0 || !sshKeyFingerprint.MatchString(strings.TrimSpace(fingerprint)) {
		return SSHKey{}, false
	}
	key := SSHKey{User: clip(user, 64), Bits: n, Fingerprint: strings.TrimSpace(fingerprint)}
	rest = strings.TrimSpace(rest)
	if open := strings.LastIndex(rest, " ("); open >= 0 && strings.HasSuffix(rest, ")") {
		key.Type = clip(rest[open+2:len(rest)-1], 20)
		rest = rest[:open]
	} else if strings.HasPrefix(rest, "(") && strings.HasSuffix(rest, ")") {
		key.Type, rest = clip(rest[1:len(rest)-1], 20), ""
	}
	if rest != "no comment" {
		key.Comment = clip(rest, 120)
	}
	key.Weak = weakSSHKey(key.Type, key.Bits)
	return key, true
}

// weakSSHKey: DSA keys and RSA keys under 2048 bits are no longer safe.
func weakSSHKey(kind string, bits int) bool {
	switch strings.ToUpper(kind) {
	case "DSA":
		return true
	case "RSA":
		return bits < 2048
	}
	return false
}

// SSHFailure is the failed-attempt count for one source in the last 24h.
type SSHFailure struct {
	IP    string `json:"ip"`
	Count int    `json:"count"`
}

// SSHFinding explains one risky setting.
type SSHFinding struct {
	Setting  string   `json:"setting"`
	Value    string   `json:"value"`
	Severity Severity `json:"severity"`
	Title    string   `json:"title"`
	Advice   string   `json:"advice"`
}

type SSHReport struct {
	Settings  map[string]string `json:"settings"`
	Keys      map[string]int    `json:"keys"` // account -> number of login keys
	KeyList   []SSHKey          `json:"keyList"`
	Logins    []SSHLogin        `json:"logins"`
	Failures  []SSHFailure      `json:"failures"`
	Findings  []SSHFinding      `json:"findings"`
	Available bool              `json:"available"` // sshd -T produced settings
}

// loginTime drops the host name that follows an ISO timestamp from journald
// ("2026-10-15T02:59:02+0800 web01"); syslog times ("Oct 15 02:59:02") are kept.
func loginTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 10 && raw[4] == '-' && raw[7] == '-' {
		if index := strings.IndexByte(raw, ' '); index > 0 {
			return raw[:index]
		}
	}
	return raw
}

func parseSSHReport(output string) SSHReport {
	report := SSHReport{Settings: map[string]string{}, Keys: map[string]int{}, KeyList: []SSHKey{}, Logins: []SSHLogin{}, Failures: []SSHFailure{}, Findings: []SSHFinding{}}
	section := ""
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		switch strings.TrimSpace(line) {
		case "__SSHD__", "__KEYS__", "__AUTH__":
			section = strings.Trim(strings.TrimSpace(line), "_")
			continue
		}
		switch section {
		case "SSHD":
			key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
			if ok && key != "" {
				report.Settings[strings.ToLower(key)] = clip(strings.TrimSpace(value), 200)
			}
		case "KEYS":
			fields := strings.Split(line, "\t")
			if len(fields) == 3 && fields[0] == "K" {
				n, _ := strconv.Atoi(strings.TrimSpace(fields[2]))
				report.Keys[clip(fields[1], 64)] = n
			}
			if len(fields) == 5 && fields[0] == "P" && len(report.KeyList) < 500 {
				if key, ok := parseSSHKey(fields[1], fields[2], fields[3], fields[4]); ok {
					report.KeyList = append(report.KeyList, key)
				}
			}
		case "AUTH":
			fields := strings.Split(line, "\t")
			switch {
			case (len(fields) == 5 || len(fields) == 6) && fields[0] == "A" && net.ParseIP(fields[4]) != nil && len(report.Logins) < 50:
				login := SSHLogin{Time: clip(loginTime(fields[1]), 40), Method: clip(fields[2], 30), User: clip(fields[3], 64), From: fields[4]}
				if len(fields) == 6 && sshKeyFingerprint.MatchString(strings.TrimSpace(fields[5])) {
					login.Key = strings.TrimSpace(fields[5])
				}
				report.Logins = append(report.Logins, login)
			case len(fields) == 3 && fields[0] == "F" && net.ParseIP(fields[1]) != nil:
				n, _ := strconv.Atoi(strings.TrimSpace(fields[2]))
				report.Failures = append(report.Failures, SSHFailure{IP: fields[1], Count: n})
			}
		}
	}
	sort.Slice(report.Failures, func(i, j int) bool { return report.Failures[i].Count > report.Failures[j].Count })
	report.Available = len(report.Settings) > 0
	report.Findings = sshFindings(report)
	return report
}

// sshFindings explains settings that weaken SSH. Each maps to a field of
// the SSH policy, which is how they are fixed.
func sshFindings(report SSHReport) []SSHFinding {
	findings := []SSHFinding{}
	get := func(key string) string { return strings.ToLower(report.Settings[key]) }
	if !report.Available {
		return findings
	}
	if get("permitemptypasswords") == "yes" {
		findings = append(findings, SSHFinding{"permitemptypasswords", "yes", Critical, "允许空密码登录", "在 SSH 策略中关闭空密码登录。"})
	}
	if get("permitrootlogin") == "yes" {
		findings = append(findings, SSHFinding{"permitrootlogin", "yes", Medium, "root 可以用密码直接登录", "改为仅允许密钥登录 root（prohibit-password），或禁止 root 登录。"})
	}
	if get("passwordauthentication") == "yes" {
		findings = append(findings, SSHFinding{"passwordauthentication", "yes", Low, "允许密码登录", "配置好登录密钥后，可在 SSH 策略中关闭密码登录；同时建议开启 fail2ban。"})
	}
	if n, err := strconv.Atoi(get("maxauthtries")); err == nil && n > 6 {
		findings = append(findings, SSHFinding{"maxauthtries", strconv.Itoa(n), Low, "单次连接允许的认证次数偏多", "在 SSH 策略中设为 3–6。"})
	}
	if get("x11forwarding") == "yes" {
		findings = append(findings, SSHFinding{"x11forwarding", "yes", Low, "开启了 X11 转发", "服务器通常不需要，可在 SSH 策略中关闭。"})
	}
	return findings
}

func sshEvents(hostID string, report SSHReport) []Event {
	events := []Event{}
	for _, finding := range report.Findings {
		events = append(events, Event{Category: CategoryBaseline, Rule: "ssh." + finding.Setting, Severity: finding.Severity, HostID: hostID,
			Fingerprint: "ssh|" + hostID + "|" + finding.Setting, Title: "SSH：" + finding.Title,
			Detail: fmt.Sprintf("当前 %s = %s。%s", finding.Setting, finding.Value, finding.Advice), Evidence: map[string]string{"tool": "sshd -T", "method": MethodConfig, "setting": finding.Setting, "value": finding.Value}})
	}
	for _, key := range report.KeyList {
		if !key.Weak {
			continue
		}
		events = append(events, Event{Category: CategoryBaseline, Rule: "ssh.weak_key", Severity: Medium, HostID: hostID, Username: key.User,
			Fingerprint: "sshkey|" + hostID + "|" + key.User + "|" + key.Fingerprint, Title: fmt.Sprintf("SSH：账号 %s 有弱登录密钥", key.User),
			Detail:   fmt.Sprintf("%s 的 authorized_keys 里有 %d 位 %s 密钥（%s %s），已不再安全。建议换成 Ed25519 或 4096 位 RSA 密钥后删除它。", key.User, key.Bits, key.Type, key.Fingerprint, key.Comment),
			Evidence: map[string]string{"tool": "ssh-keygen -l", "method": MethodConfig, "fingerprint": key.Fingerprint, "bits": strconv.Itoa(key.Bits), "type": key.Type}})
	}
	for _, failure := range report.Failures {
		if failure.Count < 20 {
			continue
		}
		severity := Medium
		if failure.Count >= 200 {
			severity = High
		}
		events = append(events, Event{Category: CategoryLogin, Rule: "ssh.failed_logins", Severity: severity, HostID: hostID, SourceIP: failure.IP, Count: 1,
			Fingerprint: "sshfail|" + hostID + "|" + failure.IP, Title: "SSH 登录失败次数异常",
			Detail:   fmt.Sprintf("%s 在过去 24 小时内 SSH 登录失败 %d 次。建议开启 fail2ban 防爆破，或在主机防火墙中限制 SSH 来源。", failure.IP, failure.Count),
			Evidence: map[string]string{"tool": "sshd 日志", "method": "log", "failures24h": strconv.Itoa(failure.Count)}})
	}
	return events
}

// CollectSSH reads SSH settings and login activity, records findings and
// keeps the report for the page.
func (s *Service) CollectSSH(ctx context.Context, hostID string) (SSHReport, error) {
	output, _, err := s.run(cmdledger.WithRoutine(ctx, true), hostID, asRoot(sshCollectScript), 90*time.Second)
	if err != nil {
		return SSHReport{}, err
	}
	report := parseSSHReport(output)
	if !report.Available {
		return report, fmt.Errorf("sshd -T returned no settings (is OpenSSH server installed?)")
	}
	_ = s.Store.SaveReport(ctx, hostID, "ssh", report, s.now())
	events := sshEvents(hostID, report)
	s.recordAll(ctx, events, "ssh|"+hostID+"|")
	still := map[string]bool{}
	for _, event := range events {
		still[event.Fingerprint] = true
	}
	_, _ = s.Store.ResolveMissing(ctx, "sshfail|"+hostID+"|", still, s.now())
	_, _ = s.Store.ResolveMissing(ctx, "sshkey|"+hostID+"|", still, s.now())
	return report, nil
}
