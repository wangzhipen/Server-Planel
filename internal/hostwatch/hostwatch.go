// Package hostwatch checks single things on a host once a minute: whether a
// service, process or container runs, what a script of the operator prints,
// and how often a keyword shows up in a log. It needs no Agent of its own:
// the checks of a host travel as one shell command.
package hostwatch

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

// Kinds of checks.
const (
	Service   = "service"
	Process   = "process"
	Container = "container"
	Script    = "script"
	Log       = "log"
)

const (
	MaxWatches = 200
	MaxPerHost = 40
	maxScript  = 1500
	// hostexec refuses commands over 8192 characters.
	maxCommand = 7600
)

var ErrInvalid = errors.New("invalid check")

// Problem is a refused input, said in words for the operator.
type Problem struct{ Text string }

func (p Problem) Error() string { return p.Text }
func (p Problem) Unwrap() error { return ErrInvalid }

func invalid(text string) error { return Problem{text} }

// Watch is one check.
type Watch struct {
	ID     string `json:"id"`
	HostID string `json:"hostId"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	// Target is the service, process text, container, log file or systemd
	// unit, or the script itself.
	Target string `json:"target"`
	// Pattern is what a log check looks for; Regex reads it as an extended
	// regular expression. Case is never told apart.
	Pattern string `json:"pattern,omitempty"`
	Regex   bool   `json:"regex,omitempty"`
	// Operator and Threshold apply to scripts (the printed number) and, as
	// "at least", to logs (matches within Minutes).
	Operator  string  `json:"operator,omitempty"`
	Threshold float64 `json:"threshold"`
	// Minutes is how long a problem has to last, or the window of a log check.
	Minutes int    `json:"minutes"`
	Level   string `json:"level"`
	Enabled bool   `json:"enabled"`
}

var (
	unitPattern      = regexp.MustCompile(`^[A-Za-z0-9@._:\\][A-Za-z0-9@._:\\-]{0,199}$`)
	containerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
)

func clean(text string) bool { return !strings.ContainsAny(text, "\x00\r\n\t") }

// Normalize checks a watch before it is stored.
func Normalize(w Watch, windows bool) (Watch, error) {
	w.Name, w.Pattern = strings.TrimSpace(w.Name), strings.TrimSpace(w.Pattern)
	w.Target = strings.TrimSpace(strings.ReplaceAll(w.Target, "\r\n", "\n"))
	if w.Name == "" || len([]rune(w.Name)) > 80 || !clean(w.Name) {
		return w, invalid("请填写名称（最长 80 个字）")
	}
	if w.HostID == "" {
		return w, invalid("请选择主机")
	}
	if w.Level != "critical" {
		w.Level = "warning"
	}
	w.Minutes = min(max(w.Minutes, 1), 1440)
	if windows && w.Kind != Service && w.Kind != Process {
		return w, invalid("Windows 主机只能检查服务和进程")
	}
	if w.Kind != Log {
		w.Pattern, w.Regex = "", false
	}
	if w.Kind != Script {
		w.Operator = ""
	}
	switch w.Kind {
	case Service:
		w.Target, w.Threshold = strings.TrimSuffix(w.Target, ".service"), 0
		if !unitPattern.MatchString(w.Target) {
			return w, invalid("服务名不正确")
		}
	case Process:
		w.Threshold = 0
		if len(w.Target) < 2 || len(w.Target) > 200 || !clean(w.Target) {
			return w, invalid("请填写进程名或命令行里的一段文字（2–200 个字符）")
		}
	case Container:
		w.Threshold = 0
		if !containerPattern.MatchString(w.Target) {
			return w, invalid("容器名不正确")
		}
	case Script:
		if w.Target == "" || len(w.Target) > maxScript || strings.ContainsRune(w.Target, 0) {
			return w, invalid("请填写脚本（最长 1500 个字符）")
		}
		switch w.Operator {
		case ">", ">=", "<", "<=", "==", "!=":
		default:
			return w, invalid("请选择比较方式")
		}
	case Log:
		if w.Pattern == "" || len(w.Pattern) > 300 || !clean(w.Pattern) {
			return w, invalid("请填写要查找的关键字（最长 300 个字符）")
		}
		if w.Regex {
			if _, err := regexp.CompilePOSIX(w.Pattern); err != nil {
				return w, invalid("正则表达式不正确")
			}
		}
		if strings.HasPrefix(w.Target, "/") {
			if len(w.Target) > 500 || !clean(w.Target) {
				return w, invalid("日志文件路径不正确")
			}
		} else if !unitPattern.MatchString(w.Target) {
			return w, invalid("请填写日志文件的完整路径，或 systemd 服务名")
		}
		w.Threshold = float64(min(max(int(w.Threshold), 1), 100000))
	default:
		return w, invalid("不支持的检查类型")
	}
	return w, nil
}

// Reading is what one check found.
type Reading struct {
	// Value is 1 or 0 for running or not, the number of processes, the
	// printed number, or the number of new matching log lines.
	Value float64 `json:"value"`
	// Offset is how much of a log file has been read.
	Offset int64 `json:"-"`
	// Error is why there is no value.
	Error string `json:"error,omitempty"`
	// Sample is the last matching log line.
	Sample string `json:"sample,omitempty"`
}

// NoAnswer is the error of a watch the host said nothing about.
const NoAnswer = "no answer"

var quote = shellquote.Quote

func encoded(text string) string {
	return "printf %s '" + base64.StdEncoding.EncodeToString([]byte(text)) + "' | base64 -d"
}

// step is the shell text of one check. Reading starts at offset in a log
// file (-1: at its end) and covers the last seconds of a unit's journal.
func step(index int, w Watch, offset int64, seconds int) string {
	id := strconv.Itoa(index)
	switch w.Kind {
	case Service:
		return "if systemctl is-active --quiet -- " + quote(w.Target) + "; then echo 'SPW " + id + " 1'; else echo 'SPW " + id + " 0'; fi\n"
	case Process:
		// The list is taken before grep starts, so grep never finds itself;
		// the text travels encoded, so neither does the shell.
		return "t=$(" + encoded(w.Target) + "); n=$(printf '%s\\n' \"$ps\" | grep -cF -e \"$t\"); echo \"SPW " + id + " $n\"\n"
	case Container:
		return "r=; for d in docker podman; do command -v $d >/dev/null 2>&1 || continue; r=$($d inspect -f '{{.State.Running}}' " + quote(w.Target) + " 2>/dev/null) && break; done; if [ \"$r\" = true ]; then echo 'SPW " + id + " 1'; else echo 'SPW " + id + " 0'; fi\n"
	case Script:
		return "o=$(" + encoded(w.Target) + " | timeout 20 sh 2>&1 | tail -n 1 | cut -c1-200); echo \"SPV " + id + " $o\"\n"
	case Log:
		pattern := w.Pattern
		if !w.Regex {
			pattern = regexp.QuoteMeta(pattern)
		}
		grep := "grep -i -a -E -e " + quote(pattern)
		if !strings.HasPrefix(w.Target, "/") {
			return "o=$(journalctl -u " + quote(w.Target) + " --since=-" + strconv.Itoa(seconds) + "s -o cat -q --no-pager 2>/dev/null | head -c 4000000 | " + grep + "); " + logResult(id, "0") + "\n"
		}
		at := strconv.FormatInt(offset, 10)
		if offset < 0 {
			at = "$s"
		}
		return "f=" + quote(w.Target) + "; if s=$(stat -L -c %s -- \"$f\" 2>/dev/null); then b=" + at +
			"; [ \"$b\" -le \"$s\" ] || b=0; [ $((s-b)) -le 4000000 ] || b=$((s-4000000)); o=$(tail -c +$((b+1)) -- \"$f\" | head -c $((s-b)) | " + grep + "); " +
			logResult(id, "$s") + "; else echo 'SPV " + id + " missing'; fi\n"
	}
	return ""
}

func logResult(id, size string) string {
	return "n=0; [ -z \"$o\" ] || n=$(printf '%s\\n' \"$o\" | wc -l); l=$(printf '%s\\n' \"$o\" | tail -n 1 | cut -c1-200); printf 'SPL %s %s %s %s\\n' " + id + " \"$n\" \"" + size + "\" \"$l\""
}

// Command is one shell command that checks several watches of a host.
type Command struct {
	Text    string
	Watches []Watch
}

// Commands packs the checks into as few commands as the length limit allows.
func Commands(watches []Watch, offsets map[string]int64, seconds int) []Command {
	out := []Command{}
	script, group := "", []Watch{}
	build := func(body string) string {
		head := ""
		if strings.Contains(body, "\"$ps\"") {
			head = "ps=$(ps -eo args=)\n"
		}
		return pack(head + body)
	}
	for _, w := range watches {
		offset, known := offsets[w.ID]
		if !known {
			offset = -1
		}
		next := script + step(len(group), w, offset, seconds)
		if len(group) > 0 && len(build(next)) > maxCommand {
			out = append(out, Command{build(script), group})
			script, group = step(0, w, offset, seconds), []Watch{w}
			continue
		}
		script, group = next, append(group, w)
	}
	if len(group) > 0 {
		out = append(out, Command{build(script), group})
	}
	return out
}

// pack sends the script compressed, as root where sudo allows it. The
// wrapper ends well even when a check inside fails.
func pack(script string) string {
	var packed bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	_, _ = zw.Write([]byte(script))
	_ = zw.Close()
	return `S=""; [ "$(id -u)" = 0 ] || { sudo -n true 2>/dev/null && S="sudo -n"; }; printf '%s' '` + base64.StdEncoding.EncodeToString(packed.Bytes()) + `' | base64 -d | gzip -dc | $S sh; true`
}

// Parse reads a command's output; a watch without a line has NoAnswer.
func Parse(output string, watches []Watch) []Reading {
	out := make([]Reading, len(watches))
	for index := range out {
		out[index] = Reading{Error: NoAnswer, Offset: -1}
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		tag, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		if tag != "SPW" && tag != "SPV" && tag != "SPL" {
			continue
		}
		number, rest, _ := strings.Cut(rest, " ")
		index, err := strconv.Atoi(number)
		if err != nil || index < 0 || index >= len(out) {
			continue
		}
		reading := Reading{Offset: -1}
		if tag == "SPL" {
			fields := strings.SplitN(rest, " ", 3)
			if len(fields) < 2 {
				continue
			}
			reading.Value, _ = strconv.ParseFloat(fields[0], 64)
			reading.Offset, _ = strconv.ParseInt(fields[1], 10, 64)
			if len(fields) == 3 {
				reading.Sample = strings.TrimSpace(fields[2])
			}
		} else {
			rest = strings.TrimSpace(rest)
			value, parseErr := strconv.ParseFloat(rest, 64)
			switch {
			case watches[index].Kind == Log:
				reading.Error = "日志文件不存在"
			case parseErr != nil || value != value:
				reading.Error = "脚本没有输出数字：" + rest
			default:
				reading.Value = value
			}
		}
		out[index] = reading
	}
	return out
}

// WindowsCommand checks services and processes of a Windows host.
func WindowsCommand(watches []Watch) string {
	var b strings.Builder
	for index, w := range watches {
		target := "'" + strings.ReplaceAll(w.Target, "'", "''") + "'"
		if w.Kind == Service {
			fmt.Fprintf(&b, "$s = Get-Service -Name %s -ErrorAction SilentlyContinue; if ($s -and $s.Status -eq 'Running') { 'SPW %d 1' } else { 'SPW %d 0' }\n", target, index, index)
		} else {
			fmt.Fprintf(&b, "$t = %s -replace '\\.exe$',''; $n = @(Get-Process | Where-Object { $_.ProcessName -eq $t }).Count; 'SPW %d ' + $n\n", target, index)
		}
	}
	return b.String()
}

// State follows one watch between checks.
type State struct {
	Since   time.Time
	Firing  bool
	Last    Reading
	LastAt  time.Time
	matches []match
}

type match struct {
	at    time.Time
	count float64
}

// Bad reports whether a reading is a problem on its own.
func Bad(w Watch, r Reading) bool {
	switch w.Kind {
	case Script:
		if r.Error != "" {
			return true
		}
		switch w.Operator {
		case ">":
			return r.Value > w.Threshold
		case ">=":
			return r.Value >= w.Threshold
		case "<":
			return r.Value < w.Threshold
		case "<=":
			return r.Value <= w.Threshold
		case "==":
			return r.Value == w.Threshold
		default:
			return r.Value != w.Threshold
		}
	case Log:
		return r.Value >= w.Threshold
	}
	return r.Value < 1
}

// Apply takes a reading in and reports whether the watch is firing now. A
// reading that never arrived changes nothing.
func (s *State) Apply(w Watch, r Reading, now time.Time) bool {
	if r.Error == NoAnswer {
		return s.Firing
	}
	if r.Sample == "" {
		r.Sample = s.Last.Sample
	}
	window := time.Duration(w.Minutes) * time.Minute
	if w.Kind == Log {
		if r.Value > 0 {
			s.matches = append(s.matches, match{now, r.Value})
		}
		total, kept := 0.0, s.matches[:0]
		for _, item := range s.matches {
			if now.Sub(item.at) < window {
				kept, total = append(kept, item), total+item.count
			}
		}
		s.matches, r.Value = kept, total
		s.Last, s.LastAt = r, now
		s.Firing = Bad(w, r)
		return s.Firing
	}
	s.Last, s.LastAt = r, now
	if !Bad(w, r) {
		s.Since, s.Firing = time.Time{}, false
		return false
	}
	if s.Since.IsZero() {
		s.Since = now
	}
	// One minute means the first bad check counts.
	s.Firing = s.Firing || now.Sub(s.Since) >= window-time.Minute-10*time.Second
	return s.Firing
}

// Sentence describes a problem in both languages.
func Sentence(w Watch, r Reading) (zh, en string) {
	switch w.Kind {
	case Service:
		return "服务 " + w.Target + " 没有在运行", "Service " + w.Target + " is not running"
	case Process:
		return "没有找到进程 " + w.Target, "Process " + w.Target + " is not running"
	case Container:
		return "容器 " + w.Target + " 没有在运行", "Container " + w.Target + " is not running"
	case Script:
		if r.Error != "" {
			return r.Error, "The script printed no number"
		}
		value := strconv.FormatFloat(r.Value, 'f', -1, 64)
		limit := strconv.FormatFloat(w.Threshold, 'f', -1, 64)
		return "脚本结果 " + value + "（条件 " + w.Operator + " " + limit + "）", "Script result " + value + " (condition " + w.Operator + " " + limit + ")"
	}
	count := strconv.FormatFloat(r.Value, 'f', -1, 64)
	zh = fmt.Sprintf("%s 在 %d 分钟内出现 %s 次「%s」", w.Target, w.Minutes, count, w.Pattern)
	en = fmt.Sprintf("%q showed up %s times in %s within %d minutes", w.Pattern, count, w.Target, w.Minutes)
	if r.Sample != "" {
		zh += "\n最近一条：" + r.Sample
	}
	return zh, en
}
