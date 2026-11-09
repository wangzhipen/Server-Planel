package security

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// Fail2banSettings are the panel's defaults for the sshd jail.
type Fail2banSettings struct {
	MaxRetry int `json:"maxRetry"`
	FindTime int `json:"findTime"` // seconds
	BanTime  int `json:"banTime"`  // seconds; -1 bans permanently
}

func (s Fail2banSettings) normalized() Fail2banSettings {
	if s.MaxRetry < 2 || s.MaxRetry > 50 {
		s.MaxRetry = 5
	}
	if s.FindTime < 60 || s.FindTime > 86400 {
		s.FindTime = 600
	}
	if s.BanTime != -1 && (s.BanTime < 60 || s.BanTime > 30*86400) {
		s.BanTime = 3600
	}
	return s
}

var jailPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

const fail2banConfig = "/etc/fail2ban/jail.d/server-panel.local"

// fail2banLogScript works out where fail2ban reads sshd's log from: the
// usual files, the systemd journal (which needs Python's systemd module, missing
// from a fail2ban installed from source or a minimal Python), or else a file
// that a small service fills from the journal. It prints files, journal or
// logfile for the setup script.
const fail2banLogScript = `export PATH="$PATH:/usr/local/bin:/usr/local/sbin"
if [ -f /var/log/secure ] || [ -f /var/log/auth.log ]; then echo files; exit 0; fi
PY=$(sed -n '1s/^#! *\([^ ]*\).*/\1/p' "$(command -v fail2ban-server)" 2>/dev/null); case "$PY" in ""|*/env) PY=python3 ;; esac
journal() { "$PY" -c 'import systemd.journal' >/dev/null 2>&1; }
if ! journal; then
  if command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then $(command -v dnf || command -v yum) install -y -q python3-systemd >/dev/null 2>&1
  elif command -v apt-get >/dev/null 2>&1; then apt-get install -y -q python3-systemd >/dev/null 2>&1; fi
fi
if journal; then echo journal; exit 0; fi
# Still none: a small service copies sshd's journal lines to a file in the
# usual syslog form, which fail2ban reads like /var/log/secure.
L=/var/log/server-panel-sshd.log; mkdir -p /usr/local/lib/server-panel; touch "$L"; chmod 600 "$L"
cat > /usr/local/lib/server-panel/sshd-log.sh <<'SH'
#!/bin/sh
journalctl -f -n 0 -o short _COMM=sshd _COMM=sshd-session | sed -u 's/ sshd-session\[/ sshd[/' >> /var/log/server-panel-sshd.log
SH
chmod 755 /usr/local/lib/server-panel/sshd-log.sh
cat > /etc/systemd/system/server-panel-sshd-log.service <<'UNIT'
[Unit]
Description=sshd log lines for fail2ban (Server Panel)
After=systemd-journald.service

[Service]
ExecStart=/usr/local/lib/server-panel/sshd-log.sh
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload; systemctl enable --now server-panel-sshd-log >/dev/null 2>&1
[ -d /etc/logrotate.d ] && printf '%s\n' "$L {" '  weekly' '  rotate 4' '  missingok' '  notifempty' '  copytruncate' '}' > /etc/logrotate.d/server-panel-sshd
echo logfile
`

// fail2banSetupScript installs the panel's jail file. Whitelisted addresses
// and the address the panel connects from (for Direct SSH hosts) go into
// ignoreip so they can never be banned. The previous file is kept and put
// back if fail2ban rejects the new one.
func fail2banSetupScript(settings Fail2banSettings, ignore []string, logs string) (string, error) {
	settings = settings.normalized()
	if logs != "journal" && logs != "logfile" {
		logs = "files"
	}
	safe := []string{"127.0.0.1/8", "::1"}
	for _, value := range ignore {
		value = strings.TrimSpace(value)
		if strings.Contains(value, "/") {
			if _, _, err := net.ParseCIDR(value); err != nil {
				return "", ErrInvalid
			}
		} else if net.ParseIP(value) == nil {
			return "", ErrInvalid
		}
		safe = append(safe, value)
	}
	return asRoot(fmt.Sprintf(`export PATH="$PATH:/usr/local/bin:/usr/local/sbin"
command -v fail2ban-client >/dev/null 2>&1 || { echo "__MISSING__ fail2ban"; exit 3; }
C=%s; mkdir -p /etc/fail2ban/jail.d
IGN=%s
[ -n "${SSH_CLIENT%%%% *}" ] && IGN="$IGN ${SSH_CLIENT%%%% *}"
[ -f /var/lib/server-panel/security/guard.panel ] && IGN="$IGN $(tr '\n' ' ' < /var/lib/server-panel/security/guard.panel)"
P=$(sshd -T 2>/dev/null | awk '$1=="port"{p=p (p?",":"") $2} END{print p}'); P=${P:-ssh}
case %s in journal) B=systemd; LP="" ;; logfile) B=auto; LP="logpath = /var/log/server-panel-sshd.log" ;; *) B=auto; LP="" ;; esac
BA=iptables-multiport; command -v nft >/dev/null 2>&1 && BA=nftables-multiport
systemctl is-active --quiet firewalld 2>/dev/null && BA=firewallcmd-rich-rules
[ -f "$C" ] && cp -f "$C" "$C.bak"
cat > "$C" <<EOF
# Managed by Server Panel Security Center; edits here are overwritten.
[DEFAULT]
ignoreip = $IGN
maxretry = %d
findtime = %d
bantime = %d
banaction = $BA

[sshd]
enabled = true
port = $P
backend = $B
$LP
EOF
systemctl enable fail2ban >/dev/null 2>&1
if systemctl is-active --quiet fail2ban; then fail2ban-client reload >/dev/null 2>&1; else systemctl start fail2ban; fi
# A small host takes a while to start fail2ban and its jails.
i=0; while [ $i -lt 25 ]; do fail2ban-client status sshd >/dev/null 2>&1 && break; i=$((i+1)); sleep 1; done
if fail2ban-client status sshd >/dev/null 2>&1; then rm -f "$C.bak"; echo __OK__; exit 0; fi
echo "__FAILED__ $( { fail2ban-client -t 2>&1 | grep -iE 'error|fail|no file' | tail -n 3; journalctl -u fail2ban -n 4 --no-pager 2>/dev/null | grep -v '^--'; grep -iE 'error' /var/log/fail2ban.log 2>/dev/null | tail -n 3; } | tr '\n' ' ' | cut -c1-600)"
if [ -f "$C.bak" ]; then mv -f "$C.bak" "$C"; else rm -f "$C"; fi
fail2ban-client reload >/dev/null 2>&1
exit 1`, shellQuote(fail2banConfig), shellQuote(strings.Join(safe, " ")), logs, settings.MaxRetry, settings.FindTime, settings.BanTime)), nil
}

const fail2banStatusScript = `export PATH="$PATH:/usr/local/bin:/usr/local/sbin"
command -v fail2ban-client >/dev/null 2>&1 || { echo "__MISSING__ fail2ban"; exit 3; }
fail2ban-client ping >/dev/null 2>&1 || { echo "__DOWN__"; exit 0; }
for j in $(fail2ban-client status 2>/dev/null | sed -n 's/.*Jail list:[[:space:]]*//p' | tr ',' ' '); do
  s=$(fail2ban-client status "$j" 2>/dev/null)
  v() { printf '%s\n' "$s" | sed -n "s/.*$1:[[:space:]]*//p" | head -n1; }
  printf 'J\t%s\t%s\t%s\t%s\t%s\t%s\n' "$j" "$(v 'Currently failed')" "$(v 'Total failed')" "$(v 'Currently banned')" "$(v 'Total banned')" "$(v 'Banned IP list')"
done
`

// Jail is one fail2ban jail's counters and current bans.
type Jail struct {
	Name            string   `json:"name"`
	CurrentlyFailed int      `json:"currentlyFailed"`
	TotalFailed     int      `json:"totalFailed"`
	CurrentlyBanned int      `json:"currentlyBanned"`
	TotalBanned     int      `json:"totalBanned"`
	Banned          []string `json:"banned"`
}

type Fail2banStatus struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Jails     []Jail `json:"jails"`
}

func parseFail2banStatus(output string) Fail2banStatus {
	status := Fail2banStatus{Installed: !strings.Contains(output, "__MISSING__"), Jails: []Jail{}}
	status.Running = status.Installed && !strings.Contains(output, "__DOWN__")
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 7 || fields[0] != "J" || !jailPattern.MatchString(fields[1]) {
			continue
		}
		number := func(value string) int { n, _ := strconv.Atoi(strings.TrimSpace(value)); return n }
		jail := Jail{Name: fields[1], CurrentlyFailed: number(fields[2]), TotalFailed: number(fields[3]), CurrentlyBanned: number(fields[4]), TotalBanned: number(fields[5]), Banned: []string{}}
		for _, ip := range strings.Fields(fields[6]) {
			if net.ParseIP(ip) != nil && len(jail.Banned) < 1000 {
				jail.Banned = append(jail.Banned, ip)
			}
		}
		status.Jails = append(status.Jails, jail)
	}
	return status
}

func fail2banEvents(hostID string, status Fail2banStatus) []Event {
	events := []Event{}
	for _, jail := range status.Jails {
		for _, ip := range jail.Banned {
			events = append(events, Event{
				Category: CategoryLogin, Rule: "fail2ban.banned", Severity: Medium, HostID: hostID, SourceIP: ip,
				Fingerprint: "fail2ban|" + hostID + "|" + jail.Name + "|" + ip,
				Title:       "暴力破解来源已被封禁",
				Detail:      fmt.Sprintf("fail2ban 的 %s 规则因多次登录失败封禁了 %s。如果这是你自己的地址，可以解封并加入白名单。", jail.Name, ip),
				Evidence:    map[string]string{"tool": "fail2ban", "method": "log", "jail": jail.Name},
			})
		}
	}
	return events
}

// fail2banBanScript bans or unbans one address in one jail.
func fail2banBanScript(jail, ip string, ban bool) (string, error) {
	if !jailPattern.MatchString(jail) || net.ParseIP(ip) == nil {
		return "", ErrInvalid
	}
	verb := "unbanip"
	if ban {
		verb = "banip"
	}
	return asRoot(fmt.Sprintf(`PATH="$PATH:/usr/local/bin" fail2ban-client set %s %s %s >/dev/null && echo __OK__`, shellQuote(jail), verb, shellQuote(net.ParseIP(ip).String()))), nil
}
