package security

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParsePollRetriesUnreadableAnswers(t *testing.T) {
	for _, output := range []string{"", "\r\n", "sh: garbled"} {
		if result := parsePoll(output); result.Unknown || result.Done {
			t.Fatalf("%q must be retried, got %+v", output, result)
		}
	}
	lost := parsePoll("__UNKNOWN__\ntotal 8\n-rw------- 1 root root 10 guard.list\n")
	if !lost.Unknown || !strings.Contains(lost.Output, "guard.list") {
		t.Fatalf("lost = %+v", lost)
	}
	if done := parsePoll("__DONE__ 0\nok\n"); !done.Done || done.ExitCode != 0 {
		t.Fatalf("done = %+v", done)
	}
}

func TestJobCleanupKeepsHelperState(t *testing.T) {
	script, err := startJobScript("sec-0123456789abcdef", "true")
	if err != nil {
		t.Fatal(err)
	}
	encoded := script[strings.Index(script, "printf '%s' '")+len("printf '%s' '"):]
	decoded, _ := base64.StdEncoding.DecodeString(encoded[:strings.Index(encoded, "'")])
	for _, keep := range []string{`! -name "fw*"`, `! -name "tamper*"`, `! -name "guard*"`} {
		if !strings.Contains(string(decoded), keep) {
			t.Fatalf("the 7-day cleanup must keep %s:\n%s", keep, decoded)
		}
	}
}
