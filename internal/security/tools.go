package security

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The Security Center does not ship its own detection rules. It drives
// established open-source tools on each host — Lynis (hardening audit),
// ClamAV (malware scan) and fail2ban (brute-force banning) — and turns their
// results into events and one-click actions.

// Runner runs one panel-authored script on a host and returns its combined
// output. Only validated values are ever substituted into these scripts.
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (output string, exitCode int, err error)

// HostRef is what the scheduler needs to know about a host.
type HostRef struct {
	Group        string // inventory environment, used to group hosts
	ID, Name, OS string
	Mode         string // agent | direct
	Enabled      bool
}

const workDir = "/var/lib/server-panel/security"
const quarantineDir = "/var/lib/server-panel/quarantine"

// asRoot runs a script as root: directly for root, through sudo -n for a
// non-root SSH account. The payload is base64 so no quoting reaches the shell.
func asRoot(script string) string {
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(script)) + `' | base64 -d | $S sh`
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

var jobIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{7,63}$`)

// ToolStatus reports which tools a host has.
type ToolStatus struct {
	Lynis          bool   `json:"lynis"`
	LynisVersion   string `json:"lynisVersion,omitempty"`
	ClamAV         bool   `json:"clamav"`
	ClamAVVersion  string `json:"clamavVersion,omitempty"`
	ClamAVReady    *bool  `json:"clamavReady,omitempty"`
	Fail2ban       bool   `json:"fail2ban"`
	Fail2banActive bool   `json:"fail2banActive"`
	Fail2banPanel  bool   `json:"fail2banPanel"` // the panel's jail settings are installed
	Rkhunter       bool   `json:"rkhunter"`
	RkhunterVer    string `json:"rkhunterVersion,omitempty"`
	Trivy          bool   `json:"trivy"`
	Docker         bool   `json:"docker"`
	CheckedAt      string `json:"checkedAt"`
	Error          string `json:"error,omitempty"`
}

const toolStatusScript = `
export PATH="$PATH:/usr/local/bin:/usr/local/sbin"
if command -v lynis >/dev/null 2>&1; then printf 'lynis\t1\t%s\n' "$(lynis show version 2>/dev/null | head -n1)"; else printf 'lynis\t0\t\n'; fi
if command -v clamscan >/dev/null 2>&1; then
  v=$(clamscan --version 2>/dev/null | head -n1); printf 'clamav\t1\t%s\n' "$v"
  ready=0; case "$v" in */[0-9]*/*) ready=1 ;; esac
  printf 'clamav-db\t%s\t\n' "$ready"
else printf 'clamav\t0\t\n'; fi
if command -v fail2ban-client >/dev/null 2>&1; then
  a=0; fail2ban-client ping >/dev/null 2>&1 && a=1
  p=0; [ -f /etc/fail2ban/jail.d/server-panel.local ] && p=1
  printf 'fail2ban\t1\t%s\t%s\n' "$a" "$p"
else printf 'fail2ban\t0\t0\t0\n'; fi
if command -v rkhunter >/dev/null 2>&1; then printf 'rkhunter\t1\t%s\n' "$(rkhunter --version 2>/dev/null | awk 'NF {print $NF; exit}')"; else printf 'rkhunter\t0\t\n'; fi
printf 'trivy\t%s\t\n' "$(command -v trivy >/dev/null 2>&1 && echo 1 || echo 0)"
printf 'docker\t%s\t\n' "$(command -v docker >/dev/null 2>&1 && echo 1 || echo 0)"
`

func parseToolStatus(output string) ToolStatus {
	var status ToolStatus
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) < 3 {
			continue
		}
		switch fields[0] {
		case "lynis":
			status.Lynis, status.LynisVersion = fields[1] == "1", strings.TrimSpace(fields[2])
		case "clamav":
			status.ClamAV, status.ClamAVVersion = fields[1] == "1", strings.TrimSpace(fields[2])
		case "clamav-db":
			ready := fields[1] == "1"
			status.ClamAVReady = &ready
		case "rkhunter":
			status.Rkhunter, status.RkhunterVer = fields[1] == "1", strings.TrimSpace(fields[2])
		case "trivy":
			status.Trivy = fields[1] == "1"
		case "docker":
			status.Docker = fields[1] == "1"
		case "fail2ban":
			status.Fail2ban = fields[1] == "1"
			status.Fail2banActive = fields[2] == "1"
			status.Fail2banPanel = len(fields) > 3 && fields[3] == "1"
		}
	}
	return status
}

// startJobScript stores body on the host and runs it detached, so a long
// scan survives the panel's command timeout. Output lands in <job>.out and
// the exit code in <job>.done.
func startJobScript(job, body string) (string, error) {
	if !jobIDPattern.MatchString(job) {
		return "", ErrInvalid
	}
	encoded, unpack := packJobBody("D=" + workDir + "\nJ=" + job + "\n" + body)
	return asRoot(fmt.Sprintf(`D=%s; J=%s
mkdir -p "$D" && chmod 700 "$D" || exit 1
find "$D" -maxdepth 1 -type f -mtime +7 ! -name "fw*" ! -name "tamper*" ! -name "guard*" ! -name "hard*" -delete 2>/dev/null
printf '%%s' '%s' | base64 -d %s> "$D/$J.sh"
nohup setsid sh -c 'echo $$ > "$0/$1.pid"; sh "$0/$1.sh" > "$0/$1.out" 2>&1; echo $? > "$0/$1.done"' "$D" "$J" >/dev/null 2>&1 &
echo __STARTED__`, workDir, job, encoded, unpack)), nil
}

// packJobBody encodes a job script, compressing a long one so it still fits in
// one terminal line. unpack is the shell pipeline step that restores it.
func packJobBody(body string) (encoded, unpack string) {
	if len(body) < 1500 {
		return base64.StdEncoding.EncodeToString([]byte(body)), ""
	}
	var packed bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	_, _ = writer.Write([]byte(body))
	_ = writer.Close()
	return base64.StdEncoding.EncodeToString(packed.Bytes()), "| gzip -dc "
}

func pollJobScript(job string) (string, error) {
	if !jobIDPattern.MatchString(job) {
		return "", ErrInvalid
	}
	return asRoot(fmt.Sprintf(`D=%s; J=%s
[ ! -f "$D/$J.done" ] && P=$(cat "$D/$J.pid" 2>/dev/null) && [ "$P" ] && ! grep -qa "$J" "/proc/$P/cmdline" 2>/dev/null && { echo "the job stopped without finishing (did the host restart?)" >> "$D/$J.out"; echo 255 > "$D/$J.done"; }
if [ -f "$D/$J.done" ]; then echo "__DONE__ $(cat "$D/$J.done")"; tail -c 400000 "$D/$J.out"
elif [ -f "$D/$J.sh" ]; then echo __RUNNING__
else echo __UNKNOWN__; ls -la "$D" 2>&1 | tail -n 15; fi`, workDir, job)), nil
}

// jobResult is a parsed poll answer.
type jobResult struct {
	Done     bool
	Unknown  bool
	ExitCode int
	Output   string
}

func parsePoll(output string) jobResult {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	switch {
	case strings.HasPrefix(strings.TrimSpace(output), "__RUNNING__"):
		return jobResult{}
	case strings.HasPrefix(strings.TrimSpace(output), "__UNKNOWN__"):
		// The host answered and the job's files are gone; keep what the
		// directory held for diagnosis.
		return jobResult{Unknown: true, Output: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(output), "__UNKNOWN__"))}
	}
	index := strings.Index(output, "__DONE__ ")
	if index < 0 {
		// An empty or unreadable answer (a dropped connection, a busy
		// terminal) says nothing about the job: ask again next round.
		return jobResult{}
	}
	rest := output[index+len("__DONE__ "):]
	line, body, _ := strings.Cut(rest, "\n")
	code, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		code = -1
	}
	return jobResult{Done: true, ExitCode: code, Output: body}
}

// cancelJobScript stops a running job's whole process group (the job runs in
// its own session) and records it as cancelled.
func cancelJobScript(job string) (string, error) {
	if !jobIDPattern.MatchString(job) {
		return "", ErrInvalid
	}
	return asRoot(fmt.Sprintf(`D=%s; J=%s
[ -f "$D/$J.done" ] && { echo __FINISHED__; exit 0; }
P=$(cat "$D/$J.pid" 2>/dev/null)
# A PID left from before a host restart may belong to something else now.
if [ -n "$P" ] && grep -qa "$J" "/proc/$P/cmdline" 2>/dev/null; then kill -TERM -- "-$P" 2>/dev/null || kill -TERM "$P" 2>/dev/null; sleep 1; kill -KILL -- "-$P" 2>/dev/null; fi
echo 130 > "$D/$J.done"; echo __CANCELLED__`, workDir, job)), nil
}
