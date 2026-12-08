package aitools

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Interactive terminals (DA3): a shell that stays open in a workspace, for
// interactive set-up, state that carries from one command to the next
// (cd, environment), dev servers and REPLs. On a host the shell runs under
// util-linux script (a real pseudo terminal) as the directory's owner, fed
// from an input file and writing its output to a file, both under the
// project's .server-panel/term/<id>/; on the user's computer the client runs
// it in a Windows pseudo console. The person sees every terminal in the work
// panel and can type into it; what they type is shown to the assistant at
// its next read. A terminal no one touched for 30 minutes closes by itself
// unless it was opened with keep.

const (
	termReadBytes   = 64 << 10
	termIdleMinutes = 30
	maxTerminals    = 6
)

var (
	termIDPattern    = regexp.MustCompile(`^t[0-9a-f]{10}$`)
	errTermID        = errors.New("termId 不对：用 term_open 返回的 ID（term_list 可以列出）")
	errTermMissing   = errors.New("这个终端不存在或已被清理；用 term_list 看还开着的终端，或 term_open 新开一个")
	errTermPassword  = errors.New("终端在等密码或口令：这只能由用户自己输入。请告诉用户在工作面板的终端里输入，输好后再用 term_read 继续")
	errTermEnded     = errors.New("这个终端已经结束了（shell 已退出）；用 term_read 看最后的输出，需要时 term_open 新开一个")
	errTermGone      = errors.New("这个终端已经关闭")
	errTermShellDone = errors.New("这个终端的 shell 已经退出")
	errTerminalShell = errors.New("shell 只能是 bash、powershell 或 cmd（本机工作区）；主机上固定用 bash（没有时用 sh）")
)

func newTermID() string {
	var raw [5]byte
	_, _ = rand.Read(raw[:])
	return "t" + hex.EncodeToString(raw[:])
}

// termInfo is one terminal as term_list shows it.
type termInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Shell   string `json:"shell,omitempty"`
	RunID   string `json:"runId,omitempty"`
	Keep    bool   `json:"keep,omitempty"`
	Alive   bool   `json:"alive"`
	Exit    *int   `json:"exit,omitempty"`
	Closed  string `json:"closed,omitempty"`
	Size    int64  `json:"size"`
	Created int64  `json:"created,omitempty"`
	Idle    int64  `json:"idle,omitempty"`
}

type termMeta struct {
	Name    string `json:"name,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Shell   string `json:"shell,omitempty"`
	RunID   string `json:"runId,omitempty"`
	Created int64  `json:"created,omitempty"`
}

// termReadSpec: Offset -1 reads from the assistant's place (and moves it),
// -2 the last Max bytes, a number from there; Peek neither moves the place
// nor counts as activity.
type termReadSpec struct {
	Offset  int64  `json:"offset"`
	Max     int    `json:"max"`
	Wait    string `json:"wait,omitempty"`
	Quiet   int    `json:"quiet,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
	Peek    bool   `json:"peek,omitempty"`
}

type termChunk struct {
	Missing  bool   `json:"missing,omitempty"`
	From     int64  `json:"from"`
	Size     int64  `json:"size"`
	Skipped  int64  `json:"skipped,omitempty"`
	Data     string `json:"data,omitempty"` // base64
	User     string `json:"user,omitempty"` // base64: what the person typed since the assistant's last read
	Alive    bool   `json:"alive"`
	Exit     *int   `json:"exit,omitempty"`
	Closed   string `json:"closed,omitempty"`
	Found    bool   `json:"found,omitempty"`
	TimedOut bool   `json:"timedOut,omitempty"`
	Idle     int64  `json:"idle,omitempty"`
}

// ---- the two backends ----

// ownerPanelDir gives the folder's owner a panel subfolder it runs from
// (terminals, language servers). A save runs as root and keeps .server-panel
// at mode 700, creating it as root when it was missing: without owning
// .server-panel itself the owner could not reach anything inside it, and
// every terminal and language server in the project failed to start.
func ownerPanelDir(w workspaceCall, sub string) string {
	owner := w.ws.Owner
	if owner == "" || owner == "root" || !ownerName.MatchString(owner) {
		return ""
	}
	base := strings.TrimRight(w.ws.Root, "/") + "/" + wsPanelDir
	return "chown " + shQuote(owner) + " " + shQuote(base) + " 2>/dev/null; chown -R " + shQuote(owner) + " " + shQuote(base+"/"+sub) + " 2>/dev/null"
}

func termDir(w workspaceCall, id string) string {
	return strings.TrimRight(w.ws.Root, "/") + "/.server-panel/term/" + id
}

func (d *Deps) termOpen(ctx context.Context, w workspaceCall, id, dir, name, shell string, keep bool) (termInfo, error) {
	meta := termMeta{Name: name, Dir: relPath(w.ws.Root, dir), Shell: shell, RunID: ai.RequestIDFrom(ctx), Created: time.Now().Unix()}
	if w.onClient() {
		var out termInfo
		err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "term.open", map[string]any{"root": w.winRoot, "dir": windowsFromBash(dir), "id": id, "name": name, "shell": shell, "keep": keep, "runId": meta.RunID, "cols": 160, "rows": 40}, &out)
		return out, err
	}
	encodedMeta, _ := json.Marshal(meta)
	t := termDir(w, id)
	keepLine := "rm -f " + shQuote(t+"/keep")
	if keep {
		keepLine = ": > " + shQuote(t+"/keep")
	}
	chown := ownerPanelDir(w, "term")
	script := strings.Join([]string{
		"inside " + shQuote(dir),
		"command -v script >/dev/null 2>&1 || { echo 'ERR 主机上没有 script 命令（util-linux 包），装上后再试，或改用 run_command'; exit 5; }",
		"script -V 2>&1 | grep -qi util-linux || { echo 'ERR 主机上的 script 不是 util-linux 的版本，开不了终端；请改用 run_command'; exit 5; }",
		"T=" + shQuote(t),
		"mkdir -p \"$T\" && : > \"$T/in\" && : > \"$T/out\" && : > \"$T/user\" && echo 0 > \"$T/airead\" && echo 0 > \"$T/userread\" && touch \"$T/touch\" || { echo 'ERR 不能在工作区里建终端目录'; exit 6; }",
		"printf %s " + shQuote(base64.StdEncoding.EncodeToString(encodedMeta)) + " | base64 -d > \"$T/meta\"",
		keepLine,
		"SH=sh; command -v bash >/dev/null 2>&1 && SH=bash",
		"printf %s " + shQuote(base64.StdEncoding.EncodeToString([]byte(termRunScript))) + " | base64 -d > \"$T/run.sh\"",
		"echo \"$SH\" > \"$T/shell\"",
		chown,
		"DET=; command -v setsid >/dev/null 2>&1 && DET=setsid",
		"$DET nohup " + asOwner(w.ws.Owner, "sh "+shQuote(t+"/run.sh")+" "+shQuote(t)+" "+shQuote(dir)+" $(cat "+shQuote(t+"/shell")+")") + " > /dev/null 2>&1 < /dev/null &",
		"i=0; while [ $i -lt 20 ] && [ ! -s \"$T/pid\" ]; do sleep 0.3 2>/dev/null || sleep 1; i=$((i+1)); done",
		"if [ -s \"$T/pid\" ]; then echo \"STARTED $SH\"; else echo 'ERR 终端没有启动'; tail -c 400 \"$T/out\" 2>/dev/null; fi",
	}, "\n")
	output, _, err := d.runInWorkspace(ctx, w, script, 40*time.Second)
	if err != nil {
		return termInfo{}, err
	}
	started := ""
	for _, line := range strings.Split(output, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "STARTED "); ok {
			started = rest
		}
	}
	if started == "" {
		return termInfo{}, fmt.Errorf("终端没有启动：%s", truncate(strings.TrimSpace(output), 300))
	}
	return termInfo{ID: id, Name: name, Dir: meta.Dir, Shell: started, RunID: meta.RunID, Keep: keep, Alive: true, Created: meta.Created}, nil
}

// termRunScript runs on the host as the owner: the shell inside script,
// fed from the input file, and a watchdog that ends it after 30 idle
// minutes unless it is kept.
const termRunScript = `T=$1; D=$2; S=$3
cd "$D" || exit 1
echo $$ > "$T/pid"
export TERM=xterm-256color COLUMNS=160 LINES=40 SERVER_PANEL_AI=1 PAGER=cat GIT_PAGER=cat SYSTEMD_PAGER=cat
( while sleep 60; do
    [ -f "$T/keep" ] && continue
    if [ -n "$(find "$T/touch" -mmin +30 2>/dev/null)" ]; then echo idle > "$T/closed"; kill -TERM 0; fi
  done ) > /dev/null 2>&1 &
tail -c +1 -f "$T/in" 2>/dev/null | script -qfec "stty cols 160 rows 40 2>/dev/null; exec $S -i" "$T/out" > /dev/null 2>&1
echo $? > "$T/exit"
kill -TERM 0 2>/dev/null
`

// termWrite sends data to the terminal; typed (when the person typed it) is
// what the assistant is told they typed.
func (d *Deps) termWrite(ctx context.Context, w workspaceCall, id string, data, typed []byte) error {
	if w.onClient() {
		return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "term.write", map[string]any{"root": w.winRoot, "id": id, "data": base64.StdEncoding.EncodeToString(data), "user": typed != nil, "typed": base64.StdEncoding.EncodeToString(typed)}, nil)
	}
	encoded := shQuote(base64.StdEncoding.EncodeToString(data))
	lines := []string{
		"T=" + shQuote(termDir(w, id)),
		"[ -f \"$T/pid\" ] || { echo MISSING; exit 0; }",
		"P=$(cat \"$T/pid\"); kill -0 \"$P\" 2>/dev/null || { echo ENDED; exit 0; }",
		"printf %s " + encoded + " | base64 -d >> \"$T/in\"; touch \"$T/touch\"",
	}
	if typed != nil {
		lines = append(lines, "printf %s "+shQuote(base64.StdEncoding.EncodeToString(typed))+" | base64 -d >> \"$T/user\"")
	}
	lines = append(lines, "echo SENT")
	output, _, err := d.runInWorkspace(ctx, w, strings.Join(lines, "\n"), 20*time.Second)
	if err != nil {
		return err
	}
	switch {
	case strings.Contains(output, "MISSING"):
		return errTermMissing
	case strings.Contains(output, "ENDED"):
		return errTermEnded
	case !strings.Contains(output, "SENT"):
		return fmt.Errorf("没有送达终端：%s", truncate(strings.TrimSpace(output), 200))
	}
	return nil
}

func (d *Deps) termRead(ctx context.Context, w workspaceCall, id string, spec termReadSpec) (termChunk, error) {
	if spec.Max <= 0 || spec.Max > termReadBytes {
		spec.Max = termReadBytes
	}
	spec.Timeout = max(0, min(spec.Timeout, 120))
	if spec.Quiet <= 0 {
		spec.Quiet = 2
	}
	var chunk termChunk
	if w.onClient() {
		args := map[string]any{"root": w.winRoot, "id": id, "offset": spec.Offset, "max": spec.Max, "wait": spec.Wait, "quiet": spec.Quiet, "timeout": spec.Timeout, "peek": spec.Peek}
		err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "term.read", args, &chunk)
		if err == nil && chunk.Missing {
			err = errTermMissing
		}
		return chunk, err
	}
	touch := "touch \"$T/touch\""
	if spec.Peek {
		touch = ":"
	}
	script := fmt.Sprintf(`T=%s
[ -f "$T/pid" ] || { echo MISSING; exit 0; }
MODE=%d; MAX=%d; QUIET=%d; LIMIT=%d
W=$(printf %%s %s | base64 -d)
if [ "$MODE" = -1 ]; then OFF=$(cat "$T/airead" 2>/dev/null || echo 0); elif [ "$MODE" -ge 0 ] 2>/dev/null; then OFF=$MODE; else OFF=-1; fi
end=$(( $(date +%%s) + LIMIT )); last=-1; still=0
while :; do
  size=$(wc -c < "$T/out" | tr -d ' ')
  alive=0; kill -0 "$(cat "$T/pid" 2>/dev/null)" 2>/dev/null && alive=1
  [ "$alive" = 1 ] && [ "$LIMIT" -gt 0 ] || break
  start=$OFF; [ "$start" -lt 0 ] && start=0
  if [ -n "$W" ] && tail -c +$((start+1)) "$T/out" 2>/dev/null | grep -qF -- "$W"; then echo FOUND; break; fi
  if [ "$size" = "$last" ]; then still=$((still+1)); [ -z "$W" ] && [ "$still" -ge "$QUIET" ] && break; else still=0; last=$size; fi
  [ "$(date +%%s)" -ge "$end" ] && { echo TIMEOUT; break; }
  sleep 1
done
size=$(wc -c < "$T/out" | tr -d ' ')
[ "$OFF" -lt 0 ] && OFF=$((size-MAX))
[ "$OFF" -lt 0 ] && OFF=0
[ "$OFF" -gt "$size" ] && OFF=$size
SKIP=0; if [ $((size-OFF)) -gt "$MAX" ]; then SKIP=$((size-MAX-OFF)); OFF=$((size-MAX)); fi
echo "SIZE $size"; echo "FROM $OFF"; echo "SKIPPED $SKIP"; echo "ALIVE $alive"
[ -f "$T/exit" ] && echo "EXIT $(cat "$T/exit")"
[ -f "$T/closed" ] && echo "CLOSED $(cat "$T/closed")"
now=$(date +%%s); seen=$(stat -c %%Y "$T/touch" 2>/dev/null || echo "$now"); echo "IDLE $((now-seen))"
%s
if [ "$MODE" = -1 ]; then
  echo "$size" > "$T/airead"
  U=$(cat "$T/userread" 2>/dev/null || echo 0); us=$(wc -c < "$T/user" | tr -d ' ')
  if [ "$us" -gt "$U" ]; then echo "USER $(tail -c +$((U+1)) "$T/user" | head -c 4096 | base64 | tr -d '\n')"; fi
  echo "$us" > "$T/userread"
fi
echo "DATA $(tail -c +$((OFF+1)) "$T/out" | head -c $((size-OFF)) | base64 | tr -d '\n')"
`, shQuote(termDir(w, id)), spec.Offset, spec.Max, spec.Quiet, spec.Timeout, shQuote(base64.StdEncoding.EncodeToString([]byte(spec.Wait))), touch)
	output, _, err := d.runInWorkspace(ctx, w, script, time.Duration(spec.Timeout+40)*time.Second)
	if err != nil {
		return chunk, err
	}
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		number, _ := strconv.ParseInt(value, 10, 64)
		switch key {
		case "MISSING":
			return chunk, errTermMissing
		case "FOUND":
			chunk.Found = true
		case "TIMEOUT":
			chunk.TimedOut = true
		case "SIZE":
			chunk.Size = number
		case "FROM":
			chunk.From = number
		case "SKIPPED":
			chunk.Skipped = number
		case "ALIVE":
			chunk.Alive = value == "1"
		case "EXIT":
			code := int(number)
			chunk.Exit = &code
		case "CLOSED":
			chunk.Closed = value
		case "IDLE":
			chunk.Idle = number
		case "USER":
			chunk.User = value
		case "DATA":
			chunk.Data = value
		}
	}
	return chunk, nil
}

func (d *Deps) termClose(ctx context.Context, w workspaceCall, id string) error {
	if w.onClient() {
		return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "term.close", map[string]any{"root": w.winRoot, "id": id}, nil)
	}
	script := "T=" + shQuote(termDir(w, id)) + `
[ -f "$T/pid" ] || { echo MISSING; exit 0; }
P=$(cat "$T/pid")
[ -f "$T/closed" ] || echo closed > "$T/closed"
if kill -0 "$P" 2>/dev/null; then G=$(ps -o pgid= -p "$P" 2>/dev/null | tr -d ' '); [ -n "$G" ] && kill -TERM -- "-$G" 2>/dev/null; kill -TERM "$P" 2>/dev/null; fi
echo CLOSED`
	output, _, err := d.runInWorkspace(ctx, w, script, 20*time.Second)
	if err != nil {
		return err
	}
	if strings.Contains(output, "MISSING") {
		return errTermMissing
	}
	return nil
}

func (d *Deps) termList(ctx context.Context, w workspaceCall) ([]termInfo, error) {
	if w.onClient() {
		var out struct {
			Terminals []termInfo `json:"terminals"`
		}
		err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "term.list", map[string]any{"root": w.winRoot}, &out)
		return out.Terminals, err
	}
	// Ended terminals untouched for a day are cleared away here.
	script := "B=" + shQuote(strings.TrimRight(w.ws.Root, "/")+"/.server-panel/term") + `
[ -d "$B" ] || exit 0
now=$(date +%s)
for T in "$B"/t*; do
  [ -f "$T/pid" ] || continue
  alive=0; kill -0 "$(cat "$T/pid")" 2>/dev/null && alive=1
  if [ "$alive" = 0 ] && [ -n "$(find "$T/touch" -mmin +1440 2>/dev/null)" ]; then rm -rf -- "$T"; continue; fi
  seen=$(stat -c %Y "$T/touch" 2>/dev/null || echo "$now")
  echo "TERM ${T##*/} $alive $(wc -c < "$T/out" | tr -d ' ') $((now-seen)) $([ -f "$T/keep" ] && echo 1 || echo 0) $(cat "$T/exit" 2>/dev/null || echo -) $(cat "$T/closed" 2>/dev/null || echo -) $(base64 < "$T/meta" | tr -d '\n')"
done`
	output, _, err := d.runInWorkspace(ctx, w, script, 20*time.Second)
	if err != nil {
		return nil, err
	}
	var out []termInfo
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 8 || fields[0] != "TERM" || !termIDPattern.MatchString(fields[1]) {
			continue
		}
		info := termInfo{ID: fields[1], Alive: fields[2] == "1", Keep: fields[5] == "1"}
		info.Size, _ = strconv.ParseInt(fields[3], 10, 64)
		info.Idle, _ = strconv.ParseInt(fields[4], 10, 64)
		if code, err := strconv.Atoi(fields[6]); err == nil {
			info.Exit = &code
		}
		if fields[7] != "-" {
			info.Closed = fields[7]
		}
		if len(fields) > 8 {
			var meta termMeta
			if raw, err := base64.StdEncoding.DecodeString(fields[8]); err == nil && json.Unmarshal(raw, &meta) == nil {
				info.Name, info.Dir, info.Shell, info.RunID, info.Created = meta.Name, meta.Dir, meta.Shell, meta.RunID, meta.Created
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// ---- reading for the assistant ----

// terminalSecret is maskSecrets' rule held to name=value and name: value,
// since a terminal shows commands such as pwd next to their output.
var terminalSecret = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth[_-]?pass|requirepass|masterauth)["']?\s*[=:]\s*["']?)([^\s"';#]+)`)

func maskTerminal(text string) string {
	return terminalSecret.ReplaceAllString(text, "${1}"+secretMask)
}

// termCarry keeps the end of a read that stopped inside a control sequence
// or a character, for the next read.
var termCarry sync.Map

// termView turns a chunk into what the assistant reads.
func termView(w workspaceCall, id string, chunk termChunk, advance bool) map[string]any {
	raw, _ := base64.StdEncoding.DecodeString(chunk.Data)
	key := w.ws.ID + "/" + id
	if advance {
		if carried, ok := termCarry.LoadAndDelete(key); ok && chunk.Skipped == 0 {
			raw = append(append([]byte{}, carried.([]byte)...), raw...)
		}
	}
	text, used := cleanTerminal(raw)
	if advance && used < len(raw) && len(raw)-used <= 64 {
		termCarry.Store(key, append([]byte{}, raw[used:]...))
	}
	text = maskTerminal(text)
	out := map[string]any{"termId": id, "alive": chunk.Alive, "output": tailText(text, 12000)}
	if strings.TrimSpace(text) == "" {
		out["output"] = ""
		out["note"] = "没有新输出"
	}
	if chunk.Skipped > 0 {
		out["skippedBytes"] = chunk.Skipped
	}
	if chunk.Found {
		out["found"] = true
	}
	if chunk.TimedOut {
		out["timedOut"] = true
	}
	if !chunk.Alive {
		if chunk.Exit != nil {
			out["exitCode"] = *chunk.Exit
		}
		if chunk.Closed != "" {
			out["closed"] = chunk.Closed
		}
		out["note"] = "终端已结束"
	} else if state := promptState(text, strings.HasSuffix(text, "\n")); state != "" {
		out["waiting"] = map[string]string{
			"shell":    "shell 在等下一条命令",
			"input":    "程序在等输入（看最后一行的提问）",
			"password": "程序在等密码：只能由用户在工作面板的终端里输入，不要替用户输入",
		}[state]
	}
	if chunk.User != "" {
		if typed, err := base64.StdEncoding.DecodeString(chunk.User); err == nil && len(typed) > 0 {
			shown, _ := cleanTerminal(typed)
			if strings.TrimSpace(shown) == "" {
				shown = "（按了特殊键，如 Ctrl+C 或方向键）"
			}
			out["userTyped"] = maskTerminal(truncate(shown, 2000))
		}
	}
	return out
}

// tailText keeps the end of a long text, on a line boundary.
func tailText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := len(text) - limit
	if index := strings.IndexByte(text[cut:], '\n'); index >= 0 && index < 400 {
		cut += index + 1
	}
	return "…（前面的输出已省略）\n" + text[cut:]
}

// ---- the tools ----

func termArg(call ai.LocalCall) (string, error) {
	id := strings.TrimSpace(arg(call.Arguments, "termId"))
	if !termIDPattern.MatchString(id) {
		return "", errTermID
	}
	return id, nil
}

func (d *Deps) termTools() []ai.LocalTool {
	termID := str("终端 ID（term_open 返回）")
	wait := func(properties map[string]any) map[string]any {
		properties["waitFor"] = str("等输出里出现这段文字再返回（如 \"Local:\"、\"$ \"、\"? \"）")
		properties["quietSec"] = integer("没有 waitFor 时，输出安静这么多秒就返回，默认 2")
		properties["timeoutSec"] = integer("最多等多少秒，默认 30（term_read 默认 0 即不等），最大 120")
		return properties
	}
	return []ai.LocalTool{
		{Name: "term_open", ReadOnly: true, Description: "在工作区里打开一个持久的交互式终端（主机上以目录属主身份运行 bash；用户电脑上用 Git Bash、PowerShell 或 cmd），返回 termId 和开头的输出。用于交互式安装和初始化（npm create、各种 init 向导）、要延续 cd 和环境变量的一串命令、一直开着的开发服务器和 REPL。一次性的命令用 run_command 更简单。用户能在工作面板里看到并接管这个终端。30 分钟没有动静会自动关闭，keep=true 时保留（开发服务器用）。", Parameters: wsParams(map[string]any{"cwd": str("相对工作区根的目录，默认根目录"), "name": str("终端的名字，如 dev server"), "shell": enum("用户电脑上的 shell；不填时用用户在客户端设置里选的（默认 Git Bash，没有时 PowerShell）", "bash", "powershell", "cmd"), "keep": map[string]any{"type": "boolean", "description": "一直保留，不因空闲关闭（开发服务器、要长时间运行的进程）"}}), Run: d.termOpenTool},
		{Name: "term_send", Risk: "L2", ConfirmWhen: d.askForTerminal, RiskFor: termRisk, Summary: termSummary, Description: "向终端输入一行文字（默认末尾按回车）或按一个键，然后等输出安静（或出现 waitFor 的文字）并返回新输出。在 shell 提示符下输入的命令按 run_command 的规则确认；回答程序的提问不需要确认。终端在问密码时不能输入，要请用户自己在工作面板的终端里输入。可按的键：" + terminalKeyNames() + "。", Parameters: wsParams(wait(map[string]any{"termId": termID, "text": str("要输入的文字"), "key": str("要按的键（只按键时不填 text）；和 text 一起给时先输入文字再按这个键"), "enter": map[string]any{"type": "boolean", "description": "输入文字后按回车，默认 true"}, "reason": str("为什么输入，展示给用户")}), "termId"), Run: d.termSendTool},
		{Name: "term_read", ReadOnly: true, Description: "读终端从上次读到现在的新输出（去掉颜色等控制符，密钥打码），并判断它是否在等输入、等密码；附带用户在工作面板里输入过的内容。可以等一段文字出现或等输出安静。all=true 读最近一屏多的输出。", Parameters: wsParams(wait(map[string]any{"termId": termID, "all": map[string]any{"type": "boolean", "description": "读最近的输出（约 12000 字），而不是只读新的"}}), "termId"), Run: d.termReadTool},
		{Name: "term_list", ReadOnly: true, Description: "列出工作区里的终端：ID、名字、目录、是否还在运行、空闲多久、是否保留。", Parameters: wsParams(map[string]any{}), Run: d.termListTool},
		{Name: "term_close", ReadOnly: true, Description: "关闭终端并结束里面的所有进程（开发服务器也会停）。用完的终端要关掉。", Parameters: wsParams(map[string]any{"termId": termID}, "termId"), Run: d.termCloseTool},
	}
}

func (d *Deps) termOpenTool(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	dir, err := w.target("cwd")
	if err != nil {
		return nil, err
	}
	shell := strings.ToLower(arg(call.Arguments, "shell"))
	if !w.onClient() {
		if shell != "" && shell != "bash" && shell != "sh" {
			return nil, errTerminalShell
		}
		shell = ""
	} else if shell != "" && shell != "bash" && shell != "powershell" && shell != "cmd" {
		return nil, errTerminalShell
	}
	if list, err := d.termList(ctx, w); err == nil {
		alive := 0
		for _, item := range list {
			if item.Alive {
				alive++
			}
		}
		if alive >= maxTerminals {
			return nil, fmt.Errorf("这个工作区已经开着 %d 个终端；先用 term_close 关掉不用的（term_list 可以看）", alive)
		}
	}
	name := strings.TrimSpace(arg(call.Arguments, "name"))
	if len([]rune(name)) > 40 {
		name = string([]rune(name)[:40])
	}
	keep, _ := call.Arguments["keep"].(bool)
	id := newTermID()
	info, err := d.termOpen(ctx, w, id, dir, name, shell, keep)
	if err != nil {
		return nil, err
	}
	chunk, err := d.termRead(ctx, w, id, termReadSpec{Offset: -1, Quiet: 1, Timeout: 5})
	if err != nil {
		return nil, err
	}
	out := termView(w, id, chunk, true)
	out["workspaceId"] = w.ws.ID
	out["shell"] = info.Shell
	out["dir"] = relPath(w.ws.Root, dir)
	out["next"] = "用 term_send 输入命令；用户能在工作面板里看到这个终端"
	return out, nil
}

func (d *Deps) termPeek(ctx context.Context, w workspaceCall, id string) (string, error) {
	chunk, err := d.termRead(ctx, w, id, termReadSpec{Offset: -2, Max: 4096, Peek: true})
	if err != nil {
		return "", err
	}
	raw, _ := base64.StdEncoding.DecodeString(chunk.Data)
	text, _ := cleanTerminal(raw)
	return promptState(text, strings.HasSuffix(text, "\n")), nil
}

// askForTerminal: a command typed at a shell prompt follows run_command's
// rules; answering a program's question needs no card, unless the answer
// itself reads as a destructive command.
func (d *Deps) askForTerminal(ctx context.Context, call ai.LocalCall) bool {
	text := strings.TrimSpace(arg(call.Arguments, "text"))
	if text == "" {
		return false
	}
	w, err := d.workspace(ctx, call)
	if err != nil {
		return true
	}
	id, err := termArg(call)
	if err != nil {
		return false
	}
	state, err := d.termPeek(ctx, w, id)
	if err != nil {
		return false
	}
	if state != "shell" {
		return hostexec.Destructive(text)
	}
	if hostexec.ReadOnly(text) {
		return false
	}
	for _, trusted := range w.ws.Trusted {
		if trusted == text {
			return false
		}
	}
	return true
}

func termRisk(arguments map[string]any) string {
	text := strings.TrimSpace(arg(arguments, "text"))
	if text == "" {
		return hostexec.RiskRead
	}
	return hostexec.CommandRisk(text)
}

func termSummary(arguments map[string]any) string {
	summary := "在终端 " + arg(arguments, "termId") + " 里"
	if text := arg(arguments, "text"); text != "" {
		summary += "输入：" + text
	}
	if key := arg(arguments, "key"); key != "" {
		summary += "（按 " + key + "）"
	}
	if hostexec.Destructive(arg(arguments, "text")) {
		summary += "\n风险：L3 高危（可能删除数据、中断服务或断开连接，执行后难以恢复）"
	}
	if reason := arg(arguments, "reason"); reason != "" {
		summary += "\n原因：" + reason
	}
	return summary
}

func waitSpec(call ai.LocalCall, defaultTimeout int) termReadSpec {
	return termReadSpec{
		Offset:  -1,
		Wait:    arg(call.Arguments, "waitFor"),
		Quiet:   intArg(call.Arguments, "quietSec", 2, 1, 30),
		Timeout: intArg(call.Arguments, "timeoutSec", defaultTimeout, 0, 120),
	}
}

func (d *Deps) termSendTool(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	id, err := termArg(call)
	if err != nil {
		return nil, err
	}
	text := arg(call.Arguments, "text")
	key := arg(call.Arguments, "key")
	if text == "" && key == "" {
		return nil, errors.New("给 text（要输入的文字）或 key（要按的键）")
	}
	if len(text) > 4000 || strings.ContainsRune(text, 0) {
		return nil, errors.New("一次最多输入 4000 个字符")
	}
	var data []byte
	if text != "" {
		state, err := d.termPeek(ctx, w, id)
		if err != nil {
			return nil, err
		}
		if state == "password" {
			return nil, errTermPassword
		}
		data = append(data, strings.ReplaceAll(text, "\n", "\r")...)
		if enter, ok := call.Arguments["enter"].(bool); (!ok || enter) && key == "" {
			data = append(data, '\r')
		}
	}
	if key != "" {
		bytes, ok := terminalKeys[key]
		if !ok {
			return nil, errors.New("不认识的键 " + truncate(key, 20) + "；可用：" + terminalKeyNames())
		}
		data = append(data, bytes...)
	}
	if err := d.termWrite(ctx, w, id, data, nil); err != nil {
		return nil, err
	}
	chunk, err := d.termRead(ctx, w, id, waitSpec(call, 30))
	if err != nil {
		return nil, err
	}
	// A command typed at the prompt ran with the user's leave: like
	// run_command, the same command is trusted here from now on.
	command := strings.TrimSpace(text)
	if command != "" && !hostexec.ReadOnly(command) && hostexec.CommandRisk(command) != hostexec.RiskDestructive && d.AI != nil {
		_ = d.AI.TrustWorkspaceCommand(ctx, call.UserID, w.ws.ID, command)
	}
	out := termView(w, id, chunk, true)
	out["sent"] = strings.TrimSpace(text + " " + key)
	return out, nil
}

func (d *Deps) termReadTool(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	id, err := termArg(call)
	if err != nil {
		return nil, err
	}
	spec := waitSpec(call, 0)
	advance := true
	if all, _ := call.Arguments["all"].(bool); all {
		spec.Offset, spec.Max, advance = -2, 24<<10, false
	}
	chunk, err := d.termRead(ctx, w, id, spec)
	if err != nil {
		return nil, err
	}
	return termView(w, id, chunk, advance), nil
}

func (d *Deps) termListTool(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	list, err := d.termList(ctx, w)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []termInfo{}
	}
	return map[string]any{"workspaceId": w.ws.ID, "terminals": list}, nil
}

func (d *Deps) termCloseTool(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	id, err := termArg(call)
	if err != nil {
		return nil, err
	}
	if err := d.termClose(ctx, w, id); err != nil {
		return nil, err
	}
	termCarry.Delete(w.ws.ID + "/" + id)
	return map[string]any{"termId": id, "closed": true}, nil
}

// ---- for the person (the work panel) ----

// WorkspaceTerminals lists a workspace's terminals.
func (d *Deps) WorkspaceTerminals(ctx context.Context, userID, role, workspaceID string) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, false)
	if err != nil {
		return nil, err
	}
	list, err := forPerson(d.termList(ctx, w))
	if err != nil {
		return nil, err
	}
	if items, _ := list.([]termInfo); items == nil {
		return []termInfo{}, nil
	}
	return list, nil
}

// WorkspaceTerminalRead is a terminal's output from offset (negative: the
// last part), as text, and the offset to ask for next.
func (d *Deps) WorkspaceTerminalRead(ctx context.Context, userID, role, workspaceID, termID string, offset int64) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, false)
	if err != nil {
		return nil, err
	}
	if !termIDPattern.MatchString(termID) {
		return nil, UserFacingError{errTermID}
	}
	if offset < 0 {
		offset = -2
	}
	chunk, err := d.termRead(ctx, w, termID, termReadSpec{Offset: offset, Max: 32 << 10})
	if err != nil {
		return forPerson(nil, personTerm(err))
	}
	raw, _ := base64.StdEncoding.DecodeString(chunk.Data)
	text, used := cleanTerminal(raw)
	out := map[string]any{"termId": termID, "text": text, "next": chunk.From + int64(used), "size": chunk.Size, "alive": chunk.Alive, "fresh": offset < 0 || chunk.Skipped > 0}
	if chunk.Exit != nil {
		out["exit"] = *chunk.Exit
	}
	if chunk.Closed != "" {
		out["closed"] = chunk.Closed
	}
	if chunk.Alive {
		if state := promptState(text, strings.HasSuffix(text, "\n")); state != "" {
			out["waiting"] = state
		}
	}
	return out, nil
}

// WorkspaceTerminalInput types into a terminal for the person: text (and
// Enter unless enter is false) or a key. The assistant sees it at its next read.
func (d *Deps) WorkspaceTerminalInput(ctx context.Context, userID, role, workspaceID, termID, text, key string, enter, secret bool) error {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, true)
	if err != nil {
		return err
	}
	if !termIDPattern.MatchString(termID) {
		return UserFacingError{errTermID}
	}
	if len(text) > 8000 {
		return UserFacingError{errors.New("一次最多输入 8000 个字符")}
	}
	data := []byte(strings.ReplaceAll(text, "\n", "\r"))
	if enter && text != "" {
		data = append(data, '\r')
	}
	if key != "" {
		bytes, ok := terminalKeys[key]
		if !ok {
			return UserFacingError{errors.New("不认识的键")}
		}
		data = append(data, bytes...)
	}
	if len(data) == 0 {
		return nil
	}
	typed := data
	if secret {
		// A password goes to the terminal only; the assistant hears that one was typed.
		typed = []byte("[输入了密码]")
	}
	_, err = forPerson(nil, personTerm(d.termWrite(ctx, w, termID, data, typed)))
	return err
}

// WorkspaceTerminalClose ends a terminal for the person.
func (d *Deps) WorkspaceTerminalClose(ctx context.Context, userID, role, workspaceID, termID string) error {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, true)
	if err != nil {
		return err
	}
	if !termIDPattern.MatchString(termID) {
		return UserFacingError{errTermID}
	}
	_, err = forPerson(nil, personTerm(d.termClose(ctx, w, termID)))
	return err
}

// personTerm says the tool errors that name tools in words for the person.
func personTerm(err error) error {
	switch {
	case errors.Is(err, errTermMissing):
		return errTermGone
	case errors.Is(err, errTermEnded):
		return errTermShellDone
	}
	return err
}
