// Package hostexec runs one shell command on a managed host over the host's
// own channel: Direct SSH, or an interactive shell opened through the Agent
// tunnel. It is the single execution seam for AI diagnostics and confirmed
// AI actions; callers decide whether a command may run without confirmation
// (see ReadOnly).
package hostexec

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
	"golang.org/x/crypto/ssh"
)

var (
	ErrUnavailable = errors.New("host command execution is unavailable")
	ErrInvalid     = errors.New("host command is invalid")
)

const (
	DefaultTimeout = 60 * time.Second
	MaxTimeout     = 10 * time.Minute
	maxOutputBytes = 256 << 10
)

// Result is the bounded outcome of one command. ExitCode is -1 when the
// command did not report a status (timeout or a broken channel).
type Result struct {
	HostID     string `json:"hostId"`
	Command    string `json:"command"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exitCode"`
	Transport  string `json:"transport"`
	DurationMS int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated,omitempty"`
	TimedOut   bool   `json:"timedOut,omitempty"`
	// Identity is the account that ran the command when the channel knows it:
	// "root", or "agent" on an Agent host whose root broker is not running.
	Identity string `json:"identity,omitempty"`
	// Notice explains a result the caller may otherwise misread.
	Notice string `json:"notice,omitempty"`
}

type Executor struct {
	Hosts    *hosts.AccessResolver
	Direct   *remote.DirectResolver
	SSH      remote.Connector
	HostKey  ssh.HostKeyCallback
	Sessions *agentsession.Manager
	Tunnel   *agenttunnel.Manager
	// Files writes files on Agent hosts (see WriteFile).
	Files FileWriter
}

// Run executes command on hostID: as root on Linux Agent hosts (through the
// root broker), as SYSTEM on Windows Agent hosts, and as the configured SSH
// account on Direct hosts. stderr is merged into the output.
func (e *Executor) Run(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (Result, error) {
	return e.run(ctx, user, hostID, command, timeout)
}

// RunRoot is Run for work that needs root. Every Agent channel already is;
// it stays a separate name so callers say what they depend on.
func (e *Executor) RunRoot(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (Result, error) {
	return e.run(ctx, user, hostID, command, timeout)
}

// RunWithSecretEnv executes command on hostID while delivering allowlisted
// credential environment variables (such as REDISCLI_AUTH, MYSQL_PWD,
// PGPASSWORD) out of band: via OperationRequest.Env on Linux Agents and via
// SSH stdin on Direct SSH hosts, so secrets never appear in remote shell argv
// or /proc/<pid>/cmdline.
func (e *Executor) RunWithSecretEnv(ctx context.Context, user hosts.User, hostID, command string, env map[string]string, timeout time.Duration) (Result, error) {
	if len(env) == 0 {
		return e.run(ctx, user, hostID, command, timeout)
	}
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 8192 || strings.ContainsRune(command, 0) || !softwarebroker.ValidateExecEnv(env) {
		return Result{}, ErrInvalid
	}
	for _, value := range env {
		if strings.ContainsAny(value, "\r\n") {
			return Result{}, ErrInvalid
		}
	}
	if e == nil || e.Hosts == nil {
		return Result{}, ErrUnavailable
	}
	host, err := e.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Result{}, hosts.ErrDenied
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if timeout > MaxTimeout {
		timeout = MaxTimeout
	}
	started := time.Now()
	var result Result
	if strings.EqualFold(host.ConnectionMode, "agent") {
		if IsWindows(host.OS) {
			return Result{}, ErrUnavailable
		}
		if e.Sessions == nil || e.Tunnel == nil {
			return Result{}, ErrUnavailable
		}
		result, err = e.runAgentFastWithEnv(ctx, user, host.ID, command, env, timeout)
		if errors.Is(err, errNoFast) {
			return Result{HostID: host.ID, Command: command, Transport: "agent-exec", ExitCode: -1}, errors.New("agent does not support secret environment execution")
		}
	} else {
		result, err = e.runDirectWithEnv(ctx, user, host.ID, command, env, timeout)
	}
	result.HostID, result.Command = host.ID, command
	result.DurationMS = time.Since(started).Milliseconds()
	result.Notice = privilegeNotice(result)
	return result, err
}

// RunStoppable is Run for a command a person may stop while it runs. Closing
// the connection does not end a process on the host, so when ctx is cancelled
// or the deadline passes, whatever the command started is ended as well. A
// Windows host keeps the plain Run.
func (e *Executor) RunStoppable(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (Result, error) {
	command = strings.TrimSpace(command)
	tag := "sp-run-" + newMarker()
	wrapped := stoppableCommand(command, tag)
	if command == "" || len(wrapped) > 8192 || e == nil || e.Hosts == nil {
		return e.run(ctx, user, hostID, command, timeout)
	}
	host, err := e.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Result{}, hosts.ErrDenied
	}
	if IsWindows(host.OS) {
		return e.run(ctx, user, hostID, command, timeout)
	}
	result, runErr := e.run(ctx, user, hostID, wrapped, timeout)
	result.Command = command
	if ctx.Err() != nil || result.TimedOut {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_, _ = e.run(stopCtx, user, hostID, stopCommand(tag), 10*time.Second)
	}
	return result, runErr
}

// stoppableCommand names the command's shell after tag: its $0 shows in the
// process list, which is how stopCommand finds it. The line after the command
// keeps that shell alive, since a shell given one simple command replaces
// itself with it.
func stoppableCommand(command, tag string) string {
	return "exec sh -c " + shellQuote(command+"\nexit $?") + " " + tag
}

// stopCommand ends the tagged shell and everything under it, children first.
// The bracket keeps the pattern from matching this script's own command line.
func stopCommand(tag string) string {
	return "stop_tree() { for child in $(pgrep -P \"$1\" 2>/dev/null); do stop_tree \"$child\"; done; kill -TERM \"$1\" 2>/dev/null; }; " +
		"for pid in $(pgrep -f '[" + tag[:1] + "]" + tag[1:] + "' 2>/dev/null); do stop_tree \"$pid\"; done; exit 0"
}

func (e *Executor) run(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (Result, error) {
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 8192 || strings.ContainsRune(command, 0) {
		return Result{}, ErrInvalid
	}
	if e == nil || e.Hosts == nil {
		return Result{}, ErrUnavailable
	}
	host, err := e.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Result{}, hosts.ErrDenied
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if timeout > MaxTimeout {
		timeout = MaxTimeout
	}
	started := time.Now()
	var result Result
	if strings.EqualFold(host.ConnectionMode, "agent") {
		result, err = e.runAgent(ctx, user, host.ID, command, timeout, IsWindows(host.OS))
	} else {
		result, err = e.runDirect(ctx, user, host.ID, command, timeout)
	}
	result.HostID, result.Command = host.ID, command
	result.DurationMS = time.Since(started).Milliseconds()
	result.Notice = privilegeNotice(result)
	return result, err
}

func newMarker() string {
	buffer := make([]byte, 6)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

// wrap runs the command in a subshell and prints a marker with its exit
// status. The marker is assembled by printf at run time, so an echoed copy of
// the input line (interactive PTY) never matches it.
func wrap(command, marker string) string {
	return "( " + command + "\n) 2>&1 </dev/null; printf '\\n__%s_%s__%d\\n' AIX " + marker + " \"$?\""
}

func parse(raw, marker string) (string, int, bool) {
	token := "__AIX_" + marker + "__"
	index := strings.LastIndex(raw, token)
	if index < 0 {
		return raw, -1, false
	}
	rest := raw[index+len(token):]
	end := strings.IndexAny(rest, "\r\n")
	if end >= 0 {
		rest = rest[:end]
	}
	code, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil {
		code = -1
	}
	return strings.TrimRight(raw[:index], "\r\n"), code, true
}

func (e *Executor) runDirect(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (Result, error) {
	result := Result{Transport: "direct-ssh", ExitCode: -1}
	if e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return result, ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, user, hostID)
	if err != nil {
		return result, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return result, err
	}
	defer client.Close()
	marker := newMarker()
	writer := &boundedBuffer{limit: maxOutputBytes}
	runErr := client.RunToWriter(ctx, "sh -c "+shellQuote(wrap(command, marker)), writer, timeout)
	output, code, ok := parse(writer.String(), marker)
	result.Output, result.ExitCode, result.Truncated = output, code, writer.truncated
	if runErr != nil && !ok {
		if errors.Is(runErr, remote.ErrTimeout) || errors.Is(runErr, context.DeadlineExceeded) {
			result.TimedOut = true
			return result, nil
		}
		return result, runErr
	}
	return result, nil
}

func (e *Executor) runDirectWithEnv(ctx context.Context, user hosts.User, hostID, command string, env map[string]string, timeout time.Duration) (Result, error) {
	result := Result{Transport: "direct-ssh", ExitCode: -1}
	if e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return result, ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, user, hostID)
	if err != nil {
		return result, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return result, err
	}
	defer client.Close()
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var prefix strings.Builder
	var stdinBuf strings.Builder
	for _, k := range keys {
		prefix.WriteString("IFS= read -r ")
		prefix.WriteString(k)
		prefix.WriteString("; export ")
		prefix.WriteString(k)
		prefix.WriteString("; ")
		stdinBuf.WriteString(env[k])
		stdinBuf.WriteByte('\n')
	}
	marker := newMarker()
	raw, runErr := client.RunInputWithTimeout(ctx, "sh -c "+shellQuote(prefix.String()+wrap(command, marker)), []byte(stdinBuf.String()), timeout)
	output, code, ok := parse(raw, marker)
	if len(output) > maxOutputBytes {
		output, result.Truncated = cutUTF8(output, maxOutputBytes), true
	}
	result.Output, result.ExitCode = output, code
	if runErr != nil && !ok {
		if errors.Is(runErr, remote.ErrTimeout) || errors.Is(runErr, context.DeadlineExceeded) {
			result.TimedOut = true
			return result, nil
		}
		return result, runErr
	}
	return result, nil
}

func (e *Executor) runAgent(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration, windows bool) (Result, error) {
	result := Result{Transport: "agent-shell", ExitCode: -1}
	if e.Sessions == nil || e.Tunnel == nil {
		return result, ErrUnavailable
	}
	if !windows && fastAllowed(hostID) {
		fast, err := e.runAgentFast(ctx, user, hostID, command, timeout)
		if !errors.Is(err, errNoFast) {
			return fast, err
		}
		markNoFast(hostID)
	}
	purpose := agentsession.Shell
	if windows {
		// The interactive Windows terminal (PSReadLine over ConPTY) echoes and
		// colours its input and never runs the POSIX framing below; the
		// non-interactive PowerShell session runs one framed line instead.
		purpose, result.Transport = agentsession.PowerShell, "agent-powershell"
	}
	session, err := e.Sessions.Open(ctx, user, hostID, purpose)
	if err != nil {
		return result, err
	}
	defer e.Sessions.Close(session.ID)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	channel, err := e.Tunnel.OpenContext(runCtx, session)
	if err != nil {
		return result, err
	}
	defer e.Tunnel.Close(session.ID)
	marker := newMarker()
	opened := false
	var output boundedBuffer
	output.limit = maxOutputBytes
	sendInput := func(text string) error {
		payload, _ := json.Marshal(text)
		return channel.Send(protocol.TunnelFrame{Type: "input", SessionID: session.ID, Purpose: string(purpose), Payload: payload})
	}
	typer := &windowsTyper{command: command, marker: marker}
	advanceWindows := func(raw string, force bool) error {
		text, prelude := typer.next(raw, force)
		if text == "" {
			return nil
		}
		if prelude {
			// If the prompt after the prelude is not recognised, type the
			// command anyway after a short wait.
			go func() {
				select {
				case <-time.After(windowsStepFallback):
					if late, _ := typer.next(output.String(), true); late != "" {
						if err := sendInput(late); err != nil {
							cancel()
						}
					}
				case <-runCtx.Done():
				}
			}()
		}
		return sendInput(text)
	}
	sendWindows := func() error { return advanceWindows(output.String(), true) }
	clean := func(raw string) string {
		if windows {
			raw = stripTerminalControl(raw)
		}
		return stripPrompt(raw, marker)
	}
	for {
		frame, receiveErr := channel.Receive(runCtx)
		if receiveErr != nil {
			if runCtx.Err() != nil && ctx.Err() == nil {
				result.TimedOut = true
				result.Output, _, _ = parse(clean(output.String()), marker)
				result.Truncated = output.truncated
				return result, nil
			}
			return result, receiveErr
		}
		switch frame.Type {
		case "opened":
			if opened {
				continue
			}
			opened = true
			if windows {
				// Typing before PowerShell has drawn its first prompt loses
				// input; the Agent marks that prompt. Older Agents do not, so
				// the command goes anyway after a few seconds.
				go func() {
					select {
					case <-time.After(windowsReadyFallback):
						if err := sendWindows(); err != nil {
							cancel()
						}
					case <-runCtx.Done():
					}
				}()
				continue
			}
			// Disable echo first so the command line does not pollute the output;
			// the begin marker separates any prompt noise from real output.
			// Prompts are cleared on their own line first: a multi-line
			// command is parsed as a whole, so clearing PS2 on the same line
			// would come too late to suppress continuation prompts. History is
			// switched off on that first line, before the command line arrives,
			// so a command carrying a secret (a Redis password in its
			// environment) never lands in the Agent account's shell history.
			if err := sendInput("unset HISTFILE; set +o history 2>/dev/null; PS1=; PS2=; stty -echo 2>/dev/null\nprintf '\\n__%s_%s__\\n' AIB " + marker + "; " + wrap(command, marker) + "; exit\n"); err != nil {
				return result, err
			}
		case "data":
			var text string
			if json.Unmarshal(frame.Payload, &text) != nil {
				text = string(frame.Payload)
			}
			output.WriteString(text)
			if windows {
				if err := advanceWindows(output.String(), false); err != nil {
					return result, err
				}
			}
			if value, code, ok := parse(clean(output.String()), marker); ok {
				result.Output, result.ExitCode, result.Truncated = value, code, output.truncated
				return result, nil
			}
		case "error":
			if frame.Error != "" {
				return result, errors.New(frame.Error)
			}
			return result, ErrUnavailable
		case "closed", "exit":
			value, code, _ := parse(clean(output.String()), marker)
			result.Output, result.ExitCode, result.Truncated = value, code, output.truncated
			return result, nil
		}
	}
}

// IsWindows reports whether a host's recorded operating system is Windows.
func IsWindows(os string) bool {
	return strings.Contains(strings.ToLower(os), "windows")
}

// wrapPowerShell frames a PowerShell command as one input line: the script is
// Base64-encoded (no quoting or multi-line continuation issues), prints the
// begin marker, runs the command with errors merged into its output, and
// prints the end marker with an exit status. Both markers are assembled with
// -f at run time, so an echoed copy of the input line never matches them.
func wrapPowerShell(command, marker string) string {
	script := "$ProgressPreference='SilentlyContinue'\n" +
		"[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)\n" +
		"Write-Output (\"`n__{0}_{1}__\" -f 'AIB','" + marker + "')\n" +
		"$global:LASTEXITCODE=0; $before=$Error.Count; $failed=$false\n" +
		"try { & {\n" + command + "\n} 2>&1 | Out-String -Width 200 | Write-Output } catch { $_ | Out-String | Write-Output; $failed=$true }\n" +
		"$code = if ($LASTEXITCODE) { $LASTEXITCODE } elseif ($failed -or $Error.Count -gt $before) { 1 } else { 0 }\n" +
		"Write-Output (\"`n__{0}_{1}__{2}\" -f 'AIX','" + marker + "',$code)\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(script))
	return "& ([scriptblock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + encoded + "'))))"
}

const (
	// windowsReadyMarker is printed by the Windows Agent with PowerShell's
	// first prompt (see agentclient startTerminal).
	windowsReadyMarker   = "__SERVER_PANEL_TERMINAL_READY_51D6C2A8__"
	windowsReadyFallback = 4 * time.Second
	windowsStepFallback  = 2 * time.Second
	windowsChunk         = 200
)

// windowsTyper decides what to type into the Agent's PowerShell console:
// the prelude once the first prompt is drawn, the command once the prelude
// has run (the next prompt). force skips the wait for a prompt.
type windowsTyper struct {
	mu              sync.Mutex
	command, marker string
	step, baseline  int
}

func (w *windowsTyper) next(raw string, force bool) (text string, prelude bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.step == 0 && (force || windowsReady(raw)):
		w.step, w.baseline = 1, windowsPrompts(raw)
		return powerShellPrelude, true
	case w.step == 1 && (force || windowsPrompts(raw) > w.baseline):
		w.step = 2
		return powerShellInput(w.command, w.marker), false
	}
	return "", false
}

var powerShellPrompt = regexp.MustCompile(`PS [A-Za-z]:\\[^\r\n>]*>`)

// windowsReady reports that PowerShell has drawn its first prompt. The
// Agent's marker can be painted over before the pseudo-console sends the
// screen, so the prompt itself counts too.
func windowsReady(raw string) bool {
	return strings.Contains(raw, windowsReadyMarker) || powerShellPrompt.MatchString(stripTerminalControl(strings.ReplaceAll(raw, "\r\n", "")))
}

// powerShellInput types a framed command into the Agent's interactive
// PowerShell console. PSReadLine is unloaded first (it redraws the whole line
// for every chunk it receives, which made a 5 KB line take minutes), and the
// encoded script arrives in short lines appended to a variable, so no line
// approaches the console's input limits.
// The prelude goes alone: PSReadLine treats input that arrives together as a
// paste and only inserts line breaks, so the rest is typed once the next
// prompt shows the prelude has run.
const powerShellPrelude = "Remove-Module PSReadLine -ErrorAction SilentlyContinue\r"

// windowsPrompts counts the PowerShell prompts drawn so far.
func windowsPrompts(raw string) int {
	return len(powerShellPrompt.FindAllStringIndex(stripTerminalControl(strings.ReplaceAll(raw, "\r\n", "")), -1))
}

func powerShellInput(command, marker string) string {
	full := wrapPowerShell(command, marker)
	start := strings.Index(full, "('") + 2
	end := strings.LastIndex(full, "')")
	encoded := full[start:end]
	var b strings.Builder
	for i := 0; i < len(encoded); i += windowsChunk {
		chunk := encoded[i:min(len(encoded), i+windowsChunk)]
		if i == 0 {
			b.WriteString("$__sp='" + chunk + "'\r")
		} else {
			b.WriteString("$__sp+='" + chunk + "'\r")
		}
	}
	b.WriteString("& ([scriptblock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($__sp))))\r")
	b.WriteString("exit\r")
	return b.String()
}

var terminalControl = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[=>()][0-9A-Za-z]?`)

// stripTerminalControl removes the cursor, colour and title sequences a
// Windows console (ConPTY) adds around output.
func stripTerminalControl(raw string) string {
	return terminalControl.ReplaceAllString(raw, "")
}

// stripPrompt drops everything up to and including the begin marker line.
func stripPrompt(raw, marker string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	token := "__AIB_" + marker + "__"
	if index := strings.Index(raw, token); index >= 0 {
		raw = strings.TrimLeft(raw[index+len(token):], "\r\n")
	}
	return raw
}

// boundedTail is what a boundedBuffer keeps beyond its limit: the end marker
// and exit status are the last thing a command prints, so a long output must
// not lose them.
const boundedTail = 4 << 10

type boundedBuffer struct {
	mu        sync.Mutex
	builder   strings.Builder
	tail      string
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.WriteString(string(p))
	return len(p), nil
}

func (b *boundedBuffer) WriteString(value string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > 0 && (b.truncated || b.builder.Len()+len(value) > b.limit) {
		if !b.truncated {
			kept := cutUTF8(value, b.limit-b.builder.Len())
			b.builder.WriteString(kept)
			value = value[len(kept):]
			b.truncated = true
		}
		b.tail += value
		if len(b.tail) > boundedTail {
			b.tail = b.tail[len(b.tail)-boundedTail:]
		}
		return
	}
	b.builder.WriteString(value)
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.truncated {
		return b.builder.String()
	}
	tail := b.tail
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return b.builder.String() + "\n... output truncated ...\n" + tail
}

// cutUTF8 returns value cut to at most limit bytes on a character boundary.
func cutUTF8(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

// privilegeNotice tells the reader of a failed command that it did not run as
// root, and how to change that, so a permission error is not a dead end.
func privilegeNotice(result Result) string {
	if result.Identity != "agent" || result.ExitCode == 0 {
		return ""
	}
	lower := strings.ToLower(result.Output)
	if strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted") || strings.Contains(result.Output, "权限不够") {
		return "The command ran as the Agent account because the root helper is not running on this host. Start it with: systemctl start server-panel-software-broker, or reinstall the Agent from the host page."
	}
	return ""
}

var shellQuote = shellquote.Quote

// Describe is a short human label for audit records.
func Describe(result Result) string {
	return fmt.Sprintf("exit=%d transport=%s duration=%dms", result.ExitCode, result.Transport, result.DurationMS)
}

// InstallInputPrelude reads the first line of the session input into
// $SP_INPUT. It runs before the command, which itself starts with stdin
// closed (see wrap).
const InstallInputPrelude = "IFS= read -r SP_INPUT; export SP_INPUT; "

// InstallOverSSH runs command on hostID over its Direct SSH connection; the
// first line of input is in $SP_INPUT (InstallInputPrelude). connected runs once the session is open and before the
// command starts: the Agent install switches the host to Agent mode there,
// so the new Agent can register, while this session stays on SSH.
func (e *Executor) InstallOverSSH(ctx context.Context, user hosts.User, hostID, command string, input []byte, timeout time.Duration, connected func() error) (Result, error) {
	result := Result{Transport: "direct-ssh", ExitCode: -1}
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return result, ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, user, hostID)
	if err != nil {
		return result, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return result, err
	}
	defer client.Close()
	if connected != nil {
		if err := connected(); err != nil {
			return result, err
		}
	}
	marker := newMarker()
	raw, runErr := client.RunInputWithTimeout(ctx, "sh -c "+shellQuote(InstallInputPrelude+wrap(command, marker)), input, timeout)
	output, code, ok := parse(raw, marker)
	if len(output) > maxOutputBytes {
		output, result.Truncated = cutUTF8(output, maxOutputBytes), true
	}
	result.Output, result.ExitCode = output, code
	if runErr != nil && !ok {
		if errors.Is(runErr, remote.ErrTimeout) || errors.Is(runErr, context.DeadlineExceeded) {
			result.TimedOut = true
			return result, nil
		}
		return result, runErr
	}
	return result, nil
}

// RescueOverSSH runs command over the saved SSH connection of an Agent host
// whose Agent is down, to restart or reinstall it. input reaches the
// command's stdin as $SP_INPUT, as for InstallOverSSH.
func (e *Executor) RescueOverSSH(ctx context.Context, user hosts.User, hostID, command string, input []byte, timeout time.Duration) (Result, error) {
	result := Result{Transport: "direct-ssh", ExitCode: -1}
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return result, ErrUnavailable
	}
	connection, err := e.Direct.ResolveRescue(ctx, user, hostID)
	if err != nil {
		return result, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return result, err
	}
	defer client.Close()
	marker := newMarker()
	raw, runErr := client.RunInputWithTimeout(ctx, "sh -c "+shellQuote(InstallInputPrelude+wrap(command, marker)), input, timeout)
	output, code, ok := parse(raw, marker)
	if len(output) > maxOutputBytes {
		output, result.Truncated = cutUTF8(output, maxOutputBytes), true
	}
	result.Output, result.ExitCode = output, code
	if runErr != nil && !ok {
		if errors.Is(runErr, remote.ErrTimeout) || errors.Is(runErr, context.DeadlineExceeded) {
			result.TimedOut = true
			return result, nil
		}
		return result, runErr
	}
	return result, nil
}

// WrapForTest is the shell text InstallOverSSH runs for command, so tests
// can run it exactly as the host does.
func WrapForTest(command string) string {
	return InstallInputPrelude + wrap(command, newMarker())
}
