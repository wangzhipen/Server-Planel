// Package hostjob runs a shell script detached on a host, for work that can
// take longer than one host command may (a Docker build, saving an image).
// The script's output goes to a log that ends with "__EXIT__ <code>".
package hostjob

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
)

var idShape = regexp.MustCompile(`^[a-f0-9]{16}$`)

// NewID returns a job id.
func NewID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// ValidID says whether id is shaped like a job id.
func ValidID(id string) bool { return idShape.MatchString(id) }

func base(id string) string { return "/var/tmp/sp-job-" + id }

// StartScript starts body detached as job id and prints __STARTED__. The
// body runs under sh with the job's directory unchanged; checks that should
// refuse the job before it starts belong in pre, which may print
// "__FAILED__ <reason>" and exit.
func StartScript(id, pre, body string) string {
	log := base(id)
	const marker = "SP_JOB_EOF"
	body = strings.TrimRight(body, "\n")
	return strings.Join([]string{
		pre,
		"L='" + log + "'",
		`[ -e "$L.log" ] && { echo '__FAILED__ 这个任务已经在运行'; exit 0; }`,
		`umask 077; : > "$L.log"`,
		`cat > "$L.sh" <<'` + marker + `'`,
		"( " + body + "\n) 2>&1",
		`echo "__EXIT__ $?"`,
		`rm -f "$0"`,
		marker,
		`$(command -v setsid || true) nohup sh "$L.sh" >>"$L.log" 2>&1 </dev/null &`,
		`echo __STARTED__`,
	}, "\n") + "\n"
}

// StatusScript prints the end of job id's log; a finished job's log is
// removed once read.
func StatusScript(id string) string {
	return "L='" + base(id) + "'; [ -f \"$L.log\" ] || { echo __GONE__; exit 0; }; O=$(tail -c 6000 \"$L.log\"); printf '%s\n' \"$O\"; case \"$(printf '%s\n' \"$O\" | tail -n 1)\" in '__EXIT__ '*) rm -f \"$L.log\";; esac; exit 0"
}

// Status is where a job stands.
type Status struct {
	State string `json:"state"` // running, done or failed
	Log   string `json:"log"`
}

// ParseStatus reads StatusScript's output.
func ParseStatus(output string) Status {
	output = strings.TrimRight(output, "\r\n")
	if strings.TrimSpace(output) == "__GONE__" {
		return Status{State: "failed", Log: "没有找到这个任务（可能已经结束）"}
	}
	lines := strings.Split(output, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	code, finished := strings.CutPrefix(last, "__EXIT__ ")
	if !finished {
		return Status{State: "running", Log: output}
	}
	log := strings.Join(lines[:len(lines)-1], "\n")
	if strings.TrimSpace(code) == "0" {
		return Status{State: "done", Log: log}
	}
	return Status{State: "failed", Log: log}
}

// Failed reads a refusal printed by StartScript's pre or the start itself.
func Failed(output string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if reason, ok := strings.CutPrefix(strings.TrimSpace(line), "__FAILED__ "); ok {
			return reason, true
		}
	}
	return "", false
}
