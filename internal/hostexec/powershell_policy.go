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
	if strings.ContainsAny(command, "`") || strings.Contains(command, "&&") || strings.Contains(command, "||") {
		return false
	}
	if psForbidden.MatchString(psAllowedCall.ReplaceAllString(command, "")) {
		return false
	}
	if !psSafeScriptBlocks(command) {
		return false
	}
	statements := psSplit(command)
	if len(statements) == 0 {
		return false
	}
	for _, statement := range statements {
		for _, stage := range statement {
			if !psReadOnlyCommand(strings.ToLower(psFirstWord(stage))) && !psReadOnlyProgram(stage) {
				return false
			}
		}
	}
	return true
}

// psSafeScriptBlocks ensures every { ... } script block (outside @{ ... }
// hashtable literals, while still checking nested { ... } values inside them)
// contains only simple $_ property/comparison/arithmetic expressions or
// [math]::Round(...), never arbitrary command invocations.
func psSafeScriptBlocks(command string) bool {
	var quote rune
	inHashtable := []bool{}
	blockDepth := 0
	blockStart := -1
	for i := 0; i < len(command); i++ {
		ch := command[i]
		if quote != 0 {
			if rune(ch) == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = rune(ch)
			continue
		}
		if ch == '{' {
			isHash := i > 0 && command[i-1] == '@'
			inHashtable = append(inHashtable, isHash)
			if !isHash {
				if blockDepth == 0 {
					blockStart = i + 1
				}
				blockDepth++
			}
			continue
		}
		if ch == '}' {
			if len(inHashtable) == 0 {
				return false
			}
			wasHash := inHashtable[len(inHashtable)-1]
			inHashtable = inHashtable[:len(inHashtable)-1]
			if !wasHash {
				blockDepth--
				if blockDepth == 0 && blockStart >= 0 {
					if !psSafeBlockExpr(command[blockStart:i]) {
						return false
					}
					blockStart = -1
				}
			}
		}
	}
	return quote == 0 && len(inHashtable) == 0 && blockDepth == 0
}

var psSafeExprToken = regexp.MustCompile(`(?i)^(?:\s+|'[^']*'|"[^"$]*"|\$_\.[a-z0-9_.]+|\$psitem\.[a-z0-9_.]+|\$_|\$psitem|\$true|\$false|\$null|\[math\]::round|\d+(?:\.\d+)?(?:kb|mb|gb|tb|pb)?|-(?:eq|ne|gt|ge|lt|le|like|notlike|match|notmatch|contains|notcontains|in|notin|and|or|not|band|bor|is|isnot)\b|[()+\-*/,!])+$`)

func psSafeBlockExpr(expr string) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false
	}
	return psSafeExprToken.MatchString(expr)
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

// psReadOnlyProgram allows Windows programs that only read with the given
// switches: w32tm /query and /tz (not /config, /resync, /register).
func psReadOnlyProgram(stage string) bool {
	fields := strings.Fields(strings.ToLower(stage))
	if len(fields) < 2 {
		return false
	}
	switch strings.TrimSuffix(fields[0], ".exe") {
	case "w32tm":
		return fields[1] == "/query" || fields[1] == "/tz"
	}
	return false
}
