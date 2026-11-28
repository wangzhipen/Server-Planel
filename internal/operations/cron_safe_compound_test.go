package operations

import (
	"strings"
	"testing"
)

// The lock and the log cover the whole command, not its first half, and
// quotes in the command survive.
func TestWrapSafeCronCompound(t *testing.T) {
	res, err := WrapSafeCronCommand(SafeCronSpec{Name: "job", Schedule: "0 3 * * *", Command: "echo 'a'; echo b", NoOverlap: true})
	want := `/bin/sh -c 'echo '\''a'\''; echo b'`
	if err != nil || !strings.HasSuffix(res.WrappedCommand, want) {
		t.Fatalf("%q %v", res.WrappedCommand, err)
	}
}
