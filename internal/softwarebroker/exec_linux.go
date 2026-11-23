//go:build linux

package softwarebroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// serveExec runs one shell command as root when permitted by broker policy.
// The command stops when the Agent hangs up or at its deadline.
func (h *handler) serveExec(w http.ResponseWriter, r *http.Request) {
	if h.disableRootExec {
		h.audit(r, "/v1/exec", "root", false, "disabled by broker policy")
		http.Error(w, "root exec endpoint is disabled by broker policy", http.StatusForbidden)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxExecCommandBytes+8192))
	decoder.DisallowUnknownFields()
	var request protocol.OperationRequest
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || !validExec(request) {
		h.audit(r, "/v1/exec", "root", false, "invalid exec request")
		http.Error(w, "exec request is not allowed", http.StatusBadRequest)
		return
	}
	if h.execSlots != nil {
		select {
		case h.execSlots <- struct{}{}:
			defer func() { <-h.execSlots }()
		default:
			h.audit(r, "/v1/exec", "root", false, "exec concurrency limit reached")
			http.Error(w, "root exec helper is busy", http.StatusTooManyRequests)
			return
		}
	}
	seconds := request.TimeoutSeconds
	if seconds <= 0 {
		seconds = 60
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(seconds)*time.Second)
	defer cancel()
	sum := sha256.Sum256([]byte(request.Command))
	output, code, err := runRootCommandWithEnv(ctx, request.Command, request.Env)
	h.audit(r, "/v1/exec", "root", true, fmt.Sprintf("len=%d sha256=%s envKeys=%d timeout=%ds exit=%d", len(request.Command), hex.EncodeToString(sum[:8]), len(request.Env), seconds, code))
	result := protocol.OperationResponse{Success: err == nil, Area: request.Area, Action: request.Action, Output: output, ExitCode: code, Identity: "root"}
	if err != nil {
		result.Error = err.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func validExec(request protocol.OperationRequest) bool {
	return request.Area == "exec" && request.Action == "root" && request.Confirm && strings.TrimSpace(request.Command) != "" &&
		len(request.Command) <= MaxExecCommandBytes && !strings.ContainsRune(request.Command, 0) &&
		request.TimeoutSeconds >= 0 && request.TimeoutSeconds <= MaxExecSeconds &&
		request.Name == "" && request.Secret == "" && ValidateExecEnv(request.Env)
}

// runRootCommand starts a clean root environment instead of inheriting the
// broker's: uid and gid 0 with root's only group, root's HOME and a full PATH.
// A background job left behind by a finished command keeps running.
func runRootCommand(ctx context.Context, command string) (string, int, error) {
	return runRootCommandWithEnv(ctx, command, nil)
}

func runRootCommandWithEnv(ctx context.Context, command string, extraEnv map[string]string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Dir = "/root"
	if info, err := os.Stat(cmd.Dir); err != nil || !info.IsDir() {
		cmd.Dir = "/"
	}
	locale := rootLocale()
	cmd.Env = []string{
		"HOME=/root", "USER=root", "LOGNAME=root", "SHELL=/bin/sh",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=" + locale, "LC_ALL=" + locale,
	}
	if len(extraEnv) > 0 {
		keys := make([]string, 0, len(extraEnv))
		for k := range extraEnv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if AllowedSecretEnvKey(k) {
				cmd.Env = append(cmd.Env, k+"="+extraEnv[k])
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: &syscall.Credential{Uid: 0, Gid: 0, Groups: []uint32{0}}}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	output := &execOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return output.String(), -1, errors.New("command timed out")
		}
		return output.String(), -1, errors.New("command cancelled")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return output.String(), exitErr.ExitCode(), nil
	}
	// A background job still holding the output pipe does not fail the
	// command that started it; it exited successfully.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return output.String(), -1, err
	}
	return output.String(), 0, nil
}

func rootLocale() string {
	for _, candidate := range []struct{ name, path string }{
		{"C.UTF-8", "/usr/lib/locale/C.UTF-8"},
		{"C.UTF-8", "/usr/lib/locale/C.utf8"},
		{"en_US.UTF-8", "/usr/lib/locale/en_US.utf8"},
	} {
		if _, err := os.Stat(candidate.path); err == nil {
			return candidate.name
		}
	}
	if _, err := os.Stat("/usr/lib/locale/locale-archive"); err == nil {
		return "en_US.UTF-8"
	}
	return "C.UTF-8"
}

// execOutput keeps the head of the output and its last few KB, where the
// command's own conclusion usually is.
type execOutput struct {
	head bytes.Buffer
	tail []byte
	lost bool
}

const execTailBytes = 8 << 10

func (o *execOutput) Write(value []byte) (int, error) {
	written := len(value)
	if room := MaxExecOutputBytes - execTailBytes - o.head.Len(); room > 0 {
		take := min(room, len(value))
		o.head.Write(value[:take])
		value = value[take:]
	}
	if len(value) > 0 {
		o.tail = append(o.tail, value...)
		if len(o.tail) > execTailBytes {
			o.tail = append(o.tail[:0], o.tail[len(o.tail)-execTailBytes:]...)
			o.lost = true
		}
	}
	return written, nil
}

func (o *execOutput) String() string {
	if !o.lost {
		return o.head.String() + string(o.tail)
	}
	tail := o.tail
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return strings.ToValidUTF8(o.head.String(), "") + "\n... output truncated ...\n" + string(tail)
}
