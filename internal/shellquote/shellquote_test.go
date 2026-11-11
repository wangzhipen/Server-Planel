package shellquote

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

var cases = []string{"", "plain", "it's", "''", "a b\tc", "line1\nline2", "$HOME `id` $(id) \\ ; | & > <", "*?[]{}~", "\xff\xfe not utf-8", "--flag", "中文"}

func TestQuoteForms(t *testing.T) {
	if got := Quote(""); got != "''" {
		t.Fatalf("empty: %q", got)
	}
	if got := Quote("it's"); got != `'it'\''s'` {
		t.Fatalf("single quote: %q", got)
	}
	if got := PowerShell("it's"); got != "'it''s'" {
		t.Fatalf("PowerShell: %q", got)
	}
	if got := Join("a b", "c"); got != "'a b' 'c'" {
		t.Fatalf("join: %q", got)
	}
}

// A real shell must read each quoted value back exactly.
func TestQuoteRoundTripsThroughSh(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("no sh on this machine")
		}
		t.Fatal(err)
	}
	for _, value := range cases {
		out, err := script(sh, "printf '%s' "+Quote(value)).Output()
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		if string(out) != value {
			t.Errorf("round trip of %q gave %q", value, out)
		}
	}
	out, err := script(sh, "for a in "+Join(cases...)+"; do printf '[%s]' \"$a\"; done").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	for _, value := range cases {
		want += "[" + value + "]"
	}
	if string(out) != want {
		t.Errorf("join gave %q, want %q", out, want)
	}
}

// script runs a shell script given on stdin, so its bytes reach the shell
// unchanged (Windows would re-encode a command-line argument).
func script(sh, text string) *exec.Cmd {
	command := exec.Command(sh, "-s")
	command.Stdin = strings.NewReader(text)
	return command
}
