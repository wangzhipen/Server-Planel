package hostexec

import (
	"regexp"
	"strings"
)

// splitCommand splits a shell line into simple commands joined by |, ||, &&
// or ; and returns each command's words with quoting removed. It reports
// false for anything else the shell would interpret: $ expansion, command
// substitution, subshells and brace groups, background jobs, here-documents,
// process substitution and output redirection to anything but /dev/null.
// Input redirection (< file) is kept as a read of that file.
func splitCommand(command string) ([][]string, bool) {
	var (
		segments [][]string
		words    []string
		word     strings.Builder
		inWord   bool
	)
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	endSegment := func() bool {
		endWord()
		if len(words) == 0 {
			return false
		}
		segments = append(segments, words)
		words = nil
		return true
	}
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case c == '\'':
			end := i + 1
			for end < len(runes) && runes[end] != '\'' {
				end++
			}
			if end >= len(runes) {
				return nil, false
			}
			word.WriteString(string(runes[i+1 : end]))
			inWord = true
			i = end
		case c == '"':
			end := i + 1
			for ; end < len(runes) && runes[end] != '"'; end++ {
				switch runes[end] {
				case '$', '`':
					return nil, false
				case '\\':
					if end+1 < len(runes) {
						end++
					}
				}
				word.WriteRune(runes[end])
			}
			if end >= len(runes) {
				return nil, false
			}
			inWord = true
			i = end
		case c == '\\':
			if i+1 >= len(runes) || runes[i+1] == '\n' {
				return nil, false
			}
			i++
			word.WriteRune(runes[i])
			inWord = true
		case c == ' ' || c == '\t':
			endWord()
		case c == ';' || c == '\n':
			// A trailing separator is harmless; an empty command between two is not shell.
			if !endSegment() && (c == ';' || len(segments) == 0) {
				return nil, false
			}
		case c == '|':
			if i+1 < len(runes) && runes[i+1] == '&' {
				return nil, false
			}
			if i+1 < len(runes) && runes[i+1] == '|' {
				i++
			}
			if !endSegment() {
				return nil, false
			}
		case c == '&':
			if i+1 < len(runes) && runes[i+1] == '&' {
				i++
				if !endSegment() {
					return nil, false
				}
				continue
			}
			// &>/dev/null discards both streams; a lone & starts a background job.
			if i+1 < len(runes) && runes[i+1] == '>' {
				endWord()
				next, ok := redirect(runes, i+1, &words)
				if !ok {
					return nil, false
				}
				i = next
				continue
			}
			return nil, false
		case c == '>' || c == '<':
			// A file descriptor number written right before the operator (2>) belongs to it.
			if inWord {
				if digits(word.String()) {
					word.Reset()
					inWord = false
				} else {
					endWord()
				}
			}
			next, ok := redirect(runes, i, &words)
			if !ok {
				return nil, false
			}
			i = next
		case c == '$' || c == '`' || c == '(' || c == ')':
			return nil, false
		case (c == '{' || c == '}') && !inWord:
			return nil, false
		default:
			word.WriteRune(c)
			inWord = true
		}
	}
	endWord()
	if len(words) > 0 {
		segments = append(segments, words)
	}
	return segments, true
}

// redirect accepts >/dev/null, 2>&1-style duplication and < file (appended
// to words, so the file is checked like any other argument). It returns the
// index of the last rune it consumed.
func redirect(runes []rune, i int, words *[]string) (int, bool) {
	input := runes[i] == '<'
	i++
	if i < len(runes) && (runes[i] == '>' || runes[i] == '<' || runes[i] == '(' || runes[i] == '|') {
		return 0, false
	}
	if !input && i < len(runes) && runes[i] == '&' {
		start := i + 1
		end := start
		for end < len(runes) && runes[end] >= '0' && runes[end] <= '9' {
			end++
		}
		if end == start {
			return 0, false
		}
		return end - 1, true
	}
	for i < len(runes) && (runes[i] == ' ' || runes[i] == '\t') {
		i++
	}
	start := i
	for i < len(runes) && !strings.ContainsRune(" \t;|&<>()$`'\"\\\n", runes[i]) {
		i++
	}
	target := string(runes[start:i])
	if target == "" {
		return 0, false
	}
	if input {
		*words = append(*words, target)
	} else if target != "/dev/null" {
		return 0, false
	}
	return i - 1, true
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// readOnlyAwk allows awk programs that only compute and print: no system(),
// no getline, no pipes to commands and no output redirection. A ">" is
// accepted only as a numeric comparison ($2>100, NR>=5).
func readOnlyAwk(args []string) bool {
	for _, arg := range args {
		if strings.Contains(arg, "system") || strings.Contains(arg, "getline") || strings.Contains(arg, "|") || strings.Contains(arg, "ENVIRON") {
			return false
		}
		for index := strings.Index(arg, ">"); index >= 0; {
			rest := strings.TrimLeft(arg[index+1:], " =")
			if rest == "" || rest[0] < '0' || rest[0] > '9' {
				return false
			}
			next := strings.Index(arg[index+1:], ">")
			if next < 0 {
				break
			}
			index += next + 1
		}
	}
	return true
}

// readOnlySed allows printing a line range (sed -n '10,20p' file); editing
// in place and the w/e/r commands need approval.
func readOnlySed(args []string) bool {
	quiet := false
	script := ""
	for _, arg := range args {
		switch {
		case arg == "-n" || arg == "--quiet" || arg == "--silent":
			quiet = true
		case strings.HasPrefix(arg, "-"):
			return false
		case script == "":
			script = arg
		}
	}
	return quiet && sedPrint.MatchString(script)
}

var sedPrint = regexp.MustCompile(`^(\d+|\$)(,(\d+|\$))?p$|^/[^/]*/(,/[^/]*/)?p$`)
