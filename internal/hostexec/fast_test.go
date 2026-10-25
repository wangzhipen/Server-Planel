package hostexec

import (
	"testing"
	"time"
)

func TestFastPathIsRetriedAfterAWhile(t *testing.T) {
	if !fastAllowed("h-fast") {
		t.Fatal("a new host should try the exec operation")
	}
	markNoFast("h-fast")
	if fastAllowed("h-fast") {
		t.Fatal("an Agent without the operation should use the shell")
	}
	noFast.Lock()
	noFast.until["h-fast"] = time.Now().Add(-time.Second)
	noFast.Unlock()
	if !fastAllowed("h-fast") {
		t.Fatal("the operation should be tried again later")
	}
}
