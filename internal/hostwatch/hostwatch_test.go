package hostwatch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeRefusesWhatCannotBeChecked(t *testing.T) {
	good := Watch{HostID: "h", Name: "x", Kind: Service, Target: "nginx.service"}
	w, err := Normalize(good, false)
	if err != nil || w.Target != "nginx" || w.Minutes != 1 || w.Level != "warning" {
		t.Fatalf("%+v %v", w, err)
	}
	for _, bad := range []Watch{
		{HostID: "h", Name: "x", Kind: Service, Target: "-x"},
		{HostID: "h", Name: "x", Kind: Container, Target: "a;b"},
		{HostID: "h", Name: "x", Kind: Script, Target: "echo 1", Operator: "~"},
		{HostID: "h", Name: "x", Kind: Log, Target: "relative/file", Pattern: "x"},
		{HostID: "h", Name: "x", Kind: Log, Target: "/var/log/x", Pattern: "(", Regex: true},
		{HostID: "h", Name: "x", Kind: "other", Target: "x"},
		{Name: "x", Kind: Service, Target: "x"},
	} {
		if _, err := Normalize(bad, false); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted: %v", bad, err)
		}
	}
	if _, err := Normalize(Watch{HostID: "h", Name: "x", Kind: Log, Target: "/x", Pattern: "y"}, true); err == nil {
		t.Fatal("log check accepted for Windows")
	}
}

func TestChecksRunInAShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	dir := t.TempDir()
	log := filepath.ToSlash(filepath.Join(dir, "app.log"))
	if err := os.WriteFile(log, []byte("old ERROR line\nnew error 'one'\nfine\nnew Error two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(log) > 1 && log[1] == ':' {
		log = "/" + strings.ToLower(log[:1]) + log[2:]
	}
	watches := []Watch{
		{ID: "a", Kind: Script, Target: "echo hello; echo 42", Operator: ">", Threshold: 5},
		{ID: "b", Kind: Script, Target: "echo none"},
		{ID: "c", Kind: Log, Target: log, Pattern: "error"},
		{ID: "d", Kind: Log, Target: log + ".missing", Pattern: "error"},
	}
	commands := Commands(watches, map[string]int64{"c": 15}, 60)
	if len(commands) != 1 {
		t.Fatalf("%d commands", len(commands))
	}
	output, err := exec.Command(sh, "-c", commands[0].Text).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	got := Parse(string(output), watches)
	if got[0].Value != 42 || got[1].Error == "" || got[2].Value != 2 || got[2].Sample != "new Error two" || got[2].Offset != 50 || got[3].Error == "" {
		t.Fatalf("%+v\n%s", got, output)
	}
}

func TestLongListsAreSplit(t *testing.T) {
	watches := []Watch{}
	for range 30 {
		// Nothing to compress away.
		script := ""
		for index := range 40 {
			script += string(rune('a'+(index*7+len(watches)*13)%26)) + "=" + strings.Repeat(string(rune('A'+(index*11+len(watches)*5)%26)), index%5+1) + ";"
		}
		watches = append(watches, Watch{ID: "x", Kind: Script, Target: script})
	}
	total := 0
	for _, command := range Commands(watches, nil, 60) {
		if len(command.Text) > 8192 {
			t.Fatalf("%d characters", len(command.Text))
		}
		total += len(command.Watches)
	}
	if total != 30 {
		t.Fatal(total)
	}
}

func TestStateNeedsTheProblemToLast(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	w := Watch{Kind: Service, Minutes: 3}
	s := &State{}
	for index, want := range []bool{false, false, true, true} {
		if got := s.Apply(w, Reading{}, at.Add(time.Duration(index)*time.Minute)); got != want {
			t.Fatalf("minute %d: %v", index, got)
		}
	}
	if !s.Apply(w, Reading{Error: NoAnswer}, at.Add(5*time.Minute)) {
		t.Fatal("an unanswered check cleared the alert")
	}
	if s.Apply(w, Reading{Value: 1}, at.Add(6*time.Minute)) {
		t.Fatal("still firing")
	}
	one := Watch{Kind: Process, Minutes: 1}
	if !(&State{}).Apply(one, Reading{}, at) {
		t.Fatal("one minute must fire at once")
	}
}

func TestLogCountsWithinItsWindow(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	w := Watch{Kind: Log, Minutes: 5, Threshold: 3}
	s := &State{}
	if s.Apply(w, Reading{Value: 2}, at) || !s.Apply(w, Reading{Value: 1}, at.Add(time.Minute)) {
		t.Fatal("three matches within the window must fire")
	}
	if s.Apply(w, Reading{}, at.Add(5*time.Minute)) {
		t.Fatal("old matches still count")
	}
}
