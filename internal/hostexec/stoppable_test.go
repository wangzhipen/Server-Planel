package hostexec

import (
	"regexp"
	"strings"
	"testing"
)

func TestStoppableCommandTagsTheShell(t *testing.T) {
	wrapped := stoppableCommand("echo 'a'; sleep 5", "sp-run-abc")
	if !strings.HasPrefix(wrapped, "exec sh -c ") || !strings.HasSuffix(wrapped, " sp-run-abc") {
		t.Fatalf("wrapped: %s", wrapped)
	}
	if !strings.Contains(wrapped, `echo '"'"'a'"'"'; sleep 5`) {
		t.Fatalf("quoting: %s", wrapped)
	}
}

func TestStopCommandCannotMatchItself(t *testing.T) {
	script := stopCommand("sp-run-abc")
	pattern := regexp.MustCompile(`\[s\]p-run-abc`).FindString(script)
	if pattern == "" {
		t.Fatalf("script: %s", script)
	}
	finds := regexp.MustCompile(pattern)
	if finds.MatchString(script) {
		t.Fatalf("the pattern matches the script's own command line: %s", script)
	}
	if !finds.MatchString(stoppableCommand("sleep 5", "sp-run-abc")) {
		t.Fatal("the pattern must find the command")
	}
	if strings.Contains(script, "\t") {
		t.Fatal("no literal tabs in Agent scripts")
	}
}
