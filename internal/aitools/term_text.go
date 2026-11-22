package aitools

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Terminal output as the assistant reads it (DA3): the raw stream of a
// pseudo terminal turned into plain lines. Colours and other control
// sequences go; a carriage return starts its line again (progress bars keep
// their last state); cursor-up and clear-screen drop what was redrawn.

// cleanTerminal returns the text of raw and how many bytes it used: a
// control sequence or character cut off at the end is left for the next
// read.
func cleanTerminal(raw []byte) (string, int) {
	var lines []string
	var line []rune
	used := 0
	i := 0
	for i < len(raw) {
		b := raw[i]
		switch {
		case b == 0x1b:
			end, final, params, complete := escapeEnd(raw, i)
			if !complete {
				return joinTerminal(lines, line), used
			}
			switch final {
			case 'A': // cursor up: the lines below are drawn again
				n := 1
				if value, err := strconv.Atoi(params); err == nil && value > 0 {
					n = value
				}
				if n > len(lines) {
					n = len(lines)
				}
				lines = lines[:len(lines)-n]
				line = line[:0]
			case 'J': // clear the screen
				if params == "2" || params == "3" {
					lines, line = nil, line[:0]
				}
			case 'K': // clear the line from the cursor: the line is drawn again
				if params == "2" {
					line = line[:0]
				}
			case 'G': // cursor to a column; 1 is the line's start
				if params == "" || params == "1" || params == "0" {
					line = line[:0]
				}
			}
			i = end
			used = i
		case b == '\n':
			lines = append(lines, strings.TrimRight(string(line), " "))
			line = line[:0]
			i++
			used = i
		case b == '\r':
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
				continue
			}
			if i+1 == len(raw) {
				// The next read says whether a newline follows.
				return joinTerminal(lines, line), used
			}
			line = line[:0]
			i++
			used = i
		case b == '\b' || b == 0x7f:
			if len(line) > 0 {
				line = line[:len(line)-1]
			}
			i++
			used = i
		case b == '\t':
			line = append(line, ' ', ' ')
			i++
			used = i
		case b < 0x20:
			i++
			used = i
		default:
			r, size := utf8.DecodeRune(raw[i:])
			if r == utf8.RuneError && size <= 1 {
				if !utf8.FullRune(raw[i:]) {
					return joinTerminal(lines, line), used
				}
				i++
				used = i
				continue
			}
			line = append(line, r)
			i += size
			used = i
		}
	}
	return joinTerminal(lines, line), used
}

func joinTerminal(lines []string, line []rune) string {
	out := strings.Join(lines, "\n")
	if len(lines) > 0 {
		out += "\n"
	}
	return out + string(line)
}

// escapeEnd finds the end of the escape sequence at start: CSI (ESC [ …
// final), OSC (ESC ] … BEL or ESC \), or a two-byte one.
func escapeEnd(raw []byte, start int) (end int, final byte, params string, complete bool) {
	if start+1 >= len(raw) {
		return 0, 0, "", false
	}
	switch raw[start+1] {
	case '[':
		for j := start + 2; j < len(raw); j++ {
			if raw[j] >= 0x40 && raw[j] <= 0x7e {
				return j + 1, raw[j], strings.TrimLeft(string(raw[start+2:j]), "?>="), true
			}
			if j-start > 64 {
				return j + 1, 0, "", true
			}
		}
		return 0, 0, "", false
	case ']', 'P', '_', '^':
		for j := start + 2; j < len(raw); j++ {
			if raw[j] == 0x07 {
				return j + 1, 0, "", true
			}
			if raw[j] == 0x1b && j+1 < len(raw) && raw[j+1] == '\\' {
				return j + 2, 0, "", true
			}
			if j-start > 4096 {
				return j + 1, 0, "", true
			}
		}
		return 0, 0, "", false
	case '(', ')', '*', '+', '#', '%':
		if start+2 >= len(raw) {
			return 0, 0, "", false
		}
		return start + 3, 0, "", true
	}
	return start + 2, 0, "", true
}

var (
	// passwordPrompt: the terminal asks for a secret, which only the person types.
	passwordPrompt = regexp.MustCompile(`(?i)(password|passphrase|passcode|pin|token|secret|密码|口令|验证码)[^\n]{0,60}[:：?？]\s*$`)
	// shellPrompt: a shell is waiting for a command (sh, bash, zsh, PowerShell, cmd).
	shellPrompt = regexp.MustCompile(`[$#%>]\s?$`)
)

// lastTermLine is the text's last line that is not empty.
func lastTermLine(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n "), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// promptState says what the terminal waits for, judging by its last line
// once it is quiet: "password", "shell" (a command), "input" (a program's
// question) or "" (it is working, or its state is unclear).
func promptState(text string, endsWithNewline bool) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	last := lastTermLine(text)
	switch {
	case passwordPrompt.MatchString(last):
		return "password"
	case endsWithNewline:
		return ""
	case shellPrompt.MatchString(last):
		return "shell"
	case strings.HasSuffix(last, ":") || strings.HasSuffix(last, "?") || strings.HasSuffix(last, "？") || strings.HasSuffix(last, "：") ||
		strings.HasSuffix(last, ")") || strings.HasSuffix(last, "]") || strings.HasSuffix(last, "›") || strings.HasSuffix(last, "»"):
		return "input"
	}
	return ""
}

// terminalKeys are the keys term_send can press, as the bytes a terminal sends.
var terminalKeys = map[string]string{
	"Enter": "\r", "Tab": "\t", "Escape": "\x1b", "Backspace": "\x7f", "Space": " ",
	"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
	"Home": "\x1b[H", "End": "\x1b[F", "PageUp": "\x1b[5~", "PageDown": "\x1b[6~", "Delete": "\x1b[3~",
	"Ctrl+C": "\x03", "Ctrl+D": "\x04", "Ctrl+Z": "\x1a", "Ctrl+L": "\x0c", "Ctrl+U": "\x15", "Ctrl+A": "\x01", "Ctrl+E": "\x05", "Ctrl+R": "\x12",
}

func terminalKeyNames() string {
	return "Enter、Tab、Escape、Backspace、Delete、Space、Up、Down、Left、Right、Home、End、PageUp、PageDown、Ctrl+C、Ctrl+D、Ctrl+Z、Ctrl+L、Ctrl+U、Ctrl+A、Ctrl+E、Ctrl+R"
}
