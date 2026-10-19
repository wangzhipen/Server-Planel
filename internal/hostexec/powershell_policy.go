package hostexec

import (
	"regexp"
	"strings"
)

// readOnlyPowerShell recognises Windows inspection pipelines such as
// Get-CimInstance Win32_LogicalDisk | Select-Object DeviceID,FreeSpace so the
// AI can look at a Windows host without a confirmation card. It is
// deliberately narrow: every pipeline stage must start with an inspection
// command, and anything that could run code or write (method or static calls
// other than [math]::Round, the call operator, redirection, subexpressions,
// changing verbs, nested shells) makes it a change that needs confirmation.
func readOnlyPowerShell(command string) bool {
	if psForbidden.MatchString(psAllowedCall.ReplaceAllString(command, "")) {
		return false
	}
	statements := psSplit(command)
	if len(statements) == 0 {
		return false
	}
	for _, statement := range statements {
		for _, stage := range statement {
			if !psReadOnlyCommand(strings.ToLower(psFirstWord(stage))) {
				return false
			}
		}
	}
	return true
}

var psForbidden = regexp.MustCompile(`(?i)(\.\s*[a-z_][a-z0-9_]*\s*\(|::\s*[a-z_][a-z0-9_]*\s*\(|(^|[;|{(]\s*)[&.]\s|>|\$\(|@"|@'|\b(?:invoke|start|stop|restart|set|remove|new|add|clear|copy|move|rename|install|uninstall|enable|disable|register|unregister|update|write|out-file|export|import|format-volume|mount|dismount|suspend|resume|push|pop|reset|disconnect|connect|send|receive|wait|debug|enter|exit|grant|revoke|block|unblock|lock|unlock|protect|unprotect|save|publish|use|foreach|forEach)-[a-z]|\bforeach\b|%\s*\{|\biex\b|\bscriptblock\b|-command\b|-encodedcommand\b|\bcmd(\.exe)?\b|\bpowershell(\.exe)?\b|\bpwsh\b|\bshutdown\b|\bdel\b|\berase\b|\brd\b|\brmdir\b|\bdiskpart\b|\breg\s+(add|delete|import))`)

// Rounding in a calculated property is the one static call allowed.
var psAllowedCall = regexp.MustCompile(`(?i)\[math\]::round\s*\(`)

func psReadOnlyCommand(name string) bool {
	if strings.HasPrefix(name, "get-") {
		return name != "get-credential"
	}
	// Full cmdlet names and Windows-only programs only: short aliases such as
	// sort, select or hostname are different, writing programs on Linux, and
	// this check also runs for commands sent to Linux hosts.
	switch name {
	case "select-object", "where-object", "sort-object", "format-table", "format-list", "format-wide",
		"measure-object", "group-object", "out-string", "select-string", "convertto-json", "convertto-csv",
		"test-path", "test-connection", "test-netconnection", "resolve-dnsname",
		"ipconfig", "systeminfo", "tasklist":
		return true
	}
	return false
}

// psSplit breaks a command into statements (; or newline) and pipeline
// stages (|), ignoring separators inside quotes, braces and parentheses. It
// returns nil for unbalanced input or an empty pipeline stage.
func psSplit(command string) [][]string {
	var statements [][]string
	var stages []string
	var current strings.Builder
	depth := 0
	var quote rune
	broken := false
	flushStage := func(required bool) {
		text := strings.TrimSpace(current.String())
		current.Reset()
		if text == "" {
			broken = broken || required
			return
		}
		stages = append(stages, text)
	}
	flushStatement := func() {
		flushStage(len(stages) > 0)
		if len(stages) > 0 {
			statements = append(statements, stages)
		}
		stages = nil
	}
	for _, r := range command {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
			current.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			current.WriteRune(r)
		case r == '{' || r == '(':
			depth++
			current.WriteRune(r)
		case r == '}' || r == ')':
			depth--
			if depth < 0 {
				return nil
			}
			current.WriteRune(r)
		case depth == 0 && r == '|':
			flushStage(true)
		case depth == 0 && (r == ';' || r == '\n' || r == '\r'):
			flushStatement()
		default:
			current.WriteRune(r)
		}
	}
	if quote != 0 || depth != 0 {
		return nil
	}
	flushStatement()
	if broken {
		return nil
	}
	return statements
}

func psFirstWord(stage string) string {
	fields := strings.Fields(stage)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
